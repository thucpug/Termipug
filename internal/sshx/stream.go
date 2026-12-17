package sshx

import (
	"context"
	"errors"
	"io"

	"golang.org/x/crypto/ssh"
)

// Stream is the output of a running command.
type Stream struct {
	io.Reader
	sess   *ssh.Session
	stderr capped
	stop   func() bool
}

// Stream runs cmd like Exec but hands out its standard output while it comes.
// ctx counts for the whole time. Wait has to be called in the end.
func (s *Session) Stream(ctx context.Context, cmd string, stdin io.Reader) (*Stream, error) {
	s.mu.Lock()
	cl := s.client
	s.mu.Unlock()
	switch {
	case s.ctx.Err() != nil:
		return nil, errClosed
	case cl == nil:
		return nil, errNotOpen
	}
	sess, err := cl.NewSession()
	if err != nil {
		return nil, execFailure(err, false, "")
	}
	st := &Stream{sess: sess, stderr: capped{max: 64 << 10}}
	sess.Stdin, sess.Stderr = stdin, &st.stderr
	if st.Reader, err = sess.StdoutPipe(); err == nil {
		st.stop = context.AfterFunc(ctx, func() { sess.Close() })
		if err = sess.Start(cmd); err == nil {
			return st, nil
		}
		st.stop()
	}
	sess.Close()
	return nil, execFailure(err, false, "")
}

// Wait throws away what was not read and returns the exit status, or an error
// when there is none because the command was cut off. stderr is what it
// complained about, at most 64 KiB.
func (st *Stream) Wait() (status int, stderr string, err error) {
	defer st.sess.Close()
	defer st.stop()
	_, _ = io.Copy(io.Discard, st.Reader)
	err = st.sess.Wait()
	var exit *ssh.ExitError
	if errors.As(err, &exit) {
		return exit.ExitStatus(), string(st.stderr.buf), nil
	}
	return 0, string(st.stderr.buf), execFailure(err, true, "")
}
