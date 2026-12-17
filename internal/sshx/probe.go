package sshx

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"strconv"
	"strings"
	"time"

	"termipug/internal/i18n"
)

const probeTimeout = 6 * time.Second

// Probe tells whether an SSH server answers at the address, and how fast. It
// reads the greeting and hangs up: nobody logs in and no key is compared.
func Probe(ctx context.Context, addr string, port int) (time.Duration, error) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	c, took, err := knock(ctx, addr, port)
	if err != nil {
		return 0, err
	}
	defer c.Close()
	defer context.AfterFunc(ctx, func() { _ = c.SetDeadline(time.Now()) })()
	// A server may send other lines before its version.
	r := bufio.NewReader(io.LimitReader(c, 16<<10))
	for {
		line, err := r.ReadString('\n')
		if strings.HasPrefix(line, "SSH-") {
			return took, nil
		}
		if err != nil {
			if ctx.Err() != nil {
				return 0, &failure{i18n.T("Cổng mở nhưng dịch vụ SSH không trả lời."), ErrTimeout}
			}
			return 0, &failure{i18n.T("Cổng mở nhưng không phải SSH, hoặc máy chủ đang chặn IP này."), ErrUnreachable}
		}
	}
}

// rdpHello is the first message of a Remote Desktop client (X.224 connection
// request), offering TLS and network level authentication.
var rdpHello = []byte{3, 0, 0, 19, 14, 0xe0, 0, 0, 0, 0, 0, 1, 0, 8, 0, 0x0b, 0, 0, 0}

// ProbeRDP is Probe for a Remote Desktop server. It stops before any login.
func ProbeRDP(ctx context.Context, addr string, port int) (time.Duration, error) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	c, took, err := knock(ctx, addr, port)
	if errors.Is(err, ErrRefused) {
		return 0, &failure{i18n.T("Máy chủ từ chối kết nối. Kiểm tra cổng và Remote Desktop trên máy chủ."), ErrRefused}
	}
	if err != nil {
		return 0, err
	}
	defer c.Close()
	defer context.AfterFunc(ctx, func() { _ = c.SetDeadline(time.Now()) })()
	answer := make([]byte, 6) // 3 0 length length, then the length again and the type
	_, err = c.Write(rdpHello)
	if err == nil {
		_, err = io.ReadFull(c, answer)
	}
	switch {
	case err == nil && answer[0] == 3 && answer[5]&0xf0 == 0xd0: // connection confirm
		return took, nil
	case err != nil && ctx.Err() != nil:
		return 0, &failure{i18n.T("Cổng mở nhưng Remote Desktop không trả lời."), ErrTimeout}
	}
	return 0, &failure{i18n.T("Cổng mở nhưng không phải Remote Desktop, hoặc máy chủ đang chặn IP này."), ErrUnreachable}
}

// knock connects and says how long that took.
func knock(ctx context.Context, addr string, port int) (net.Conn, time.Duration, error) {
	start := time.Now()
	c, err := new(net.Dialer).DialContext(ctx, "tcp", net.JoinHostPort(addr, strconv.Itoa(port)))
	if err != nil {
		if ctx.Err() != nil {
			return nil, 0, contextFailure(ctx)
		}
		return nil, 0, dialFailure(err, addr)
	}
	return c, time.Since(start), nil
}
