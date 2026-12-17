package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/runtime"

	"termipug/internal/gdrive"
	"termipug/internal/i18n"
	"termipug/internal/keystore"
	"termipug/internal/logs"
	"termipug/internal/model"
	"termipug/internal/rdp"
	"termipug/internal/vault"
)

const version = "1.0.0"

// DPAPI entropy strings keep the protected files from being swapped.
const (
	entropyVault  = "termipug/vault-key/v1"
	entropyGoogle = "termipug/google-token/v1"
)

// App is the object bound to the frontend. Its methods are grouped by file:
// hosts, keys, sessions, logs/settings and Google.
type App struct {
	ctx      context.Context
	dataDir  string // vault and backups
	localDir string // things that never leave this computer

	store *vault.Store
	drive *gdrive.Client // nil when the folder cannot be used
	emit  func(name string, data ...any)
	ask   dialogs
	// browse opens a URL in the user's browser.
	browse func(url string)
	// booting is closed when startup is done; nil in tests.
	booting chan struct{}

	// life is held while the vault is being opened or closed, so the two never
	// overlap. Nothing that closeVault waits for may take it: a Google flow, the
	// Syncer, the share worker.
	life sync.Mutex

	mu       sync.Mutex
	unlocked bool // between opened and closeVault
	log      *logs.Log
	syncer   *gdrive.Syncer
	sync     gdrive.State
	sessions map[string]*liveSession
	lastUsed map[string]int64
	machPass string           // passphrase of the machine key, memory only
	noted    map[string]noted // last background problem logged per subject

	lang string // see app_lang.go

	revisions map[string]string // of group files, see groupNews

	checking sync.Mutex // one round of CheckHosts at a time

	importing []byte // the file chosen by PickImport, still encrypted; guarded by mu

	startRDP func(rdp.Target) (rdpWindow, error) // replaceable in tests
	rdpMu    sync.Mutex                          // held while a window is opened
	rdpOpen  map[string]*openRDP                 // by host id; guarded by rdpMu

	history      []HistoryEntry // commands for suggestions, oldest first
	historyKey   []byte
	historyTimer *time.Timer // set while something waits to be saved
	historyMu    sync.Mutex  // held while the file is written

	tunnels *tunnels

	googleMu     sync.Mutex         // one browser flow or share change at a time
	googleCancel context.CancelFunc // of the user's flow, nil when there is none; guarded by mu
	pushCancel   context.CancelFunc // of a background upload; guarded by mu
	pushAgain    bool               // an upload gave way to a flow; guarded by mu
	shares       shareWorker
}

// dialogs are the native file pickers, replaceable in tests. An empty path
// means the user cancelled.
type dialogs struct {
	open func(title string) (string, error)
	save func(title, name string) (string, error)
	// folder picks one that exists.
	folder func(title string) (string, error)
	files  func(title string) ([]string, error)
}

func NewApp() *App {
	dataDir, localDir := appDirs()
	a := newApp(dataDir, localDir)
	a.booting = make(chan struct{})
	return a
}

func appDirs() (data, local string) {
	if home := os.Getenv("TERMIPUG_HOME"); home != "" {
		return filepath.Join(home, "data"), filepath.Join(home, "local")
	}
	cfg, err := os.UserConfigDir()
	if err != nil {
		cfg = "."
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		cache = cfg
	}
	return filepath.Join(cfg, "Termipug"), filepath.Join(cache, "Termipug")
}

func newApp(dataDir, localDir string) *App {
	a := &App{
		ctx:       context.Background(),
		dataDir:   dataDir,
		localDir:  localDir,
		store:     vault.New(dataDir),
		emit:      func(string, ...any) {},
		browse:    func(string) {},
		sessions:  map[string]*liveSession{},
		noted:     map[string]noted{},
		revisions: map[string]string{},
		startRDP:  startRDP,
		rdpOpen:   map[string]*openRDP{},
		tunnels:   newTunnels(),
		sync:      gdrive.State{State: "off"},
	}
	a.lastUsed = loadJSON[map[string]int64](a.usageFile())
	if a.lastUsed == nil {
		a.lastUsed = map[string]int64{}
	}
	a.lang = a.loadLang()
	a.drive, _ = gdrive.New(filepath.Join(localDir, "google"),
		func(b []byte) ([]byte, error) { return keystore.Protect(b, entropyGoogle) },
		func(b []byte) ([]byte, error) { return keystore.Unprotect(b, entropyGoogle) })
	gdrive.IsDifferentVault = func(err error) bool { return errors.Is(err, vault.ErrDifferentVault) }
	a.store.OnChange(a.vaultChanged)
	return a
}

func (a *App) startup(ctx context.Context) {
	defer close(a.booting)
	a.ctx = ctx
	a.emit = func(name string, data ...any) { runtime.EventsEmit(ctx, name, data...) }
	a.browse = func(url string) { runtime.BrowserOpenURL(ctx, url) }
	a.ask = dialogs{
		open: func(title string) (string, error) {
			return runtime.OpenFileDialog(ctx, runtime.OpenDialogOptions{Title: title, ShowHiddenFiles: true})
		},
		save: func(title, name string) (string, error) {
			return runtime.SaveFileDialog(ctx, runtime.SaveDialogOptions{Title: title, DefaultFilename: name})
		},
		files: func(title string) ([]string, error) {
			return runtime.OpenMultipleFilesDialog(ctx, runtime.OpenDialogOptions{Title: title, ShowHiddenFiles: true})
		},
		folder: func(title string) (string, error) {
			return runtime.OpenDirectoryDialog(ctx, runtime.OpenDialogOptions{Title: title, CanCreateDirectories: true})
		},
	}
	a.unlockRemembered()
}

func (a *App) domReady(context.Context) {}

func (a *App) shutdown(context.Context) { a.closeVault() }

// Ready is called by the frontend right after its first useful paint. With
// TERMIPUG_BENCH set to a file path, it records that moment for scripts/bench.ps1.
func (a *App) Ready() {
	if p := os.Getenv("TERMIPUG_BENCH"); p != "" {
		_ = os.WriteFile(p, []byte(strconv.FormatInt(time.Now().UnixMilli(), 10)), 0o600)
	}
}

type Status struct {
	State   string       `json:"state"` // new, locked, open
	Sync    gdrive.State `json:"sync"`
	Google  bool         `json:"google"` // an OAuth client is built in
	Version string       `json:"version"`
	Lang    string       `json:"lang"` // vi, en, or empty when not chosen yet
}

// Status is the first call of the frontend. Wails runs startup next to the
// loading of the page, so it waits: otherwise a remembered computer could be
// asked for the password while the vault is just being opened.
func (a *App) Status() Status {
	if a.booting != nil {
		<-a.booting
	}
	st := Status{State: "new", Version: version, Google: a.drive != nil && a.drive.Configured()}
	if a.store.IsOpen() {
		st.State = "open"
	} else if a.store.Exists() {
		st.State = "locked"
	}
	a.mu.Lock()
	st.Sync, st.Lang = a.sync, a.lang
	a.mu.Unlock()
	return st
}

// ---- unlocking ----

func (a *App) CreateVault(password string, remember bool) (string, error) {
	if len([]rune(password)) < 8 {
		return "", errors.New(i18n.T("Mật khẩu chính cần ít nhất 8 ký tự."))
	}
	a.life.Lock()
	defer a.life.Unlock()
	code, err := a.store.Create(password)
	if err != nil {
		return "", err
	}
	a.opened()
	a.rememberOrLog(remember) // the code is shown only now, so nothing may hide it
	return code, nil
}

func (a *App) Unlock(secret string, recovery, remember bool) error {
	a.life.Lock()
	defer a.life.Unlock()
	var err error
	if recovery {
		err = a.store.UnlockRecovery(secret)
	} else {
		err = a.store.UnlockPassword(secret)
	}
	if err != nil {
		return err
	}
	a.opened()
	a.rememberOrLog(remember)
	return nil
}

// rememberOrLog is for when the vault is open already: failing to remember
// this computer is no reason to keep the user out. The settings show the truth.
func (a *App) rememberOrLog(on bool) {
	if err := a.setRemember(on); err != nil {
		a.event(logs.Kind("vault"), i18n.T("Nhớ trên máy này"), err.Error(), false)
	}
}

func (a *App) unlockRemembered() {
	a.life.Lock()
	defer a.life.Unlock()
	blob, err := os.ReadFile(a.rememberFile())
	if err != nil || !a.store.Exists() {
		return
	}
	dek, err := keystore.Unprotect(blob, entropyVault)
	if err != nil {
		return
	}
	if a.store.UnlockKey(dek) == nil {
		a.opened()
	}
	clear(dek)
}

// Lock closes everything and forgets this computer, so the master password is
// needed next time.
func (a *App) Lock() error {
	a.life.Lock()
	defer a.life.Unlock()
	a.closeLocked() // first: a running LinkForeign writes the remembered key again
	return a.setRemember(false)
}

func (a *App) remembered() bool {
	_, err := os.Stat(a.rememberFile())
	return err == nil
}

// secondInstance brings this window forward when the app is started again: two
// processes must not write the same vault.
func (a *App) secondInstance(options.SecondInstanceData) {
	runtime.WindowUnminimise(a.ctx)
	runtime.Show(a.ctx)
}

func (a *App) SetRemember(on bool) error {
	a.life.Lock()
	defer a.life.Unlock()
	return a.setRemember(on)
}

func (a *App) setRemember(on bool) error {
	if !on {
		if err := os.Remove(a.rememberFile()); err != nil && !os.IsNotExist(err) {
			return errors.New(i18n.T("Không xóa được khóa đã nhớ trên máy này: %v", err))
		}
		return nil
	}
	dek, err := a.store.ExportKey()
	if err != nil {
		return err
	}
	defer clear(dek)
	blob, err := keystore.Protect(dek, entropyVault)
	if err != nil {
		return err
	}
	return writeFile(a.rememberFile(), blob)
}

func (a *App) ChangePassword(oldPassword, newPassword string) error {
	if len([]rune(newPassword)) < 8 {
		return errors.New(i18n.T("Mật khẩu chính mới cần ít nhất 8 ký tự."))
	}
	if err := a.store.VerifyPassword(oldPassword); err != nil {
		return err
	}
	if err := a.store.ChangePassword(newPassword); err != nil {
		return err
	}
	a.event(logs.Kind("vault"), i18n.T("Đổi mật khẩu chính"), i18n.T("Đã đổi"), true)
	return nil
}

func (a *App) NewRecoveryCode(password string) (string, error) {
	if err := a.store.VerifyPassword(password); err != nil {
		return "", err
	}
	code, err := a.store.NewRecoveryCode()
	if err == nil {
		a.event(logs.Kind("vault"), i18n.T("Tạo mã khôi phục mới"), i18n.T("Mã cũ không dùng được nữa"), true)
	}
	return code, err
}

func (a *App) SaveRecoveryFile(code string) error {
	path, err := a.ask.save(i18n.T("Lưu mã khôi phục"), i18n.T("termipug-ma-khoi-phuc.txt"))
	if err != nil || path == "" {
		return err
	}
	text := i18n.T("Mã khôi phục Termipug\r\n\r\n%s\r\n\r\nAi có mã này và file vault.tpv đều mở được danh sách VPS của bạn. Hãy cất ở nơi an toàn.\r\n", code)
	return os.WriteFile(path, []byte(text), 0o600)
}

// opened starts everything that needs an open vault. The caller holds life.
// Unlocking twice, as after a double click, starts nothing a second time.
func (a *App) opened() {
	a.mu.Lock()
	again := a.unlocked
	a.unlocked = true
	a.mu.Unlock()
	if again {
		return
	}
	if key, err := a.logsKey(); err == nil {
		a.loadHistory(key)
		a.loadTunnels(key)
		if l, err := logs.Open(filepath.Join(a.localDir, "logs"), key); err == nil {
			a.mu.Lock()
			a.log = l
			a.mu.Unlock()
			keep := a.settings().LogKeepDays // read now: a locked vault gives the default
			go func() { _ = l.Prune(keep) }()
		}
	}
	a.markPersonalKey() // before anything can be shared
	if a.drive != nil {
		s := gdrive.NewSyncer(a.drive, syncStore{a.store, a}, a.syncChanged)
		a.mu.Lock()
		a.syncer = s
		a.mu.Unlock()
		s.Start()
		a.shares.start(a)
	}
}

func (a *App) closeVault() {
	a.life.Lock()
	defer a.life.Unlock()
	a.closeLocked()
}

// closeLocked ends everything that uses the vault, waits for it and locks the
// vault. The caller holds life.
func (a *App) closeLocked() {
	a.CancelGoogle()
	a.mu.Lock()
	a.unlocked = false
	live := make([]*liveSession, 0, len(a.sessions))
	for _, s := range a.sessions {
		live = append(live, s)
	}
	a.sessions = map[string]*liveSession{}
	s := a.syncer
	a.syncer, a.machPass = nil, ""
	a.mu.Unlock()
	for _, ls := range live {
		ls.close()
	}
	rdp.Forget()
	a.shares.stop()
	if s != nil {
		s.Stop()
	}
	// A cancelled flow may still have to write, such as the key of the logs.
	for !a.googleMu.TryLock() {
		a.CancelGoogle()
		time.Sleep(5 * time.Millisecond)
	}
	defer a.googleMu.Unlock()
	a.mu.Lock()
	l := a.log
	a.log = nil
	a.mu.Unlock()
	if l != nil {
		_ = l.Close()
	}
	a.closeHistory()
	a.closeTunnels()
	a.store.Lock()
}

// syncStore tells the frontend when a sync brought in changes; the vault does
// not report those through OnChange.
type syncStore struct {
	*vault.Store
	app *App
}

func (s syncStore) MergeRemote(raw []byte) (changedLocal, remoteStale bool, err error) {
	changedLocal, remoteStale, err = s.Store.MergeRemote(raw)
	if changedLocal {
		s.app.emit("hosts:changed")
	}
	return changedLocal, remoteStale, err
}

// vaultChanged runs after every successful write to the vault.
func (a *App) vaultChanged() {
	a.emit("hosts:changed")
	a.mu.Lock()
	s := a.syncer
	a.mu.Unlock()
	if s != nil {
		s.Kick()
	}
}

// logsKey returns the random key that encrypts the logs on this computer. It is
// stored sealed under the vault, and re-sealed when the vault changes identity.
func (a *App) logsKey() ([]byte, error) {
	wrap, err := a.store.SubKey("logs")
	if err != nil {
		return nil, err
	}
	return loadSealedKey(filepath.Join(a.localDir, "logs.key"), wrap)
}

func (a *App) rememberFile() string { return filepath.Join(a.localDir, "machine.key") }
func (a *App) usageFile() string    { return filepath.Join(a.localDir, "usage.json") }

func (a *App) settings() model.Settings {
	s := model.DefaultSettings()
	_ = a.store.View(func(d *model.Data) error {
		if d.Settings.FontSize > 0 {
			s = d.Settings
		}
		return nil
	})
	return s
}

func (a *App) event(kind logs.Kind, title, result string, ok bool) {
	a.mu.Lock()
	l := a.log
	a.mu.Unlock()
	if l != nil {
		_ = l.Event(kind, title, result, ok)
	}
}

// noted is a problem logged by eventOnce and the language it is in.
type noted struct{ lang, text string }

// eventOnce is for problems found by background work that repeats: the same
// one is logged a single time until it changes or clears. key names the
// subject and does not change with the language; title is shown.
//
// The text cannot tell whether a problem is the same after the language has
// changed, as it comes back in other words; then it counts as the same.
func (a *App) eventOnce(kind logs.Kind, key, title, problem string) {
	lang := i18n.Lang()
	a.mu.Lock()
	prev, had := a.noted[key]
	same := prev.text == problem || had && prev.lang != lang && problem != ""
	if problem == "" {
		delete(a.noted, key)
	} else {
		a.noted[key] = noted{lang, problem}
	}
	a.mu.Unlock()
	if !same && problem != "" {
		a.event(kind, title, problem, false)
	}
}

func (a *App) OpenDataFolder() error {
	if err := os.MkdirAll(a.dataDir, 0o700); err != nil {
		return err
	}
	return exec.Command("explorer.exe", a.dataDir).Start()
}

// instanceID is one per data folder.
func (a *App) instanceID() string {
	sum := sha256.Sum256([]byte(strings.ToLower(a.dataDir)))
	return "termipug-" + hex.EncodeToString(sum[:8])
}
