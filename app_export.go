package main

import (
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/ssh"

	"termipug/internal/i18n"
	"termipug/internal/logs"
	"termipug/internal/model"
	"termipug/internal/sshkey"
	"termipug/internal/vault"
)

// Chosen hosts can go to another computer as a file with a password of its own.
// There they become ordinary hosts: unlike a shared group, nothing keeps the two
// computers in step afterwards.

const bundleExt = ".tpvps"

type ExportInput struct {
	IDs      []string `json:"ids"`
	Password string   `json:"password"`
	Logins   bool     `json:"logins"` // with passwords and keys
	Notes    bool     `json:"notes"`  // with notes and renewal dates
}

// ExportHosts asks where to save the file and returns its name, which is empty
// when the user cancelled the dialog.
func (a *App) ExportHosts(in ExportInput) (string, error) {
	var b vault.Bundle
	err := a.store.View(func(d *model.Data) error {
		b = bundleOf(d, in)
		return nil
	})
	if err != nil {
		return "", err
	}
	if len(b.Hosts) == 0 {
		return "", errors.New(i18n.T("Hãy tích ít nhất một VPS để xuất."))
	}
	raw, err := vault.SealBundle(b, in.Password)
	if err != nil {
		return "", err
	}
	path, err := a.ask.save(i18n.T("Xuất VPS ra file"), "termipug-vps-"+time.Now().Format("20060102")+bundleExt)
	if err != nil || path == "" {
		return "", err
	}
	if err := writeFile(path, raw); err != nil {
		return "", errors.New(i18n.T("Không ghi được file trên máy này: %v", err))
	}
	a.event(logs.Kind("vault"), i18n.T("Xuất %d VPS ra file", len(b.Hosts)), filepath.Base(path), true)
	return filepath.Base(path), nil
}

// bundleOf copies the user's own hosts with what belongs to them. A personal key
// stays here, as it does when a group is shared: the host then asks for a
// password on the other computer.
func bundleOf(d *model.Data, in ExportInput) vault.Bundle {
	b := vault.Bundle{Hosts: []model.Host{}, Groups: []model.Group{}, Keys: []model.Key{}, KnownHosts: []model.KnownHost{}}
	for _, h := range d.Hosts {
		if h.Deleted || !slices.Contains(in.IDs, h.ID) {
			continue
		}
		c := model.Host{Meta: h.Meta, Name: h.Name, Addr: h.Addr, Port: h.Port, User: h.User, Auth: model.AuthPassword,
			OS: h.OS, OSManual: h.OSManual, LegacyAlgos: h.LegacyAlgos}
		c.SetGroups(h.Groups())
		if in.Logins {
			c.Password = h.Password
			if h.Auth == model.AuthVault && !usesPersonalKey(d, h) {
				c.Auth, c.KeyID = model.AuthVault, h.KeyID
				if find(b.Keys, h.KeyID) == nil {
					b.Keys = append(b.Keys, *find(d.Keys, h.KeyID))
				}
			}
		}
		if in.Notes {
			c.Note, c.ExpiresAt = h.Note, h.ExpiresAt
		}
		for _, id := range h.Groups() {
			if g := find(d.Groups, id); g != nil && find(b.Groups, id) == nil {
				b.Groups = append(b.Groups, *g)
			}
		}
		for _, k := range trustedKeys(d, hostPort(h)) {
			if !slices.ContainsFunc(b.KnownHosts, func(o model.KnownHost) bool { return o.ID == k.ID }) {
				b.KnownHosts = append(b.KnownHosts, k)
			}
		}
		b.Hosts = append(b.Hosts, c)
	}
	return b
}

// PickImport asks for a file made by ExportHosts and keeps it for ImportHosts.
// It returns the name, empty when the user cancelled the dialog.
func (a *App) PickImport() (string, error) {
	path, err := a.ask.open(i18n.T("Chọn file VPS xuất từ Termipug"))
	if err != nil || path == "" {
		return "", err
	}
	raw, err := readSmall(path)
	if err != nil {
		return "", err
	}
	if err := vault.CheckBundle(raw); err != nil {
		return "", err
	}
	a.mu.Lock()
	a.importing = raw
	a.mu.Unlock()
	return filepath.Base(path), nil
}

func readSmall(path string) ([]byte, error) {
	bad := errors.New(i18n.T("Không đọc được file này."))
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() > 32<<20 {
		return nil, bad
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, bad
	}
	return raw, nil
}

type ImportResult struct {
	Added   int `json:"added"`
	Known   int `json:"known"`   // already in the list, left as they are
	Skipped int `json:"skipped"` // not usable
}

// ImportHosts adds the hosts of the file chosen last to the user's own.
func (a *App) ImportHosts(password string) (ImportResult, error) {
	a.mu.Lock()
	raw := a.importing
	a.mu.Unlock()
	if raw == nil {
		return ImportResult{}, errors.New(i18n.T("Bạn chưa chọn file nào."))
	}
	b, err := vault.OpenBundle(raw, password)
	if err != nil {
		return ImportResult{}, err
	}
	var res ImportResult
	err = a.store.Update(func(d *model.Data) error {
		res = takeBundle(d, b)
		return nil
	})
	if err != nil {
		return ImportResult{}, err
	}
	a.mu.Lock()
	a.importing = nil
	a.mu.Unlock()
	a.event(logs.Kind("vault"), i18n.T("Nhập VPS từ file"), i18n.T("Thêm %d VPS, %d đã có sẵn", res.Added, res.Known), true)
	return res, nil
}

// takeBundle adds what is new in b. Ids of the file are not used: the same file
// may be imported twice, or come from this very list.
func takeBundle(d *model.Data, b vault.Bundle) (res ImportResult) {
	keys := map[string]string{} // ids in the file to ids here
	keyFor := func(id string) string {
		if here, ok := keys[id]; ok {
			return here
		}
		keys[id] = ""
		k := find(b.Keys, id)
		if k == nil {
			return ""
		}
		c, err := sshkey.Inspect([]byte(k.Private), k.Passphrase) // what it says about itself is not trusted
		if err != nil {
			return ""
		}
		for _, o := range d.Keys {
			if !o.Deleted && o.Fingerprint == c.Fingerprint {
				keys[id] = o.ID
				return o.ID
			}
		}
		c.ID, c.Name = model.NewID(), clip(k.Name, 100)
		if c.Name == "" {
			c.Name = "Key " + c.Type
		}
		c.Touch()
		d.Keys = append(d.Keys, c)
		keys[id] = c.ID
		return c.ID
	}
	groupFor := func(id string) string {
		g := find(b.Groups, id)
		if g == nil {
			return ""
		}
		name := clip(g.Name, 100)
		if name == "" {
			return ""
		}
		for _, o := range d.Groups {
			if !o.Deleted && strings.EqualFold(o.Name, name) {
				return o.ID
			}
		}
		n := model.Group{Meta: model.Meta{ID: model.NewID()}, Name: name}
		n.Touch()
		d.Groups = append(d.Groups, n)
		return n.ID
	}

	trusted := map[string]bool{}
	for _, h := range b.Hosts {
		if h.Deleted || checkHost(h) != nil || len(h.Addr) > 255 || len(h.User) > 255 || len(h.Password) > 4096 || len(h.Note) > 64<<10 ||
			!utf8.ValidString(h.Name+h.Addr+h.User+h.Password+h.Note+h.OS) || len(d.Hosts) >= maxSharedHosts {
			res.Skipped++
			continue
		}
		if slices.ContainsFunc(d.Hosts, func(o model.Host) bool {
			return !o.Deleted && strings.EqualFold(o.Addr, h.Addr) && o.Port == h.Port && o.User == h.User
		}) {
			res.Known++
			continue
		}
		n := model.Host{Meta: model.Meta{ID: model.NewID()}, Name: clip(h.Name, 200), Addr: h.Addr, Port: h.Port, User: h.User,
			Auth: model.AuthPassword, Password: h.Password, OS: clip(h.OS, 40), OSManual: h.OSManual, Note: h.Note, LegacyAlgos: h.LegacyAlgos}
		if n.Name == "" {
			n.Name = n.Addr
		}
		if h.Auth == model.AuthVault && !isRDP(h) {
			if id := keyFor(h.KeyID); id != "" {
				n.Auth, n.KeyID, n.Password = model.AuthVault, id, ""
			}
		}
		if _, err := time.Parse(time.DateOnly, h.ExpiresAt); err == nil {
			n.ExpiresAt = h.ExpiresAt
		}
		var groups []string
		for _, id := range h.Groups() {
			groups = append(groups, groupFor(id))
		}
		n.SetGroups(groups)
		n.Touch()
		d.Hosts = append(d.Hosts, n)
		trusted[hostPort(n)] = true
		res.Added++
	}

	// Who is trusted here already is not replaced by what the file says.
	for addr := range trusted {
		if len(trustedKeys(d, addr)) > 0 {
			delete(trusted, addr)
		}
	}
	for _, k := range b.KnownHosts {
		if trusted[k.Addr] && !k.Deleted && k.ID == k.Addr+" "+k.Type && len(k.Key) <= 16<<10 {
			raw, err := base64.StdEncoding.DecodeString(k.Key)
			if err != nil {
				continue
			}
			pub, err := ssh.ParsePublicKey(raw)
			if err != nil || pub.Type() != k.Type {
				continue
			}
			k.Fingerprint = ssh.FingerprintSHA256(pub) // not what the file says
			d.KnownHosts = slices.DeleteFunc(d.KnownHosts, func(o model.KnownHost) bool { return o.ID == k.ID })
			k.Touch()
			d.KnownHosts = append(d.KnownHosts, k)
		}
	}
	return res
}

// clip makes a name from a file fit to show: one line of at most max characters.
func clip(s string, max int) string {
	return strings.TrimSpace(oneLine(strings.ToValidUTF8(s, ""), max))
}
