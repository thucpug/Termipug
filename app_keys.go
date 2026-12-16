package main

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"termipug/internal/i18n"
	"termipug/internal/logs"
	"termipug/internal/model"
	"termipug/internal/sshkey"
	"termipug/internal/sshx"
)

type MachineKey struct {
	Exists    bool   `json:"exists"`
	Path      string `json:"path"`
	Type      string `json:"type"`
	Comment   string `json:"comment"`
	Public    string `json:"public"`
	SHA256    string `json:"sha256"`
	MD5       string `json:"md5"`
	Encrypted bool   `json:"encrypted"`
	CreatedAt int64  `json:"createdAt"`
}

type KeyView struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Type        string `json:"type"`
	Public      string `json:"public"`
	Fingerprint string `json:"fingerprint"`
	UsedBy      int    `json:"usedBy"`
}

type KnownHostView struct {
	ID          string `json:"id"`
	Addr        string `json:"addr"`
	HostName    string `json:"hostName"`
	Type        string `json:"type"`
	Fingerprint string `json:"fingerprint"`
	AddedAt     int64  `json:"addedAt"`
}

func machineView(i sshkey.Info, err error) (MachineKey, error) {
	return MachineKey{Exists: i.Exists, Path: i.Path, Type: i.Type, Comment: i.Comment, Public: i.Public,
		SHA256: i.SHA256, MD5: strings.TrimPrefix(i.MD5, "MD5:"), Encrypted: i.Encrypted, CreatedAt: i.CreatedAt}, err
}

func (a *App) MachineKey() (MachineKey, error) { return machineView(sshkey.Machine()) }

func (a *App) CreateMachineKey(comment, passphrase string) (MachineKey, error) {
	v, err := machineView(sshkey.CreateMachine(strings.TrimSpace(comment), passphrase))
	if err == nil {
		a.event(logs.Kind("vault"), i18n.T("Tạo SSH key cho máy này"), v.SHA256, true)
	}
	return v, err
}

func (a *App) Keys() ([]KeyView, error) {
	out := []KeyView{}
	err := a.store.View(func(d *model.Data) error {
		for _, k := range d.Keys {
			if !k.Deleted {
				out = append(out, keyView(d, k))
			}
		}
		return nil
	})
	return out, err
}

func keyView(d *model.Data, k model.Key) KeyView {
	v := KeyView{ID: k.ID, Name: k.Name, Type: k.Type, Public: k.Public, Fingerprint: k.Fingerprint}
	for _, h := range d.Hosts {
		if !h.Deleted && h.Auth == model.AuthVault && h.KeyID == k.ID {
			v.UsedBy++
		}
	}
	return v
}

func (a *App) addKey(pem []byte, name, passphrase string) (KeyView, error) {
	k, err := sshkey.Inspect(pem, passphrase)
	if err != nil {
		return KeyView{}, err
	}
	if k.Name = strings.TrimSpace(name); k.Name == "" {
		k.Name = "Key " + k.Type
	}
	k.ID = model.NewID()
	if m, err := sshkey.Machine(); err == nil && m.SHA256 == k.Fingerprint {
		k.Personal = true
	}
	k.Touch()
	var v KeyView
	err = a.store.Update(func(d *model.Data) error {
		for _, old := range d.Keys {
			if !old.Deleted && old.Fingerprint == k.Fingerprint {
				return errors.New(i18n.T("Key này đã có trong vault với tên %s.", old.Name))
			}
		}
		d.Keys = append(d.Keys, k)
		v = keyView(d, k)
		return nil
	})
	return v, err
}

// markPersonalKey flags the key of this computer if it is in the vault without
// the flag, as it can be when it was imported on another computer.
func (a *App) markPersonalKey() {
	unmarked := false
	_ = a.store.View(func(d *model.Data) error {
		for _, k := range d.Keys {
			unmarked = unmarked || !k.Deleted && !k.Personal
		}
		return nil
	})
	if !unmarked {
		return
	}
	m, err := sshkey.Machine()
	if err != nil || m.SHA256 == "" {
		return
	}
	_ = a.store.Update(func(d *model.Data) error {
		for i := range d.Keys {
			if k := &d.Keys[i]; !k.Deleted && !k.Personal && k.Fingerprint == m.SHA256 {
				k.Personal = true
				k.Touch()
			}
		}
		return nil
	})
}

func (a *App) SaveMachineKeyToVault(passphrase string) (KeyView, error) {
	pem, err := sshkey.LoadMachinePrivate()
	if err != nil {
		return KeyView{}, err
	}
	name := i18n.T("Key máy này")
	if host, err := os.Hostname(); err == nil {
		name = i18n.T("Key máy %s", host)
	}
	return a.addKey(pem, name, passphrase)
}

func (a *App) ImportKey(name, passphrase string) (KeyView, error) {
	path, err := a.ask.open(i18n.T("Chọn file private key"))
	if err != nil || path == "" {
		return KeyView{}, err
	}
	st, err := os.Stat(path)
	if err != nil {
		return KeyView{}, errors.New(i18n.T("Không đọc được file key."))
	}
	if st.Size() > 64<<10 {
		return KeyView{}, errors.New(i18n.T("File này quá lớn, không phải private key."))
	}
	pem, err := os.ReadFile(path)
	if err != nil {
		return KeyView{}, errors.New(i18n.T("Không đọc được file key."))
	}
	return a.addKey(pem, name, passphrase)
}

func (a *App) DeleteKey(id string) error {
	return a.store.Update(func(d *model.Data) error {
		k := find(d.Keys, id)
		if k == nil {
			return nil
		}
		if keyView(d, *k).UsedBy > 0 {
			return errors.New(i18n.T("Key này đang được dùng. Hãy đổi cách đăng nhập của các host đó trước."))
		}
		k.Deleted = true
		k.Touch()
		return nil
	})
}

// InstallKey appends a public key to authorized_keys on the host.
func (a *App) InstallKey(hostID, keyID string) error {
	r, err := a.resolveHost(hostID)
	if err != nil {
		return err
	}
	if len(r.known) == 0 {
		return errors.New(i18n.T("Hãy mở %s một lần để xác nhận fingerprint, rồi cài key.", r.host.Name))
	}
	var public string
	if keyID == "machine" {
		info, err := sshkey.Machine()
		if err != nil {
			return err
		}
		if !info.Exists {
			return errors.New(i18n.T("Máy này chưa có SSH key."))
		}
		public = info.Public
	} else {
		err = a.store.View(func(d *model.Data) error {
			k := find(d.Keys, keyID)
			if k == nil {
				return errors.New(i18n.T("Key này không còn trong vault."))
			}
			public = k.Public
			return nil
		})
		if err != nil {
			return err
		}
	}
	pass := a.cachedPassphrase()
	if r.host.Auth == model.AuthMachine && pass == "" {
		if info, err := sshkey.Machine(); err == nil && info.Encrypted { // nothing here can ask for it
			return errors.New(i18n.T("Key của máy này có mật khẩu. Hãy mở %s một lần để nhập mật khẩu đó, rồi cài key.", r.host.Name))
		}
	}
	t, err := a.target(r, pass)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(a.ctx, 40*time.Second)
	defer cancel()
	cmd, stdin := sshkey.InstallCommand(public)
	_, err = sshx.Run(ctx, t, silent{}, cmd, stdin)
	res := i18n.T("Đã cài key")
	if err != nil {
		res = err.Error()
	}
	a.event(logs.Kind("session"), i18n.T("Cài key lên %s", r.host.Name), res, err == nil)
	return err
}

// silent answers no to every question: used where nobody can be asked.
type silent struct{}

func (silent) HostKey(context.Context, sshx.HostKeyPrompt) bool { return false }
func (silent) Password(context.Context, string) (string, bool)  { return "", false }
func (silent) Opened()                                          {}
func (silent) Output([]byte)                                    {}
func (silent) OS(string)                                        {}
func (silent) Closed(error)                                     {}

func (a *App) KnownHosts() ([]KnownHostView, error) {
	out := []KnownHostView{}
	err := a.store.View(func(d *model.Data) error {
		names := map[string]string{}
		for _, h := range d.Hosts {
			if !h.Deleted {
				names[hostPort(h)] = h.Name
			}
		}
		for _, k := range d.KnownHosts {
			if !k.Deleted {
				out = append(out, KnownHostView{ID: k.ID, Addr: k.Addr, HostName: names[k.Addr], Type: k.Type,
					Fingerprint: k.Fingerprint, AddedAt: k.AddedAt})
			}
		}
		return nil
	})
	return out, err
}

func (a *App) DeleteKnownHost(id string) error {
	return a.store.Update(func(d *model.Data) error {
		if k := find(d.KnownHosts, id); k != nil {
			k.Deleted = true
			k.Touch()
		}
		return nil
	})
}

// trustHostKey stores an accepted host key. A changed key replaces all the
// older ones of that address.
func (a *App) trustHostKey(p sshx.HostKeyPrompt) error {
	return a.store.Update(func(d *model.Data) error {
		n := model.KnownHost{Meta: model.Meta{ID: p.Addr + " " + p.Type}, Addr: p.Addr, Type: p.Type, Key: p.Key,
			Fingerprint: p.Fingerprint, AddedAt: time.Now().UnixMilli()}
		n.Touch()
		done := false
		for i := range d.KnownHosts {
			k := &d.KnownHosts[i]
			switch {
			case k.ID == n.ID:
				*k, done = n, true
			case p.Changed && k.Addr == p.Addr && !k.Deleted:
				k.Deleted = true
				k.Touch()
			}
		}
		if !done {
			d.KnownHosts = append(d.KnownHosts, n)
		}
		return nil
	})
}
