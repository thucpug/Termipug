package sshx

import (
	"strings"
	"testing"
)

func TestParseTarget(t *testing.T) {
	ok := []struct {
		in, user, addr string
		port           int
	}{
		{"root@1.2.3.4:2222", "root", "1.2.3.4", 2222},
		{"  root@example.com ", "root", "example.com", 22},
		{"example.com", "", "example.com", 22},
		{"example.com:2200", "", "example.com", 2200},
		{"ssh://pug@vps.vn:22/", "pug", "vps.vn", 22},
		{"root@[2001:db8::1]:2222", "root", "2001:db8::1", 2222},
		{"root@[2001:db8::1]", "root", "2001:db8::1", 22},
		{"root@2001:db8::1", "root", "2001:db8::1", 22},
		{"::1", "", "::1", 22},
		{"fe80::1%eth0", "", "fe80::1%eth0", 22},
		{"me@corp.vn@vps:23", "me@corp.vn", "vps", 23},
	}
	for _, c := range ok {
		user, addr, port, err := ParseTarget(c.in)
		if err != nil || user != c.user || addr != c.addr || port != c.port {
			t.Errorf("ParseTarget(%q) = %q %q %d %v", c.in, user, addr, port, err)
		}
	}
	for _, in := range []string{"", "  ", "@host", "root@", "root@:22", "host:", "host:0", "host:65536", "host:abc",
		"host:-1", "host:+22", "a b@host", "root@ho st", "root@[::1", "root@[::1]x", "root@[nothex]:22", "root@::1::2",
		"root@host/path", "-oProxyCommand=x", "root:hunter2@host"} {
		_, _, _, err := ParseTarget(in)
		if err == nil {
			t.Errorf("ParseTarget(%q) accepted", in)
		} else if strings.Contains(err.Error(), "hunter2") {
			t.Errorf("secret leaked: %v", err)
		}
	}
}

func TestParseOSRelease(t *testing.T) {
	cases := map[string]string{
		"NAME=\"Ubuntu\"\nID=ubuntu\nID_LIKE=debian\n": "ubuntu",
		"ID=debian\r\n": "debian",
		"ID=\"almalinux\"\nID_LIKE=\"rhel centos fedora\"":       "almalinux",
		"ID=\"rocky\"\nID_LIKE=\"rhel centos fedora\"":           "rocky",
		"ID=\"centos\"\nID_LIKE=\"rhel fedora\"":                 "centos",
		"ID='rhel'":                                              "rhel",
		"ID=fedora":                                              "fedora",
		"ID=\"opensuse-leap\"\nID_LIKE=\"suse opensuse\"":        "opensuse",
		"ID=\"opensuse-tumbleweed\"":                             "opensuse",
		"ID=\"sles\"\nID_LIKE=\"suse\"":                          "suse",
		"ID=arch":                                                "arch",
		"ID=manjaro\nID_LIKE=arch":                               "arch",
		"ID=archarm\nID_LIKE=arch":                               "arch",
		"ID=alpine":                                              "alpine",
		"ID=kali\nID_LIKE=debian":                                "kali",
		"ID=\"amzn\"\nID_LIKE=\"centos rhel fedora\"":            "amazon",
		"ID=\"ol\"\nID_LIKE=\"fedora\"":                          "oracle",
		"ID=\"cloudlinux\"\nID_LIKE=\"rhel fedora centos\"":      "cloudlinux",
		"ID=linuxmint\nID_LIKE=\"ubuntu debian\"":                "linuxmint",
		"ID=pop\nID_LIKE=\"ubuntu debian\"":                      "ubuntu",
		"ID=raspbian\nID_LIKE=debian":                            "debian",
		"ID=gentoo":                                              "gentoo",
		"ID=nixos":                                               "nixos",
		"ID=freebsd":                                             "freebsd",
		"ID=photon":                                              "linux",
		"VARIANT_ID=ubuntu\nID=weird":                            "linux",
		"ID_LIKE=debian\nNAME=x":                                 "debian",
		"CentOS release 6.10 (Final)\n":                          "centos",
		"CloudLinux Server release 6.10 (x)":                     "cloudlinux",
		"Red Hat Enterprise Linux Server release 6.9 (Santiago)": "rhel",
		"AlmaLinux release 8.10 (Cerulean Leopard)":              "almalinux",
		"Rocky Linux release 9.4 (Blue Onyx)":                    "rocky",
		"Fedora release 40 (Forty)":                              "fedora",
		"Linux\n":                                                "linux",
		"FreeBSD\n":                                              "freebsd",
		"":                                                       "linux",
	}
	for in, want := range cases {
		if got := ParseOSRelease(in); got != want {
			t.Errorf("ParseOSRelease(%q) = %q, want %q", in, got, want)
		}
	}
}
