package main

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"sync"
	"time"

	"termipug/internal/i18n"
	"termipug/internal/logs"
	"termipug/internal/model"
	"termipug/internal/sshkey"
	"termipug/internal/sshx"
	"termipug/internal/vault"
)

var errNoSession = i18n.Error("Phiên này đã đóng.")

// liveSession is one terminal tab. It survives reconnects; each connection
// attempt gets its own handler, so late callbacks of an old one are ignored.
type liveSession struct {
	app   *App
	id    string
	quick bool

	mu       sync.Mutex
	res      resolved
	cur      *attempt
	closed   bool
	saving   bool    // SaveQuickHost is running
	upload   *upload // nil when nothing is being uploaded
	download *upload // the same the other way
}

type pwAnswer struct {
	pw   string
	save bool
	ok   bool
}

// terminal is what runs in a tab: an SSH session or a local Linux.
type terminal interface {
	Write(p []byte) error
	Resize(cols, rows int) error
	Ack(n int)
	Latency() time.Duration
	Close()
}

type attempt struct {
	ls      *liveSession
	ctx     context.Context
	cancel  context.CancelFunc
	sess    terminal // nil until the connection starts
	rec     *logs.Recorder
	hostKey chan bool
	pw      chan pwAnswer
	pass    string // machine key passphrase the user typed
	cached  string // the one that was remembered
	files   fileAccess

	// guarded by ls.mu
	cols, rows int // until Dial; after that the Session knows the size
	auto       bool
	started    int64
	savePw     string // typed password to store once it has worked
	hasSave    bool
	trustErr   error // the user trusted the host key but it could not be saved
}

type hostKeyView struct {
	Addr           string `json:"addr"`
	Type           string `json:"type"`
	Fingerprint    string `json:"fingerprint"`
	OldFingerprint string `json:"oldFingerprint"`
	OldAddedAt     int64  `json:"oldAddedAt"`
}

type sessionState struct {
	SID       string       `json:"sid"`
	State     string       `json:"state"`
	Message   string       `json:"message"`
	HostKey   *hostKeyView `json:"hostKey,omitempty"`
	StartedAt int64        `json:"startedAt,omitempty"`
	CanSave   bool         `json:"canSave"`
	Retry     bool         `json:"retry,omitempty"` // lost to the network: trying again may help
}

type sessionData struct {
	SID string `json:"sid"`
	B64 string `json:"b64"`
}

type sessionLatency struct {
	SID string `json:"sid"`
	MS  int64  `json:"ms"`
}

// ---- called by the frontend ----

func (a *App) OpenSession(hostID string, cols, rows int) (string, error) {
	r, err := a.resolveHost(hostID)
	if err != nil {
		return "", err
	}
	return a.open(r, false, cols, rows)
}

// OpenQuick connects to "user@host:port". A saved host with the same address is
// used when there is one, so its password or key applies.
func (a *App) OpenQuick(target string, cols, rows int) (string, error) {
	user, addr, port, err := sshx.ParseTarget(target)
	if err != nil {
		return "", err
	}
	if user == "" {
		return "", errors.New(i18n.T("Hãy gõ cả user, ví dụ root@%s.", addr))
	}
	h := model.Host{Name: addr, Addr: addr, Port: port, User: user, Auth: model.AuthPassword}
	var savedID string
	err = a.store.View(func(d *model.Data) error {
		for _, s := range d.Hosts {
			if !s.Deleted && s.Addr == addr && s.Port == port && s.User == user {
				savedID = s.ID
			}
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if savedID != "" {
		return a.OpenSession(savedID, cols, rows)
	}
	return a.open(resolved{host: h}, true, cols, rows)
}

func (a *App) open(r resolved, quick bool, cols, rows int) (string, error) {
	ls := &liveSession{app: a, id: model.NewID(), quick: quick, res: r}
	a.mu.Lock()
	if !a.unlocked { // locked since the host was looked up
		a.mu.Unlock()
		return "", vault.ErrLocked
	}
	a.sessions[ls.id] = ls
	a.mu.Unlock()
	return ls.id, ls.connect(cols, rows, false)
}

func (a *App) session(sid string) (*liveSession, *attempt, error) {
	a.mu.Lock()
	ls := a.sessions[sid]
	a.mu.Unlock()
	if ls == nil {
		return nil, nil, errNoSession
	}
	ls.mu.Lock()
	defer ls.mu.Unlock()
	return ls, ls.cur, nil
}

func (a *App) Reconnect(sid string, cols, rows int) error { return a.reconnect(sid, cols, rows, false) }

// AutoReconnect is Reconnect without the user: after the network came back, say.
func (a *App) AutoReconnect(sid string) error { return a.reconnect(sid, 0, 0, true) }

func (a *App) reconnect(sid string, cols, rows int, auto bool) error {
	ls, _, err := a.session(sid)
	if err != nil {
		return err
	}
	ls.mu.Lock()
	quick, id := ls.quick, ls.res.host.ID
	ls.mu.Unlock()
	if !quick { // pick up edits made since the tab was opened
		r, err := a.resolveHost(id)
		if err != nil {
			return err
		}
		ls.mu.Lock()
		ls.res = r
		ls.mu.Unlock()
	}
	return ls.connect(cols, rows, auto)
}

func (a *App) SessionInput(sid, b64 string) error {
	_, at, err := a.session(sid)
	if err != nil {
		return err
	}
	p, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return err
	}
	if s := at.term(); s != nil {
		return s.Write(p)
	}
	return nil
}

func (a *App) SessionResize(sid string, cols, rows int) error {
	ls, at, err := a.session(sid)
	if err != nil {
		return err
	}
	ls.mu.Lock()
	s := at.sess
	at.cols, at.rows = cols, rows // for Dial, if it comes later
	ls.mu.Unlock()
	if s != nil {
		return s.Resize(cols, rows)
	}
	return nil
}

func (a *App) SessionAck(sid string, n int) {
	if _, at, err := a.session(sid); err == nil {
		if s := at.term(); s != nil {
			s.Ack(n)
		}
	}
}

func (a *App) CloseSession(sid string) error {
	a.mu.Lock()
	ls := a.sessions[sid]
	delete(a.sessions, sid)
	a.mu.Unlock()
	if ls != nil {
		ls.close()
	}
	return nil
}

func (a *App) AnswerHostKey(sid string, trust bool) error {
	_, at, err := a.session(sid)
	if err != nil {
		return err
	}
	select {
	case at.hostKey <- trust:
	default:
	}
	return nil
}

func (a *App) AnswerPassword(sid, password string, save, ok bool) error {
	_, at, err := a.session(sid)
	if err != nil {
		return err
	}
	select {
	case at.pw <- pwAnswer{password, save, ok}:
	default:
	}
	return nil
}

// SaveQuickHost keeps a host that was opened from the search box.
func (a *App) SaveQuickHost(sid, name string) (HostView, error) {
	ls, _, err := a.session(sid)
	if err != nil {
		return HostView{}, err
	}
	ls.mu.Lock()
	h, quick := ls.res.host, ls.quick && !ls.saving
	if quick {
		ls.saving = true // a double click must not make two hosts
	}
	ls.mu.Unlock()
	if !quick {
		return HostView{}, errors.New(i18n.T("Host này đã được lưu."))
	}
	defer func() {
		ls.mu.Lock()
		ls.saving = false
		ls.mu.Unlock()
	}()
	if name == "" {
		name = h.Name
	}
	v, err := a.SaveHost(HostInput{Name: name, Addr: h.Addr, Port: h.Port, User: h.User, Auth: model.AuthPassword, Password: &h.Password})
	if err != nil {
		return v, err
	}
	r, err := a.resolveHost(v.ID)
	if err != nil {
		return v, err
	}
	ls.mu.Lock()
	v.OS = ls.res.host.OS // may have been detected just now
	r.host.OS = v.OS
	ls.res, ls.quick = r, false
	ls.mu.Unlock()
	a.saveOS(v.ID, v.OS)
	a.keepTunnels(ls)
	return v, nil
}

// ---- connecting ----

// live says whether at is still the connection shown in the tab. The caller
// holds ls.mu.
func (ls *liveSession) live(at *attempt) bool { return ls.cur == at && !ls.closed }

// state reports a new state, unless at has been replaced. The lock is held
// while sending: a "closed" that arrives after the "connecting" of a newer
// attempt would close its tab. A closed session cannot be used again.
func (ls *liveSession) state(at *attempt, s sessionState) {
	ls.mu.Lock()
	defer ls.mu.Unlock()
	if ls.live(at) {
		s.SID = ls.id
		ls.closed = s.State == "closed"
		ls.app.emit("session:state", s)
	}
}

// connect starts a new attempt. auto marks one the app makes by itself after a
// lost connection: it is only logged once it succeeds.
func (ls *liveSession) connect(cols, rows int, auto bool) error {
	ctx, cancel := context.WithCancel(ls.app.ctx)
	at := &attempt{ls: ls, ctx: ctx, cancel: cancel, hostKey: make(chan bool, 1), pw: make(chan pwAnswer, 1), cols: cols, rows: rows, auto: auto}
	ls.mu.Lock()
	if ls.closed {
		ls.mu.Unlock()
		cancel()
		return errNoSession
	}
	old := ls.cur
	if old != nil && (cols <= 0 || rows <= 0) { // the terminal is not drawn yet
		at.cols, at.rows = old.cols, old.rows
	}
	ls.cur = at
	ls.mu.Unlock()
	if old != nil {
		old.stop()
	}
	go at.run()
	return nil
}

func (at *attempt) beginLog(r resolved) {
	a := at.ls.app
	a.mu.Lock()
	l := a.log
	a.mu.Unlock()
	if l == nil {
		return
	}
	target := "WSL"
	if !strings.HasPrefix(r.host.ID, wslPrefix) {
		target = r.host.User + "@" + hostPort(r.host)
	}
	if rec, err := l.Begin(r.host.Name, r.host.ID, target, a.settings().LogOutput); err == nil {
		at.rec = rec
	}
}

func (ls *liveSession) close() {
	ls.mu.Lock()
	ls.closed = true
	at := ls.cur
	ls.mu.Unlock()
	if at != nil {
		at.stop()
	}
	ls.app.endTunnels(ls)
}

func (at *attempt) term() terminal {
	if at == nil {
		return nil
	}
	at.ls.mu.Lock()
	defer at.ls.mu.Unlock()
	return at.sess
}

func (at *attempt) stop() {
	at.cancel()
	if s := at.term(); s != nil {
		s.Close()
	}
}

func (at *attempt) run() {
	ls, a := at.ls, at.ls.app
	ls.mu.Lock()
	r, quick := ls.res, ls.quick
	ls.mu.Unlock()
	if quick { // not looked up by resolveHost
		_ = a.store.View(func(d *model.Data) error { r.known = trustedKeys(d, hostPort(r.host)); return nil })
	}
	if !at.auto {
		at.beginLog(r)
	}
	ls.state(at, sessionState{State: "connecting"})
	if name, ok := strings.CutPrefix(r.host.ID, wslPrefix); ok {
		at.startWSL(name)
		return
	}

	pass := a.cachedPassphrase()
	if r.host.Auth == model.AuthMachine && pass == "" {
		if info, err := sshkey.Machine(); err == nil && info.Exists && info.Encrypted {
			ans, ok := at.askPassword(at.ctx, i18n.T("Key của máy này có mật khẩu. Hãy nhập để dùng key."), false)
			if !ok {
				at.Closed(nil)
				return
			}
			pass, at.pass = ans.pw, ans.pw
			ls.state(at, sessionState{State: "connecting"})
		}
	} else if r.host.Auth == model.AuthMachine {
		at.cached = pass
	}
	t, err := a.target(r, pass)
	if err != nil {
		at.Closed(err)
		return
	}
	t.DetectOS = !r.host.OSManual && (!r.readOnly || r.host.OS == "")
	ls.mu.Lock()
	if !ls.live(at) {
		ls.mu.Unlock()
		at.Closed(nil)
		return
	}
	at.sess = sshx.Dial(at.ctx, t, at.cols, at.rows, at)
	ls.mu.Unlock()
}

func (a *App) cachedPassphrase() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.machPass
}

func (a *App) target(r resolved, machinePass string) (sshx.Target, error) {
	t := sshx.Target{Addr: r.host.Addr, Port: r.host.Port, User: r.host.User, Legacy: r.host.LegacyAlgos, Known: r.known}
	switch r.host.Auth {
	case model.AuthMachine:
		pem, err := sshkey.LoadMachinePrivate()
		if err != nil {
			return t, err
		}
		t.Creds = sshx.Credentials{PrivateKey: pem, Passphrase: machinePass}
	case model.AuthVault:
		t.Creds = sshx.Credentials{PrivateKey: []byte(r.key.Private), Passphrase: r.key.Passphrase}
	default:
		t.Creds = sshx.Credentials{Password: r.host.Password}
	}
	return t, nil
}

// ---- sshx.Handler ----

func (at *attempt) HostKey(ctx context.Context, p sshx.HostKeyPrompt) bool {
	v := &hostKeyView{Addr: p.Addr, Type: p.Type, Fingerprint: p.Fingerprint}
	st := "hostkey"
	if p.Changed {
		st = "hostkey-changed"
		if len(p.Old) > 0 {
			v.OldFingerprint, v.OldAddedAt = p.Old[0].Fingerprint, p.Old[0].AddedAt
		}
	}
	select { // a double click on an earlier question must not trust this key
	case <-at.hostKey:
	default:
	}
	at.ls.state(at, sessionState{State: st, HostKey: v})
	select {
	case trust := <-at.hostKey:
		if !trust {
			return false
		}
	case <-ctx.Done():
		return false
	}
	if err := at.ls.app.trustHostKey(p); err != nil {
		at.ls.mu.Lock()
		at.trustErr = err
		at.ls.mu.Unlock()
		return false
	}
	at.ls.state(at, sessionState{State: "connecting"})
	return true
}

func (at *attempt) askPassword(ctx context.Context, reason string, canSave bool) (pwAnswer, bool) {
	select { // drop an answer left over from a double click
	case <-at.pw:
	default:
	}
	at.ls.state(at, sessionState{State: "password", Message: reason, CanSave: canSave})
	select {
	case ans := <-at.pw:
		return ans, ans.ok
	case <-ctx.Done():
		return pwAnswer{}, false
	}
}

func (at *attempt) Password(ctx context.Context, reason string) (string, bool) {
	ls := at.ls
	// Extra questions from the server, such as a 2FA code, are not the password.
	isPassword := !sshx.IsQuestion(ctx)
	ls.mu.Lock()
	canSave := isPassword && !ls.quick && !ls.res.readOnly
	ls.mu.Unlock()
	ans, ok := at.askPassword(ctx, reason, canSave)
	if !ok {
		return "", false
	}
	ls.mu.Lock()
	if isPassword {
		at.savePw, at.hasSave = ans.pw, canSave && ans.save
	}
	if isPassword && ls.quick && ls.live(at) { // so that SaveQuickHost and Reconnect have it
		ls.res.host.Password = ans.pw
	}
	ls.mu.Unlock()
	ls.state(at, sessionState{State: "connecting"})
	return ans.pw, true
}

func (at *attempt) Opened() {
	ls, a := at.ls, at.ls.app
	ls.mu.Lock()
	at.started = time.Now().UnixMilli()
	started, r, quick, pw, save := at.started, ls.res, ls.quick, at.savePw, at.hasSave
	at.hasSave, at.savePw = false, ""
	live := ls.live(at)
	ls.mu.Unlock()
	if !live {
		return
	}
	if at.auto {
		at.beginLog(r)
	}
	ls.state(at, sessionState{State: "open", StartedAt: started})
	a.mu.Lock()
	if at.pass != "" && a.unlocked { // it worked: do not ask again until the app is locked
		a.machPass = at.pass
	}
	a.mu.Unlock()
	if !quick {
		a.markUsed(r.host.ID)
	}
	if save {
		_ = a.store.Update(func(d *model.Data) error {
			if h := find(d.Hosts, r.host.ID); h != nil {
				before := *h
				h.Password, h.Auth, h.KeyID = pw, model.AuthPassword, ""
				a.changed(d, h, before)
			}
			return nil
		})
	}
	go at.latency()
}

func (at *attempt) latency() {
	wait := 2 * time.Second
	for {
		select {
		case <-at.ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = 30 * time.Second
		if s := at.term(); s != nil {
			if d := s.Latency(); d > 0 {
				at.ls.app.emit("session:latency", sessionLatency{at.ls.id, d.Milliseconds()})
			}
		}
	}
}

func (at *attempt) Output(p []byte) {
	if at.rec != nil {
		_, _ = at.rec.Write(p)
	}
	at.ls.mu.Lock()
	live := at.ls.live(at)
	at.ls.mu.Unlock()
	if live {
		at.ls.app.emit("session:data", sessionData{at.ls.id, base64.StdEncoding.EncodeToString(p)})
	}
}

func (at *attempt) OS(id string) {
	ls := at.ls
	ls.mu.Lock()
	if !ls.live(at) { // the host may have another address by now
		ls.mu.Unlock()
		return
	}
	ls.res.host.OS = id
	hostID, quick := ls.res.host.ID, ls.quick
	ls.mu.Unlock()
	if !quick {
		ls.app.saveOS(hostID, id)
	}
}

func (a *App) saveOS(hostID, os string) {
	if os == "" {
		return
	}
	if inID, id, ok := receivedID(hostID); ok { // added by somebody who could not know
		_ = a.store.Update(func(d *model.Data) error {
			in := find(d.Inboxes, inID)
			if !a.canEditInbox(in) {
				return nil
			}
			if h := find(in.Payload.Hosts, id); h != nil && h.OS == "" {
				h.OS, h.UpdatedAt = os, h.UpdatedAt+1
				in.Touch()
			}
			return nil
		})
		return
	}
	same := false
	_ = a.store.View(func(d *model.Data) error {
		h := find(d.Hosts, hostID)
		same = h == nil || h.OSManual || h.OS == os
		return nil
	})
	if same {
		return
	}
	_ = a.store.Update(func(d *model.Data) error {
		if h := find(d.Hosts, hostID); h != nil && !h.OSManual {
			keepConn(h)
			h.OS = os
			h.Touch()
		}
		return nil
	})
}

func (at *attempt) Closed(err error) {
	ls, a := at.ls, at.ls.app
	ls.mu.Lock()
	started := at.started
	if at.trustErr != nil && err != nil {
		err = errors.New(i18n.T("Không lưu được fingerprint nên chưa kết nối. %v", at.trustErr))
	}
	ls.mu.Unlock()
	if started == 0 && at.cached != "" && errors.Is(err, sshx.ErrAuth) {
		a.recheckPassphrase(at.cached)
	}
	st := sessionState{State: "closed", StartedAt: started}
	result, ok := i18n.T("Xong"), true
	switch {
	case errors.Is(err, sshx.ErrHostKeyRejected):
		result, ok = i18n.T("Không tin fingerprint của VPS"), false
	case err != nil && at.ctx.Err() == nil:
		st.State, st.Message = "lost", err.Error()
		st.Retry = errors.Is(err, sshx.ErrTimeout) || errors.Is(err, sshx.ErrRefused) || errors.Is(err, sshx.ErrUnreachable)
		result, ok = err.Error(), false
	case started == 0:
		result, ok = i18n.T("Đã hủy"), false
	}
	if at.rec != nil {
		_ = at.rec.End(ok, result)
	}
	ls.state(at, st)
	at.cancel()
	if st.State == "closed" { // the tab is gone, so is what it needed to log in
		a.mu.Lock()
		ls.mu.Lock()
		if ls.closed && a.sessions[ls.id] == ls {
			delete(a.sessions, ls.id)
		}
		ls.mu.Unlock()
		a.mu.Unlock()
		a.endTunnels(ls)
	}
}

// recheckPassphrase forgets a remembered passphrase that no longer opens the
// key of this computer, which was replaced meanwhile. Otherwise every later try
// would fail the same way without asking.
func (a *App) recheckPassphrase(pass string) {
	pem, err := sshkey.LoadMachinePrivate()
	if err != nil {
		return
	}
	if _, err := sshkey.Inspect(pem, pass); err == nil {
		return
	}
	a.mu.Lock()
	if a.machPass == pass {
		a.machPass = ""
	}
	a.mu.Unlock()
}
