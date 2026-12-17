package sshx

import (
	"context"
	"io"
	"strings"

	"golang.org/x/crypto/ssh"

	"termipug/internal/i18n"
)

type channel struct {
	io.Reader
	io.WriteCloser
	sess *ssh.Session
}

func (c *channel) Close() error { return c.sess.Close() }

// Subsystem starts a service of the server, such as sftp, on the connection of
// the terminal. ctx counts only until it has started; after that Close ends it,
// as does the end of the session.
func (s *Session) Subsystem(ctx context.Context, name string) (io.ReadWriteCloser, error) {
	s.mu.Lock()
	cl := s.client
	s.mu.Unlock()
	switch {
	case s.ctx.Err() != nil:
		return nil, errClosed
	case cl == nil:
		return nil, errNotOpen
	}
	type result struct {
		c   *channel
		err error
	}
	done := make(chan result)
	go func() { // may wait for a server that does not answer, but not longer than the connection lives
		c, err := subsystem(cl, name)
		select {
		case done <- result{c, err}:
		case <-ctx.Done():
			if err == nil {
				c.Close()
			}
		}
	}()
	select {
	case r := <-done:
		if r.err != nil {
			return nil, r.err
		}
		return r.c, nil
	case <-ctx.Done():
		return nil, contextFailure(ctx)
	}
}

func subsystem(cl *ssh.Client, name string) (*channel, error) {
	sess, err := cl.NewSession()
	if err != nil {
		return nil, execFailure(err, false, "")
	}
	in, err := sess.StdinPipe()
	if err == nil {
		var out io.Reader
		if out, err = sess.StdoutPipe(); err == nil {
			if err = sess.RequestSubsystem(name); err == nil {
				return &channel{out, in, sess}, nil
			}
		}
	}
	sess.Close()
	return nil, &failure{i18n.T("VPS này không bật %s.", strings.ToUpper(name)), nil}
}
