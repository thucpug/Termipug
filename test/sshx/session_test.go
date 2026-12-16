package sshx

import (
	"context"
	"errors"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"termipug/internal/model"
)

func dial(t Target, h *handler) *Session { return Dial(context.Background(), t, 80, 24, h) }

func TestShellRoundTrip(t *testing.T) {
	checkLeaks(t)
	srv := newServer(t).start()
	h := newHandler()
	s := dial(srv.target(), h)
	h.mustOpen(t)
	if srv.term != "xterm-256color" || srv.lastSize() != [2]uint32{80, 24} {
		t.Errorf("pty %q %v", srv.term, srv.lastSize())
	}
	if err := s.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	eventually(t, "echo", func() bool { return h.output() == "hello" })
	if err := s.Resize(120, 40); err != nil {
		t.Fatal(err)
	}
	eventually(t, "resize", func() bool { return srv.lastSize() == [2]uint32{120, 40} })
	eventually(t, "latency measured", func() bool { return s.Latency() > 0 })
	s.Write([]byte{4})
	if err := h.result(t); err != nil {
		t.Errorf("normal exit gave %v", err)
	}
}

func TestMethodsBeforeOpenAndAfterClose(t *testing.T) {
	checkLeaks(t)
	srv := newServer(t).start()
	h := newHandler()
	gate := make(chan struct{})
	h.hostKey = func(context.Context, HostKeyPrompt) bool { <-gate; return true }
	s := dial(srv.target(), h)
	if s.Write([]byte("x")) == nil {
		t.Error("Write before open succeeded")
	}
	if err := s.Resize(100, 30); err != nil {
		t.Error(err)
	}
	s.Ack(5)
	close(gate)
	h.mustOpen(t)
	if srv.lastSize() != [2]uint32{100, 30} {
		t.Errorf("size set before open was lost: %v", srv.lastSize())
	}
	s.Close()
	s.Close()
	if err := h.result(t); err != nil {
		t.Errorf("Close gave %v", err)
	}
	if s.Write([]byte("x")) == nil || s.Resize(1, 1) == nil {
		t.Error("Write/Resize after Close succeeded")
	}
	s.Ack(1)
	s.Latency()
	s.Close()
}

func TestStderrGoesToOutput(t *testing.T) {
	checkLeaks(t)
	srv := newServer(t)
	srv.shell = func(ch ssh.Channel) { io.WriteString(ch.Stderr(), "warning") }
	srv.start()
	h := newHandler()
	dial(srv.target(), h)
	if err := h.result(t); err != nil || h.output() != "warning" {
		t.Errorf("%q %v", h.output(), err)
	}
}

func TestExitStatusNonZeroIsNormal(t *testing.T) {
	checkLeaks(t)
	srv := newServer(t)
	srv.shell = func(ch ssh.Channel) {
		ch.SendRequest("exit-status", false, []byte{0, 0, 0, 130})
		ch.Close()
	}
	srv.start()
	h := newHandler()
	dial(srv.target(), h)
	if err := h.result(t); err != nil {
		t.Errorf("got %v", err)
	}
}

func TestDroppedConnectionIsAnError(t *testing.T) {
	checkLeaks(t)
	srv := newServer(t).start()
	h := newHandler()
	dial(srv.target(), h)
	h.mustOpen(t)
	srv.dropAll()
	if err := h.result(t); !errors.Is(err, ErrUnreachable) {
		t.Errorf("got %v", err)
	}
}

func TestDroppedConnectionClosesEvenWithoutAcks(t *testing.T) {
	checkLeaks(t)
	srv := newServer(t)
	srv.shell = func(ch ssh.Channel) { ch.Write(make([]byte, 8<<20)) }
	srv.start()
	h := newHandler()
	dial(srv.target(), h)
	eventually(t, "back-pressure", func() bool { return len(h.output()) >= maxUnacked })
	srv.dropAll()
	if err := h.result(t); err == nil {
		t.Error("no error")
	}
}

func TestBackPressureReachesServer(t *testing.T) {
	checkLeaks(t)
	const size = 8 << 20
	srv := newServer(t)
	srv.shell = func(ch ssh.Channel) { ch.Write(make([]byte, size)) }
	srv.start()
	h := newHandler()
	s := dial(srv.target(), h)
	eventually(t, "limit", func() bool { return len(h.output()) >= maxUnacked })
	time.Sleep(100 * time.Millisecond)
	if n := len(h.output()); n > maxUnacked+maxChunk {
		t.Fatalf("%d bytes without ack", n)
	}
	if lat := s.Latency(); lat == 0 {
		t.Error("keepalive blocked by back-pressure")
	}
	acked := 0
	eventually(t, "all output", func() bool {
		n := len(h.output())
		s.Ack(n - acked)
		acked = n
		return n == size
	})
	if err := h.result(t); err != nil {
		t.Error(err)
	}
}

func TestAckInsideOutput(t *testing.T) {
	checkLeaks(t)
	const size = 5 << 20
	srv := newServer(t)
	srv.shell = func(ch ssh.Channel) { ch.Write(make([]byte, size)) }
	srv.start()
	h := newHandler()
	var s *Session
	ready := make(chan struct{})
	h.onOutput = func(p []byte) { <-ready; s.Ack(len(p)) }
	s = dial(srv.target(), h)
	close(ready)
	if err := h.result(t); err != nil || len(h.output()) != size {
		t.Errorf("%d bytes, %v", len(h.output()), err)
	}
}

func TestKeepaliveLost(t *testing.T) {
	checkLeaks(t)
	setVar(t, &keepaliveInterval, 30*time.Millisecond)
	srv := newServer(t)
	srv.muteRequests = true
	srv.start()
	h := newHandler()
	dial(srv.target(), h)
	h.mustOpen(t)
	if err := h.result(t); !errors.Is(err, ErrTimeout) {
		t.Errorf("got %v", err)
	}
}

func TestKeepaliveKeepsHealthySession(t *testing.T) {
	checkLeaks(t)
	setVar(t, &keepaliveInterval, 20*time.Millisecond)
	srv := newServer(t).start()
	h := newHandler()
	s := dial(srv.target(), h)
	h.mustOpen(t)
	select {
	case <-h.closed:
		t.Fatalf("closed: %v", h.result(t))
	case <-time.After(300 * time.Millisecond):
	}
	s.Close()
	h.result(t)
}

func TestDetectOS(t *testing.T) {
	checkLeaks(t)
	srv := newServer(t)
	srv.exec = func(cmd string, ch ssh.Channel) uint32 {
		if !strings.Contains(cmd, "/etc/os-release") || !strings.Contains(cmd, "/etc/redhat-release") || !strings.Contains(cmd, "uname -s") {
			t.Errorf("command %q", cmd)
		}
		io.WriteString(ch, "ID=debian\n")
		return 0
	}
	srv.start()
	h := newHandler()
	tg := srv.target()
	tg.DetectOS = true
	s := dial(tg, h)
	eventually(t, "OS", func() bool { h.mu.Lock(); defer h.mu.Unlock(); return len(h.os) == 1 && h.os[0] == "debian" })
	s.Close()
	h.result(t)
}

func TestDetectOSFailureIsIgnored(t *testing.T) {
	checkLeaks(t)
	setVar(t, &detectTimeout, 50*time.Millisecond)
	hang := make(chan struct{})
	for name, exec := range map[string]func(string, ssh.Channel) uint32{
		"refused": nil,
		"fails":   func(string, ssh.Channel) uint32 { return 1 },
		"hangs":   func(string, ssh.Channel) uint32 { <-hang; return 0 },
	} {
		t.Run(name, func(t *testing.T) {
			srv := newServer(t)
			srv.exec = exec
			srv.start()
			if name == "hangs" {
				t.Cleanup(func() { close(hang) })
			}
			h := newHandler()
			tg := srv.target()
			tg.DetectOS = true
			s := dial(tg, h)
			h.mustOpen(t)
			time.Sleep(100 * time.Millisecond)
			s.Write([]byte("ok"))
			eventually(t, "echo", func() bool { return h.output() == "ok" })
			s.Close()
			if err := h.result(t); err != nil || len(h.os) != 0 {
				t.Errorf("%v %v", err, h.os)
			}
		})
	}
}

// --- closing at awkward moments ---

func TestCloseDuringConnect(t *testing.T) {
	checkLeaks(t)
	h := newHandler()
	s := dial(Target{Addr: "127.0.0.1", Port: silentListener(t), User: "x"}, h)
	time.Sleep(20 * time.Millisecond)
	s.Close()
	if err := h.result(t); err != nil {
		t.Errorf("got %v", err)
	}
}

func TestCloseImmediately(t *testing.T) {
	checkLeaks(t)
	srv := newServer(t).start()
	for i := range 30 {
		h := newHandler()
		s := dial(srv.target(), h)
		time.Sleep(time.Duration(i) * 300 * time.Microsecond)
		s.Close()
		if err := h.result(t); err != nil {
			t.Errorf("got %v", err)
		}
	}
}

func TestCloseUnblocksWrite(t *testing.T) {
	checkLeaks(t)
	srv := newServer(t)
	hang := make(chan struct{})
	srv.shell = func(ssh.Channel) { <-hang }
	srv.start()
	t.Cleanup(func() { close(hang) })
	h := newHandler()
	s := dial(srv.target(), h)
	h.mustOpen(t)
	wrote := make(chan struct{})
	go func() {
		if s.Write(make([]byte, 8<<20)) == nil {
			t.Error("Write into a full window succeeded")
		}
		close(wrote)
	}()
	time.Sleep(50 * time.Millisecond)
	s.Close()
	waitFor(t, "Write", wrote)
	if err := h.result(t); err != nil {
		t.Error(err)
	}
}

func TestParentContextCancelCloses(t *testing.T) {
	checkLeaks(t)
	srv := newServer(t).start()
	ctx, cancel := context.WithCancel(context.Background())
	h := newHandler()
	Dial(ctx, srv.target(), 80, 24, h)
	h.mustOpen(t)
	cancel()
	if err := h.result(t); err != nil {
		t.Errorf("got %v", err)
	}
}

func TestCloseDuringPrompts(t *testing.T) {
	checkLeaks(t)
	for _, obeys := range []bool{true, false} {
		srv := newServer(t).start()
		asked := make(chan struct{})
		never := make(chan struct{})
		block := func(ctx context.Context) {
			close(asked)
			if obeys {
				<-ctx.Done()
			} else {
				<-never
			}
		}
		h := newHandler()
		h.hostKey = func(ctx context.Context, _ HostKeyPrompt) bool { block(ctx); return true }
		s := dial(srv.target(), h)
		waitFor(t, "host key prompt", asked)
		s.Close()
		if err := h.result(t); err != nil {
			t.Errorf("host key prompt: %v", err)
		}
		if a := srv.seen(); len(a) != 0 {
			t.Errorf("credentials sent: %v", a)
		}

		asked = make(chan struct{})
		h = newHandler()
		h.password = func(ctx context.Context, _ string) (string, bool) { block(ctx); return "", false }
		tg := srv.target()
		tg.Creds.Password = "wrong"
		s = dial(tg, h)
		waitFor(t, "password prompt", asked)
		s.Close()
		if err := h.result(t); err != nil {
			t.Errorf("password prompt: %v", err)
		}
		close(never)
	}
}

// --- host keys ---

func TestHostKeyUnknown(t *testing.T) {
	checkLeaks(t)
	key := edSigner(t)
	srv := newServer(t, key).start()
	h := newHandler()
	h.hostKey = func(_ context.Context, p HostKeyPrompt) bool {
		if a := srv.seen(); len(a) != 0 {
			t.Errorf("credentials sent before the host key was trusted: %v", a)
		}
		return true
	}
	s := dial(srv.target(), h)
	h.mustOpen(t)
	s.Close()
	h.result(t)
	k := known(key.PublicKey())
	p := h.prompts[0]
	if len(h.prompts) != 1 || p.Changed || len(p.Old) != 0 || p.Type != k.Type || p.Key != k.Key || p.Fingerprint != k.Fingerprint ||
		p.Addr != net.JoinHostPort("127.0.0.1", strconv.Itoa(srv.port)) {
		t.Errorf("prompt %+v", h.prompts)
	}
}

func TestHostKeyRejected(t *testing.T) {
	checkLeaks(t)
	srv := newServer(t).start()
	h := newHandler()
	h.hostKey = func(context.Context, HostKeyPrompt) bool { return false }
	dial(srv.target(), h)
	if err := h.result(t); !errors.Is(err, ErrHostKeyRejected) {
		t.Errorf("got %v", err)
	}
	if a := srv.seen(); len(a) != 0 {
		t.Errorf("credentials sent: %v", a)
	}
	if n := srv.dialCount(); n != 1 {
		t.Errorf("%d connections", n)
	}
}

func TestHostKeyKnownAndChanged(t *testing.T) {
	checkLeaks(t)
	ed, ec, rsa, other := edSigner(t), ecSigner(t), rsaSigner(t), edSigner(t)
	gone := known(ec.PublicKey())
	gone.Deleted = true
	cases := []struct {
		name    string
		server  []ssh.Signer
		known   []model.KnownHost
		prompts int
		changed bool
		old     int
	}{
		{"exact", []ssh.Signer{ed}, []model.KnownHost{known(ed.PublicKey())}, 0, false, 0},
		{"several types, ecdsa known", []ssh.Signer{ed, ec, rsa}, []model.KnownHost{known(ec.PublicKey())}, 0, false, 0},
		{"several types, rsa known", []ssh.Signer{ed, ec, rsa}, []model.KnownHost{known(rsa.PublicKey())}, 0, false, 0},
		{"one of two known matches", []ssh.Signer{ed, rsa}, []model.KnownHost{known(rsa.PublicKey()), known(ed.PublicKey())}, 0, false, 0},
		{"same type changed", []ssh.Signer{ed}, []model.KnownHost{known(rsa.PublicKey()), known(other.PublicKey())}, 1, true, 2},
		{"known type gone", []ssh.Signer{ed}, []model.KnownHost{known(rsa.PublicKey())}, 1, true, 1},
		{"deleted records do not count", []ssh.Signer{ec}, []model.KnownHost{gone}, 1, false, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv := newServer(t, c.server...).start()
			tg := srv.target()
			tg.Known = c.known
			h := newHandler()
			s := dial(tg, h)
			h.mustOpen(t)
			s.Close()
			h.result(t)
			if len(h.prompts) != c.prompts {
				t.Fatalf("prompts %+v", h.prompts)
			}
			if c.prompts == 1 {
				if p := h.prompts[0]; p.Changed != c.changed || len(p.Old) != c.old {
					t.Errorf("prompt %+v", p)
				}
			}
		})
	}
	// The record of the offered type comes first, so a UI can show Old[0].
	old := newHostKeys([]model.KnownHost{known(rsa.PublicKey()), known(other.PublicKey())}).old(ssh.KeyAlgoED25519)
	if old[0].Type != ssh.KeyAlgoED25519 {
		t.Errorf("order %v", old)
	}
}

func TestPromptTimeIsNotCounted(t *testing.T) {
	checkLeaks(t)
	setVar(t, &connectTimeout, 600*time.Millisecond)
	srv := newServer(t).start()
	h := newHandler()
	h.hostKey = func(context.Context, HostKeyPrompt) bool { time.Sleep(800 * time.Millisecond); return true }
	h.password = func(context.Context, string) (string, bool) {
		time.Sleep(800 * time.Millisecond)
		return testPassword, true
	}
	tg := srv.target()
	tg.Creds.Password = ""
	s := dial(tg, h)
	h.mustOpen(t)
	s.Close()
	h.result(t)
}

func TestServerGivesUpDuringHostKeyPrompt(t *testing.T) {
	checkLeaks(t)
	srv := newServer(t).start()
	h := newHandler()
	h.hostKey = func(context.Context, HostKeyPrompt) bool { srv.dropAll(); return true }
	s := dial(srv.target(), h)
	h.mustOpen(t)
	s.Close()
	h.result(t)
	if n, _ := h.promptCount(); n != 1 {
		t.Errorf("asked %d times", n)
	}
}

// --- errors while connecting ---

func TestConnectErrors(t *testing.T) {
	checkLeaks(t)
	setVar(t, &connectTimeout, 200*time.Millisecond)
	h := newHandler()
	dial(Target{Addr: "127.0.0.1", Port: silentListener(t), User: "x"}, h)
	if err := h.result(t); !errors.Is(err, ErrTimeout) {
		t.Errorf("silent server: %v", err)
	}

	connectTimeout = 10 * time.Second
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	h = newHandler()
	dial(Target{Addr: "127.0.0.1", Port: port, User: "x"}, h)
	if err := h.result(t); !errors.Is(err, ErrRefused) {
		t.Errorf("closed port: %v", err)
	}

	ln, _ = net.Listen("tcp", "127.0.0.1:0")
	defer ln.Close()
	go func() { c, _ := ln.Accept(); c.Close() }()
	h = newHandler()
	dial(Target{Addr: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port, User: "x"}, h)
	if err := h.result(t); !errors.Is(err, ErrUnreachable) {
		t.Errorf("hang up: %v", err)
	}
}

func TestDialFailureMapping(t *testing.T) {
	op := func(e error) error { return &net.OpError{Op: "dial", Net: "tcp", Err: e} }
	for _, c := range []struct{ in, want error }{
		{op(&net.DNSError{Err: "no such host", Name: "x", IsNotFound: true}), ErrUnreachable},
		{op(&net.DNSError{Err: "timeout", Name: "x", IsTimeout: true}), ErrUnreachable},
		{op(syscall.Errno(10061)), ErrRefused},
		{op(syscall.Errno(10060)), ErrTimeout},
		{op(syscall.Errno(10051)), ErrUnreachable},
		{op(syscall.Errno(10065)), ErrUnreachable},
		{op(errors.New("odd")), ErrUnreachable},
	} {
		if err := dialFailure(c.in, "vps.vn"); !errors.Is(err, c.want) {
			t.Errorf("%v -> %v", c.in, err)
		}
	}
}

func TestLegacyAlgorithms(t *testing.T) {
	checkLeaks(t)
	key := rsaSigner(t)
	old, err := ssh.NewSignerWithAlgorithms(key.(ssh.AlgorithmSigner), []string{ssh.KeyAlgoRSA})
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]func() *testServer{
		"kex": func() *testServer {
			s := newServer(t)
			s.cfg.KeyExchanges = []string{ssh.InsecureKeyExchangeDH1SHA1}
			return s
		},
		"cipher": func() *testServer {
			s := newServer(t)
			s.cfg.Ciphers = []string{ssh.InsecureCipherAES128CBC}
			return s
		},
		"host key": func() *testServer { return newServer(t, old) },
	}
	for name, make := range cases {
		t.Run(name, func(t *testing.T) {
			srv := make()
			srv.t = t
			srv.start()
			h := newHandler()
			tg := srv.target()
			dial(tg, h)
			if err := h.result(t); err == nil || !strings.Contains(err.Error(), "Cho phép thuật toán SSH cũ") {
				t.Errorf("got %v", err)
			}
			tg.Legacy = true
			tg.Known = []model.KnownHost{known(key.PublicKey())}
			h = newHandler()
			s := dial(tg, h)
			h.mustOpen(t)
			s.Close()
			h.result(t)
		})
	}
}

// --- many sessions at once ---

func TestParallelSessions(t *testing.T) {
	checkLeaks(t)
	srv := newServer(t).start()
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			h := newHandler()
			s := dial(srv.target(), h)
			<-h.opened
			s.Write([]byte("ping"))
			eventually(t, "echo", func() bool { return h.output() == "ping" })
			s.Close()
			<-h.closed
		})
	}
	wg.Wait()
}
