package sshx

import (
	"bytes"
	"context"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/ssh"

	"termipug/internal/i18n"
)

// Handler receives what happens in a Session. Calls come from background
// goroutines. ctx ends when the session is closed.
type Handler interface {
	// HostKey blocks until the user answers; true means trust.
	HostKey(ctx context.Context, p HostKeyPrompt) bool
	// Password asks the user after the server refused what we had. reason is
	// ready to show.
	Password(ctx context.Context, reason string) (pw string, ok bool)
	Opened()
	// Output gets joined output. p must not be kept after it returns.
	Output(p []byte)
	OS(id string)
	// Closed is called exactly once and is the last call. nil means the user
	// or the shell ended the session.
	Closed(err error)
}

// Session is one interactive shell. Its methods may be called at any time,
// from any goroutine, also after it has ended.
type Session struct {
	h       Handler
	ctx     context.Context
	cancel  context.CancelFunc
	out     *output
	latency atomic.Int64

	mu         sync.Mutex
	cols, rows int
	shell      *ssh.Session // nil until open and after the end
	client     *ssh.Client  // the same; for Exec
	stdin      io.Writer

	writing, resizing sync.Mutex // keep concurrent calls in order

	pings pings // of the tunnels
}

// Dial starts connecting and returns at once. The session lives until the shell
// ends, the connection drops, Close is called or ctx ends.
func Dial(ctx context.Context, t Target, cols, rows int, h Handler) *Session {
	s := &Session{h: h, out: newOutput(h.Output), cols: max(cols, 1), rows: max(rows, 1)}
	s.ctx, s.cancel = context.WithCancel(ctx)
	t.Creds.PrivateKey = bytes.Clone(t.Creds.PrivateKey)
	go func() {
		err := s.serve(t)
		s.mu.Lock()
		s.shell, s.stdin, s.client = nil, nil, nil
		s.mu.Unlock()
		if s.ctx.Err() != nil {
			err = nil // ended from this side, whatever it broke on the way
		}
		s.cancel()
		h.Closed(err)
	}()
	return s
}

func (s *Session) serve(t Target) error {
	defer s.out.stop()
	var shell *ssh.Session
	var stdin io.Writer
	var cols, rows int
	c, err := connect(s.ctx, t, s.h, func(cl *ssh.Client) (err error) {
		if shell, err = cl.NewSession(); err != nil {
			return &failure{i18n.T("Máy chủ không cho mở phiên mới."), nil}
		}
		shell.Stdout, shell.Stderr = s.out, s.out
		if stdin, err = shell.StdinPipe(); err != nil {
			return err
		}
		s.mu.Lock()
		cols, rows = s.cols, s.rows
		s.mu.Unlock()
		modes := ssh.TerminalModes{ssh.ECHO: 1, ssh.IUTF8: 1, ssh.TTY_OP_ISPEED: 38400, ssh.TTY_OP_OSPEED: 38400}
		if err = shell.RequestPty("xterm-256color", rows, cols, modes); err != nil {
			return &failure{i18n.T("Máy chủ không cấp terminal (PTY) cho user này."), nil}
		}
		if err = shell.Shell(); err != nil {
			return &failure{i18n.T("Máy chủ không cho user này mở shell."), nil}
		}
		return nil
	})
	if err != nil {
		return err
	}

	var wg sync.WaitGroup
	defer wg.Wait()
	defer c.link.Close()
	defer context.AfterFunc(s.ctx, func() {
		c.link.Close()
		s.out.stop()
	})()

	s.mu.Lock()
	s.shell, s.stdin, s.client = shell, stdin, c.Client
	resized := cols != s.cols || rows != s.rows
	s.mu.Unlock()
	if resized {
		s.sendSize()
	}

	if s.ctx.Err() == nil {
		s.h.Opened()
	}
	wg.Go(s.out.pump)
	wg.Go(func() {
		c.Wait()
		s.out.release()
	})
	var lost atomic.Bool
	wg.Go(func() {
		if c.keepalive(func(d time.Duration) { s.latency.Store(int64(d)) }) {
			lost.Store(true)
			c.link.Close()
		}
	})
	if t.DetectOS {
		wg.Go(func() {
			if id := detectOS(c.Client); id != "" && s.ctx.Err() == nil {
				s.h.OS(id)
			}
		})
	}

	err = shell.Wait()
	dropped := c.link.dead.Load()
	s.out.finish()

	// Any exit status is a normal end. Only a missing one on a dead connection
	// means the session was cut off.
	var noStatus *ssh.ExitMissingError
	switch {
	case !errors.As(err, &noStatus):
		return nil
	case lost.Load():
		return &failure{i18n.T("Mất kết nối: máy chủ không còn phản hồi. Kiểm tra mạng rồi kết nối lại."), ErrTimeout}
	case dropped:
		return &failure{i18n.T("Mất kết nối tới máy chủ. Kiểm tra mạng rồi kết nối lại."), ErrUnreachable}
	}
	return nil
}

// Write sends input to the shell. It blocks while the remote side is not
// reading.
func (s *Session) Write(p []byte) error {
	s.mu.Lock()
	w := s.stdin
	s.mu.Unlock()
	if s.ctx.Err() != nil {
		return errClosed
	}
	if w == nil {
		return errNotOpen
	}
	s.writing.Lock()
	defer s.writing.Unlock()
	if _, err := w.Write(p); err != nil {
		return errClosed
	}
	return nil
}

// Resize sets the terminal size. Before the shell is open it only remembers it.
func (s *Session) Resize(cols, rows int) error {
	if s.ctx.Err() != nil {
		return errClosed
	}
	s.mu.Lock()
	s.cols, s.rows = max(cols, 1), max(rows, 1)
	s.mu.Unlock()
	return s.sendSize()
}

// sendSize sends the latest size, so that racing calls cannot leave an old one.
func (s *Session) sendSize() error {
	s.resizing.Lock()
	defer s.resizing.Unlock()
	s.mu.Lock()
	cols, rows, shell := s.cols, s.rows, s.shell
	s.mu.Unlock()
	if shell == nil {
		return nil
	}
	if err := shell.WindowChange(rows, cols); err != nil {
		return errClosed
	}
	return nil
}

// Ack tells that the UI has drawn n bytes. Reading stops while more than 1 MiB
// is waiting to be drawn.
func (s *Session) Ack(n int) { s.out.ack(n) }

// Latency is the last measured round trip, 0 before the first one.
func (s *Session) Latency() time.Duration { return time.Duration(s.latency.Load()) }

// Close ends the session. It does not wait; Closed follows.
func (s *Session) Close() { s.cancel() }
