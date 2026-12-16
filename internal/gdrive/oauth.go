package gdrive

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"termipug/internal/i18n"
)

const scopeDriveFile = "https://www.googleapis.com/auth/drive.file"

// revokeOnLogout: Google's revocation is per project, not per token. It signs
// out every other computer of this user too, and the drive.file grants on
// existing files may be lost with it, in which case FindVault no longer sees
// the old vault file after the next login. So Logout only forgets the token on
// this computer.
var revokeOnLogout = false

type tokenReply struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int64  `json:"expires_in"`
	Scope        string `json:"scope"`
}

func (t tokenReply) expiry() time.Time {
	return time.Now().Add(time.Duration(t.ExpiresIn) * time.Second)
}

// Login opens the browser through openURL and waits until the user is done,
// ctx is cancelled or five minutes have passed. Logging in again, also with
// another account, replaces the stored login only when everything succeeded.
func (c *Client) Login(ctx context.Context, openURL func(string)) error {
	if c.cfg == nil {
		return c.cfgErr
	}
	return c.browse(ctx, openURL, nil, func(_ url.Values, exchange func() (tokenReply, error)) error {
		t, err := exchange()
		if err != nil {
			return err
		}
		if t.RefreshToken == "" {
			return errors.New(i18n.T("Google không trả về phiên đăng nhập lâu dài. Hãy thử đăng nhập lại."))
		}
		email, err := c.fetchEmail(ctx, t.AccessToken)
		if err != nil {
			return err
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		if err := c.storeLocked(savedToken{t.RefreshToken, email}, t.AccessToken, t.expiry()); err != nil {
			return err
		}
		c.gen++
		return nil
	})
}

// PickFile opens the Google Picker in the browser so the user can give
// Termipug access to a file somebody shared with them. fileID preselects that
// file and any other choice is refused with ErrWrongFile; with an empty fileID
// the first picked file is returned. The user must be logged in, and must stay
// on the same account.
//
// MANUAL TEST NEEDED, with two real accounts: Google documents file_ids as a
// filter of the Picker but does not say whether it works for a file owned by
// another user. If it shows an empty Picker, the user has to find the file
// under "Shared with me", and the check on the picked id below still holds.
func (c *Client) PickFile(ctx context.Context, openURL func(string), fileID string) (pickedID string, err error) {
	if c.cfg == nil {
		return "", c.cfgErr
	}
	if fileID != "" && !validID(fileID) {
		return "", ErrNotFound
	}
	c.mu.Lock()
	if c.saved == nil {
		c.mu.Unlock()
		return "", ErrNotLoggedIn
	}
	account, gen := *c.saved, c.gen
	c.mu.Unlock()

	extra := url.Values{"trigger_onepick": {"true"}, "login_hint": {account.Email}}
	if fileID != "" {
		extra.Set("file_ids", fileID)
	}
	err = c.browse(ctx, openURL, extra, func(q url.Values, exchange func() (tokenReply, error)) error {
		ids := strings.FieldsFunc(q.Get("picked_file_ids"), func(r rune) bool { return r == ',' || r == ' ' })
		switch {
		case len(ids) == 0:
			return errors.New(i18n.T("Bạn chưa chọn file nào. Hãy thử lại và chọn file được chia sẻ."))
		case fileID == "":
			pickedID = ids[0]
		case slices.Contains(ids, fileID):
			pickedID = fileID
		default:
			return ErrWrongFile
		}
		if !validID(pickedID) {
			return ErrWrongFile
		}
		// The grant belongs to the account used in the browser, which may
		// not be ours. Only the token tells which one it was.
		t, err := exchange()
		if err != nil {
			return err
		}
		email, err := c.fetchEmail(ctx, t.AccessToken)
		if err != nil {
			return err
		}
		if !strings.EqualFold(email, account.Email) {
			return withKind(ErrWrongAccount, i18n.Error("Bạn vừa chọn file bằng tài khoản %s, nhưng Termipug đang đăng nhập %s. Hãy thử lại và chọn đúng tài khoản %[2]s.", email, account.Email))
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.gen != gen {
			return ErrNotLoggedIn // logged out or switched account meanwhile
		}
		// Keep whichever refresh token is current if Google sent none.
		refresh := t.RefreshToken
		if refresh == "" {
			refresh = c.saved.RefreshToken
		}
		return c.storeLocked(savedToken{refresh, c.saved.Email}, t.AccessToken, t.expiry())
	})
	if err != nil {
		return "", err
	}
	return pickedID, nil
}

// Logout forgets the login on this computer, then tells Google to revoke it.
// Being offline is not an error: the token is gone from this machine anyway.
func (c *Client) Logout(ctx context.Context) error {
	c.mu.Lock()
	old := c.saved
	c.saved, c.access, c.expiry = nil, "", time.Time{}
	c.gen++
	err := os.Remove(filepath.Join(c.dir, tokenFile))
	c.mu.Unlock()

	if old != nil && revokeOnLogout {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		_, _ = c.send(ctx, formRequest(c.ep.revoke, url.Values{"token": {old.RefreshToken}}), "")
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return errors.New(i18n.T("Không xóa được phiên đăng nhập Google trên máy. Hãy đóng các chương trình đang giữ file rồi thử lại."))
	}
	return nil
}

// accessToken returns a valid access token, refreshing it when it is about to
// expire or is the one Google just rejected.
func (c *Client) accessToken(ctx context.Context, rejected string) (string, error) {
	select {
	case c.refreshing <- struct{}{}:
		defer func() { <-c.refreshing }()
	case <-ctx.Done():
		return "", ctx.Err()
	}
	for {
		c.mu.Lock()
		saved, access, expiry := c.saved, c.access, c.expiry
		c.mu.Unlock()
		if c.cfg == nil {
			return "", c.cfgErr
		}
		if saved == nil {
			return "", ErrNotLoggedIn
		}
		if access != "" && access != rejected && time.Until(expiry) > time.Minute {
			return access, nil
		}
		t, err := c.refresh(ctx, saved.RefreshToken)

		c.mu.Lock()
		if c.saved != saved { // login, logout or pick happened meanwhile
			c.mu.Unlock()
			continue
		}
		if err == nil {
			c.access, c.expiry = t.AccessToken, t.expiry()
			if t.RefreshToken != "" && t.RefreshToken != saved.RefreshToken {
				err = c.storeLocked(savedToken{t.RefreshToken, saved.Email}, t.AccessToken, t.expiry())
			}
		}
		c.mu.Unlock()
		if err != nil {
			return "", err
		}
		return t.AccessToken, nil
	}
}

func (c *Client) refresh(ctx context.Context, refreshToken string) (tokenReply, error) {
	res, err := c.send(ctx, formRequest(c.ep.token, url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {refreshToken},
		"client_id":     {c.cfg.ClientID},
		"client_secret": {c.cfg.ClientSecret},
	}), "")
	if err != nil {
		return tokenReply{}, err
	}
	// invalid_grant: revoked, password changed, unused for six months, or
	// older than seven days while the app is still in "Testing".
	// unauthorized_client: the token belongs to a previously embedded client.
	if reason := oauthReason(res.body); reason == "invalid_grant" || reason == "unauthorized_client" {
		return tokenReply{}, ErrRevoked
	}
	return parseToken(res)
}

func parseToken(res *response) (tokenReply, error) {
	var t tokenReply
	if res.status != http.StatusOK {
		switch reason := oauthReason(res.body); reason {
		case "invalid_grant":
			return t, errors.New(i18n.T("Google không chấp nhận lượt đăng nhập này. Hãy thử lại."))
		case "invalid_client", "deleted_client":
			return t, errors.New(i18n.T("Google từ chối OAuth client của Termipug, có thể nó đã bị xóa. Hãy kiểm tra trong Google Cloud Console."))
		default:
			return t, withKind(nil, i18n.Error("Google từ chối đăng nhập (mã %d %s).", res.status, reason))
		}
	}
	if json.Unmarshal(res.body, &t) != nil || t.AccessToken == "" {
		return tokenReply{}, errors.New(i18n.T("Google trả lời không đúng dạng. Hãy thử lại."))
	}
	if t.Scope != "" && !slices.Contains(strings.Fields(t.Scope), scopeDriveFile) {
		return tokenReply{}, errors.New(i18n.T("Termipug chưa được cấp quyền dùng Google Drive. Hãy thử lại và cho phép truy cập."))
	}
	return t, nil
}

// fetchEmail asks Drive who the token belongs to: no identity scope is needed.
func (c *Client) fetchEmail(ctx context.Context, access string) (string, error) {
	res, err := c.send(ctx, request{method: "GET", url: c.ep.api + "/about?fields=user(emailAddress)"}, access)
	if err != nil {
		return "", err
	}
	if res.status != http.StatusOK {
		return "", driveError(res.status, res.body)
	}
	var about struct {
		User struct {
			EmailAddress string `json:"emailAddress"`
		} `json:"user"`
	}
	if json.Unmarshal(res.body, &about) != nil || about.User.EmailAddress == "" {
		return "", errors.New(i18n.T("Không đọc được email của tài khoản Google. Hãy thử lại."))
	}
	return about.User.EmailAddress, nil
}

func formRequest(url string, v url.Values) request {
	return request{method: "POST", url: url, contentType: "application/x-www-form-urlencoded", body: []byte(v.Encode())}
}

// browse runs one authorization in the browser: it listens on a random
// loopback port, opens Google's page and hands the query of the redirect to
// finish. The browser tab waits for finish, so it shows the real outcome.
func (c *Client) browse(ctx context.Context, openURL func(string), extra url.Values, finish func(q url.Values, exchange func() (tokenReply, error)) error) (err error) {
	if err := ctx.Err(); err != nil {
		return cancelled(err)
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return errors.New(i18n.T("Không mở được cổng trên máy để nhận kết quả từ trình duyệt. Hãy kiểm tra tường lửa hoặc phần mềm diệt virus."))
	}
	state, verifier := randomToken(), randomToken()
	cb := &callback{host: ln.Addr().String(), state: state, query: make(chan url.Values, 1), done: make(chan struct{})}
	srv := &http.Server{
		Handler:           cb,
		ReadHeaderTimeout: 10 * time.Second,
		MaxHeaderBytes:    32 << 10,
		ErrorLog:          log.New(io.Discard, "", 0),
	}
	go srv.Serve(ln)
	defer func() {
		cb.result = err
		close(cb.done)
		ln.Close()
		// Let the last page reach the browser without making the app wait.
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = srv.Shutdown(ctx)
			srv.Close()
		}()
	}()

	redirect := "http://" + cb.host
	challenge := sha256.Sum256([]byte(verifier))
	q := url.Values{
		"client_id":             {c.cfg.ClientID},
		"redirect_uri":          {redirect},
		"response_type":         {"code"},
		"scope":                 {scopeDriveFile},
		"state":                 {state},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(challenge[:])},
		"code_challenge_method": {"S256"},
		"access_type":           {"offline"},
		"prompt":                {"consent"}, // without it Google omits the refresh token
	}
	for k, v := range extra {
		q[k] = v
	}
	go openURL(c.ep.auth + "?" + q.Encode())

	limit := time.NewTimer(c.loginTimeout)
	defer limit.Stop()
	var got url.Values
	select {
	case got = <-cb.query:
	case <-ctx.Done():
		return cancelled(ctx.Err())
	case <-limit.C:
		return withKind(context.DeadlineExceeded, i18n.Error("Đã chờ trình duyệt quá lâu nên lượt đăng nhập bị hủy. Hãy thử lại."))
	}

	if e := got.Get("error"); e != "" {
		if e == "access_denied" {
			return errors.New(i18n.T("Bạn đã từ chối hoặc đóng trang cấp quyền của Google. Hãy thử lại và bấm cho phép."))
		}
		return withKind(nil, i18n.Error("Google không cho đăng nhập (%s). Hãy thử lại.", safeWord(e)))
	}
	err = finish(got, func() (tokenReply, error) {
		code := got.Get("code")
		if code == "" {
			return tokenReply{}, errors.New(i18n.T("Google trả lời không đúng dạng. Hãy thử lại."))
		}
		res, err := c.send(ctx, formRequest(c.ep.token, url.Values{
			"grant_type":    {"authorization_code"},
			"code":          {code},
			"redirect_uri":  {redirect},
			"code_verifier": {verifier},
			"client_id":     {c.cfg.ClientID},
			"client_secret": {c.cfg.ClientSecret},
		}), "")
		if err != nil {
			return tokenReply{}, err
		}
		return parseToken(res)
	})
	if ctx.Err() != nil && errors.Is(err, ctx.Err()) {
		return cancelled(ctx.Err())
	}
	return err
}

func cancelled(err error) error { return withKind(err, i18n.Error("Đã hủy đăng nhập Google.")) }

func randomToken() string {
	b := make([]byte, 32)
	rand.Read(b) // never fails
	return base64.RawURLEncoding.EncodeToString(b)
}

// callback serves the loopback redirect. Requests without the right state are
// refused and do not end the login, so another program on this computer can
// neither inject an answer nor abort the login.
type callback struct {
	host, state string
	claimed     atomic.Bool
	query       chan url.Values
	done        chan struct{}
	result      error // set before done is closed
}

func (cb *callback) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" { // favicon.ico
		http.NotFound(w, r)
		return
	}
	q := r.URL.Query()
	if r.Method != http.MethodGet || r.Host != cb.host ||
		subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(cb.state)) != 1 {
		writePage(w, http.StatusBadRequest, i18n.T("Yêu cầu không hợp lệ"), i18n.T("Trang này không thuộc lượt đăng nhập đang chờ. Hãy quay lại Termipug và thử lại."))
		return
	}
	if !cb.claimed.CompareAndSwap(false, true) {
		writePage(w, http.StatusConflict, i18n.T("Đã xử lý xong"), i18n.T("Lượt này đã được dùng. Bạn có thể đóng tab và quay lại Termipug."))
		return
	}
	cb.query <- q
	select {
	case <-cb.done:
	case <-r.Context().Done():
		return
	}
	if cb.result != nil {
		writePage(w, http.StatusOK, i18n.T("Chưa xong"), cb.result.Error())
		return
	}
	writePage(w, http.StatusOK, i18n.T("Đã kết nối Google"), i18n.T("Bạn có thể đóng tab này và quay lại Termipug."))
}
