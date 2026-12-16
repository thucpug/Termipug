package main

import (
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"termipug/internal/model"
	"termipug/internal/sshkey"
	"termipug/internal/sshx"
	"termipug/internal/vault"
)

// openVault is an app with an open vault and a server to connect to.
func openVault(t *testing.T) (*App, *recorder, *sshServer) {
	t.Helper()
	a, r := testApp(t, t.TempDir())
	if _, err := a.CreateVault(testMaster, false); err != nil {
		t.Fatal(err)
	}
	return a, r, startServer(t)
}

// connected opens a tab for h and trusts the host key if asked.
func connected(t *testing.T, a *App, r *recorder, h HostView) (sid string, n int) {
	t.Helper()
	sid, err := a.OpenSession(h.ID, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	_, n = r.waitState(t, 0, "hostkey")
	_ = a.AnswerHostKey(sid, true)
	_, n = r.waitState(t, n, "open")
	return sid, n
}

func (a *App) tabs() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.sessions)
}

// The second click on "Tin và kết nối" must not answer the next question.
func TestDoubleClickDoesNotTrustTheNextKey(t *testing.T) {
	a, r, srv := openVault(t)
	h := addHost(t, a, srv, testPass)
	sid, n := connected(t, a, r, h)
	_, at, err := a.session(sid)
	if err != nil {
		t.Fatal(err)
	}
	_ = a.AnswerHostKey(sid, true) // nobody asked
	ctx, cancel := context.WithCancel(context.Background())
	answer := make(chan bool, 1)
	go func() {
		answer <- at.HostKey(ctx, sshx.HostKeyPrompt{Addr: "x:22", Type: "ssh-ed25519", Key: "AAAA", Fingerprint: "SHA256:la", Changed: true})
	}()
	r.waitState(t, n, "hostkey-changed")
	select {
	case <-answer:
		t.Fatal("answered by the old click")
	case <-time.After(50 * time.Millisecond):
	}
	cancel()
	if <-answer {
		t.Fatal("trusted")
	}
}

// A callback of the old connection that arrives after a reconnect must not
// close the tab.
func TestLateCallbacksOfAnOldConnection(t *testing.T) {
	a, r, srv := openVault(t)
	h := addHost(t, a, srv, testPass)
	sid, n := connected(t, a, r, h)
	ls, old, _ := a.session(sid)
	if err := a.Reconnect(sid, 80, 24); err != nil {
		t.Fatal(err)
	}
	old.Closed(nil)
	old.OS("plan9")
	old.Output([]byte("cu"))
	_, n = r.waitState(t, n, "open")
	if a.tabs() != 1 {
		t.Fatal("the session is gone")
	}
	ls.mu.Lock()
	os := ls.res.host.OS
	ls.mu.Unlock()
	if os == "plan9" {
		t.Error("took the distro of the old connection")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, s := range r.states {
		if s.State == "closed" {
			t.Error("the tab was closed")
		}
	}
}

func TestReconnectWhileAQuestionIsOpen(t *testing.T) {
	a, r, srv := openVault(t)
	h := addHost(t, a, srv, "sai")
	sid, err := a.OpenSession(h.ID, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	_, n := r.waitState(t, 0, "hostkey")
	for range 3 { // an impatient user
		if err := a.Reconnect(sid, 80, 24); err != nil {
			t.Fatal(err)
		}
	}
	r.mu.Lock()
	n = len(r.states)
	r.mu.Unlock()
	_, n = r.waitState(t, n, "hostkey")
	_ = a.AnswerHostKey(sid, true)
	_, n = r.waitState(t, n, "password")

	// The typed password belongs to the connection it was typed for.
	_, old, _ := a.session(sid)
	if err := a.Reconnect(sid, 80, 24); err != nil {
		t.Fatal(err)
	}
	old.ls.mu.Lock()
	old.savePw, old.hasSave = "go nham", true
	old.ls.mu.Unlock()
	_, n = r.waitState(t, n, "password")
	_ = a.AnswerPassword(sid, testPass, false, true)
	r.waitState(t, n, "open")
	time.Sleep(50 * time.Millisecond)
	if got, _ := a.RevealPassword(h.ID); got != "sai" {
		t.Fatalf("saved %q without being asked to", got)
	}
}

func TestClosingATabEndsTheQuestion(t *testing.T) {
	a, r, srv := openVault(t)
	h := addHost(t, a, srv, testPass)
	sid, err := a.OpenSession(h.ID, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	_, n := r.waitState(t, 0, "hostkey")
	_, at, _ := a.session(sid)
	_ = a.CloseSession(sid)
	select {
	case <-at.ctx.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("still connecting")
	}
	for _, err := range []error{a.AnswerHostKey(sid, true), a.AnswerPassword(sid, "x", true, true), a.Reconnect(sid, 80, 24), a.SessionInput(sid, "")} {
		if !errors.Is(err, errNoSession) {
			t.Errorf("late answer: %v", err)
		}
	}
	time.Sleep(50 * time.Millisecond)
	if k, _ := a.KnownHosts(); len(k) != 0 {
		t.Error("trusted the key of a closed tab")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.states) != n {
		t.Errorf("events after closing: %+v", r.states[n:])
	}
}

// A session whose shell has ended is forgotten together with its password: the
// tab closes itself and the frontend does not call CloseSession for it.
func TestEndedSessionIsForgotten(t *testing.T) {
	a, r, srv := openVault(t)
	h := addHost(t, a, srv, testPass)
	sid, err := a.OpenSession(h.ID, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	_, n := r.waitState(t, 0, "hostkey")
	_ = a.AnswerHostKey(sid, false)
	r.waitState(t, n, "closed")
	eventually(t, "session forgotten", func() bool { return a.tabs() == 0 })
	if err := a.Reconnect(sid, 80, 24); !errors.Is(err, errNoSession) {
		t.Errorf("reconnect: %v", err)
	}
}

// The user said yes, but the disk did not: the tab must say so.
func TestTrustThatCannotBeSaved(t *testing.T) {
	a, r, srv := openVault(t)
	h := addHost(t, a, srv, testPass)
	backups := filepath.Join(a.dataDir, "backups")
	if err := os.RemoveAll(backups); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(backups, nil, 0o600); err != nil { // no vault can be saved now
		t.Fatal(err)
	}
	sid, err := a.OpenSession(h.ID, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	_, n := r.waitState(t, 0, "hostkey")
	_ = a.AnswerHostKey(sid, true)
	st, _ := r.waitState(t, n, "lost")
	if !strings.Contains(st.Message, "Không lưu được fingerprint") {
		t.Errorf("message %q", st.Message)
	}
}

// A quick connection must warn about a changed key like any other.
func TestQuickConnectionKnowsTrustedKeys(t *testing.T) {
	a, r, srv := openVault(t)
	h := addHost(t, a, srv, testPass)
	_, n := connected(t, a, r, h)
	srv.mu.Lock()
	srv.signer = newSigner(t)
	srv.mu.Unlock()
	if _, err := a.OpenQuick("khac@"+hostPort(model.Host{Addr: srv.addr, Port: srv.port}), 80, 24); err != nil {
		t.Fatal(err)
	}
	if st, _ := r.waitState(t, n, "hostkey-changed"); st.HostKey.OldFingerprint == "" {
		t.Errorf("%+v", st.HostKey)
	}
}

func TestSaveQuickHostTwice(t *testing.T) {
	a, r, srv := openVault(t)
	sid, err := a.OpenQuick("root@"+hostPort(model.Host{Addr: srv.addr, Port: srv.port}), 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	_, n := r.waitState(t, 0, "hostkey")
	_ = a.AnswerHostKey(sid, true)
	_, n = r.waitState(t, n, "password")
	_ = a.AnswerPassword(sid, testPass, false, true)
	r.waitState(t, n, "open")
	ls, _, _ := a.session(sid)
	eventually(t, "distro", func() bool { ls.mu.Lock(); defer ls.mu.Unlock(); return ls.res.host.OS != "" })

	// Reconnecting asks nothing: the key is trusted and the password known.
	r.mu.Lock()
	n = len(r.states)
	r.mu.Unlock()
	if err := a.Reconnect(sid, 80, 24); err != nil {
		t.Fatal(err)
	}
	r.waitState(t, n, "open")

	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() { _, _ = a.SaveQuickHost(sid, "Nhanh") })
	}
	wg.Wait()
	l, _ := a.List()
	if len(l.Hosts) != 1 || l.Hosts[0].OS != "ubuntu" || l.Hosts[0].Name != "Nhanh" {
		t.Fatalf("%+v", l.Hosts)
	}
	if got, _ := a.RevealPassword(l.Hosts[0].ID); got != testPass {
		t.Error("password not saved")
	}
}

// The machine key has a passphrase. ~/.ssh is in a temporary folder here.
func TestMachineKeyPassphrase(t *testing.T) {
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	if i, err := sshkey.CreateMachine("test", "cum-tu-mat"); err != nil || !strings.HasPrefix(i.Path, home) {
		t.Fatalf("%+v %v", i, err)
	}
	a, r, srv := openVault(t)
	h, err := a.SaveHost(HostInput{Name: "May", Addr: srv.addr, Port: srv.port, User: "root", Auth: model.AuthMachine})
	if err != nil {
		t.Fatal(err)
	}
	sid, err := a.OpenSession(h.ID, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	st, n := r.waitState(t, 0, "password")
	if st.CanSave {
		t.Error("offered to save the passphrase as the password of the host")
	}
	// The window is measured while the question is open.
	if err := a.SessionResize(sid, 132, 43); err != nil {
		t.Fatal(err)
	}
	_ = a.AnswerPassword(sid, "sai", false, true)
	_, n = r.waitState(t, n, "lost")

	if err := a.Reconnect(sid, 0, 0); err != nil { // no size: the terminal is not drawn yet
		t.Fatal(err)
	}
	_, n = r.waitState(t, n, "password")
	_ = a.AnswerPassword(sid, "cum-tu-mat", false, true)
	_, n = r.waitState(t, n, "hostkey")
	_ = a.AnswerHostKey(sid, true)
	_, n = r.waitState(t, n, "password") // this server only takes passwords
	_ = a.AnswerPassword(sid, testPass, false, true)
	_, n = r.waitState(t, n, "open")
	srv.mu.Lock()
	pty := srv.pty
	srv.mu.Unlock()
	if pty != "132x43" {
		t.Errorf("terminal opened as %s", pty)
	}
	eventually(t, "passphrase remembered", func() bool { return a.cachedPassphrase() == "cum-tu-mat" })

	// The key was replaced by one with another passphrase: ask again.
	a.mu.Lock()
	a.machPass = "cua key cu"
	a.mu.Unlock()
	if err := a.Reconnect(sid, 80, 24); err != nil {
		t.Fatal(err)
	}
	_, n = r.waitState(t, n, "lost")
	if err := a.Reconnect(sid, 80, 24); err != nil {
		t.Fatal(err)
	}
	if st, _ := r.waitState(t, n, "password"); !strings.Contains(st.Message, "Key của máy này") {
		t.Errorf("asked %q", st.Message)
	}
	if err := a.InstallKey(h.ID, "machine"); err == nil || !strings.Contains(err.Error(), "một lần") {
		t.Errorf("install: %v", err)
	}

	if err := a.Lock(); err != nil {
		t.Fatal(err)
	}
	if a.cachedPassphrase() != "" {
		t.Error("passphrase kept after Lock")
	}
}

func TestLockWithSessions(t *testing.T) {
	a, r, srv := openVault(t)
	h := addHost(t, a, srv, testPass)
	sid, n := connected(t, a, r, h)
	asking, err := a.OpenQuick("khac@"+hostPort(model.Host{Addr: srv.addr, Port: srv.port}), 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	r.waitState(t, n, "password")
	res, err := a.resolveHost(h.ID) // a click on the host just before
	if err != nil {
		t.Fatal(err)
	}
	within("Lock", func() { _ = a.Lock() })
	if _, err := a.open(res, false, 80, 24); !errors.Is(err, vault.ErrLocked) || a.tabs() != 0 {
		t.Errorf("a session was opened on a locked vault: %v", err)
	}
	for _, id := range []string{sid, asking} {
		if err := a.SessionInput(id, base64.StdEncoding.EncodeToString([]byte("x"))); !errors.Is(err, errNoSession) {
			t.Errorf("%v", err)
		}
	}
}

func TestUnlockTwice(t *testing.T) {
	a, _, _ := openVault(t)
	if err := a.Lock(); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 3 {
		wg.Go(func() {
			if err := a.Unlock(testMaster, false, false); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	first, log := a.syncer, a.log
	if err := a.Unlock(testMaster, false, false); err != nil {
		t.Fatal(err)
	}
	if a.syncer != first || a.log != log {
		t.Error("a second set of workers was started")
	}
	if l, _ := a.Logs(); l == nil {
		t.Error("no logs")
	}
}

// When the computer cannot be remembered the vault is open all the same, and
// above all the recovery code is not lost.
func TestRememberFails(t *testing.T) {
	a, _ := testApp(t, t.TempDir())
	if err := os.MkdirAll(filepath.Join(a.rememberFile(), "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	code, err := a.CreateVault(testMaster, true)
	if err != nil || code == "" || a.Status().State != "open" || a.syncer == nil {
		t.Fatalf("%q %v %+v", code, err, a.Status())
	}
	a.closeVault()
	if err := a.Unlock(code, true, true); err != nil || a.syncer == nil {
		t.Fatalf("%v", err)
	}
}

// Wails runs startup while the page is already asking.
func TestStatusWaitsForStartup(t *testing.T) {
	a, _ := testApp(t, t.TempDir())
	a.booting = make(chan struct{})
	got := make(chan Status, 1)
	go func() { got <- a.Status() }()
	select {
	case <-got:
		t.Fatal("answered too early")
	case <-time.After(30 * time.Millisecond):
	}
	if _, err := a.CreateVault(testMaster, true); err != nil {
		t.Fatal(err)
	}
	close(a.booting)
	if st := <-got; st.State != "open" {
		t.Errorf("%+v", st)
	}
}

func TestAutoReconnect(t *testing.T) {
	a, r := testApp(t, t.TempDir())
	if _, err := a.CreateVault(testMaster, false); err != nil {
		t.Fatal(err)
	}
	srv := startServer(t)
	h := addHost(t, a, srv, testPass)
	sid, err := a.OpenSession(h.ID, 90, 30)
	if err != nil {
		t.Fatal(err)
	}
	_, n := r.waitState(t, 0, "hostkey")
	_ = a.AnswerHostKey(sid, true)
	_, n = r.waitState(t, n, "open")
	srv.drop()
	st, n := r.waitState(t, n, "lost")
	if !st.Retry || st.StartedAt == 0 {
		t.Fatalf("a dropped connection can be retried: %+v", st)
	}
	sessions := func() (c int) {
		list, err := a.Logs()
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range list {
			if e.Kind == "session" {
				c++
			}
		}
		return c
	}

	// While the VPS is down every try fails; the log is not filled with them.
	res := a.sessions[sid].res
	a.sessions[sid].res.host.Port = 1
	_ = a.store.Update(func(d *model.Data) error { d.Hosts[0].Port = 1; d.Hosts[0].Touch(); return nil })
	for range 3 {
		if err := a.AutoReconnect(sid); err != nil {
			t.Fatal(err)
		}
		if st, n = r.waitState(t, n, "lost"); !st.Retry || st.StartedAt != 0 {
			t.Fatalf("refused: %+v", st)
		}
	}
	if c := sessions(); c != 1 {
		t.Fatalf("%d log entries after failed tries, want 1", c)
	}
	_ = a.store.Update(func(d *model.Data) error { d.Hosts[0].Port = res.host.Port; d.Hosts[0].Touch(); return nil })
	if err := a.AutoReconnect(sid); err != nil {
		t.Fatal(err)
	}
	r.waitState(t, n, "open")
	if c := sessions(); c != 2 {
		t.Fatalf("%d log entries after reconnecting, want 2", c)
	}
}
