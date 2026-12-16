package main

import (
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"termipug/internal/sshx"
)

const ubuntuStats = `Chào từ .bashrc
termipug-stats-1
@stat
cpu  1056426 2134 389821 98765432 45678 0 12345 6789 0 0
4
@mem
MemTotal:        8131852 kB
MemFree:          512340 kB
MemAvailable:    4632100 kB
Buffers:          201232 kB
Cached:          3500120 kB
SwapCached:            0 kB
SReclaimable:     310000 kB
SwapTotal:       2097148 kB
SwapFree:        1835004 kB
HugePages_Total:       0
Hugepagesize:       2048 kB
@load
0.42 0.37 0.30 2/187 12345
@df
Filesystem     1024-blocks     Used Available Capacity Mounted on
tmpfs               813188     1180    812008       1% /run
/dev/vda1         81000000 30000000  46866000      40% /
tmpfs              4065924        0   4065924       0% /dev/shm
tmpfs                 5120        0      5120       0% /run/lock
/dev/vda15          106832     6186    100646       6% /boot/efi
/dev/vdb1         20511312 19462736         0     100% /backup
/dev/loop0           65536    65536         0     100% /snap/core20/2318
/dev/loop1           93952    93952         0     100% /snap/lxd/29351
overlay           81000000 30000000  46866000      40% /var/lib/docker/overlay2/9f1c3e/merged
shm                  65536        0     65536       0% /var/lib/docker/containers/9f1c3e/mounts/shm
/dev/vda1         81000000 30000000  46866000      40% /home
efivarfs               256       12       240       5% /sys/firmware/efi/efivars
tmpfs               813184        4    813180       1% /run/user/0
@end
`

// CentOS 6: kernel 2.6.32 has no MemAvailable, and df without -P wraps long
// device names.
const centos6Stats = `termipug-stats-1
@stat
cpu  2255 34 2290 22625563 6290 127 456 0 0
2
@mem
MemTotal:        1922260 kB
MemFree:          140504 kB
Buffers:          120764 kB
Cached:           987456 kB
SwapCached:         1234 kB
SReclaimable:      80000 kB
SwapTotal:       4128760 kB
SwapFree:        4128760 kB
@load
0.00 0.01 0.05 1/120 2210
@df
Filesystem           1K-blocks      Used Available Use% Mounted on
/dev/mapper/VolGroup-lv_root
                      51475068   4523640  44330028  10% /
tmpfs                   961128         0    961128   0% /dev/shm
/dev/sda1               495844     39548    430696   9% /boot
@end
`

// Alpine: busybox df does not know -l, so the command asked for / alone.
const alpineStats = `termipug-stats-1
@stat
cpu  4705 0 2309 1384533 1023 0 41 0 0 0
1
@mem
MemTotal:         493024 kB
MemFree:           20604 kB
MemAvailable:     391584 kB
SwapTotal:             0 kB
SwapFree:              0 kB
@load
0.08 0.03 0.01 1/77 1925
@df
Filesystem           1024-blocks    Used Available Capacity Mounted on
/dev/sda3              7735936   1145036   6176444  16% /
@end
`

func TestReadStats(t *testing.T) {
	r, v := readStats([]byte(ubuntuStats), nil)
	if v != statsGood {
		t.Fatal(v)
	}
	s := r.stats
	if !r.cpu.ok || r.cpu.total != 1056426+2134+389821+98765432+45678+0+12345+6789 || r.cpu.idle != 98765432+45678 {
		t.Errorf("cpu %+v", r.cpu)
	}
	if s.Cores != 4 || s.Load1 != 0.42 {
		t.Errorf("cores %d load %v", s.Cores, s.Load1)
	}
	if s.MemTotal != 8131852*1024 || s.MemUsed != (8131852-4632100)*1024 {
		t.Errorf("mem %d/%d", s.MemUsed, s.MemTotal)
	}
	if s.SwapTotal != 2097148*1024 || s.SwapUsed != (2097148-1835004)*1024 {
		t.Errorf("swap %d/%d", s.SwapUsed, s.SwapTotal)
	}
	want := []VpsDisk{
		{"/", 30000000 * 1024, (30000000 + 46866000) * 1024},
		{"/backup", 19462736 * 1024, 19462736 * 1024},
		{"/boot/efi", 6186 * 1024, (6186 + 100646) * 1024},
	}
	if fmt.Sprint(s.Disks) != fmt.Sprint(want) {
		t.Errorf("disks\n%v\nwant\n%v", s.Disks, want)
	}

	r, v = readStats([]byte(centos6Stats), nil)
	s = r.stats
	if v != statsGood || s.Cores != 2 || !r.cpu.ok || r.cpu.idle != 22625563+6290 {
		t.Errorf("centos 6: %v %+v %d", v, r.cpu, s.Cores)
	}
	if want := int64(1922260-140504-120764-987456-80000) * 1024; s.MemUsed != want || s.MemTotal != 1922260*1024 {
		t.Errorf("centos 6 mem %d, want %d", s.MemUsed, want)
	}
	if s.SwapUsed != 0 || s.SwapTotal != 4128760*1024 {
		t.Errorf("centos 6 swap %d/%d", s.SwapUsed, s.SwapTotal)
	}
	if fmt.Sprint(s.Disks) != fmt.Sprint([]VpsDisk{{"/", 4523640 * 1024, (4523640 + 44330028) * 1024}, {"/boot", 39548 * 1024, (39548 + 430696) * 1024}}) {
		t.Errorf("centos 6 disks %v", s.Disks)
	}

	r, v = readStats([]byte(alpineStats), nil)
	s = r.stats
	if v != statsGood || s.Cores != 1 || s.SwapTotal != 0 || len(s.Disks) != 1 || s.Disks[0].Mount != "/" || s.MemUsed != (493024-391584)*1024 {
		t.Errorf("alpine: %v %+v", v, s)
	}
}

func TestReadStatsGarbage(t *testing.T) {
	huge := `termipug-stats-1
@stat
cpu  99999999999999999999 1 2 3 4
-5
@mem
MemTotal:  99999999999999999 kB
MemAvailable: 12 kB
SwapTotal: 100 kB
SwapFree: 900 kB
@load
NaN 1 1
@df
Filesystem 1024-blocks Used Available Capacity Mounted on
/dev/sda1 99999999999999999999 1 2 1% /
/dev/sdb1 9000000000000000 9000000000000000 0 100% /huge
/dev/sdc1 100 50 50 abc /odd
/dev/sdd1 100 -50 150 0% /neg
/dev/sde1 100 50 50 50% relative
/dev/sdf1 100 50 50 50% /ctl` + "\x1b[31m\x07" + `
@end
`
	r, v := readStats([]byte(huge), nil)
	s := r.stats
	if v != statsGood { // swap and one disk still make sense
		t.Fatal(v)
	}
	if r.cpu.ok || s.Cores != 0 || s.MemTotal != 0 || s.MemUsed != 0 || s.Load1 != 0 {
		t.Errorf("took garbage: %+v %+v", r.cpu, s)
	}
	if s.SwapTotal != 100*1024 || s.SwapUsed != 0 {
		t.Errorf("swap %d/%d", s.SwapUsed, s.SwapTotal)
	}
	if len(s.Disks) != 1 || s.Disks[0].Mount != "/ctl[31m" || s.Disks[0].Total != 100*1024 {
		t.Errorf("disks %+v", s.Disks)
	}
	for _, l := range []string{"inf", "-3", "1e400", "0x10"} {
		if x := parseLoad([]string{l}); x != 0 {
			t.Errorf("load %q = %v", l, x)
		}
	}
	if x := parseLoad([]string{"123456789 1 1"}); x != 1e6 {
		t.Errorf("load bound %v", x)
	}
	if _, v := readStats([]byte("termipug-stats-1\n@stat\nxyz\n@mem\n@df\n"), nil); v != statsFailed {
		t.Errorf("nothing usable: %v", v)
	}
	if _, v := readStats([]byte("Chào\ntermipug-stats-1\n@none\n"), nil); v != statsUnsupported {
		t.Errorf("no /proc: %v", v)
	}
	if _, v := readStats([]byte("This account is currently not available.\n"), errors.New("mã 1")); v != statsUnsupported {
		t.Errorf("nologin: %v", v)
	}
	if _, v := readStats(nil, errors.New("Máy chủ không cho user này chạy lệnh.")); v != statsUnsupported {
		t.Errorf("exec refused: %v", v)
	}
	if _, v := readStats(nil, fmt.Errorf("x: %w", sshx.ErrTimeout)); v != statsFailed {
		t.Errorf("timeout: %v", v)
	}
	if _, v := readStats([]byte(alpineStats[:60]), fmt.Errorf("x: %w", sshx.ErrUnreachable)); v != statsFailed {
		t.Errorf("lost: %v", v)
	}
	if _, v := readStats([]byte("1. Thoát\n2. Xem log\n"), nil); v != statsUnsupported {
		t.Errorf("a menu: %v", v)
	}
}

func TestCPUPercent(t *testing.T) {
	a := cpuSample{total: 1000, idle: 800, ok: true}
	for _, c := range []struct {
		cur  cpuSample
		want float64
	}{
		{cpuSample{1100, 850, true}, 50},
		{cpuSample{1300, 1100, true}, 0},
		{cpuSample{1300, 800, true}, 100},
		{cpuSample{1003, 801, true}, 66.7},
		{cpuSample{1000, 800, true}, -1}, // no time passed
		{cpuSample{900, 700, true}, -1},  // counters went back
		{cpuSample{1100, 950, true}, -1}, // more idle than time
		{cpuSample{1100, 750, true}, -1},
		{cpuSample{}, -1},
	} {
		if got := cpuPercent(a, c.cur); got != c.want {
			t.Errorf("%+v: %v, want %v", c.cur, got, c.want)
		}
	}
}

// statsServer answers statsCommand with the n-th output of out.
func statsServer(t *testing.T, srv *sshServer, out func(n int) (string, uint32)) *atomic.Int32 {
	t.Helper()
	var calls atomic.Int32
	srv.exec = func(cmd string, ch ssh.Channel) uint32 {
		if cmd != statsCommand {
			fmt.Fprint(ch, "ID=ubuntu\n")
			return 0
		}
		text, code := out(int(calls.Add(1)))
		fmt.Fprint(ch, text)
		return code
	}
	return &calls
}

// ticking is Ubuntu output whose CPU counters advance 400 jiffies a call, 100
// of them busy.
func ticking(n int) (string, uint32) {
	return strings.Replace(ubuntuStats, "cpu  1056426 2134 389821 98765432 45678",
		fmt.Sprintf("cpu  %d 2134 389821 %d 45678", 1056426+100*n, 98765432+300*n), 1), 0
}

func TestSessionStats(t *testing.T) {
	a, r, srv := openVault(t)
	calls := statsServer(t, srv, ticking)
	sid, n := connected(t, a, r, addHost(t, a, srv, testPass))

	s, err := a.SessionStats(sid)
	if err != nil || !s.OK || s.CPU != -1 || s.MemTotal != 8131852*1024 || len(s.Disks) != 3 {
		t.Fatalf("first: %+v %v", s, err)
	}
	s, err = a.SessionStats(sid)
	if err != nil || !s.OK || s.CPU != 25 {
		t.Fatalf("second: %+v %v", s, err)
	}

	// a new connection starts without the old reading
	if err := a.Reconnect(sid, 80, 24); err != nil {
		t.Fatal(err)
	}
	r.waitState(t, n, "open")
	if s, err = a.SessionStats(sid); err != nil || !s.OK || s.CPU != -1 {
		t.Fatalf("after reconnect: %+v %v", s, err)
	}
	if s, err = a.SessionStats(sid); err != nil || s.CPU != 25 {
		t.Fatalf("after reconnect, second: %+v %v", s, err)
	}
	if calls.Load() != 4 {
		t.Errorf("%d calls", calls.Load())
	}
	if _, err := a.SessionStats("nope"); err != errNoSession {
		t.Error(err)
	}
	_ = a.CloseSession(sid)
	if _, err := a.SessionStats(sid); err != errNoSession {
		t.Error(err)
	}
}

func TestSessionStatsUnsupported(t *testing.T) {
	for name, c := range map[string]struct {
		out  string
		code uint32
	}{
		"no /proc":      {"termipug-stats-1\n@none\n", 0},
		"forced menu":   {"Chọn: 1) Thoát\n", 0},
		"nologin shell": {"This account is currently not available.\n", 1},
	} {
		t.Run(name, func(t *testing.T) {
			a, r, srv := openVault(t)
			calls := statsServer(t, srv, func(int) (string, uint32) { return c.out, c.code })
			sid, _ := connected(t, a, r, addHost(t, a, srv, testPass))
			for range 3 {
				s, err := a.SessionStats(sid)
				if err != nil || s.OK {
					t.Fatalf("%+v %v", s, err)
				}
			}
			if calls.Load() != 1 {
				t.Errorf("asked %d times", calls.Load())
			}
		})
	}
}

// Three failures in a row give up; fewer do not.
func TestSessionStatsFailures(t *testing.T) {
	a, r, srv := openVault(t)
	script := []string{"garbage", "termipug-stats-1\n@stat\n", "ok", "garbage", "garbage", "garbage", "ok"}
	calls := statsServer(t, srv, func(n int) (string, uint32) {
		if script[n-1] == "ok" {
			return ticking(n)
		}
		return "termipug-stats-1\n" + script[n-1], 0
	})
	sid, _ := connected(t, a, r, addHost(t, a, srv, testPass))
	for i, want := range []string{"error", "error", "ok", "error", "error", "gone", "gone"} {
		s, err := a.SessionStats(sid)
		got := "ok"
		switch {
		case err != nil:
			got = "error"
		case !s.OK:
			got = "gone"
		}
		if got != want {
			t.Fatalf("call %d: %s (%+v %v), want %s", i+1, got, s, err, want)
		}
	}
	if calls.Load() != 6 {
		t.Errorf("%d calls", calls.Load())
	}
}

func TestSessionStatsSlow(t *testing.T) {
	old := statsTimeout
	statsTimeout = 300 * time.Millisecond
	defer func() { statsTimeout = old }()
	a, r, srv := openVault(t)
	release := make(chan struct{})
	defer close(release)
	statsServer(t, srv, func(n int) (string, uint32) {
		if n == 1 {
			select {
			case <-release:
			case <-time.After(5 * time.Second):
			}
		}
		return ticking(n)
	})
	sid, _ := connected(t, a, r, addHost(t, a, srv, testPass))
	start := time.Now()
	if _, err := a.SessionStats(sid); err == nil || !errors.Is(err, sshx.ErrTimeout) {
		t.Fatalf("slow call: %v", err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("waited %v", d)
	}
	if s, err := a.SessionStats(sid); err != nil || !s.OK {
		t.Fatalf("after a slow call: %+v %v", s, err)
	}
}

// A call while one runs gets an answer at once and runs nothing.
func TestSessionStatsParallel(t *testing.T) {
	a, r, srv := openVault(t)
	entered, release := make(chan struct{}, 4), make(chan struct{})
	calls := statsServer(t, srv, func(n int) (string, uint32) {
		entered <- struct{}{}
		if n == 2 {
			<-release
		}
		return ticking(n)
	})
	sid, _ := connected(t, a, r, addHost(t, a, srv, testPass))
	first, _ := a.SessionStats(sid)

	var wg sync.WaitGroup
	var slow VpsStats
	wg.Go(func() { slow, _ = a.SessionStats(sid) })
	<-entered
	<-entered
	for range 5 {
		start := time.Now()
		s, err := a.SessionStats(sid)
		if err != nil || !s.OK || s.MemTotal != first.MemTotal || time.Since(start) > 500*time.Millisecond {
			t.Errorf("meanwhile: %+v %v after %v", s, err, time.Since(start))
		}
	}
	close(release)
	wg.Wait()
	if !slow.OK || slow.CPU != 25 || calls.Load() != 2 {
		t.Errorf("slow %+v, %d calls", slow, calls.Load())
	}
}

// A server that does not let the user run commands at all.
func TestSessionStatsExecRefused(t *testing.T) {
	a, r := testApp(t, t.TempDir())
	if _, err := a.CreateVault(testMaster, false); err != nil {
		t.Fatal(err)
	}
	srv := refusingServer(t)
	sid, _ := connected(t, a, r, addHost(t, a, srv, testPass))
	for range 2 {
		if s, err := a.SessionStats(sid); err != nil || s.OK {
			t.Fatalf("%+v %v", s, err)
		}
	}
}

func refusingServer(t *testing.T) *sshServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &sshServer{addr: "127.0.0.1", port: ln.Addr().(*net.TCPAddr).Port, signer: newSigner(t)}
	t.Cleanup(func() { ln.Close(); s.drop() })
	cfg := &ssh.ServerConfig{PasswordCallback: func(_ ssh.ConnMetadata, pw []byte) (*ssh.Permissions, error) {
		if string(pw) == testPass {
			return nil, nil
		}
		return nil, fmt.Errorf("denied")
	}}
	cfg.AddHostKey(s.signer)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			s.mu.Lock()
			s.conns = append(s.conns, c)
			s.mu.Unlock()
			go func() {
				_, chans, reqs, err := ssh.NewServerConn(c, cfg)
				if err != nil {
					return
				}
				go ssh.DiscardRequests(reqs)
				for nc := range chans {
					ch, creqs, err := nc.Accept()
					if err != nil {
						return
					}
					go func() {
						for r := range creqs {
							_ = r.Reply(r.Type != "exec", nil)
							if r.Type == "shell" {
								go func() { fmt.Fprint(ch, "$ "); _, _ = io.Copy(ch, ch) }()
							}
						}
					}()
				}
			}()
		}
	}()
	return s
}

// The real command, run by the sh and dash of Git for Windows, which emulate
// /proc and have df.
func TestStatsCommandInShell(t *testing.T) {
	eachShell(t, func(t *testing.T, sh *shell) {
		a, _, _, sid := uploadApp(t, sh)
		s, err := a.SessionStats(sid)
		if err != nil || !s.OK || s.CPU != -1 || s.MemTotal <= 0 || s.MemUsed <= 0 || s.MemUsed > s.MemTotal || s.Cores <= 0 || len(s.Disks) == 0 {
			t.Fatalf("%+v %v", s, err)
		}
		for _, d := range s.Disks {
			if d.Total <= 0 || d.Used > d.Total || !strings.HasPrefix(d.Mount, "/") {
				t.Errorf("disk %+v", d)
			}
		}
		time.Sleep(300 * time.Millisecond)
		s, err = a.SessionStats(sid)
		if err != nil || s.CPU < 0 || s.CPU > 100 {
			t.Fatalf("second: %+v %v", s, err)
		}
		t.Logf("%.1f%% of %d cores, load %v, RAM %d/%d MB, disks %v", s.CPU, s.Cores, s.Load1, s.MemUsed>>20, s.MemTotal>>20, s.Disks)
	})
}
