package sshx

import (
	"context"
	"errors"
	"io"
	"sync"

	"golang.org/x/crypto/ssh"

	"termipug/internal/i18n"
)

// Why DialTCP failed. ErrUnreachable is the third: the session is not open.
var (
	ErrForwardDenied = i18n.Error("VPS không cho chuyển tiếp cổng. Hãy bật AllowTcpForwarding trong file sshd_config của VPS rồi khởi động lại dịch vụ SSH.")
	ErrNoService     = i18n.Error("Trên VPS không có dịch vụ nào trả lời ở địa chỉ này. Kiểm tra dịch vụ đã chạy chưa và cổng có đúng không.")

	errForward = i18n.Error("VPS không mở được thêm kết nối. Hãy thử lại sau ít phút.")
)

// Conn is a TCP connection made by the server.
type Conn struct {
	ssh.Channel
	ping func() error
}

// DialTCP makes the server connect to addr ("host:port", as the server sees
// it), over the connection of the terminal. ctx limits the dialing only.
func (s *Session) DialTCP(ctx context.Context, addr string) (*Conn, error) {
	s.mu.Lock()
	cl := s.client
	s.mu.Unlock()
	if cl == nil || s.ctx.Err() != nil {
		return nil, &failure{errClosed.Error(), ErrUnreachable}
	}
	nc, err := cl.DialContext(ctx, "tcp", addr)
	if err == nil {
		send := func() error {
			_, _, err := cl.SendRequest("keepalive@openssh.com", true, nil)
			return err
		}
		return &Conn{nc.(ssh.Channel), func() error { return s.pings.wait(send) }}, nil
	}
	var refused *ssh.OpenChannelError
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return nil, ErrNoService // a firewall may swallow what the server sends there
	case ctx.Err() != nil:
		return nil, contextFailure(ctx)
	case !errors.As(err, &refused):
		return nil, &failure{errClosed.Error(), ErrUnreachable}
	case refused.Reason == ssh.Prohibited, refused.Reason == ssh.UnknownChannelType:
		return nil, ErrForwardDenied
	case refused.Reason == ssh.ConnectionFailed:
		return nil, ErrNoService
	}
	return nil, errForward
}

// Send copies r to the other end until either of them stops, and returns the
// error of r. However much it is, typing in the shell stays quick.
func (c *Conn) Send(ctx context.Context, r io.Reader) error {
	return feed(ctx, c.ping, c.Channel, r)
}

// pings joins the pings of many connections: one is on its way at a time, and
// all who ask meanwhile share the next one. Each with its own would queue up.
type pings struct {
	mu      sync.Mutex
	running bool
	next    *ping
}

type ping struct {
	done chan struct{}
	err  error
}

// wait returns when a ping that was sent after the call is answered.
func (p *pings) wait(send func() error) error {
	p.mu.Lock()
	if p.next == nil {
		p.next = &ping{done: make(chan struct{})}
	}
	mine := p.next
	if !p.running {
		p.running = true
		go p.run(send)
	}
	p.mu.Unlock()
	<-mine.done
	return mine.err
}

func (p *pings) run(send func() error) {
	for {
		p.mu.Lock()
		now := p.next
		p.next, p.running = nil, now != nil
		p.mu.Unlock()
		if now == nil {
			return
		}
		now.err = send()
		close(now.done)
	}
}
