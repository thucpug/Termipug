package sshx

import (
	"crypto/x509"
	"errors"
	"slices"

	"golang.org/x/crypto/ssh"

	"termipug/internal/i18n"
)

const (
	maxPasswordPrompts = 3
	maxQuestions       = 6 // extra keyboard-interactive questions, e.g. 2FA codes

	methodKey      = "publickey"
	methodPassword = "password"
	methodKeyboard = "keyboard-interactive"
)

// authenticator picks the next login method. It outlives a connection: servers
// with a low MaxAuthTries, or an impatient login timer, hang up while the user
// is typing, and the login then goes on over a new connection without repeating
// what was already refused.
//
// Every failure counts against the server's MaxAuthTries (6 by default in
// OpenSSH), so the stored password is tried with both "password" and
// "keyboard-interactive" but a retyped one with a single method. The worst case,
// key + 2 + 3 retries, still fits.
type authenticator struct {
	user       string
	signer     ssh.Signer // nil: no usable key
	keyProblem string     // why the given key is not usable
	password   string
	havePw     bool
	ask        func(reason string, question bool) (string, error)
	link       *link // current connection

	rejected  map[string]bool // methods refused with the current credentials
	unheard   map[string]bool // methods once sent without getting any answer
	prompts   int
	questions int

	// state of the current connection
	started  bool // the server told us its methods
	progress bool // something new was tried or asked
	last     string
	heard    int64 // link.reads when last was sent
	partials int
	done     map[string]bool // accepted, but the server wants more
	pwDone   bool            // the password is among them
	verdict  error           // set when a callback decides to give up
}

func newAuthenticator(t Target) (*authenticator, error) {
	a := &authenticator{user: t.User, password: t.Creds.Password, havePw: t.Creds.Password != "", rejected: map[string]bool{}, unheard: map[string]bool{}}
	if len(t.Creds.PrivateKey) > 0 {
		var err error
		if a.signer, err = parseKey(t.Creds.PrivateKey, t.Creds.Passphrase); err != nil {
			if !a.havePw {
				return nil, err
			}
			a.keyProblem = err.Error() + " "
		}
	}
	return a, nil
}

func parseKey(pem []byte, passphrase string) (ssh.Signer, error) {
	signer, err := ssh.ParsePrivateKey(pem)
	var missing *ssh.PassphraseMissingError
	if errors.As(err, &missing) {
		if passphrase == "" {
			return nil, &failure{i18n.T("Private key có passphrase nhưng chưa có passphrase để mở. Hãy nhập passphrase cho key này."), ErrAuth}
		}
		signer, err = ssh.ParsePrivateKeyWithPassphrase(pem, []byte(passphrase))
	}
	switch {
	case err == nil:
		return signer, nil
	case errors.Is(err, x509.IncorrectPasswordError):
		return nil, &failure{i18n.T("Passphrase của private key không đúng. Hãy nhập lại passphrase cho key này."), ErrAuth}
	}
	return nil, &failure{i18n.T("Không đọc được private key. Key phải ở định dạng OpenSSH hoặc PEM (RSA, ECDSA, Ed25519)."), ErrAuth}
}

// begin resets the per-connection state.
func (a *authenticator) begin(l *link) {
	a.link = l
	a.started, a.progress, a.last, a.partials, a.pwDone, a.verdict = false, false, "", 0, false, nil
	a.done = map[string]bool{}
}

// settle records how the last attempt ended.
func (a *authenticator) settle(partial bool) {
	switch {
	case a.last == "":
	case partial:
		a.done[a.last] = true
		a.pwDone = a.pwDone || a.last != methodKey
	case a.link.dead.Load() && a.link.reads.Load() == a.heard && !a.unheard[a.last]:
		// The connection was already gone when we sent it: not a refusal.
		// Once only, in case the server hangs up instead of refusing.
		a.unheard[a.last] = true
	default:
		a.rejected[a.last] = true
	}
	a.last = ""
}

var errDropped = errors.New("connection dropped during login")

// next is the ssh.ClientAuthCallback.
func (a *authenticator) next(c *ssh.ClientAuthContext) (ssh.AuthMethod, error) {
	a.started = true
	if a.verdict != nil {
		return nil, a.verdict
	}
	a.settle(len(c.PartialSuccessMethods) > a.partials)
	a.partials = len(c.PartialSuccessMethods)
	if a.link.dead.Load() {
		return nil, errDropped
	}
	m, err := a.choose(c.AllowedMethods)
	if err != nil {
		a.verdict = err
		return nil, err
	}
	a.last, a.progress, a.heard = m, true, a.link.reads.Load()
	switch m {
	case methodKey:
		return ssh.PublicKeys(a.signer), nil
	case methodPassword:
		return ssh.Password(a.password), nil
	}
	return ssh.KeyboardInteractive(a.answerer()), nil
}

// choose returns the method to try, asking the user for a password if needed.
func (a *authenticator) choose(allowed []string) (string, error) {
	can := func(m string) bool { return slices.Contains(allowed, m) }
	usable := func(m string) bool { return can(m) && !a.rejected[m] && !a.done[m] }
	for {
		switch {
		case a.signer != nil && usable(methodKey):
			return methodKey, nil
		case a.havePw && !a.pwDone && usable(methodPassword):
			return methodPassword, nil
		case (a.havePw || !can(methodPassword)) && usable(methodKeyboard):
			return methodKeyboard, nil // without a password the server's own question is shown
		case !can(methodPassword) && !can(methodKeyboard):
			return "", a.noPasswordLogin()
		}

		if a.pwDone {
			// The password was right; what failed is the step after it.
			if !can(methodKeyboard) || a.questions >= maxQuestions {
				return "", &failure{i18n.T("Máy chủ từ chối bước xác thực thứ hai. Hãy kết nối lại và thử lần nữa."), ErrAuth}
			}
			a.questions++
			a.rejected[methodKeyboard], a.done[methodKeyboard] = false, false
			continue
		}
		if a.prompts >= maxPasswordPrompts {
			return "", &failure{a.keyProblem + i18n.T("Đăng nhập bị từ chối. Kiểm tra lại user và mật khẩu."), ErrAuth}
		}
		pw, err := a.ask(a.reason(), false)
		if err != nil {
			return "", err
		}
		a.setPassword(pw)
		if can(methodPassword) {
			a.rejected[methodPassword] = false
		} else {
			a.rejected[methodKeyboard] = false
		}
		if a.link.dead.Load() {
			return "", errDropped
		}
	}
}

func (a *authenticator) setPassword(pw string) {
	a.password, a.havePw, a.progress = pw, true, true
	a.prompts++
	clear(a.unheard)
}

func (a *authenticator) reason() string {
	who := printable(a.user, 60)
	switch {
	case a.havePw:
		return a.keyProblem + i18n.T("Mật khẩu không được chấp nhận. Nhập lại mật khẩu của %s.", who)
	case a.rejected[methodKey]:
		return i18n.T("Máy chủ không nhận private key này. Nhập mật khẩu của %s để tiếp tục.", who)
	}
	return a.keyProblem + i18n.T("Nhập mật khẩu của %s.", who)
}

func (a *authenticator) noPasswordLogin() error {
	switch {
	case a.keyProblem != "":
		return &failure{a.keyProblem + i18n.T("Máy chủ không cho đăng nhập bằng mật khẩu."), ErrAuth}
	case a.signer == nil:
		return &failure{i18n.T("Máy chủ chỉ cho đăng nhập bằng private key. Hãy chọn key cho host này."), ErrAuth}
	}
	return &failure{i18n.T("Máy chủ không nhận private key này. Kiểm tra user và cài public key của nó lên máy chủ."), ErrAuth}
}

// answerer answers one keyboard-interactive exchange: the first hidden question
// gets the password, anything else (a 2FA code, a visible question) goes to the
// user with the server's own wording.
func (a *authenticator) answerer() ssh.KeyboardInteractiveChallenge {
	sent := a.pwDone
	return func(_, _ string, questions []string, echos []bool) ([]string, error) {
		list := make([]string, len(questions))
		for i, q := range questions {
			forPassword := !echos[i] && !sent
			if forPassword && a.havePw {
				list[i], sent = a.password, true
				continue
			}
			if a.questions >= maxQuestions {
				a.verdict = &failure{i18n.T("Máy chủ hỏi quá nhiều câu khi đăng nhập."), ErrAuth}
				return nil, a.verdict
			}
			v, err := a.ask(i18n.T("Máy chủ hỏi: %s", printable(q, 120)), true)
			if err != nil {
				a.verdict = err
				return nil, err
			}
			list[i] = v
			if forPassword {
				a.setPassword(v)
				sent = true
			} else {
				a.questions++
				a.progress = true
			}
		}
		return list, nil
	}
}
