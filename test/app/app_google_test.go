package main

import (
	"bytes"
	"context"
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
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"termipug/internal/gdrive"
	"termipug/internal/keystore"
	"termipug/internal/model"
	"termipug/internal/vault"
)

const (
	owner = "chu@example.com"
	lan   = "lan@example.com"
	minh  = "minh@example.com"
)

// ---- a fake Google ----

// fakeGoogle is the token endpoint and the part of Drive v3 the app uses. Like
// the drive.file scope, it hides a shared file until the user has picked it.
type fakeGoogle struct {
	t *testing.T

	mu      sync.Mutex
	n       int
	tokens  map[string]string // code, refresh and access tokens -> email
	granted map[string]bool   // email + " " + file id
	files   []*fakeFile
	picks   int
}

type fakeFile struct {
	id, name, owner, kind string
	data                  []byte
	rev                   int
	perms                 map[string]string // permission id -> email
	writers               map[string]bool   // emails that may change the content
}

func newFakeGoogle(t *testing.T) *fakeGoogle {
	return &fakeGoogle{t: t, tokens: map[string]string{}, granted: map[string]bool{}}
}

func (g *fakeGoogle) next(prefix string) string {
	g.n++
	return fmt.Sprintf("%s-%05d", prefix, g.n)
}

// browser plays a user signed in as email.
func (g *fakeGoogle) browser(email string) func(string) {
	return func(raw string) {
		u, err := url.Parse(raw)
		if err != nil {
			g.t.Error(err)
			return
		}
		q := u.Query()
		g.mu.Lock()
		code := g.next("code")
		g.tokens[code] = email
		back := url.Values{"state": {q.Get("state")}, "code": {code}}
		if q.Get("trigger_onepick") == "true" {
			g.picks++
			g.granted[email+" "+q.Get("file_ids")] = true
			back.Set("picked_file_ids", q.Get("file_ids"))
		}
		g.mu.Unlock()
		res, err := http.Get(q.Get("redirect_uri") + "/?" + back.Encode())
		if err != nil {
			return // the app gave up meanwhile
		}
		res.Body.Close()
	}
}

func refuse(w http.ResponseWriter, status int, reason string) {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"errors": []map[string]string{{"reason": reason}}}})
}

func (g *fakeGoogle) serve(w http.ResponseWriter, r *http.Request, body []byte) {
	g.mu.Lock()
	defer g.mu.Unlock()
	reply := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	if r.URL.Host == "oauth2.googleapis.com" {
		form, _ := url.ParseQuery(string(body))
		email := g.tokens[form.Get("code")+form.Get("refresh_token")]
		if email == "" {
			w.WriteHeader(400)
			reply(map[string]string{"error": "invalid_grant"})
			return
		}
		access, refresh := g.next("access"), g.next("refresh")
		g.tokens[access], g.tokens[refresh] = email, email
		reply(map[string]any{"access_token": access, "refresh_token": refresh, "expires_in": 3600})
		return
	}
	email := g.tokens[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
	if email == "" {
		refuse(w, 401, "authError")
		return
	}
	path := strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, "/upload"), "/drive/v3")
	switch {
	case path == "/about":
		reply(map[string]any{"user": map[string]string{"emailAddress": email}})
		return
	case path == "/files/generateIds":
		reply(map[string]any{"ids": []string{g.next("file")}})
		return
	case path == "/files" && r.Method == "GET":
		list := []any{}
		for _, f := range g.files {
			if f.owner == email && f.kind == gdrive.KindVault {
				list = append(list, f.resource(email))
			}
		}
		reply(map[string]any{"files": list})
		return
	case path == "/files":
		g.create(w, r, email, body)
		return
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	i := slices.IndexFunc(g.files, func(f *fakeFile) bool { return f.id == parts[1] })
	if i < 0 || !g.visible(g.files[i], email) {
		refuse(w, 404, "notFound")
		return
	}
	f := g.files[i]
	content := r.Method == "PATCH" && len(parts) == 2
	if r.Method != "GET" && f.owner != email && !(content && f.writers[email]) {
		refuse(w, 403, "insufficientFilePermissions")
		return
	}
	switch {
	case r.Method == "POST":
		var p struct{ EmailAddress, Role string }
		_ = json.Unmarshal(body, &p)
		if strings.HasPrefix(p.EmailAddress, "khong-co") {
			refuse(w, 400, "invalidSharingRequest")
			return
		}
		id := g.next("perm")
		f.perms[id] = p.EmailAddress
		f.writers[p.EmailAddress] = p.Role == "writer"
		reply(map[string]string{"id": id})
	case r.Method == "DELETE" && len(parts) == 4:
		if f.perms[parts[3]] == "" {
			refuse(w, 404, "notFound")
			return
		}
		delete(f.perms, parts[3])
		w.WriteHeader(204)
	case r.Method == "DELETE":
		g.files = slices.Delete(g.files, i, i+1)
		w.WriteHeader(204)
	case r.Method == "PATCH" && !content:
		var p struct{ Role string }
		_ = json.Unmarshal(body, &p)
		if f.perms[parts[3]] == "" {
			refuse(w, 404, "notFound")
			return
		}
		f.writers[f.perms[parts[3]]] = p.Role == "writer"
		reply(map[string]string{"id": parts[3]})
	case r.Method == "PATCH":
		f.data, f.rev = body, f.rev+1
		reply(f.resource(email))
	case r.URL.Query().Get("alt") == "media":
		_, _ = w.Write(f.data)
	default:
		reply(f.resource(email))
	}
}

func (g *fakeGoogle) create(w http.ResponseWriter, r *http.Request, email string, body []byte) {
	var meta struct {
		ID, Name      string
		AppProperties map[string]string
	}
	_, params, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	mr := multipart.NewReader(bytes.NewReader(body), params["boundary"])
	p, err := mr.NextPart()
	if err == nil {
		err = json.NewDecoder(p).Decode(&meta)
	}
	if err == nil {
		p, err = mr.NextPart()
	}
	if err != nil {
		g.t.Errorf("bad upload: %v", err)
		refuse(w, 400, "invalid")
		return
	}
	data, _ := io.ReadAll(p)
	f := &fakeFile{id: meta.ID, name: meta.Name, owner: email, kind: meta.AppProperties["termipug"], data: data, rev: 1, perms: map[string]string{}, writers: map[string]bool{}}
	g.files = append(g.files, f)
	_ = json.NewEncoder(w).Encode(f.resource(email))
}

func (g *fakeGoogle) visible(f *fakeFile, email string) bool {
	if f.owner == email {
		return true
	}
	for _, e := range f.perms {
		if e == email {
			return g.granted[email+" "+f.id]
		}
	}
	return false
}

func (f *fakeFile) resource(viewer string) map[string]any {
	return map[string]any{"id": f.id, "name": f.name, "headRevisionId": fmt.Sprint("rev-", f.rev),
		"createdTime": "2026-01-01T00:00:00Z", "modifiedTime": "2026-01-01T00:00:00Z", "ownedByMe": f.owner == viewer,
		"capabilities": map[string]bool{"canEdit": f.owner == viewer || f.writers[viewer]}}
}

// list returns copies of the files of one kind.
func (g *fakeGoogle) list(kind string) []fakeFile {
	g.mu.Lock()
	defer g.mu.Unlock()
	var out []fakeFile
	for _, f := range g.files {
		if f.kind == kind {
			out = append(out, *f)
		}
	}
	return out
}

// plant puts a share file of somebody on Drive that reader has picked before.
func (g *fakeGoogle) plant(from, reader string) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	id := g.next("file")
	g.files = append(g.files, &fakeFile{id: id, owner: from, kind: gdrive.KindShare, data: []byte("x"), rev: 1, perms: map[string]string{"p": reader}})
	g.granted[reader+" "+id] = true
	return id
}

func (g *fakeGoogle) pickCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.picks
}

// ---- computers ----

// pc is one computer with the app on it. Its network can be unplugged.
type pc struct {
	*App
	t       *testing.T
	g       *fakeGoogle
	dir     string
	changed atomic.Int32 // hosts:changed
	term    recorder

	down atomic.Bool
	mu   sync.Mutex
	hook func(r *http.Request) // before the request reaches Google
	done func(r *http.Request) // after it was answered
}

func (p *pc) RoundTrip(r *http.Request) (*http.Response, error) {
	var body []byte
	if r.Body != nil {
		body, _ = io.ReadAll(r.Body)
		r.Body.Close()
	}
	for _, secret := range []string{testPass, testMaster, "Game bi mat"} {
		if bytes.Contains(body, []byte(secret)) || strings.Contains(r.URL.String(), secret) {
			p.t.Errorf("%q sent in plain text", secret)
		}
	}
	p.mu.Lock()
	hook, done := p.hook, p.done
	p.mu.Unlock()
	if hook != nil {
		hook(r)
	}
	if err := r.Context().Err(); err != nil {
		return nil, err
	}
	if p.down.Load() {
		return nil, errors.New("dial tcp: no route to host")
	}
	w := httptest.NewRecorder()
	p.g.serve(w, r, body)
	if done != nil {
		done(r)
	}
	return w.Result(), nil
}

func (p *pc) on(hook, done func(r *http.Request)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.hook, p.done = hook, done
}

// newPC starts the app in dir, as a new process would.
func newPC(t *testing.T, g *fakeGoogle, email, dir string) *pc {
	t.Helper()
	p := &pc{t: t, g: g, dir: dir, App: newApp(filepath.Join(dir, "data"), filepath.Join(dir, "local"))}
	var err error
	p.drive, err = gdrive.NewFake(filepath.Join(p.localDir, "google"),
		func(b []byte) ([]byte, error) { return keystore.Protect(b, entropyGoogle) },
		func(b []byte) ([]byte, error) { return keystore.Unprotect(b, entropyGoogle) }, p)
	if err != nil {
		t.Fatal(err)
	}
	p.browse = g.browser(email)
	p.emit = func(name string, data ...any) {
		if name == "hosts:changed" {
			p.changed.Add(1)
		}
		p.term.emit(name, data...)
	}
	t.Cleanup(p.closeVault)
	return p
}

// loggedIn is a computer with its own vault, signed in and synced.
func loggedIn(t *testing.T, g *fakeGoogle, email string) *pc {
	t.Helper()
	p := newPC(t, g, email, t.TempDir())
	p.create(testMaster, true)
	p.must(p.GoogleLogin())
	p.sync()
	return p
}

func (p *pc) must(err error) {
	p.t.Helper()
	if err != nil {
		p.t.Fatal(err)
	}
}

func (p *pc) create(password string, remember bool) {
	p.t.Helper()
	_, err := p.CreateVault(password, remember)
	p.must(err)
}

func (p *pc) sync() {
	p.t.Helper()
	if err := p.SyncNow(); err != nil {
		p.t.Fatalf("sync: %v", err)
	}
}

func (p *pc) hostNames() string {
	p.t.Helper()
	l, err := p.List()
	p.must(err)
	names := []string{}
	for _, h := range l.Hosts {
		names = append(names, h.Name)
	}
	return strings.Join(names, ",")
}

// add saves a host and returns it.
func (p *pc) add(name, group string, auth model.AuthKind) HostView {
	p.t.Helper()
	h, err := p.SaveHost(HostInput{Name: name, Addr: "203.0.113.5", User: "root", GroupIDs: []string{group}, Auth: auth, Password: pw(testPass)})
	p.must(err)
	return h
}

func (p *pc) rename(h HostView, name string) {
	p.t.Helper()
	_, err := p.SaveHost(HostInput{ID: h.ID, Name: name, Addr: h.Addr, Port: h.Port, User: h.User, GroupIDs: h.GroupIDs, Auth: h.Auth})
	p.must(err)
}

// logged counts the log entries with text in their title or result.
func (p *pc) logged(text string) (n int) {
	list, _ := p.Logs()
	for _, e := range list {
		if strings.Contains(e.Title, text) || strings.Contains(e.Result, text) {
			n++
		}
	}
	return n
}

// refreshed syncs p, after which the worker looks at shared groups, until ok.
func (p *pc) refreshed(what string, ok func() bool) {
	p.t.Helper()
	p.sync()
	eventually(p.t, what, ok)
}

// uploaded says whether the worker is done with the group.
func (p *pc) uploaded(group string) func() bool {
	return func() bool {
		id := ""
		_ = p.store.View(func(d *model.Data) error {
			if s := find(d.Shares, group); s != nil {
				id = s.FileID
			}
			return nil
		})
		p.App.mu.Lock()
		defer p.App.mu.Unlock()
		return id != "" && p.revisions[id] != ""
	}
}

// shareAll shares every host of the group for viewing.
func (p *pc) shareAll(group, email string) (ShareInfo, error) {
	return p.ShareGroup(group, email, p.hostIDs(group), false)
}

func (p *pc) hostIDs(group string) (ids []string) {
	l, _ := p.List() // empty while the vault is locked
	for _, h := range l.Hosts {
		if slices.Contains(h.GroupIDs, group) {
			ids = append(ids, h.ID)
		}
	}
	return ids
}

// stall makes the first request matching want wait until its context ends or
// release is called. reached is closed when it got there.
func (p *pc) stall(want func(r *http.Request) bool) (reached chan struct{}, release func()) {
	reached = make(chan struct{})
	free := make(chan struct{})
	var once atomic.Bool
	p.on(func(r *http.Request) {
		if want(r) && once.CompareAndSwap(false, true) {
			close(reached)
			select {
			case <-r.Context().Done():
			case <-free:
			}
		}
	}, nil)
	return reached, sync.OnceFunc(func() { close(free) })
}

// failFrom unplugs the network at the first request matching want.
func (p *pc) failFrom(want func(r *http.Request) bool) {
	p.on(func(r *http.Request) {
		if want(r) {
			p.down.Store(true)
		}
	}, nil)
}

func (p *pc) online() {
	p.on(nil, nil)
	p.down.Store(false)
}

func isMedia(r *http.Request) bool { return r.URL.Query().Get("alt") == "media" }

func isCall(method, part string) func(*http.Request) bool {
	return func(r *http.Request) bool { return r.Method == method && strings.Contains(r.URL.Path, part) }
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(15 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("never happened: " + what)
		}
	}
}

// within panics when fn hangs, which prints all stacks.
func within(what string, fn func()) {
	done := make(chan struct{})
	go func() { defer close(done); fn() }()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		panic("hangs: " + what)
	}
}

func isOffline(err error) bool { return errors.Is(err, gdrive.ErrOffline) }

// ---- one user ----

func TestGoogleTwoComputers(t *testing.T) {
	g := newFakeGoogle(t)
	a := newPC(t, g, owner, t.TempDir())
	a.create(testMaster, true)
	h := a.add("Game bi mat", "", model.AuthPassword)
	a.must(a.GoogleLogin()) // syncs by itself
	eventually(t, "vault on Drive", func() bool { return len(g.list(gdrive.KindVault)) == 1 })
	eventually(t, "idle", func() bool {
		s := a.Status().Sync
		return s.State == "idle" && s.Email == owner && s.LastSync > 0
	})

	b := newPC(t, g, owner, t.TempDir())
	if b.Status().State != "new" {
		t.Fatal(b.Status())
	}
	r, err := b.GoogleRestore()
	if err != nil || !r.Found || r.Email != owner || b.Status().State != "locked" {
		t.Fatalf("restore: %+v %v %+v", r, err, b.Status())
	}
	if _, err := b.GoogleRestore(); err == nil {
		t.Fatal("restored over an existing vault")
	}
	if b.Unlock("sai mat khau", false, true) == nil {
		t.Fatal("wrong password accepted")
	}
	b.must(b.Unlock(testMaster, false, true))
	if got, err := b.RevealPassword(h.ID); err != nil || got != testPass || b.hostNames() != "Game bi mat" {
		t.Fatalf("%q %v %s", got, err, b.hostNames())
	}

	// Edits both ways; the interface is told about what a sync brings in.
	b.rename(h, "Ten moi")
	b.sync()
	n := a.changed.Load()
	a.sync()
	if a.hostNames() != "Ten moi" || a.changed.Load() == n {
		t.Fatalf("a has %s, %d events", a.hostNames(), a.changed.Load()-n)
	}
	if got, _ := a.RevealPassword(h.ID); got != testPass {
		t.Fatal("password lost by the edit")
	}
	a.add("Them", "", model.AuthMachine)
	a.must(a.DeleteHost(h.ID))
	b.add("Cua b", "", model.AuthPassword)
	a.sync()
	b.sync()
	a.sync()
	if a.hostNames() != "Cua b,Them" || b.hostNames() != "Cua b,Them" {
		t.Fatalf("a %s, b %s", a.hostNames(), b.hostNames())
	}

	// The new master password travels too, and the remembered key still fits.
	a.must(a.ChangePassword(testMaster, "mat-khau-moi-456"))
	a.sync()
	b.sync()
	b.closeVault()
	b = newPC(t, g, owner, b.dir)
	b.unlockRemembered()
	if b.Status().State != "open" || b.hostNames() != "Cua b,Them" {
		t.Fatal("remembered key lost")
	}
	b.must(b.Lock())
	if b.Unlock(testMaster, false, false) == nil {
		t.Fatal("old password still works")
	}
	b.must(b.Unlock("mat-khau-moi-456", false, false))

	c := newPC(t, g, lan, t.TempDir())
	if r, err := c.GoogleRestore(); err != nil || r.Found || r.Email != lan || c.Status().State != "new" {
		t.Fatalf("restore without a vault: %+v %v", r, err)
	}
}

func TestLinkForeign(t *testing.T) {
	g := newFakeGoogle(t)
	a := loggedIn(t, g, owner)
	a.add("Cua a", "", model.AuthPassword)
	a.sync()

	const other = "mat-khau-khac-789"
	c := newPC(t, g, owner, t.TempDir())
	c.create(other, true)
	c.add("Cua c", "", model.AuthPassword)
	rec, err := c.log.Begin("Phien cu", "", "root@x", true)
	c.must(err)
	_, _ = rec.Write([]byte("noi dung cu\r\n"))
	_ = rec.End(true, "Xong")
	readOld := func(p *pc) {
		t.Helper()
		list, err := p.Logs()
		i := slices.IndexFunc(list, func(e LogView) bool { return e.Title == "Phien cu" })
		if err != nil || i < 0 {
			t.Fatalf("old log gone: %v %+v", err, list)
		}
		if text, err := p.ReadLog(list[i].ID); err != nil || !strings.Contains(text, "noi dung cu") {
			t.Fatalf("old log: %q %v", text, err)
		}
	}

	c.must(c.GoogleLogin())
	eventually(t, "foreign", func() bool { return c.Status().Sync.State == "foreign" })
	if len(g.list(gdrive.KindVault)) != 1 {
		t.Fatal("a second vault was uploaded")
	}
	if err := c.LinkForeign("sai mat khau"); !errors.Is(err, vault.ErrWrongSecret) {
		t.Fatalf("wrong password: %v", err)
	}
	c.down.Store(true)
	if err := c.LinkForeign(testMaster); !isOffline(err) {
		t.Fatalf("offline: %v", err)
	}
	c.online()
	if c.hostNames() != "Cua c" {
		t.Fatal(c.hostNames())
	}
	readOld(c)

	c.must(c.LinkForeign(testMaster))
	if c.hostNames() != "Cua a,Cua c" || c.Status().Sync.State != "idle" {
		t.Fatalf("%s %+v", c.hostNames(), c.Status().Sync)
	}
	readOld(c)
	a.sync()
	if a.hostNames() != "Cua a,Cua c" {
		t.Fatal(a.hostNames())
	}

	c.closeVault()
	d := newPC(t, g, owner, c.dir)
	d.unlockRemembered()
	if d.Status().State != "open" || d.hostNames() != "Cua a,Cua c" {
		t.Fatal("the remembered key was not renewed")
	}
	readOld(d)
	d.must(d.Lock())
	if d.Unlock(other, false, false) == nil {
		t.Fatal("password of the old vault still works")
	}
	d.must(d.Unlock(testMaster, false, false))
	readOld(d)
}

// The switch is done once the vault is adopted; a network that fails right
// after it must not look like a failure of the whole thing.
func TestLinkForeignThenOffline(t *testing.T) {
	g := newFakeGoogle(t)
	a := loggedIn(t, g, owner)
	a.add("Cua a", "", model.AuthPassword)
	a.sync()
	c := newPC(t, g, owner, t.TempDir())
	c.create("mat-khau-khac-789", false)
	c.must(c.GoogleLogin())
	eventually(t, "foreign", func() bool { return c.Status().Sync.State == "foreign" })
	c.on(nil, func(r *http.Request) {
		if isMedia(r) {
			c.down.Store(true)
		}
	})
	c.must(c.LinkForeign(testMaster))
	if c.hostNames() != "Cua a" || c.Status().Sync.State != "offline" || c.remembered() {
		t.Fatalf("%s %+v", c.hostNames(), c.Status().Sync)
	}
}

// ---- sharing ----

// shareSetup is an owner with a group of one host that can be shared and one
// that logs in with the key of the computer.
func shareSetup(t *testing.T, g *fakeGoogle) (o *pc, group string, h HostView) {
	t.Helper()
	o = loggedIn(t, g, owner)
	gv, err := o.SaveGroup("", "Game")
	o.must(err)
	h = o.add("Chung", gv.ID, model.AuthPassword)
	o.add("Rieng", gv.ID, model.AuthMachine)
	o.add("Ngoai nhom", "", model.AuthPassword)
	o.sync()
	return o, gv.ID, h
}

func openShared(t *testing.T, g *fakeGoogle, code string) (model.SharePayload, error) {
	t.Helper()
	id, key, err := vault.DecodeShareCode(code)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range g.list(gdrive.KindShare) {
		if f.id == id {
			return vault.OpenShare(f.data, key)
		}
	}
	return model.SharePayload{}, gdrive.ErrNotFound
}

// sharedAs says whether the file of code holds just one host with that name.
func sharedAs(t *testing.T, g *fakeGoogle, code, name string) func() bool {
	return func() bool {
		p, _ := openShared(t, g, code)
		return len(p.Hosts) == 1 && p.Hosts[0].Name == name
	}
}

func TestSharing(t *testing.T) {
	g := newFakeGoogle(t)
	o, group, h := shareSetup(t, g)
	info, err := o.shareAll(group, "Lan@Example.com ")
	if err != nil || info.Code == "" || len(info.Recipients) != 1 || info.Recipients[0].Email != lan {
		t.Fatalf("%+v %v", info, err)
	}
	if len(info.BlockedHosts) != 1 || info.BlockedHosts[0].Name != "Rieng" {
		t.Fatalf("blocked: %+v", info.BlockedHosts)
	}
	for _, bad := range []string{lan, owner, "khong phai email"} {
		if _, err := o.shareAll(group, bad); err == nil {
			t.Errorf("shared with %q", bad)
		}
	}
	p, err := openShared(t, g, info.Code)
	if err != nil || len(p.Hosts) != 1 || p.Hosts[0].Name != "Chung" || p.Owner != owner {
		t.Fatalf("file: %+v %v", p, err)
	}

	l := loggedIn(t, g, lan)
	l.must(l.JoinShare(info.Code))
	if g.pickCount() != 1 || l.hostNames() != "Chung" {
		t.Fatalf("%d picks, hosts %s", g.pickCount(), l.hostNames())
	}
	list, _ := l.List()
	if pass, err := l.RevealPassword(list.Hosts[0].ID); pass != testPass || err != nil || !list.Hosts[0].ReadOnly || list.Groups[0].SharedBy != owner {
		t.Fatalf("%v %+v", err, list)
	}
	if err := o.JoinShare(info.Code); err == nil {
		t.Fatal("the owner joined their own group")
	}

	// An edit of the owner arrives by itself.
	o.rename(h, "Doi ten")
	o.refreshed("upload", sharedAs(t, g, info.Code, "Doi ten"))
	n := l.changed.Load()
	l.refreshed("edit received", func() bool { return l.hostNames() == "Doi ten" })
	if l.changed.Load() == n {
		t.Error("the interface was not told")
	}

	// A second recipient, who uses the downloaded file first.
	both, err := o.shareAll(group, minh)
	if err != nil || both.Code != info.Code || len(both.Recipients) != 2 {
		t.Fatalf("%+v %v", both, err)
	}
	m := loggedIn(t, g, minh)
	file := filepath.Join(t.TempDir(), "Termipug - Game")
	m.must(os.WriteFile(file, g.list(gdrive.KindShare)[0].data, 0o600))
	m.ask.open = func(string) (string, error) { return "", nil }
	if m.ImportShareFile(both.Code) == nil {
		t.Error("cancelling the file dialog looks like success")
	}
	m.ask.open = func(string) (string, error) { return file, nil }
	m.must(m.ImportShareFile(both.Code))
	m.pullInboxes(context.Background()) // "not found" for a file that was never picked
	if m.hostNames() != "Doi ten" {
		t.Fatalf("imported group: %q", m.hostNames())
	}
	m.must(m.JoinShare(both.Code))
	m.pullInboxes(context.Background())

	// Remove one of the two.
	one, err := o.Unshare(group, lan)
	if err != nil || one.Code == info.Code || len(one.Recipients) != 1 || one.Recipients[0].Email != minh {
		t.Fatalf("%+v %v", one, err)
	}
	if _, err := openShared(t, g, info.Code); !errors.Is(err, vault.ErrWrongSecret) {
		t.Fatalf("the old code still opens the file: %v", err)
	}
	if again, err := o.Unshare(group, lan); err != nil || again.Code != one.Code {
		t.Fatalf("a second click changed the code once more: %v", err)
	}
	l.refreshed("lan loses the group", func() bool { return l.hostNames() == "" })
	if err := l.JoinShare(one.Code); err == nil {
		t.Fatal("removed, but still let in")
	}
	m.refreshed("minh is told to get a new code", func() bool { return m.logged("Cần mã chia sẻ mới") == 1 })
	if m.hostNames() != "Doi ten" {
		t.Fatal("minh lost the group")
	}
	if err := m.JoinShare(info.Code); !errors.Is(err, vault.ErrWrongSecret) {
		t.Fatalf("old code: %v", err)
	}
	picks := g.pickCount()
	m.must(m.JoinShare(one.Code))
	if g.pickCount() != picks {
		t.Error("had to pick a file that was picked before")
	}
	o.rename(h, "Lan nua")
	o.refreshed("upload", sharedAs(t, g, one.Code, "Lan nua"))
	m.refreshed("update after the new code", func() bool { return m.hostNames() == "Lan nua" })

	// Stop completely.
	if err := o.DeleteGroup(group); err == nil {
		t.Fatal("deleted a shared group")
	}
	none, err := o.Unshare(group, "")
	if err != nil || none.Code != "" || len(none.Recipients) != 0 || len(g.list(gdrive.KindShare)) != 0 {
		t.Fatalf("%+v %v", none, err)
	}
	m.refreshed("minh loses the group", func() bool { return m.hostNames() == "" })
	eventually(t, "minh is told why", func() bool { return m.logged("đã ngừng chia sẻ") == 1 })

	// Sharing once more starts from scratch.
	second, err := o.shareAll(group, lan)
	if err != nil || second.Code == one.Code || len(second.Recipients) != 1 {
		t.Fatalf("%+v %v", second, err)
	}
	if l.JoinShare(one.Code) == nil {
		t.Fatal("an old code works again")
	}
	l.must(l.JoinShare(second.Code))
	_, err = o.Unshare(group, "")
	o.must(err)
	o.must(o.DeleteGroup(group))
}

// An invitation that fails must leave neither a file nor a group that cannot
// be deleted because it "is shared".
func TestFailedInvitationLeavesNothing(t *testing.T) {
	g := newFakeGoogle(t)
	o, group, _ := shareSetup(t, g)
	if _, err := o.shareAll(group, "khong-co@example.com"); err == nil {
		t.Fatal("no error")
	}
	if n := len(g.list(gdrive.KindShare)); n != 0 {
		t.Errorf("%d files left", n)
	}
	// The network breaks between creating the file and inviting.
	o.failFrom(isCall("POST", "/permissions"))
	if _, err := o.shareAll(group, lan); !isOffline(err) {
		t.Fatalf("%v", err)
	}
	o.online()
	if l, _ := o.List(); l.Groups[0].Shared {
		t.Fatal("shown as shared")
	}
	if info, err := o.shareAll(group, lan); err != nil || len(info.Recipients) != 1 {
		t.Fatalf("second try: %+v %v", info, err)
	}
	_, err := o.Unshare(group, "")
	o.must(err)
	o.failFrom(isCall("POST", "/permissions"))
	if _, err := o.shareAll(group, lan); !isOffline(err) {
		t.Fatalf("%v", err)
	}
	o.must(o.DeleteGroup(group))
}

func TestSharingOffline(t *testing.T) {
	g := newFakeGoogle(t)
	fresh := newPC(t, g, lan, t.TempDir())
	fresh.down.Store(true)
	if _, err := fresh.GoogleRestore(); !isOffline(err) {
		t.Errorf("restore: %v", err)
	}
	if err := fresh.GoogleLogin(); !isOffline(err) || fresh.drive.LoggedIn() {
		t.Errorf("login: %v", err)
	}

	o, group, h := shareSetup(t, g)
	o.down.Store(true)
	if _, err := o.shareAll(group, lan); !isOffline(err) {
		t.Errorf("share: %v", err)
	}
	if err := o.SyncNow(); !isOffline(err) || o.Status().Sync.State != "offline" {
		t.Errorf("sync: %v", err)
	}
	o.online()
	_, err := o.shareAll(group, lan)
	o.must(err)
	info, err := o.shareAll(group, minh)
	o.must(err)

	l := loggedIn(t, g, lan)
	l.down.Store(true)
	if err := l.JoinShare(info.Code); !isOffline(err) || l.hostNames() != "" {
		t.Errorf("join: %v", err)
	}
	l.online()
	l.must(l.JoinShare(info.Code))
	l.pullInboxes(context.Background())
	l.down.Store(true)
	l.pullInboxes(context.Background())
	if l.hostNames() != "Chung" {
		t.Error("a group vanished because the network did")
	}

	o.down.Store(true)
	if _, err := o.Unshare(group, lan); !isOffline(err) {
		t.Errorf("unshare: %v", err)
	}
	if now, _ := o.ShareInfo(group); now.Code != info.Code || len(now.Recipients) != 2 {
		t.Errorf("unshare changed something offline: %+v", now)
	}
	o.online()

	// Removed, but the new file does not get through: it follows later.
	o.failFrom(isCall("PATCH", "/upload/"))
	now, err := o.Unshare(group, lan)
	if err != nil || now.Code == info.Code || len(now.Recipients) != 1 {
		t.Fatalf("%+v %v", now, err)
	}
	if p, err := openShared(t, g, now.Code); err == nil {
		t.Fatalf("the upload was not stopped: %+v", p)
	}
	o.online()
	o.refreshed("new file", sharedAs(t, g, now.Code, "Chung"))
	o.rename(h, "Sau do")
	o.refreshed("upload", sharedAs(t, g, now.Code, "Sau do"))

	o.down.Store(true)
	if _, err := o.Unshare(group, ""); !isOffline(err) {
		t.Errorf("unshare all: %v", err)
	}
	if now, _ := o.ShareInfo(group); len(now.Recipients) != 1 {
		t.Error("shown as stopped although nothing happened")
	}
	if err := o.GoogleLogout(); err != nil {
		t.Errorf("logout must work offline: %v", err)
	}
}

// Signing in with another account must not look like "everybody stopped
// sharing", nor may "not found" be taken for "already stopped".
func TestAnotherAccount(t *testing.T) {
	g := newFakeGoogle(t)
	o, group, _ := shareSetup(t, g)
	info, err := o.shareAll(group, lan)
	o.must(err)
	l := loggedIn(t, g, lan)
	l.must(l.JoinShare(info.Code))
	l.pullInboxes(context.Background())

	l.browse = g.browser("lan.viec@example.com")
	l.must(l.GoogleLogin())
	l.sync()
	l.pullInboxes(context.Background())
	if l.hostNames() != "Chung" {
		t.Fatal("received group deleted after signing in with another account")
	}
	l.browse = g.browser(lan)
	l.must(l.GoogleLogin())

	o.browse = g.browser("chu.viec@example.com")
	o.must(o.GoogleLogin())
	for _, email := range []string{lan, ""} {
		if _, err := o.Unshare(group, email); err == nil || !strings.Contains(err.Error(), owner) {
			t.Fatalf("unshare %q from the wrong account: %v", email, err)
		}
	}
	if _, err := o.shareAll(group, minh); err == nil {
		t.Fatal("shared from the wrong account")
	}
	if f := g.list(gdrive.KindShare); len(f) != 1 || len(f[0].perms) != 1 {
		t.Fatalf("%+v", f)
	}
	o.browse = g.browser(owner)
	o.must(o.GoogleLogin())
	_, err = o.Unshare(group, "")
	o.must(err)
	l.refreshed("the group disappears for the right account", func() bool { return l.hostNames() == "" })
}

// One computer deletes the group while another one shares it.
func TestDeletedGroupStopsBeingShared(t *testing.T) {
	g := newFakeGoogle(t)
	o, group, _ := shareSetup(t, g)
	o2 := newPC(t, g, owner, t.TempDir())
	_, err := o2.GoogleRestore()
	o2.must(err)
	o2.must(o2.Unlock(testMaster, false, false))
	o2.sync()
	_, err = o.shareAll(group, lan)
	o.must(err)
	o2.must(o2.DeleteGroup(group))
	o.sync()
	o2.refreshed("file deleted", func() bool { return len(g.list(gdrive.KindShare)) == 0 })
	eventually(t, "logged", func() bool { return o2.logged("Ngừng chia sẻ một nhóm đã xóa") == 1 })
}

func TestSameSyncProblemIsLoggedOnce(t *testing.T) {
	g := newFakeGoogle(t)
	a := loggedIn(t, g, owner)
	g.mu.Lock()
	g.files[0].data = []byte("hong")
	g.files[0].rev++
	g.mu.Unlock()
	for range 3 {
		if a.SyncNow() == nil {
			t.Fatal("a broken file was accepted")
		}
	}
	if n := a.logged("Đồng bộ Google Drive"); n != 1 {
		t.Errorf("%d entries", n)
	}
}

// ---- things running at the same time ----

func snapshot(dir string) map[string]string {
	m := map[string]string{}
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if st, err := d.Info(); err == nil {
				b, _ := os.ReadFile(path)
				m[path] = fmt.Sprint(st.ModTime().UnixNano(), " ", string(b))
			}
		}
		return nil
	})
	return m
}

func TestLockWhileGoogleIsBusy(t *testing.T) {
	for name, tc := range map[string]struct {
		want   func(*http.Request) bool
		shared bool // the group is shared with lan before
		run    func(o *pc, group string, h HostView) error
	}{
		"sync": {isCall("PATCH", "/upload/"), false, func(o *pc, _ string, h HostView) error {
			o.rename(h, "x")
			return o.SyncNow()
		}},
		"share, creating": {isCall("POST", "/upload/"), false, func(o *pc, group string, _ HostView) error {
			_, err := o.shareAll(group, lan)
			return err
		}},
		"share, inviting": {isCall("POST", "/permissions"), false, func(o *pc, group string, _ HostView) error {
			_, err := o.shareAll(group, lan)
			return err
		}},
		"unshare": {isCall("DELETE", "/permissions"), true, func(o *pc, group string, _ HostView) error {
			_, err := o.Unshare(group, lan)
			return err
		}},
		"background upload": {isCall("PATCH", "/upload/"), true, func(o *pc, _ string, h HostView) error {
			o.rename(h, "x")
			o.shares.kick()
			return errors.New("runs in the background")
		}},
		"background download": {isMedia, false, func(o *pc, _ string, _ HostView) error {
			in := model.Inbox{Meta: model.Meta{ID: "in"}, FileID: o.g.plant(lan, owner), Key: newShareKey()}
			o.must(o.store.Update(func(d *model.Data) error { d.Inboxes = append(d.Inboxes, in); return nil }))
			o.shares.kick()
			return errors.New("runs in the background")
		}},
		"join": {isMedia, false, func(o *pc, _ string, _ HostView) error {
			return o.JoinShare(vault.EncodeShareCode(o.g.plant(lan, owner), newShareKey()))
		}},
		"login":        {isCall("GET", "/about"), false, func(o *pc, _ string, _ HostView) error { return o.GoogleLogin() }},
		"link foreign": {isMedia, false, func(o *pc, _ string, _ HostView) error { return o.LinkForeign(testMaster) }},
	} {
		t.Run(name, func(t *testing.T) {
			g := newFakeGoogle(t)
			o, group, h := shareSetup(t, g)
			if tc.shared {
				_, err := o.shareAll(group, lan)
				o.must(err)
				o.refreshed("settled", o.uploaded(group))
			}
			reached, release := o.stall(tc.want)
			defer release()
			result := make(chan error, 1)
			go func() { result <- tc.run(o, group, h) }()
			within(name+" reaches Google", func() { <-reached })
			within("Lock", func() {
				if err := o.Lock(); err != nil {
					t.Error(err)
				}
			})
			before := snapshot(o.dir)
			if o.Status().State != "locked" || o.remembered() {
				t.Fatal("not locked")
			}
			within(name, func() {
				if err := <-result; err == nil {
					t.Error("reported success")
				} else if strings.Contains(err.Error(), "context") {
					t.Errorf("not for users: %v", err)
				}
			})
			time.Sleep(50 * time.Millisecond)
			for path, content := range snapshot(o.dir) {
				if before[path] != content {
					t.Errorf("%s was written after the vault was locked", path)
				}
			}
			// Everything starts again, and nothing half done is left.
			o.online()
			o.must(o.Unlock(testMaster, false, false))
			o.sync()
			if strings.HasPrefix(name, "share") {
				if n := len(g.list(gdrive.KindShare)); n != 0 {
					t.Errorf("%d files left on Drive", n)
				}
			}
		})
	}
}

// Locking in the middle of LinkForeign, right after the other vault was
// adopted: the logs must stay readable and the computer must be forgotten.
func TestLockDuringLinkForeign(t *testing.T) {
	g := newFakeGoogle(t)
	loggedIn(t, g, owner)
	c := newPC(t, g, owner, t.TempDir())
	c.create("mat-khau-khac-789", true)
	c.must(c.GoogleLogin())
	eventually(t, "foreign", func() bool { return c.Status().Sync.State == "foreign" })
	c.event("vault", "Viec cu", "", true)

	locked := make(chan error, 1)
	var once sync.Once
	c.store.OnChange(func() { // runs inside AdoptForeign, after the new vault is on the disk
		once.Do(func() {
			go func() { locked <- c.Lock() }()
			time.Sleep(100 * time.Millisecond)
		})
	})
	within("LinkForeign and Lock", func() {
		_ = c.LinkForeign(testMaster)
		if err := <-locked; err != nil {
			t.Error(err)
		}
	})
	if c.Status().State != "locked" || c.remembered() {
		t.Fatal("still remembered after Lock")
	}
	c.must(c.Unlock(testMaster, false, false))
	if c.logged("Viec cu") != 1 {
		t.Fatal("the old logs are lost")
	}
}

// A slow background upload must not make the user's own action fail.
func TestUserActionGoesBeforeBackgroundUpload(t *testing.T) {
	g := newFakeGoogle(t)
	o, group, h := shareSetup(t, g)
	info, err := o.shareAll(group, lan)
	o.must(err)
	o.refreshed("settled", o.uploaded(group))
	reached, release := o.stall(isCall("PATCH", "/"+g.list(gdrive.KindShare)[0].id))
	defer release()
	o.rename(h, "Dang tai")
	o.sync()
	within("upload", func() { <-reached })
	within("ShareGroup", func() {
		if _, err := o.shareAll(group, minh); err != nil {
			t.Error(err)
		}
	})
	eventually(t, "the upload is repeated", sharedAs(t, g, info.Code, "Dang tai"))
}

func TestOneGoogleFlowAtATimeAndCancel(t *testing.T) {
	g := newFakeGoogle(t)
	a := newPC(t, g, owner, t.TempDir())
	opened := make(chan struct{})
	a.browse = func(string) { close(opened) } // the user does nothing
	result := make(chan error, 1)
	go func() { result <- a.GoogleLogin() }()
	<-opened
	if _, err := a.GoogleRestore(); err == nil || !strings.Contains(err.Error(), "thao tác Google khác") {
		t.Fatalf("second flow: %v", err)
	}
	a.CancelGoogle()
	within("cancel", func() {
		if err := <-result; err == nil || !strings.Contains(err.Error(), "Đã hủy") {
			t.Errorf("%v", err)
		}
	})
	a.browse = g.browser(owner)
	a.must(a.GoogleLogin())
}

// Many locks and unlocks while everything runs.
func TestLockUnlockStress(t *testing.T) {
	g := newFakeGoogle(t)
	o, group, h := shareSetup(t, g)
	_, err := o.shareAll(group, lan)
	o.must(err)
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for _, fn := range []func(i int){
		func(i int) {
			_, _ = o.SaveHost(HostInput{ID: h.ID, Name: fmt.Sprint("n", i), Addr: h.Addr, Port: 22, User: "root", GroupIDs: []string{group}, Auth: h.Auth})
		},
		func(int) { _ = o.SyncNow() },
		func(int) { _, _ = o.shareAll(group, minh); _, _ = o.Unshare(group, minh) },
		func(int) { _, _ = o.List(); _ = o.Status(); _, _ = o.Logs() },
		func(int) { o.shares.kick(); o.CancelGoogle() },
	} {
		wg.Go(func() {
			for i := 0; ; i++ {
				select {
				case <-stop:
					return
				case <-time.After(time.Millisecond):
					fn(i)
				}
			}
		})
	}
	for range 8 {
		time.Sleep(30 * time.Millisecond)
		within("Lock", func() { _ = o.Lock() })
		if o.Status().State != "locked" {
			t.Error("not locked")
		}
		within("Unlock", func() {
			if err := o.Unlock(testMaster, false, true); err != nil {
				t.Error(err)
			}
		})
	}
	close(stop)
	within("workers", wg.Wait)
	o.sync()
	if l, _ := o.List(); len(l.Hosts) != 3 {
		t.Fatalf("%+v", l)
	}
}
