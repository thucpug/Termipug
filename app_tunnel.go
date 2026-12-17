package main

import (
	"context"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net"
	"net/netip"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"termipug/internal/i18n"
	"termipug/internal/model"
	"termipug/internal/sshx"
)

// A tunnel is a port of this computer that leads to a service inside the VPS,
// such as a database that only listens on 127.0.0.1 there. It runs over the
// connection of a tab until the tab is closed; while that connection is lost
// the port stays, and works again once the tab has reconnected.
//
// The list is kept per host on this computer, encrypted like the command
// history: which ports are free differs from one computer to the next.

const (
	tunnelHost    = "127.0.0.1"      // never an address others can reach
	tunnelTimeout = 20 * time.Second // for the VPS to reach the service
)

var errTunnelOffline = i18n.Error("VPS chưa kết nối. Đợi kết nối xong rồi bật tunnel.")

type TunnelInput struct {
	ID        string `json:"id"` // empty for a new one
	LocalPort int    `json:"localPort"`
	Host      string `json:"host"` // as the VPS sees it; empty for the VPS itself
	Port      int    `json:"port"`
}

type TunnelView struct {
	ID        string `json:"id"`
	LocalPort int    `json:"localPort"`
	Host      string `json:"host"`
	Port      int    `json:"port"`
	Running   bool   `json:"running"` // in this tab
	Message   string `json:"message"` // why it does not get through, empty when it does
}

type tunnelState struct {
	SID string `json:"sid"`
	TunnelView
}

// tunnelConfig is what is saved.
type tunnelConfig struct {
	ID        string `json:"id"`
	LocalPort int    `json:"localPort"`
	Host      string `json:"host"`
	Port      int    `json:"port"`
}

// tunnels has the tunnels of every tab.
type tunnels struct {
	mu    sync.Mutex // may be held when taking the one of a liveSession, not the other way round
	key   []byte
	hosts map[string][]tunnelConfig // by host id
	quick map[string][]tunnelConfig // by session id, of connections that are not saved
	open  map[string]*tunnel        // by tunnel id
}

func newTunnels() *tunnels {
	return &tunnels{hosts: map[string][]tunnelConfig{}, quick: map[string][]tunnelConfig{}, open: map[string]*tunnel{}}
}

// tunnel is a running one. ls does not change, the rest is guarded by tunnels.mu.
type tunnel struct {
	ls     *liveSession
	cfg    tunnelConfig
	ln     net.Listener
	ctx    context.Context // of the connections made with cfg
	cancel context.CancelFunc
	err    error // of the last connection
}

// ---- called by the frontend ----

func (a *App) Tunnels(sid string) ([]TunnelView, error) {
	ls, _, err := a.session(sid)
	if err != nil {
		return nil, err
	}
	m := a.tunnels
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []TunnelView{}
	for _, c := range m.list(ls) {
		out = append(out, m.view(ls, c))
	}
	return out, nil
}

// SaveTunnel adds a tunnel or changes one. One that is running goes on with the
// new addresses; the connections made so far are closed.
func (a *App) SaveTunnel(sid string, in TunnelInput) (TunnelView, error) {
	c, err := in.check()
	if err != nil {
		return TunnelView{}, err
	}
	ls, _, err := a.session(sid)
	if err != nil {
		return TunnelView{}, err
	}
	m := a.tunnels
	m.mu.Lock()
	defer m.mu.Unlock()
	if ls.ended() {
		return TunnelView{}, errNoSession
	}
	list := slices.Clone(m.list(ls))
	if c.ID == "" {
		c.ID = model.NewID()
		list = append(list, c)
	} else if i := slices.IndexFunc(list, func(o tunnelConfig) bool { return o.ID == c.ID }); i >= 0 {
		list[i] = c
	} else {
		return TunnelView{}, errNoTunnel
	}
	for _, o := range list {
		if o.ID != c.ID && o.LocalPort == c.LocalPort {
			return TunnelView{}, errors.New(i18n.T("VPS này đã có tunnel dùng cổng %d. Hãy chọn cổng khác.", c.LocalPort))
		}
	}

	t := m.open[c.ID]
	if t == nil || t.cfg == c {
		err := m.save(ls, list, a.tunnelsFile())
		return m.view(ls, c), err
	}
	ln := t.ln
	if c.LocalPort != t.cfg.LocalPort {
		if ln, err = m.listen(c.LocalPort); err != nil {
			return TunnelView{}, err
		}
	}
	if err := m.save(ls, list, a.tunnelsFile()); err != nil {
		if ln != t.ln {
			ln.Close()
		}
		return TunnelView{}, err
	}
	t.cancel()
	if ln != t.ln {
		t.ln.Close()
		t.ln = ln
		go a.accept(t, ln)
	}
	a.begin(t, c)
	return m.view(ls, c), nil
}

func (a *App) DeleteTunnel(sid, id string) error {
	ls, _, err := a.session(sid)
	if err != nil {
		return err
	}
	m := a.tunnels
	m.mu.Lock()
	defer m.mu.Unlock()
	if ls.ended() {
		return errNoSession
	}
	list := slices.DeleteFunc(slices.Clone(m.list(ls)), func(c tunnelConfig) bool { return c.ID == id })
	if err := m.save(ls, list, a.tunnelsFile()); err != nil {
		return err
	}
	if t := m.open[id]; t != nil {
		a.stop(t)
	}
	return nil
}

// StartTunnel opens the port. Whether the service behind it answers is tried
// right after; tunnel:state tells when it does not.
func (a *App) StartTunnel(sid, id string) error {
	ls, _, _, err := a.connectedSession(sid)
	if errors.Is(err, errNotConnected) {
		return errTunnelOffline
	}
	if err != nil {
		return err
	}
	m := a.tunnels
	m.mu.Lock()
	defer m.mu.Unlock()
	if ls.ended() {
		return errNoSession
	}
	list := m.list(ls)
	i := slices.IndexFunc(list, func(c tunnelConfig) bool { return c.ID == id })
	if i < 0 {
		return errNoTunnel
	}
	if t := m.open[id]; t != nil {
		if t.ls == ls {
			return nil
		}
		return errors.New(i18n.T("Tunnel này đang chạy ở tab khác của VPS này nên dùng được ngay, không cần bật lại."))
	}
	ln, err := m.listen(list[i].LocalPort)
	if err != nil {
		return err
	}
	t := &tunnel{ls: ls, ln: ln}
	m.open[id] = t
	go a.accept(t, ln)
	a.begin(t, list[i])
	return nil
}

func (a *App) StopTunnel(sid, id string) error {
	m := a.tunnels
	m.mu.Lock()
	defer m.mu.Unlock()
	if t := m.open[id]; t != nil && t.ls.id == sid {
		a.stop(t)
	}
	return nil
}

// ---- running ----

// begin makes t lead to the target of c and tries that. The caller holds tunnels.mu.
func (a *App) begin(t *tunnel, c tunnelConfig) {
	t.cfg, t.err = c, nil
	t.ctx, t.cancel = context.WithCancel(a.ctx)
	a.tunnelChanged(t)
	go func(ctx context.Context) {
		if c, err := a.dialTunnel(ctx, t); err == nil {
			c.Close()
		}
	}(t.ctx)
}

// stop closes the port and everything that goes through it. The caller holds tunnels.mu.
func (a *App) stop(t *tunnel) {
	t.close()
	delete(a.tunnels.open, t.cfg.ID)
	a.tunnelChanged(t)
}

func (t *tunnel) close() {
	t.ln.Close()
	t.cancel()
}

// tunnelChanged tells the tab of t. The caller holds tunnels.mu, so the events
// come in the order of what happened.
func (a *App) tunnelChanged(t *tunnel) {
	a.emit("tunnel:state", tunnelState{t.ls.id, a.tunnels.view(t.ls, t.cfg)})
}

func (a *App) accept(t *tunnel, ln net.Listener) {
	for {
		c, err := ln.Accept()
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil { // such as too many connections
			time.Sleep(100 * time.Millisecond)
			continue
		}
		go a.carry(t, c.(*net.TCPConn))
	}
}

// carry connects c to the service and copies both ways. Each way ends on its
// own: a program may stop sending and still wait for the answer.
func (a *App) carry(t *tunnel, c *net.TCPConn) {
	defer c.Close()
	a.tunnels.mu.Lock()
	ctx := t.ctx
	a.tunnels.mu.Unlock()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	_, at, _, err := a.connectedSession(t.ls.id)
	if err != nil {
		return
	}
	defer context.AfterFunc(at.ctx, cancel)()
	context.AfterFunc(ctx, func() { c.Close() })
	remote, err := a.dialTunnel(ctx, t)
	if err != nil {
		return
	}
	context.AfterFunc(ctx, func() { remote.Close() })

	sent := make(chan struct{})
	go func() {
		defer close(sent)
		if remote.Send(ctx, c) != nil { // the program is gone
			cancel()
			return
		}
		_ = remote.CloseWrite()
	}()
	if _, err := io.Copy(c, remote); err == nil && c.CloseWrite() == nil {
		<-sent
	}
}

// dialTunnel connects to the service of t and remembers whether that worked.
// ctx comes from t.ctx.
func (a *App) dialTunnel(ctx context.Context, t *tunnel) (*sshx.Conn, error) {
	_, _, sess, err := a.connectedSession(t.ls.id)
	if err != nil {
		return nil, err
	}
	m := a.tunnels
	m.mu.Lock()
	addr := net.JoinHostPort(t.cfg.Host, strconv.Itoa(t.cfg.Port))
	m.mu.Unlock()
	dialing, cancel := context.WithTimeout(ctx, tunnelTimeout)
	defer cancel()
	c, err := sess.DialTCP(dialing, addr)
	m.mu.Lock()
	defer m.mu.Unlock()
	if ctx.Err() != nil { // stopped or changed meanwhile
		if err == nil {
			c.Close()
		}
		return nil, ctx.Err()
	}
	if err != t.err && !errors.Is(err, sshx.ErrUnreachable) {
		t.err = err
		a.tunnelChanged(t)
	}
	return c, err
}

// endTunnels closes the tunnels of a session that has ended for good. One that
// is only disconnected keeps them.
func (a *App) endTunnels(ls *liveSession) {
	m := a.tunnels
	m.mu.Lock()
	defer m.mu.Unlock()
	if !ls.ended() {
		return
	}
	for id, t := range m.open {
		if t.ls == ls {
			t.close()
			delete(m.open, id)
		}
	}
	delete(m.quick, ls.id)
}

func (ls *liveSession) ended() bool {
	ls.mu.Lock()
	defer ls.mu.Unlock()
	return ls.closed
}

// ---- ports of this computer ----

// listen opens a local port. The error says who has it, or which one to take instead.
func (m *tunnels) listen(port int) (net.Listener, error) {
	for _, t := range m.open {
		if t.cfg.LocalPort == port {
			t.ls.mu.Lock()
			name := t.ls.res.host.Name
			t.ls.mu.Unlock()
			return nil, errors.New(i18n.T("Cổng %d đang được tunnel của %s dùng. Tắt tunnel đó hoặc chọn cổng khác.", port, name))
		}
	}
	ln, err := listenLocal(port)
	if err == nil {
		return ln, nil
	}
	for p := port + 1; p <= min(port+200, 65535); p++ {
		if ln, err := listenLocal(p); err == nil {
			ln.Close()
			return nil, errors.New(i18n.T("Cổng %d trên máy này đang bận. Hãy sửa tunnel sang cổng khác, ví dụ %d.", port, p))
		}
	}
	return nil, errors.New(i18n.T("Cổng %d trên máy này đang bận. Hãy sửa tunnel sang cổng khác.", port))
}

// listenLocal fails when any program of this computer uses the port. Windows
// itself would allow 127.0.0.1 next to a program on all addresses, say a local
// MySQL, and what is meant for that one would go to the VPS.
func listenLocal(port int) (net.Listener, error) {
	for family, addr := range map[int]syscall.Sockaddr{
		syscall.AF_INET:  &syscall.SockaddrInet4{Port: port},
		syscall.AF_INET6: &syscall.SockaddrInet6{Port: port},
	} {
		s, err := syscall.Socket(family, syscall.SOCK_STREAM, syscall.IPPROTO_TCP)
		if err != nil {
			continue // no IPv6 here
		}
		if family == syscall.AF_INET6 { // where programs listen for IPv4 and IPv6 in one
			_ = syscall.SetsockoptInt(s, syscall.IPPROTO_IPV6, syscall.IPV6_V6ONLY, 0)
		}
		err = syscall.Bind(s, addr) // only to see: it never listens
		_ = syscall.Closesocket(s)
		if err != nil {
			return nil, err
		}
	}
	return net.Listen("tcp4", net.JoinHostPort(tunnelHost, strconv.Itoa(port)))
}

// ---- the list ----

var errNoTunnel = i18n.Error("Tunnel này không còn nữa, có thể đã bị xóa ở tab khác.")

func (in TunnelInput) check() (tunnelConfig, error) {
	h := strings.TrimSpace(in.Host)
	if strings.HasPrefix(h, "[") && strings.HasSuffix(h, "]") {
		h = h[1 : len(h)-1]
	}
	if h == "" {
		h = tunnelHost
	}
	_, ipErr := netip.ParseAddr(h)
	bad := func(r rune) bool {
		return unicode.IsSpace(r) || !unicode.IsPrint(r) || strings.ContainsRune(`/\@[]`, r)
	}
	switch {
	case in.LocalPort < 1 || in.LocalPort > 65535:
		return tunnelConfig{}, errors.New(i18n.T("Cổng trên máy này phải là số từ 1 đến 65535."))
	case in.Port < 1 || in.Port > 65535:
		return tunnelConfig{}, errors.New(i18n.T("Cổng trên VPS phải là số từ 1 đến 65535."))
	case len(h) > 255 || !utf8.ValidString(h) || strings.ContainsFunc(h, bad) || strings.Contains(h, ":") && ipErr != nil:
		return tunnelConfig{}, errors.New(i18n.T("Địa chỉ trên VPS không đúng. Chỉ nhập IP hoặc tên, ví dụ 127.0.0.1."))
	}
	return tunnelConfig{in.ID, in.LocalPort, h, in.Port}, nil
}

func (m *tunnels) list(ls *liveSession) []tunnelConfig {
	if list, ok := m.quick[ls.id]; ok {
		return list
	}
	ls.mu.Lock()
	defer ls.mu.Unlock()
	return m.hosts[ls.res.host.ID] // nothing for a quick connection, which has no id
}

func (m *tunnels) view(ls *liveSession, c tunnelConfig) TunnelView {
	v := TunnelView{ID: c.ID, LocalPort: c.LocalPort, Host: c.Host, Port: c.Port}
	if t := m.open[c.ID]; t != nil && t.ls == ls {
		v.Running = true
		if t.err != nil {
			v.Message = t.err.Error()
		}
	}
	return v
}

// save replaces the list of a session, on disk first when its host is saved.
func (m *tunnels) save(ls *liveSession, list []tunnelConfig, path string) error {
	ls.mu.Lock()
	quick, id := ls.quick, ls.res.host.ID
	ls.mu.Unlock()
	if quick {
		m.quick[ls.id] = list
		return nil
	}
	hosts := maps.Clone(m.hosts)
	if hosts[id] = list; len(list) == 0 {
		delete(hosts, id)
	}
	if m.key == nil {
		return errors.New(i18n.T("Không mở được thư mục dữ liệu trên máy này nên chưa lưu được tunnel."))
	}
	plain, err := json.Marshal(hosts)
	if err == nil {
		err = writeSealed(path, m.key, tunnelsAAD, plain)
	}
	if err != nil {
		return errors.New(i18n.T("Không lưu được tunnel trên máy này: %v", err))
	}
	m.hosts = hosts
	delete(m.quick, ls.id)
	return nil
}

// keepTunnels saves the ones of a quick connection whose host has been saved.
// If that fails they stay with the tab until the next change.
func (a *App) keepTunnels(ls *liveSession) {
	m := a.tunnels
	m.mu.Lock()
	defer m.mu.Unlock()
	if list := m.quick[ls.id]; len(list) > 0 {
		_ = m.save(ls, list, a.tunnelsFile())
	}
}

var tunnelsAAD = []byte("termipug/tunnels/v1")

func (a *App) tunnelsFile() string { return filepath.Join(a.localDir, "tunnels.dat") }

// loadTunnels runs when the vault opens. Hosts deleted since then are dropped,
// and a file that cannot be read gives no tunnels.
func (a *App) loadTunnels(logsKey []byte) {
	key, err := hkdf.Key(sha256.New, logsKey, nil, "termipug/tunnels-key/v1", 32)
	if err != nil {
		return
	}
	hosts := map[string][]tunnelConfig{}
	if plain, err := readSealed(a.tunnelsFile(), key, tunnelsAAD); err == nil {
		_ = json.Unmarshal(plain, &hosts)
	}
	if l, err := a.List(); err == nil {
		maps.DeleteFunc(hosts, func(id string, _ []tunnelConfig) bool {
			return !slices.ContainsFunc(l.Hosts, func(h HostView) bool { return h.ID == id })
		})
	}
	a.tunnels.mu.Lock()
	a.tunnels.key, a.tunnels.hosts = key, hosts
	a.tunnels.mu.Unlock()
}

// closeTunnels forgets the list. The sessions have ended already.
func (a *App) closeTunnels() {
	m := a.tunnels
	m.mu.Lock()
	defer m.mu.Unlock()
	clear(m.key)
	m.key, m.hosts = nil, map[string][]tunnelConfig{}
}
