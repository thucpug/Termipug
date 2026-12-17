package sshx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// accept opens a direct-tcpip channel and gives it to fn.
func accept(fn func(to string, ch ssh.Channel)) func(ssh.NewChannel) {
	return func(nc ssh.NewChannel) {
		var p struct {
			Host  string
			Port  uint32
			From  string
			FPort uint32
		}
		if err := ssh.Unmarshal(nc.ExtraData(), &p); err != nil {
			nc.Reject(ssh.ConnectionFailed, "bad request")
			return
		}
		ch, reqs, err := nc.Accept()
		if err != nil {
			return
		}
		go ssh.DiscardRequests(reqs)
		defer ch.Close()
		fn(fmt.Sprint(p.Host, ":", p.Port), ch)
	}
}

func TestDialTCP(t *testing.T) {
	checkLeaks(t)
	srv := newServer(t)
	asked := make(chan string, 1)
	srv.direct = accept(func(to string, ch ssh.Channel) {
		asked <- to
		in, _ := io.ReadAll(ch) // until the client closes its side
		ch.Write(bytes.ToUpper(in))
	})
	srv.start()
	h := newHandler()
	s := dial(srv.target(), h)
	h.mustOpen(t)

	c, err := s.DialTCP(t.Context(), "db.internal:3306")
	if err != nil {
		t.Fatal(err)
	}
	if to := <-asked; to != "db.internal:3306" {
		t.Errorf("asked for %s", to)
	}
	if err := c.Send(t.Context(), bytes.NewReader([]byte("select"))); err != nil {
		t.Fatal(err)
	}
	c.CloseWrite()
	if got, err := io.ReadAll(c); err != nil || string(got) != "SELECT" { // still flowing back
		t.Errorf("%q %v", got, err)
	}
	c.Close()
	s.Close()
	h.result(t)
}

func TestDialTCPErrors(t *testing.T) {
	checkLeaks(t)
	srv := newServer(t)
	refuse := func(r ssh.RejectionReason) { srv.direct = func(nc ssh.NewChannel) { nc.Reject(r, "secret words") } }
	srv.start()
	h := newHandler()
	s := dial(srv.target(), h)
	if _, err := s.DialTCP(t.Context(), "127.0.0.1:1"); err == nil {
		t.Error("worked before the session was open")
	}
	h.mustOpen(t)
	for _, c := range []struct {
		reason ssh.RejectionReason
		want   error
	}{{ssh.Prohibited, ErrForwardDenied}, {ssh.UnknownChannelType, ErrForwardDenied}, {ssh.ConnectionFailed, ErrNoService}} {
		refuse(c.reason)
		if _, err := s.DialTCP(t.Context(), "127.0.0.1:1"); !errors.Is(err, c.want) {
			t.Errorf("%v: %v", c.reason, err)
		}
	}
	refuse(ssh.ResourceShortage)
	if _, err := s.DialTCP(t.Context(), "127.0.0.1:1"); err == nil || errors.Is(err, ErrNoService) || errors.Is(err, ErrForwardDenied) {
		t.Errorf("shortage: %v", err)
	}

	// A firewall that swallows everything: the server does not answer either.
	release := make(chan struct{})
	srv.direct = func(nc ssh.NewChannel) { <-release; nc.Reject(ssh.ConnectionFailed, "") }
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := s.DialTCP(ctx, "127.0.0.1:1"); !errors.Is(err, ErrNoService) {
		t.Errorf("no answer: %v", err)
	}
	close(release)

	s.Close()
	h.result(t)
	if _, err := s.DialTCP(t.Context(), "127.0.0.1:1"); !errors.Is(err, ErrUnreachable) {
		t.Errorf("after Close: %v", err)
	}
}

// Neither a program that does not read what it asked for nor one that sends a
// lot through a slow uplink may get in the way of the shell.
func TestTypingDuringTunnels(t *testing.T) {
	srv := newServer(t)
	srv.direct = accept(func(to string, ch ssh.Channel) {
		if to == "flood:1" {
			for b := make([]byte, 32<<10); ; {
				if _, err := ch.Write(b); err != nil {
					return
				}
			}
		}
		n, _ := io.Copy(io.Discard, ch)
		ch.Write([]byte{byte(n >> 20)})
	})
	srv.start()
	const rate, size = 3 << 20, 8 << 20
	target := srv.target()
	target.Port = slowLink(t, srv.port, rate)
	h := newHandler()
	s := dial(target, h)
	h.mustOpen(t)
	flood, err := s.DialTCP(t.Context(), "flood:1")
	if err != nil {
		t.Fatal(err)
	}
	defer flood.Close()

	up, err := s.DialTCP(t.Context(), "sink:2")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan time.Duration, 1)
	start := time.Now()
	go func() {
		if err := up.Send(t.Context(), bytes.NewReader(make([]byte, size))); err != nil {
			t.Error(err)
		}
		up.CloseWrite()
		if got, err := io.ReadAll(up); err != nil || len(got) != 1 || got[0] != size>>20 {
			t.Errorf("arrived: %v MB, %v", got, err)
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
			s.Close()
			h.result(t)
			return
		default:
		}
	}
}

// However many connections ask, one ping is on its way at a time.
func TestPingsAreShared(t *testing.T) {
	var p pings
	var sent, running atomic.Int32
	release := make(chan struct{})
	gone := errors.New("gone")
	send := func() error {
		if running.Add(1) > 1 {
			t.Error("two at once")
		}
		defer running.Add(-1)
		sent.Add(1)
		<-release
		return gone
	}
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if err := p.wait(send); err != gone {
				t.Error(err)
			}
		})
	}
	time.Sleep(50 * time.Millisecond) // all of them wait
	close(release)
	wg.Wait()
	if n := sent.Load(); n > 3 {
		t.Errorf("%d pings", n)
	}
}
