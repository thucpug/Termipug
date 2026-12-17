package sshx

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"termipug/internal/model"
)

const testUser, testPassword = "pug", "s3cret-Passw0rd"

// testServer is a small in-process SSH server on 127.0.0.1.
type testServer struct {
	t    *testing.T
	cfg  *ssh.ServerConfig
	ln   net.Listener
	port int

	shell        func(ch ssh.Channel)
	exec         func(cmd string, ch ssh.Channel) uint32
	direct       func(nc ssh.NewChannel) // direct-tcpip; nil: forbidden
	muteRequests bool                    // never answer global requests (keepalive)

	mu       sync.Mutex
	conns    []net.Conn
	attempts []string // "method:secret"
	dials    int
	term     string
	sizes    [][2]uint32
	wg       sync.WaitGroup
}

// newServer returns a server that accepts testUser/testPassword. Change the
// fields before calling start.
func newServer(t *testing.T, hostKeys ...ssh.Signer) *testServer {
	s := &testServer{t: t, shell: echoShell}
	s.cfg = &ssh.ServerConfig{PasswordCallback: s.checkPassword}
	if len(hostKeys) == 0 {
		hostKeys = []ssh.Signer{edSigner(t)}
	}
	for _, k := range hostKeys {
		s.cfg.AddHostKey(k)
	}
	return s
}

func (s *testServer) checkPassword(c ssh.ConnMetadata, pw []byte) (*ssh.Permissions, error) {
	s.note("password:" + string(pw))
	if c.User() == testUser && string(pw) == testPassword {
		return nil, nil
	}
	return nil, errors.New("wrong password")
}

// askPassword is a keyboard-interactive callback asking for the password.
func (s *testServer) askPassword(c ssh.ConnMetadata, ask ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
	a, err := ask("", "", []string{"Password: "}, []bool{false})
	if err != nil {
		return nil, err
	}
	s.note("kbd:" + a[0])
	if a[0] != testPassword {
		return nil, errors.New("wrong password")
	}
	return nil, nil
}

func (s *testServer) acceptKey(pub ssh.PublicKey) func(ssh.ConnMetadata, ssh.PublicKey) (*ssh.Permissions, error) {
	return func(_ ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
		s.note("key:" + k.Type())
		if pub != nil && string(k.Marshal()) == string(pub.Marshal()) {
			return nil, nil
		}
		return nil, errors.New("unknown key")
	}
}

func (s *testServer) note(a string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.attempts = append(s.attempts, a)
}

func (s *testServer) seen() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.attempts...)
}

func (s *testServer) dialCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.dials
}

func (s *testServer) start() *testServer {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		s.t.Fatal(err)
	}
	s.ln = ln
	s.port = ln.Addr().(*net.TCPAddr).Port
	s.wg.Go(func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			s.mu.Lock()
			s.conns = append(s.conns, c)
			s.dials++
			s.mu.Unlock()
			s.wg.Go(func() { s.serve(c) })
		}
	})
	s.t.Cleanup(func() {
		ln.Close()
		s.dropAll()
		s.wg.Wait()
	})
	return s
}

// dropAll cuts every connection without any SSH goodbye.
func (s *testServer) dropAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.conns {
		c.Close()
	}
	s.conns = nil
}

func (s *testServer) serve(c net.Conn) {
	defer c.Close()
	conn, chans, reqs, err := ssh.NewServerConn(c, s.cfg)
	if err != nil {
		return
	}
	defer conn.Close()
	s.wg.Go(func() {
		for r := range reqs {
			if r.WantReply && !s.muteRequests {
				r.Reply(false, nil)
			}
		}
	})
	for nc := range chans {
		if nc.ChannelType() == "direct-tcpip" {
			if s.direct == nil {
				nc.Reject(ssh.Prohibited, "open failed")
				continue
			}
			s.wg.Go(func() { s.direct(nc) })
			continue
		}
		ch, reqs, err := nc.Accept()
		if err != nil {
			return
		}
		s.wg.Go(func() { s.session(ch, reqs) })
	}
}

func (s *testServer) session(ch ssh.Channel, reqs <-chan *ssh.Request) {
	done := func(status uint32) {
		ch.SendRequest("exit-status", false, binary.BigEndian.AppendUint32(nil, status))
		ch.Close()
	}
	for r := range reqs {
		switch r.Type {
		case "pty-req":
			n := binary.BigEndian.Uint32(r.Payload)
			s.mu.Lock()
			s.term = string(r.Payload[4 : 4+n])
			s.mu.Unlock()
			s.noteSize(r.Payload[4+n:])
			r.Reply(true, nil)
		case "window-change":
			s.noteSize(r.Payload)
		case "shell":
			r.Reply(true, nil)
			s.wg.Go(func() {
				s.shell(ch)
				done(0)
			})
		case "exec":
			if s.exec == nil {
				r.Reply(false, nil)
				ch.Close()
				continue
			}
			r.Reply(true, nil)
			cmd := string(r.Payload[4:])
			s.wg.Go(func() { done(s.exec(cmd, ch)) })
		default:
			r.Reply(false, nil)
		}
	}
}

func (s *testServer) noteSize(p []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sizes = append(s.sizes, [2]uint32{binary.BigEndian.Uint32(p), binary.BigEndian.Uint32(p[4:])})
}

func (s *testServer) lastSize() [2]uint32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.sizes) == 0 {
		return [2]uint32{}
	}
	return s.sizes[len(s.sizes)-1]
}

// echoShell sends input back and leaves on Ctrl-D.
func echoShell(ch ssh.Channel) {
	b := make([]byte, 1024)
	for {
		n, err := ch.Read(b)
		if err != nil || strings.ContainsRune(string(b[:n]), 4) {
			return
		}
		ch.Write(b[:n])
	}
}

func (s *testServer) target() Target {
	return Target{Addr: "127.0.0.1", Port: s.port, User: testUser, Creds: Credentials{Password: testPassword}}
}

// handler records every callback.
type handler struct {
	hostKey  func(ctx context.Context, p HostKeyPrompt) bool
	password func(ctx context.Context, reason string) (string, bool)
	onOutput func(p []byte)

	mu      sync.Mutex
	prompts []HostKeyPrompt
	reasons []string
	out     []byte
	os      []string
	errs    []error
	late    bool // something was called after Closed
	opened  chan struct{}
	closed  chan struct{}
}

// newHandler trusts every host key and has no password to give.
func newHandler() *handler {
	return &handler{opened: make(chan struct{}), closed: make(chan struct{})}
}

func (h *handler) HostKey(ctx context.Context, p HostKeyPrompt) bool {
	h.mu.Lock()
	h.prompts = append(h.prompts, p)
	h.mu.Unlock()
	return h.hostKey == nil || h.hostKey(ctx, p)
}

func (h *handler) Password(ctx context.Context, reason string) (string, bool) {
	h.mu.Lock()
	h.reasons = append(h.reasons, reason)
	h.mu.Unlock()
	if h.password == nil {
		return "", false
	}
	return h.password(ctx, reason)
}

func (h *handler) Opened() { close(h.opened) }

func (h *handler) Output(p []byte) {
	h.mu.Lock()
	h.out = append(h.out, p...)
	h.late = h.late || len(h.errs) > 0
	h.mu.Unlock()
	if h.onOutput != nil {
		h.onOutput(p)
	}
}

func (h *handler) OS(id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.os = append(h.os, id)
	h.late = h.late || len(h.errs) > 0
}

func (h *handler) Closed(err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.errs = append(h.errs, err)
	if len(h.errs) == 1 {
		close(h.closed)
	}
}

func (h *handler) output() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return string(h.out)
}

func (h *handler) promptCount() (hostKeys, passwords int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.prompts), len(h.reasons)
}

func waitFor(t *testing.T, what string, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(10 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("never happened: %s", what)
}

// result waits for Closed and returns its error, checking it came only once.
func (h *handler) result(t *testing.T) error {
	t.Helper()
	waitFor(t, "Closed", h.closed)
	time.Sleep(20 * time.Millisecond)
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.errs) != 1 {
		t.Fatalf("Closed called %d times", len(h.errs))
	}
	if h.late {
		t.Fatal("callback after Closed")
	}
	if err := h.errs[0]; err != nil && strings.Contains(err.Error(), testPassword) {
		t.Fatalf("secret leaked in error: %v", err)
	}
	return h.errs[0]
}

// mustOpen waits for Opened and fails with the Closed error if it comes first.
func (h *handler) mustOpen(t *testing.T) {
	t.Helper()
	select {
	case <-h.opened:
	case <-h.closed:
		t.Fatalf("closed before opening: %v", h.result(t))
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for Opened")
	}
}

// checkLeaks fails the test if goroutines are left once everything, including
// the server, is shut down. Call it first in a test.
func checkLeaks(t *testing.T) {
	before := runtime.NumGoroutine()
	t.Cleanup(func() {
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			if runtime.NumGoroutine() <= before {
				return
			}
		}
		b := make([]byte, 1<<20)
		t.Errorf("goroutines leaked (%d before, %d after):\n%s", before, runtime.NumGoroutine(), b[:runtime.Stack(b, true)])
	})
}

func setVar[T any](t *testing.T, p *T, v T) {
	old := *p
	*p = v
	t.Cleanup(func() { *p = old })
}

func signerFrom(t *testing.T, key crypto.Signer) ssh.Signer {
	t.Helper()
	s, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func edSigner(t *testing.T) ssh.Signer {
	_, k, _ := ed25519.GenerateKey(rand.Reader)
	return signerFrom(t, k)
}

func ecSigner(t *testing.T) ssh.Signer {
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	return signerFrom(t, k)
}

func rsaSigner(t *testing.T) ssh.Signer {
	k, _ := rsa.GenerateKey(rand.Reader, 2048)
	return signerFrom(t, k)
}

func known(k ssh.PublicKey) model.KnownHost {
	return model.KnownHost{Type: k.Type(), Key: base64.StdEncoding.EncodeToString(k.Marshal()), Fingerprint: ssh.FingerprintSHA256(k)}
}

// newKey returns an ed25519 key pair as PEM, encrypted when passphrase is set.
func newKey(t *testing.T, passphrase string) ([]byte, ssh.PublicKey) {
	t.Helper()
	_, k, _ := ed25519.GenerateKey(rand.Reader)
	var b *pem.Block
	var err error
	if passphrase == "" {
		b, err = ssh.MarshalPrivateKey(k, "")
	} else {
		b, err = ssh.MarshalPrivateKeyWithPassphrase(k, "", []byte(passphrase))
	}
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(b), signerFrom(t, k).PublicKey()
}

// silentListener accepts connections and never says anything.
func silentListener(t *testing.T) int {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Go(func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			wg.Go(func() { io.Copy(io.Discard, c); c.Close() })
		}
	})
	t.Cleanup(func() { ln.Close(); wg.Wait() })
	return ln.Addr().(*net.TCPAddr).Port
}
