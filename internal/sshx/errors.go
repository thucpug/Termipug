package sshx

import (
	"context"
	"errors"
	"net"
	"strings"
	"syscall"
	"unicode"

	"termipug/internal/i18n"
)

// Errors returned by this package wrap one of these where it applies. Their
// text is shown to the user and never holds a password, key or passphrase.
var (
	ErrAuth            = i18n.Error("Đăng nhập SSH bị từ chối.")
	ErrHostKeyRejected = i18n.Error("Đã dừng kết nối vì host key của máy chủ chưa được tin.")
	ErrTimeout         = i18n.Error("Máy chủ không phản hồi.")
	ErrRefused         = i18n.Error("Máy chủ từ chối kết nối.")
	ErrUnreachable     = i18n.Error("Không kết nối được tới máy chủ.")
)

var (
	errNotOpen = i18n.Error("Phiên SSH chưa kết nối xong.")
	errClosed  = i18n.Error("Phiên SSH đã đóng.")
)

// failure is an error whose whole text is meant for the user.
type failure struct {
	msg  string
	kind error // reachable through errors.Is, not shown
}

func (f *failure) Error() string { return f.msg }
func (f *failure) Unwrap() error { return f.kind }

func timeoutFailure() error {
	return &failure{i18n.T("Máy chủ không phản hồi trong thời gian chờ. Kiểm tra IP, cổng và tường lửa rồi thử lại."), ErrTimeout}
}

// contextFailure explains why ctx ended.
func contextFailure(ctx context.Context) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return timeoutFailure()
	}
	return &failure{i18n.T("Đã hủy."), context.Canceled}
}

// Winsock codes. Go does not translate them to syscall.ECONNREFUSED and friends.
const (
	wsaConnRefused = syscall.Errno(10061)
	wsaTimedOut    = syscall.Errno(10060)
	wsaNetDown     = syscall.Errno(10050)
	wsaNetUnreach  = syscall.Errno(10051)
	wsaHostUnreach = syscall.Errno(10065)
)

// dialFailure maps a TCP or DNS error.
func dialFailure(err error, addr string) error {
	var dns *net.DNSError
	var ne net.Error
	switch {
	case errors.As(err, &dns) && dns.IsNotFound:
		return &failure{i18n.T("Không tìm thấy địa chỉ %s. Kiểm tra lại tên miền và kết nối mạng.", printable(addr, 100)), ErrUnreachable}
	case errors.As(err, &dns):
		return &failure{i18n.T("Không phân giải được tên miền %s. Kiểm tra kết nối mạng hoặc DNS.", printable(addr, 100)), ErrUnreachable}
	case errors.Is(err, wsaConnRefused), errors.Is(err, syscall.ECONNREFUSED):
		return &failure{i18n.T("Máy chủ từ chối kết nối. Kiểm tra cổng SSH và dịch vụ SSH trên máy chủ."), ErrRefused}
	case errors.Is(err, wsaTimedOut), errors.As(err, &ne) && ne.Timeout():
		return timeoutFailure()
	case errors.Is(err, wsaNetDown), errors.Is(err, wsaNetUnreach), errors.Is(err, wsaHostUnreach):
		return &failure{i18n.T("Không có đường mạng tới máy chủ. Kiểm tra kết nối mạng hoặc VPN của máy này."), ErrUnreachable}
	}
	return &failure{i18n.T("Không kết nối được tới máy chủ. Kiểm tra IP, cổng và kết nối mạng."), ErrUnreachable}
}

// printable makes text from a server safe to show: no control characters, one
// line, at most max runes.
func printable(s string, max int) string {
	s = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, s)), " ")
	if r := []rune(s); len(r) > max {
		s = string(r[:max]) + "…"
	}
	return s
}
