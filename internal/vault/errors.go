package vault

import "termipug/internal/i18n"

// These texts are shown to the user as they are.
var (
	ErrWrongSecret    = i18n.Error("Mật khẩu chính hoặc mã khôi phục không đúng.")
	ErrCorrupt        = i18n.Error("File vault.tpv bị hỏng nên không mở được. Các bản sao lưu gần nhất nằm trong thư mục backups, cạnh file này: hãy chép một bản đè lên vault.tpv rồi mở lại.")
	ErrLocked         = i18n.Error("Vault đang khóa. Hãy mở khóa rồi thử lại.")
	ErrDifferentVault = i18n.Error("Đây là một vault khác, không phải vault của máy này.")
)

// kindError has its own text but matches one of the errors above, so callers
// can test for the kind and still show what really happened.
type kindError struct {
	kind error
	text error
}

func (e *kindError) Error() string { return e.text.Error() }
func (e *kindError) Unwrap() error { return e.kind }

var (
	errNewerVersion  = &kindError{ErrCorrupt, i18n.Error("File vault này do một bản Termipug mới hơn tạo ra, hoặc đã bị hỏng. Hãy cập nhật Termipug; nếu vẫn không mở được, dùng một bản trong thư mục backups.")}
	errRemoteCorrupt = &kindError{ErrCorrupt, i18n.Error("File vault vừa nhận bị hỏng hoặc tải chưa đủ. Dữ liệu trên máy này vẫn giữ nguyên; hãy thử tải lại.")}
	errCodeShape     = &kindError{ErrWrongSecret, i18n.Error("Mã khôi phục phải gồm 24 chữ cái và chữ số. Hãy kiểm tra xem có thiếu hoặc thừa ký tự không.")}
	errShareKey      = &kindError{ErrWrongSecret, i18n.Error("Mã chia sẻ không mở được file này. Có thể người chia sẻ đã đổi mã; hãy xin mã mới.")}
	errShareCorrupt  = &kindError{ErrCorrupt, i18n.Error("File chia sẻ bị hỏng hoặc không phải của Termipug. Hãy tải lại file.")}

	errEmptyPassword = i18n.Error("Mật khẩu chính không được để trống.")
	errExists        = i18n.Error("Máy này đã có vault, không tạo đè lên được.")
	errTooLarge      = i18n.Error("Dữ liệu quá lớn, không lưu được. Hãy xóa bớt host, key hoặc nhóm được chia sẻ.")
	errBadID         = i18n.Error("Không lưu được: có mục thiếu mã định danh hoặc bị trùng mã. Đây là lỗi của Termipug, dữ liệu cũ vẫn giữ nguyên.")
	errShareCode     = i18n.Error("Mã chia sẻ không đúng, có thể bị thiếu hoặc sai ký tự. Hãy sao chép lại toàn bộ mã, bắt đầu bằng TPUG1-.")
	errShareKeySize  = i18n.Error("Khóa của file chia sẻ không hợp lệ. Hãy tạo lại mã chia sẻ.")
)
