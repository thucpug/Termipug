package sshx

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func TestExec(t *testing.T) {
	checkLeaks(t)
	srv := newServer(t)
	hang := make(chan struct{})
	started := make(chan struct{}, 10)
	srv.exec = func(cmd string, ch ssh.Channel) uint32 {
		switch cmd {
		case "cat":
			io.Copy(ch, ch)
			return 0
		case "count":
			n, _ := io.Copy(io.Discard, ch)
			io.WriteString(ch, strings.Repeat("x", int(n>>20)))
			return 0
		case "early":
			io.WriteString(ch, "done")
			return 0
		case "fail":
			io.WriteString(ch, "partial")
			io.WriteString(ch.Stderr(), "Permission denied\x1b[0m\n")
			return 3
		case "flood":
			b := make([]byte, 1<<20)
			for range 3 {
				ch.Write(b)
			}
			return 0
		}
		started <- struct{}{}
		<-hang
		return 0
	}
	srv.start()
	t.Cleanup(func() { close(hang) })
	ctx := context.Background()
	h := newHandler()
	s := dial(srv.target(), h)
	if _, err := s.Exec(ctx, "cat", nil); err == nil {
		// Not open yet, or just open: both are fine, but it must not hang.
		h.mustOpen(t)
	}
	h.mustOpen(t)

	if out, err := s.Exec(ctx, "cat", strings.NewReader("dữ liệu\x00\xff")); err != nil || string(out) != "dữ liệu\x00\xff" {
		t.Errorf("cat: %q %v", out, err)
	}
	if out, err := s.Exec(ctx, "cat", nil); err != nil || len(out) != 0 {
		t.Errorf("no stdin: %q %v", out, err)
	}
	if out, err := s.Exec(ctx, "count", bytes.NewReader(make([]byte, 40<<20))); err != nil || len(out) != 40 {
		t.Errorf("big stdin: %d %v", len(out), err)
	}
	if out, err := s.Exec(ctx, "early", bytes.NewReader(make([]byte, 8<<20))); err != nil || string(out) != "done" {
		t.Errorf("early: %q %v", out, err)
	}
	out, err := s.Exec(ctx, "fail", nil)
	if err == nil || !strings.Contains(err.Error(), "Permission denied") || strings.Contains(err.Error(), "\x1b") || string(out) != "partial" {
		t.Errorf("fail: %q %v", out, err)
	}
	if out, err := s.Exec(ctx, "flood", nil); err == nil || len(out) != 1<<20 {
		t.Errorf("flood: %d %v", len(out), err)
	}
	broken := errors.New("đĩa hỏng")
	if _, err := s.Exec(ctx, "cat", io.MultiReader(strings.NewReader("a"), failing{broken})); err != broken {
		t.Errorf("broken stdin: %v", err)
	}
	short, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	if _, err := s.Exec(short, "hang", nil); !errors.Is(err, ErrTimeout) {
		t.Errorf("deadline: %v", err)
	}
	<-started
	gone, cancel := context.WithCancel(ctx)
	go func() { <-started; cancel() }()
	if _, err := s.Exec(gone, "hang", nil); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
	if _, err := s.Exec(gone, "cat", nil); !errors.Is(err, context.Canceled) {
		t.Errorf("already cancelled: %v", err)
	}

	// The shell was not disturbed, and no second login was made.
	s.Write([]byte("vẫn gõ được"))
	eventually(t, "echo", func() bool { return h.output() == "vẫn gõ được" })
	if srv.dialCount() != 1 {
		t.Errorf("%d connections", srv.dialCount())
	}

	// Closing the session ends a running command.
	go func() { <-started; s.Close() }()
	if _, err := s.Exec(ctx, "hang", nil); !errors.Is(err, ErrUnreachable) {
		t.Errorf("closed while running: %v", err)
	}
	if _, err := s.Exec(ctx, "cat", nil); err == nil {
		t.Error("Exec after Close worked")
	}
	h.result(t)
}

type failing struct{ err error }

func (f failing) Read([]byte) (int, error) { return 0, f.err }

func TestExecLostConnection(t *testing.T) {
	checkLeaks(t)
	srv := newServer(t)
	srv.exec = func(_ string, ch ssh.Channel) uint32 {
		io.CopyN(io.Discard, ch, 1<<20)
		srv.dropAll()
		return 0
	}
	srv.start()
	h := newHandler()
	s := dial(srv.target(), h)
	h.mustOpen(t)
	if _, err := s.Exec(context.Background(), "x", bytes.NewReader(make([]byte, 64<<20))); !errors.Is(err, ErrUnreachable) {
		t.Errorf("got %v", err)
	}
	if err := h.result(t); !errors.Is(err, ErrUnreachable) {
		t.Errorf("session: %v", err)
	}
}

func TestExecRefused(t *testing.T) {
	checkLeaks(t)
	srv := newServer(t).start() // no exec
	h := newHandler()
	s := dial(srv.target(), h)
	h.mustOpen(t)
	if _, err := s.Exec(context.Background(), "x", nil); err == nil || errors.Is(err, ErrUnreachable) {
		t.Errorf("got %v", err)
	}
	s.Close()
	h.result(t)
}

// Servers that never answer pings only lose the pacing.
func TestFeedWithoutAnswers(t *testing.T) {
	block := make(chan struct{})
	defer close(block)
	old := probePatience
	probePatience = 20 * time.Millisecond
	defer func() { probePatience = old }()
	var got bytes.Buffer
	err := feed(context.Background(), func() error { <-block; return nil }, &got, bytes.NewReader(make([]byte, 4<<20)))
	if err != nil || got.Len() != 4<<20 {
		t.Errorf("%d %v", got.Len(), err)
	}
}

// slowLink relays to port at rate bytes per second in the direction of the
// server, with a deep queue, like a home uplink.
func slowLink(t *testing.T, port, rate int) int {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			up, err := net.DialTCP("tcp", nil, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
			if err != nil {
				c.Close()
				return
			}
			queue := make(chan []byte, 4096)
			go func() { io.Copy(c, up); c.Close() }()
			go func() {
				defer close(queue)
				for {
					b := make([]byte, 16<<10)
					n, err := c.Read(b)
					if err != nil {
						return
					}
					queue <- b[:n]
				}
			}()
			go func() {
				next := time.Now()
				for b := range queue {
					if now := time.Now(); next.Before(now) {
						next = now
					}
					next = next.Add(time.Duration(len(b)) * time.Second / time.Duration(rate))
					time.Sleep(time.Until(next))
					up.Write(b)
				}
				up.Close()
			}()
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port
}

// Typing stays quick while a command is fed through a slow uplink.
func TestTypingDuringExec(t *testing.T) {
	srv := newServer(t)
	srv.exec = func(_ string, ch ssh.Channel) uint32 { io.Copy(io.Discard, ch); return 0 }
	srv.start()
	const rate = 3 << 20
	target := srv.target()
	target.Port = slowLink(t, srv.port, rate)
	h := newHandler()
	s := dial(target, h)
	h.mustOpen(t)

	const size = 8 << 20
	done := make(chan time.Duration, 1)
	start := time.Now()
	go func() {
		if _, err := s.Exec(context.Background(), "x", bytes.NewReader(make([]byte, size))); err != nil {
			t.Error(err)
		}
		done <- time.Since(start)
	}()
	var waits []time.Duration
	for typed := 1; ; typed++ {
		at := time.Now()
		s.Write([]byte("x"))
		eventually(t, "echo", func() bool { return len(h.output()) >= typed })
		waits = append(waits, time.Since(at))
		select {
		case took := <-done:
			slices.Sort(waits)
			t.Logf("%d keys: median %v, worst %v; upload %v", len(waits), waits[len(waits)/2], waits[len(waits)-1], took)
			if m := waits[len(waits)/2]; m > 250*time.Millisecond {
				t.Errorf("a key takes %v", m)
			}
			if best := time.Second * size / rate; took > 2*best {
				t.Errorf("upload took %v, the link allows %v", took, best)
			}
			s.Close()
			h.result(t)
			return
		default:
		}
	}
}
