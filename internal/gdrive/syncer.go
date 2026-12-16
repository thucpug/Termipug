package gdrive

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"termipug/internal/i18n"
)

const syncFile = "gdrive.json"

// Values of State.State.
const (
	StateOff     = "off" // not logged in
	StateIdle    = "idle"
	StateSyncing = "syncing"
	StateOffline = "offline"
	StateError   = "error"
	StateForeign = "foreign" // Drive holds a different vault; nothing is uploaded
)

// State is what the user interface shows about syncing.
type State struct {
	State    string `json:"state"`
	Email    string `json:"email"`
	LastSync int64  `json:"lastSync"` // Unix milliseconds, 0 = never
	Message  string `json:"message"`  // Vietnamese, for offline, error and foreign
}

// VaultStore is the part of vault.Store that the Syncer needs.
type VaultStore interface {
	ID() string
	IsOpen() bool
	// Raw is the encrypted file as it is on disk: equal bytes as long as
	// nothing was written.
	Raw() ([]byte, error)
	// MergeRemote merges another copy of the same vault into this one.
	// remoteStale says that the copy lacks something this vault has.
	MergeRemote(raw []byte) (changedLocal, remoteStale bool, err error)
}

// IsDifferentVault recognises the MergeRemote error for a file that belongs to
// another vault. The app sets it once, before the first NewSyncer:
//
//	gdrive.IsDifferentVault = func(err error) bool { return errors.Is(err, vault.ErrDifferentVault) }
//
// While it is nil such a file is reported as a plain error; it is not
// overwritten either way.
var IsDifferentVault func(error) bool

var (
	errVaultLocked = i18n.Error("Vault đang khóa nên chưa đồng bộ được. Hãy mở khóa rồi thử lại.")
	errForeign     = i18n.Error("Google Drive đang giữ một vault khác. Hãy nhập mật khẩu của vault đó để gộp dữ liệu của hai vault.")
	errContended   = i18n.Error("File vault trên Google Drive đang được máy khác cập nhật. Termipug sẽ tự thử lại sau ít phút.")
)

const (
	maxRounds = 4 // restarts of one cycle when the remote file moves under it
	maxMerges = 5 // repeats of one merge when the user edits during it
)

// syncRecord remembers the last moment at which this computer and Drive held
// the same data. It is valid for one account and one vault only.
type syncRecord struct {
	Email    string `json:"email"`
	VaultID  string `json:"vaultId"`
	FileID   string `json:"fileId"`
	Revision string `json:"revision"`
	Hash     string `json:"hash"` // of the local encrypted file
	LastSync int64  `json:"lastSync"`
}

// Syncer keeps the vault on this computer and the one in Drive equal. Nothing
// is ever lost by racing: an upload follows a merge of the newest remote
// content, and whatever another computer overwrites in the remaining tiny
// window is still in the vault it came from and goes up in its next cycle.
// (Drive v3 has no conditional update that would close the window.)
type Syncer struct {
	c       *Client
	v       VaultStore
	onState func(State)

	interval, retry, debounce time.Duration

	kick chan struct{} // holds at most one pending request

	mu      sync.Mutex // lifecycle: life, running; held by Stop while it waits
	life    context.Context
	endLife context.CancelFunc
	running bool
	active  sync.WaitGroup // the loop and every SyncNow

	turn chan struct{} // semaphore: one cycle at a time; guards the fields below
	rec  syncRecord
	cur  State
	told bool // onState has been called
}

// NewSyncer creates a stopped Syncer. onState is called for every change, one
// call at a time; it may call Kick but not SyncNow or Stop.
func NewSyncer(c *Client, v VaultStore, onState func(State)) *Syncer {
	s := &Syncer{
		c: c, v: v, onState: onState,
		interval: 5 * time.Minute, retry: time.Minute, debounce: 3 * time.Second,
		kick: make(chan struct{}, 1),
		turn: make(chan struct{}, 1),
		cur:  State{State: StateOff},
	}
	s.life, s.endLife = context.WithCancel(context.Background())
	if raw, err := os.ReadFile(s.path()); err == nil {
		// An unreadable record only costs one extra download.
		_ = json.Unmarshal(raw, &s.rec)
	}
	return s
}

func (s *Syncer) path() string { return filepath.Join(s.c.dir, syncFile) }

// Start syncs now and then every five minutes, sooner after Kick or while
// offline. Starting twice is harmless.
func (s *Syncer) Start() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running {
		return
	}
	s.running = true
	s.active.Add(1)
	go s.loop(s.life)
}

// Stop ends the loop and any SyncNow, and returns when they no longer touch
// the vault. The Syncer can be started again.
func (s *Syncer) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.endLife()
	s.active.Wait()
	s.running = false
	s.life, s.endLife = context.WithCancel(context.Background())
}

// Kick asks for a sync soon, after the vault changed. It never blocks.
func (s *Syncer) Kick() {
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

// SyncNow runs a full cycle and returns its error. It works without Start.
func (s *Syncer) SyncNow(ctx context.Context) error {
	s.mu.Lock()
	life := s.life
	s.active.Add(1)
	s.mu.Unlock()
	defer s.active.Done()

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(life, cancel)()
	return s.run(ctx)
}

func (s *Syncer) loop(ctx context.Context) {
	defer s.active.Done()
	for {
		s.drainKick()
		err := s.run(ctx)
		wait := s.interval
		if errors.Is(err, ErrOffline) || errors.Is(err, errContended) || errors.Is(err, errBusy) {
			wait = min(wait, s.retry)
		}
		if !s.wait(ctx, wait) {
			return
		}
	}
}

// wait returns true when the next cycle is due, false when ctx ended.
func (s *Syncer) wait(ctx context.Context, d time.Duration) bool {
	poll := time.NewTimer(d)
	defer poll.Stop()
	for {
		select {
		case <-ctx.Done():
			return false
		case <-poll.C:
			return true
		case <-s.kick:
			if sleepCtx(ctx, s.debounce) != nil {
				return false
			}
			s.drainKick()
			// The vault also reports changes that came from our own
			// merge. Those are known already: no request, no cycle.
			if !s.upToDate(ctx) {
				return ctx.Err() == nil
			}
		}
	}
}

func (s *Syncer) drainKick() {
	select {
	case <-s.kick:
	default:
	}
}

func (s *Syncer) take(ctx context.Context) error {
	select {
	case s.turn <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Syncer) upToDate(ctx context.Context) bool {
	if s.take(ctx) != nil {
		return false
	}
	defer func() { <-s.turn }()
	if s.cur.State != StateIdle || !s.c.LoggedIn() || !s.v.IsOpen() || !s.recordValid() {
		return false
	}
	raw, err := s.v.Raw()
	return err == nil && hash(raw) == s.rec.Hash
}

// run performs one cycle and reports its state.
func (s *Syncer) run(ctx context.Context) error {
	if err := s.take(ctx); err != nil {
		return err
	}
	defer func() { <-s.turn }()
	if err := ctx.Err(); err != nil {
		return err
	}
	if !s.c.Configured() {
		s.set(State{State: StateOff})
		return s.c.cfgErr
	}
	if !s.c.LoggedIn() {
		s.set(State{State: StateOff})
		return ErrNotLoggedIn
	}
	before := s.cur
	if before.State == StateOff {
		before = State{State: StateIdle}
	}
	if !s.v.IsOpen() {
		s.report(before.State, before.Message)
		return errVaultLocked
	}
	s.report(StateSyncing, "")

	err := s.cycle(ctx)
	switch {
	case err == nil:
		s.rec.LastSync = time.Now().UnixMilli()
		s.saveRecord()
		s.report(StateIdle, "")
	case ctx.Err() != nil:
		s.report(before.State, before.Message)
		return ctx.Err()
	case !s.v.IsOpen():
		s.report(before.State, before.Message)
		return errVaultLocked
	case errors.Is(err, ErrNotLoggedIn):
		s.set(State{State: StateOff})
	case errors.Is(err, ErrOffline):
		s.report(StateOffline, i18n.T("Không có mạng hoặc không kết nối được tới Google. Termipug sẽ tự đồng bộ lại khi có mạng."))
	case errors.Is(err, errForeign):
		s.report(StateForeign, err.Error())
	default:
		s.report(StateError, err.Error())
	}
	return err
}

func (s *Syncer) report(state, message string) {
	st := State{State: state, Email: s.c.Email(), Message: message}
	if strings.EqualFold(st.Email, s.rec.Email) && s.rec.VaultID == s.v.ID() {
		st.LastSync = s.rec.LastSync
	}
	s.set(st)
}

func (s *Syncer) set(st State) {
	if s.told && st == s.cur {
		return
	}
	s.cur, s.told = st, true
	if s.onState != nil {
		s.onState(st)
	}
}

func (s *Syncer) cycle(ctx context.Context) error {
	for range maxRounds {
		if done, err := s.round(ctx); done || err != nil {
			return err
		}
	}
	return errContended
}

// round is one attempt. It returns false without an error when the remote
// file moved or vanished under it and everything has to be looked at again.
func (s *Syncer) round(ctx context.Context) (done bool, err error) {
	if !s.recordValid() {
		// Another account or another local vault: what we remember says
		// nothing about it. Trusting it could overwrite foreign data.
		s.rec = syncRecord{Email: s.c.Email(), VaultID: s.v.ID()}
	}
	raw, err := s.v.Raw()
	if err != nil {
		return false, err
	}
	f, err := s.locate(ctx)
	if err != nil {
		return false, err
	}
	if f == nil {
		return s.create(ctx, raw)
	}
	sameFile := f.ID == s.rec.FileID
	edited := sameFile && hash(raw) != s.rec.Hash
	if sameFile && !edited && f.Revision == s.rec.Revision {
		return true, nil
	}

	// Always merge before uploading, even if the revision is the one we saw
	// last: the local file may be an older backup put back by the user.
	data, f, err := s.c.Download(ctx, f.ID)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	m, err := s.merge(data)
	if err != nil {
		return false, err
	}
	if !m.remoteStale && (!edited || m.changedLocal) {
		s.remember(f, m.hash)
		return true, nil
	}

	if raw, err = s.v.Raw(); err != nil {
		return false, err
	}
	now, err := s.c.Stat(ctx, f.ID)
	if errors.Is(err, ErrNotFound) || err == nil && now.Revision != f.Revision {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	up, err := s.c.Update(ctx, f.ID, raw)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	// Somebody may have uploaded right after us.
	now, err = s.c.Stat(ctx, f.ID)
	if errors.Is(err, ErrNotFound) || err == nil && now.Revision != up.Revision {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	s.remember(up, hash(raw))
	return true, nil
}

// locate finds the vault file. Searching every time, and not only when no id
// is remembered, makes two computers that created one file each end up on the
// same one.
func (s *Syncer) locate(ctx context.Context) (*File, error) {
	f, err := s.c.FindVault(ctx)
	if err != nil || f != nil || s.rec.FileID == "" {
		return f, err
	}
	// The search index may lag behind.
	f, err = s.c.Stat(ctx, s.rec.FileID)
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	return f, err
}

func (s *Syncer) create(ctx context.Context, raw []byte) (done bool, err error) {
	f, err := s.c.Create(ctx, VaultFileName, KindVault, raw)
	if err != nil {
		return false, err
	}
	s.remember(f, hash(raw))
	// Another computer may have done the same a moment earlier. Its file is
	// older and wins; ours stays behind, harmless and no longer used.
	first, err := s.c.FindVault(ctx)
	if err != nil {
		return false, err
	}
	return first == nil || first.ID == f.ID, nil
}

type merged struct {
	changedLocal, remoteStale bool
	hash                      string // local file known to equal the remote one; only if !remoteStale
}

// merge repeats MergeRemote until it has nothing left to do. Only then is the
// local file known to hold the same data as the remote one: reading it after a
// merge that changed something could include an edit the user made right then,
// which would be taken for synced and never uploaded.
func (s *Syncer) merge(data []byte) (m merged, err error) {
	for range maxMerges {
		raw, err := s.v.Raw()
		if err != nil {
			return m, err
		}
		changed, stale, err := s.v.MergeRemote(data)
		if err != nil {
			if IsDifferentVault != nil && IsDifferentVault(err) {
				return m, errForeign
			}
			return m, fmt.Errorf("%s: %w", i18n.T("Không đọc được file vault trên Google Drive nên Termipug giữ nguyên file đó"), err)
		}
		m.changedLocal = m.changedLocal || changed
		m.remoteStale = stale
		m.hash = hash(raw)
		if stale || !changed {
			return m, nil
		}
	}
	return m, nil // m.hash is out of date, so the next cycle looks again
}

func (s *Syncer) recordValid() bool {
	return strings.EqualFold(s.rec.Email, s.c.Email()) && s.rec.VaultID == s.v.ID()
}

func (s *Syncer) remember(f *File, localHash string) {
	s.rec.FileID, s.rec.Revision, s.rec.Hash = f.ID, f.Revision, localHash
	s.saveRecord()
}

// saveRecord ignores errors: without the file the next start only does one
// download more than needed.
func (s *Syncer) saveRecord() {
	if raw, err := json.Marshal(s.rec); err == nil {
		_ = writeAtomic(s.path(), raw)
	}
}

func hash(raw []byte) string {
	h := sha256.Sum256(raw)
	return hex.EncodeToString(h[:])
}
