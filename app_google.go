package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"termipug/internal/gdrive"
	"termipug/internal/i18n"
	"termipug/internal/logs"
	"termipug/internal/model"
	"termipug/internal/vault"
)

type Restore struct {
	Found bool   `json:"found"`
	Email string `json:"email"`
}

type RecipientView struct {
	Email   string `json:"email"`
	AddedAt int64  `json:"addedAt"`
}

type BlockedHost struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type ShareInfo struct {
	GroupID      string          `json:"groupId"`
	Name         string          `json:"name"`
	Code         string          `json:"code"`
	Recipients   []RecipientView `json:"recipients"`
	BlockedHosts []BlockedHost   `json:"blockedHosts"` // log in with this computer's own key, never shared
}

// ---- account ----

// googleFlow runs one browser or Drive operation at a time, cancellable from
// the frontend.
func (a *App) googleFlow(fn func(ctx context.Context) error) error {
	if a.drive == nil {
		return errors.New(i18n.T("Không mở được thư mục dữ liệu Google trên máy này."))
	}
	ctx, cancel := context.WithTimeout(a.ctx, 6*time.Minute)
	defer cancel()
	a.mu.Lock()
	if a.googleCancel != nil {
		a.mu.Unlock()
		return errors.New(i18n.T("Đang có thao tác Google khác. Hãy hoàn tất hoặc hủy thao tác đó trước."))
	}
	a.googleCancel = cancel
	if a.pushCancel != nil { // the user does not wait for a background upload
		a.pushAgain = true
		a.pushCancel()
	}
	a.mu.Unlock()
	a.googleMu.Lock()
	defer func() {
		a.googleMu.Unlock()
		a.mu.Lock()
		again := a.pushAgain
		a.googleCancel, a.pushAgain = nil, false
		a.mu.Unlock()
		if again {
			a.shares.kick()
		}
	}()
	return inUserLanguage(fn(ctx))
}

// inUserLanguage replaces the bare errors of an ended context, which Drive
// calls return as they are.
func inUserLanguage(err error) error {
	switch err {
	case context.Canceled:
		return errors.New(i18n.T("Đã hủy thao tác Google."))
	case context.DeadlineExceeded:
		return errors.New(i18n.T("Google trả lời quá lâu nên Termipug đã dừng. Hãy thử lại."))
	}
	return err
}

func (a *App) CancelGoogle() {
	a.mu.Lock()
	cancel := a.googleCancel
	a.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (a *App) GoogleLogin() error {
	return a.googleFlow(func(ctx context.Context) error {
		if err := a.drive.Login(ctx, a.browse); err != nil {
			return err
		}
		a.event(logs.Kind("sync"), i18n.T("Đăng nhập Google"), a.drive.Email(), true)
		go func() { _ = a.SyncNow() }()
		return nil
	})
}

func (a *App) GoogleLogout() error {
	return a.googleFlow(func(ctx context.Context) error {
		err := a.drive.Logout(ctx)
		a.event(logs.Kind("sync"), i18n.T("Đăng xuất Google"), i18n.T("Danh sách vẫn còn trên máy này"), true)
		go func() { _ = a.SyncNow() }() // reports "off"
		return err
	})
}

// GoogleRestore is for a new computer: log in and fetch the vault, which then
// waits for the master password.
func (a *App) GoogleRestore() (Restore, error) {
	var r Restore
	err := a.googleFlow(func(ctx context.Context) error {
		if a.store.Exists() {
			return errors.New(i18n.T("Máy này đã có danh sách."))
		}
		if !a.drive.LoggedIn() {
			if err := a.drive.Login(ctx, a.browse); err != nil {
				return err
			}
		}
		r.Email = a.drive.Email()
		f, err := a.drive.FindVault(ctx)
		if err != nil || f == nil {
			return err
		}
		raw, _, err := a.drive.Download(ctx, f.ID)
		if err != nil {
			return err
		}
		if err := a.store.Install(raw); err != nil {
			return err
		}
		r.Found = true
		return nil
	})
	return r, err
}

func (a *App) SyncNow() error {
	a.mu.Lock()
	s := a.syncer
	a.mu.Unlock()
	if s == nil {
		return vault.ErrLocked
	}
	ctx, cancel := context.WithTimeout(a.ctx, 2*time.Minute)
	defer cancel()
	return inUserLanguage(s.SyncNow(ctx))
}

// LinkForeign switches this computer to the vault already on Drive and brings
// its own hosts along.
func (a *App) LinkForeign(password string) error {
	err := a.googleFlow(func(ctx context.Context) error {
		f, err := a.drive.FindVault(ctx)
		if err != nil {
			return err
		}
		if f == nil {
			return errors.New(i18n.T("Không còn thấy danh sách trên Google Drive."))
		}
		raw, _, err := a.drive.Download(ctx, f.ID)
		if err != nil {
			return err
		}
		logKey, keyErr := a.logsKey()
		if err := a.store.AdoptForeign(raw, password); err != nil {
			return err
		}
		if keyErr == nil { // the logs stay readable under the new vault key
			if wrap, err := a.store.SubKey("logs"); err == nil {
				_ = saveSealedKey(filepath.Join(a.localDir, "logs.key"), logKey, wrap)
			}
		}
		if a.remembered() && a.setRemember(true) != nil {
			_ = a.setRemember(false) // the old key opens nothing any more
		}
		return nil
	})
	if err != nil {
		return err
	}
	a.event(logs.Kind("sync"), i18n.T("Chuyển sang danh sách trên Google Drive"), i18n.T("Đã gộp host của máy này"), true)
	_ = a.SyncNow() // the switch is done; a problem here shows in the sync state
	return nil
}

func (a *App) syncChanged(s gdrive.State) {
	a.mu.Lock()
	a.sync = s
	a.mu.Unlock()
	a.emit("sync:state", s)
	switch {
	case s.State == "error" || s.State == "foreign":
		a.eventOnce(logs.Kind("sync"), "sync", i18n.T("Đồng bộ Google Drive"), s.Message)
	case s.State == "idle" && s.LastSync > 0:
		a.eventOnce(logs.Kind("sync"), "sync", i18n.T("Đồng bộ Google Drive"), "")
		a.shares.kick()
	}
}

// ---- sharing out ----

func sharePayload(d *model.Data, groupID, owner string) (model.SharePayload, []BlockedHost) {
	p := model.SharePayload{Owner: owner, Hosts: []model.Host{}, Keys: []model.Key{}, KnownHosts: []model.KnownHost{}}
	blocked := []BlockedHost{}
	if g := find(d.Groups, groupID); g != nil {
		p.GroupName = g.Name
	}
	addrs, keys := map[string]bool{}, map[string]bool{}
	for _, h := range d.Hosts {
		if h.Deleted || !h.InGroup(groupID) {
			continue
		}
		k := find(d.Keys, h.KeyID)
		if h.Auth == model.AuthMachine || h.Auth == model.AuthVault && (k == nil || k.Personal) {
			blocked = append(blocked, BlockedHost{h.ID, h.Name})
			continue
		}
		h.SetGroups(nil)
		h.Note, h.ExpiresAt = "", "" // notes and renewal dates are the owner's business
		p.Hosts = append(p.Hosts, h)
		addrs[hostPort(h)] = true
		if h.Auth == model.AuthVault {
			keys[h.KeyID] = true
		}
	}
	for _, k := range d.Keys {
		if !k.Deleted && keys[k.ID] {
			p.Keys = append(p.Keys, k)
		}
	}
	for _, k := range d.KnownHosts {
		if !k.Deleted && addrs[k.Addr] {
			p.KnownHosts = append(p.KnownHosts, k)
		}
	}
	for _, c := range d.Commands {
		if !c.Deleted && c.GroupID == groupID {
			c.GroupID = ""
			p.Commands = append(p.Commands, c)
		}
	}
	return p, blocked
}

// shareState is the plaintext payload, the key and the place it goes to.
type shareState struct {
	share   model.Share
	exists  bool
	payload model.SharePayload
	blocked []BlockedHost
}

func (a *App) shareState(groupID string) (shareState, error) {
	var st shareState
	owner := ""
	if a.drive != nil {
		owner = a.drive.Email()
	}
	err := a.store.View(func(d *model.Data) error {
		if find(d.Groups, groupID) == nil {
			return errors.New(i18n.T("Nhóm này không còn nữa."))
		}
		st.payload, st.blocked = sharePayload(d, groupID, owner)
		if s := find(d.Shares, groupID); s != nil {
			st.share, st.exists = *s, true
			st.share.Recipients = slices.Clone(s.Recipients)
		}
		return nil
	})
	return st, err
}

func (a *App) ShareInfo(groupID string) (ShareInfo, error) {
	st, err := a.shareState(groupID)
	if err != nil {
		return ShareInfo{}, err
	}
	info := ShareInfo{GroupID: groupID, Name: st.payload.GroupName, Recipients: []RecipientView{}, BlockedHosts: st.blocked}
	if st.exists && len(st.share.Recipients) > 0 {
		info.Code = vault.EncodeShareCode(st.share.FileID, st.share.Key)
		for _, r := range st.share.Recipients {
			info.Recipients = append(info.Recipients, RecipientView{r.Email, r.AddedAt})
		}
	}
	return info, nil
}

func (a *App) saveShare(s model.Share) error {
	s.Touch()
	return a.store.Update(func(d *model.Data) error {
		for i := range d.Shares {
			if d.Shares[i].ID == s.ID {
				d.Shares[i] = s
				return nil
			}
		}
		d.Shares = append(d.Shares, s)
		return nil
	})
}

// checkOwner refuses to change a share that lives in another Google account.
// Drive would answer "not found", which looks like the file is gone already
// while the recipients can still read it.
func (a *App) checkOwner(s model.Share) error {
	if s.Owner != "" && !strings.EqualFold(s.Owner, a.drive.Email()) {
		return errors.New(i18n.T("Nhóm này được chia sẻ từ tài khoản %s. Hãy đăng nhập Google bằng tài khoản đó rồi thử lại.", s.Owner))
	}
	return nil
}

// cleanup gives a short time to undo a step even when ctx was cancelled.
func cleanup(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
}

// dropShare deletes the file of a share nobody should read any more and, once
// it is gone, the record.
func (a *App) dropShare(ctx context.Context, s model.Share) error {
	if err := a.checkOwner(s); err != nil {
		return err
	}
	if err := a.drive.Delete(ctx, s.FileID); err != nil && !errors.Is(err, gdrive.ErrNotFound) {
		return err
	}
	s.Deleted, s.Recipients = true, nil
	return a.saveShare(s)
}

func newShareKey() []byte {
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		panic(err)
	}
	return k
}

func sealPayload(p model.SharePayload, key []byte) ([]byte, error) {
	p.UpdatedAt = time.Now().UnixMilli()
	return vault.SealShare(p, key)
}

func (a *App) ShareGroup(groupID, email string) (ShareInfo, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	err := a.googleFlow(func(ctx context.Context) error {
		if !a.drive.LoggedIn() {
			return errors.New(i18n.T("Hãy đăng nhập Google trong Cài đặt trước khi chia sẻ."))
		}
		st, err := a.shareState(groupID)
		if err != nil {
			return err
		}
		if err := a.checkOwner(st.share); err != nil {
			return err
		}
		if email == strings.ToLower(a.drive.Email()) {
			return errors.New(i18n.T("Đây là Gmail của chính bạn."))
		}
		for _, r := range st.share.Recipients {
			if r.Email == email {
				return errors.New(i18n.T("Nhóm này đã được chia sẻ với %s.", email))
			}
		}
		if len(st.payload.Hosts) == 0 {
			return errors.New(i18n.T("Nhóm này chưa có host nào chia sẻ được."))
		}
		if !st.exists {
			s := model.Share{Meta: model.Meta{ID: groupID}, Owner: a.drive.Email(), Key: newShareKey(), Recipients: []model.Recipient{}}
			raw, err := sealPayload(st.payload, s.Key)
			if err != nil {
				return err
			}
			f, err := a.drive.Create(ctx, "Termipug - "+st.payload.GroupName, "share", raw)
			if err != nil {
				return err
			}
			s.FileID = f.ID
			if err := a.saveShare(s); err != nil { // before inviting, so the file is never orphaned
				undo, cancel := cleanup(ctx)
				defer cancel()
				_ = a.drive.Delete(undo, f.ID)
				return err
			}
			st.share = s
		}
		pid, err := a.drive.ShareWith(ctx, st.share.FileID, email)
		if err != nil {
			if len(st.share.Recipients) == 0 { // nobody can read it: leave nothing behind
				undo, cancel := cleanup(ctx)
				defer cancel()
				_ = a.dropShare(undo, st.share)
			}
			return err
		}
		st.share.Recipients = append(st.share.Recipients, model.Recipient{Email: email, PermissionID: pid, AddedAt: time.Now().UnixMilli()})
		if err := a.saveShare(st.share); err != nil {
			undo, cancel := cleanup(ctx)
			defer cancel()
			_ = a.drive.Revoke(undo, st.share.FileID, pid)
			return err
		}
		a.event(logs.Kind("share"), i18n.T("Chia sẻ nhóm %s", st.payload.GroupName), i18n.T("Đã cho %s xem", email), true)
		return nil
	})
	if err != nil {
		return ShareInfo{}, err
	}
	return a.ShareInfo(groupID)
}

// Unshare removes one recipient, or everybody when email is empty. The key is
// replaced, so the old code stops working; the rest need the new one.
func (a *App) Unshare(groupID, email string) (ShareInfo, error) {
	err := a.googleFlow(func(ctx context.Context) error {
		st, err := a.shareState(groupID)
		if err != nil || !st.exists {
			return err
		}
		if err := a.checkOwner(st.share); err != nil {
			return err
		}
		keep := []model.Recipient{}
		for _, r := range st.share.Recipients {
			if email != "" && r.Email != email {
				keep = append(keep, r)
				continue
			}
			if err := a.drive.Revoke(ctx, st.share.FileID, r.PermissionID); err != nil && !errors.Is(err, gdrive.ErrNotFound) {
				return err
			}
		}
		name := st.payload.GroupName
		if len(keep) == 0 {
			if err := a.dropShare(ctx, st.share); err != nil {
				return err
			}
			a.event(logs.Kind("share"), i18n.T("Ngừng chia sẻ nhóm %s", name), i18n.T("Không còn ai xem được"), true)
			return nil
		}
		// Asked again after the upload below failed: the key is new already, and
		// changing it once more would spoil the code the others may have by now.
		removed := len(keep) < len(st.share.Recipients)
		if removed {
			st.share.Key, st.share.Recipients = newShareKey(), keep
		}
		raw, err := sealPayload(st.payload, st.share.Key)
		if err != nil {
			return err
		}
		if removed {
			if err := a.saveShare(st.share); err != nil {
				return err
			}
		}
		a.shares.forget(a, groupID) // if the upload below fails, the worker repeats it
		result := i18n.T("Đã ngừng với %s", email)
		if _, err := a.drive.Update(ctx, st.share.FileID, raw); err != nil {
			if !removed {
				return err
			}
			result = i18n.T("Đã ngừng với %s. Bản mới cho những người còn lại sẽ được tải lên ở lần đồng bộ sau", email)
		}
		a.event(logs.Kind("share"), i18n.T("Ngừng chia sẻ nhóm %s", name), result, true)
		return nil
	})
	if err != nil {
		return ShareInfo{}, err
	}
	return a.ShareInfo(groupID)
}

// ---- receiving ----

func (a *App) JoinShare(code string) error {
	fileID, key, err := vault.DecodeShareCode(code)
	if err != nil {
		return err
	}
	return a.googleFlow(func(ctx context.Context) error {
		if !a.drive.LoggedIn() {
			return errors.New(i18n.T("Hãy đăng nhập Google trước."))
		}
		raw, _, err := a.drive.Download(ctx, fileID) // works at once when the file was picked before
		if errors.Is(err, gdrive.ErrNotFound) {
			if _, err = a.drive.PickFile(ctx, a.browse, fileID); err != nil {
				return err
			}
			raw, _, err = a.drive.Download(ctx, fileID)
		}
		if err != nil {
			return err
		}
		return a.acceptShare(fileID, key, raw)
	})
}

// ImportShareFile is the way in when the Google picker does not offer the file:
// the user downloads it from Drive and opens it here.
func (a *App) ImportShareFile(code string) error {
	fileID, key, err := vault.DecodeShareCode(code)
	if err != nil {
		return err
	}
	path, err := a.ask.open(i18n.T("Chọn file Termipug đã tải từ Google Drive"))
	if err != nil {
		return err
	}
	if path == "" { // nil would be shown as "received"
		return errors.New(i18n.T("Bạn chưa chọn file nào."))
	}
	st, err := os.Stat(path)
	if err != nil || st.Size() > 32<<20 {
		return errors.New(i18n.T("Không đọc được file này."))
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return errors.New(i18n.T("Không đọc được file này."))
	}
	return a.acceptShare(fileID, key, raw)
}

func (a *App) acceptShare(fileID string, key, raw []byte) error {
	p, err := vault.OpenShare(raw, key)
	if err != nil {
		return err
	}
	in := model.Inbox{Meta: model.Meta{ID: fileID}, FileID: fileID, Key: key, Payload: p, FetchedAt: time.Now().UnixMilli()}
	in.Touch()
	err = a.store.Update(func(d *model.Data) error {
		for _, s := range d.Shares {
			if !s.Deleted && s.FileID == fileID {
				return errors.New(i18n.T("Đây là nhóm do chính bạn chia sẻ."))
			}
		}
		for i := range d.Inboxes {
			if d.Inboxes[i].ID == in.ID {
				d.Inboxes[i] = in
				return nil
			}
		}
		d.Inboxes = append(d.Inboxes, in)
		return nil
	})
	if err == nil {
		a.event(logs.Kind("share"), i18n.T("Nhận nhóm %s", p.GroupName), i18n.T("Từ %s", p.Owner), true)
	}
	return err
}

func (a *App) LeaveShare(groupID string) error {
	id := strings.TrimPrefix(groupID, inboxPrefix)
	return a.store.Update(func(d *model.Data) error {
		if in := find(d.Inboxes, id); in != nil {
			in.Deleted = true
			in.Touch()
		}
		return nil
	})
}

// ---- keeping shared groups fresh ----

// shareWorker uploads shared groups after they change and refreshes received
// ones. It runs after a successful sync, so a computer that was off for a while
// does not publish stale data.
type shareWorker struct {
	mu     sync.Mutex
	wake   chan struct{}
	cancel context.CancelFunc
	done   chan struct{}
}

func (w *shareWorker) start(a *App) {
	ctx, cancel := context.WithCancel(a.ctx)
	wake, done := make(chan struct{}, 1), make(chan struct{})
	w.mu.Lock()
	w.wake, w.cancel, w.done = wake, cancel, done
	w.mu.Unlock()
	go func() {
		defer close(done)
		for {
			select {
			case <-ctx.Done():
				return
			case <-wake:
			}
			if a.drive.LoggedIn() {
				a.pushShares(ctx)
				a.pullInboxes(ctx)
			}
		}
	}()
}

func (w *shareWorker) kick() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.wake != nil {
		select {
		case w.wake <- struct{}{}:
		default:
		}
	}
}

func (w *shareWorker) stop() {
	w.mu.Lock()
	cancel, done := w.cancel, w.done
	w.wake, w.cancel, w.done = nil, nil, nil
	w.mu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
}

func (a *App) shareHashFile() string { return filepath.Join(a.localDir, "shares.json") }

func (w *shareWorker) forget(a *App, groupID string) {
	h := loadJSON[map[string]string](a.shareHashFile())
	delete(h, groupID)
	_ = saveJSON(a.shareHashFile(), h)
}

func (a *App) pushShares(ctx context.Context) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	a.mu.Lock()
	if a.googleCancel != nil { // a share change is running and has precedence
		a.pushAgain = true
		a.mu.Unlock()
		return
	}
	a.pushCancel = cancel
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		a.pushCancel = nil
		a.mu.Unlock()
	}()
	if !a.googleMu.TryLock() { // a flow came in between and will kick again
		return
	}
	defer a.googleMu.Unlock()
	var ids []string
	var orphans []model.Share
	_ = a.store.View(func(d *model.Data) error {
		for _, s := range d.Shares {
			switch {
			case s.Deleted:
			case find(d.Groups, s.ID) == nil:
				orphans = append(orphans, s)
			case len(s.Recipients) > 0:
				ids = append(ids, s.ID)
			}
		}
		return nil
	})
	// The group was deleted on one computer while another one shared it. There
	// is nowhere left to stop the sharing by hand.
	for _, s := range orphans {
		if a.dropShare(ctx, s) == nil {
			a.event(logs.Kind("share"), i18n.T("Ngừng chia sẻ một nhóm đã xóa"), i18n.T("Không còn ai xem được"), true)
		}
	}
	hashes := loadJSON[map[string]string](a.shareHashFile())
	if hashes == nil {
		hashes = map[string]string{}
	}
	for _, id := range ids {
		st, err := a.shareState(id)
		if err != nil || !st.exists || ctx.Err() != nil {
			continue
		}
		if err := a.checkOwner(st.share); err != nil {
			a.eventOnce(logs.Kind("share"), "share:"+id, i18n.T("Cập nhật nhóm %s", st.payload.GroupName), err.Error())
			continue
		}
		plain, err := json.Marshal(st.payload)
		if err != nil {
			continue
		}
		sum := sha256.New() // keyed with the share key, so the hash file tells nothing
		sum.Write(st.share.Key)
		sum.Write(plain)
		hash := hex.EncodeToString(sum.Sum(nil))
		if hashes[id] == hash {
			continue
		}
		raw, err := sealPayload(st.payload, st.share.Key)
		if err != nil {
			continue
		}
		if _, err := a.drive.Update(ctx, st.share.FileID, raw); err != nil {
			if ctx.Err() == nil && !errors.Is(err, gdrive.ErrOffline) {
				a.eventOnce(logs.Kind("share"), "share:"+id, i18n.T("Cập nhật nhóm %s", st.payload.GroupName), err.Error())
			}
			continue
		}
		a.eventOnce(logs.Kind("share"), "share:"+id, i18n.T("Cập nhật nhóm %s", st.payload.GroupName), "")
		hashes[id] = hash
		_ = saveJSON(a.shareHashFile(), hashes)
	}
}

func (a *App) pullInboxes(ctx context.Context) {
	var list []model.Inbox
	_ = a.store.View(func(d *model.Data) error {
		for _, in := range d.Inboxes {
			if !in.Deleted {
				list = append(list, in)
			}
		}
		return nil
	})
	for _, in := range list {
		account := a.drive.Email()
		raw, _, err := a.drive.Download(ctx, in.FileID)
		if a.drive.Email() != account {
			return // the answer says nothing about the account used now
		}
		if errors.Is(err, gdrive.ErrNotFound) {
			// Either sharing stopped, or this group came from a file the app may
			// not read again. Only drop it when the app had read it from Drive.
			if a.inboxSeen(in.ID) {
				_ = a.LeaveShare(in.ID)
				a.event(logs.Kind("share"), i18n.T("Nhóm %s", in.Payload.GroupName), i18n.T("%s đã ngừng chia sẻ", in.Payload.Owner), false)
			}
			continue
		}
		if err != nil {
			continue
		}
		a.markInboxSeen(in.ID)
		p, err := vault.OpenShare(raw, in.Key)
		if err != nil {
			a.eventOnce(logs.Kind("share"), "inbox:"+in.ID, i18n.T("Nhóm %s", in.Payload.GroupName), i18n.T("Cần mã chia sẻ mới từ %s", in.Payload.Owner))
			continue
		}
		a.eventOnce(logs.Kind("share"), "inbox:"+in.ID, i18n.T("Nhóm %s", in.Payload.GroupName), "")
		if reflect.DeepEqual(p, in.Payload) {
			continue
		}
		_ = a.store.Update(func(d *model.Data) error {
			if cur := find(d.Inboxes, in.ID); cur != nil {
				cur.Payload, cur.FetchedAt = p, time.Now().UnixMilli()
				cur.Touch()
			}
			return nil
		})
	}
}

func (a *App) inboxFile() string { return filepath.Join(a.localDir, "inboxes.json") }

// seenKey belongs to one Google account: another one gets "not found" for
// every group the first one received, which does not mean sharing stopped.
func (a *App) seenKey(id string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(a.drive.Email()) + "\n" + id))
	return hex.EncodeToString(sum[:])
}

func (a *App) inboxSeen(id string) bool {
	return loadJSON[map[string]bool](a.inboxFile())[a.seenKey(id)]
}

func (a *App) markInboxSeen(id string) {
	id = a.seenKey(id)
	m := loadJSON[map[string]bool](a.inboxFile())
	if m[id] {
		return
	}
	if m == nil {
		m = map[string]bool{}
	}
	m[id] = true
	_ = saveJSON(a.inboxFile(), m)
}
