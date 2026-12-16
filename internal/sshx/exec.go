package sshx

import (
	"context"
	"errors"
	"io"
	"time"

	"golang.org/x/crypto/ssh"

	"termipug/internal/i18n"
)

// Exec runs cmd on the connection of the terminal, next to its shell and
// without a PTY, and returns its standard output (at most 1 MiB), also when the
// command fails. It ends when the command does, ctx ends or the session closes.
//
// With an error from stdin the command is cut off and that error is returned. A
// command that is cut off just sees the end of its input, so it must be able to
// tell that from the real end. stdin may still be read once after Exec returns.
func (s *Session) Exec(ctx context.Context, cmd string, stdin io.Reader) (stdout []byte, err error) {
	s.mu.Lock()
	cl := s.client
	s.mu.Unlock()
	switch {
	case s.ctx.Err() != nil:
		return nil, errClosed
	case cl == nil:
		return nil, errNotOpen
	case ctx.Err() != nil:
		return nil, contextFailure(ctx)
	}
	run, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	defer context.AfterFunc(s.ctx, func() { cancel(errClosed) })()

	type result struct {
		out []byte
		err error
	}
	done := make(chan result, 1)
	go func() { // may outlive Exec while the server does not answer, but not the connection
		out, err := execute(run, cancel, cl, cmd, stdin)
		done <- result{out, err}
	}()
	select {
	case r := <-done:
		if run.Err() == nil {
			return r.out, r.err
		}
	case <-run.Done():
	}
	switch cause := context.Cause(run); {
	case ctx.Err() != nil:
		return nil, contextFailure(ctx)
	case cause == errClosed:
		return nil, &failure{i18n.T("Mất kết nối khi đang chạy lệnh trên máy chủ. Hãy thử lại."), ErrUnreachable}
	default:
		return nil, cause // of stdin
	}
}

func execute(ctx context.Context, cancel context.CancelCauseFunc, cl *ssh.Client, cmd string, stdin io.Reader) ([]byte, error) {
	sess, err := cl.NewSession()
	if err != nil {
		return nil, execFailure(err, false, "")
	}
	defer sess.Close()
	defer context.AfterFunc(ctx, func() { sess.Close() })()
	stdout, stderr := capped{max: 1 << 20}, capped{max: 4 << 10}
	sess.Stdout, sess.Stderr = &stdout, &stderr
	in, err := sess.StdinPipe()
	if err != nil {
		return nil, err
	}
	if err := sess.Start(cmd); err != nil {
		return nil, execFailure(err, false, "")
	}
	if stdin != nil {
		go func() {
			err := feed(ctx, func() error {
				_, _, err := cl.SendRequest("keepalive@openssh.com", true, nil)
				return err
			}, in, stdin)
			if err != nil {
				cancel(err)
				return
			}
			in.Close()
		}()
	} else {
		in.Close()
	}
	err = execFailure(sess.Wait(), true, string(stderr.buf))
	if err == nil && stdout.over {
		err = &failure{i18n.T("Lệnh trên máy chủ trả về quá nhiều dữ liệu."), nil}
	}
	return stdout.buf, err
}

// execFailure explains the end of a command; nil when it succeeded.
func execFailure(err error, started bool, stderr string) error {
	var exit *ssh.ExitError
	var noStatus *ssh.ExitMissingError
	var refused *ssh.OpenChannelError
	switch {
	case errors.As(err, &exit):
		msg := i18n.T("Lệnh trên máy chủ bị lỗi (mã %d)", exit.ExitStatus())
		if text := printable(stderr, 500); text != "" {
			msg += ": " + text
		}
		return &failure{msg, nil}
	case errors.As(err, &refused):
		return &failure{i18n.T("Máy chủ không cho mở thêm phiên trên kết nối này."), nil}
	case !started && err != nil && !errors.Is(err, io.EOF):
		return &failure{i18n.T("Máy chủ không cho user này chạy lệnh."), nil}
	case !started && err != nil, errors.As(err, &noStatus):
		return &failure{i18n.T("Mất kết nối khi đang chạy lệnh trên máy chủ. Hãy thử lại."), ErrUnreachable}
	}
	return nil
}

const (
	feedChunk = 32 << 10
	minWindow = 128 << 10
	maxWindow = 16 << 20
	queueLow  = 40 * time.Millisecond // below: room for more
	queueHigh = 80 * time.Millisecond // above: keys typed meanwhile would feel slow
)

// probePatience is how long feed waits for a server that does not answer pings.
var probePatience = 10 * time.Second

// feed copies r to a command. The shell shares the connection, and a key
// pressed now has to wait for everything sent before it. So feed keeps the data
// under way small enough: ping returns when the server has got all that was
// sent before, and the time this takes beyond the best one is the queue.
//
// It returns nil when the command stopped reading, which is its own business.
func feed(ctx context.Context, ping func() error, w io.Writer, r io.Reader) error {
	type answer struct {
		upto int64
		took time.Duration
		err  error
	}
	answers := make(chan answer, 1)
	var sent, acked int64
	var best time.Duration
	window, probing, full := int64(minWindow), false, false

	probe := func() {
		if probing || sent == acked {
			return
		}
		probing = true
		go func(upto int64) {
			start := time.Now()
			err := ping()
			answers <- answer{upto, time.Since(start), err}
		}(sent)
	}
	learn := func(a answer) {
		probing = false
		if a.err != nil {
			window = 1 << 62 // the connection is gone; writing will tell
			return
		}
		acked, window = a.upto, min(window, maxWindow)
		if best == 0 || a.took < best {
			best = a.took
		}
		switch queue := a.took - best; {
		case queue > queueHigh:
			window = max(window*6/10, minWindow)
		case queue < queueLow && full:
			window = min(window*3/2, maxWindow)
		}
		full = false
		probe()
	}

	buf := make([]byte, feedChunk)
	for {
		n, err := r.Read(buf)
		for n > 0 && sent-acked >= window {
			full = true
			select {
			case a := <-answers:
				learn(a)
			case <-time.After(probePatience): // a server that never answers pings
				window = 1 << 62
			case <-ctx.Done():
				return nil
			}
		}
		if n > 0 {
			if _, err := w.Write(buf[:n]); err != nil {
				return nil
			}
			sent += int64(n)
			select {
			case a := <-answers:
				learn(a)
			default:
				probe()
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}
