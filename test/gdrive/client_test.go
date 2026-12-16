package gdrive

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"
)

const (
	alice = "alice@gmail.com"
	bob   = "bob@gmail.com"
)

var vaultTag = map[string]string{"termipug": KindVault}

func noSecrets(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		return
	}
	for _, s := range []string{"ACCESS-", "REFRESH-", "CODE-", testClientSecret, "raw google text", "http://"} {
		if strings.Contains(err.Error(), s) {
			t.Errorf("error leaks %q: %v", s, err)
		}
	}
}

func TestConfig(t *testing.T) {
	file := func(s string) fstest.MapFS {
		return fstest.MapFS{"client/oauth_client.json": {Data: []byte(s)}}
	}
	if _, err := loadConfig(fstest.MapFS{}); err != ErrNotConfigured {
		t.Errorf("missing file: %v", err)
	}
	for _, bad := range []string{"", "{", `{"web":{"client_id":"x"}}`, `{"installed":{}}`} {
		if cfg, err := loadConfig(file(bad)); cfg != nil || !errors.Is(err, ErrNotConfigured) {
			t.Errorf("%q: %v %v", bad, cfg, err)
		}
	}
	cfg, err := loadConfig(file("\xef\xbb\xbf" + `{"installed":{"client_id":"id","client_secret":"sec"}}`))
	if err != nil || cfg.ClientID != "id" || cfg.ClientSecret != "sec" {
		t.Errorf("%v %v", cfg, err)
	}
	if _, err := clientFS.ReadFile("client/README.txt"); err != nil {
		t.Error(err)
	}
}

func TestNotConfigured(t *testing.T) {
	c, err := newClient(t.TempDir(), xor, xor, nil, ErrNotConfigured, googleEndpoints, http.DefaultTransport)
	if err != nil {
		t.Fatal(err)
	}
	never := func(string) { t.Error("browser opened") }
	if c.Configured() || c.LoggedIn() {
		t.Error("configured or logged in")
	}
	if err := c.Login(t.Context(), never); !errors.Is(err, ErrNotConfigured) {
		t.Error(err)
	}
	if _, err := c.PickFile(t.Context(), never, "abcdef"); !errors.Is(err, ErrNotConfigured) {
		t.Error(err)
	}
	if err := NewSyncer(c, newFakeVault("v"), nil).SyncNow(t.Context()); !errors.Is(err, ErrNotConfigured) {
		t.Error(err)
	}
}

func TestLoginPersistsAndLogoutIsLocal(t *testing.T) {
	g := newFakeGoogle(t)
	dir := t.TempDir()
	c, _ := newTestClient(t, g, dir)
	login(t, g, c, alice)
	if !c.LoggedIn() || c.Email() != alice {
		t.Fatal("not logged in")
	}
	blob, err := os.ReadFile(filepath.Join(dir, tokenFile))
	if err != nil || bytes.Contains(blob, []byte("REFRESH-")) {
		t.Fatalf("token file: %v %q", err, blob)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "*.tmp")); len(left) > 0 {
		t.Error("temp files left", left)
	}

	c2, _ := newTestClient(t, g, dir)
	if c2.Email() != alice {
		t.Fatal("login not restored")
	}
	if f, err := c2.FindVault(t.Context()); f != nil || err != nil {
		t.Fatal(f, err)
	}
	if err := c2.Logout(t.Context()); err != nil {
		t.Fatal(err)
	}
	// Other computers must stay logged in, so nothing is revoked at Google.
	if g.count("REVOKE") != 0 || c2.LoggedIn() || c2.Email() != "" {
		t.Error("logout incomplete")
	}
	if _, err := os.Stat(filepath.Join(dir, tokenFile)); !os.IsNotExist(err) {
		t.Error("token file still there")
	}
	if _, err := c2.FindVault(t.Context()); err != ErrNotLoggedIn {
		t.Error(err)
	}
}

func TestLogoutOffline(t *testing.T) {
	g := newFakeGoogle(t)
	c, n := newTestClient(t, g, t.TempDir())
	login(t, g, c, alice)
	n.down.Store(true)
	if err := c.Logout(t.Context()); err != nil || c.LoggedIn() {
		t.Error(err, c.LoggedIn())
	}
}

func TestDamagedTokenFileMeansLoggedOut(t *testing.T) {
	g := newFakeGoogle(t)
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, tokenFile), []byte("garbage"), 0o600)
	c, _ := newTestClient(t, g, dir)
	if c.LoggedIn() {
		t.Fatal("logged in")
	}
	login(t, g, c, alice)
}

func TestLoginFailures(t *testing.T) {
	for name, tc := range map[string]struct {
		setup func(g *fakeGoogle)
		edit  func(auth, back url.Values)
		want  string
	}{
		"denied":         {edit: func(_, b url.Values) { b.Del("code"); b.Set("error", "access_denied") }, want: "từ chối"},
		"odd error":      {edit: func(_, b url.Values) { b.Set("error", "<script>CODE-1</script>") }, want: "không cho đăng nhập"},
		"bad code":       {edit: func(_, b url.Values) { b.Set("code", "CODE-stolen") }, want: "không chấp nhận"},
		"no code":        {edit: func(_, b url.Values) { b.Del("code") }, want: "không đúng dạng"},
		"no refresh":     {setup: func(g *fakeGoogle) { g.noRefresh = true }, want: "lâu dài"},
		"scope withheld": {setup: func(g *fakeGoogle) { g.scope = "openid" }, want: "cấp quyền"},
	} {
		t.Run(name, func(t *testing.T) {
			g := newFakeGoogle(t)
			if tc.setup != nil {
				tc.setup(g)
			}
			c, _ := newTestClient(t, g, t.TempDir())
			err := c.Login(t.Context(), g.browser(alice, tc.edit))
			if err == nil || !strings.Contains(err.Error(), tc.want) || c.LoggedIn() {
				t.Fatalf("err %v, logged in %v", err, c.LoggedIn())
			}
			noSecrets(t, err)
		})
	}
}

func TestLoginCallbackIsStrict(t *testing.T) {
	g := newFakeGoogle(t)
	c, _ := newTestClient(t, g, t.TempDir())
	checked := make(chan struct{})
	err := c.Login(t.Context(), func(raw string) {
		defer close(checked)
		u, _ := url.Parse(raw)
		base := u.Query().Get("redirect_uri")
		if !strings.HasPrefix(base, "http://127.0.0.1:") {
			t.Errorf("redirect %q", base)
		}
		for _, q := range []string{"", "?state=wrong&code=CODE-evil", "?code=x", "?error=access_denied"} {
			if status, _ := get(t, base+"/"+q); status != 400 {
				t.Errorf("%q: status %d", q, status)
			}
		}
		if status, _ := get(t, base+"/favicon.ico"); status != 404 {
			t.Errorf("favicon: %d", status)
		}
		req, _ := http.NewRequest("GET", base+"/?state="+u.Query().Get("state")+"&code=x", nil)
		req.Host = "evil.example"
		if res, err := http.DefaultClient.Do(req); err != nil {
			t.Error(err)
		} else {
			res.Body.Close()
			if res.StatusCode != 400 {
				t.Errorf("foreign host: status %d", res.StatusCode)
			}
		}
		g.browser(alice, nil)(raw)
	})
	if err != nil {
		t.Fatal(err)
	}
	<-checked
}

func TestLoginPageShowsOutcomeEscaped(t *testing.T) {
	g := newFakeGoogle(t)
	c, _ := newTestClient(t, g, t.TempDir())
	page := make(chan string, 1)
	open := func(email string) func(string) {
		return func(raw string) {
			u, _ := url.Parse(raw)
			q := u.Query()
			g.set(func() { g.codes["CODE-1"] = fakeCode{email, q.Get("code_challenge"), q.Get("redirect_uri")} })
			_, body := get(t, q.Get("redirect_uri")+"/?code=CODE-1&picked_file_ids=file-000001&state="+q.Get("state"))
			page <- body
		}
	}
	if err := c.Login(t.Context(), open(alice)); err != nil {
		t.Fatal(err)
	}
	if p := <-page; !strings.Contains(p, "quay lại Termipug") || strings.Contains(p, "CODE-1") || strings.Contains(p, "{{") {
		t.Errorf("page: %s", p)
	}
	if _, err := c.PickFile(t.Context(), open("<img src=x>@evil.com"), ""); !errors.Is(err, ErrWrongAccount) {
		t.Fatal(err)
	}
	if p := <-page; strings.Contains(p, "<img") || !strings.Contains(p, "&lt;img") {
		t.Errorf("not escaped: %s", p)
	}
}

func TestLoginCancelAndTimeout(t *testing.T) {
	g := newFakeGoogle(t)
	c, _ := newTestClient(t, g, t.TempDir())
	ctx, cancel := context.WithCancel(t.Context())
	if err := c.Login(ctx, func(string) { cancel() }); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	c.loginTimeout = 10 * time.Millisecond
	if err := c.Login(t.Context(), func(string) {}); !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "quá lâu") {
		t.Error(err)
	}
}

func TestFailedLoginKeepsOldAccount(t *testing.T) {
	g := newFakeGoogle(t)
	c, _ := newTestClient(t, g, t.TempDir())
	login(t, g, c, alice)
	if c.Login(t.Context(), g.browser(bob, func(_, b url.Values) { b.Set("error", "access_denied") })) == nil || c.Email() != alice {
		t.Error("old login lost")
	}
	login(t, g, c, bob)
	if c.Email() != bob {
		t.Error("account not replaced")
	}
}

func TestPickFile(t *testing.T) {
	g := newFakeGoogle(t)
	dir := t.TempDir()
	c, _ := newTestClient(t, g, dir)
	const id = "shared-file-1"
	pick := func(email, ids string) func(string) {
		return g.browser(email, func(auth, back url.Values) {
			if auth.Get("trigger_onepick") != "true" || auth.Get("file_ids") != id {
				t.Errorf("picker params %v", auth)
			}
			back.Set("picked_file_ids", ids)
		})
	}
	if _, err := c.PickFile(t.Context(), pick(bob, id), id); err != ErrNotLoggedIn {
		t.Error(err)
	}
	login(t, g, c, bob)
	stored := func() string { b, _ := os.ReadFile(filepath.Join(dir, tokenFile)); return string(b) }
	old := stored()

	if _, err := c.PickFile(t.Context(), pick(alice, id), id); !errors.Is(err, ErrWrongAccount) || !strings.Contains(err.Error(), bob) {
		t.Error(err)
	}
	if _, err := c.PickFile(t.Context(), pick(bob, "other-file"), id); err != ErrWrongFile {
		t.Error(err)
	}
	if _, err := c.PickFile(t.Context(), pick(bob, ""), id); err == nil {
		t.Error("nothing picked but no error")
	}
	if _, err := c.PickFile(t.Context(), pick(bob, id), "../about"); err != ErrNotFound {
		t.Error(err)
	}
	if stored() != old || c.Email() != bob {
		t.Error("old token replaced by a failed pick")
	}
	got, err := c.PickFile(t.Context(), pick("Bob@Gmail.com", "other-file,"+id), id)
	if err != nil || got != id {
		t.Fatal(got, err)
	}
	if stored() == old || c.Email() != bob {
		t.Error("new token not stored")
	}

	g.set(func() { g.noRefresh = true })
	if _, err := c.PickFile(t.Context(), pick(bob, id), id); err != nil {
		t.Error(err)
	}
	c2, _ := newTestClient(t, g, dir)
	if _, err := c2.FindVault(t.Context()); err != nil {
		t.Error("refresh token lost:", err)
	}
}

func TestLogoutDuringPickWins(t *testing.T) {
	g := newFakeGoogle(t)
	c, n := newTestClient(t, g, t.TempDir())
	login(t, g, c, bob)
	_, err := c.PickFile(t.Context(), g.browser(bob, func(_, back url.Values) {
		back.Set("picked_file_ids", "shared-file-1")
		n.down.Store(true) // the revocation does not reach Google
		c.Logout(t.Context())
		n.down.Store(false)
	}), "")
	if err != ErrNotLoggedIn || c.LoggedIn() {
		t.Error(err, c.LoggedIn())
	}
}

func TestFileLifecycle(t *testing.T) {
	g := newFakeGoogle(t)
	a, _ := newTestClient(t, g, t.TempDir())
	b, _ := newTestClient(t, g, t.TempDir())
	login(t, g, a, alice)
	login(t, g, b, bob)
	ctx := t.Context()

	f, err := a.Create(ctx, ShareFileName("Công ty"), KindShare, []byte("one"))
	if err != nil || f.Name != "Termipug - Công ty" || f.Modified.IsZero() {
		t.Fatal(f, err)
	}
	if v, err := a.FindVault(ctx); v != nil || err != nil {
		t.Error("share taken for a vault", v, err)
	}
	up, err := a.Update(ctx, f.ID, []byte("two"))
	if err != nil || up.Revision == f.Revision {
		t.Fatal(up, err)
	}
	if _, _, err := b.Download(ctx, f.ID); err != ErrNotFound {
		t.Error("bob before sharing:", err)
	}
	perm, err := a.ShareWith(ctx, f.ID, " "+bob+" ", false)
	if err != nil || perm == "" {
		t.Fatal(perm, err)
	}
	if now, _ := a.Stat(ctx, f.ID); now == nil || now.Revision != up.Revision {
		t.Error("sharing changed the revision", now)
	}
	data, bf, err := b.Download(ctx, f.ID)
	if err != nil || string(data) != "two" || bf.Revision == "" {
		t.Error(string(data), bf, err)
	}
	if _, err := b.Update(ctx, f.ID, []byte("x")); err == nil {
		t.Error("reader could write")
	}
	for range 2 { // the second time Drive answers 404
		if err := a.Revoke(ctx, f.ID, perm); err != nil {
			t.Error(err)
		}
	}
	if _, err := b.Stat(ctx, f.ID); err != ErrNotFound {
		t.Error("bob after revoke:", err)
	}
	if err := a.Delete(ctx, f.ID); err != nil {
		t.Error(err)
	}
	if err := a.Delete(ctx, f.ID); err != ErrNotFound {
		t.Error(err)
	}
	for _, id := range []string{"", "..", "a/b/c/d/e", "abcde?x=1", "../../about"} {
		if _, err := a.Stat(ctx, id); err != ErrNotFound {
			t.Errorf("id %q: %v", id, err)
		}
	}
	if _, err := a.Create(ctx, "x", "other", nil); err == nil {
		t.Error("unknown kind accepted")
	}
}

func TestShareEmailValidation(t *testing.T) {
	g := newFakeGoogle(t)
	c, _ := newTestClient(t, g, t.TempDir())
	login(t, g, c, alice)
	for _, e := range []string{"", "bob", "bob@", "bob@gmail", "bob@gmail.", "@gmail.com", "Bob <bob@gmail.com>",
		"a b@gmail.com", "bob@gmail.com, x@y.com", "ALICE@gmail.com"} {
		if _, err := c.ShareWith(t.Context(), "file-000001", e, false); err == nil || err == ErrNotFound {
			t.Errorf("%q accepted", e)
		}
	}
}

func TestFindVaultPicksOldest(t *testing.T) {
	g := newFakeGoogle(t)
	c, _ := newTestClient(t, g, t.TempDir())
	login(t, g, c, alice)
	g.set(func() {
		g.add("trashed-1", "v", alice, vaultTag, nil).trashed = true
		g.add("oldest-1", "v", alice, vaultTag, nil)
		g.add("newer-1", "v", alice, vaultTag, nil)
		g.add("somebody-1", "v", bob, vaultTag, nil)
	})
	f, err := c.FindVault(t.Context())
	if err != nil || f == nil || f.ID != "oldest-1" {
		t.Fatal(f, err)
	}
	g.set(func() { g.files[1].trashed = true })
	if _, err := c.Stat(t.Context(), "oldest-1"); err != ErrNotFound {
		t.Error("trashed file:", err)
	}
	if _, err := c.Update(t.Context(), "oldest-1", nil); err != ErrNotFound {
		t.Error("update of trashed file:", err)
	}
}

func TestTokenRefreshAndRevocation(t *testing.T) {
	g := newFakeGoogle(t)
	c, _ := newTestClient(t, g, t.TempDir())
	login(t, g, c, alice)
	g.set(func() { clear(g.access) }) // Google rejects a token we think is valid
	if _, err := c.FindVault(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := g.count("TOKEN refresh_token"); n != 1 {
		t.Errorf("%d refreshes", n)
	}
	c.mu.Lock()
	c.expiry = time.Now().Add(30 * time.Second)
	c.mu.Unlock()
	errs := make(chan error)
	for range 8 {
		go func() { _, err := c.FindVault(t.Context()); errs <- err }()
	}
	for range 8 {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
	if n := g.count("TOKEN refresh_token"); n != 2 {
		t.Errorf("%d refreshes, want one more", n)
	}
	g.set(func() { g.revokeAll(alice) })
	_, err := c.FindVault(t.Context())
	if !errors.Is(err, ErrRevoked) || !strings.Contains(err.Error(), "đăng nhập") {
		t.Error(err)
	}
	if !c.LoggedIn() || c.Email() != alice {
		t.Error("the app needs the email to say who must log in again")
	}
	login(t, g, c, alice)
	if _, err := c.FindVault(t.Context()); err != nil {
		t.Error(err)
	}
}

func TestRetries(t *testing.T) {
	for name, tc := range map[string]struct {
		status, fails int
		reason        string
		wantTries     int
		want          error
	}{
		"429":          {429, 2, "", 3, nil},
		"500":          {500, 4, "", 5, nil},
		"rate limit":   {403, 1, "userRateLimitExceeded", 2, nil},
		"503 forever":  {503, 99, "", 5, errBusy},
		"400":          {400, 99, "badRequest", 1, nil},
		"403":          {403, 99, "insufficientFilePermissions", 1, nil},
		"not app file": {403, 99, "appNotAuthorizedToFile", 1, ErrNotFound},
		"401 forever":  {401, 99, "authError", 2, ErrRevoked},
	} {
		t.Run(name, func(t *testing.T) {
			g := newFakeGoogle(t)
			c, _ := newTestClient(t, g, t.TempDir())
			login(t, g, c, alice)
			f, err := c.Create(t.Context(), "x", KindVault, []byte("x"))
			if err != nil {
				t.Fatal(err)
			}
			var waits []time.Duration
			c.sleep = func(ctx context.Context, d time.Duration) error { waits = append(waits, d); return nil }
			var n atomic.Int32
			g.set(func() {
				g.before = func(w http.ResponseWriter, r *http.Request) bool {
					if int(n.Add(1)) > tc.fails {
						return false
					}
					w.Header().Set("Retry-After", "7")
					apiError(w, tc.status, tc.reason)
					return true
				}
			})
			_, err = c.Stat(t.Context(), f.ID)
			if int(n.Load()) != tc.wantTries {
				t.Errorf("%d tries, want %d", n.Load(), tc.wantTries)
			}
			if failed := tc.fails == 99; failed != (err != nil) || tc.want != nil && !errors.Is(err, tc.want) {
				t.Errorf("err %v", err)
			}
			noSecrets(t, err)
			for _, d := range waits {
				if d < 7*time.Second || d > maxDelay {
					t.Errorf("wait %v ignores Retry-After", d)
				}
			}
		})
	}
}

func TestBackoff(t *testing.T) {
	for try := 1; try < maxTries; try++ {
		lo := baseDelay << (try - 1)
		for range 100 {
			if d := backoff(try, 0); d < lo || d >= 2*lo {
				t.Fatalf("try %d: %v", try, d)
			}
		}
	}
	if d := backoff(1, time.Hour); d != maxDelay {
		t.Error(d)
	}
}

func TestRetryStopsWithContext(t *testing.T) {
	g := newFakeGoogle(t)
	c, _ := newTestClient(t, g, t.TempDir())
	login(t, g, c, alice)
	g.set(func() {
		g.before = func(w http.ResponseWriter, r *http.Request) bool { apiError(w, 503, ""); return true }
	})
	c.sleep = sleepCtx
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := c.FindVault(ctx); !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 3*time.Second {
		t.Error(err, time.Since(start))
	}
}

func TestOffline(t *testing.T) {
	g := newFakeGoogle(t)
	c, n := newTestClient(t, g, t.TempDir())
	login(t, g, c, alice)
	n.down.Store(true)
	if _, err := c.FindVault(t.Context()); err != ErrOffline {
		t.Error(err)
	}
	err := c.Login(t.Context(), g.browser(alice, nil))
	if !errors.Is(err, ErrOffline) || c.Email() != alice {
		t.Error(err)
	}
	noSecrets(t, err)
}

// The answer to a create gets lost: the retry must not make a second file.
func TestCreateRetryMakesOneFile(t *testing.T) {
	g := newFakeGoogle(t)
	c, _ := newTestClient(t, g, t.TempDir())
	login(t, g, c, alice)
	var once atomic.Bool
	g.set(func() {
		g.after = func(r *http.Request) {
			if r.Method == "POST" && once.CompareAndSwap(false, true) {
				panic(http.ErrAbortHandler)
			}
		}
	})
	f, err := c.Create(t.Context(), VaultFileName, KindVault, []byte("x"))
	if err != nil || len(g.vaults()) != 1 || g.vaults()[0].id != f.ID {
		t.Fatal(f, err, len(g.vaults()))
	}
	if !once.Load() || g.count("UPLOAD POST") != 2 {
		t.Error("nothing was retried")
	}
}

func TestDownloadLimit(t *testing.T) {
	g := newFakeGoogle(t)
	c, _ := newTestClient(t, g, t.TempDir())
	login(t, g, c, alice)
	g.set(func() {
		g.add("max-file", "v", alice, vaultTag, make([]byte, maxFileSize))
		g.add("big-file", "v", alice, vaultTag, make([]byte, maxFileSize+1))
	})
	if data, _, err := c.Download(t.Context(), "max-file"); err != nil || len(data) != maxFileSize {
		t.Error(len(data), err)
	}
	if _, _, err := c.Download(t.Context(), "big-file"); err != ErrTooLarge {
		t.Error(err)
	}
	if _, err := c.Update(t.Context(), "max-file", make([]byte, maxFileSize+1)); err != ErrTooLarge {
		t.Error(err)
	}
}
