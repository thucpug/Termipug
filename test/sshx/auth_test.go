package sshx

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

// answers returns a Password callback giving the answers in turn.
func answers(list ...string) func(context.Context, string) (string, bool) {
	return func(context.Context, string) (string, bool) {
		if len(list) == 0 {
			return "", false
		}
		a := list[0]
		list = list[1:]
		return a, true
	}
}

func openAndClose(t *testing.T, tg Target, h *handler) {
	t.Helper()
	s := dial(tg, h)
	h.mustOpen(t)
	s.Close()
	if err := h.result(t); err != nil {
		t.Error(err)
	}
}

func wantAttempts(t *testing.T, srv *testServer, want ...string) {
	t.Helper()
	if got := srv.seen(); !slices.Equal(got, want) {
		t.Errorf("attempts %q, want %q", got, want)
	}
}

func TestPasswordRetry(t *testing.T) {
	checkLeaks(t)
	srv := newServer(t).start()
	h := newHandler()
	h.password = answers("typo", testPassword)
	tg := srv.target()
	tg.Creds.Password = "old"
	openAndClose(t, tg, h)
	wantAttempts(t, srv, "password:old", "password:typo", "password:"+testPassword)
	if srv.dialCount() != 1 {
		t.Errorf("%d connections", srv.dialCount())
	}
}

func TestPasswordGivesUpAfterThree(t *testing.T) {
	checkLeaks(t)
	srv := newServer(t).start()
	h := newHandler()
	h.password = answers("wrong-1", "wrong-2", "wrong-3", testPassword)
	tg := srv.target()
	tg.Creds.Password = "wrong-0"
	dial(tg, h)
	err := h.result(t)
	if !errors.Is(err, ErrAuth) || strings.Contains(err.Error(), "wrong-") {
		t.Errorf("got %v", err)
	}
	if _, n := h.promptCount(); n != 3 {
		t.Errorf("asked %d times", n)
	}
}

func TestPasswordCancelled(t *testing.T) {
	checkLeaks(t)
	srv := newServer(t).start()
	h := newHandler()
	tg := srv.target()
	tg.Creds.Password = ""
	dial(tg, h)
	if err := h.result(t); !errors.Is(err, ErrAuth) {
		t.Errorf("got %v", err)
	}
	wantAttempts(t, srv) // nothing was tried with an empty password
}

func TestKeyboardInteractive(t *testing.T) {
	checkLeaks(t)
	srv := newServer(t)
	srv.cfg.PasswordCallback = nil
	srv.cfg.KeyboardInteractiveCallback = srv.askPassword
	srv.start()
	openAndClose(t, srv.target(), newHandler())

	h := newHandler()
	h.password = answers("typo", testPassword)
	tg := srv.target()
	tg.Creds.Password = ""
	openAndClose(t, tg, h)
	wantAttempts(t, srv, "kbd:"+testPassword, "kbd:typo", "kbd:"+testPassword)
}

func TestKeyboardInteractiveSecondQuestionIsAsked(t *testing.T) {
	checkLeaks(t)
	srv := newServer(t)
	srv.cfg.PasswordCallback = nil
	srv.cfg.KeyboardInteractiveCallback = func(_ ssh.ConnMetadata, ask ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
		a, err := ask("", "", []string{"Password: ", "Verification code: "}, []bool{false, false})
		if err != nil || a[0] != testPassword || a[1] != "123456" {
			return nil, errors.New("no")
		}
		_, err = ask("", "welcome", nil, nil)
		return nil, err
	}
	srv.start()
	h := newHandler()
	h.password = answers("123456")
	openAndClose(t, srv.target(), h)
	if len(h.reasons) != 1 || !strings.Contains(h.reasons[0], "Verification code") {
		t.Errorf("reasons %q", h.reasons)
	}
}

func TestOrderKeyPasswordKeyboard(t *testing.T) {
	checkLeaks(t)
	srv := newServer(t)
	srv.cfg.PublicKeyCallback = srv.acceptKey(nil)
	srv.cfg.KeyboardInteractiveCallback = srv.askPassword
	srv.start()
	pem, _ := newKey(t, "")
	tg := srv.target()
	tg.Creds = Credentials{PrivateKey: pem, Password: "bad"}
	h := newHandler()
	h.password = answers("bad2", "bad3", testPassword)
	openAndClose(t, tg, h)
	wantAttempts(t, srv, "key:ssh-ed25519", "password:bad", "kbd:bad", "password:bad2", "password:bad3", "password:"+testPassword)
	if srv.dialCount() != 1 {
		t.Errorf("%d connections", srv.dialCount())
	}
}

func TestPrivateKeys(t *testing.T) {
	checkLeaks(t)
	pem, pub := newKey(t, "")
	enc, encPub := newKey(t, "open sesame")
	cases := []struct {
		name  string
		creds Credentials
		pub   ssh.PublicKey
		ok    bool
		says  string
	}{
		{"plain", Credentials{PrivateKey: pem}, pub, true, ""},
		{"plain with needless passphrase", Credentials{PrivateKey: pem, Passphrase: "x"}, pub, true, ""},
		{"encrypted", Credentials{PrivateKey: enc, Passphrase: "open sesame"}, encPub, true, ""},
		{"passphrase missing", Credentials{PrivateKey: enc}, encPub, false, "passphrase"},
		{"passphrase wrong", Credentials{PrivateKey: enc, Passphrase: "hunter2"}, encPub, false, "Passphrase"},
		{"garbage", Credentials{PrivateKey: []byte("hunter2")}, pub, false, "private key"},
		{"not installed", Credentials{PrivateKey: pem}, encPub, false, "key"},
		{"no key at all", Credentials{Password: "hunter2"}, pub, false, "key"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv := newServer(t)
			srv.cfg.PasswordCallback = nil
			srv.cfg.PublicKeyCallback = srv.acceptKey(c.pub)
			srv.start()
			tg := srv.target()
			tg.Creds = c.creds
			h := newHandler()
			if c.ok {
				openAndClose(t, tg, h)
				return
			}
			dial(tg, h)
			err := h.result(t)
			if !errors.Is(err, ErrAuth) || !strings.Contains(err.Error(), c.says) || strings.Contains(err.Error(), "hunter2") {
				t.Errorf("got %v", err)
			}
		})
	}
}

func TestBadKeyFallsBackToPassword(t *testing.T) {
	checkLeaks(t)
	enc, _ := newKey(t, "x")
	srv := newServer(t).start()
	tg := srv.target()
	tg.Creds.PrivateKey = enc
	openAndClose(t, tg, newHandler())
}

func TestKeyThenPassword(t *testing.T) {
	checkLeaks(t)
	pem, pub := newKey(t, "")
	srv := newServer(t)
	srv.cfg.PasswordCallback = nil
	check := srv.acceptKey(pub)
	srv.cfg.PublicKeyCallback = func(c ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
		if _, err := check(c, k); err != nil {
			return nil, err
		}
		return nil, &ssh.PartialSuccessError{Next: ssh.ServerAuthCallbacks{PasswordCallback: srv.checkPassword}}
	}
	srv.start()
	tg := srv.target()
	tg.Creds = Credentials{PrivateKey: pem}
	h := newHandler()
	h.password = answers("bad", testPassword)
	openAndClose(t, tg, h)
}

// A server with a low MaxAuthTries hangs up before the user can answer. The
// answer must still be used, on a new connection, without offering again what
// was already refused.
func TestMaxAuthTriesReconnects(t *testing.T) {
	checkLeaks(t)
	srv := newServer(t)
	srv.cfg.MaxAuthTries = 2
	srv.cfg.KeyboardInteractiveCallback = srv.askPassword
	srv.start()
	h := newHandler()
	h.password = answers("bad1", testPassword)
	tg := srv.target()
	tg.Creds.Password = "bad0"
	openAndClose(t, tg, h)
	wantAttempts(t, srv, "password:bad0", "kbd:bad0", "password:bad1", "password:"+testPassword)
	if hk, pw := h.promptCount(); hk != 1 || pw != 2 {
		t.Errorf("prompts: %d host key, %d password", hk, pw)
	}
}

func TestServerGivesUpDuringPasswordPrompt(t *testing.T) {
	checkLeaks(t)
	srv := newServer(t).start()
	h := newHandler()
	h.password = func(context.Context, string) (string, bool) { srv.dropAll(); return testPassword, true }
	tg := srv.target()
	tg.Creds.Password = ""
	openAndClose(t, tg, h)
	if hk, pw := h.promptCount(); hk != 1 || pw != 1 {
		t.Errorf("prompts: %d host key, %d password", hk, pw)
	}
}
