package gdrive

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"termipug/internal/i18n"
)

// The page shown in the browser after Google login is in the app's language.
func TestLoginPageLanguage(t *testing.T) {
	defer i18n.Set(i18n.Vietnamese)
	cb := &callback{host: "127.0.0.1:1", state: "s"}
	get := func() string {
		rec := httptest.NewRecorder()
		cb.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://127.0.0.1:1/?state=wrong", nil))
		return rec.Body.String()
	}
	if p := get(); !strings.Contains(p, `<html lang="vi">`) || !strings.Contains(p, "Yêu cầu không hợp lệ") {
		t.Fatal(p)
	}
	i18n.Set(i18n.English)
	if p := get(); !strings.Contains(p, `<html lang="en">`) || !strings.Contains(p, "<h1>Invalid request</h1>") || !strings.Contains(p, "Go back to Termipug") {
		t.Fatal(p)
	}
}

// Errors made before a change of language, as the one about the client file
// that is made once at start, show the new language and keep their kind.
func TestErrorsAcrossLanguages(t *testing.T) {
	defer i18n.Set(i18n.Vietnamese)
	held := withKind(ErrNotConfigured, i18n.Error("File oauth_client.json không đúng. Hãy tải lại file JSON của OAuth client loại Desktop app rồi build lại Termipug."))
	wrong := withKind(ErrWrongAccount, i18n.Error("Bạn vừa chọn file bằng tài khoản %s, nhưng Termipug đang đăng nhập %s. Hãy thử lại và chọn đúng tài khoản %[2]s.", "a@x", "b@x"))
	i18n.Set(i18n.English)
	if !errors.Is(held, ErrNotConfigured) || !strings.HasPrefix(held.Error(), "oauth_client.json is wrong.") {
		t.Errorf("%v", held)
	}
	if !errors.Is(wrong, ErrWrongAccount) || wrong.Error() != "You picked the file with a@x, but Termipug is signed in as b@x. Try again and choose b@x." {
		t.Errorf("%v", wrong)
	}
	if !errors.Is(driveError(401, nil), ErrRevoked) || ErrRevoked.Error() != "Your Google sign-in has expired or was revoked. Sign in to Google again." {
		t.Errorf("%v", ErrRevoked)
	}
	if got := driveError(500, nil).Error(); got != "Google Drive refused the request (code 500)." {
		t.Errorf("%q", got)
	}
	i18n.Set(i18n.Vietnamese)
	if !strings.HasPrefix(held.Error(), "File oauth_client.json không đúng.") {
		t.Errorf("%v", held)
	}
}
