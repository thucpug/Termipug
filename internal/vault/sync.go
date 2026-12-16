package vault

import (
	"bytes"

	"termipug/internal/model"
)

// Raw returns the encrypted file, for uploading or exporting. It also works
// while the vault is locked.
func (s *Store) Raw() ([]byte, error) {
	if st := s.current(); st != nil {
		return bytes.Clone(st.raw), nil
	}
	raw, _, err := s.readFile()
	return raw, err
}

// Install makes a downloaded file the vault of a computer that has none. The
// vault stays locked.
func (s *Store) Install(raw []byte) error {
	if _, err := parseRemote(raw); err != nil {
		return err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if s.Exists() {
		return errExists
	}
	return s.writeFile(raw, nil, "")
}

// MergeRemote merges another copy of this vault into the open one.
//
// changedLocal says that this computer got something new, remoteStale that the
// other copy lacks something, so Raw should be uploaded. After that upload both
// are false. Old tombstones are left out of the comparison: otherwise machines
// with different clocks would keep sending each other the same deleted records.
func (s *Store) MergeRemote(raw []byte) (changedLocal, remoteStale bool, err error) {
	_, err = s.locked(func(st *state) (bool, error) {
		f, err := parseRemote(raw)
		if err != nil {
			return false, err
		}
		if f.VaultID != st.hdr.VaultID {
			return false, ErrDifferentVault
		}
		changedLocal, remoteStale, err = s.mergeSame(st, f)
		return changedLocal, err
	})
	return changedLocal, remoteStale, err
}

// mergeSame merges a file with the same vault ID. The caller holds writeMu.
func (s *Store) mergeSame(st *state, f *vaultFile) (changedLocal, remoteStale bool, err error) {
	remote, err := f.decrypt(st.dek)
	if err != nil {
		return false, false, errRemoteCorrupt
	}
	now := s.now()
	merged, mine, theirs := Merge(*st.data, *remote), normalize(*st.data), normalize(*remote)
	for _, d := range []*model.Data{&merged, &mine, &theirs} {
		dropExpired(d, now)
	}
	h := st.hdr
	if f.newerThan(&h) {
		h = f.header
	}
	changedLocal = !sameHeader(&h, &st.hdr) || !sameData(&merged, &mine)
	remoteStale = !sameHeader(&h, &f.header) || !sameData(&merged, &theirs)
	if changedLocal {
		if err := s.save(st, h, st.dek, &merged); err != nil {
			return false, false, err
		}
	}
	return changedLocal, remoteStale, nil
}

// AdoptForeign turns the open vault into the one in raw: its ID, data key,
// password and recovery code, with the data of both. The old file becomes a
// backup. password belongs to raw; it is not needed if raw is a copy of this
// same vault, which is then merged like in MergeRemote.
//
// ExportKey and SubKey return other values afterwards.
func (s *Store) AdoptForeign(raw []byte, password string) error {
	return s.write(func(st *state) (bool, error) {
		f, err := parseRemote(raw)
		if err != nil {
			return false, err
		}
		if f.VaultID == st.hdr.VaultID {
			changed, _, err := s.mergeSame(st, f)
			return changed, err
		}
		dek, err := f.unwrapPassword(password)
		if err != nil {
			return false, err
		}
		theirs, err := f.decrypt(dek)
		if err != nil {
			return false, errRemoteCorrupt
		}
		merged := Merge(*st.data, *theirs)
		dropExpired(&merged, s.now())
		return true, s.save(st, f.header, dek, &merged)
	})
}

// parseRemote is parseFile for a file that did not come from this computer, so
// the message must not send the user to the backups folder.
func parseRemote(raw []byte) (*vaultFile, error) {
	f, err := parseFile(raw)
	if err == ErrCorrupt {
		return nil, errRemoteCorrupt
	}
	return f, err
}
