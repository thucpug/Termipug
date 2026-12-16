package sshx

import (
	"errors"
	"net/netip"
	"strconv"
	"strings"

	"termipug/internal/i18n"
)

// ParseTarget splits "user@host:port". The user is empty and the port 22 when
// not given. IPv6 addresses may be bare or in brackets; a port needs brackets.
func ParseTarget(s string) (user, addr string, port int, err error) {
	fail := func(msg string) (string, string, int, error) { return "", "", 0, errors.New(msg) }

	s = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(s), "ssh://"), "/")
	if i := strings.LastIndexByte(s, '@'); i >= 0 {
		user, s = s[:i], s[i+1:]
		if user == "" {
			return fail(i18n.T("Thiếu tên user trước dấu @."))
		}
		if strings.Contains(user, ":") {
			return fail(i18n.T("Không nhập mật khẩu ở đây. Chỉ nhập user@host:port, app sẽ hỏi mật khẩu sau."))
		}
	}

	port = 22
	portText, hasPort, v6 := "", false, false
	switch {
	case strings.HasPrefix(s, "["):
		host, rest, ok := strings.Cut(s[1:], "]")
		if !ok || rest != "" && rest[0] != ':' {
			return fail(i18n.T("Địa chỉ IPv6 không đúng. Ví dụ: root@[2001:db8::1]:22"))
		}
		addr, v6 = host, true
		if rest != "" {
			portText, hasPort = rest[1:], true
		}
	case strings.Count(s, ":") > 1:
		addr, v6 = s, true
	default:
		addr, portText, hasPort = strings.Cut(s, ":")
	}

	if hasPort {
		n, err := strconv.ParseUint(portText, 10, 16)
		if err != nil || n == 0 {
			return fail(i18n.T("Cổng không đúng. Cổng là số từ 1 đến 65535."))
		}
		port = int(n)
	}
	if v6 {
		if ip, err := netip.ParseAddr(addr); err != nil || !ip.Is6() {
			return fail(i18n.T("Địa chỉ IPv6 không đúng. Ví dụ: root@[2001:db8::1]:22"))
		}
	}
	if addr == "" {
		return fail(i18n.T("Thiếu địa chỉ máy chủ. Ví dụ: root@203.0.113.10:22"))
	}
	bad := func(r rune) bool { return r <= ' ' || r == 0x7f }
	if strings.ContainsFunc(user+addr, bad) || strings.ContainsAny(addr, `/\`) || addr[0] == '-' {
		return fail(i18n.T("Địa chỉ không đúng. Ví dụ: root@203.0.113.10:22"))
	}
	return user, addr, port, nil
}

// distroIDs maps an os-release ID to the ids used by the app.
var distroIDs = map[string]string{
	"ubuntu": "ubuntu", "debian": "debian", "almalinux": "almalinux", "rocky": "rocky",
	"centos": "centos", "rhel": "rhel", "fedora": "fedora",
	"opensuse": "opensuse", "opensuse-leap": "opensuse", "opensuse-tumbleweed": "opensuse",
	"opensuse-microos": "opensuse", "suse": "suse", "sles": "suse", "sled": "suse",
	"arch": "arch", "alpine": "alpine", "kali": "kali",
	"amzn": "amazon", "amazon": "amazon", "ol": "oracle", "oracle": "oracle",
	"cloudlinux": "cloudlinux", "linuxmint": "linuxmint", "gentoo": "gentoo",
	"nixos": "nixos", "freebsd": "freebsd",
}

// distroNames finds a distro in free text such as /etc/redhat-release or the
// output of uname -s. Order matters: "Red Hat" comes after its rebuilds.
var distroNames = [][2]string{
	{"cloudlinux", "cloudlinux"}, {"almalinux", "almalinux"}, {"rocky", "rocky"},
	{"centos", "centos"}, {"oracle", "oracle"}, {"fedora", "fedora"},
	{"red hat", "rhel"}, {"freebsd", "freebsd"},
}

// ParseOSRelease returns the distro id for the content of /etc/os-release,
// /etc/redhat-release or the output of uname -s. Anything it does not know is
// "linux".
func ParseOSRelease(s string) string {
	var id, like string
	for line := range strings.Lines(s) {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		v = strings.ToLower(strings.Trim(v, `"'`))
		switch k {
		case "ID":
			id = v
		case "ID_LIKE":
			like = v
		}
	}
	if id != "" || like != "" {
		for _, c := range append([]string{id}, strings.Fields(like)...) {
			if d, ok := distroIDs[c]; ok {
				return d
			}
		}
		return "linux"
	}
	s = strings.ToLower(s)
	for _, n := range distroNames {
		if strings.Contains(s, n[0]) {
			return n[1]
		}
	}
	return "linux"
}
