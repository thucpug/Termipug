// Package logs keeps the history of sessions and app events, and the output
// of SSH sessions, encrypted on disk.
//
// Every entry is one file of sealed records (see format.go). Files are
// append-only, so a crash loses at most the last unflushed second of output.
// List keeps an encrypted index (a cache that is rebuilt from the files when
// missing or unreadable) so that opening the Logs screen does not have to
// open every file.
package logs

import (
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/chacha20poly1305"

	"termipug/internal/i18n"
)

type Kind string

const (
	KindSession Kind = "session"
	KindSync    Kind = "sync"
	KindShare   Kind = "share"
	KindVault   Kind = "vault"
)

// Entry is one line of the history. Start and End are Unix milliseconds;
// End is 0 while a session is still being recorded.
type Entry struct {
	ID        string `json:"id"`
	Kind      Kind   `json:"kind"`
	Title     string `json:"title"`
	HostID    string `json:"hostId"`
	Target    string `json:"target"`
	Start     int64  `json:"start"`
	End       int64  `json:"end"`
	OK        bool   `json:"ok"`
	Result    string `json:"result"`
	HasOutput bool   `json:"hasOutput"`
}

// User-facing texts. List computes ResultInterrupted and ResultRunning, so
// they are in the current language; ResultAppClosed is written into the file
// and stays in the language it was written in.
func ResultInterrupted() string { return i18n.T("Bị ngắt giữa chừng") }
func ResultRunning() string     { return i18n.T("Đang diễn ra") }
func ResultAppClosed() string   { return i18n.T("Ứng dụng đóng khi phiên còn mở") }

var (
	ErrClosed        = i18n.Error("nhật ký đã đóng, hãy mở khóa lại ứng dụng")
	ErrEnded         = i18n.Error("phiên này đã kết thúc, không ghi thêm nhật ký được")
	ErrNotFound      = i18n.Error("không tìm thấy nhật ký này, có thể đã bị xóa")
	ErrCorrupt       = i18n.Error("nhật ký bị hỏng hoặc đã bị sửa, không đọc được")
	ErrUndecryptable = i18n.Error("không giải mã được nhật ký này, có thể nó được tạo bằng kho khác")
)

const (
	indexName  = "index.tpi"
	indexMagic = "TPLI"
	indexAAD   = "termipug-log-index/v1"
)

// now returns Unix milliseconds; tests replace it.
var now = func() int64 { return time.Now().UnixMilli() }

type Log struct {
	dir    string
	rec    cipher.AEAD // entry files
	idx    cipher.AEAD // index file
	idxMu  sync.Mutex  // serialises List and Prune (index read-modify-write)
	mu     sync.Mutex  // guards closed and active
	closed bool
	active map[string]*Recorder
}

// Open prepares dir for logs encrypted under key (32 bytes, for example a
// vault SubKey). Nothing is read until List or Read is called.
func Open(dir string, key []byte) (*Log, error) {
	if len(key) != 32 {
		return nil, errors.New(i18n.T("khóa nhật ký không hợp lệ (cần 32 byte)"))
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("%s: %w", i18n.T("không tạo được thư mục nhật ký %s", dir), err)
	}
	rec, err := deriveAEAD(key, "records")
	if err != nil {
		return nil, err
	}
	idx, err := deriveAEAD(key, "index")
	if err != nil {
		return nil, err
	}
	return &Log{dir: dir, rec: rec, idx: idx, active: map[string]*Recorder{}}, nil
}

func (l *Log) path(id string) string { return filepath.Join(l.dir, id+fileExt) }

// createFile makes a new entry file with a fresh random id.
func (l *Log) createFile() (string, []byte, *os.File, error) {
	for range 5 {
		id, err := newID()
		if err != nil {
			return "", nil, nil, err
		}
		f, err := os.OpenFile(l.path(id), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", nil, nil, fmt.Errorf("%s: %w", i18n.T("không tạo được file nhật ký"), err)
		}
		fid, _ := parseID(id)
		return id, fid, f, nil
	}
	return "", nil, nil, errors.New(i18n.T("không tạo được file nhật ký"))
}

func (l *Log) isClosed() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.closed
}

// Event records a finished app event (sync, share, vault...) in one write.
func (l *Log) Event(kind Kind, title, result string, ok bool) error {
	if l.isClosed() {
		return ErrClosed
	}
	id, fid, f, err := l.createFile()
	if err != nil {
		return err
	}
	t := now()
	hdr, _ := json.Marshal(headerRec{Kind: kind, Title: title, Start: t})
	end, _ := json.Marshal(endRec{End: t, OK: ok, Result: result})
	buf := []byte(fileMagic)
	buf = append(buf, sealFrame(l.rec, fid, 0, typeHeader, hdr)...)
	endFrame := sealFrame(l.rec, fid, 1, typeEnd, end)
	buf = append(buf, endFrame...)
	buf = append(buf, trailer(1, len(endFrame))...)
	_, err = f.Write(buf)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(l.path(id))
		return fmt.Errorf("%s: %w", i18n.T("không ghi được nhật ký"), err)
	}
	return nil
}

// List returns every readable entry, newest first. Files written under
// another key are skipped and left alone.
func (l *Log) List() ([]Entry, error) {
	if l.isClosed() {
		return nil, ErrClosed
	}
	return l.entries()
}

// indexItem caches what List needs about one file. Size tells whether the
// file changed since it was inspected; files only ever grow.
//
// The cache holds no text of our own: an interrupted entry is marked Cut and
// List adds ResultInterrupted in the current language. Entry was "e" when the
// cache held that text; such items have no Entry now and are inspected again.
type indexItem struct {
	Size  int64  `json:"s"`
	Bad   bool   `json:"b,omitempty"` // does not decrypt with this key
	Cut   bool   `json:"c,omitempty"` // no end record: interrupted
	Entry *Entry `json:"n,omitempty"`
}

func (l *Log) entries() ([]Entry, error) {
	l.idxMu.Lock()
	defer l.idxMu.Unlock()

	des, err := os.ReadDir(l.dir)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", i18n.T("không đọc được thư mục nhật ký"), err)
	}
	active := map[string]Entry{}
	l.mu.Lock()
	for id, r := range l.active {
		active[id] = r.entry
	}
	l.mu.Unlock()

	old := l.loadIndex()
	next := make(map[string]indexItem, len(des))
	changed := false
	out := make([]Entry, 0, len(des))
	for _, de := range des {
		name := de.Name()
		id, isLog := strings.CutSuffix(name, fileExt)
		if !isLog || de.IsDir() {
			continue
		}
		if _, valid := parseID(id); !valid {
			continue
		}
		if e, ok := active[id]; ok {
			e.Result = ResultRunning()
			out = append(out, e)
			continue
		}
		info, err := de.Info()
		if err != nil {
			continue
		}
		it, ok := old[id]
		if !ok || it.Size != info.Size() || (!it.Bad && it.Entry == nil) {
			it, err = l.inspect(id)
			if err != nil {
				continue // I/O problem: try again next time
			}
			it.Size = info.Size()
			changed = true
		}
		next[id] = it
		if !it.Bad {
			e := *it.Entry
			e.ID = id
			if it.Cut {
				e.Result = ResultInterrupted()
			}
			out = append(out, e)
		}
	}
	if changed || len(next) != len(old) {
		l.saveIndex(next) // a cache: failing to save only costs speed
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Start != out[j].Start {
			return out[i].Start > out[j].Start
		}
		return out[i].ID > out[j].ID
	})
	return out, nil
}

// inspect reads the header and the end of one file. It returns Bad for files
// that do not decrypt, and an error only for I/O problems.
func (l *Log) inspect(id string) (indexItem, error) {
	fid, _ := parseID(id)
	fr, f, err := newFrameReader(l.path(id), l.rec, fid)
	if errors.Is(err, errAuth) {
		return indexItem{Bad: true}, nil
	}
	if err != nil {
		return indexItem{}, err
	}
	defer f.Close()
	typ, plain, err := fr.next()
	if err == errAuth || err == errTorn || err == io.EOF || (err == nil && typ != typeHeader) {
		return indexItem{Bad: true}, nil
	}
	if err != nil {
		return indexItem{}, err
	}
	var h headerRec
	if json.Unmarshal(plain, &h) != nil {
		return indexItem{Bad: true}, nil
	}
	e := &Entry{ID: id, Kind: h.Kind, Title: h.Title, HostID: h.HostID, Target: h.Target, Start: h.Start, HasOutput: h.Output}

	if end, ok := readEndFromTrailer(f, fr.size, l.rec, fid); ok {
		e.End, e.OK, e.Result = end.End, end.OK, end.Result
		return indexItem{Entry: e}, nil
	}

	// Slow path: walk the whole file to find the end record or the time of
	// the last record that was written before the app stopped.
	last := h.Start
	for {
		typ, plain, err := fr.next()
		if err == nil && (typ == typeChunk || typ == typeNote) {
			if t, _, err := splitTimed(plain); err == nil && t > last {
				last = t
			}
			continue
		}
		if err == nil && typ == typeEnd {
			var end endRec
			if json.Unmarshal(plain, &end) == nil {
				e.End, e.OK, e.Result = end.End, end.OK, end.Result
				return indexItem{Entry: e}, nil
			}
		}
		if err != nil && err != io.EOF && err != errTorn && err != errAuth {
			return indexItem{}, err
		}
		break // end of file, torn tail, or a damaged record: stop here
	}
	e.End, e.OK = last, false
	return indexItem{Entry: e, Cut: true}, nil
}

func (l *Log) loadIndex() map[string]indexItem {
	items := map[string]indexItem{}
	raw, err := os.ReadFile(filepath.Join(l.dir, indexName))
	n := len(indexMagic) + chacha20poly1305.NonceSizeX
	if err != nil || len(raw) < n || string(raw[:len(indexMagic)]) != indexMagic {
		return items
	}
	plain, err := l.idx.Open(nil, raw[len(indexMagic):n], raw[n:], []byte(indexAAD))
	if err != nil {
		return items
	}
	if json.Unmarshal(plain, &items) != nil {
		return map[string]indexItem{}
	}
	return items
}

func (l *Log) saveIndex(items map[string]indexItem) error {
	plain, err := json.Marshal(items)
	if err != nil {
		return err
	}
	nonce := make([]byte, chacha20poly1305.NonceSizeX)
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	raw := append([]byte(indexMagic), nonce...)
	raw = l.idx.Seal(raw, nonce, plain, []byte(indexAAD))
	final := filepath.Join(l.dir, indexName)
	tmp := final + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, final); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// Read returns the recorded output of an entry as plain text, without
// terminal control codes. Only the last 2 MiB of text are returned.
func (l *Log) Read(id string) (string, error) {
	if l.isClosed() {
		return "", ErrClosed
	}
	fid, ok := parseID(id)
	if !ok {
		return "", ErrNotFound
	}
	fr, f, err := newFrameReader(l.path(id), l.rec, fid)
	if errors.Is(err, os.ErrNotExist) {
		return "", ErrNotFound
	}
	if errors.Is(err, errAuth) {
		return "", ErrUndecryptable
	}
	if err != nil {
		return "", fmt.Errorf("%s: %w", i18n.T("không đọc được nhật ký"), err)
	}
	defer f.Close()

	typ, _, err := fr.next()
	switch {
	case err == errAuth || err == errTorn || err == io.EOF || (err == nil && typ != typeHeader):
		return "", ErrUndecryptable
	case err != nil:
		return "", fmt.Errorf("%s: %w", i18n.T("không đọc được nhật ký"), err)
	}

	var t textRenderer
	for {
		typ, plain, err := fr.next()
		if err == io.EOF || err == errTorn {
			break
		}
		if err == errAuth {
			return "", ErrCorrupt
		}
		if err != nil {
			return "", fmt.Errorf("%s: %w", i18n.T("không đọc được nhật ký"), err)
		}
		if typ == typeEnd {
			break
		}
		_, data, err := splitTimed(plain)
		if err != nil {
			return "", ErrCorrupt
		}
		switch typ {
		case typeChunk:
			t.Write(data)
		case typeNote:
			if string(data) == capMarker {
				t.Note(capNote())
			} else {
				t.Note(string(data)) // written before capMarker
			}
		default:
			return "", ErrCorrupt
		}
	}
	return t.String(), nil
}

// Prune deletes finished entries that ended more than keepDays days ago.
// Open sessions and files that do not decrypt are never deleted.
// keepDays <= 0 keeps everything.
func (l *Log) Prune(keepDays int) error {
	if l.isClosed() {
		return ErrClosed
	}
	if keepDays <= 0 {
		return nil
	}
	list, err := l.entries()
	if err != nil {
		return err
	}
	cutoff := now() - int64(keepDays)*24*int64(time.Hour/time.Millisecond)
	var firstErr error
	for _, e := range list {
		if e.End == 0 || e.End >= cutoff {
			continue
		}
		l.mu.Lock()
		_, open := l.active[e.ID]
		l.mu.Unlock()
		if open {
			continue
		}
		if err := os.Remove(l.path(e.ID)); err != nil && !errors.Is(err, os.ErrNotExist) && firstErr == nil {
			firstErr = fmt.Errorf("%s: %w", i18n.T("không xóa được nhật ký cũ"), err)
		}
	}
	return firstErr
}

// Close ends every open recorder and stops accepting new entries.
func (l *Log) Close() error {
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return nil
	}
	l.closed = true
	open := make([]*Recorder, 0, len(l.active))
	for _, r := range l.active {
		open = append(open, r)
	}
	l.mu.Unlock()

	var firstErr error
	for _, r := range open {
		if err := r.End(false, ResultAppClosed()); err != nil && err != ErrEnded && firstErr == nil {
			firstErr = err
		}
		<-r.done // also waits for an End that another goroutine started
	}
	return firstErr
}
