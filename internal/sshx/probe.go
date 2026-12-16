package sshx

import (
	"bufio"
	"context"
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
	start := time.Now()
	c, err := new(net.Dialer).DialContext(ctx, "tcp", net.JoinHostPort(addr, strconv.Itoa(port)))
	if err != nil {
		if ctx.Err() != nil {
			return 0, contextFailure(ctx)
		}
		return 0, dialFailure(err, addr)
	}
	defer c.Close()
	took := time.Since(start)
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
