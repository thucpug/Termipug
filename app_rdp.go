package main

import (
	"errors"

	"termipug/internal/i18n"
	"termipug/internal/logs"
	"termipug/internal/model"
	"termipug/internal/rdp"
)

// A host with this OS is opened with Remote Desktop, every other one with SSH.
// It is the OS and not a field of its own because version 1.0.0 drops fields it
// does not know when it writes the vault or a shared group.
const osWindows = "windows"

const rdpPort = 3389

func isRDP(h model.Host) bool { return h.OS == osWindows }

// asRDP fills in what is fixed for a Windows host.
func (in *HostInput) asRDP() error {
	if in.Auth != model.AuthPassword {
		return errors.New(i18n.T("Remote Desktop chỉ đăng nhập bằng mật khẩu."))
	}
	if in.Port == 0 {
		in.Port = rdpPort
	}
	in.OSManual, in.KeyID, in.LegacyAlgos = true, "", false
	return nil
}

type rdpWindow interface {
	Wait()
	Focus()
}

type openRDP struct {
	rdpWindow
	target rdp.Target
}

func startRDP(t rdp.Target) (rdpWindow, error) {
	w, err := rdp.Open(t)
	if err != nil {
		return nil, err // not w: a nil *Window is not a nil rdpWindow
	}
	return w, nil
}

// OpenRDP opens the Remote Desktop window of a host, or brings forward the one
// that is open: a second login would end the first.
func (a *App) OpenRDP(hostID string) error {
	r, err := a.resolveHost(hostID)
	if err != nil {
		return err
	}
	if !isRDP(r.host) {
		return errors.New(i18n.T("Host này kết nối bằng SSH, không phải Remote Desktop."))
	}
	t := rdp.Target{Addr: r.host.Addr, Port: r.host.Port, User: r.host.User, Password: r.host.Password}
	a.rdpMu.Lock()
	defer a.rdpMu.Unlock()
	if o := a.rdpOpen[hostID]; o != nil && o.target == t { // after a change of the host the old one is of no use
		o.Focus()
		return nil
	}
	w, err := a.startRDP(t)
	if err != nil {
		return errors.New(i18n.T("Không mở được Remote Desktop của Windows: %v", err))
	}
	o := &openRDP{w, t}
	a.rdpOpen[hostID] = o
	a.markUsed(hostID)
	var rec *logs.Recorder
	a.mu.Lock()
	l := a.log
	a.mu.Unlock()
	if l != nil {
		rec, _ = l.Begin(r.host.Name, hostID, r.host.User+"@"+hostPort(r.host), false)
	}
	go func() {
		w.Wait()
		a.rdpMu.Lock()
		if a.rdpOpen[hostID] == o {
			delete(a.rdpOpen, hostID)
		}
		a.rdpMu.Unlock()
		if rec != nil {
			_ = rec.End(true, i18n.T("Đã đóng cửa sổ Remote Desktop"))
		}
	}()
	return nil
}
