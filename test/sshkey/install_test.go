package sshkey

import (
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func publicLine(t *testing.T, comment string) string {
	t.Helper()
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	k, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k))) + " " + comment
}

// posixShell finds sh, also the one of Git for Windows.
func posixShell(t *testing.T) string {
	t.Helper()
	for _, p := range []string{"sh", `C:\Program Files\Git\bin\sh.exe`} {
		if p, err := exec.LookPath(p); err == nil {
			return p
		}
	}
	t.Skip("no sh")
	return ""
}

// remote runs scripts with HOME set to a temp folder, like sshd would run them.
type remote struct {
	t        *testing.T
	sh, home string
}

func newRemote(t *testing.T) *remote {
	r := &remote{t, posixShell(t), t.TempDir()}
	// Never go on unless "cd" really leads to the temp folder.
	if out, err := r.run(`cd && : > marker`, ""); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if _, err := os.Stat(filepath.Join(r.home, "marker")); err != nil {
		t.Fatal("HOME is not honoured, refusing to run the script")
	}
	return r
}

func (r *remote) run(cmd, stdin string) (string, error) {
	c := exec.Command(r.sh, "-c", cmd)
	c.Dir = r.home
	c.Env = append(os.Environ(), "HOME="+filepath.ToSlash(r.home))
	c.Stdin = strings.NewReader(stdin)
	out, err := c.CombinedOutput()
	return string(out), err
}

func (r *remote) file() string { return filepath.Join(r.home, ".ssh", "authorized_keys") }

func (r *remote) install(line string) {
	r.t.Helper()
	cmd, stdin := InstallCommand(line)
	if out, err := r.run(cmd, string(stdin)); err != nil || out != "" {
		r.t.Fatalf("install: %v %s", err, out)
	}
}

func (r *remote) content() string {
	r.t.Helper()
	b, err := os.ReadFile(r.file())
	if err != nil {
		r.t.Fatal(err)
	}
	return string(b)
}

func TestInstallCommandIsConstant(t *testing.T) {
	a, _ := InstallCommand(publicLine(t, "me"))
	b, in := InstallCommand(publicLine(t, "'; touch /tmp/pwned #"))
	if a != b {
		t.Error("the command depends on the key")
	}
	if !strings.HasSuffix(string(in), " '; touch /tmp/pwned #\n") {
		t.Errorf("stdin %q", in)
	}
	for _, want := range []string{"chmod 700 .ssh", "chmod 600"} {
		if !strings.Contains(a, want) {
			t.Errorf("no %q in %s", want, a)
		}
	}
	if strings.Contains(a, "\n") || strings.Count(a, "'") != 2 {
		t.Errorf("not safe to pass through any login shell: %s", a)
	}
}

func TestInstallCreatesAndRepeats(t *testing.T) {
	r := newRemote(t)
	line := publicLine(t, "me@pc $(touch pwned) `touch pwned` \"; touch pwned; '")
	r.install(line)
	r.install(line)
	r.install(strings.TrimSuffix(line, "'") + "other comment")
	if r.content() != line+"\n" {
		t.Errorf("content %q", r.content())
	}
	if _, err := os.Stat(filepath.Join(r.home, "pwned")); err == nil {
		t.Error("the comment was executed")
	}
}

func TestInstallKeepsWhatIsThere(t *testing.T) {
	r := newRemote(t)
	a, b, c := publicLine(t, "a"), publicLine(t, "b"), publicLine(t, "c")
	os.Mkdir(filepath.Join(r.home, ".ssh"), 0o755)
	os.WriteFile(r.file(), []byte("# "+b+"\n"+a), 0o644) // no newline at the end
	r.install(b)
	r.install(c)
	r.install(a)
	if want := "# " + b + "\n" + a + "\n" + b + "\n" + c + "\n"; r.content() != want {
		t.Errorf("content %q, want %q", r.content(), want)
	}
}

func TestInstallRefusesBadLines(t *testing.T) {
	r := newRemote(t)
	good := publicLine(t, "x")
	for _, line := range []string{"", "  \n", "not a key", "-----BEGIN OPENSSH PRIVATE KEY-----\nabc"} {
		cmd, stdin := InstallCommand(line)
		if out, err := r.run(cmd, string(stdin)); err == nil {
			t.Errorf("%q accepted: %s", line, out)
		}
	}
	if _, err := os.Stat(r.file()); err == nil {
		t.Error("file created for a bad key")
	}
	// A second line must not slip in.
	r.install(good + "\r\n" + publicLine(t, "intruder"))
	if r.content() != good+"\n" {
		t.Errorf("content %q", r.content())
	}
}
