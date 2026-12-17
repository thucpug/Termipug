package main

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"termipug/internal/gdrive"
	"termipug/internal/i18n"
	"termipug/internal/logs"
	"termipug/internal/model"
	"termipug/internal/vault"
)

// A shared group is edited by everybody in it. Its file holds one record per
// host, and everyone keeps a replica that is merged with the file before
// writing, so that two people writing at once repair each other's loss in the
// next round.
//
// For the owner the hosts are ordinary hosts of the vault; ownerMerge brings
// the two together. The owner alone decides which hosts are in the file. The
// others work on their replica, the payload of the inbox.

const maxSharedHosts = 2000

// connAt is when the address or login of a host last changed. Notes, groups and
// renewal dates do not count: they are private and must not win over a password
// that somebody in the group has changed meanwhile.
func connAt(h model.Host) int64 {
	if h.ConnAt > 0 {
		return h.ConnAt
	}
	return h.UpdatedAt
}

// sharedFields is the record of an own host as the group sees it.
func sharedFields(h model.Host) model.Host {
	return model.Host{Meta: model.Meta{ID: h.ID, UpdatedAt: connAt(h)}, Name: h.Name, Addr: h.Addr, Port: h.Port, User: h.User,
		Auth: h.Auth, Password: h.Password, KeyID: h.KeyID, OS: h.OS, LegacyAlgos: h.LegacyAlgos,
		PrevPassword: h.PrevPassword, AddedBy: h.AddedBy, EditedBy: h.EditedBy}
}

// sameConn compares what it takes to connect, not who changed it when.
func sameConn(a, b model.Host) bool {
	return a.Name == b.Name && a.Addr == b.Addr && a.Port == b.Port && a.User == b.User && a.Auth == b.Auth &&
		a.Password == b.Password && a.KeyID == b.KeyID && a.LegacyAlgos == b.LegacyAlgos && isRDP(a) == isRDP(b)
}

// usesPersonalKey tells whether sharing the host would hand out a key that is
// the owner's own.
func usesPersonalKey(d *model.Data, h model.Host) bool {
	if h.Auth != model.AuthVault {
		return h.Auth == model.AuthMachine
	}
	k := find(d.Keys, h.KeyID)
	return k == nil || k.Personal
}

// pickedAt returns when the owner ticked the host for sharing. Shares from
// before there was a choice contain everything.
func pickedAt(s *model.Share, id string) (int64, bool) {
	if s == nil || !s.Picked {
		return 0, true
	}
	for _, p := range s.Picks {
		if p.HostID == id {
			return p.At, true
		}
	}
	return 0, false
}

func unpick(s *model.Share, id string) {
	if s != nil {
		s.Picks = slices.DeleteFunc(s.Picks, func(p model.Pick) bool { return p.HostID == id })
	}
}

// anyHost also finds deleted ones.
func anyHost(d *model.Data, id string) *model.Host {
	for i := range d.Hosts {
		if d.Hosts[i].ID == id {
			return &d.Hosts[i]
		}
	}
	return nil
}

// checkHost validates an address and login, typed here or received.
func checkHost(h model.Host) error {
	switch {
	case h.Addr == "":
		return errors.New(i18n.T("Hãy nhập IP hoặc tên miền."))
	case strings.ContainsAny(h.Addr, " \t\r\n/@"):
		return errors.New(i18n.T("IP hoặc tên miền không hợp lệ. Chỉ nhập địa chỉ, không kèm user hay đường dẫn."))
	case h.User == "":
		return errors.New(i18n.T("Hãy nhập user, ví dụ root."))
	case h.Port < 1 || h.Port > 65535:
		return errors.New(i18n.T("Port phải từ 1 đến 65535."))
	}
	return nil
}

// acceptable refuses records from the group that this app would not have made.
func acceptable(p *model.SharePayload, r model.Host) bool {
	if checkHost(r) != nil || r.ID == "" || strings.Contains(r.ID, ":") || len(r.Addr) > 255 || len(r.User) > 255 || len(r.Password) > 4096 ||
		!utf8.ValidString(r.Name+r.Addr+r.User) {
		return false
	}
	switch r.Auth {
	case model.AuthPassword:
		return true
	case model.AuthVault:
		return find(p.Keys, r.KeyID) != nil
	}
	return false
}

// takeEdit brings a change made by somebody in the group into the own host.
func takeEdit(d *model.Data, h *model.Host, p *model.SharePayload, r model.Host) {
	if h.Password != "" && h.Password != r.Password {
		h.PrevPassword = h.Password
	} else if r.PrevPassword != "" {
		h.PrevPassword = r.PrevPassword
	}
	h.Name, h.Addr, h.Port, h.User, h.Auth, h.Password, h.KeyID = r.Name, r.Addr, r.Port, r.User, r.Auth, r.Password, r.KeyID
	h.LegacyAlgos, h.EditedBy, h.EditedAt, h.ConnAt = r.LegacyAlgos, r.EditedBy, r.UpdatedAt, r.UpdatedAt
	if isRDP(r) || isRDP(*h) { // how to connect, not only a logo
		h.OS, h.OSManual = r.OS, isRDP(r)
	} else if r.OS != "" && !h.OSManual {
		h.OS = r.OS
	}
	h.Touch()
	if r.Auth == model.AuthVault && !slices.ContainsFunc(d.Keys, func(k model.Key) bool { return k.ID == r.KeyID }) {
		k := *find(p.Keys, r.KeyID)
		k.Personal = false
		k.Touch()
		d.Keys = append(d.Keys, k)
	}
}

// teamNote is something worth a line in the log.
type teamNote struct{ host, who, what string }

// ownerMerge combines the group in the vault with its file. It changes d to take
// in what the others did and returns what the file should contain. With nothing
// new on either side both stay exactly as they are.
func ownerMerge(d *model.Data, groupID, me string, remote model.SharePayload, now int64) (model.SharePayload, []teamNote) {
	s := find(d.Shares, groupID)
	var notes []teamNote
	out := model.SharePayload{Hosts: []model.Host{}, Keys: []model.Key{}, KnownHosts: []model.KnownHost{}}
	wanted := func(h *model.Host) (int64, bool) {
		if h == nil || h.Deleted || !h.InGroup(groupID) || usesPersonalKey(d, *h) {
			return 0, false
		}
		return pickedAt(s, h.ID)
	}
	seen := map[string]bool{}
	for _, r := range remote.Hosts {
		if seen[r.ID] {
			continue
		}
		seen[r.ID] = true
		h := anyHost(d, r.ID)
		at, want := wanted(h)
		rec := r
		gone := func() { // the owner does not share it: say so in the file
			rec = model.Host{Meta: model.Meta{ID: r.ID, UpdatedAt: max(now, r.UpdatedAt+1), Deleted: true}, EditedBy: me}
		}
		switch {
		case r.Deleted && want:
			if !strings.EqualFold(r.EditedBy, me) && r.UpdatedAt > at && r.UpdatedAt > connAt(*h) {
				unpick(s, h.ID) // taken out by the person who had added it
				notes = append(notes, teamNote{h.Name, r.EditedBy, i18n.T("Đã gỡ khỏi nhóm")})
				break
			}
			h.ConnAt = max(now, r.UpdatedAt+1) // ticked again
			h.Touch()
			rec = sharedFields(*h)
		case r.Deleted:
		case !acceptable(&remote, r):
			if want {
				h.ConnAt = max(now, r.UpdatedAt+1)
				h.Touch()
				rec = sharedFields(*h)
			} else {
				gone()
			}
		case h == nil:
			if len(d.Hosts) >= maxSharedHosts {
				break
			}
			n := model.Host{Meta: model.Meta{ID: r.ID}, AddedBy: cmp.Or(r.AddedBy, r.EditedBy, "?"), OS: r.OS}
			n.SetGroups([]string{groupID})
			takeEdit(d, &n, &remote, r)
			n.PrevPassword = r.PrevPassword
			d.Hosts = append(d.Hosts, n)
			if s != nil && s.Picked {
				s.Picks = append(s.Picks, model.Pick{HostID: r.ID, At: r.UpdatedAt})
				s.Touch()
			}
			notes = append(notes, teamNote{r.Name, n.AddedBy, i18n.T("Đã thêm vào nhóm")})
		default:
			if !h.Deleted && r.UpdatedAt > connAt(*h) {
				if !sameConn(*h, r) {
					notes = append(notes, teamNote{r.Name, r.EditedBy, i18n.T("Đã sửa")})
				}
				takeEdit(d, h, &remote, r)
			}
			if !want {
				gone()
				break
			}
			if connAt(*h) == r.UpdatedAt {
				// The same version: the record stays as it is, unless the owner
				// has found out the OS. That gets the smallest newer time, not
				// now: it must not win over an edit somebody made meanwhile.
				if sameConn(*h, r) && h.OS == r.OS {
					break
				}
				h.ConnAt = r.UpdatedAt + 1
				h.Touch()
			}
			rec = sharedFields(*h)
		}
		out.Hosts = append(out.Hosts, rec)
	}
	for i := range d.Hosts {
		if h := &d.Hosts[i]; !seen[h.ID] {
			if _, want := wanted(h); want {
				out.Hosts = append(out.Hosts, sharedFields(*h))
			}
		}
	}

	// Keys in use go along; others lose their content.
	addrs, used := map[string]bool{}, map[string]bool{}
	for _, h := range out.Hosts {
		if !h.Deleted {
			addrs[hostPort(h)] = true
			if h.Auth == model.AuthVault {
				used[h.KeyID] = true
			}
		}
	}
	have := map[string]bool{}
	for _, k := range remote.Keys {
		have[k.ID] = true
		if !k.Deleted && !used[k.ID] {
			k = model.Key{Meta: model.Meta{ID: k.ID, UpdatedAt: max(now, k.UpdatedAt+1), Deleted: true}}
		} else if k.Deleted && used[k.ID] {
			if own := find(d.Keys, k.ID); own != nil {
				at := max(now, k.UpdatedAt+1)
				k = *own
				k.UpdatedAt = at
			}
		}
		out.Keys = append(out.Keys, k)
	}
	for _, k := range d.Keys {
		if !k.Deleted && used[k.ID] && !have[k.ID] {
			out.Keys = append(out.Keys, k)
		}
	}

	// What only the owner writes.
	out.Owner = me
	if g := find(d.Groups, groupID); g != nil {
		out.GroupName = g.Name
	}
	for _, k := range d.KnownHosts {
		if !k.Deleted && addrs[k.Addr] {
			out.KnownHosts = append(out.KnownHosts, k)
		}
	}
	for _, c := range d.Commands {
		if !c.Deleted && c.GroupID == groupID {
			c.GroupID = ""
			out.Commands = append(out.Commands, c)
		}
	}
	out.OwnerAt = remote.OwnerAt
	if !vault.SameOwnerPart(out, remote) || out.OwnerAt == 0 {
		out.OwnerAt = max(now, remote.OwnerAt+1)
	}
	return vault.MergeShared(out, out), notes
}

// pickAll turns a share from before there was a choice into one with every host
// ticked that it contains now.
func pickAll(d *model.Data, s *model.Share, now int64) {
	if s.Picked {
		return
	}
	s.Picked, s.Picks = true, nil
	for _, h := range d.Hosts {
		if !h.Deleted && h.InGroup(s.ID) && !usesPersonalKey(d, h) {
			s.Picks = append(s.Picks, model.Pick{HostID: h.ID, At: now})
		}
	}
	s.Touch()
}

// ---- editing a received group ----

var errNotEditable = i18n.Error("Bạn chỉ xem được nhóm này. Hãy nhờ người chia sẻ cho quyền Sửa, và đăng nhập Google bằng tài khoản đã nhận nhóm.")

// me is the email that signs changes in shared groups.
func (a *App) me() string {
	if a.drive == nil || !a.drive.LoggedIn() {
		return ""
	}
	return strings.ToLower(a.drive.Email())
}

// canEditInbox: the file was read from Drive with this account, so changes can
// get back to it. A group imported from a downloaded file stays as it is.
func (a *App) canEditInbox(in *model.Inbox) bool {
	return in != nil && in.CanEdit && a.me() != "" && a.inboxSeen(in.ID)
}

// editInbox changes one host of a received group, or adds one when hostID is
// empty. fn gets the record to fill in.
func (a *App) editInbox(inID, hostID string, fn func(d *model.Data, in *model.Inbox, h *model.Host) error) (model.Host, error) {
	me := a.me()
	var saved model.Host
	err := a.store.Update(func(d *model.Data) error {
		in := find(d.Inboxes, inID)
		if in == nil {
			return errors.New(i18n.T("Nhóm này không còn được chia sẻ với bạn."))
		}
		if !a.canEditInbox(in) {
			return errNotEditable
		}
		h := find(in.Payload.Hosts, hostID)
		if h == nil {
			if hostID != "" {
				return errors.New(i18n.T("Host này không còn nữa, có thể đã bị xóa ở máy khác."))
			}
			in.Payload.Hosts = append(in.Payload.Hosts, model.Host{Meta: model.Meta{ID: model.NewID()}, AddedBy: me})
			h = &in.Payload.Hosts[len(in.Payload.Hosts)-1]
		}
		before := *h
		if err := fn(d, in, h); err != nil {
			return err
		}
		if before.Password != "" && before.Password != h.Password {
			h.PrevPassword = before.Password
		}
		h.Touch()
		h.UpdatedAt, h.EditedBy = max(h.UpdatedAt, before.UpdatedAt+1), me
		in.Touch()
		saved = *h
		return nil
	})
	if err == nil {
		a.shares.kick()
	}
	return saved, err
}

// withoutUnused drops keys and trusted servers that no host in p needs.
func withoutUnused(p model.SharePayload) model.SharePayload {
	addrs, keys := map[string]bool{}, map[string]bool{}
	for _, h := range p.Hosts {
		if !h.Deleted {
			addrs[hostPort(h)] = true
			keys[h.KeyID] = true
		}
	}
	p.Keys = slices.DeleteFunc(slices.Clone(p.Keys), func(k model.Key) bool { return !keys[k.ID] })
	p.KnownHosts = slices.DeleteFunc(slices.Clone(p.KnownHosts), func(k model.KnownHost) bool { return !addrs[k.Addr] })
	return p
}

// ---- files ----

// pushShare merges a shared group with its file, in both directions.
func (a *App) pushShare(ctx context.Context, groupID string) error {
	var s model.Share
	if err := a.store.View(func(d *model.Data) error {
		if cur := find(d.Shares, groupID); cur != nil {
			s = *cur
		}
		return nil
	}); err != nil || s.ID == "" {
		return err
	}
	if err := a.checkOwner(s); err != nil {
		return err
	}
	raw, f, err := a.drive.Download(ctx, s.FileID)
	if err != nil {
		return err
	}
	// A file under the key before the last change still has to be read: somebody
	// may have edited the group in between. One that cannot be read at all is
	// replaced by what the owner has.
	current := true
	remote, err := vault.OpenShare(raw, s.Key)
	if err != nil {
		current = false
		if remote, err = vault.OpenShare(raw, s.OldKey); err != nil {
			remote = model.SharePayload{}
		}
	}
	var out model.SharePayload
	var notes []teamNote
	if err := a.store.Update(func(d *model.Data) error {
		now := time.Now().UnixMilli()
		if cur := find(d.Shares, groupID); cur != nil {
			pickAll(d, cur, now)
		}
		out, notes = ownerMerge(d, groupID, a.me(), remote, now)
		return nil
	}); err != nil {
		return err
	}
	for _, n := range notes {
		if !strings.EqualFold(n.who, a.me()) {
			a.event(logs.Kind("share"), n.host, fmt.Sprintf("%s: %s", n.who, n.what), true)
		}
	}
	if !current || !vault.SameShared(out, remote) {
		sealed, err := vault.SealShare(out, s.Key)
		if err != nil {
			return err
		}
		if f, err = a.drive.Update(ctx, s.FileID, sealed); err != nil {
			return err
		}
	}
	a.setSeenRevision(s.FileID, f.Revision)
	if s.OldKey != nil {
		return a.store.Update(func(d *model.Data) error {
			if cur := find(d.Shares, groupID); cur != nil && bytes.Equal(cur.Key, s.Key) {
				cur.OldKey = nil
				cur.Touch()
			}
			return nil
		})
	}
	return nil
}

// pullInbox merges a received group with its file. Without the right to edit
// the file simply replaces the replica.
func (a *App) pullInbox(ctx context.Context, in model.Inbox, raw []byte, f *gdrive.File) error {
	p, err := vault.OpenShare(raw, in.Key)
	if err != nil {
		return err
	}
	merged := p
	if err := a.store.Update(func(d *model.Data) error {
		cur := find(d.Inboxes, in.ID)
		if cur == nil {
			return nil
		}
		if f.CanEdit {
			merged = vault.MergeShared(cur.Payload, p)
		}
		if cur.CanEdit != f.CanEdit || !vault.SameShared(merged, cur.Payload) {
			cur.Payload, cur.CanEdit, cur.FetchedAt = merged, f.CanEdit, time.Now().UnixMilli()
			cur.Touch()
		}
		return nil
	}); err != nil {
		return err
	}
	if f.CanEdit && !vault.SameShared(merged, vault.MergeShared(p, p)) {
		sealed, err := vault.SealShare(merged, in.Key)
		if err != nil {
			return err
		}
		if f, err = a.drive.Update(ctx, in.FileID, sealed); err != nil {
			return err
		}
	}
	a.setSeenRevision(in.FileID, f.Revision)
	return nil
}

// The revisions seen last, so that looking for news costs one small request
// per group.
func (a *App) setSeenRevision(fileID, rev string) {
	a.mu.Lock()
	a.revisions[fileID] = rev
	a.mu.Unlock()
}

// groupNews tells whether the file of any shared or received group has changed
// since it was read last.
func (a *App) groupNews(ctx context.Context) bool {
	var files []string
	_ = a.store.View(func(d *model.Data) error {
		for _, s := range d.Shares {
			if !s.Deleted && len(s.Recipients) > 0 {
				files = append(files, s.FileID)
			}
		}
		for _, in := range d.Inboxes {
			if !in.Deleted && a.inboxSeen(in.ID) {
				files = append(files, in.FileID)
			}
		}
		return nil
	})
	for _, id := range files {
		f, err := a.drive.Stat(ctx, id)
		a.mu.Lock()
		seen := a.revisions[id]
		a.mu.Unlock()
		if errors.Is(err, gdrive.ErrNotFound) || err == nil && f.Revision != seen {
			return true
		}
		if err != nil {
			return false // offline and the like: the sync reports that
		}
	}
	return false
}

// ---- hosts ----

// keepConn fixes the time of the last change of address or login before a
// change that does not touch them.
func keepConn(h *model.Host) {
	if h.ConnAt == 0 {
		h.ConnAt = h.UpdatedAt
	}
}

// changed finishes an edit of an own host that looked like before.
func (a *App) changed(d *model.Data, h *model.Host, before model.Host) {
	keepConn(h)
	if !sameConn(*h, before) {
		h.ConnAt = max(time.Now().UnixMilli(), connAt(before)+1)
		h.EditedBy, h.EditedAt = a.me(), h.ConnAt
		if before.Password != "" && before.Password != h.Password && isShared(d, *h) {
			h.PrevPassword = before.Password
		}
	}
	h.Touch()
}

// isShared tells whether somebody else can see the host.
func isShared(d *model.Data, h model.Host) bool {
	for _, id := range h.Groups() {
		if s := find(d.Shares, id); s != nil && len(s.Recipients) > 0 {
			if _, picked := pickedAt(s, h.ID); picked {
				return true
			}
		}
	}
	return false
}

// receivedID splits the id of a host in a received group.
func receivedID(id string) (inID, hostID string, ok bool) {
	rest, ok := strings.CutPrefix(id, inboxPrefix)
	if !ok {
		return "", "", false
	}
	inID, hostID, _ = strings.Cut(rest, ":")
	return inID, hostID, true
}

// saveReceived edits a host of a received group or adds one to it.
func (a *App) saveReceived(inID, hostID string, in HostInput) (HostView, error) {
	h, err := a.editInbox(inID, hostID, func(d *model.Data, box *model.Inbox, h *model.Host) error {
		switch in.Auth {
		case model.AuthPassword:
			in.KeyID = ""
			if in.Password != nil {
				h.Password = *in.Password
			}
		case model.AuthVault:
			h.Password = ""
			if find(box.Payload.Keys, in.KeyID) == nil {
				k := find(d.Keys, in.KeyID)
				if k == nil {
					return errors.New(i18n.T("Hãy chọn một key trong vault."))
				}
				if k.Personal {
					return errors.New(i18n.T("Đây là key cá nhân của bạn nên không đưa vào nhóm được. Hãy chọn key khác hoặc dùng mật khẩu."))
				}
				box.Payload.Keys = slices.DeleteFunc(box.Payload.Keys, func(o model.Key) bool { return o.ID == k.ID })
				box.Payload.Keys = append(box.Payload.Keys, *k)
			}
		case model.AuthMachine:
			return errors.New(i18n.T("Host trong nhóm chia sẻ không dùng được key của máy này, vì người khác không có key đó. Hãy dùng mật khẩu."))
		default:
			return errors.New(i18n.T("Hãy chọn cách đăng nhập."))
		}
		if h.Addr != in.Addr || isRDP(*h) {
			h.OS = ""
		}
		if in.OSManual {
			h.OS = in.OS
		}
		h.Name, h.Addr, h.Port, h.User, h.Auth, h.KeyID, h.LegacyAlgos = in.Name, in.Addr, in.Port, in.User, in.Auth, in.KeyID, in.LegacyAlgos
		return nil
	})
	if err != nil {
		return HostView{}, err
	}
	return a.receivedView(inboxPrefix+inID, "", true, h), nil
}

func (a *App) receivedView(gid, owner string, canEdit bool, h model.Host) HostView {
	added := h.AddedBy
	h.ID = gid + ":" + h.ID
	h.SetGroups([]string{gid})
	h.EditedAt = h.UpdatedAt
	v := a.hostView(h)
	v.ReadOnly, v.SharedBy = true, owner
	v.CanEdit, v.CanDelete = canEdit, canEdit && added != "" && strings.EqualFold(added, a.me())
	return v
}

// RestorePassword brings back the password from before the last change.
func (a *App) RestorePassword(id string) error {
	none := errors.New(i18n.T("Không có mật khẩu trước đó."))
	if inID, hostID, ok := receivedID(id); ok {
		_, err := a.editInbox(inID, hostID, func(_ *model.Data, _ *model.Inbox, h *model.Host) error {
			if h.PrevPassword == "" {
				return none
			}
			h.Password, h.Auth, h.KeyID = h.PrevPassword, model.AuthPassword, ""
			return nil
		})
		return err
	}
	return a.store.Update(func(d *model.Data) error {
		h := find(d.Hosts, id)
		if h == nil || h.PrevPassword == "" {
			return none
		}
		before := *h
		h.Password, h.PrevPassword, h.Auth, h.KeyID = before.PrevPassword, before.Password, model.AuthPassword, ""
		a.changed(d, h, before)
		h.PrevPassword = before.Password
		return nil
	})
}
