package remote

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type pipes struct {
	io.Reader
	io.WriteCloser
}

// openSSH runs the sftp-server of Git for Windows, the program that most
// servers have, on a new directory.
func openSSH(t *testing.T) (f *FS, local, dir string) {
	t.Helper()
	const git = `C:\Program Files\Git\usr\`
	if _, err := os.Stat(git + `lib\ssh\sftp-server.exe`); err != nil {
		t.Skip("no sftp-server found")
	}
	local = t.TempDir()
	env := append(os.Environ(), "PATH="+git+"bin", "MSYS=winsymlinks:sys")
	sh := exec.Command(git+`bin\sh.exe`, "-c", "pwd; mkdir -p app/sub keep; echo giu > keep/file; printf 'a=1\\r\\n' > app/dos.ini; echo x > app/sub/x; ln -s ../keep app/link; ln -s ../keep/file app/flink; ln -s nowhere app/broken")
	sh.Dir, sh.Env = local, env
	out, err := sh.CombinedOutput()
	if err != nil {
		t.Fatal(err, string(out))
	}
	cmd := exec.Command(git + `lib\ssh\sftp-server.exe`)
	cmd.Dir, cmd.Env = local, env
	in, _ := cmd.StdinPipe()
	from, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { in.Close(); _ = cmd.Wait() })
	if f, err = Open(pipes{from, in}); err != nil {
		t.Fatal(err)
	}
	return f, local, strings.TrimSpace(string(out))
}

func TestOpenSSH(t *testing.T) {
	f, local, dir := openSSH(t)
	l, err := f.List(t.Context(), dir+"/app")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range l.Entries {
		s := e.Kind + " " + e.Name
		if e.Link {
			s += "@"
		}
		got = append(got, s)
	}
	if s := strings.Join(got, ", "); s != "dir link@, dir sub, other broken@, file dos.ini, file flink@" {
		t.Fatal(s)
	}

	ini := dir + "/app/dos.ini"
	x, err := f.ReadText(ini)
	if err != nil || x.Text != "a=1\n" || !x.CRLF {
		t.Fatalf("%+v %v", x, err)
	}
	stamp, err := f.WriteText(ini, "a=2\nb=é\n", x.CRLF, x.Stamp)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(local, "app", "dos.ini")); string(b) != "a=2\r\nb=é\r\n" {
		t.Fatalf("%q", b)
	}
	if _, err := f.WriteText(ini, "x", false, x.Stamp); !errors.Is(err, ErrChanged) {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(local, "app", "dos.ini")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteText(ini, "x", false, stamp); !errors.Is(err, ErrChanged) {
		t.Fatal(err)
	}
	if _, err := f.WriteText(ini, "x", false, ""); err != nil {
		t.Fatal(err)
	}
	// Saving through a link changes the file, not the link.
	if _, err := f.WriteText(dir+"/app/flink", "moi\n", false, ""); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(local, "keep", "file")); string(b) != "moi\n" {
		t.Fatalf("%q", b)
	}

	if err := f.Mkdir(dir, "mới"); err != nil {
		t.Fatal(err)
	}
	if err := f.Rename(dir+"/mới", "app"); err == nil {
		t.Fatal("renamed onto another one")
	}
	if err := f.Rename(dir+"/mới", "it's $(x)"); err != nil {
		t.Fatal(err)
	}

	dest := filepath.Join(t.TempDir(), "app")
	if p, err := fetch(t, f, dir+"/app", dest); err != nil || p.FilesDone != 3 || p.Skipped != 2 {
		t.Fatalf("%+v %v", p, err)
	}
	if b, _ := os.ReadFile(filepath.Join(dest, "flink")); string(b) != "moi\n" {
		t.Fatalf("%q", b)
	}

	if err := f.Delete(t.Context(), dir+"/app"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(local, "keep", "file")); string(b) != "moi\n" {
		t.Fatal("followed a link")
	}
	if l, _ := f.List(t.Context(), dir); len(l.Entries) != 2 {
		t.Fatalf("%+v", l.Entries)
	}
	if _, err := f.ReadText(dir + "/khong-co"); err == nil || !strings.Contains(err.Error(), "khong-co") {
		t.Fatal(err)
	}
}
