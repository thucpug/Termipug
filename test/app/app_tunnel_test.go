package main

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"termipug/internal/model"
	"termipug/internal/sshx"
)

// forward does what sshd does for a tunnel.
func forward(nc ssh.NewChannel) {
	var p struct {
		Host  string
		Port  uint32
		From  string
		FPort uint32
	}
	_ = ssh.Unmarshal(nc.ExtraData(), &p)
	c, err := net.Dial("tcp", net.JoinHostPort(p.Host, fmt.Sprint(p.Port)))
	if err != nil {
		_ = nc.Reject(ssh.ConnectionFailed, "Connection refused")
		return
	}
	ch, reqs, err := nc.Accept()
	if err != nil {
		c.Close()
		return
	}
	go ssh.DiscardRequests(reqs)
	done := make(chan struct{})
	go func() { _, _ = io.Copy(c, ch); _ = c.(*net.TCPConn).CloseWrite(); close(done) }()
	_, _ = io.Copy(ch, c)
	_ = ch.CloseWrite()
	<-done
	ch.Close()
	c.Close()
}

func (s *sshServer) setDirect(fn func(ssh.NewChannel)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.direct = fn
}

// service listens inside the "VPS" and runs fn for every connection.
func service(t *testing.T, fn func(c *net.TCPConn)) (port int) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { defer c.Close(); fn(c.(*net.TCPConn)) }()
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port
}

func echo(c *net.TCPConn) { _, _ = io.Copy(c, c) }

func freePort(t *testing.T) int {
	t.Helper()
	for p := 23310; p < 23900; p++ { // below the ports Windows hands out
		if ln, err := listenLocal(p); err == nil {
			ln.Close()
			return p
		}
	}
	t.Fatal("no free port")
	return 0
}

func tunnelApp(t *testing.T) (a *App, r *recorder, srv *sshServer, sid string) {
	t.Helper()
	a, r, srv = openVault(t)
	srv.setDirect(forward)
	sid, _ = connected(t, a, r, addHost(t, a, srv, testPass))
	return a, r, srv, sid
}

func started(t *testing.T, a *App, sid string, port int) TunnelView {
	t.Helper()
	v, err := a.SaveTunnel(sid, TunnelInput{LocalPort: freePort(t), Port: port})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.StartTunnel(sid, v.ID); err != nil {
		t.Fatal(err)
	}
	return v
}

func dialLocal(t *testing.T, port int) *net.TCPConn {
	t.Helper()
	c, err := net.Dial("tcp", fmt.Sprint("127.0.0.1:", port))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	return c.(*net.TCPConn)
}

// works sends something through the port and wants it back.
func works(t *testing.T, port int) {
	t.Helper()
	c := dialLocal(t, port)
	defer c.Close()
	_, _ = c.Write([]byte("ping"))
	_ = c.CloseWrite()
	if got, err := io.ReadAll(c); err != nil || string(got) != "ping" {
		t.Fatalf("through port %d: %q %v", port, got, err)
	}
}

// cut waits until c is closed from the other side.
func cut(t *testing.T, c net.Conn) {
	t.Helper()
	var ne net.Error
	if _, err := io.Copy(io.Discard, c); errors.As(err, &ne) && ne.Timeout() {
		t.Error("the connection is still open")
	}
}

// closed tells that nothing listens on the port any more.
func portClosed(t *testing.T, port int) {
	t.Helper()
	eventually(t, "the port is closed", func() bool {
		ln, err := listenLocal(port)
		if err != nil {
			return false
		}
		ln.Close()
		return true
	})
}

func one(t *testing.T, a *App, sid string) TunnelView {
	t.Helper()
	l, err := a.Tunnels(sid)
	if err != nil || len(l) != 1 {
		t.Fatalf("%+v %v", l, err)
	}
	return l[0]
}

func TestTunnel(t *testing.T) {
	a, r, srv, sid := tunnelApp(t)
	v := started(t, a, sid, service(t, echo))
	if v.Host != "127.0.0.1" || v.Running || v.ID == "" {
		t.Errorf("%+v", v)
	}
	if v = one(t, a, sid); !v.Running {
		t.Errorf("%+v", v)
	}
	if err := a.StartTunnel(sid, v.ID); err != nil { // a double click
		t.Error(err)
	}
	works(t, v.LocalPort)

	var wg sync.WaitGroup
	for range 60 {
		c := dialLocal(t, v.LocalPort)
		data := make([]byte, 300<<10)
		_, _ = rand.Read(data)
		wg.Go(func() { _, _ = c.Write(data); _ = c.CloseWrite() })
		wg.Go(func() {
			if got, err := io.ReadAll(c); err != nil || !bytes.Equal(got, data) {
				t.Errorf("%d bytes came back, %v", len(got), err)
			}
		})
	}
	wg.Wait()

	// Only this computer can connect.
	addrs, _ := net.InterfaceAddrs()
	for _, ad := range addrs {
		ip, _, _ := net.ParseCIDR(ad.String())
		if ip.To4() == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
			continue
		}
		if c, err := net.DialTimeout("tcp", net.JoinHostPort(ip.String(), fmt.Sprint(v.LocalPort)), 300*time.Millisecond); err == nil {
			c.Close()
			t.Errorf("reachable at %s", ip)
		}
	}

	// The connection to the VPS drops: the port stays, but leads nowhere.
	c := dialLocal(t, v.LocalPort)
	_, _ = c.Write([]byte("x"))
	_, _ = io.ReadFull(c, make([]byte, 1))
	srv.drop()
	_, n := r.waitState(t, 0, "lost")
	cut(t, c)
	cut(t, dialLocal(t, v.LocalPort))
	if v := one(t, a, sid); !v.Running {
		t.Errorf("%+v", v)
	}
	if err := a.Reconnect(sid, 80, 24); err != nil {
		t.Fatal(err)
	}
	r.waitState(t, n, "open")
	works(t, v.LocalPort)

	c = dialLocal(t, v.LocalPort)
	if err := a.StopTunnel(sid, v.ID); err != nil {
		t.Fatal(err)
	}
	cut(t, c)
	portClosed(t, v.LocalPort)
	if err := a.StartTunnel(sid, v.ID); err != nil {
		t.Fatal(err)
	}
	works(t, v.LocalPort)

	r.mu.Lock()
	defer r.mu.Unlock()
	var got []bool
	for _, s := range r.tuns {
		if s.SID != sid || s.ID != v.ID || s.LocalPort != v.LocalPort || s.Message != "" {
			t.Errorf("%+v", s)
		}
		got = append(got, s.Running)
	}
	if fmt.Sprint(got) != "[true false true]" {
		t.Errorf("events: %v", got)
	}
}

// One side is done while data still flows the other way.
func TestTunnelHalfClosed(t *testing.T) {
	a, _, _, sid := tunnelApp(t)
	const size = 5 << 20
	down := started(t, a, sid, service(t, func(c *net.TCPConn) {
		_, _ = io.Copy(io.Discard, c) // the program has sent all it had
		_, _ = c.Write(make([]byte, size))
	}))
	c := dialLocal(t, down.LocalPort)
	_ = c.CloseWrite()
	if n, err := io.Copy(io.Discard, c); n != size || err != nil {
		t.Errorf("down: %d %v", n, err)
	}

	arrived := make(chan int64, 1)
	up := started(t, a, sid, service(t, func(c *net.TCPConn) {
		_ = c.CloseWrite()
		if n, _ := io.Copy(io.Discard, c); n > 0 { // not the try at the start
			arrived <- n
		}
	}))
	c = dialLocal(t, up.LocalPort)
	cut(t, c) // the service has nothing to say
	if n, err := c.Write(make([]byte, size)); n != size || err != nil {
		t.Errorf("up: %d %v", n, err)
	}
	c.Close()
	select {
	case n := <-arrived:
		if n != size {
			t.Errorf("up: %d arrived", n)
		}
	case <-time.After(10 * time.Second):
		t.Error("the service waits forever")
	}
}

func TestTunnelSaysWhatIsWrong(t *testing.T) {
	a, _, srv, sid := tunnelApp(t)
	dead := service(t, echo)
	v := started(t, a, sid, dead)
	works(t, v.LocalPort)

	says := func(want error) {
		t.Helper()
		eventually(t, "the problem is shown", func() bool {
			v := one(t, a, sid)
			return v.Running && (want == nil && v.Message == "" || want != nil && v.Message == want.Error())
		})
	}
	srv.setDirect(func(nc ssh.NewChannel) { _ = nc.Reject(ssh.ConnectionFailed, "x") })
	cut(t, dialLocal(t, v.LocalPort))
	says(sshx.ErrNoService)
	srv.setDirect(nil)
	cut(t, dialLocal(t, v.LocalPort))
	says(sshx.ErrForwardDenied)
	srv.setDirect(forward)
	works(t, v.LocalPort)
	says(nil)

	// Right after the start, before any program connects.
	_ = a.StopTunnel(sid, v.ID)
	srv.setDirect(nil)
	if err := a.StartTunnel(sid, v.ID); err != nil {
		t.Fatal(err)
	}
	says(sshx.ErrForwardDenied)
}

func TestTunnelPortInUse(t *testing.T) {
	a, _, _, sid := tunnelApp(t)
	// Windows would allow 127.0.0.1 next to the last two.
	for addr, network := range map[string]string{"127.0.0.1": "tcp4", "0.0.0.0": "tcp4", "[::]": "tcp"} {
		p := freePort(t)
		ln, err := net.Listen(network, fmt.Sprint(addr, ":", p))
		if err != nil {
			t.Fatal(err)
		}
		v, err := a.SaveTunnel(sid, TunnelInput{LocalPort: p, Host: "db.internal", Port: 3306})
		if err != nil {
			t.Fatal(err)
		}
		err = a.StartTunnel(sid, v.ID)
		if err == nil || !strings.Contains(err.Error(), fmt.Sprint(p)) || !strings.Contains(err.Error(), fmt.Sprint(p+1)) {
			t.Errorf("%s: %v", addr, err)
		}
		if one(t, a, sid).Running {
			t.Error("shown as running")
		}
		ln.Close()
		if err := a.DeleteTunnel(sid, v.ID); err != nil {
			t.Fatal(err)
		}
	}
}

func TestTunnelInTwoTabs(t *testing.T) {
	a, r, _, sid := tunnelApp(t)
	v := started(t, a, sid, service(t, echo))
	l, _ := a.List()
	r.mu.Lock()
	n := len(r.states)
	r.mu.Unlock()
	other, err := a.OpenSession(l.Hosts[0].ID, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	r.waitState(t, n, "open")
	if got := one(t, a, other); got.ID != v.ID || got.Running {
		t.Errorf("%+v", got)
	}
	if err := a.StartTunnel(other, v.ID); err == nil || !strings.Contains(err.Error(), "tab khác") {
		t.Errorf("%v", err)
	}
	_ = a.StopTunnel(other, v.ID) // not its own
	works(t, v.LocalPort)

	// An edit in one tab reaches the tunnel that runs in the other.
	in := TunnelInput{ID: v.ID, LocalPort: freePort(t), Port: v.Port}
	if _, err := a.SaveTunnel(other, in); err != nil {
		t.Fatal(err)
	}
	portClosed(t, v.LocalPort)
	works(t, in.LocalPort)

	_ = a.CloseSession(sid)
	portClosed(t, in.LocalPort)
	if err := a.StartTunnel(other, v.ID); err != nil {
		t.Fatal(err)
	}
	works(t, in.LocalPort)
}

func TestTunnelEdit(t *testing.T) {
	a, _, _, sid := tunnelApp(t)
	v := started(t, a, sid, service(t, echo))
	old := dialLocal(t, v.LocalPort)

	in := TunnelInput{ID: v.ID, LocalPort: v.LocalPort, Host: "127.0.0.1", Port: service(t, func(c *net.TCPConn) { _, _ = c.Write([]byte("moi")) })}
	if got, err := a.SaveTunnel(sid, in); err != nil || !got.Running || got.Port != in.Port {
		t.Fatalf("%+v %v", got, err)
	}
	cut(t, old) // it led to the old place
	if got, _ := io.ReadAll(dialLocal(t, v.LocalPort)); string(got) != "moi" {
		t.Errorf("%q", got)
	}

	// A port that is taken changes nothing.
	busy := in
	busy.LocalPort = service(t, echo)
	if _, err := a.SaveTunnel(sid, busy); err == nil {
		t.Error("moved to a port in use")
	}
	if got := one(t, a, sid); got.LocalPort != v.LocalPort || !got.Running {
		t.Errorf("%+v", got)
	}

	for _, bad := range []TunnelInput{{LocalPort: 0, Port: 1}, {LocalPort: 70000, Port: 1}, {LocalPort: 9, Port: 0}, {LocalPort: 9, Port: 1, Host: "127.0.0.1:3306"},
		{LocalPort: 9, Port: 1, Host: "a b"}, {LocalPort: 9, Port: 1, Host: "http://x"}, {ID: "da-xoa", LocalPort: 9, Port: 1}, {LocalPort: v.LocalPort, Port: 1}} {
		if _, err := a.SaveTunnel(sid, bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	if got, err := a.SaveTunnel(sid, TunnelInput{LocalPort: 9, Port: 1, Host: " [::1] "}); err != nil || got.Host != "::1" {
		t.Errorf("%+v %v", got, err)
	} else {
		_ = a.DeleteTunnel(sid, got.ID)
	}

	if err := a.DeleteTunnel(sid, v.ID); err != nil {
		t.Fatal(err)
	}
	portClosed(t, v.LocalPort)
	if l, _ := a.Tunnels(sid); len(l) != 0 {
		t.Errorf("%+v", l)
	}
	if err := a.StartTunnel(sid, v.ID); err == nil {
		t.Error("started a deleted tunnel")
	}
}

// Nothing is left behind, whichever way the session ends.
func TestTunnelEndsWithTheSession(t *testing.T) {
	for name, end := range map[string]func(a *App, sid string){
		"tab closed": func(a *App, sid string) { _ = a.CloseSession(sid) },
		"locked":     func(a *App, _ string) { _ = a.Lock() },
		"shell exit": func(a *App, sid string) { _, at, _ := a.session(sid); at.Closed(nil); at.stop() },
	} {
		t.Run(name, func(t *testing.T) {
			a, _, _, sid := tunnelApp(t)
			before := runtime.NumGoroutine()
			v := started(t, a, sid, service(t, echo))
			var list []net.Conn
			for range 10 {
				c := dialLocal(t, v.LocalPort)
				_, _ = c.Write([]byte("x"))
				_, _ = io.ReadFull(c, make([]byte, 1))
				list = append(list, c)
			}
			end(a, sid)
			for _, c := range list {
				cut(t, c)
				c.Close()
			}
			portClosed(t, v.LocalPort)
			eventually(t, "no goroutine left", func() bool { return runtime.NumGoroutine() <= before+1 }) // the service of this test
			if err := a.StartTunnel(sid, v.ID); !errors.Is(err, errNoSession) {
				t.Errorf("%v", err)
			}
			if _, err := a.SaveTunnel(sid, TunnelInput{LocalPort: 9, Port: 1}); !errors.Is(err, errNoSession) {
				t.Errorf("%v", err)
			}
		})
	}
}

func TestTunnelNeedsAConnection(t *testing.T) {
	a, r, srv, sid := tunnelApp(t)
	v, err := a.SaveTunnel(sid, TunnelInput{LocalPort: freePort(t), Port: 3306})
	if err != nil {
		t.Fatal(err)
	}
	srv.drop()
	r.waitState(t, 0, "lost")
	if err := a.StartTunnel(sid, v.ID); err == nil {
		t.Error("started without a connection")
	}
}

func TestTunnelsAreKeptOnThisComputer(t *testing.T) {
	a, r, srv, sid := tunnelApp(t)
	l, _ := a.List()
	v, err := a.SaveTunnel(sid, TunnelInput{LocalPort: 13306, Host: "db.bi-mat.internal", Port: 3306})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(a.tunnelsFile())
	if err != nil || bytes.Contains(raw, []byte("bi-mat")) {
		t.Fatalf("%q %v", raw, err)
	}
	_ = a.store.View(func(d *model.Data) error {
		if s := fmt.Sprintf("%+v", *d); strings.Contains(s, "bi-mat") {
			t.Error("in the vault, which is synced")
		}
		return nil
	})

	again := func() string {
		t.Helper()
		_ = a.Lock()
		if err := a.Unlock(testMaster, false, false); err != nil {
			t.Fatal(err)
		}
		r.mu.Lock()
		n := len(r.states)
		r.mu.Unlock()
		sid, err := a.OpenSession(l.Hosts[0].ID, 80, 24)
		if err != nil {
			t.Fatal(err)
		}
		r.waitState(t, n, "open")
		return sid
	}
	sid = again()
	if got := one(t, a, sid); got != v {
		t.Errorf("%+v, want %+v", got, v)
	}

	// The host is deleted while its tab is open: the tunnel goes on for now.
	port := service(t, echo)
	srv.setDirect(forward)
	in := TunnelInput{ID: v.ID, LocalPort: freePort(t), Port: port}
	if _, err := a.SaveTunnel(sid, in); err != nil {
		t.Fatal(err)
	}
	if err := a.DeleteHost(l.Hosts[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := a.StartTunnel(sid, v.ID); err != nil {
		t.Fatal(err)
	}
	works(t, in.LocalPort)
	_ = a.Lock()
	if err := a.Unlock(testMaster, false, false); err != nil {
		t.Fatal(err)
	}
	if len(a.tunnels.hosts) != 0 {
		t.Errorf("kept for a deleted host: %+v", a.tunnels.hosts)
	}
}

// A quick connection has tunnels too, until its tab is closed or it is saved.
func TestTunnelOfAQuickConnection(t *testing.T) {
	a, r, srv := openVault(t)
	srv.setDirect(forward)
	sid, err := a.OpenQuick("root@"+hostPort(model.Host{Addr: srv.addr, Port: srv.port}), 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	_, n := r.waitState(t, 0, "hostkey")
	_ = a.AnswerHostKey(sid, true)
	_, n = r.waitState(t, n, "password")
	_ = a.AnswerPassword(sid, testPass, false, true)
	r.waitState(t, n, "open")
	v := started(t, a, sid, service(t, echo))
	works(t, v.LocalPort)
	if _, err := os.Stat(a.tunnelsFile()); !os.IsNotExist(err) {
		t.Errorf("written to disk: %v", err)
	}
	h, err := a.SaveQuickHost(sid, "Nhanh")
	if err != nil {
		t.Fatal(err)
	}
	works(t, v.LocalPort)
	if got := one(t, a, sid); !got.Running || len(a.tunnels.hosts[h.ID]) != 1 {
		t.Errorf("%+v, saved %+v", got, a.tunnels.hosts)
	}
}
