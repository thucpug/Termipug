// Package vault keeps all user data in one encrypted file and merges copies of
// it from several computers.
//
// A random data key (DEK) encrypts the data. The file holds the DEK twice, once
// under the master password and once under the recovery code, so either can be
// changed without touching the other.
package vault

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"

	"termipug/internal/model"
)

// Store is the vault of this computer. It is safe for concurrent use inside
// one process; two processes must not use the same folder.
type Store struct {
	dir string
	kdf kdfParams        // for new passwords
	now func() time.Time // replaced in tests

	// writeMu is held by everything that changes the state, including the slow
	// parts: Argon2, the caller's edit and the disk. mu only guards the fields
	// below and is never held for long, so reading never waits for the disk.
	// writeMu is taken first.
	writeMu sync.Mutex
	mu      sync.RWMutex
	st      *state // nil when locked
	changed []func()
}

// state is one saved version of the vault. It is never modified, only replaced,
// except that dek is wiped once no version uses it any more.
type state struct {
	raw  []byte // the file
	hdr  header
	dek  []byte
	data *model.Data
}

// New returns a locked store for the vault in dir. It touches no file.
func New(dir string) *Store {
	return &Store{dir: dir, kdf: defaultKDF, now: time.Now}
}

func (s *Store) path() string { return filepath.Join(s.dir, vaultName) }

// Exists says whether this computer has a vault, readable or not.
func (s *Store) Exists() bool {
	_, err := os.Stat(s.path())
	return !errors.Is(err, fs.ErrNotExist)
}

func (s *Store) IsOpen() bool { return s.current() != nil }

// ID returns the vault ID, also while locked, or "" without a readable vault.
func (s *Store) ID() string {
	if st := s.current(); st != nil {
		return st.hdr.VaultID
	}
	_, f, err := s.readFile()
	if err != nil {
		return ""
	}
	return f.VaultID
}

func (s *Store) current() *state {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.st
}

// set replaces the state; nil locks the store.
func (s *Store) set(st *state) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if old := s.st; old != nil && (st == nil || &old.dek[0] != &st.dek[0]) {
		clear(old.dek)
	}
	s.st = st
}

// key returns a copy of the DEK. The copy is made under mu, because set wipes
// the original.
func (s *Store) key() ([]byte, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.st == nil {
		return nil, ErrLocked
	}
	return bytes.Clone(s.st.dek), nil
}

// Create makes a new vault and leaves it open. The recovery code is shown to
// the user once and is not stored anywhere.
func (s *Store) Create(password string) (recoveryCode string, err error) {
	if password == "" {
		return "", errEmptyPassword
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if s.Exists() {
		return "", errExists
	}
	dek, code := randomBytes(keySize), randomBytes(recoveryBytes)
	defer clear(code)
	h := header{Format: fileFormat, Version: fileVersion, VaultID: model.NewID(), HeaderUpdatedAt: s.now().UnixMilli()}
	h.wrapPassword(dek, password, s.kdf)
	h.wrapRecovery(dek, code)
	data := normalize(model.Data{Settings: model.DefaultSettings()})
	if err := s.save(nil, h, dek, &data); err != nil {
		return "", err
	}
	return formatRecovery(code), nil
}

func (s *Store) UnlockPassword(password string) error {
	return s.unlock(func(h *header) ([]byte, error) { return h.unwrapPassword(password) }, ErrCorrupt)
}

// UnlockRecovery ignores letter case, spaces and dashes in code.
func (s *Store) UnlockRecovery(code string) error {
	return s.unlock(func(h *header) ([]byte, error) {
		b, err := parseRecovery(code)
		if err != nil {
			return nil, err
		}
		defer clear(b)
		return h.unwrapRecovery(b)
	}, ErrCorrupt)
}

// UnlockKey opens the vault with a key from ExportKey, without Argon2. It
// returns ErrWrongSecret if the key does not fit; ask for the password then.
func (s *Store) UnlockKey(dek []byte) error {
	return s.unlock(func(*header) ([]byte, error) { return bytes.Clone(dek), nil }, ErrWrongSecret)
}

// unlock gets the DEK from unwrap. A DEK that does not open the data gives
// badData: a wrapped DEK is known to be right, one from outside is not.
func (s *Store) unlock(unwrap func(h *header) ([]byte, error), badData error) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	raw, f, err := s.readFile()
	if err != nil {
		return err
	}
	dek, err := unwrap(&f.header)
	if err != nil {
		return err
	}
	data, err := f.decrypt(dek)
	if err != nil {
		return badData
	}
	s.removeLeftovers()
	s.set(&state{raw: raw, hdr: f.header, dek: dek, data: data})
	return nil
}

// Lock forgets the key and the data. The key is wiped; Go gives no way to wipe
// strings, so the garbage collector frees those later.
func (s *Store) Lock() {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	s.set(nil)
}

// ExportKey returns a copy of the DEK. Whoever has it can open the vault.
func (s *Store) ExportKey() ([]byte, error) { return s.key() }

// SubKey derives a 32-byte key for another purpose. It stays the same when the
// password changes, but not after AdoptForeign.
func (s *Store) SubKey(purpose string) ([]byte, error) {
	dek, err := s.key()
	if err != nil {
		return nil, err
	}
	defer clear(dek)
	return derive(dek, nil, "termipug/v1/sub/"+purpose), nil
}

// View runs fn with the last saved data, which fn must not modify. It never
// waits for a running Update.
func (s *Store) View(fn func(d *model.Data) error) error {
	st := s.current()
	if st == nil {
		return ErrLocked
	}
	return fn(st.data)
}

// Update runs fn on a copy of the data and saves the copy. If fn or the disk
// fails, nothing changes. To delete a record set Deleted instead of removing it
// from its list, or the next sync brings it back; Update then blanks its
// secrets. A changed record whose UpdatedAt did not grow gets a new time.
//
// fn may call View but no method that changes the store.
func (s *Store) Update(fn func(d *model.Data) error) error {
	return s.change(func(st *state) (header, *model.Data, error) {
		d := cloneData(st.data)
		if err := fn(d); err != nil {
			return header{}, nil, err
		}
		d = cloneData(d) // fn may have kept references
		if !finishEdit(st.data, d, s.now()) {
			return header{}, nil, errBadID
		}
		return st.hdr, d, nil
	})
}

// ChangePassword leaves the recovery code and the data key as they are. The
// caller checks the old password with VerifyPassword.
func (s *Store) ChangePassword(newPassword string) error {
	return s.change(func(st *state) (header, *model.Data, error) {
		if newPassword == "" {
			return header{}, nil, errEmptyPassword
		}
		h := s.touched(st.hdr)
		h.wrapPassword(st.dek, newPassword, s.kdf)
		return h, st.data, nil
	})
}

// NewRecoveryCode replaces the recovery code; the old one stops working.
func (s *Store) NewRecoveryCode() (string, error) {
	code := randomBytes(recoveryBytes)
	defer clear(code)
	err := s.change(func(st *state) (header, *model.Data, error) {
		h := s.touched(st.hdr)
		h.wrapRecovery(st.dek, code)
		return h, st.data, nil
	})
	if err != nil {
		return "", err
	}
	return formatRecovery(code), nil
}

// touched gives a header a time above its current one, even with a slow clock.
func (s *Store) touched(h header) header {
	h.HeaderUpdatedAt = max(s.now().UnixMilli(), h.HeaderUpdatedAt+1)
	return h
}

// VerifyPassword checks the password of an open vault.
func (s *Store) VerifyPassword(password string) error {
	st := s.current()
	if st == nil {
		return ErrLocked
	}
	dek, err := st.hdr.unwrapPassword(password)
	clear(dek)
	return err
}

// OnChange registers fn to run after a change made on this computer is on the
// disk: Update, ChangePassword, NewRecoveryCode and AdoptForeign. Changes that
// arrive through MergeRemote are reported by its result instead. fn runs
// without any lock, so it may use the store.
func (s *Store) OnChange(fn func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.changed = append(s.changed, fn)
}

// change saves what build returns. It saves nothing if build fails or returns
// what is already there.
func (s *Store) change(build func(st *state) (header, *model.Data, error)) error {
	return s.write(func(st *state) (bool, error) {
		h, data, err := build(st)
		if err != nil || sameHeader(&h, &st.hdr) && sameData(data, st.data) {
			return false, err
		}
		return true, s.save(st, h, st.dek, data)
	})
}

// write runs fn on an open vault, with writeMu held, and then the OnChange
// callbacks if fn saved something.
func (s *Store) write(fn func(st *state) (saved bool, err error)) error {
	saved, err := s.locked(fn)
	if err != nil || !saved {
		return err
	}
	s.mu.RLock()
	callbacks := s.changed
	s.mu.RUnlock()
	for _, callback := range callbacks {
		callback()
	}
	return nil
}

func (s *Store) locked(fn func(st *state) (bool, error)) (bool, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	st := s.current()
	if st == nil {
		return false, ErrLocked
	}
	return fn(st)
}

// save writes a new version and makes it current. old is nil for a new vault.
// The caller holds writeMu and gives up data.
func (s *Store) save(old *state, h header, dek []byte, data *model.Data) error {
	raw, err := newFile(h, dek, data)
	if err != nil {
		return err
	}
	var oldRaw []byte
	var oldID string
	if old != nil {
		oldRaw, oldID = old.raw, old.hdr.VaultID
	}
	if err := s.writeFile(raw, oldRaw, oldID); err != nil {
		return err
	}
	s.set(&state{raw: raw, hdr: h, dek: dek, data: data})
	return nil
}

func sameHeader(a, b *header) bool   { return bytes.Equal(a.aad(), b.aad()) }
func sameData(a, b *model.Data) bool { return bytes.Equal(canonical(a), canonical(b)) }
