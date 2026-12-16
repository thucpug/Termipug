package main

import (
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"termipug/internal/i18n"
)

// startOTPServer asks for the password and a 2FA code in one
// keyboard-interactive exchange, and only accepts testPass with code.
func startOTPServer(t *testing.T, code string) *sshServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &sshServer{addr: "127.0.0.1", port: ln.Addr().(*net.TCPAddr).Port, signer: newSigner(t), os: "ubuntu"}
	cfg := &ssh.ServerConfig{KeyboardInteractiveCallback: func(_ ssh.ConnMetadata, ask ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
		a, err := ask("", "", []string{"Password: ", "Verification code: "}, []bool{false, false})
		if err != nil || a[0] != testPass || a[1] != code {
			return nil, errors.New("no")
		}
		return nil, nil
	}}
	cfg.AddHostKey(s.signer)
	t.Cleanup(func() { ln.Close(); s.drop() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			s.mu.Lock()
			s.conns = append(s.conns, c)
			s.mu.Unlock()
			go func() {
				_, chans, reqs, err := ssh.NewServerConn(c, cfg)
				if err != nil {
					return
				}
				go ssh.DiscardRequests(reqs)
				for nc := range chans {
					ch, creqs, err := nc.Accept()
					if err != nil {
						return
					}
					go func() {
						for r := range creqs {
							_ = r.Reply(true, nil)
							switch r.Type {
							case "shell":
								go func() {
									io.WriteString(ch, "$ ")
									_, _ = io.Copy(ch, ch)
									ch.Close()
								}()
							case "exec":
								io.WriteString(ch, "ID=ubuntu\n")
								_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ S uint32 }{0}))
								ch.Close()
							}
						}
					}()
				}
			}()
		}
	}()
	return s
}

// A 2FA code is never saved as the password, whatever the language: the app
// must not tell the two questions apart by their wording.
func TestTwoFactorCodeIsNotSaved(t *testing.T) {
	defer i18n.Set(i18n.Vietnamese)
	for _, lang := range []string{i18n.Vietnamese, i18n.English} {
		t.Run(lang, func(t *testing.T) {
			a, r := testApp(t, t.TempDir())
			if err := a.SetLanguage(lang); err != nil {
				t.Fatal(err)
			}
			if _, err := a.CreateVault(testMaster, false); err != nil {
				t.Fatal(err)
			}
			srv := startOTPServer(t, "424242")
			h := addHost(t, a, srv, "sai") // wrong: the code is asked, then the password
			sid, err := a.OpenSession(h.ID, 80, 24)
			if err != nil {
				t.Fatal(err)
			}
			_, n := r.waitState(t, 0, "hostkey")
			_ = a.AnswerHostKey(sid, true)

			st, n := r.waitState(t, n, "password")
			if st.CanSave || !strings.Contains(st.Message, "Verification code") {
				t.Fatalf("first question: %+v", st)
			}
			_ = a.AnswerPassword(sid, "000000", true, true)

			st, n = r.waitState(t, n, "password")
			if !st.CanSave || strings.Contains(st.Message, "Verification code") {
				t.Fatalf("password question: %+v", st)
			}
			_ = a.AnswerPassword(sid, testPass, true, true)

			st, n = r.waitState(t, n, "password")
			if st.CanSave || !strings.Contains(st.Message, "Verification code") {
				t.Fatalf("second code: %+v", st)
			}
			_ = a.AnswerPassword(sid, "424242", true, true)
			r.waitState(t, n, "open")
			got := "sai"
			for end := time.Now().Add(5 * time.Second); got == "sai" && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
				got, _ = a.RevealPassword(h.ID) // saved just after "open"
			}
			if got != testPass {
				t.Fatalf("saved %q as the password", got)
			}
		})
	}
}

// The same sync problem comes back in English after a change of language: it
// is not logged again, under either title.
func TestSyncProblemIsNotLoggedAgainAfterLanguageChange(t *testing.T) {
	defer i18n.Set(i18n.Vietnamese)
	g := newFakeGoogle(t)
	a := loggedIn(t, g, owner)
	g.mu.Lock()
	g.files[0].data = []byte("hong")
	g.files[0].rev++
	g.mu.Unlock()
	if a.SyncNow() == nil {
		t.Fatal("a broken file was accepted")
	}
	a.must(a.SetLanguage(i18n.English))
	for range 2 {
		if err := a.SyncNow(); err == nil || !strings.HasPrefix(a.Status().Sync.Message, "Couldn't read the vault file on Google Drive") {
			t.Fatalf("%v, %q", err, a.Status().Sync.Message)
		}
	}
	if n, m := a.logged("Đồng bộ Google Drive"), a.logged("Google Drive sync"); n+m != 1 {
		t.Errorf("%d + %d entries", n, m)
	}
}
