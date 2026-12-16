package vault

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"termipug/internal/model"
)

const (
	testPassword = "mật khẩu Chính 123"
	hostPassword = "hunter2-root-Xy9"
	hostAddr     = "203.0.113.77"
	hostName     = "may-chu-bi-mat"
)

var fastKDF = kdfParams{Name: kdfName, Memory: minMemory, Time: 1, Threads: 1}

func newStore(dir string) *Store {
	s := New(dir)
	s.kdf = fastKDF
	return s
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func created(t testing.TB) (s *Store, dir, code string) {
	t.Helper()
	dir = filepath.Join(t.TempDir(), "Termipug")
	s = newStore(dir)
	code, err := s.Create(testPassword)
	must(t, err)
	return s, dir, code
}

func sampleHost(id string) model.Host {
	h := model.Host{Meta: model.Meta{ID: id}, Name: hostName, Addr: hostAddr, Port: 22, User: "root", Auth: model.AuthPassword, Password: hostPassword}
	h.Touch()
	return h
}

func addHost(t testing.TB, s *Store, id string) {
	t.Helper()
	must(t, s.Update(func(d *model.Data) error { d.Hosts = append(d.Hosts, sampleHost(id)); return nil }))
}

func editHost(t testing.TB, s *Store, id string, edit func(h *model.Host)) {
	t.Helper()
	must(t, s.Update(func(d *model.Data) error {
		for i := range d.Hosts {
			if d.Hosts[i].ID == id {
				edit(&d.Hosts[i])
				d.Hosts[i].Touch()
				return nil
			}
		}
		return errors.New("no such host")
	}))
}

func snapshot(t testing.TB, s *Store) model.Data {
	t.Helper()
	var out model.Data
	must(t, s.View(func(d *model.Data) error { out = *cloneData(d); return nil }))
	return out
}

func findHost(t testing.TB, s *Store, id string) model.Host {
	t.Helper()
	for _, h := range snapshot(t, s).Hosts {
		if h.ID == id {
			return h
		}
	}
	t.Fatalf("host %s missing", id)
	return model.Host{}
}

func readVault(t testing.TB, dir string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, vaultName))
	must(t, err)
	return raw
}

func TestLifecycle(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Termipug")
	s := newStore(dir)
	if s.Exists() || s.IsOpen() || s.ID() != "" {
		t.Fatal("fresh store is not empty")
	}
	if err := s.UnlockPassword("x"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("unlock without a vault: %v", err)
	}
	if _, err := s.Create(""); err == nil {
		t.Fatal("empty password accepted")
	}
	code, err := s.Create(testPassword)
	must(t, err)
	if !s.Exists() || !s.IsOpen() || len(s.ID()) != 32 {
		t.Fatal("created vault is not open")
	}
	if len(code) != 29 || strings.Count(code, "-") != 5 {
		t.Fatalf("recovery code has the wrong shape: %d characters", len(code))
	}
	if !reflect.DeepEqual(snapshot(t, s).Settings, model.DefaultSettings()) {
		t.Fatal("no default settings")
	}
	if _, err := newStore(dir).Create("other"); err == nil {
		t.Fatal("Create replaced an existing vault")
	}
	addHost(t, s, "h1")
	id := s.ID()
	s.Lock()
	if s.IsOpen() || s.ID() != id {
		t.Fatal("bad state after Lock")
	}
	noop := func(*model.Data) error { t.Error("fn ran on a locked vault"); return nil }
	_, keyErr := s.ExportKey()
	_, subErr := s.SubKey("x")
	_, codeErr := s.NewRecoveryCode()
	_, _, mergeErr := s.MergeRemote(nil)
	for i, err := range []error{s.View(noop), s.Update(noop), keyErr, subErr, codeErr, mergeErr, s.ChangePassword("x"), s.VerifyPassword(testPassword), s.AdoptForeign(nil, "x")} {
		if !errors.Is(err, ErrLocked) {
			t.Errorf("call %d on a locked vault: %v", i, err)
		}
	}
	if err := s.UnlockPassword("sai"); !errors.Is(err, ErrWrongSecret) || s.IsOpen() {
		t.Fatalf("wrong password: %v", err)
	}
	must(t, s.UnlockPassword(testPassword))
	if h := findHost(t, s, "h1"); h.Password != hostPassword {
		t.Fatal("host changed on disk")
	}
	must(t, s.VerifyPassword(testPassword))
	if err := s.VerifyPassword("sai"); !errors.Is(err, ErrWrongSecret) {
		t.Fatal(err)
	}
}

func TestProductionKDF(t *testing.T) {
	s := New(t.TempDir())
	_, err := s.Create(testPassword)
	must(t, err)
	f, err := parseFile(readVault(t, s.dir))
	must(t, err)
	if f.KDF.Memory != 64*1024 || f.KDF.Time != 3 || f.KDF.Threads != 4 || len(f.KDF.Salt) != 16 {
		t.Fatalf("parameters: %+v", f.KDF)
	}
	s.Lock()
	start := time.Now()
	must(t, s.UnlockPassword(testPassword))
	t.Logf("UnlockPassword with Argon2id 64 MiB: %v", time.Since(start))
}

func TestPasswordUnicodeForms(t *testing.T) {
	s := newStore(t.TempDir())
	_, err := s.Create("m\u1ead") // precomposed
	must(t, err)
	s.Lock()
	must(t, s.UnlockPassword("ma\u0323\u0302")) // the same letter typed as combining marks
}

func TestRecoveryCode(t *testing.T) {
	s, _, code := created(t)
	sloppy := strings.ToLower(strings.NewReplacer("-", " ", "0", "o", "1", "l").Replace(code))
	for _, in := range []string{code, strings.ReplaceAll(code, "-", ""), "  " + sloppy + "\r\n", strings.ReplaceAll(code, "-", " \u2013 "), strings.Join(strings.Split(code, ""), " ")} {
		s.Lock()
		if err := s.UnlockRecovery(in); err != nil {
			t.Errorf("rejected a correct code with other formatting: %v", err)
		}
	}
	s.Lock()
	last := byte('A')
	if code[28] == 'A' {
		last = 'B'
	}
	for _, in := range []string{"", code[:28], code + "A", code[:28] + string(last), code[:28] + "*", strings.Repeat("A", 1<<20)} {
		err := s.UnlockRecovery(in)
		if !errors.Is(err, ErrWrongSecret) || s.IsOpen() {
			t.Errorf("wrong code: %v", err)
		} else if len(in) > 4 && strings.Contains(err.Error(), in[:4]) {
			t.Error("error repeats the code")
		}
	}
}

func TestChangePasswordAndRecovery(t *testing.T) {
	s, dir, code := created(t)
	addHost(t, s, "h1")
	dek, err := s.ExportKey()
	must(t, err)
	must(t, s.ChangePassword("new password"))
	reopen := func(unlock func(*Store) error) error {
		x := newStore(dir)
		if err := unlock(x); err != nil {
			return err
		}
		findHost(t, x, "h1")
		return nil
	}
	password := func(p string) func(*Store) error { return func(x *Store) error { return x.UnlockPassword(p) } }
	recovery := func(c string) func(*Store) error { return func(x *Store) error { return x.UnlockRecovery(c) } }
	must(t, reopen(password("new password")))
	must(t, reopen(recovery(code)))
	if err := reopen(password(testPassword)); !errors.Is(err, ErrWrongSecret) {
		t.Fatalf("old password: %v", err)
	}
	code2, err := s.NewRecoveryCode()
	must(t, err)
	must(t, reopen(password("new password")))
	must(t, reopen(recovery(code2)))
	if err := reopen(recovery(code)); !errors.Is(err, ErrWrongSecret) {
		t.Fatalf("old code: %v", err)
	}
	must(t, reopen(func(x *Store) error { return x.UnlockKey(dek) }))
	if s.ChangePassword("") == nil {
		t.Fatal("empty password accepted")
	}
}

func TestKeyRoundTrip(t *testing.T) {
	s, dir, _ := created(t)
	addHost(t, s, "h1")
	dek, err := s.ExportKey()
	must(t, err)
	sub1, err := s.SubKey("logs")
	must(t, err)
	sub2, err := s.SubKey("other")
	must(t, err)
	if len(dek) != 32 || len(sub1) != 32 || bytes.Equal(sub1, sub2) || bytes.Equal(sub1, dek) {
		t.Fatal("bad keys")
	}
	keep := bytes.Clone(dek)
	s.Lock()
	if !bytes.Equal(dek, keep) {
		t.Fatal("Lock wiped the exported copy")
	}
	x := newStore(dir)
	must(t, x.UnlockKey(dek))
	clear(dek) // the store must not depend on the caller's slice
	findHost(t, x, "h1")
	if again, err := x.SubKey("logs"); err != nil || !bytes.Equal(again, sub1) {
		t.Fatal("sub key is not stable")
	}
	for _, k := range [][]byte{nil, keep[:31], randomBytes(32)} {
		y := newStore(dir)
		if err := y.UnlockKey(k); !errors.Is(err, ErrWrongSecret) || y.IsOpen() {
			t.Fatalf("wrong key: %v", err)
		}
	}
}

func TestNoPlaintextOnDisk(t *testing.T) {
	s, dir, code := created(t)
	addHost(t, s, "h1")
	addHost(t, s, "h2")
	dek, err := s.ExportKey()
	must(t, err)
	files := 0
	must(t, filepath.WalkDir(dir, func(path string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		files++
		raw, err := os.ReadFile(path)
		must(t, err)
		f, err := parseFile(raw)
		must(t, err)
		for _, secret := range []string{hostPassword, hostAddr, hostName, testPassword, code, string(dek)} {
			for _, hay := range [][]byte{raw, f.Payload.Data, f.PasswordWrap.Data, f.RecoveryWrap.Data} {
				if bytes.Contains(hay, []byte(secret)) {
					t.Errorf("%s contains a secret", e.Name())
				}
			}
		}
		return nil
	}))
	if files < 3 {
		t.Fatalf("checked only %d files", files)
	}
}

func TestEveryFlippedByteIsCorrupt(t *testing.T) {
	s, dir, code := created(t)
	addHost(t, s, "h1")
	dek, err := s.ExportKey()
	must(t, err)
	raw := readVault(t, dir)
	path := filepath.Join(dir, vaultName)
	check := func(name string, bad []byte) {
		t.Helper()
		if _, err := parseFile(bad); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	for i := range raw {
		for _, mask := range []byte{0x01, 0x20, 0x80} {
			bad := bytes.Clone(raw)
			bad[i] ^= mask
			check(fmt.Sprintf("byte %d mask %x", i, mask), bad)
		}
	}
	for n := range raw {
		check(fmt.Sprintf("cut to %d", n), raw[:n])
	}
	check("trailing data", append(bytes.Clone(raw), "{}"...))
	check("too large", make([]byte, maxFileSize+1))

	// The same through the public API, with the message the user sees.
	for _, i := range []int{0, 10, len(raw) / 3, len(raw) / 2, len(raw) - 3} {
		bad := bytes.Clone(raw)
		bad[i] ^= 1
		must(t, os.WriteFile(path, bad, 0o600))
		x := newStore(dir)
		for _, err := range []error{x.UnlockPassword(testPassword), x.UnlockRecovery(code), x.UnlockKey(dek)} {
			if !errors.Is(err, ErrCorrupt) || !strings.Contains(err.Error(), "backups") || x.IsOpen() {
				t.Fatalf("byte %d: %v", i, err)
			}
		}
		if !x.Exists() || !bytes.Equal(readVault(t, dir), bad) {
			t.Fatal("the damaged file was replaced silently")
		}
	}
	// Any backup can be put back by hand.
	backups, err := filepath.Glob(filepath.Join(dir, backupDir, "*.tpv"))
	must(t, err)
	old, err := os.ReadFile(backups[len(backups)-1])
	must(t, err)
	must(t, os.WriteFile(path, old, 0o600))
	must(t, newStore(dir).UnlockPassword(testPassword))
}

// An attacker can fix the checksum, so every header field must also be
// authenticated by the keys.
func TestHeaderFieldsAreAuthenticated(t *testing.T) {
	s, dir, code := created(t)
	dek, err := s.ExportKey()
	must(t, err)
	_, otherDir, _ := created(t)
	foreign, err := parseFile(readVault(t, otherDir))
	must(t, err)
	edits := map[string]func(f *vaultFile){
		"vaultId":         func(f *vaultFile) { f.VaultID = foreign.VaultID },
		"headerUpdatedAt": func(f *vaultFile) { f.HeaderUpdatedAt++ },
		"kdf memory":      func(f *vaultFile) { f.KDF.Memory++ },
		"kdf time":        func(f *vaultFile) { f.KDF.Time++ },
		"kdf threads":     func(f *vaultFile) { f.KDF.Threads++ },
		"kdf salt":        func(f *vaultFile) { f.KDF.Salt[3] ^= 1 },
		"password nonce":  func(f *vaultFile) { f.PasswordWrap.Nonce[3] ^= 1 },
		"password data":   func(f *vaultFile) { f.PasswordWrap.Data[3] ^= 1 },
		"recovery nonce":  func(f *vaultFile) { f.RecoveryWrap.Nonce[3] ^= 1 },
		"recovery data":   func(f *vaultFile) { f.RecoveryWrap.Data[3] ^= 1 },
		"wraps swapped":   func(f *vaultFile) { f.PasswordWrap, f.RecoveryWrap = f.RecoveryWrap, f.PasswordWrap },
		"foreign header":  func(f *vaultFile) { f.header = foreign.header },
		"foreign wrap":    func(f *vaultFile) { f.PasswordWrap, f.KDF = foreign.PasswordWrap, foreign.KDF },
		"payload nonce":   func(f *vaultFile) { f.Payload.Nonce[3] ^= 1 },
		"ciphertext":      func(f *vaultFile) { f.Payload.Data[3] ^= 1 },
		"foreign payload": func(f *vaultFile) { f.Payload = foreign.Payload },
	}
	for name, edit := range edits {
		f, err := parseFile(readVault(t, dir))
		must(t, err)
		edit(f)
		d := t.TempDir()
		must(t, os.WriteFile(filepath.Join(d, vaultName), f.encode(), 0o600))
		for how, unlock := range map[string]func(x *Store) error{
			"key":      func(x *Store) error { return x.UnlockKey(dek) },
			"password": func(x *Store) error { return x.UnlockPassword(testPassword) },
			"recovery": func(x *Store) error { return x.UnlockRecovery(code) },
		} {
			x := newStore(d)
			if err := unlock(x); !errors.Is(err, ErrWrongSecret) && !errors.Is(err, ErrCorrupt) || x.IsOpen() {
				t.Errorf("%s changed, unlock by %s: %v", name, how, err)
			}
		}
	}
}

// A wrap must not open in another vault or for another purpose even when the
// key encryption key is the same.
func TestWrapsAreBound(t *testing.T) {
	kek, dek := randomBytes(32), randomBytes(32)
	k := fastKDF
	k.Salt = randomBytes(saltSize)
	w := seal(kek, dek, passwordAAD("a", k))
	if _, err := w.open(kek, passwordAAD("a", k)); err != nil {
		t.Fatal(err)
	}
	k2 := k
	k2.Time++
	for _, aad := range [][]byte{passwordAAD("b", k), passwordAAD("a", k2), recoveryAAD("a")} {
		if _, err := w.open(kek, aad); err == nil {
			t.Error("wrap opened under other associated data")
		}
	}
}

func TestHostileParameters(t *testing.T) {
	_, dir, _ := created(t)
	for name, edit := range map[string]func(f *vaultFile){
		"huge memory":    func(f *vaultFile) { f.KDF.Memory = 1 << 31 },
		"above limit":    func(f *vaultFile) { f.KDF.Memory = maxMemory + 1 },
		"tiny memory":    func(f *vaultFile) { f.KDF.Memory = 1 },
		"no time":        func(f *vaultFile) { f.KDF.Time = 0 },
		"huge time":      func(f *vaultFile) { f.KDF.Time = 1 << 30 },
		"no threads":     func(f *vaultFile) { f.KDF.Threads = 0 },
		"many threads":   func(f *vaultFile) { f.KDF.Threads = 255 },
		"other kdf":      func(f *vaultFile) { f.KDF.Name = "md5" },
		"short salt":     func(f *vaultFile) { f.KDF.Salt = f.KDF.Salt[:4] },
		"short nonce":    func(f *vaultFile) { f.Payload.Nonce = f.Payload.Nonce[:4] },
		"empty wrap":     func(f *vaultFile) { f.PasswordWrap.Data = nil },
		"no ciphertext":  func(f *vaultFile) { f.Payload.Data = nil },
		"bad vault id":   func(f *vaultFile) { f.VaultID = "../../evil" },
		"bad header age": func(f *vaultFile) { f.HeaderUpdatedAt = -1 },
		"other format":   func(f *vaultFile) { f.Format = "x" },
		"newer version":  func(f *vaultFile) { f.Version = 2 },
	} {
		f, err := parseFile(readVault(t, dir))
		must(t, err)
		edit(f)
		if _, err := parseFile(f.encode()); !errors.Is(err, ErrCorrupt) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestReformattedJSONStillOpens(t *testing.T) {
	_, dir, _ := created(t)
	var pretty bytes.Buffer
	must(t, json.Indent(&pretty, readVault(t, dir), "", "\t"))
	must(t, os.WriteFile(filepath.Join(dir, vaultName), pretty.Bytes(), 0o600))
	must(t, newStore(dir).UnlockPassword(testPassword))
}

func TestUpdateIsAllOrNothing(t *testing.T) {
	s, dir, _ := created(t)
	must(t, s.Update(func(d *model.Data) error {
		d.Shares = append(d.Shares, model.Share{Meta: model.Meta{ID: "s", UpdatedAt: 1}, Key: []byte{1, 2, 3}})
		return nil
	}))
	calls := 0
	s.OnChange(func() { calls++ })
	before, raw := snapshot(t, s), readVault(t, dir)
	unchanged := func(name string) {
		t.Helper()
		if !reflect.DeepEqual(snapshot(t, s), before) || !bytes.Equal(readVault(t, dir), raw) || calls != 0 {
			t.Fatalf("%s: state changed", name)
		}
	}
	spoil := func(d *model.Data) { d.Shares[0].Key[0] = 99; d.Hosts = append(d.Hosts, sampleHost("bad")) }

	boom := errors.New("boom")
	if err := s.Update(func(d *model.Data) error { spoil(d); return boom }); !errors.Is(err, boom) {
		t.Fatal(err)
	}
	unchanged("fn error")

	func() {
		defer func() { _ = recover() }()
		_ = s.Update(func(d *model.Data) error { spoil(d); panic("boom") })
	}()
	unchanged("fn panic")

	for name, id := range map[string]string{"empty ID": "", "duplicate ID": "s"} {
		if s.Update(func(d *model.Data) error {
			d.Shares = append(d.Shares, model.Share{Meta: model.Meta{ID: id, UpdatedAt: 1}})
			return nil
		}) == nil {
			t.Fatalf("%s accepted", name)
		}
		unchanged(name)
	}

	tmp := filepath.Join(dir, vaultName+".tmp")
	must(t, os.Mkdir(tmp, 0o700)) // makes the temp file impossible to write
	if s.Update(func(d *model.Data) error { spoil(d); return nil }) == nil {
		t.Fatal("write failure not reported")
	}
	unchanged("disk error")
	must(t, os.Remove(tmp))

	must(t, s.Update(func(d *model.Data) error { return nil }))
	unchanged("nothing to save")

	var leaked *model.Data
	must(t, s.Update(func(d *model.Data) error { spoil(d); leaked = d; return nil }))
	leaked.Shares[0].Key[0] = 55
	if snapshot(t, s).Shares[0].Key[0] != 99 || calls != 1 {
		t.Fatal("the store still uses memory handed to fn")
	}
}

func TestOnChangeRunsOutsideTheLock(t *testing.T) {
	s, _, _ := created(t)
	calls := 0
	s.OnChange(func() {
		calls++
		must(t, s.View(func(*model.Data) error { return nil }))
		if calls == 1 {
			addHost(t, s, "from-callback")
		}
	})
	addHost(t, s, "h1")
	if calls != 2 {
		t.Fatalf("%d calls", calls)
	}
	must(t, s.ChangePassword("x"))
	_, err := s.NewRecoveryCode()
	must(t, err)
	if calls != 4 {
		t.Fatalf("%d calls after header changes", calls)
	}
}

func TestTombstonesLoseTheirSecrets(t *testing.T) {
	s, _, _ := created(t)
	const secret = "SECRET"
	must(t, s.Update(func(d *model.Data) error {
		m := model.Meta{ID: "x", Deleted: true}
		m.Touch()
		d.Hosts = append(d.Hosts, model.Host{Meta: m, Name: "kept", Password: secret, Note: secret})
		d.Keys = append(d.Keys, model.Key{Meta: m, Name: "kept", Private: secret, Passphrase: secret})
		d.Shares = append(d.Shares, model.Share{Meta: m, FileID: "kept", Key: []byte(secret)})
		d.Inboxes = append(d.Inboxes, model.Inbox{Meta: m, FileID: "kept", Key: []byte(secret), Payload: model.SharePayload{Hosts: []model.Host{{Password: secret}}}})
		return nil
	}))
	d := snapshot(t, s)
	if d.Hosts[0].Password+d.Hosts[0].Note+d.Keys[0].Private+d.Keys[0].Passphrase != "" || d.Shares[0].Key != nil ||
		d.Inboxes[0].Key != nil || !reflect.DeepEqual(d.Inboxes[0].Payload, model.SharePayload{}) {
		t.Fatalf("secrets kept: %+v", d)
	}
	if d.Hosts[0].Name+d.Keys[0].Name+d.Shares[0].FileID+d.Inboxes[0].FileID != "keptkeptkeptkept" {
		t.Fatal("other fields lost")
	}
}

// With a clock behind the other machine, or a forgotten Touch, an edit must
// still beat the version it was based on.
func TestEditsAlwaysGetANewerTime(t *testing.T) {
	s, _, _ := created(t)
	future := time.Now().Add(time.Hour).UnixMilli()
	must(t, s.Update(func(d *model.Data) error {
		h := sampleHost("h")
		h.UpdatedAt = future
		d.Hosts = append(d.Hosts, h, model.Host{Meta: model.Meta{ID: "untouched", UpdatedAt: 5}}, model.Host{Meta: model.Meta{ID: "new"}})
		d.Settings.FontSize = 20
		return nil
	}))
	if findHost(t, s, "new").UpdatedAt == 0 || snapshot(t, s).Settings.UpdatedAt == 0 {
		t.Fatal("no time set on new data")
	}
	editHost(t, s, "h", func(h *model.Host) { h.Name = "edited" })
	if got := findHost(t, s, "h").UpdatedAt; got != future+1 {
		t.Fatalf("UpdatedAt = %d, want %d", got, future+1)
	}
	if findHost(t, s, "untouched").UpdatedAt != 5 {
		t.Fatal("an unchanged record got a new time")
	}
}

func TestBackups(t *testing.T) {
	s, dir, _ := created(t)
	var versions [][]byte
	for i := range 8 {
		versions = append(versions, readVault(t, dir))
		addHost(t, s, fmt.Sprint("h", i))
	}
	list := func() []string {
		names, err := filepath.Glob(filepath.Join(dir, backupDir, "*"))
		must(t, err)
		return names
	}
	names := list()
	if len(names) != 5 {
		t.Fatalf("%d backups: %v", len(names), names)
	}
	for i, name := range names {
		raw, err := os.ReadFile(name)
		must(t, err)
		if !bytes.Equal(raw, versions[3+i]) {
			t.Fatalf("%s is not version %d", name, 3+i)
		}
	}
	// A new vault in the same folder must not push out the backups of the old one.
	s.Lock()
	must(t, os.Remove(filepath.Join(dir, vaultName)))
	s2 := newStore(dir)
	_, err := s2.Create("x")
	must(t, err)
	for i := range 7 {
		addHost(t, s2, fmt.Sprint("n", i))
	}
	if n := len(list()); n != 10 {
		t.Fatalf("%d backups after making a second vault", n)
	}
}

func TestLeftoverTempFile(t *testing.T) {
	s, dir, _ := created(t)
	addHost(t, s, "h1")
	raw := readVault(t, dir)
	tmp := filepath.Join(dir, vaultName+".tmp")
	for _, junk := range [][]byte{nil, raw[:len(raw)/2], append(bytes.Clone(raw), raw...)} {
		must(t, os.WriteFile(tmp, junk, 0o600))
		x := newStore(dir)
		must(t, x.UnlockPassword(testPassword))
		findHost(t, x, "h1")
		if _, err := os.Stat(tmp); !errors.Is(err, fs.ErrNotExist) {
			t.Fatal("temp file not cleaned up")
		}
		must(t, os.WriteFile(tmp, junk, 0o600))
		editHost(t, x, "h1", func(h *model.Host) { h.Note += "x" })
		must(t, newStore(dir).UnlockPassword(testPassword))
	}
	empty := t.TempDir()
	must(t, os.WriteFile(filepath.Join(empty, vaultName+".tmp"), raw, 0o600))
	if newStore(empty).Exists() {
		t.Fatal("a temp file counts as a vault")
	}
}

// TestKilledWhileWriting kills a process that saves in a loop and checks that
// the vault always opens afterwards.
func TestKilledWhileWriting(t *testing.T) {
	if dir := os.Getenv("VAULT_CRASH_DIR"); dir != "" {
		s := newStore(dir)
		must(t, s.UnlockPassword(testPassword))
		fmt.Println("ready")
		for i := 0; ; i++ {
			editHost(t, s, "h1", func(h *model.Host) { h.Note = strings.Repeat("x", i%5000) })
		}
	}
	if testing.Short() {
		t.Skip("starts processes")
	}
	s, dir, _ := created(t)
	addHost(t, s, "h1")
	for range 10 {
		cmd := exec.Command(os.Args[0], "-test.run=^TestKilledWhileWriting$")
		cmd.Env = append(os.Environ(), "VAULT_CRASH_DIR="+dir)
		out, err := cmd.StdoutPipe()
		must(t, err)
		must(t, cmd.Start())
		_, err = out.Read(make([]byte, 5))
		must(t, err)
		time.Sleep(time.Duration(5000+rand.IntN(60_000)) * time.Microsecond)
		must(t, cmd.Process.Kill())
		_ = cmd.Wait()
		x := newStore(dir)
		must(t, x.UnlockPassword(testPassword))
		findHost(t, x, "h1")
		names, _ := filepath.Glob(filepath.Join(dir, backupDir, "*.tpv"))
		for _, name := range names {
			raw, err := os.ReadFile(name)
			must(t, err)
			_, err = parseFile(raw)
			must(t, err)
		}
	}
}

func TestConcurrentUse(t *testing.T) {
	s, dir, _ := created(t)
	addHost(t, s, "h1")
	var wg sync.WaitGroup
	var fired atomic.Int32
	s.OnChange(func() { fired.Add(1) })
	for range 8 {
		wg.Go(func() {
			for range 20 {
				if err := s.Update(func(d *model.Data) error { d.Hosts[0].Port++; return nil }); err != nil {
					t.Error(err)
				}
			}
		})
		wg.Go(func() {
			last := 0
			for range 500 {
				_ = s.View(func(d *model.Data) error {
					if d.Hosts[0].Port < last {
						t.Error("went back in time")
					}
					last = d.Hosts[0].Port
					return s.View(func(*model.Data) error { return nil })
				})
				_, _ = s.Raw()
				_, _ = s.SubKey("x")
				_ = s.ID()
			}
		})
	}
	wg.Wait()
	if h := findHost(t, s, "h1"); h.Port != 22+160 || fired.Load() != 160 {
		t.Fatalf("lost updates: port %d, %d callbacks", h.Port, fired.Load())
	}
	// Lock in the middle of everything: calls end with ErrLocked, never a panic.
	for range 4 {
		wg.Go(func() {
			for {
				if err := s.Update(func(d *model.Data) error { d.Hosts[0].Port++; return nil }); err != nil {
					if !errors.Is(err, ErrLocked) {
						t.Error(err)
					}
					return
				}
			}
		})
	}
	time.Sleep(20 * time.Millisecond)
	s.Lock()
	wg.Wait()
	must(t, newStore(dir).UnlockPassword(testPassword))
}

// Views must stay fast while a save waits for the disk.
func TestViewDoesNotWaitForUpdate(t *testing.T) {
	s, _, _ := created(t)
	must(t, s.Update(func(d *model.Data) error {
		d.Hosts = append(d.Hosts, sampleHost("h"))
		return s.View(func(old *model.Data) error {
			if len(old.Hosts) != 0 {
				t.Error("View sees an unsaved change")
			}
			return nil
		})
	}))
}

func manyHosts(t testing.TB) (dir string, dek []byte) {
	s, dir, _ := created(t)
	must(t, s.Update(func(d *model.Data) error {
		for i := range 100 {
			d.Hosts = append(d.Hosts, sampleHost(model.NewID()))
			d.KnownHosts = append(d.KnownHosts, model.KnownHost{Meta: model.Meta{ID: fmt.Sprint(i), UpdatedAt: 1}, Addr: hostAddr, Key: strings.Repeat("A", 372)})
		}
		for range 5 {
			d.Keys = append(d.Keys, model.Key{Meta: model.Meta{ID: model.NewID(), UpdatedAt: 1}, Private: strings.Repeat("k", 2600)})
		}
		return nil
	}))
	dek, err := s.ExportKey()
	must(t, err)
	return dir, dek
}

func TestUnlockKeyIsFast(t *testing.T) {
	dir, dek := manyHosts(t)
	s := newStore(dir)
	start := time.Now()
	must(t, s.UnlockKey(dek))
	took := time.Since(start)
	t.Logf("UnlockKey with 100 hosts, file of %d bytes: %v", len(readVault(t, dir)), took)
	if took > 100*time.Millisecond {
		t.Errorf("too slow: %v", took)
	}
}

func BenchmarkUnlockKey100Hosts(b *testing.B) {
	dir, dek := manyHosts(b)
	for b.Loop() {
		must(b, newStore(dir).UnlockKey(dek))
	}
}

func BenchmarkUpdate100Hosts(b *testing.B) {
	dir, dek := manyHosts(b)
	s := newStore(dir)
	must(b, s.UnlockKey(dek))
	for b.Loop() {
		must(b, s.Update(func(d *model.Data) error { d.Hosts[0].Port++; return nil }))
	}
}
