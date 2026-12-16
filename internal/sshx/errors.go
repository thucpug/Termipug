package sshx

import (
	"context"
	"errors"
	"net"
	"strings"
	"syscall"
	"unicode"
)

// Errors returned by this package wrap one of these where it applies. Their
// text is shown to the user and never holds a password, key or passphrase.
var (
	ErrAuth            = errors.New("Đăng nhập SSH bị từ chối.")
	ErrHostKeyRejected = errors.New("Đã dừng kết nối vì host key của máy chủ chưa được tin.")
	ErrTimeout         = errors.New("Máy chủ không phản hồi.")
	ErrRefused         = errors.New("Máy chủ từ chối kết nối.")
	ErrUnreachable     = errors.New("Không kết nối được tới máy chủ.")
)

var (
	errNotOpen = errors.New("Phiên SSH chưa kết nối xong.")
	errClosed  = errors.New("Phiên SSH đã đóng.")
)

// failure is an error whose whole text is meant for the user.
type failure struct {
	msg  string
	kind error // reachable through errors.Is, not shown
}

func (f *failure) Error() string { return f.msg }
func (f *failure) Unwrap() error { return f.kind }

func timeoutFailure() error {
	return &failure{"Máy chủ không phản hồi trong thời gian chờ. Kiểm tra IP, cổng và tường lửa rồi thử lại.", ErrTimeout}
}

// contextFailure explains why ctx ended.
func contextFailure(ctx context.Context) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return timeoutFailure()
	}
	return &failure{"Đã hủy.", context.Canceled}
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
		return &failure{"Không tìm thấy địa chỉ " + printable(addr, 100) + ". Kiểm tra lại tên miền và kết nối mạng.", ErrUnreachable}
	case errors.As(err, &dns):
		return &failure{"Không phân giải được tên miền " + printable(addr, 100) + ". Kiểm tra kết nối mạng hoặc DNS.", ErrUnreachable}
	case errors.Is(err, wsaConnRefused), errors.Is(err, syscall.ECONNREFUSED):
		return &failure{"Máy chủ từ chối kết nối. Kiểm tra cổng SSH và dịch vụ SSH trên máy chủ.", ErrRefused}
	case errors.Is(err, wsaTimedOut), errors.As(err, &ne) && ne.Timeout():
		return timeoutFailure()
	case errors.Is(err, wsaNetDown), errors.Is(err, wsaNetUnreach), errors.Is(err, wsaHostUnreach):
		return &failure{"Không có đường mạng tới máy chủ. Kiểm tra kết nối mạng hoặc VPN của máy này.", ErrUnreachable}
	}
	return &failure{"Không kết nối được tới máy chủ. Kiểm tra IP, cổng và kết nối mạng.", ErrUnreachable}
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
