package gdrive

import (
	"encoding/json"
	"errors"
	"net/http"

	"termipug/internal/i18n"
)

// Messages are shown to the user as they are, in the language of the moment.
// None of them may ever contain a token, an authorization code or the client
// secret.
var (
	ErrNotConfigured = i18n.Error("Bản Termipug này chưa được cấu hình Google (thiếu file oauth_client.json khi build) nên chưa dùng được Google Drive.")
	ErrNotLoggedIn   = i18n.Error("Chưa đăng nhập Google. Hãy đăng nhập rồi thử lại.")
	ErrOffline       = i18n.Error("Không kết nối được tới Google. Hãy kiểm tra mạng rồi thử lại.")
	ErrNotFound      = i18n.Error("Không tìm thấy file trên Google Drive. File có thể đã bị xóa hoặc tài khoản này không có quyền mở.")
	ErrRevoked       = i18n.Error("Phiên đăng nhập Google đã hết hạn hoặc bị thu hồi. Hãy đăng nhập Google lại.")

	// ErrWrongAccount: PickFile was completed with another Google account.
	ErrWrongAccount = i18n.Error("Bạn vừa chọn file bằng một tài khoản Google khác.")
	// ErrWrongFile: PickFile returned a file other than the requested one.
	ErrWrongFile = i18n.Error("File vừa chọn không phải file được chia sẻ trong mã. Hãy thử lại và chọn đúng file mà người chia sẻ gửi cho bạn.")
	// ErrTooLarge: a file is over maxFileSize.
	ErrTooLarge = i18n.Error("File trên Google Drive quá lớn (hơn 32 MB), không phải file của Termipug.")

	errBusy = i18n.Error("Google Drive đang bận. Hãy thử lại sau ít phút.")
)

// userError has its own message but still matches a sentinel with errors.Is.
// msg is an i18n.Error, so a stored userError follows the language.
type userError struct {
	msg  error
	kind error
}

func (e *userError) Error() string { return e.msg.Error() }
func (e *userError) Unwrap() error { return e.kind }

func withKind(kind error, msg error) error {
	return &userError{msg: msg, kind: kind}
}

// apiReason extracts the first machine-readable reason of a Drive API error.
func apiReason(body []byte) string {
	var e struct {
		Error struct {
			Status string `json:"status"`
			Errors []struct {
				Reason string `json:"reason"`
			} `json:"errors"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &e) != nil {
		return ""
	}
	if len(e.Error.Errors) > 0 {
		return safeWord(e.Error.Errors[0].Reason)
	}
	return safeWord(e.Error.Status)
}

// oauthReason extracts the "error" field of an OAuth error response.
func oauthReason(body []byte) string {
	var e struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &e) != nil {
		return ""
	}
	return safeWord(e.Error)
}

// safeWord keeps only short identifiers, so text from the network can be
// repeated in a message without carrying anything else along.
func safeWord(s string) string {
	if len(s) > 48 {
		return ""
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_') {
			return ""
		}
	}
	return s
}

func isRateLimit(reason string) bool {
	return reason == "rateLimitExceeded" || reason == "userRateLimitExceeded"
}

// driveError turns a final, unsuccessful Drive response into an error.
func driveError(status int, body []byte) error {
	reason := apiReason(body)
	switch {
	case status == http.StatusUnauthorized:
		return ErrRevoked
	case status == http.StatusNotFound, reason == "appNotAuthorizedToFile":
		return ErrNotFound
	case reason == "storageQuotaExceeded":
		return errors.New(i18n.T("Google Drive đã hết dung lượng. Hãy xóa bớt file rồi thử lại."))
	case reason == "accessNotConfigured" || reason == "SERVICE_DISABLED":
		return errors.New(i18n.T("Google Drive API chưa được bật cho ứng dụng này trong Google Cloud Console."))
	case reason == "insufficientPermissions" || reason == "ACCESS_TOKEN_SCOPE_INSUFFICIENT":
		return withKind(ErrRevoked, i18n.Error("Termipug chưa được cấp quyền dùng Google Drive. Hãy đăng nhập Google lại và cho phép truy cập."))
	case reason == "invalidSharingRequest":
		return errors.New(i18n.T("Google không chia sẻ được cho email này. Hãy kiểm tra đây là một tài khoản Google."))
	case reason == "sharingRateLimitExceeded":
		return errors.New(i18n.T("Google đang giới hạn số lần chia sẻ. Hãy thử lại sau vài giờ."))
	}
	if reason != "" {
		return errors.New(i18n.T("Google Drive từ chối yêu cầu (mã %d, %s).", status, reason))
	}
	return errors.New(i18n.T("Google Drive từ chối yêu cầu (mã %d).", status))
}
