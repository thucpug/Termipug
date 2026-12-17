package main

import (
	"archive/zip"
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

const sftpServer = `C:\Program Files\Git\usr\lib\ssh\sftp-server.exe`

// realFiles has an open tab on a server with a real shell, tar and sftp-server,
// all of them in the directory of sh.
func realFiles(t *testing.T, sh *shell) (a *App, r *recorder, srv *sshServer, sid string) {
	t.Helper()
	if _, err := os.Stat(sftpServer); err != nil {
		t.Skip("no sftp-server found")
	}
	a, r, srv = openVault(t)
	srv.exec = func(cmd string, ch ssh.Channel) uint32 { return sh.serve(cmd, ch, ch) }
	srv.sftp = func(ch ssh.Channel) {
		c := exec.Command(sftpServer)
		c.Dir, c.Env = sh.home, sh.env
		in, _ := c.StdinPipe()
		c.Stdout = ch
		if c.Start() != nil {
			return
		}
		_, _ = io.Copy(in, ch)
		in.Close()
		_ = c.Wait()
	}
	sid, _ = connected(t, a, r, addHost(t, a, srv, testPass))
	return a, r, srv, sid
}

func unzipped(t *testing.T, file string) map[string]string {
	t.Helper()
	z, err := zip.OpenReader(file)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	out := map[string]string{}
	for _, f := range z.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(r) // checks the sum, too
		if err != nil {
			t.Fatal(f.Name, err)
		}
		if _, twice := out[f.Name]; twice {
			t.Errorf("%s is there twice", f.Name)
		}
		out[f.Name] = string(b)
	}
	return out
}

func TestDownloadZip(t *testing.T) {
	eachShell(t, func(t *testing.T, sh *shell) {
		a, r, _, sid := realFiles(t, sh)
		big := strings.Repeat("0123456789abcdef", 200_000)
		put(t, sh.home, map[string]string{
			"it's $(x) -rf/a.txt": "1", "it's $(x) -rf/sâu/é  b.txt": "2", "it's $(x) -rf/big": big, "it's $(x) -rf/rỗng/": "", "it's $(x) -rf/.ẩn": "", "ngoài/x": "3", "-n": "4",
		})
		for i := range 300 {
			put(t, sh.home, map[string]string{fmt.Sprintf("it's $(x) -rf/many/%d", i): fmt.Sprint(i)})
		}
		sh.run(`cd "it's \$(x) -rf"; ln -s ../ngoài/x link; ln -s ../ngoài dirlink; ln -s . loop; ln -s nowhere broken; ln a.txt hard; ln -s "it's \$(x) -rf" ../top`)
		dir := t.TempDir()
		a.ask.save = func(_, name string) (string, error) { return filepath.Join(dir, name), nil }
		get := func(name string) (uploadState, string) {
			t.Helper()
			id, err := a.DownloadZip(sid, []string{sh.dir + "/" + name})
			if err != nil {
				t.Fatal(err)
			}
			st := r.waitDownload(t, id)
			eventually(t, "the next one may start", func() bool { ls, _, _ := a.session(sid); ls.mu.Lock(); defer ls.mu.Unlock(); return ls.download == nil })
			return st, filepath.Join(dir, name+".zip")
		}

		st, file := get("it's $(x) -rf")
		if st.State != "done" || st.Files != 306 || !strings.Contains(st.Message, "3") {
			t.Fatalf("%+v", st)
		}
		top := "it's $(x) -rf/"
		got := unzipped(t, file)
		for n, want := range map[string]string{"a.txt": "1", "hard": "1", "sâu/é  b.txt": "2", "big": big, "rỗng/": "", ".ẩn": "", "link": "3", "many/299": "299"} {
			if v, ok := got[top+n]; !ok || v != want {
				t.Errorf("%s missing or wrong", n)
			}
		}
		for n := range got {
			if !strings.HasPrefix(n, top) || strings.Contains(n, "loop") || strings.Contains(n, "dirlink") || strings.Contains(n, "broken") {
				t.Errorf("%s should not be there", n)
			}
		}

		// Through a link, and a single file with a name like an option.
		if st, file := get("top"); st.State != "done" || unzipped(t, file)["top/a.txt"] != "1" {
			t.Errorf("%+v", st)
		}
		if st, file := get("-n"); st.State != "done" || unzipped(t, file)["-n"] != "4" {
			t.Errorf("%+v", st)
		}

		if _, err := a.DownloadZip(sid, []string{sh.dir + "/khong-co"}); err == nil || !strings.Contains(err.Error(), "khong-co") {
			t.Error(err)
		}
		if id, err := a.DownloadZip(sid, []string{"/"}); err == nil {
			if st := r.waitDownload(t, id); st.State != "error" {
				t.Errorf("%+v", st)
			}
		}
		if l, _ := os.ReadDir(dir); len(l) != 3 {
			t.Errorf("left behind: %v", l)
		}
	})
}

// No zip is better than one that looks complete.
func TestZipCutOff(t *testing.T) {
	for name, c := range map[string]struct {
		script string
		status uint32
		want   string
	}{
		"half an archive":  {`head -c 3000 /dev/urandom | tar -czf - -C / --files-from /dev/null | head -c 10`, 0, "chưa đủ"},
		"tar was killed":   {`mkdir -p app; echo x > app/x; tar -cf - ./app | head -c 700 | gzip`, 137, "không nén được"},
		"no tar":           {`true`, 127, "gói tar"},
		"no such commands": {"", 0, "không cho chạy lệnh"},
	} {
		t.Run(name, func(t *testing.T) {
			eachShell(t, func(t *testing.T, sh *shell) {
				a, r, srv, sid := realFiles(t, sh)
				put(t, sh.home, map[string]string{"app/x": "x"})
				srv.exec = func(cmd string, ch ssh.Channel) uint32 {
					if c.script == "" {
						fmt.Fprint(ch, "This account is not available.\r\n")
						return 1
					}
					fmt.Fprint(ch, "Chào từ .bashrc\n"+outputMark)
					x := sh.cmd(c.script)
					x.Stdout = ch
					_ = x.Run()
					return c.status
				}
				dir := t.TempDir()
				a.ask.save = func(_, name string) (string, error) { return filepath.Join(dir, name), nil }
				id, err := a.DownloadZip(sid, []string{sh.dir + "/app"})
				if err != nil {
					t.Fatal(err)
				}
				if st := r.waitDownload(t, id); st.State != "error" || !strings.Contains(st.Message, c.want) {
					t.Errorf("%+v", st)
				}
				if l, _ := os.ReadDir(dir); len(l) != 0 {
					t.Errorf("left behind: %v", l)
				}
			})
		})
	}
}

func TestZipCancel(t *testing.T) {
	eachShell(t, func(t *testing.T, sh *shell) {
		a, r, srv, sid := realFiles(t, sh)
		put(t, sh.home, map[string]string{"app/x": "x"})
		srv.exec = func(cmd string, ch ssh.Channel) uint32 { // never ends by itself
			fmt.Fprint(ch, outputMark)
			_, _ = io.Copy(io.Discard, ch)
			return 0
		}
		dir := t.TempDir()
		a.ask.save = func(_, name string) (string, error) { return filepath.Join(dir, name), nil }
		id, err := a.DownloadZip(sid, []string{sh.dir + "/app"})
		if err != nil {
			t.Fatal(err)
		}
		a.CancelDownload(id)
		if st := r.waitDownload(t, id); st.State != "cancelled" {
			t.Errorf("%+v", st)
		}
		if l, _ := os.ReadDir(dir); len(l) != 0 {
			t.Errorf("left behind: %v", l)
		}
	})
}

func TestSkipPast(t *testing.T) {
	r := bufio.NewReader(strings.NewReader("xin chào\n\x00termi" + outputMark + "sau"))
	if err := skipPast(r, outputMark); err != nil {
		t.Fatal(err)
	}
	if b, _ := io.ReadAll(r); string(b) != "sau" {
		t.Fatalf("%q", b)
	}
	if skipPast(bufio.NewReader(strings.NewReader(strings.Repeat("x", 1<<17))), outputMark) == nil {
		t.Fatal("found nothing")
	}
}

func TestPickUpload(t *testing.T) {
	a, _ := testApp(t, t.TempDir())
	a.ask.files = func(string) ([]string, error) { return nil, nil }
	a.ask.folder = func(string) (string, error) { return `C:\x`, nil }
	if l, err := a.PickUpload(false); l == nil || len(l) != 0 || err != nil {
		t.Fatal(l, err)
	}
	if l, err := a.PickUpload(true); len(l) != 1 || l[0] != `C:\x` || err != nil {
		t.Fatal(l, err)
	}
}
