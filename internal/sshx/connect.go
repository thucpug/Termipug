// Package sshx opens SSH connections: interactive terminal sessions (Dial) and
// one-off commands (Run).
package sshx

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/ssh"

	"termipug/internal/i18n"
	"termipug/internal/model"
)

type Credentials struct {
	Password   string
	PrivateKey []byte // PEM
	Passphrase string
}

type Target struct {
	Addr     string // IP or domain, no port; IPv6 without brackets
	Port     int
	User     string
	Creds    Credentials
	Legacy   bool              // also offer old, weak algorithms
	Known    []model.KnownHost // keys already trusted for Addr:Port
	DetectOS bool
}

// HostKeyPrompt describes a host key that is not trusted yet.
type HostKeyPrompt struct {
	Addr        string // host:port, as net.JoinHostPort writes it
	Type        string
	Key         string // base64 of the wire-format public key
	Fingerprint string // SHA256:...
	Changed     bool   // other keys are trusted for this server
	Old         []model.KnownHost
}

// prompter is the part of Handler needed while connecting.
type prompter interface {
	HostKey(ctx context.Context, p HostKeyPrompt) bool
	Password(ctx context.Context, reason string) (pw string, ok bool)
}

var (
	connectTimeout    = 15 * time.Second // per connection, without the time spent in prompts
	keepaliveInterval = 30 * time.Second
)

const (
	keepaliveMisses = 3
	maxConnections  = 8 // per login, see authenticator
	clientVersion   = "SSH-2.0-Termipug"
)

// link is the TCP connection, remembering when it last worked.
type link struct {
	net.Conn
	dead     atomic.Bool
	lastRead atomic.Int64 // Unix nanoseconds
	reads    atomic.Int64 // number of successful reads
}

func (l *link) Read(p []byte) (int, error) {
	n, err := l.Conn.Read(p)
	if n > 0 {
		l.lastRead.Store(time.Now().UnixNano())
		l.reads.Add(1)
	}
	if err != nil {
		l.dead.Store(true)
	}
	return n, err
}

func (l *link) Write(p []byte) (int, error) {
	n, err := l.Conn.Write(p)
	if err != nil {
		l.dead.Store(true)
	}
	return n, err
}

// client is a logged in connection. Close link to end it.
type client struct {
	*ssh.Client
	link *link
}

// dialer holds what survives from one connection to the next during a login.
type dialer struct {
	ctx    context.Context
	target Target
	asker  prompter // nil: trust nothing new, ask nothing
	addr   string
	keys   *hostKeys
	auth   *authenticator

	budget  *budget
	link    *link
	asked   bool  // the user was asked about the host key on this connection
	verdict error // host key refused
}

var errRetry = errors.New("connect again")

// connect logs in. setup runs on the new connection and shares its time limit.
func connect(ctx context.Context, t Target, asker prompter, setup func(*ssh.Client) error) (*client, error) {
	auth, err := newAuthenticator(t)
	if err != nil {
		return nil, err
	}
	d := &dialer{ctx: ctx, target: t, asker: asker, keys: newHostKeys(t.Known), auth: auth,
		addr: net.JoinHostPort(t.Addr, strconv.Itoa(t.Port))}
	auth.ask = d.askPassword

	for range maxConnections {
		var c *client
		c, err = d.attempt(setup)
		if err == nil {
			auth.password, auth.signer = "", nil // not needed any more
			return c, nil
		}
		if ctx.Err() != nil {
			return nil, contextFailure(ctx)
		}
		if !errors.Is(err, errRetry) {
			return nil, err
		}
	}
	return nil, &failure{i18n.T("Máy chủ liên tục ngắt kết nối khi đăng nhập. Đợi vài phút rồi thử lại."), ErrAuth}
}

func (d *dialer) attempt(setup func(*ssh.Client) error) (*client, error) {
	ctx, cancel := context.WithCancel(d.ctx)
	defer cancel()
	d.budget = newBudget(connectTimeout, cancel)
	defer d.budget.stop()
	d.asked, d.verdict = false, nil

	raw, err := new(net.Dialer).DialContext(ctx, "tcp", d.addr)
	if err != nil {
		if d.budget.expired() {
			return nil, timeoutFailure()
		}
		return nil, dialFailure(err, d.target.Addr)
	}
	d.link = &link{Conn: raw}
	d.auth.begin(d.link)
	stop := context.AfterFunc(ctx, func() { raw.Close() })
	defer stop()

	conn, chans, reqs, err := ssh.NewClientConn(d.link, d.addr, d.config())
	if err != nil {
		raw.Close()
		return nil, d.handshakeFailure(err)
	}
	c := &client{ssh.NewClient(conn, chans, reqs), d.link}
	if setup != nil {
		if err = setup(c.Client); err != nil && d.link.dead.Load() {
			err = &failure{i18n.T("Mất kết nối khi đang mở phiên. Hãy kết nối lại."), ErrUnreachable}
		}
	}
	if !stop() { // ran out of time or cancelled
		err = timeoutFailure()
	}
	if err != nil {
		raw.Close()
		c.Wait()
		return nil, err
	}
	return c, nil
}

func (d *dialer) config() *ssh.ClientConfig {
	algos := ssh.SupportedAlgorithms()
	if d.target.Legacy {
		old := ssh.InsecureAlgorithms()
		algos.KeyExchanges = append(algos.KeyExchanges, old.KeyExchanges...)
		algos.Ciphers = append(algos.Ciphers, old.Ciphers...)
		algos.MACs = append(algos.MACs, old.MACs...)
	}
	return &ssh.ClientConfig{
		Config:            ssh.Config{KeyExchanges: algos.KeyExchanges, Ciphers: algos.Ciphers, MACs: algos.MACs},
		User:              d.target.User,
		ClientVersion:     clientVersion,
		HostKeyAlgorithms: d.keys.algorithms(d.target.Legacy),
		HostKeyCallback:   d.hostKeyCallback(),
		AuthCallback:      d.auth.next,
	}
}

// hostKeyCallback is called during the first key exchange, before any
// credential is sent, and again if the server shows another key later.
func (d *dialer) hostKeyCallback() ssh.HostKeyCallback {
	first := true
	return func(_ string, _ net.Addr, key ssh.PublicKey) error {
		if d.keys.trusts(key) {
			first = false
			return nil
		}
		if !first {
			return ErrHostKeyRejected // nobody swaps host keys in mid-session
		}
		first = false
		p := HostKeyPrompt{
			Addr:        d.addr,
			Type:        key.Type(),
			Key:         base64.StdEncoding.EncodeToString(key.Marshal()),
			Fingerprint: ssh.FingerprintSHA256(key),
			Changed:     len(d.keys.records) > 0,
			Old:         d.keys.old(key.Type()),
		}
		trusted := false
		if d.asker != nil {
			if err := d.prompt(func() func() {
				ok := d.asker.HostKey(d.ctx, p)
				return func() { trusted = ok }
			}); err != nil {
				return err
			}
		}
		if !trusted {
			d.verdict = &failure{ErrHostKeyRejected.Error(), ErrHostKeyRejected}
			return d.verdict
		}
		d.asked = true
		d.keys.accept(key)
		return nil
	}
}

// questionKey marks the context of a Handler.Password call that asks the
// server's own question.
type questionKey struct{}

// IsQuestion tells, inside Handler.Password, that the server asks a question of
// its own, such as a 2FA code, rather than the password. The answer must not be
// kept as the password.
func IsQuestion(ctx context.Context) bool {
	q, _ := ctx.Value(questionKey{}).(bool)
	return q
}

func (d *dialer) askPassword(reason string, question bool) (string, error) {
	var pw string
	ok := false
	if d.asker != nil {
		ctx := d.ctx
		if question {
			ctx = context.WithValue(ctx, questionKey{}, true)
		}
		if err := d.prompt(func() func() {
			p, k := d.asker.Password(ctx, reason)
			return func() { pw, ok = p, k }
		}); err != nil {
			return "", err
		}
	}
	if !ok {
		return "", &failure{i18n.T("Chưa đăng nhập được vì chưa có mật khẩu. Hãy kết nối lại và nhập mật khẩu."), ErrAuth}
	}
	return pw, nil
}

// prompt runs ask with the connect timer stopped. It returns as soon as the
// connection is cancelled, even if the handler is slow to notice; the function
// returned by ask, which stores the answer, only runs when it was in time.
func (d *dialer) prompt(ask func() func()) error {
	d.budget.pause()
	defer d.budget.resume()
	answer := make(chan func(), 1)
	go func() { answer <- ask() }()
	select {
	case store := <-answer:
		store()
	case <-d.ctx.Done():
	}
	return d.ctx.Err()
}

// handshakeFailure turns an error from ssh.NewClientConn into one for the user,
// or errRetry when a new connection can continue the login.
func (d *dialer) handshakeFailure(err error) error {
	a := d.auth
	dropped := d.link.dead.Load() || strings.Contains(err.Error(), "ssh: disconnect")
	var negotiation *ssh.AlgorithmNegotiationError
	switch {
	case d.budget.expired():
		return timeoutFailure()
	case d.verdict != nil:
		return d.verdict
	case a.verdict != nil && !errors.Is(a.verdict, errDropped):
		return a.verdict
	case errors.As(err, &negotiation) && !a.started:
		if !d.target.Legacy {
			return &failure{i18n.T("Máy chủ chỉ hỗ trợ thuật toán SSH cũ. Hãy bật \"Cho phép thuật toán SSH cũ\" trong phần sửa host rồi kết nối lại."), ErrUnreachable}
		}
		return &failure{i18n.T("Máy chủ và Termipug không có thuật toán SSH chung (%s). Hãy cập nhật SSH trên máy chủ.", printable(negotiation.What, 60)), ErrUnreachable}
	case dropped && a.started:
		a.settle(false)
		if a.progress || d.asked {
			return errRetry
		}
		return &failure{i18n.T("Máy chủ ngắt kết nối khi đăng nhập. Có thể IP này đang bị chặn tạm thời; đợi vài phút rồi thử lại."), ErrAuth}
	case dropped && d.asked:
		return errRetry
	case dropped:
		return &failure{i18n.T("Máy chủ ngắt kết nối khi đang bắt tay SSH. Kiểm tra cổng SSH, hoặc IP này có thể đang bị chặn."), ErrUnreachable}
	case a.started:
		// No library text here: it may quote what the server said about the login.
		return &failure{i18n.T("Đăng nhập không thành công vì máy chủ trả lời không đúng chuẩn SSH."), ErrAuth}
	}
	return &failure{i18n.T("Không bắt tay SSH được với máy chủ: %s", printable(strings.TrimPrefix(err.Error(), "ssh: handshake failed: "), 200)), ErrUnreachable}
}

// keepalive pings until the connection ends and reports each round trip. It
// returns true when the server stopped answering.
func (c *client) keepalive(report func(time.Duration)) (lost bool) {
	gone := make(chan struct{})
	go func() { c.Wait(); close(gone) }()

	reply := make(chan time.Duration, 1)
	ping := func() {
		go func() {
			start := time.Now()
			if _, _, err := c.SendRequest("keepalive@openssh.com", true, nil); err == nil {
				reply <- max(time.Since(start), 1)
			}
		}()
	}
	ping()
	waiting, misses := true, 0
	tick := time.NewTicker(keepaliveInterval)
	defer tick.Stop()
	for {
		select {
		case <-gone:
			return false
		case d := <-reply:
			waiting, misses = false, 0
			report(d)
		case <-tick.C:
			if !waiting {
				ping()
				waiting = true
				continue
			}
			// No answer for a whole interval. Other traffic also proves life.
			if time.Since(time.Unix(0, c.link.lastRead.Load())) < keepaliveInterval {
				misses = 0
				continue
			}
			if misses++; misses >= keepaliveMisses {
				return true
			}
		}
	}
}

// budget is a timer that can be paused.
type budget struct {
	mu      sync.Mutex
	left    time.Duration
	since   time.Time
	timer   *time.Timer
	done    bool
	onLimit func()
}

func newBudget(d time.Duration, onLimit func()) *budget {
	b := &budget{left: d, onLimit: onLimit}
	b.resume()
	return b
}

func (b *budget) resume() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.since = time.Now()
	var t *time.Timer
	t = time.AfterFunc(b.left, func() {
		b.mu.Lock()
		current := b.timer == t
		b.done = b.done || current
		b.mu.Unlock()
		if current {
			b.onLimit()
		}
	})
	b.timer = t
}

func (b *budget) pause() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.timer != nil {
		b.timer.Stop()
		b.timer = nil
		b.left -= time.Since(b.since)
	}
}

func (b *budget) stop() { b.pause() }

func (b *budget) expired() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.done
}

// Run executes one command and returns its standard output. Of h only HostKey
// and Password are used; with a nil h only known host keys are accepted. A
// command that fails gives an error holding its error output.
func Run(ctx context.Context, t Target, h Handler, cmd string, stdin []byte) (out []byte, err error) {
	var asker prompter
	if h != nil {
		asker = h
	}
	c, err := connect(ctx, t, asker, nil)
	if err != nil {
		return nil, err
	}
	var wg sync.WaitGroup
	defer wg.Wait()
	defer c.link.Close()
	defer context.AfterFunc(ctx, func() { c.link.Close() })()
	wg.Go(func() {
		if c.keepalive(func(time.Duration) {}) {
			c.link.Close()
		}
	})

	stdout, stderr := capped{max: 16 << 20}, capped{max: 4 << 10}
	started := false
	sess, err := c.NewSession()
	if err == nil {
		sess.Stdin = bytes.NewReader(stdin)
		sess.Stdout, sess.Stderr = &stdout, &stderr
		if err = sess.Start(cmd); err == nil {
			started = true
			err = sess.Wait()
		}
	}
	if ctx.Err() != nil {
		return nil, contextFailure(ctx)
	}
	// What is left as nil is an error copying stdin: the command did not read all
	// of it but still succeeded.
	err = execFailure(err, started, string(stderr.buf))
	if err == nil && stdout.over {
		err = &failure{i18n.T("Lệnh trên máy chủ trả về quá nhiều dữ liệu."), nil}
	}
	return stdout.buf, err
}
