package sshx

import (
	"context"
	"errors"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"termipug/internal/i18n"
)

// The app tells a 2FA question from a password question by IsQuestion, never
// by the wording, which changes with the language.
func TestQuestionIsMarkedInBothLanguages(t *testing.T) {
	defer i18n.Set(i18n.Vietnamese)
	for _, lang := range []string{i18n.Vietnamese, i18n.English} {
		t.Run(lang, func(t *testing.T) {
			i18n.Set(lang)
			srv := newServer(t)
			srv.cfg.PasswordCallback = nil
			srv.cfg.KeyboardInteractiveCallback = func(_ ssh.ConnMetadata, ask ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
				a, err := ask("", "", []string{"Password: ", "Verification code: "}, []bool{false, false})
				if err != nil || a[0] != testPassword || a[1] != "123456" {
					return nil, errors.New("no")
				}
				return nil, nil
			}
			srv.start()
			tg := srv.target()
			// The typo goes with the first question, so the code is asked first, then
			// the password, then the code again.
			tg.Creds.Password = "typo"
			var kinds []bool
			h := newHandler()
			next := answers("000000", testPassword, "123456")
			h.password = func(ctx context.Context, reason string) (string, bool) {
				kinds = append(kinds, IsQuestion(ctx))
				return next(ctx, reason)
			}
			openAndClose(t, tg, h)
			h.mu.Lock()
			defer h.mu.Unlock()
			if len(kinds) == 0 || len(kinds) != len(h.reasons) {
				t.Fatalf("kinds %v, reasons %q", kinds, h.reasons)
			}
			sawPassword, sawQuestion := false, false
			for i, q := range kinds {
				code := strings.Contains(h.reasons[i], "Verification code")
				if q != code {
					t.Errorf("%q: IsQuestion %v", h.reasons[i], q)
				}
				sawPassword, sawQuestion = sawPassword || !q, sawQuestion || q
			}
			if !sawPassword || !sawQuestion {
				t.Errorf("reasons %q", h.reasons)
			}
		})
	}
}

// The sentinel errors keep their identity in both languages and show the
// language of the moment.
func TestSentinelsInBothLanguages(t *testing.T) {
	defer i18n.Set(i18n.Vietnamese)
	err := timeoutFailure()
	held := ErrAuth
	i18n.Set(i18n.English)
	if !errors.Is(err, ErrTimeout) || !errors.Is(&failure{"x", ErrAuth}, held) {
		t.Fatal("lost the kind")
	}
	if held.Error() != "The SSH login was refused." {
		t.Errorf("held sentinel: %q", held.Error())
	}
	if got := timeoutFailure().Error(); !strings.HasPrefix(got, "The server didn't respond") {
		t.Errorf("new failure: %q", got)
	}
	if _, _, _, err := ParseTarget("@host"); err == nil || err.Error() != "The user name before @ is missing." {
		t.Errorf("parse: %v", err)
	}
}
