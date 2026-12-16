package gdrive

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const (
	testClientID     = "client-1.apps.googleusercontent.com"
	testClientSecret = "S3CRET-client"
)

// fakeGoogle is the token endpoint and the part of Drive v3 we use.
type fakeGoogle struct {
	t   *testing.T
	srv *httptest.Server

	mu       sync.Mutex
	n        int
	clock    time.Time
	codes    map[string]fakeCode
	refresh  map[string]string // refresh token -> email
	access   map[string]string
	files    []*fakeFile
	log      []string // "METHOD path"
	reserved map[string]bool

	noRefresh bool
	scope     string
	// before runs outside the lock before each Drive request is handled and
	// may answer it by returning true.
	before func(w http.ResponseWriter, r *http.Request) bool
	// after runs once a request was handled, before its answer is sent.
	after func(r *http.Request)
}

type fakeCode struct{ email, challenge, redirect string }

type fakeFile struct {
	id, name, owner string
	props           map[string]string
	created         time.Time
	revs            [][]byte
	perms           map[string]string // permission id -> email
	trashed         bool
	version         int
}

func newFakeGoogle(t *testing.T) *fakeGoogle {
	g := &fakeGoogle{t: t, clock: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		codes: map[string]fakeCode{}, refresh: map[string]string{}, access: map[string]string{},
		reserved: map[string]bool{}, scope: scopeDriveFile}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /token", g.token)
	mux.HandleFunc("POST /revoke", g.revokeToken)
	mux.HandleFunc("/drive/v3/", g.drive)
	mux.HandleFunc("/upload/drive/v3/", g.drive)
	g.srv = httptest.NewServer(mux)
	t.Cleanup(g.srv.Close)
	return g
}

func (g *fakeGoogle) endpoints() endpoints {
	u := g.srv.URL
	return endpoints{auth: "https://accounts.test/auth", token: u + "/token", revoke: u + "/revoke",
		api: u + "/drive/v3", upload: u + "/upload/drive/v3"}
}

func (g *fakeGoogle) next(prefix string) string {
	g.n++
	return fmt.Sprintf("%s%06d", prefix, g.n)
}

func (g *fakeGoogle) count(prefix string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	n := 0
	for _, l := range g.log {
		if strings.HasPrefix(l, prefix) {
			n++
		}
	}
	return n
}

func (g *fakeGoogle) set(fn func()) {
	g.mu.Lock()
	defer g.mu.Unlock()
	fn()
}

func (g *fakeGoogle) token(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	r.ParseForm()
	g.log = append(g.log, "TOKEN "+r.Form.Get("grant_type"))
	fail := func(reason string) {
		w.WriteHeader(400)
		json.NewEncoder(w).Encode(map[string]string{"error": reason, "error_description": "detail " + r.Form.Get("code")})
	}
	if r.Form.Get("client_id") != testClientID || r.Form.Get("client_secret") != testClientSecret {
		fail("invalid_client")
		return
	}
	out := map[string]any{"expires_in": 3600, "scope": g.scope, "token_type": "Bearer"}
	email := ""
	switch r.Form.Get("grant_type") {
	case "authorization_code":
		code, ok := g.codes[r.Form.Get("code")]
		delete(g.codes, r.Form.Get("code"))
		sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
		if !ok || base64.RawURLEncoding.EncodeToString(sum[:]) != code.challenge || r.Form.Get("redirect_uri") != code.redirect {
			fail("invalid_grant")
			return
		}
		email = code.email
		if !g.noRefresh {
			rt := g.next("REFRESH-")
			g.refresh[rt] = email
			out["refresh_token"] = rt
		}
	case "refresh_token":
		var ok bool
		if email, ok = g.refresh[r.Form.Get("refresh_token")]; !ok {
			fail("invalid_grant")
			return
		}
	}
	at := g.next("ACCESS-")
	g.access[at] = email
	out["access_token"] = at
	json.NewEncoder(w).Encode(out)
}

// revokeToken behaves like Google: every token of the user dies.
func (g *fakeGoogle) revokeToken(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	r.ParseForm()
	g.log = append(g.log, "REVOKE")
	g.revokeAll(g.refresh[r.Form.Get("token")])
}

func (g *fakeGoogle) revokeAll(email string) {
	for _, m := range []map[string]string{g.refresh, g.access} {
		for k, v := range m {
			if v == email {
				delete(m, k)
			}
		}
	}
}

func apiError(w http.ResponseWriter, status int, reason string) {
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": status, "message": "raw google text",
		"errors": []map[string]string{{"reason": reason}}}})
}

func (g *fakeGoogle) drive(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/upload")
	path = strings.TrimPrefix(path, "/drive/v3")
	upload := strings.HasPrefix(r.URL.Path, "/upload")
	body, _ := io.ReadAll(r.Body)
	g.mu.Lock()
	line := r.Method + " " + path
	if upload {
		line = "UPLOAD " + r.Method
	} else if r.URL.Query().Get("alt") == "media" {
		line = "MEDIA"
	}
	g.log = append(g.log, line)
	email, ok := g.access[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
	before, after := g.before, g.after
	g.mu.Unlock()
	if !ok {
		apiError(w, 401, "authError")
		return
	}
	if before != nil && before(w, r) {
		return
	}
	rec := httptest.NewRecorder()
	g.mu.Lock()
	g.handle(rec, r, email, path, upload, body)
	g.mu.Unlock()
	if after != nil {
		after(r)
	}
	w.WriteHeader(rec.Code)
	w.Write(rec.Body.Bytes())
}

func (g *fakeGoogle) handle(w http.ResponseWriter, r *http.Request, email, path string, upload bool, body []byte) {
	q := r.URL.Query()
	parts := strings.Split(strings.Trim(path, "/"), "/")
	reply := func(v any) { json.NewEncoder(w).Encode(v) }
	switch {
	case path == "/about":
		reply(map[string]any{"user": map[string]string{"emailAddress": email}})
		return
	case path == "/files/generateIds":
		id := g.next("file-")
		g.reserved[id] = true
		reply(map[string]any{"ids": []string{id}})
		return
	case path == "/files" && r.Method == "GET":
		if q.Get("q") != "appProperties has { key='termipug' and value='vault' } and trashed = false and 'me' in owners" {
			g.t.Errorf("unexpected query %q", q.Get("q"))
		}
		if q.Get("pageToken") == "" { // an empty page that is not the last
			reply(map[string]any{"files": []any{}, "nextPageToken": "p2"})
			return
		}
		files := []any{}
		for _, f := range slices.Backward(g.files) { // unsorted on purpose
			if f.owner == email && !f.trashed && f.props["termipug"] == KindVault {
				files = append(files, f.resource(email))
			}
		}
		reply(map[string]any{"files": files})
		return
	case path == "/files" && r.Method == "POST" && upload:
		g.create(w, r, email, body)
		return
	}
	var f *fakeFile
	if len(parts) >= 2 && parts[0] == "files" {
		f = g.find(parts[1])
	}
	if f == nil || f.owner != email && !f.readable(email) {
		apiError(w, 404, "notFound")
		return
	}
	if r.Method != "GET" && f.owner != email {
		apiError(w, 403, "insufficientFilePermissions")
		return
	}
	switch {
	case len(parts) == 3 && r.Method == "POST":
		var p struct{ Type, Role, EmailAddress string }
		json.Unmarshal(body, &p)
		if p.Type != "user" || p.Role != "reader" || q.Get("sendNotificationEmail") != "true" {
			apiError(w, 400, "badRequest")
			return
		}
		id := "perm-" + p.EmailAddress[:strings.IndexByte(p.EmailAddress, '@')]
		f.perms[id] = p.EmailAddress
		f.version++
		reply(map[string]string{"id": id})
	case len(parts) == 4 && r.Method == "DELETE":
		if f.perms[parts[3]] == "" {
			apiError(w, 404, "notFound")
			return
		}
		delete(f.perms, parts[3])
		w.WriteHeader(204)
	case r.Method == "DELETE":
		g.remove(f.id)
		w.WriteHeader(204)
	case r.Method == "PATCH" && upload:
		f.revs = append(f.revs, body)
		f.version++
		reply(f.resource(email))
	case q.Get("alt") == "media":
		w.Write(f.revs[len(f.revs)-1])
	default:
		reply(f.resource(email))
	}
}

func (g *fakeGoogle) create(w http.ResponseWriter, r *http.Request, email string, body []byte) {
	_, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || r.URL.Query().Get("uploadType") != "multipart" {
		apiError(w, 400, "badRequest")
		return
	}
	var meta struct {
		ID, Name      string
		AppProperties map[string]string
	}
	mr := multipart.NewReader(bytes.NewReader(body), params["boundary"])
	p, err := mr.NextPart()
	if err == nil {
		err = json.NewDecoder(p).Decode(&meta)
	}
	if err == nil {
		p, err = mr.NextPart()
	}
	if err != nil || !g.reserved[meta.ID] {
		apiError(w, 400, "invalid")
		return
	}
	data, _ := io.ReadAll(p)
	if g.find(meta.ID) != nil {
		apiError(w, 409, "fileIdInUse")
		return
	}
	json.NewEncoder(w).Encode(g.add(meta.ID, meta.Name, email, meta.AppProperties, data).resource(email))
}

func (g *fakeGoogle) find(id string) *fakeFile {
	for _, f := range g.files {
		if f.id == id {
			return f
		}
	}
	return nil
}

func (g *fakeGoogle) remove(id string) {
	g.files = slices.DeleteFunc(g.files, func(f *fakeFile) bool { return f.id == id })
}

func (g *fakeGoogle) add(id, name, owner string, props map[string]string, data []byte) *fakeFile {
	g.clock = g.clock.Add(time.Second)
	f := &fakeFile{id: id, name: name, owner: owner, props: props, created: g.clock, revs: [][]byte{data}, perms: map[string]string{}, version: 1}
	g.files = append(g.files, f)
	return f
}

func (f *fakeFile) readable(email string) bool {
	for _, e := range f.perms {
		if e == email {
			return true
		}
	}
	return false
}

func (f *fakeFile) resource(viewer string) map[string]any {
	const layout = "2006-01-02T15:04:05.000Z"
	m := map[string]any{"id": f.id, "name": f.name, "version": fmt.Sprint(f.version), "trashed": f.trashed,
		"createdTime": f.created.Format(layout), "modifiedTime": f.created.Format(layout), "ownedByMe": f.owner == viewer}
	if f.owner == viewer {
		m["headRevisionId"] = fmt.Sprintf("rev-%d", len(f.revs))
	} else {
		m["md5Checksum"] = fmt.Sprintf("%x", sha256.Sum256(f.revs[len(f.revs)-1]))
	}
	return m
}

// vaults returns the live vault files, oldest first.
func (g *fakeGoogle) vaults() []*fakeFile {
	g.mu.Lock()
	defer g.mu.Unlock()
	var out []*fakeFile
	for _, f := range g.files {
		if f.props["termipug"] == KindVault && !f.trashed {
			out = append(out, f)
		}
	}
	return out
}

// value reads one item from the newest revision of the oldest vault file.
func (g *fakeGoogle) value(key string) string {
	g.t.Helper()
	fs := g.vaults()
	if len(fs) == 0 {
		return ""
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	var d fakeVaultFile
	if err := json.Unmarshal(fs[0].revs[len(fs[0].revs)-1], &d); err != nil {
		g.t.Error(err)
	}
	return d.Items[key].Value
}

// network is one computer's connection; it can be unplugged.
type network struct{ down atomic.Bool }

func (n *network) RoundTrip(r *http.Request) (*http.Response, error) {
	if n.down.Load() {
		return nil, errors.New("dial tcp: no route to host")
	}
	return http.DefaultTransport.RoundTrip(r)
}

func xor(b []byte) ([]byte, error) {
	out := make([]byte, len(b))
	for i := range b {
		out[i] = b[i] ^ 0x5a
	}
	return out, nil
}

func newTestClient(t *testing.T, g *fakeGoogle, dir string) (*Client, *network) {
	t.Helper()
	n := &network{}
	c, err := newClient(dir, xor, xor, &oauthConfig{testClientID, testClientSecret}, nil, g.endpoints(), n)
	if err != nil {
		t.Fatal(err)
	}
	c.sleep = func(ctx context.Context, d time.Duration) error { return ctx.Err() }
	return c, n
}

// browser plays the user: it checks the authorization URL and follows the
// redirect. edit may change the query of the redirect.
func (g *fakeGoogle) browser(email string, edit func(auth, redirect url.Values)) func(string) {
	return func(raw string) {
		u, err := url.Parse(raw)
		if err != nil {
			g.t.Error(err)
			return
		}
		q := u.Query()
		for k, want := range map[string]string{"client_id": testClientID, "response_type": "code", "scope": scopeDriveFile,
			"code_challenge_method": "S256", "access_type": "offline", "prompt": "consent"} {
			if q.Get(k) != want {
				g.t.Errorf("auth url: %s = %q, want %q", k, q.Get(k), want)
			}
		}
		if strings.Contains(raw, testClientSecret) {
			g.t.Error("client secret in the browser URL")
		}
		back := url.Values{"state": {q.Get("state")}, "scope": {scopeDriveFile}}
		g.set(func() {
			code := g.next("CODE-")
			g.codes[code] = fakeCode{email, q.Get("code_challenge"), q.Get("redirect_uri")}
			back.Set("code", code)
		})
		if edit != nil {
			edit(q, back)
		}
		get(g.t, q.Get("redirect_uri")+"/?"+back.Encode())
	}
}

func get(t *testing.T, u string) (int, string) {
	res, err := http.Get(u)
	if err != nil {
		t.Errorf("redirect: %v", err)
		return 0, ""
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

func login(t *testing.T, g *fakeGoogle, c *Client, email string) {
	t.Helper()
	if err := c.Login(t.Context(), g.browser(email, nil)); err != nil {
		t.Fatalf("login: %v", err)
	}
}

// fakeVault is a VaultStore whose content is readable. Like the real one it
// produces different bytes on every write and none on a merge without effect.
type fakeVault struct {
	mu       sync.Mutex
	id       string
	open     bool
	items    map[string]entry
	nonce    string
	onChange func()
	merging  func() // runs after each MergeRemote that succeeded
	merges   int
}

type entry struct {
	Value string
	At    int64
}

type fakeVaultFile struct {
	VaultID, Nonce string
	Items          map[string]entry
}

var (
	errFakeDifferent = errors.New("vault khác")
	errFakeCorrupt   = errors.New("file hỏng")
	tick             atomic.Int64
)

func TestMain(m *testing.M) {
	IsDifferentVault = func(err error) bool { return errors.Is(err, errFakeDifferent) }
	os.Exit(m.Run())
}

func newFakeVault(id string) *fakeVault {
	return &fakeVault{id: id, open: true, items: map[string]entry{}, nonce: rand.Text()}
}

func (v *fakeVault) set(fn func()) {
	v.mu.Lock()
	defer v.mu.Unlock()
	fn()
}

func (v *fakeVault) put(key, value string) {
	v.set(func() {
		v.items[key] = entry{value, tick.Add(1)}
		v.nonce = rand.Text()
	})
	v.changed()
}

func (v *fakeVault) changed() {
	var fn func()
	v.set(func() { fn = v.onChange })
	if fn != nil {
		fn()
	}
}

func (v *fakeVault) get(key string) (s string) {
	v.set(func() { s = v.items[key].Value })
	return s
}

func (v *fakeVault) ID() (id string) {
	v.set(func() { id = v.id })
	return id
}

func (v *fakeVault) IsOpen() (open bool) {
	v.set(func() { open = v.open })
	return open
}

func (v *fakeVault) Raw() ([]byte, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return json.Marshal(fakeVaultFile{v.id, v.nonce, v.items})
}

func (v *fakeVault) MergeRemote(raw []byte) (changedLocal, remoteStale bool, err error) {
	var d fakeVaultFile
	if json.Unmarshal(raw, &d) != nil {
		return false, false, errFakeCorrupt
	}
	if d.VaultID != v.ID() {
		return false, false, errFakeDifferent
	}
	var merging func()
	v.set(func() {
		v.merges++
		merging = v.merging
		for k, r := range d.Items {
			if l, ok := v.items[k]; !ok || r.At > l.At {
				v.items[k], changedLocal = r, true
			}
		}
		for k, l := range v.items {
			if r, ok := d.Items[k]; !ok || l.At > r.At {
				remoteStale = true
			}
		}
		if changedLocal {
			v.nonce = rand.Text()
		}
	})
	if changedLocal {
		v.changed()
	}
	if merging != nil {
		merging()
	}
	return changedLocal, remoteStale, nil
}
