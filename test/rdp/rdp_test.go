//go:build windows

package rdp

import (
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

const (
	addr   = "termipug-test.invalid"
	target = "TERMSRV/" + addr
)

// TestMain also plays the part of mstsc: a window that is open until its
// standard input is closed.
func TestMain(m *testing.M) {
	if os.Getenv("TERMIPUG_TEST_WINDOW") != "" {
		_, _ = io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// open opens a window; shut closes it and waits until everything is cleaned up.
func open(t *testing.T, user, password string) (shut func()) {
	t.Helper()
	var in io.WriteCloser
	was := command
	command = func(Target) *exec.Cmd {
		c := exec.Command(os.Args[0])
		c.Env = append(os.Environ(), "TERMIPUG_TEST_WINDOW=1")
		in, _ = c.StdinPipe()
		return c
	}
	defer func() { command = was }()
	w, err := Open(Target{Addr: addr, Port: 3389, User: user, Password: password})
	if err != nil {
		t.Fatal(err)
	}
	shut = func() { in.Close(); w.Wait() }
	t.Cleanup(shut)
	return shut
}

func saved(t *testing.T) string {
	t.Helper()
	c, err := readCred(target)
	if err != nil {
		t.Fatal(err)
	}
	if c == nil {
		return ""
	}
	return c.user + "/" + c.password
}

func want(t *testing.T, what, want string) {
	t.Helper()
	if got := saved(t); got != want {
		t.Fatalf("%s: %q, want %q", what, got, want)
	}
}

func TestLend(t *testing.T) {
	shut := open(t, "Administrator", "mật khẩu S3cret")
	want(t, "open", "Administrator/mật khẩu S3cret")
	shut()
	want(t, "closed", "")
}

func TestGivesBackTheUsersOwn(t *testing.T) {
	if err := writeCred(target, cred{user: "toi", password: "cua-toi", persist: persistLocalMachine}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { deleteCred(target) })
	shut := open(t, "Administrator", "pw")
	want(t, "open", "Administrator/pw")
	shut()
	want(t, "closed", "toi/cua-toi")
	if c, _ := readCred(target); c.persist != persistLocalMachine {
		t.Fatal("no longer kept after signing out of Windows")
	}
}

// What a crash left behind is not the user's own.
func TestLeftoverIsDropped(t *testing.T) {
	if err := writeCred(target, cred{user: "cu", password: "cu", comment: mark, persist: persistSession}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { deleteCred(target) })
	open(t, "Administrator", "pw")()
	want(t, "closed", "")
}

func TestTwoWindowsOneAddress(t *testing.T) {
	first := open(t, "a", "1")
	second := open(t, "b", "2")
	want(t, "both open", "b/2")
	first()
	want(t, "one open", "b/2")
	second()
	want(t, "closed", "")
}

func TestForget(t *testing.T) {
	old := open(t, "a", "1")
	Forget()
	want(t, "forgotten", "")
	shut := open(t, "b", "2")
	old() // must not take back what it did not lend
	want(t, "opened again", "b/2")
	shut()
	want(t, "closed", "")
}

func TestNoPassword(t *testing.T) {
	open(t, "Administrator", "")
	want(t, "no password", "")
}

func TestArgs(t *testing.T) {
	for addr, want := range map[string]string{"203.0.113.5": "/v:203.0.113.5:3390", "2001:db8::1": "/v:[2001:db8::1]:3390"} {
		c := command(Target{Addr: addr, Port: 3390, User: "u", Password: "S3cret"})
		if !strings.HasSuffix(strings.ToLower(c.Path), `\mstsc.exe`) || !slices.Equal(c.Args[1:], []string{want}) {
			t.Errorf("%q", c.Args)
		}
	}
}
