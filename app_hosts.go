package main

import (
	"errors"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"termipug/internal/i18n"
	"termipug/internal/model"
)

const inboxPrefix = "inbox:"

var errReadOnly = i18n.Error("Host này do người khác chia sẻ nên chỉ xem và kết nối được.")

type HostView struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Addr        string         `json:"addr"`
	Port        int            `json:"port"`
	User        string         `json:"user"`
	GroupIDs    []string       `json:"groupIds"`
	Auth        model.AuthKind `json:"auth"`
	KeyID       string         `json:"keyId"`
	OS          string         `json:"os"`
	OSManual    bool           `json:"osManual"`
	Note        string         `json:"note"`
	LegacyAlgos bool           `json:"legacyAlgos"`
	ExpiresAt   string         `json:"expiresAt"`
	LastUsed    int64          `json:"lastUsed"`
	HasPassword bool           `json:"hasPassword"`
	ReadOnly    bool           `json:"readOnly"`
	SharedBy    string         `json:"sharedBy"`

	CanEdit         bool   `json:"canEdit"`
	CanDelete       bool   `json:"canDelete"`
	EditedBy        string `json:"editedBy"` // somebody else who changed it last
	EditedAt        int64  `json:"editedAt"`
	HasPrevPassword bool   `json:"hasPrevPassword"`
}

type HostInput struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Addr        string         `json:"addr"`
	Port        int            `json:"port"`
	User        string         `json:"user"`
	GroupIDs    []string       `json:"groupIds"`
	Auth        model.AuthKind `json:"auth"`
	KeyID       string         `json:"keyId"`
	Password    *string        `json:"password"` // nil keeps the saved one
	OS          string         `json:"os"`
	OSManual    bool           `json:"osManual"`
	Note        string         `json:"note"`
	LegacyAlgos bool           `json:"legacyAlgos"`
	ExpiresAt   string         `json:"expiresAt"` // "2006-01-02" or empty
}

type GroupView struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Count      int      `json:"count"`
	Shared     bool     `json:"shared"`
	Recipients []string `json:"recipients"`
	ReadOnly   bool     `json:"readOnly"`
	SharedBy   string   `json:"sharedBy"`
	CanAdd     bool     `json:"canAdd"`
	Unshared   int      `json:"unshared"` // hosts in it that its recipients do not see
}

type HostList struct {
	Groups []GroupView `json:"groups"`
	Hosts  []HostView  `json:"hosts"`
}

func (a *App) List() (HostList, error) {
	out := HostList{Groups: []GroupView{}, Hosts: []HostView{}}
	err := a.store.View(func(d *model.Data) error {
		count := map[string]int{}
		for _, h := range d.Hosts {
			if !h.Deleted {
				for _, id := range h.Groups() {
					count[id]++
				}
				out.Hosts = append(out.Hosts, a.hostView(h))
			}
		}
		for _, g := range d.Groups {
			if g.Deleted {
				continue
			}
			v := GroupView{ID: g.ID, Name: g.Name, Count: count[g.ID], Recipients: []string{}, CanAdd: true}
			if s := find(d.Shares, g.ID); s != nil {
				v.Shared = len(s.Recipients) > 0
				for _, r := range s.Recipients {
					v.Recipients = append(v.Recipients, r.Email)
				}
				if v.Shared {
					for _, h := range d.Hosts {
						if _, picked := pickedAt(s, h.ID); !h.Deleted && h.InGroup(g.ID) && !picked {
							v.Unshared++
						}
					}
				}
			}
			out.Groups = append(out.Groups, v)
		}
		for _, in := range d.Inboxes {
			if in.Deleted {
				continue
			}
			gid := inboxPrefix + in.ID
			canEdit, n := a.canEditInbox(&in), 0
			for _, h := range in.Payload.Hosts {
				if !h.Deleted {
					n++
					out.Hosts = append(out.Hosts, a.receivedView(gid, in.Payload.Owner, canEdit, h))
				}
			}
			out.Groups = append(out.Groups, GroupView{ID: gid, Name: in.Payload.GroupName, Count: n,
				Recipients: []string{}, ReadOnly: true, SharedBy: in.Payload.Owner, CanAdd: canEdit})
		}
		return nil
	})
	byName := func(x, y string) int { return strings.Compare(strings.ToLower(x), strings.ToLower(y)) }
	place := map[string]int{}
	for i, id := range strings.Split(a.settings().GroupOrder, ",") {
		place[id] = i + 1
	}
	slices.SortStableFunc(out.Groups, func(x, y GroupView) int {
		px, py := place[x.ID], place[y.ID]
		switch {
		case px > 0 && py > 0:
			return px - py
		case px > 0:
			return -1
		case py > 0:
			return 1
		}
		return byName(x.Name, y.Name)
	})
	slices.SortStableFunc(out.Hosts, func(x, y HostView) int { return byName(x.Name, y.Name) })
	return out, err
}

func (a *App) hostView(h model.Host) HostView {
	a.mu.Lock()
	used := a.lastUsed[h.ID]
	a.mu.Unlock()
	by, at := h.EditedBy, h.EditedAt
	if by == "" || strings.EqualFold(by, a.me()) {
		by, at = "", 0
	}
	return HostView{CanEdit: true, CanDelete: true, EditedBy: by, EditedAt: at, HasPrevPassword: h.PrevPassword != "", ID: h.ID, Name: h.Name, Addr: h.Addr, Port: h.Port, User: h.User, GroupIDs: append([]string{}, h.Groups()...), Auth: h.Auth,
		KeyID: h.KeyID, OS: h.OS, OSManual: h.OSManual, Note: h.Note, LegacyAlgos: h.LegacyAlgos, LastUsed: used,
		ExpiresAt: h.ExpiresAt, HasPassword: h.Password != ""}
}

// find returns the live record with the given id, or nil.
func find[T any, P interface {
	*T
	GetMeta() model.Meta
}](list []T, id string) *T {
	for i := range list {
		if m := P(&list[i]).GetMeta(); m.ID == id && !m.Deleted {
			return &list[i]
		}
	}
	return nil
}

func (a *App) SaveHost(in HostInput) (HostView, error) {
	in.Name, in.Addr, in.User = strings.TrimSpace(in.Name), strings.TrimSpace(in.Addr), strings.TrimSpace(in.User)
	in.Addr = strings.Trim(in.Addr, "[]")
	if in.OS == osWindows {
		if err := in.asRDP(); err != nil {
			return HostView{}, err
		}
	}
	if in.Port == 0 {
		in.Port = 22
	}
	if err := checkHost(model.Host{Addr: in.Addr, Port: in.Port, User: in.User}); err != nil {
		return HostView{}, err
	}
	if in.Name == "" {
		in.Name = in.Addr
	}
	if inID, hostID, ok := receivedID(in.ID); ok {
		return a.saveReceived(inID, hostID, in)
	}
	for _, id := range in.GroupIDs {
		if inID, _, ok := receivedID(id); ok {
			if len(in.GroupIDs) > 1 || in.ID != "" {
				return HostView{}, errors.New(i18n.T("Host không thể vừa ở nhóm của bạn vừa ở nhóm người khác chia sẻ. Hãy chọn một bên."))
			}
			return a.saveReceived(inID, "", in)
		}
	}
	in.ExpiresAt = strings.TrimSpace(in.ExpiresAt)
	if _, err := time.Parse(time.DateOnly, in.ExpiresAt); in.ExpiresAt != "" && err != nil {
		return HostView{}, errors.New(i18n.T("Ngày hết hạn không hợp lệ. Hãy chọn lại ngày."))
	}
	var saved model.Host
	err := a.store.Update(func(d *model.Data) error {
		for _, id := range in.GroupIDs {
			if id != "" && find(d.Groups, id) == nil {
				return errors.New(i18n.T("Nhóm này không còn nữa. Hãy chọn nhóm khác."))
			}
		}
		switch in.Auth {
		case model.AuthPassword, model.AuthMachine:
			in.KeyID = ""
		case model.AuthVault:
			if find(d.Keys, in.KeyID) == nil {
				return errors.New(i18n.T("Hãy chọn một key trong vault."))
			}
		default:
			return errors.New(i18n.T("Hãy chọn cách đăng nhập."))
		}
		h := find(d.Hosts, in.ID)
		if h == nil {
			if in.ID != "" {
				return errors.New(i18n.T("Host này không còn nữa, có thể đã bị xóa ở máy khác."))
			}
			d.Hosts = append(d.Hosts, model.Host{Meta: model.Meta{ID: model.NewID()}})
			h = &d.Hosts[len(d.Hosts)-1]
		}
		before := *h
		if !in.OSManual {
			in.OS = h.OS
			if h.Addr != in.Addr || h.OSManual {
				in.OS = "" // detect again on the next connection
			}
		}
		if in.Password != nil {
			h.Password = *in.Password
		}
		if in.Auth != model.AuthPassword {
			h.Password = ""
		}
		h.Name, h.Addr, h.Port, h.User = in.Name, in.Addr, in.Port, in.User
		h.SetGroups(in.GroupIDs)
		h.Auth, h.KeyID, h.OS, h.OSManual = in.Auth, in.KeyID, in.OS, in.OSManual
		h.Note, h.LegacyAlgos, h.ExpiresAt = in.Note, in.LegacyAlgos, in.ExpiresAt
		a.changed(d, h, before)
		saved = *h
		return nil
	})
	if err != nil {
		return HostView{}, err
	}
	return a.hostView(saved), nil
}

func (a *App) DeleteHost(id string) error {
	if inID, hostID, ok := receivedID(id); ok {
		_, err := a.editInbox(inID, hostID, func(_ *model.Data, _ *model.Inbox, h *model.Host) error {
			if !strings.EqualFold(h.AddedBy, a.me()) {
				return errors.New(i18n.T("Chỉ người đã thêm host này hoặc chủ nhóm mới gỡ được."))
			}
			h.Deleted = true
			return nil
		})
		return err
	}
	return a.store.Update(func(d *model.Data) error {
		if h := find(d.Hosts, id); h != nil {
			h.Deleted = true
			h.Touch()
		}
		for i := range d.Commands {
			if c := &d.Commands[i]; !c.Deleted && c.HostID == id {
				c.Deleted = true
				c.Touch()
			}
		}
		return nil
	})
}

func (a *App) DuplicateHost(id string) (HostView, error) {
	if strings.HasPrefix(id, inboxPrefix) {
		return HostView{}, errReadOnly
	}
	var c model.Host
	err := a.store.Update(func(d *model.Data) error {
		h := find(d.Hosts, id)
		if h == nil {
			return errors.New(i18n.T("Host này không còn nữa."))
		}
		c = *h
		c.ID, c.Name = model.NewID(), i18n.T("%s (bản sao)", h.Name)
		c.ExpiresAt = "" // another VPS, another rental
		c.ConnAt, c.EditedBy, c.EditedAt, c.AddedBy, c.PrevPassword = 0, "", 0, "", ""
		c.SetGroups(h.Groups()) // a list of its own
		c.Touch()
		d.Hosts = append(d.Hosts, c)
		return nil
	})
	return a.hostView(c), err
}

func (a *App) RevealPassword(id string) (string, error) {
	h, err := a.resolveHost(id)
	if err != nil {
		return "", err
	}
	return h.host.Password, nil
}

func (a *App) SaveGroup(id, name string) (GroupView, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return GroupView{}, errors.New(i18n.T("Hãy nhập tên nhóm."))
	}
	if strings.HasPrefix(id, inboxPrefix) {
		return GroupView{}, errReadOnly
	}
	v := GroupView{Name: name, Recipients: []string{}}
	err := a.store.Update(func(d *model.Data) error {
		for _, g := range d.Groups {
			if !g.Deleted && g.ID != id && strings.EqualFold(g.Name, name) {
				return errors.New(i18n.T("Đã có nhóm tên này."))
			}
		}
		g := find(d.Groups, id)
		if g == nil {
			if id != "" {
				return errors.New(i18n.T("Nhóm này không còn nữa."))
			}
			d.Groups = append(d.Groups, model.Group{Meta: model.Meta{ID: model.NewID()}})
			g = &d.Groups[len(d.Groups)-1]
		}
		g.Name = name
		g.Touch()
		v.ID = g.ID
		for _, h := range d.Hosts {
			if !h.Deleted && h.InGroup(g.ID) {
				v.Count++
			}
		}
		return nil
	})
	return v, err
}

// ReorderGroups keeps the order the user dragged the groups into, received ones
// included.
func (a *App) ReorderGroups(ids []string) error {
	return a.store.Update(func(d *model.Data) error {
		if d.Settings.FontSize == 0 {
			d.Settings = model.DefaultSettings()
		}
		d.Settings.GroupOrder = strings.Join(ids, ",")
		d.Settings.UpdatedAt = time.Now().UnixMilli()
		return nil
	})
}

func (a *App) DeleteGroup(id string) error {
	if strings.HasPrefix(id, inboxPrefix) {
		return errReadOnly
	}
	return a.store.Update(func(d *model.Data) error {
		if s := find(d.Shares, id); s != nil {
			if len(s.Recipients) > 0 {
				return errors.New(i18n.T("Nhóm này đang được chia sẻ. Hãy ngừng chia sẻ trước khi xóa."))
			}
			s.Deleted = true // left over from an invitation that failed
			s.Touch()
		}
		if g := find(d.Groups, id); g != nil {
			g.Deleted = true
			g.Touch()
		}
		for i := range d.Hosts {
			if h := &d.Hosts[i]; !h.Deleted && h.InGroup(id) {
				keepConn(h)
				h.SetGroups(slices.DeleteFunc(h.Groups(), func(g string) bool { return g == id }))
				h.Touch()
			}
		}
		for i := range d.Commands { // kept, for every host from now on
			if c := &d.Commands[i]; !c.Deleted && c.GroupID == id {
				c.GroupID = ""
				c.Touch()
			}
		}
		return nil
	})
}

// resolved is a host with what is needed to connect to it, whether it is the
// user's own or shared by somebody.
type resolved struct {
	host     model.Host
	key      *model.Key
	known    []model.KnownHost
	readOnly bool
}

func (a *App) resolveHost(id string) (resolved, error) {
	if w, ok := wslHost(id); ok {
		return w, nil
	}
	var r resolved
	err := a.store.View(func(d *model.Data) error {
		keys := d.Keys
		if rest, ok := strings.CutPrefix(id, inboxPrefix); ok {
			inID, hostID, _ := strings.Cut(rest, ":")
			in := find(d.Inboxes, inID)
			if in == nil {
				return errors.New(i18n.T("Nhóm này không còn được chia sẻ với bạn."))
			}
			for _, h := range in.Payload.Hosts {
				if h.ID == hostID && !h.Deleted {
					r.host, r.readOnly = h, true
					r.host.ID = id
				}
			}
			keys = in.Payload.Keys
			r.known = append(r.known, in.Payload.KnownHosts...)
		} else if h := find(d.Hosts, id); h != nil {
			r.host = *h
		}
		if r.host.ID == "" {
			return errors.New(i18n.T("Host này không còn nữa, có thể đã bị xóa."))
		}
		if r.host.Auth == model.AuthVault {
			if k := find(keys, r.host.KeyID); k != nil {
				c := *k
				r.key = &c
			} else {
				return errors.New(i18n.T("Key của host này không còn trong vault. Hãy sửa host và chọn cách đăng nhập khác."))
			}
		}
		// A key the user trusted themselves replaces the shared one of that type.
		addr := hostPort(r.host)
		own := trustedKeys(d, addr)
		for _, k := range r.known {
			if k.Addr == addr && !slices.ContainsFunc(own, func(o model.KnownHost) bool { return o.Type == k.Type }) {
				own = append(own, k)
			}
		}
		r.known = own
		return nil
	})
	return r, err
}

// trustedKeys lists the host keys the user trusted for addr (host:port).
func trustedKeys(d *model.Data, addr string) []model.KnownHost {
	list := []model.KnownHost{}
	for _, k := range d.KnownHosts {
		if !k.Deleted && k.Addr == addr {
			list = append(list, k)
		}
	}
	return list
}

func hostPort(h model.Host) string { return net.JoinHostPort(h.Addr, strconv.Itoa(h.Port)) }

// markUsed remembers when a host was last opened. It stays on this computer: in
// the vault it would count as an edit and could win over a real one.
func (a *App) markUsed(id string) {
	a.mu.Lock()
	a.lastUsed[id] = time.Now().UnixMilli()
	snap := make(map[string]int64, len(a.lastUsed))
	for k, v := range a.lastUsed {
		snap[k] = v
	}
	a.mu.Unlock()
	_ = saveJSON(a.usageFile(), snap)
	a.emit("hosts:changed")
}
