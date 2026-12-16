package gdrive

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// machine is one computer with Termipug on it.
type machine struct {
	*Syncer
	t     *testing.T
	dir   string
	c     *Client
	net   *network
	vault *fakeVault

	mu     sync.Mutex
	states []State
}

func newMachine(t *testing.T, g *fakeGoogle, vaultID string) *machine {
	t.Helper()
	m := &machine{t: t, dir: t.TempDir(), vault: newFakeVault(vaultID)}
	m.c, m.net = newTestClient(t, g, m.dir)
	login(t, g, m.c, alice)
	m.restart()
	return m
}

// restart makes a new Syncer on the same folder, as after closing the app.
func (m *machine) restart() {
	m.Syncer = NewSyncer(m.c, m.vault, func(s State) {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.states = append(m.states, s)
	})
	m.interval, m.retry, m.debounce = time.Hour, 20*time.Millisecond, 10*time.Millisecond
	m.vault.set(func() { m.vault.onChange = m.Kick })
}

func (m *machine) last() State {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.states) == 0 {
		return State{}
	}
	return m.states[len(m.states)-1]
}

func (m *machine) sync() {
	m.t.Helper()
	if err := m.SyncNow(m.t.Context()); err != nil {
		m.t.Fatalf("sync: %v", err)
	}
	if s := m.last(); s.State != StateIdle || s.LastSync == 0 || s.Email != alice || s.Message != "" {
		m.t.Fatalf("state after sync: %+v", s)
	}
}

func (m *machine) fails(want error, state string) {
	m.t.Helper()
	err := m.SyncNow(m.t.Context())
	if err == nil || want != nil && !errors.Is(err, want) {
		m.t.Fatalf("sync: %v, want %v", err, want)
	}
	noSecrets(m.t, err)
	s := m.last()
	if s.State != state || state != StateOff && s.Message == "" {
		m.t.Fatalf("state %+v, want %s", s, state)
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("never happened: " + what)
		}
	}
}

func writes(g *fakeGoogle) int { return g.count("UPLOAD") }

func TestStateJSON(t *testing.T) {
	b, _ := json.Marshal(State{State: StateOff})
	if string(b) != `{"state":"off","email":"","lastSync":0,"message":""}` {
		t.Error(string(b))
	}
}

func TestTwoMachines(t *testing.T) {
	g := newFakeGoogle(t)
	a, b := newMachine(t, g, "v1"), newMachine(t, g, "v1")
	a.vault.put("x", "1")
	a.sync()
	if fs := g.vaults(); len(fs) != 1 || fs[0].name != "Termipug vault.tpv" {
		t.Fatal("vault file not created")
	}
	b.sync()
	if b.vault.get("x") != "1" || len(g.vaults()) != 1 {
		t.Fatal("b did not receive the data")
	}
	// Both edit, different records and the same one.
	a.vault.put("a", "from a")
	a.vault.put("x", "older")
	b.vault.put("b", "from b")
	b.vault.put("x", "newer")
	a.sync()
	b.sync()
	a.sync()
	for _, m := range []*machine{a, b} {
		if m.vault.get("a") != "from a" || m.vault.get("b") != "from b" || m.vault.get("x") != "newer" {
			t.Errorf("%v", m.vault.items)
		}
	}
	// Settled: more cycles neither upload nor download.
	n, d := writes(g), g.count("MEDIA")
	for range 3 {
		a.sync()
		b.sync()
	}
	if writes(g) != n || g.count("MEDIA") != d {
		t.Errorf("idle cycles wrote %d and read %d times", writes(g)-n, g.count("MEDIA")-d)
	}
}

func TestNothingToDoAfterRestart(t *testing.T) {
	g := newFakeGoogle(t)
	a := newMachine(t, g, "v1")
	a.vault.put("x", "1")
	a.sync()
	a.restart()
	n := g.count("MEDIA") + writes(g)
	at := a.rec.LastSync
	a.net.down.Store(true)
	a.fails(ErrOffline, StateOffline)
	if at == 0 || a.last().LastSync != at {
		t.Error("last sync time forgotten")
	}
	a.net.down.Store(false)
	a.sync()
	if g.count("MEDIA")+writes(g) != n {
		t.Error("transferred although nothing changed")
	}
	raw, err := os.ReadFile(filepath.Join(a.dir, syncFile))
	if err != nil || bytes.Contains(raw, []byte("REFRESH-")) {
		t.Error(err, string(raw))
	}
}

// hookOnce runs fn when the n-th request matching ok arrives or was handled.
func hookOnce(n int32, ok func(*http.Request) bool, fn func()) func(*http.Request) {
	var seen atomic.Int32
	return func(r *http.Request) {
		if ok(r) && seen.Add(1) == n {
			fn()
		}
	}
}

func isUpdate(r *http.Request) bool { return r.Method == "PATCH" }

// isStat matches GET of one file's metadata.
func isStat(r *http.Request) bool {
	return r.Method == "GET" && strings.Contains(r.URL.Path, "/files/file-") && r.URL.Query().Get("alt") == ""
}

// b uploads at the worst moments of a's cycle; nothing may be lost.
func TestRaces(t *testing.T) {
	for name, install := range map[string]func(g *fakeGoogle, bSyncs func()){
		// Requests of a after its edit: list, stat+media (download), stat, patch, stat.
		"after download, before stat": func(g *fakeGoogle, b func()) {
			g.after = hookOnce(1, func(r *http.Request) bool { return r.URL.Query().Get("alt") == "media" }, b)
		},
		"between stat and update": func(g *fakeGoogle, b func()) {
			g.after = hookOnce(2, isStat, b)
		},
		"right after update": func(g *fakeGoogle, b func()) {
			g.after = hookOnce(1, isUpdate, b)
		},
	} {
		t.Run(name, func(t *testing.T) {
			g := newFakeGoogle(t)
			a, b := newMachine(t, g, "v1"), newMachine(t, g, "v1")
			a.vault.put("x", "1")
			a.sync()
			b.sync()
			a.vault.put("a", "from a")
			b.vault.put("b", "from b")
			fired := false
			g.set(func() {
				install(g, func() {
					fired = true
					g.set(func() { g.after = nil })
					if err := b.SyncNow(t.Context()); err != nil {
						t.Error(err)
					}
				})
			})
			a.sync()
			if !fired {
				t.Fatal("race did not happen")
			}
			if name == "right after update" && a.vault.get("b") != "from b" {
				t.Error("overtaken upload not noticed in the same cycle")
			}
			b.sync()
			a.sync()
			for _, get := range []func(string) string{a.vault.get, b.vault.get, g.value} {
				if get("a") != "from a" || get("b") != "from b" {
					t.Errorf("lost an edit: a=%q b=%q", get("a"), get("b"))
				}
			}
			n := writes(g)
			a.sync()
			b.sync()
			if writes(g) != n {
				t.Error("still uploading")
			}
		})
	}
}

// The remote file changes before every single upload: give up, do not spin.
func TestContentionIsBounded(t *testing.T) {
	g := newFakeGoogle(t)
	a := newMachine(t, g, "v1")
	a.vault.put("x", "1")
	a.sync()
	a.vault.put("x", "2")
	g.set(func() {
		g.after = func(r *http.Request) {
			if r.URL.Query().Get("alt") == "media" {
				g.set(func() { f := g.files[0]; f.revs = append(f.revs, f.revs[0]) })
			}
		}
	})
	n := g.count("UPLOAD PATCH")
	a.fails(errContended, StateError)
	if g.count("UPLOAD PATCH") != n || g.count("MEDIA") > maxRounds {
		t.Error("overwrote or kept spinning")
	}
	g.set(func() { g.after = nil })
	a.sync()
	if g.value("x") != "2" {
		t.Error("not uploaded later")
	}
}

// The user edits while MergeRemote has just changed the local file.
func TestEditDuringMergeIsUploaded(t *testing.T) {
	g := newFakeGoogle(t)
	a, b := newMachine(t, g, "v1"), newMachine(t, g, "v1")
	a.vault.put("x", "1")
	a.sync()
	var once sync.Once
	b.vault.merging = func() { once.Do(func() { b.vault.put("late", "edit") }) }
	b.sync()
	if g.value("late") != "edit" {
		t.Error("edit taken for synced")
	}
}

func TestOfflineThenBack(t *testing.T) {
	g := newFakeGoogle(t)
	a, b := newMachine(t, g, "v1"), newMachine(t, g, "v1")
	a.vault.put("x", "1")
	a.sync()
	a.net.down.Store(true)
	a.Start()
	defer a.Stop()
	eventually(t, "offline", func() bool { return a.last().State == StateOffline })
	a.vault.put("off", "made offline")
	b.vault.put("b", "meanwhile")
	b.sync()
	a.net.down.Store(false)
	eventually(t, "recovery without a kick", func() bool { return g.value("off") == "made offline" && a.last().State == StateIdle })
	if a.vault.get("b") != "meanwhile" {
		t.Error("missed the remote edit")
	}
}

func TestKickAfterEditAndNoLoop(t *testing.T) {
	g := newFakeGoogle(t)
	a, b := newMachine(t, g, "v1"), newMachine(t, g, "v1")
	for _, m := range []*machine{a, b} {
		m.interval = 15 * time.Millisecond // poll quickly to expose loops
		m.Start()
		defer m.Stop()
	}
	for _, v := range []string{"1", "2", "3"} {
		a.vault.put("x", v)
	}
	b.vault.put("y", "1")
	settled := func() bool {
		return g.value("x") == "3" && g.value("y") == "1" && b.vault.get("x") == "3" && a.vault.get("y") == "1"
	}
	eventually(t, "both machines equal", settled)
	time.Sleep(100 * time.Millisecond)
	n, d := writes(g), g.count("MEDIA")
	time.Sleep(200 * time.Millisecond)
	if writes(g) != n || g.count("MEDIA") != d {
		t.Errorf("endless sync: %d writes, %d reads", writes(g)-n, g.count("MEDIA")-d)
	}
}

// Kicks caused by our own merge end without a single request.
func TestOwnMergeKickIsFree(t *testing.T) {
	g := newFakeGoogle(t)
	a, b := newMachine(t, g, "v1"), newMachine(t, g, "v1")
	a.vault.put("x", "1")
	a.sync()
	b.Start()
	defer b.Stop()
	eventually(t, "b synced", func() bool { return b.vault.get("x") == "1" && b.last().State == StateIdle })
	n := g.count("")
	time.Sleep(60 * time.Millisecond)
	b.Kick()
	time.Sleep(60 * time.Millisecond)
	if g.count("") != n {
		t.Errorf("%d needless requests", g.count("")-n)
	}
}

func TestForeignVaultIsNotTouched(t *testing.T) {
	g := newFakeGoogle(t)
	a, b := newMachine(t, g, "v1"), newMachine(t, g, "v2")
	a.vault.put("x", "1")
	a.sync()
	b.vault.put("y", "2")
	n := writes(g)
	for range 2 {
		b.fails(errForeign, StateForeign)
	}
	if writes(g) != n || len(g.vaults()) != 1 {
		t.Fatal("uploaded over or beside a foreign vault")
	}
	// vault.AdoptForeign: the local vault takes over the ID of the one in
	// Drive and keeps its data.
	b.vault.set(func() { b.vault.id = "v1" })
	b.sync()
	a.sync()
	if b.vault.get("x") != "1" || a.vault.get("y") != "2" || len(g.vaults()) != 1 {
		t.Error("linked vaults do not share their data")
	}
}

// The local vault was replaced by a new one while file id and revision are
// still remembered: the old vault in Drive must survive.
func TestReplacedLocalVaultIsForeign(t *testing.T) {
	g := newFakeGoogle(t)
	a := newMachine(t, g, "v1")
	a.vault.put("x", "1")
	a.sync()
	a.vault = newFakeVault("v2")
	a.restart()
	a.fails(errForeign, StateForeign)
	if g.value("x") != "1" || a.last().LastSync != 0 {
		t.Error("foreign vault overwritten or sync time of another vault shown")
	}
}

// The user put back an older vault.tpv: it must not replace newer data.
func TestRestoredBackupMergesFirst(t *testing.T) {
	g := newFakeGoogle(t)
	a := newMachine(t, g, "v1")
	a.vault.put("x", "old")
	old := a.vault.items["x"]
	a.vault.put("x", "new")
	a.sync()
	a.vault.set(func() { a.vault.items = map[string]entry{"x": old}; a.vault.nonce = "backup" })
	a.sync()
	if g.value("x") != "new" || a.vault.get("x") != "new" {
		t.Errorf("drive %q, local %q", g.value("x"), a.vault.get("x"))
	}
}

func TestUnreadableRemoteIsKept(t *testing.T) {
	g := newFakeGoogle(t)
	a := newMachine(t, g, "v1")
	a.vault.put("x", "1")
	g.set(func() { g.add("damaged-1", "v", alice, vaultTag, []byte("???")) })
	a.fails(errFakeCorrupt, StateError)
	if fs := g.vaults(); len(fs) != 1 || len(fs[0].revs) != 1 || writes(g) != 0 {
		t.Error("unreadable file was replaced")
	}
}

func TestRevokedToken(t *testing.T) {
	g := newFakeGoogle(t)
	a := newMachine(t, g, "v1")
	a.vault.put("x", "1")
	a.sync()
	g.set(func() { g.revokeAll(alice) })
	a.vault.put("x", "2")
	a.fails(ErrRevoked, StateError)
	if s := a.last(); s.Email != alice || !strings.Contains(s.Message, "đăng nhập Google lại") {
		t.Errorf("%+v", s)
	}
	login(t, g, a.c, alice)
	a.sync()
	if g.value("x") != "2" {
		t.Error("edit not uploaded after login")
	}
}

func TestRemoteFileGone(t *testing.T) {
	for name, remove := range map[string]func(g *fakeGoogle){
		"trashed": func(g *fakeGoogle) { g.files[0].trashed = true },
		"deleted": func(g *fakeGoogle) { g.files = nil },
	} {
		t.Run(name, func(t *testing.T) {
			g := newFakeGoogle(t)
			a, b := newMachine(t, g, "v1"), newMachine(t, g, "v1")
			a.vault.put("x", "1")
			a.sync()
			b.sync()
			g.set(func() { remove(g) })
			b.vault.put("b", "2")
			b.sync()
			a.sync()
			if len(g.vaults()) != 1 || g.value("x") != "1" || g.value("b") != "2" || a.vault.get("b") != "2" {
				t.Error("no common new file", len(g.vaults()))
			}
		})
		t.Run(name+" during the cycle", func(t *testing.T) {
			g := newFakeGoogle(t)
			a := newMachine(t, g, "v1")
			a.vault.put("x", "1")
			a.sync()
			a.vault.put("x", "2")
			g.set(func() {
				g.after = hookOnce(2, isStat, func() { g.set(func() { remove(g) }) })
			})
			a.sync()
			if g.value("x") != "2" || len(g.vaults()) != 1 {
				t.Error("not uploaded to a new file")
			}
		})
	}
}

// Both machines find nothing and create a file at the same time.
func TestSimultaneousCreateConverges(t *testing.T) {
	g := newFakeGoogle(t)
	a, b := newMachine(t, g, "v1"), newMachine(t, g, "v1")
	a.vault.put("a", "1")
	b.vault.put("b", "2")
	g.set(func() {
		g.after = hookOnce(1, func(r *http.Request) bool { return strings.HasSuffix(r.URL.Path, "/generateIds") }, func() {
			g.set(func() { g.after = nil })
			if err := b.SyncNow(t.Context()); err != nil {
				t.Error(err)
			}
		})
	})
	a.sync()
	b.sync()
	if n := len(g.vaults()); n != 2 {
		t.Fatalf("%d files, the race did not happen", n)
	}
	if a.rec.FileID != b.rec.FileID || a.vault.get("b") != "2" || b.vault.get("a") != "1" {
		t.Error("machines use different files")
	}
}

// Search does not list the file yet, but its id is known.
func TestSearchLag(t *testing.T) {
	g := newFakeGoogle(t)
	a := newMachine(t, g, "v1")
	a.vault.put("x", "1")
	a.sync()
	g.set(func() {
		g.before = func(w http.ResponseWriter, r *http.Request) bool {
			if r.URL.Path != "/drive/v3/files" {
				return false
			}
			w.Write([]byte(`{"files":[]}`))
			return true
		}
	})
	a.vault.put("x", "2")
	a.sync()
	if len(g.vaults()) != 1 || g.value("x") != "2" {
		t.Error("made a second file")
	}
}

func TestOffAndLocked(t *testing.T) {
	g := newFakeGoogle(t)
	a := newMachine(t, g, "v1")
	a.vault.put("x", "1")
	a.vault.set(func() { a.vault.open = false })
	if err := a.SyncNow(t.Context()); err != errVaultLocked || writes(g) != 0 || a.last().State != StateIdle {
		t.Error("locked:", err, a.last())
	}
	a.vault.set(func() { a.vault.open = true })
	a.sync()
	if err := a.c.Logout(t.Context()); err != nil {
		t.Fatal(err)
	}
	a.fails(ErrNotLoggedIn, StateOff)
	if a.last() != (State{State: StateOff}) {
		t.Errorf("%+v", a.last())
	}
}

func TestAccountSwitchStartsFresh(t *testing.T) {
	g := newFakeGoogle(t)
	a := newMachine(t, g, "v1")
	a.vault.put("x", "1")
	a.sync()
	login(t, g, a.c, bob)
	if err := a.SyncNow(t.Context()); err != nil {
		t.Fatal(err)
	}
	fs := g.vaults()
	if len(fs) != 2 || fs[1].owner != bob || a.last().Email != bob {
		t.Error("bob has no vault of his own")
	}
}

func TestStopWaitsAndOrderIsFree(t *testing.T) {
	g := newFakeGoogle(t)
	a := newMachine(t, g, "v1")
	a.Stop()
	a.Kick()
	a.Start()
	a.Start()
	eventually(t, "first sync", func() bool { return a.last().State == StateIdle })
	a.Stop()
	a.Stop()

	// Stop in the middle of a request that never ends.
	arrived := make(chan struct{})
	g.set(func() {
		g.before = func(w http.ResponseWriter, r *http.Request) bool {
			close(arrived)
			<-r.Context().Done()
			return true
		}
	})
	a.Start()
	<-arrived
	a.Stop()
	if s := a.last().State; s != StateIdle {
		t.Errorf("state %q after Stop", s)
	}
	g.set(func() { g.before = nil })
	merges := a.vault.merges
	a.vault.put("x", "1")
	a.Kick()
	time.Sleep(40 * time.Millisecond)
	if a.vault.merges != merges || g.value("x") != "" {
		t.Error("worked after Stop")
	}
	a.Start()
	eventually(t, "sync after restart", func() bool { return g.value("x") == "1" })

	var wg sync.WaitGroup
	for i := range 40 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			switch i % 4 {
			case 0:
				a.Start()
			case 1:
				a.Stop()
			case 2:
				a.Kick()
			default:
				if err := a.SyncNow(t.Context()); err != nil && !errors.Is(err, context.Canceled) {
					t.Error(err)
				}
			}
		}()
	}
	wg.Wait()
	a.Stop()
}

func TestSingleFlight(t *testing.T) {
	g := newFakeGoogle(t)
	a := newMachine(t, g, "v1")
	var now, most atomic.Int32
	g.set(func() {
		g.before = func(http.ResponseWriter, *http.Request) bool {
			if n := now.Add(1); n > most.Load() {
				most.Store(n)
			}
			time.Sleep(time.Millisecond)
			now.Add(-1)
			return false
		}
	})
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			a.vault.put("x", "y")
			if err := a.SyncNow(t.Context()); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if most.Load() != 1 {
		t.Errorf("%d requests at once", most.Load())
	}
	if len(g.vaults()) != 1 {
		t.Error("several files")
	}
}

func TestSafeWord(t *testing.T) {
	rec := httptest.NewRecorder()
	apiError(rec, 403, "ya29.<secret token>")
	if err := driveError(403, rec.Body.Bytes()); strings.Contains(err.Error(), "ya29") {
		t.Error(err)
	}
}
