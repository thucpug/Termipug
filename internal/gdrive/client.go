// Package gdrive signs in to Google, stores encrypted files in the user's
// Drive, shares them, and keeps the vault in sync. It talks to the REST API
// directly: the official SDK would add many megabytes to the exe.
//
// The only scope is drive.file, so Termipug sees nothing but the files it
// created and the files the user picked for it.
package gdrive

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"termipug/internal/i18n"
)

const tokenFile = "google.token"

type endpoints struct {
	auth, token, revoke string
	api, upload         string // Drive v3 base URLs without trailing slash
}

var googleEndpoints = endpoints{
	auth:   "https://accounts.google.com/o/oauth2/v2/auth",
	token:  "https://oauth2.googleapis.com/token",
	revoke: "https://oauth2.googleapis.com/revoke",
	api:    "https://www.googleapis.com/drive/v3",
	upload: "https://www.googleapis.com/upload/drive/v3",
}

// savedToken is what is kept on disk, encrypted. Access tokens live one hour
// and stay in memory only.
type savedToken struct {
	RefreshToken string `json:"refreshToken"`
	Email        string `json:"email"`
}

// Client is one Google account. It is safe for concurrent use.
type Client struct {
	dir                string
	protect, unprotect func([]byte) ([]byte, error)

	cfg    *oauthConfig // nil when no OAuth client is embedded
	cfgErr error
	ep     endpoints
	http   *http.Client

	// replaced by tests
	sleep        func(ctx context.Context, d time.Duration) error
	loginTimeout time.Duration

	refreshing chan struct{} // semaphore: one token refresh at a time

	mu     sync.Mutex
	saved  *savedToken // nil when logged out
	access string
	expiry time.Time
	gen    uint64 // grows on every login and logout
}

// New loads the stored login from dir, if there is one. protect and unprotect
// encrypt the token for the current Windows user.
func New(dir string, protect, unprotect func([]byte) ([]byte, error)) (*Client, error) {
	cfg, cfgErr := loadConfig(clientFS)
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.ResponseHeaderTimeout = 60 * time.Second
	return newClient(dir, protect, unprotect, cfg, cfgErr, googleEndpoints, tr)
}

// NewFake is New for tests of package main: rt answers every request in place
// of Google and nothing waits between retries. The OAuth client is made up, so
// it is of no use against the real Google. Only tests call it, so the linker
// leaves it out of the exe.
func NewFake(dir string, protect, unprotect func([]byte) ([]byte, error), rt http.RoundTripper) (*Client, error) {
	c, err := newClient(dir, protect, unprotect, &oauthConfig{ClientID: "fake", ClientSecret: "fake"}, nil, googleEndpoints, rt)
	if err == nil {
		c.sleep = func(ctx context.Context, _ time.Duration) error { return ctx.Err() }
	}
	return c, err
}

func newClient(dir string, protect, unprotect func([]byte) ([]byte, error), cfg *oauthConfig, cfgErr error, ep endpoints, rt http.RoundTripper) (*Client, error) {
	if protect == nil || unprotect == nil {
		return nil, errors.New("gdrive: protect and unprotect are required")
	}
	c := &Client{
		dir: dir, protect: protect, unprotect: unprotect,
		cfg: cfg, cfgErr: cfgErr, ep: ep,
		http:         &http.Client{Transport: rt, Timeout: 3 * time.Minute},
		sleep:        sleepCtx,
		loginTimeout: 5 * time.Minute,
		refreshing:   make(chan struct{}, 1),
	}
	blob, err := os.ReadFile(filepath.Join(dir, tokenFile))
	if errors.Is(err, fs.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return nil, errors.New(i18n.T("Không đọc được phiên đăng nhập Google đã lưu trên máy."))
	}
	// A token that cannot be decrypted (another Windows user, a copied
	// folder) is the same as no token: the user just logs in again.
	var t savedToken
	if plain, err := unprotect(blob); err == nil && json.Unmarshal(plain, &t) == nil && t.RefreshToken != "" {
		c.saved = &t
	}
	return c, nil
}

// Configured reports whether an OAuth client was embedded at build time.
func (c *Client) Configured() bool { return c.cfg != nil }

// LoggedIn reports whether a login is stored. Google may have revoked it; that
// shows up as ErrRevoked on the next call.
func (c *Client) LoggedIn() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg != nil && c.saved != nil
}

// Email is the address of the logged in account, "" when logged out.
func (c *Client) Email() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.saved == nil {
		return ""
	}
	return c.saved.Email
}

// storeLocked writes t to disk and only then makes it current.
func (c *Client) storeLocked(t savedToken, access string, expiry time.Time) error {
	fail := errors.New(i18n.T("Không lưu được phiên đăng nhập Google trên máy. Hãy kiểm tra ổ đĩa còn trống và thử lại."))
	plain, err := json.Marshal(t)
	if err != nil {
		return fail
	}
	blob, err := c.protect(plain)
	if err != nil {
		return fail
	}
	if err := writeAtomic(filepath.Join(c.dir, tokenFile), blob); err != nil {
		return fail
	}
	c.saved, c.access, c.expiry = &t, access, expiry
	return nil
}

// writeAtomic replaces path with data, or leaves the old file untouched.
func writeAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name()) // fails harmlessly after the rename
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	// On Windows an antivirus or indexer may hold the old file for a moment.
	for i := 0; ; i++ {
		if err = os.Rename(f.Name(), path); err == nil || i == 4 {
			return err
		}
		time.Sleep(20 * time.Millisecond << i)
	}
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
