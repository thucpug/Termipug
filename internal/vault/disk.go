package vault

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"termipug/internal/i18n"
)

const (
	vaultName   = "vault.tpv"
	backupDir   = "backups"
	keepBackups = 5
)

// readFile returns the content of the vault file, checked but still encrypted.
func (s *Store) readFile() ([]byte, *vaultFile, error) {
	f, err := os.Open(s.path())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, &kindError{fs.ErrNotExist, i18n.Error("Chưa có vault trên máy này.")}
	}
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", i18n.T("Không mở được file vault"), err)
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxFileSize+1))
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", i18n.T("Không đọc được file vault"), err)
	}
	vf, err := parseFile(raw)
	if err != nil {
		return nil, nil, err
	}
	return raw, vf, nil
}

// writeFile replaces the vault file. old, the version being replaced, is
// backed up first; the copy in memory is used because it is known to be good.
func (s *Store) writeFile(raw, old []byte, oldID string) error {
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return fmt.Errorf("%s: %w", i18n.T("Không tạo được thư mục dữ liệu"), err)
	}
	if old != nil {
		if err := s.backup(old, oldID); err != nil {
			return fmt.Errorf("%s: %w", i18n.T("Không ghi được bản sao lưu nên chưa lưu thay đổi"), err)
		}
	}
	if err := replaceFile(s.path(), raw); err != nil {
		return fmt.Errorf("%s: %w", i18n.T("Không ghi được file vault, dữ liệu cũ vẫn giữ nguyên"), err)
	}
	return nil
}

// replaceFile writes a temporary file next to path, flushes it to the disk and
// renames it over path. A crash at any point leaves the old or the new content.
func replaceFile(path string, data []byte) error {
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = rename(tmp, path)
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}

// rename retries for about a second, because virus scanners and backup tools
// on Windows hold files open for a moment.
func rename(from, to string) (err error) {
	for wait := 5 * time.Millisecond; ; wait *= 2 {
		if err = os.Rename(from, to); err == nil || wait > 640*time.Millisecond {
			return err
		}
		time.Sleep(wait)
	}
}

type backupFile struct {
	name string
	seq  int
}

// backup saves old in the backups folder and keeps the latest few. Names carry
// the vault ID, so the backups of another vault are never pushed out, and a
// counter, so the order does not depend on the clock.
func (s *Store) backup(old []byte, id string) error {
	dir := filepath.Join(s.dir, backupDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	prefix := "vault-" + id[:8] + "-"
	var list []backupFile
	for _, e := range entries {
		rest, ok := strings.CutPrefix(e.Name(), prefix)
		digits, _, _ := strings.Cut(rest, "-")
		if seq, err := strconv.Atoi(digits); ok && err == nil && strings.HasSuffix(rest, ".tpv") {
			list = append(list, backupFile{e.Name(), seq})
		}
	}
	slices.SortFunc(list, func(a, b backupFile) int { return cmp.Compare(a.seq, b.seq) })
	seq := 1
	if len(list) > 0 {
		last := list[len(list)-1]
		// The same version can come twice when a save failed after its backup.
		if raw, err := os.ReadFile(filepath.Join(dir, last.name)); err == nil && bytes.Equal(raw, old) {
			return nil
		}
		seq = last.seq + 1
	}
	name := fmt.Sprintf("%s%06d-%s.tpv", prefix, seq, s.now().Format("20060102-150405"))
	if err := replaceFile(filepath.Join(dir, name), old); err != nil {
		return err
	}
	for i := range len(list) + 1 - keepBackups {
		_ = os.Remove(filepath.Join(dir, list[i].name)) // tried again next time
	}
	return nil
}

// removeLeftovers deletes temporary files of a process that was killed.
func (s *Store) removeLeftovers() {
	_ = os.Remove(s.path() + ".tmp")
	names, _ := filepath.Glob(filepath.Join(s.dir, backupDir, "*.tpv.tmp"))
	for _, name := range names {
		_ = os.Remove(name)
	}
}
