package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"termipug/internal/i18n"
	"termipug/internal/model"
)

const (
	testMaster = "mat-khau-chinh-123"
	testPass   = "S3cret-VPS-pass"
)

// sshServer is a tiny shell: it echoes input and answers "cat /etc/os-release".
type sshServer struct {
	addr string
	port int

	mu     sync.Mutex
	signer ssh.Signer
	os     string
	conns  []net.Conn
	pty    string                                  // "cols x rows" of the last terminal
	exec   func(cmd string, ch ssh.Channel) uint32 // nil: every command prints os-release
	sftp   func(ch ssh.Channel)                    // nil: refused
	direct func(nc ssh.NewChannel)                 // tunnels; nil: forbidden
}

func newSigner(t *testing.T) ssh.Signer {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func startServer(t *testing.T) *sshServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &sshServer{addr: "127.0.0.1", port: ln.Addr().(*net.TCPAddr).Port, signer: newSigner(t), os: "ubuntu"}
	t.Cleanup(func() { ln.Close(); s.drop() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			s.mu.Lock()
			s.conns = append(s.conns, c)
			signer, os := s.signer, s.os
			s.mu.Unlock()
			go s.serve(c, signer, os)
		}
	}()
	return s
}

func (s *sshServer) drop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.conns {
		c.Close()
	}
	s.conns = nil
}

func (s *sshServer) serve(c net.Conn, signer ssh.Signer, os string) {
	cfg := &ssh.ServerConfig{PasswordCallback: func(_ ssh.ConnMetadata, pw []byte) (*ssh.Permissions, error) {
		if string(pw) == testPass {
			return nil, nil
		}
		return nil, fmt.Errorf("denied")
	}}
	cfg.AddHostKey(signer)
	_, chans, reqs, err := ssh.NewServerConn(c, cfg)
	if err != nil {
		return
	}
	go func() {
		for r := range reqs {
			_ = r.Reply(false, nil)
		}
	}()
	for nc := range chans {
		if nc.ChannelType() == "direct-tcpip" {
			s.mu.Lock()
			direct := s.direct
			s.mu.Unlock()
			if direct == nil {
				_ = nc.Reject(ssh.Prohibited, "open failed")
			} else {
				go direct(nc)
			}
			continue
		}
		ch, creqs, err := nc.Accept()
		if err != nil {
			return
		}
		go func() {
			for r := range creqs {
				_ = r.Reply(r.Type != "subsystem" || s.sftp != nil, nil)
				switch r.Type {
				case "subsystem":
					if s.sftp != nil {
						go func() { s.sftp(ch); ch.Close() }()
					}
				case "pty-req":
					var p struct {
						Term       string
						Cols, Rows uint32
						Rest       []byte `ssh:"rest"`
					}
					_ = ssh.Unmarshal(r.Payload, &p)
					s.mu.Lock()
					s.pty = fmt.Sprint(p.Cols, "x", p.Rows)
					s.mu.Unlock()
				case "shell":
					go func() {
						fmt.Fprint(ch, "xin chao\r\n$ ")
						_, _ = io.Copy(ch, ch)
						ch.Close()
					}()
				case "exec":
					if s.exec != nil {
						var p struct{ Cmd string }
						_ = ssh.Unmarshal(r.Payload, &p)
						go func() {
							_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ S uint32 }{s.exec(p.Cmd, ch)}))
							ch.Close()
						}()
						continue
					}
					fmt.Fprintf(ch, "ID=%s\n", os)
					_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ S uint32 }{0}))
					ch.Close()
				}
			}
		}()
	}
}

// recorder stands in for the frontend.
type recorder struct {
	mu     sync.Mutex
	states []sessionState
	out    bytes.Buffer
	ups    []uploadState
	downs  []uploadState
	tuns   []tunnelState
}

func (r *recorder) emit(name string, data ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch name {
	case "session:state":
		r.states = append(r.states, data[0].(sessionState))
	case "upload:state":
		r.ups = append(r.ups, data[0].(uploadState))
	case "download:state":
		r.downs = append(r.downs, data[0].(uploadState))
	case "tunnel:state":
		r.tuns = append(r.tuns, data[0].(tunnelState))
	case "session:data":
		b, _ := base64.StdEncoding.DecodeString(data[0].(sessionData).B64)
		r.out.Write(b)
	}
}

func (r *recorder) waitState(t *testing.T, from int, want string) (sessionState, int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		r.mu.Lock()
		for i := from; i < len(r.states); i++ {
			if r.states[i].State == want {
				s := r.states[i]
				r.mu.Unlock()
				return s, i + 1
			}
		}
		r.mu.Unlock()
		time.Sleep(5 * time.Millisecond)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	t.Fatalf("state %q not seen, got %+v", want, r.states[from:])
	return sessionState{}, 0
}

func (r *recorder) waitOutput(t *testing.T, want string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		r.mu.Lock()
		ok := strings.Contains(r.out.String(), want)
		r.mu.Unlock()
		if ok {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("output %q not seen", want)
}

func testApp(t *testing.T, dir string) (*App, *recorder) {
	t.Helper()
	a := newApp(filepath.Join(dir, "data"), filepath.Join(dir, "local"))
	r := &recorder{}
	a.emit = r.emit
	t.Cleanup(a.closeVault)
	return a, r
}

func pw(s string) *string { return &s }

func addHost(t *testing.T, a *App, s *sshServer, password string) HostView {
	t.Helper()
	h, err := a.SaveHost(HostInput{Name: "Game bi mat", Addr: s.addr, Port: s.port, User: "root", Auth: model.AuthPassword, Password: pw(password)})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestSessionLifecycle(t *testing.T) {
	dir := t.TempDir()
	a, r := testApp(t, dir)
	if _, err := a.CreateVault(testMaster, true); err != nil {
		t.Fatal(err)
	}
	srv := startServer(t)
	h := addHost(t, a, srv, testPass)

	sid, err := a.OpenSession(h.ID, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	st, n := r.waitState(t, 0, "hostkey")
	if want := ssh.FingerprintSHA256(srv.signer.PublicKey()); st.HostKey.Fingerprint != want {
		t.Fatalf("fingerprint %s, want %s", st.HostKey.Fingerprint, want)
	}
	if err := a.AnswerHostKey(sid, true); err != nil {
		t.Fatal(err)
	}
	st, n = r.waitState(t, n, "open")
	if st.StartedAt == 0 {
		t.Fatal("open without startedAt")
	}
	r.waitOutput(t, "xin chao")
	if err := a.SessionInput(sid, base64.StdEncoding.EncodeToString([]byte("tiếng Việt\r"))); err != nil {
		t.Fatal(err)
	}
	r.waitOutput(t, "tiếng Việt")

	// The distro is detected and saved.
	deadline := time.Now().Add(5 * time.Second)
	for {
		l, _ := a.List()
		if l.Hosts[0].OS == "ubuntu" && l.Hosts[0].LastUsed > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("os not detected: %+v", l.Hosts[0])
		}
		time.Sleep(10 * time.Millisecond)
	}

	// A dropped connection is reported, and reconnecting asks nothing.
	srv.drop()
	_, n = r.waitState(t, n, "lost")
	if err := a.Reconnect(sid, 80, 24); err != nil {
		t.Fatal(err)
	}
	_, n = r.waitState(t, n, "open")

	// A changed host key is blocked before any password is sent.
	srv.mu.Lock()
	srv.signer = newSigner(t)
	srv.mu.Unlock()
	srv.drop()
	_, n = r.waitState(t, n, "lost")
	if err := a.Reconnect(sid, 80, 24); err != nil {
		t.Fatal(err)
	}
	st, n = r.waitState(t, n, "hostkey-changed")
	if st.HostKey.OldFingerprint == "" || st.HostKey.OldFingerprint == st.HostKey.Fingerprint {
		t.Fatalf("old key missing: %+v", st.HostKey)
	}
	_ = a.AnswerHostKey(sid, false)
	r.waitState(t, n, "closed")
	_ = a.CloseSession(sid)

	list, err := a.Logs()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range list {
		if text, _ := a.ReadLog(e.ID); strings.Contains(text, "tiếng Việt") {
			found = true
		}
	}
	if !found {
		t.Fatalf("session output not in the logs: %+v", list)
	}

	// Nothing readable on disk.
	a.closeVault()
	for _, secret := range []string{testPass, testMaster, "Game bi mat", "xin chao", "tiếng Việt"} {
		_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				if b, _ := os.ReadFile(p); bytes.Contains(b, []byte(secret)) {
					t.Errorf("%q is readable in %s", secret, p)
				}
			}
			return nil
		})
	}
}

func TestWrongPasswordIsAskedAndSaved(t *testing.T) {
	a, r := testApp(t, t.TempDir())
	if _, err := a.CreateVault(testMaster, false); err != nil {
		t.Fatal(err)
	}
	srv := startServer(t)
	h := addHost(t, a, srv, "sai")
	sid, err := a.OpenSession(h.ID, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	_, n := r.waitState(t, 0, "hostkey")
	_ = a.AnswerHostKey(sid, true)
	st, n := r.waitState(t, n, "password")
	if !st.CanSave {
		t.Fatal("saving the password should be offered")
	}
	_ = a.AnswerPassword(sid, testPass, true, true)
	r.waitState(t, n, "open")
	deadline := time.Now().Add(5 * time.Second)
	for {
		if got, _ := a.RevealPassword(h.ID); got == testPass {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("password was not saved")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestRememberAndLock(t *testing.T) {
	dir := t.TempDir()
	a, _ := testApp(t, dir)
	code, err := a.CreateVault(testMaster, true)
	if err != nil {
		t.Fatal(err)
	}
	a.closeVault()

	b, _ := testApp(t, dir)
	start := time.Now()
	b.unlockRemembered()
	if b.Status().State != "open" {
		t.Fatal("a remembered computer should open by itself")
	}
	t.Logf("remembered unlock: %v", time.Since(start))
	if err := b.Lock(); err != nil {
		t.Fatal(err)
	}
	if b.Status().State != "locked" {
		t.Fatal("not locked")
	}

	c, _ := testApp(t, dir)
	c.unlockRemembered()
	if c.Status().State != "locked" {
		t.Fatal("Lock must forget the computer")
	}
	if err := c.Unlock("sai mat khau", false, false); err == nil {
		t.Fatal("wrong password accepted")
	}
	if err := c.Unlock(strings.ToLower(code), true, false); err != nil {
		t.Fatal(err)
	}
}

func TestHostEditing(t *testing.T) {
	a, _ := testApp(t, t.TempDir())
	if _, err := a.CreateVault(testMaster, false); err != nil {
		t.Fatal(err)
	}
	g, err := a.SaveGroup("", "Game")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.SaveGroup("", "game"); err == nil {
		t.Fatal("duplicate group name accepted")
	}
	h, err := a.SaveHost(HostInput{Addr: " 203.0.113.9 ", User: "root", Auth: model.AuthPassword, Password: pw("x"), GroupIDs: []string{g.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if h.Name != "203.0.113.9" || h.Port != 22 || !h.HasPassword {
		t.Fatalf("defaults: %+v", h)
	}
	in := HostInput{ID: h.ID, Name: "Moi", Addr: h.Addr, Port: 2222, User: "root", Auth: model.AuthPassword, GroupIDs: []string{g.ID}}
	if h, err = a.SaveHost(in); err != nil || !h.HasPassword {
		t.Fatalf("nil password must keep the saved one: %+v %v", h, err)
	}
	for _, bad := range []HostInput{{User: "root"}, {Addr: "a b", User: "root"}, {Addr: "a", User: ""}, {Addr: "a", User: "r", Port: 70000}, {Addr: "a", User: "r", Auth: model.AuthVault, KeyID: "x"}} {
		if _, err := a.SaveHost(bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	if err := a.DeleteGroup(g.ID); err != nil {
		t.Fatal(err)
	}
	l, _ := a.List()
	if len(l.Groups) != 0 || len(l.Hosts) != 1 || len(l.Hosts[0].GroupIDs) != 0 {
		t.Fatalf("after group delete: %+v", l)
	}
	if b, _ := json.Marshal(l); bytes.Contains(b, []byte(`"password":`)) {
		t.Fatal("List must not carry passwords")
	}
}

func TestSharePayloadLeavesPersonalKeyOut(t *testing.T) {
	d := &model.Data{
		Groups: []model.Group{{Meta: model.Meta{ID: "g"}, Name: "Game"}},
		Keys:   []model.Key{{Meta: model.Meta{ID: "k1"}, Private: "one"}, {Meta: model.Meta{ID: "k2"}, Private: "two"}, {Meta: model.Meta{ID: "k3"}, Private: "rieng", Personal: true}},
		Hosts: []model.Host{
			{Meta: model.Meta{ID: "1"}, Name: "a", Addr: "1.1.1.1", Port: 22, GroupID: "g", Auth: model.AuthPassword, Password: "p", Note: "rieng tu", ExpiresAt: "2027-01-05"},
			{Meta: model.Meta{ID: "2"}, Name: "b", Addr: "1.1.1.2", Port: 22, GroupID: "g", Auth: model.AuthMachine},
			{Meta: model.Meta{ID: "3"}, Name: "c", Addr: "1.1.1.3", Port: 22, GroupID: "g", Auth: model.AuthVault, KeyID: "k1"},
			{Meta: model.Meta{ID: "4"}, Name: "khac", Addr: "1.1.1.4", Port: 22, Auth: model.AuthVault, KeyID: "k2"},
			{Meta: model.Meta{ID: "5", Deleted: true}, GroupID: "g"},
			{Meta: model.Meta{ID: "6"}, Name: "key rieng", Addr: "1.1.1.6", Port: 22, GroupID: "g", Auth: model.AuthVault, KeyID: "k3"},
		},
		KnownHosts: []model.KnownHost{{Meta: model.Meta{ID: "x"}, Addr: "1.1.1.1:22"}, {Meta: model.Meta{ID: "y"}, Addr: "1.1.1.4:22"}},
	}
	p, blocked := sharePayload(d, "g", "toi@example.com")
	if len(p.Hosts) != 2 || len(p.Keys) != 1 || p.Keys[0].ID != "k1" || len(p.KnownHosts) != 1 || p.Hosts[0].Note != "" || p.Hosts[0].ExpiresAt != "" {
		t.Fatalf("payload: %+v", p)
	}
	if len(blocked) != 2 || blocked[0].ID != "2" || blocked[1].ID != "6" {
		t.Fatalf("blocked: %+v", blocked)
	}
}

func TestReceivedGroupIsReadOnly(t *testing.T) {
	a, r := testApp(t, t.TempDir())
	if _, err := a.CreateVault(testMaster, false); err != nil {
		t.Fatal(err)
	}
	srv := startServer(t)
	in := model.Inbox{Meta: model.Meta{ID: "file1", UpdatedAt: 1}, FileID: "file1", Payload: model.SharePayload{GroupName: "Game", Owner: "banbe@example.com",
		Hosts: []model.Host{{Meta: model.Meta{ID: "h1"}, Name: "Chung", Addr: srv.addr, Port: srv.port, User: "root", Auth: model.AuthPassword, Password: testPass}},
		KnownHosts: []model.KnownHost{{Meta: model.Meta{ID: "k"}, Addr: net.JoinHostPort(srv.addr, fmt.Sprint(srv.port)), Type: srv.signer.PublicKey().Type(),
			Key: base64.StdEncoding.EncodeToString(srv.signer.PublicKey().Marshal()), Fingerprint: ssh.FingerprintSHA256(srv.signer.PublicKey())}}}}
	if err := a.store.Update(func(d *model.Data) error { d.Inboxes = append(d.Inboxes, in); return nil }); err != nil {
		t.Fatal(err)
	}
	l, err := a.List()
	if err != nil || len(l.Hosts) != 1 || !l.Hosts[0].ReadOnly || l.Hosts[0].SharedBy != "banbe@example.com" || !l.Groups[0].ReadOnly {
		t.Fatalf("%+v %v", l, err)
	}
	id := l.Hosts[0].ID
	if err := a.DeleteHost(id); err == nil {
		t.Fatal("deleted a read-only host")
	}
	if _, err := a.SaveHost(HostInput{ID: id, Addr: "x", User: "root", Auth: model.AuthPassword}); err == nil {
		t.Fatal("edited a read-only host")
	}
	if _, err := a.OpenSession(id, 80, 24); err != nil {
		t.Fatal(err)
	}
	r.waitState(t, 0, "open") // the owner's trusted host key is used, so no question
	if err := a.LeaveShare(l.Groups[0].ID); err != nil {
		t.Fatal(err)
	}
	if l, _ = a.List(); len(l.Hosts)+len(l.Groups) != 0 {
		t.Fatalf("still listed: %+v", l)
	}
}

func TestLogoFollowsTheOS(t *testing.T) {
	a, r := testApp(t, t.TempDir())
	if _, err := a.CreateVault(testMaster, false); err != nil {
		t.Fatal(err)
	}
	srv := startServer(t)
	h := addHost(t, a, srv, testPass)
	osIs := func(want string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			l, _ := a.List()
			if l.Hosts[0].OS == want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("os %q, want %q", l.Hosts[0].OS, want)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	reinstall := func(os string) {
		srv.mu.Lock()
		srv.os = os
		srv.mu.Unlock()
	}

	sid, err := a.OpenSession(h.ID, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	_, n := r.waitState(t, 0, "hostkey")
	_ = a.AnswerHostKey(sid, true)
	_, n = r.waitState(t, n, "open")
	osIs("ubuntu")

	// The VPS is reinstalled with another distro.
	reinstall("debian")
	if err := a.Reconnect(sid, 80, 24); err != nil {
		t.Fatal(err)
	}
	_, n = r.waitState(t, n, "open")
	osIs("debian")

	// A logo picked by hand stays.
	if _, err := a.SaveHost(HostInput{ID: h.ID, Name: h.Name, Addr: h.Addr, Port: h.Port, User: h.User, Auth: h.Auth, OS: "kali", OSManual: true}); err != nil {
		t.Fatal(err)
	}
	if err := a.Reconnect(sid, 80, 24); err != nil {
		t.Fatal(err)
	}
	r.waitState(t, n, "open")
	time.Sleep(300 * time.Millisecond)
	osIs("kali")
}

func TestGroupOrder(t *testing.T) {
	a, _ := testApp(t, t.TempDir())
	if _, err := a.CreateVault(testMaster, false); err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	for _, n := range []string{"Web", "Game", "CDN"} {
		g, err := a.SaveGroup("", n)
		if err != nil {
			t.Fatal(err)
		}
		ids[n] = g.ID
	}
	order := func() string {
		l, err := a.List()
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, g := range l.Groups {
			names = append(names, g.Name)
		}
		return strings.Join(names, " ")
	}
	if got := order(); got != "CDN Game Web" {
		t.Fatalf("before ordering: %s", got)
	}
	if err := a.ReorderGroups([]string{ids["Web"], ids["CDN"], ids["Game"]}); err != nil {
		t.Fatal(err)
	}
	s := a.GetSettings()
	s.FontSize, s.TermTheme = 18, "nord"
	if err := a.SaveSettings(s); err != nil { // must not lose the order
		t.Fatal(err)
	}
	if got := a.GetSettings(); got.FontSize != 18 || got.TermTheme != "nord" {
		t.Fatalf("settings: %+v", got)
	}
	if _, err := a.SaveGroup("", "Am"); err != nil { // a new group goes last
		t.Fatal(err)
	}
	if got := order(); got != "Web CDN Game Am" {
		t.Fatalf("after ordering: %s", got)
	}
}

func TestCommandHistory(t *testing.T) {
	dir := t.TempDir()
	a, _ := testApp(t, dir)
	if _, err := a.CreateVault(testMaster, true); err != nil {
		t.Fatal(err)
	}
	for _, c := range []string{"ls -la", "mysql -pBiMat123", "ls -la", " khong-nho", "x", "hai\ndong"} {
		a.AddCommand("h1", c)
	}
	want := []HistoryEntry{{"mysql -pBiMat123", "h1"}, {"ls -la", "h1"}}
	if got := a.CommandHistory(); !slices.Equal(got, want) {
		t.Fatalf("got %+v", got)
	}
	a.closeVault() // saves at once
	if len(a.CommandHistory()) != 0 {
		t.Fatal("history still in memory after locking")
	}
	b, err := os.ReadFile(filepath.Join(dir, "local", "history.dat"))
	if err != nil || bytes.Contains(b, []byte("mysql")) {
		t.Fatalf("history file: %v, readable: %v", err, bytes.Contains(b, []byte("mysql")))
	}
	c, _ := testApp(t, dir)
	c.unlockRemembered()
	if got := c.CommandHistory(); !slices.Equal(got, want) {
		t.Fatalf("after restart: %+v", got)
	}
	for i := range maxHistory + 50 {
		c.AddCommand("", fmt.Sprintf("lenh %d", i))
	}
	if n := len(c.CommandHistory()); n != maxHistory {
		t.Fatalf("kept %d", n)
	}
	if err := c.ClearHistory(); err != nil || len(c.CommandHistory()) != 0 {
		t.Fatal("not cleared", err)
	}
}

func TestHostExpiry(t *testing.T) {
	a, _ := testApp(t, t.TempDir())
	if _, err := a.CreateVault(testMaster, false); err != nil {
		t.Fatal(err)
	}
	g, err := a.SaveGroup("", "Game")
	if err != nil {
		t.Fatal(err)
	}
	in := HostInput{Name: "Game 01", Addr: "203.0.113.10", User: "root", Auth: model.AuthPassword, Password: pw("x"), ExpiresAt: " 2028-02-29 "}
	h, err := a.SaveHost(in)
	if err != nil || h.ExpiresAt != "2028-02-29" {
		t.Fatalf("save: %+v %v", h, err)
	}

	// Moving to a group sends the whole host back, date included, as toInput does.
	in = HostInput{ID: h.ID, Name: h.Name, Addr: h.Addr, Port: h.Port, User: h.User, Auth: h.Auth, GroupIDs: []string{g.ID}, ExpiresAt: h.ExpiresAt}
	if h, err = a.SaveHost(in); err != nil || h.ExpiresAt != "2028-02-29" || !slices.Equal(h.GroupIDs, []string{g.ID}) {
		t.Fatalf("move: %+v %v", h, err)
	}
	// Detecting the OS on connect writes the host directly and must keep the date too.
	a.saveOS(h.ID, "debian")

	for _, bad := range []string{"2027-02-29", "2027-13-01", "2027-1-5", "05/01/2027", "2027-01-05T00:00:00Z", "ngay mai"} {
		in.ExpiresAt = bad
		if _, err := a.SaveHost(in); err == nil {
			t.Errorf("accepted date %q", bad)
		}
	}
	l, _ := a.List()
	if len(l.Hosts) != 1 || l.Hosts[0].ExpiresAt != "2028-02-29" {
		t.Fatalf("a rejected date changed the host: %+v", l.Hosts)
	}

	c, err := a.DuplicateHost(h.ID)
	if err != nil || c.ExpiresAt != "" {
		t.Fatalf("duplicate must not copy the date: %+v %v", c, err)
	}

	in.ExpiresAt = ""
	if h, err = a.SaveHost(in); err != nil || h.ExpiresAt != "" {
		t.Fatalf("clear: %+v %v", h, err)
	}
}

func TestLanguage(t *testing.T) {
	defer i18n.Set(i18n.Vietnamese)
	dir := t.TempDir()
	a, _ := testApp(t, dir)
	if l := a.Status().Lang; l != "" {
		t.Fatalf("a new computer has no language yet, got %q", l)
	}
	if err := a.SetLanguage("en"); err != nil || a.Status().Lang != "en" || i18n.Lang() != "en" {
		t.Fatal(err, a.Status().Lang)
	}
	if a.SetLanguage("xx") == nil {
		t.Fatal("unknown language accepted")
	}
	b, _ := testApp(t, dir)
	if l := b.Status().Lang; l != "en" {
		t.Fatalf("not kept: %q", l)
	}
	if _, err := b.CreateVault(testMaster, false); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(b.uiFile())
	if c, _ := testApp(t, dir); c.Status().Lang != "vi" {
		t.Fatal("a computer used before there was a choice stays Vietnamese")
	}
}

func TestWSLList(t *testing.T) {
	utf := func(s string) []byte {
		var b []byte
		for _, r := range s {
			b = append(b, byte(r), byte(r>>8))
		}
		return b
	}
	want := []WSLDistro{{"wsl:Ubuntu-22.04", "Ubuntu-22.04", "ubuntu"}, {"wsl:AlmaLinux-9", "AlmaLinux-9", "almalinux"}, {"wsl:Viec Rieng", "Viec Rieng", "linux"}}
	text := "Ubuntu-22.04\r\nAlmaLinux-9\r\ndocker-desktop\r\ndocker-desktop-data\r\nViec Rieng\r\n\r\n"
	for _, in := range [][]byte{utf(text), utf("\uFEFF" + text), []byte(strings.ReplaceAll(text, "\r", ""))} {
		if got := parseWSLList(in); !slices.Equal(got, want) {
			t.Errorf("got %+v", got)
		}
	}
	if got := parseWSLList(nil); len(got) != 0 {
		t.Errorf("got %+v", got)
	}
}

// TestWSLSession opens the first Linux on this computer, when there is one, and
// only reads from it.
func TestWSLSession(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a virtual machine")
	}
	a, r := testApp(t, t.TempDir())
	if _, err := a.CreateVault(testMaster, false); err != nil {
		t.Fatal(err)
	}
	list := a.WSLDistros()
	if len(list) == 0 {
		t.Skip("no WSL here")
	}
	sid, err := a.OpenSession(list[0].ID, 100, 30)
	if err != nil {
		t.Fatal(err)
	}
	_, n := r.waitState(t, 0, "open")
	if err := a.SessionInput(sid, base64.StdEncoding.EncodeToString([]byte("echo wsl-$((40+2)); stty size; exit\r"))); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(60 * time.Second); ; time.Sleep(50 * time.Millisecond) { // a cold start is slow
		r.mu.Lock()
		out := r.out.String()
		r.mu.Unlock()
		if strings.Contains(out, "wsl-42") && strings.Contains(out, "30 100") {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("output: %q", out)
		}
	}
	r.waitState(t, n, "closed")
	if _, err := a.PrepareUpload(sid, []string{"x"}); err == nil {
		t.Fatal("uploads are for servers")
	}
	logs, err := a.Logs()
	if err != nil || len(logs) == 0 || logs[0].Target != "WSL" || !logs[0].OK {
		t.Fatalf("log: %+v %v", logs, err)
	}

	// A name that does not exist says so instead of closing without a word.
	if _, err := a.OpenSession("wsl:khong-co", 80, 24); err != nil {
		t.Fatal(err)
	}
	if st, _ := r.waitState(t, n+1, "lost"); st.Message == "" || st.Retry {
		t.Fatalf("%+v", st)
	}
}

func TestSavedCommands(t *testing.T) {
	a, _ := testApp(t, t.TempDir())
	if _, err := a.CreateVault(testMaster, false); err != nil {
		t.Fatal(err)
	}
	g, err := a.SaveGroup("", "Game")
	if err != nil {
		t.Fatal(err)
	}
	host := func(name, group string) string {
		h, err := a.SaveHost(HostInput{Name: name, Addr: "203.0.113.5", User: "root", Auth: model.AuthPassword, Password: pw("p"), GroupIDs: []string{group}})
		if err != nil {
			t.Fatal(err)
		}
		return h.ID
	}
	in, out := host("trong", g.ID), host("ngoai", "")
	save := func(c CommandInput) {
		t.Helper()
		if err := a.SaveCommand(c); err != nil {
			t.Fatal(err)
		}
	}
	save(CommandInput{Name: "Dia", Text: "df -h\r\n", Scope: "all"})
	save(CommandInput{Name: "Restart", Text: "cd /root/mu &&\n docker restart game\x1b[A\x03", Scope: "group", GroupID: g.ID, HostID: in, Confirm: true})
	save(CommandInput{Text: "chi may nay", Scope: "host", HostID: in})
	names := func(id string) string {
		t.Helper()
		l, err := a.Commands(id)
		if err != nil {
			t.Fatal(err)
		}
		var n []string
		for _, c := range l {
			n = append(n, c.Scope+":"+c.Name)
		}
		return strings.Join(n, " ")
	}
	if got := names(in); got != "host:chi may nay group:Restart all:Dia" {
		t.Fatal(got)
	}
	if names(out) != "all:Dia" || names("") != "all:Dia" || names("wsl:Ubuntu") != "all:Dia" {
		t.Fatal(names(out), names(""))
	}
	l, _ := a.Commands(in)
	if l[1].Text != "cd /root/mu &&\n docker restart game[A" || !l[1].Confirm || l[2].Text != "df -h" {
		t.Fatalf("texts: %+v", l)
	}
	for _, bad := range []CommandInput{{Text: " \n", Scope: "all"}, {Text: "x", Scope: "group", HostID: out}, {Text: "x", Scope: "host"}, {Text: "x", Scope: "?"}, {Text: strings.Repeat("x", 5000), Scope: "all"}, {ID: "inbox:a:b", Text: "x", Scope: "all"}} {
		if a.SaveCommand(bad) == nil {
			t.Errorf("accepted %+v", bad)
		}
	}

	// Only the commands of the group are shared, and the receiver cannot edit them.
	var p model.SharePayload
	_ = a.store.View(func(d *model.Data) error { p, _ = sharePayload(d, g.ID, "toi@example.com"); return nil })
	if len(p.Commands) != 1 || p.Commands[0].Name != "Restart" || p.Commands[0].GroupID != "" {
		t.Fatalf("shared: %+v", p.Commands)
	}
	if err := a.store.Update(func(d *model.Data) error {
		d.Inboxes = append(d.Inboxes, model.Inbox{Meta: model.Meta{ID: "f1", UpdatedAt: 1}, FileID: "f1", Payload: p})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	got, _ := a.Commands("inbox:f1:" + in)
	if len(got) != 2 || !got[0].ReadOnly || got[0].Name != "Restart" || got[1].Name != "Dia" {
		t.Fatalf("received: %+v", got)
	}
	if a.SaveCommand(CommandInput{ID: got[0].ID, Text: "x", Scope: "all"}) == nil || a.DeleteCommand(got[0].ID) == nil {
		t.Fatal("a received command was changed")
	}

	// Deleting the group keeps its commands; deleting the host drops its own.
	if err := a.DeleteGroup(g.ID); err != nil {
		t.Fatal(err)
	}
	if got := names(out); got != "all:Dia all:Restart" {
		t.Fatal(got)
	}
	if err := a.DeleteHost(in); err != nil {
		t.Fatal(err)
	}
	if got := names(in); got != "all:Dia all:Restart" {
		t.Fatal(got)
	}
	l, _ = a.Commands("")
	if err := a.DeleteCommand(l[0].ID); err != nil || names("") != "all:Restart" {
		t.Fatal(err, names(""))
	}
}

func TestHostInSeveralGroups(t *testing.T) {
	a, _ := testApp(t, t.TempDir())
	if _, err := a.CreateVault(testMaster, false); err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	for _, n := range []string{"JX1", "MU", "Web"} {
		g, err := a.SaveGroup("", n)
		if err != nil {
			t.Fatal(err)
		}
		ids[n] = g.ID
	}
	in := HostInput{Name: "chung", Addr: "203.0.113.5", User: "root", Auth: model.AuthPassword, Password: pw("p"), GroupIDs: []string{ids["MU"], "", ids["JX1"], ids["MU"]}}
	h, err := a.SaveHost(in)
	if err != nil || !slices.Equal(h.GroupIDs, []string{ids["MU"], ids["JX1"]}) {
		t.Fatal(h.GroupIDs, err)
	}
	if _, err := a.SaveHost(HostInput{Addr: "x", User: "root", Auth: model.AuthPassword, GroupIDs: []string{ids["MU"], "khong-co"}}); err == nil {
		t.Fatal("unknown group accepted")
	}
	count := func() string {
		l, err := a.List()
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, g := range l.Groups {
			out = append(out, fmt.Sprint(g.Name, g.Count))
		}
		return strings.Join(out, " ")
	}
	if got := count(); got != "JX11 MU1 Web0" {
		t.Fatal(got)
	}

	// Commands of both groups apply, and both shares contain the host without
	// naming the other group.
	for _, n := range []string{"JX1", "MU", "Web"} {
		if err := a.SaveCommand(CommandInput{Name: "lenh " + n, Text: "x", Scope: "group", GroupID: ids[n]}); err != nil {
			t.Fatal(err)
		}
	}
	cmds, _ := a.Commands(h.ID)
	if len(cmds) != 2 || cmds[0].Group != "JX1" || cmds[1].Group != "MU" || cmds[1].GroupID != ids["MU"] {
		t.Fatalf("%+v", cmds)
	}
	_ = a.store.View(func(d *model.Data) error {
		for _, n := range []string{"JX1", "MU"} {
			if p, _ := sharePayload(d, ids[n], ""); len(p.Hosts) != 1 || len(p.Hosts[0].Groups()) != 0 {
				t.Errorf("%s: %+v", n, p.Hosts)
			}
		}
		if p, _ := sharePayload(d, ids["Web"], ""); len(p.Hosts) != 0 {
			t.Errorf("Web: %+v", p.Hosts)
		}
		return nil
	})

	// A copy is in the same groups; deleting one group leaves the other.
	c, err := a.DuplicateHost(h.ID)
	if err != nil || !slices.Equal(c.GroupIDs, h.GroupIDs) {
		t.Fatal(c.GroupIDs, err)
	}
	if err := a.DeleteGroup(ids["MU"]); err != nil {
		t.Fatal(err)
	}
	if got := count(); got != "JX12 Web0" {
		t.Fatal(got)
	}
	if err := a.DeleteGroup(ids["JX1"]); err != nil {
		t.Fatal(err)
	}
	l, _ := a.List()
	if len(l.Hosts) != 2 || len(l.Hosts[0].GroupIDs)+len(l.Hosts[1].GroupIDs) != 0 {
		t.Fatalf("%+v", l.Hosts)
	}

	// Data from before there could be several groups.
	var old model.Host
	if err := json.Unmarshal([]byte(`{"id":"1","name":"cu","groupId":"g"}`), &old); err != nil || !old.InGroup("g") || len(old.Groups()) != 1 || old.InGroup("") {
		t.Fatalf("%+v %v", old, err)
	}
}

func TestCheckHosts(t *testing.T) {
	a, _ := testApp(t, t.TempDir())
	if _, err := a.CreateVault(testMaster, false); err != nil {
		t.Fatal(err)
	}
	srv := startServer(t)
	up := addHost(t, a, srv, "mat-khau-nao-cung-duoc") // no login happens
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	down, err := a.SaveHost(HostInput{Name: "tat", Addr: "127.0.0.1", Port: port, User: "root", Auth: model.AuthPassword})
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	got := map[string]HostCheck{}
	a.emit = func(name string, data ...any) {
		if name == "host:check" {
			mu.Lock()
			defer mu.Unlock()
			got[data[0].(HostCheck).ID] = data[0].(HostCheck)
		}
	}
	if err := a.CheckHosts([]string{up.ID, down.ID, "da-xoa", "wsl:Ubuntu"}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || !got[up.ID].OK || got[up.ID].MS < 1 || got[down.ID].OK || got[down.ID].Message == "" {
		t.Fatalf("%+v", got)
	}
}
