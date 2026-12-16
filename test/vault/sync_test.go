package vault

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"termipug/internal/model"
)

// cloud stands for the file on Google Drive.
type cloud struct{ raw []byte }

// sync does one round of the sync loop and reports what happened.
func (c *cloud) sync(t testing.TB, s *Store) (changedLocal, uploaded bool) {
	t.Helper()
	changedLocal, stale, err := s.MergeRemote(c.raw)
	must(t, err)
	if stale {
		c.raw, err = s.Raw()
		must(t, err)
	}
	// After one round this machine and the cloud agree.
	again, stale2, err := s.MergeRemote(c.raw)
	must(t, err)
	if again || stale2 {
		t.Fatalf("not settled after one round: changedLocal %v, remoteStale %v", again, stale2)
	}
	return changedLocal, stale
}

func twoMachines(t testing.TB) (a, b *Store, c *cloud) {
	t.Helper()
	a, _, _ = created(t)
	raw, err := a.Raw()
	must(t, err)
	b = newStore(t.TempDir())
	must(t, b.Install(raw))
	must(t, b.UnlockPassword(testPassword))
	return a, b, &cloud{raw}
}

func assertSame(t testing.TB, a, b *Store) {
	t.Helper()
	x, y := normalize(snapshot(t, a)), normalize(snapshot(t, b))
	if !bytes.Equal(canonical(x), canonical(y)) {
		t.Fatalf("machines differ:\n%s\n%s", canonical(x), canonical(y))
	}
}

func TestInstall(t *testing.T) {
	a, _, _ := created(t)
	addHost(t, a, "h1")
	raw, err := a.Raw()
	must(t, err)
	b := newStore(t.TempDir())
	bad := bytes.Clone(raw)
	bad[len(bad)/2] ^= 1
	if err := b.Install(bad); !errors.Is(err, ErrCorrupt) || b.Exists() {
		t.Fatalf("damaged download: %v", err)
	}
	must(t, b.Install(raw))
	if b.IsOpen() || b.ID() != a.ID() {
		t.Fatal("bad state after Install")
	}
	if got, err := b.Raw(); err != nil || !bytes.Equal(got, raw) {
		t.Fatal("Raw of a locked vault differs", err)
	}
	if b.Install(raw) == nil {
		t.Fatal("Install replaced a vault")
	}
	must(t, b.UnlockPassword(testPassword))
	assertSame(t, a, b)
}

func TestMergeRemoteReports(t *testing.T) {
	a, b, c := twoMachines(t)
	calls := 0
	b.OnChange(func() { calls++ })
	expect := func(step string, s *Store, local, stale bool) {
		t.Helper()
		l, r := c.sync(t, s)
		if l != local || r != stale {
			t.Fatalf("%s: changedLocal %v, remoteStale %v", step, l, r)
		}
	}
	expect("nothing new", a, false, false)
	addHost(t, a, "h1")
	expect("local edit", a, false, true)
	expect("remote edit", b, true, false)
	addHost(t, a, "h2")
	addHost(t, b, "h3")
	expect("upload h2", a, false, true)
	if calls != 1 {
		t.Fatalf("OnChange ran %d times, MergeRemote must not trigger it", calls)
	}
	expect("both edited", b, true, true)
	expect("fetch h3", a, true, false)
	assertSame(t, a, b)
	if len(snapshot(t, a).Hosts) != 3 {
		t.Fatal("hosts lost")
	}
}

func TestTwoMachinesEdit(t *testing.T) {
	a, b, c := twoMachines(t)
	addHost(t, a, "h1")
	addHost(t, a, "h2")
	c.sync(t, a)
	c.sync(t, b)

	editHost(t, a, "h1", func(h *model.Host) { h.Name = "from A" })
	time.Sleep(3 * time.Millisecond)
	editHost(t, b, "h1", func(h *model.Host) { h.Name = "from B, later" })
	editHost(t, b, "h2", func(h *model.Host) { h.Port = 2222 })
	c.sync(t, a)
	c.sync(t, b)
	c.sync(t, a)
	assertSame(t, a, b)
	if findHost(t, a, "h1").Name != "from B, later" || findHost(t, a, "h2").Port != 2222 {
		t.Fatal("the later edit lost")
	}
}

func TestDeleteAgainstEdit(t *testing.T) {
	for _, deleteLast := range []bool{true, false} {
		a, b, c := twoMachines(t)
		addHost(t, a, "h")
		c.sync(t, a)
		c.sync(t, b)
		remove := func() { editHost(t, a, "h", func(h *model.Host) { h.Deleted = true }) }
		edit := func() { editHost(t, b, "h", func(h *model.Host) { h.Name = "edited" }) }
		first, second := remove, edit
		if deleteLast {
			first, second = edit, remove
		}
		first()
		time.Sleep(3 * time.Millisecond)
		second()
		c.sync(t, b)
		c.sync(t, a)
		c.sync(t, b)
		assertSame(t, a, b)
		h := findHost(t, b, "h")
		if h.Deleted != deleteLast || (h.Password == "") != deleteLast {
			t.Fatalf("delete last %v: deleted %v", deleteLast, h.Deleted)
		}
	}
}

func TestHeaderChangesTravel(t *testing.T) {
	a, b, c := twoMachines(t)
	must(t, a.ChangePassword("from A"))
	code, err := a.NewRecoveryCode()
	must(t, err)
	addHost(t, b, "h1") // B saves with its old header in between
	if local, up := c.sync(t, a); local || !up {
		t.Fatal("new header was not uploaded")
	}
	if local, up := c.sync(t, b); !local || !up {
		t.Fatal("B should take the header and send its host")
	}
	c.sync(t, a)
	assertSame(t, a, b)
	for _, s := range []*Store{a, b} {
		must(t, s.VerifyPassword("from A"))
		s.Lock()
		if err := s.UnlockPassword(testPassword); !errors.Is(err, ErrWrongSecret) {
			t.Fatal("old password still works", err)
		}
		must(t, s.UnlockRecovery(code))
	}
	// An old copy from the cloud must not bring the old password back.
	old := c.raw
	must(t, b.ChangePassword("from B"))
	local, stale, err := b.MergeRemote(old)
	if err != nil || local || !stale {
		t.Fatal(local, stale, err)
	}
	must(t, b.VerifyPassword("from B"))
}

func TestHeaderTie(t *testing.T) {
	a, b, c := twoMachines(t)
	at := func() time.Time { return time.UnixMilli(4_000_000_000_000) }
	a.now, b.now = at, at
	must(t, a.ChangePassword("from A"))
	must(t, b.ChangePassword("from B"))
	c.sync(t, a)
	c.sync(t, b)
	c.sync(t, a)
	if (a.VerifyPassword("from A") == nil) != (b.VerifyPassword("from A") == nil) {
		t.Fatal("machines chose different passwords")
	}
}

func TestMergeRemoteRefuses(t *testing.T) {
	a, _, _ := created(t)
	addHost(t, a, "h1")
	other, _, _ := created(t)
	raw, err := other.Raw()
	must(t, err)
	before, err := a.Raw()
	must(t, err)
	if _, _, err := a.MergeRemote(raw); !errors.Is(err, ErrDifferentVault) {
		t.Fatal(err)
	}
	for _, bad := range [][]byte{nil, []byte("{}"), before[:len(before)/2], make([]byte, maxFileSize+1)} {
		if _, _, err := a.MergeRemote(bad); !errors.Is(err, ErrCorrupt) {
			t.Fatal(err)
		}
	}
	// Same vault ID but made without the key.
	f, err := parseFile(before)
	must(t, err)
	f.HeaderUpdatedAt += 1000
	if _, _, err := a.MergeRemote(f.encode()); !errors.Is(err, ErrCorrupt) {
		t.Fatal(err)
	}
	if after, _ := a.Raw(); !bytes.Equal(before, after) {
		t.Fatal("a refused file changed the vault")
	}
}

func TestAdoptForeign(t *testing.T) {
	a, _, codeA := created(t)
	addHost(t, a, "from A")
	dir := t.TempDir()
	b := newStore(dir)
	_, err := b.Create("password of B")
	must(t, err)
	addHost(t, b, "from B")
	rawA, err := a.Raw()
	must(t, err)

	before, data, id := readVault(t, dir), snapshot(t, b), b.ID()
	calls := 0
	b.OnChange(func() { calls++ })
	unchanged := func(step string) {
		t.Helper()
		if !bytes.Equal(readVault(t, dir), before) || !reflect.DeepEqual(snapshot(t, b), data) || b.ID() != id || calls != 0 {
			t.Fatalf("%s changed the vault", step)
		}
		must(t, b.VerifyPassword("password of B"))
	}
	if err := b.AdoptForeign(rawA, "password of B"); !errors.Is(err, ErrWrongSecret) {
		t.Fatal(err)
	}
	unchanged("wrong password")
	if err := b.AdoptForeign(rawA[:100], testPassword); !errors.Is(err, ErrCorrupt) {
		t.Fatal(err)
	}
	unchanged("damaged file")
	tmp := filepath.Join(dir, vaultName+".tmp")
	must(t, os.Mkdir(tmp, 0o700))
	if b.AdoptForeign(rawA, testPassword) == nil {
		t.Fatal("write failure not reported")
	}
	unchanged("disk error")
	must(t, os.Remove(tmp))

	must(t, b.AdoptForeign(rawA, testPassword))
	if !b.IsOpen() || b.ID() != a.ID() || calls != 1 {
		t.Fatalf("open %v, %d callbacks", b.IsOpen(), calls)
	}
	keyA, err := a.ExportKey()
	must(t, err)
	if keyB, err := b.ExportKey(); err != nil || !bytes.Equal(keyA, keyB) {
		t.Fatal("B still uses its own key")
	}

	rawB, err := b.Raw()
	must(t, err)
	local, stale, err := a.MergeRemote(rawB)
	if err != nil || !local || stale {
		t.Fatal(local, stale, err)
	}
	assertSame(t, a, b)
	for _, s := range []*Store{a, b} {
		findHost(t, s, "from A")
		findHost(t, s, "from B")
	}
	if local, stale := (&cloud{rawB}).sync(t, b); local || stale {
		t.Fatal("B does not settle")
	}

	// On disk B now opens with the secrets of A only.
	b.Lock()
	if err := b.UnlockPassword("password of B"); !errors.Is(err, ErrWrongSecret) {
		t.Fatal(err)
	}
	must(t, b.UnlockPassword(testPassword))
	must(t, newStore(dir).UnlockRecovery(codeA))

	// The old vault of B is still there as a backup.
	names, err := filepath.Glob(filepath.Join(dir, backupDir, "vault-"+id[:8]+"-*.tpv"))
	must(t, err)
	last, err := os.ReadFile(names[len(names)-1])
	must(t, err)
	if !bytes.Equal(last, before) {
		t.Fatal("no backup of the old vault")
	}
	old := newStore(t.TempDir())
	must(t, old.Install(last))
	must(t, old.UnlockPassword("password of B"))
	findHost(t, old, "from B")
}

func TestAdoptForeignSameVault(t *testing.T) {
	a, b, _ := twoMachines(t)
	addHost(t, a, "from A")
	addHost(t, b, "from B")
	must(t, a.ChangePassword("new"))
	raw, err := a.Raw()
	must(t, err)
	calls := 0
	b.OnChange(func() { calls++ })
	must(t, b.AdoptForeign(raw, "ignored, the key is the same"))
	must(t, b.AdoptForeign(raw, "ignored, the key is the same"))
	findHost(t, b, "from A")
	findHost(t, b, "from B")
	must(t, b.VerifyPassword("new"))
	if calls != 1 {
		t.Fatalf("%d callbacks", calls)
	}
}

// Machines whose clocks disagree about which tombstones are old enough must
// still settle, and a deleted host must not come back.
func TestTombstoneExpiryTerminates(t *testing.T) {
	a, b, c := twoMachines(t)
	addHost(t, a, "h")
	c.sync(t, a)
	c.sync(t, b)
	editHost(t, a, "h", func(h *model.Host) { h.Deleted = true })
	a.now = func() time.Time { return time.Now().Add(tombstoneLife + time.Hour) }
	b.now = func() time.Time { return time.Now().Add(tombstoneLife - time.Hour) }
	c.raw, _ = a.Raw() // deleted while the clocks still agreed
	c.sync(t, b)
	for range 3 {
		addHost(t, a, model.NewID()) // A saves, which drops the tombstone
		c.sync(t, a)
		c.sync(t, b)
		c.sync(t, a)
		if l, r := c.sync(t, b); l || r {
			t.Fatal("B does not settle")
		}
		if l, r := c.sync(t, a); l || r {
			t.Fatal("A does not settle")
		}
	}
	for _, s := range []*Store{a, b} {
		for _, h := range snapshot(t, s).Hosts {
			if h.ID == "h" && !h.Deleted {
				t.Fatal("the deleted host came back")
			}
		}
	}
}

func TestRandomSyncConverges(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	a, b, c := twoMachines(t)
	third := newStore(t.TempDir())
	must(t, third.Install(c.raw))
	must(t, third.UnlockPassword(testPassword))
	stores := []*Store{a, b, third}
	for i, s := range stores {
		skew := time.Duration(i) * time.Hour
		s.now = func() time.Time { return time.Now().Add(skew) }
	}
	for step := range 150 {
		s := stores[r.IntN(3)]
		switch r.IntN(6) {
		case 0:
			addHost(t, s, fmt.Sprint("h", step))
		case 1, 2:
			must(t, s.Update(func(d *model.Data) error {
				if len(d.Hosts) > 0 {
					h := &d.Hosts[r.IntN(len(d.Hosts))]
					h.Port, h.Deleted = step, r.IntN(4) == 0
				}
				return nil
			}))
		case 3:
			must(t, s.Update(func(d *model.Data) error { d.Settings.FontSize = step; return nil }))
		default:
			c.sync(t, s)
		}
	}
	for range 2 {
		for _, s := range stores {
			c.sync(t, s)
		}
	}
	for _, s := range stores {
		if l, r := c.sync(t, s); l || r {
			t.Fatal("not settled after two rounds")
		}
	}
	assertSame(t, a, b)
	assertSame(t, a, third)
}

// A dropped tombstone that the other copy still has is neither news for this
// machine nor a reason to upload.
func TestExpiredTombstonesAreNotDifferences(t *testing.T) {
	a, b, _ := twoMachines(t)
	addHost(t, a, "h")
	editHost(t, a, "h", func(h *model.Host) { h.Deleted = true })
	withTombstone, err := a.Raw()
	must(t, err)
	must(t, b.AdoptForeign(withTombstone, ""))

	a.now = func() time.Time { return time.Now().Add(tombstoneLife + time.Hour) }
	if l, r, err := a.MergeRemote(withTombstone); l || r || err != nil {
		t.Fatal("expired on both sides:", l, r, err)
	}
	must(t, a.ChangePassword("x")) // a save that keeps the data as it is
	addHost(t, a, "n")
	if n := len(snapshot(t, a).Hosts); n != 1 {
		t.Fatalf("%d hosts, the tombstone was not dropped", n)
	}
	if l, r, err := a.MergeRemote(withTombstone); l || !r || err != nil {
		t.Fatal("only the new host should count:", l, r, err)
	}
	// B still keeps the tombstone and uploads it once; A then has nothing to do.
	raw, err := a.Raw()
	must(t, err)
	if l, r, err := b.MergeRemote(raw); !l || !r || err != nil {
		t.Fatal("B:", l, r, err)
	}
	raw, err = b.Raw()
	must(t, err)
	if l, r, err := a.MergeRemote(raw); l || r || err != nil {
		t.Fatal("A takes part in a ping-pong:", l, r, err)
	}
}
