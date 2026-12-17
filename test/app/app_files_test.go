package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"termipug/internal/remote"
)

// filesApp has an open tab on a server whose files are in memory.
func filesApp(t *testing.T) (a *App, r *recorder, srv *sshServer, sid string) {
	t.Helper()
	a, r, srv = openVault(t)
	mem := sftp.InMemHandler()
	srv.sftp = func(ch ssh.Channel) { _ = sftp.NewRequestServer(ch, mem).Serve() }
	sid, _ = connected(t, a, r, addHost(t, a, srv, testPass))
	for _, d := range []string{"etc", "etc/app"} {
		if err := a.MakeDir(sid, "/"+filepath.ToSlash(filepath.Dir(d)), filepath.Base(d)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := a.SaveFile(sid, "/etc/app/x.conf", "port=1\n", false, ""); err != nil {
		t.Fatal(err)
	}
	return a, r, srv, sid
}

func (r *recorder) waitDownload(t *testing.T, id string) (st uploadState) {
	t.Helper()
	eventually(t, "the download ends", func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		for _, s := range r.downs {
			if s.ID == id {
				st = s
			}
		}
		return st.State != "" && st.State != "running"
	})
	return st
}

func TestFiles(t *testing.T) {
	a, r, _, sid := filesApp(t)
	l, err := a.ListFiles(sid, "")
	if err != nil || l.Dir != "/" || len(l.Entries) != 1 {
		t.Fatalf("%+v %v", l, err)
	}
	x, err := a.ReadFile(sid, "/etc/app/x.conf")
	if err != nil || x.Text != "port=1\n" {
		t.Fatalf("%+v %v", x, err)
	}
	s, err := a.SaveFile(sid, "/etc/app/x.conf", "port=2\n", x.CRLF, x.Stamp)
	if err != nil || s.Changed || s.Stamp == x.Stamp {
		t.Fatalf("%+v %v", s, err)
	}
	if s, err := a.SaveFile(sid, "/etc/app/x.conf", "port=3\n", x.CRLF, x.Stamp); err != nil || !s.Changed {
		t.Fatalf("an old stamp: %+v %v", s, err)
	}
	if err := a.RenameFile(sid, "/etc/app/x.conf", "y.conf"); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	a.ask.save = func(_, name string) (string, error) { return filepath.Join(dir, name), nil }
	a.ask.folder = func(string) (string, error) { return dir, nil }
	for range 2 { // the second folder gets a name of its own
		id, err := a.Download(sid, []string{"/etc/app"})
		if err != nil {
			t.Fatal(err)
		}
		if st := r.waitDownload(t, id); st.State != "done" || st.Files != 1 {
			t.Fatalf("%+v", st)
		}
		eventually(t, "the next one may start", func() bool { ls, _, _ := a.session(sid); ls.mu.Lock(); defer ls.mu.Unlock(); return ls.download == nil })
	}
	id, err := a.Download(sid, []string{"/etc/app/y.conf"})
	if err != nil {
		t.Fatal(err)
	}
	r.waitDownload(t, id)
	for _, p := range []string{"app/y.conf", "app (2)/y.conf", "y.conf"} {
		if b, _ := os.ReadFile(filepath.Join(dir, p)); string(b) != "port=2\n" {
			t.Errorf("%s: %q", p, b)
		}
	}
	a.ask.save = func(string, string) (string, error) { return "", nil }
	if id, err := a.Download(sid, []string{"/etc/app/y.conf"}); id != "" || err != nil {
		t.Fatal("cancelled dialog:", id, err)
	}

	local := filepath.Join(dir, "y.conf")
	p, err := a.PrepareUploadTo(sid, []string{local}, "/etc/app")
	if err != nil || len(p.Existing) != 1 || !p.Writable || p.Guessed || p.Files != 1 {
		t.Fatalf("%+v %v", p, err)
	}

	if err := a.DeleteFiles(sid, []string{"/etc"}); err == nil {
		t.Fatal("deleted /etc")
	}
	if err := a.DeleteFiles(sid, []string{"/etc/app"}); err != nil {
		t.Fatal(err)
	}
	if l, _ := a.ListFiles(sid, "/etc"); len(l.Entries) != 0 {
		t.Fatalf("%+v", l)
	}
	logs, _ := a.Logs()
	n := 0
	for _, e := range logs {
		if strings.Contains(e.Result, "/etc/app") && !strings.Contains(e.Result, "port=") {
			n++
		}
	}
	if n < 6 {
		t.Errorf("%d log lines: %+v", n, logs)
	}
}

func TestFilesAfterReconnect(t *testing.T) {
	a, r, srv, sid := filesApp(t)
	srv.drop()
	_, n := r.waitState(t, 0, "lost")
	if _, err := a.ListFiles(sid, "/etc"); err == nil || err.Error() != errFilesOffline.Error() {
		t.Fatal(err)
	}
	if err := a.Reconnect(sid, 80, 24); err != nil {
		t.Fatal(err)
	}
	r.waitState(t, n, "open")
	if l, err := a.ListFiles(sid, "/etc/app"); err != nil || len(l.Entries) != 1 {
		t.Fatalf("%+v %v", l, err)
	}
}

// The panel asks where the shell is without any names to look for.
func TestShellDirectory(t *testing.T) {
	eachShell(t, func(t *testing.T, sh *shell) {
		if p, err := findTarget(t.Context(), sh, nil, "/proc", "$PPID"); err != nil || p.Dir != sh.dir || len(p.Existing) != 0 {
			t.Fatalf("%+v %v", p, err)
		}
	})
}

func TestNoSFTP(t *testing.T) {
	a, r, srv := openVault(t)
	sid, _ := connected(t, a, r, addHost(t, a, srv, testPass)) // srv.sftp is nil: refused
	if _, err := a.ListFiles(sid, "/"); err == nil || !strings.Contains(err.Error(), "SFTP") {
		t.Fatal(err)
	}
}

// A server that stops answering does not keep the panel waiting.
func TestSilentSFTP(t *testing.T) {
	was := filesTimeout
	filesTimeout = 300 * time.Millisecond
	defer func() { filesTimeout = was }()
	a, r, srv := openVault(t)
	hold := make(chan struct{})
	defer close(hold)
	srv.sftp = func(ssh.Channel) { <-hold }
	sid, _ := connected(t, a, r, addHost(t, a, srv, testPass))
	start := time.Now()
	if _, err := a.ListFiles(sid, "/"); err == nil || time.Since(start) > 5*time.Second {
		t.Fatal(err, time.Since(start))
	}
}

func TestDownloadCutOff(t *testing.T) {
	a, r, srv, sid := filesApp(t)
	if _, err := a.SaveFile(sid, "/etc/app/big", strings.Repeat("x", remote.MaxText), false, ""); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	a.ask.save = func(_, name string) (string, error) { srv.drop(); return filepath.Join(dir, name), nil }
	id, err := a.Download(sid, []string{"/etc/app/big"})
	if err == nil {
		if st := r.waitDownload(t, id); st.State != "error" || st.Message == "" {
			t.Fatalf("%+v", st)
		}
	}
	eventually(t, "nothing is left behind", func() bool { l, _ := os.ReadDir(dir); return len(l) == 0 })
}
