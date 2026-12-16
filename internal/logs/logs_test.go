package logs

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"
)

func TestMain(m *testing.M) {
	flushInterval = 20 * time.Millisecond
	os.Exit(m.Run())
}

func key(b byte) []byte { return bytes.Repeat([]byte{b}, 32) }

func openLog(t *testing.T, dir string, k []byte) *Log {
	t.Helper()
	l, err := Open(dir, k)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	return l
}

func setClock(t *testing.T, ms int64) *atomic.Int64 {
	c := &atomic.Int64{}
	c.Store(ms)
	old := now
	now = func() int64 { return c.Load() }
	t.Cleanup(func() { now = old })
	return c
}

func list(t *testing.T, l *Log) []Entry {
	t.Helper()
	es, err := l.List()
	if err != nil {
		t.Fatal(err)
	}
	return es
}

func find(es []Entry, id string) (Entry, bool) {
	for _, e := range es {
		if e.ID == id {
			return e, true
		}
	}
	return Entry{}, false
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func fileSize(t *testing.T, path string) int64 {
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return st.Size()
}

// rawEntry builds an entry file frame by frame, to simulate crashes and
// attacks that the normal API cannot produce.
type rawEntry struct {
	id     string
	frames [][]byte
	endSeq uint64 // 0 = no end frame
}

func buildRaw(t *testing.T, l *Log, start int64, chunks []string, withEnd bool) rawEntry {
	t.Helper()
	id, err := newID()
	if err != nil {
		t.Fatal(err)
	}
	fid, _ := parseID(id)
	hdr, _ := json.Marshal(headerRec{Kind: KindSession, Title: "raw", Target: "u@h:22", Start: start, Output: true})
	e := rawEntry{id: id, frames: [][]byte{sealFrame(l.rec, fid, 0, typeHeader, hdr)}}
	for i, c := range chunks {
		e.frames = append(e.frames, sealFrame(l.rec, fid, uint64(i+1), typeChunk, timedPayload(start+int64(i+1)*1000, []byte(c))))
	}
	if withEnd {
		seq := uint64(len(chunks) + 1)
		end, _ := json.Marshal(endRec{End: start + int64(seq)*1000, OK: true, Result: "Đã đóng"})
		e.frames = append(e.frames, sealFrame(l.rec, fid, seq, typeEnd, end))
		e.endSeq = seq
	}
	return e
}

func (e rawEntry) bytes() []byte {
	b := []byte(fileMagic)
	for _, f := range e.frames {
		b = append(b, f...)
	}
	if e.endSeq != 0 {
		b = append(b, trailer(e.endSeq, len(e.frames[len(e.frames)-1]))...)
	}
	return b
}

func (e rawEntry) write(t *testing.T, l *Log, extra []byte) {
	t.Helper()
	if err := os.WriteFile(l.path(e.id), append(e.bytes(), extra...), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestSessionRoundTrip(t *testing.T) {
	l := openLog(t, t.TempDir(), key(1))
	r, err := l.Begin("Máy chủ web", "host-1", "root@10.0.0.1:22", true)
	if err != nil {
		t.Fatal(err)
	}
	r.Write([]byte("\x1b]0;root@web\x07\x1b[1;32mXin chào\x1b[0m\r\n"))
	r.Write([]byte("abc\rX\r\n$ "))
	if err := r.End(true, "Đã đóng"); err != nil {
		t.Fatal(err)
	}
	es := list(t, l)
	if len(es) != 1 {
		t.Fatalf("got %d entries", len(es))
	}
	e := es[0]
	if e.ID != r.ID() || e.Kind != KindSession || e.Title != "Máy chủ web" || e.HostID != "host-1" ||
		e.Target != "root@10.0.0.1:22" || !e.OK || e.Result != "Đã đóng" || !e.HasOutput ||
		e.Start == 0 || e.End < e.Start {
		t.Fatalf("bad entry %+v", e)
	}
	text, err := l.Read(e.ID)
	if err != nil {
		t.Fatal(err)
	}
	if text != "Xin chào\nXbc\n$" {
		t.Fatalf("got %q", text)
	}
}

func TestEvent(t *testing.T) {
	l := openLog(t, t.TempDir(), key(1))
	if err := l.Event(KindSync, "Đồng bộ Google Drive", "Không có mạng", false); err != nil {
		t.Fatal(err)
	}
	es := list(t, l)
	if len(es) != 1 {
		t.Fatalf("got %d entries", len(es))
	}
	e := es[0]
	if e.Kind != KindSync || e.Title != "Đồng bộ Google Drive" || e.Result != "Không có mạng" || e.OK || e.HasOutput || e.End == 0 {
		t.Fatalf("bad entry %+v", e)
	}
	if text, err := l.Read(e.ID); err != nil || text != "" {
		t.Fatalf("Read = %q, %v", text, err)
	}
}

func TestWithoutOutput(t *testing.T) {
	dir := t.TempDir()
	l := openLog(t, dir, key(1))
	r, err := l.Begin("db", "h", "u@db:22", false)
	if err != nil {
		t.Fatal(err)
	}
	before := fileSize(t, l.path(r.ID()))
	if n, err := r.Write([]byte("secret output")); n != 13 || err != nil {
		t.Fatalf("Write = %d, %v", n, err)
	}
	time.Sleep(60 * time.Millisecond)
	if fileSize(t, l.path(r.ID())) != before {
		t.Fatal("output was written although withOutput=false")
	}
	if err := r.End(true, "ok"); err != nil {
		t.Fatal(err)
	}
	e := list(t, l)[0]
	if e.HasOutput || e.Result != "ok" {
		t.Fatalf("bad entry %+v", e)
	}
	if text, _ := l.Read(e.ID); text != "" {
		t.Fatalf("got output %q", text)
	}
}

func TestWriteAfterEnd(t *testing.T) {
	l := openLog(t, t.TempDir(), key(1))
	r, _ := l.Begin("a", "", "u@a:22", true)
	if err := r.End(true, "ok"); err != nil {
		t.Fatal(err)
	}
	if n, err := r.Write([]byte("x")); n != 0 || !errors.Is(err, ErrEnded) {
		t.Fatalf("Write after End = %d, %v", n, err)
	}
	if err := r.End(true, "again"); !errors.Is(err, ErrEnded) {
		t.Fatalf("second End = %v", err)
	}
}

func TestBackgroundFlushWhileOpen(t *testing.T) {
	l := openLog(t, t.TempDir(), key(1))
	r, _ := l.Begin("a", "", "u@a:22", true)
	path := l.path(r.ID())
	before := fileSize(t, path)
	r.Write([]byte("đang chạy\r\n"))
	waitFor(t, "timed flush", func() bool { return fileSize(t, path) > before })

	e, _ := find(list(t, l), r.ID())
	if e.End != 0 || e.Result != ResultRunning() {
		t.Fatalf("open entry shown as %+v", e)
	}
	if text, err := l.Read(r.ID()); err != nil || text != "đang chạy" {
		t.Fatalf("Read while open = %q, %v", text, err)
	}
	r.End(true, "ok")
}

func TestFlushAt64KiB(t *testing.T) {
	old := flushInterval
	flushInterval = time.Hour
	defer func() { flushInterval = old }()

	l := openLog(t, t.TempDir(), key(1))
	r, _ := l.Begin("a", "", "u@a:22", true)
	path := l.path(r.ID())
	before := fileSize(t, path)
	r.Write(bytes.Repeat([]byte("y"), 1000))
	time.Sleep(50 * time.Millisecond)
	if fileSize(t, path) != before {
		t.Fatal("flushed before the interval or the size limit")
	}
	r.Write(bytes.Repeat([]byte("y"), flushSize))
	waitFor(t, "size flush", func() bool { return fileSize(t, path) > before })
	r.End(true, "ok")
}

func TestWriteDoesNotBlock(t *testing.T) {
	l := openLog(t, t.TempDir(), key(1))
	r, _ := l.Begin("a", "", "u@a:22", true)
	p := bytes.Repeat([]byte("z"), 32<<10)
	start := time.Now()
	for range 200 { // 6.4 MiB
		r.Write(p)
	}
	t.Logf("200 writes of 32 KiB took %v", time.Since(start))
	if err := r.End(true, "ok"); err != nil {
		t.Fatal(err)
	}
}

func TestOutputCap(t *testing.T) {
	l := openLog(t, t.TempDir(), key(1))
	r, _ := l.Begin("lớn", "", "u@a:22", true)
	line := []byte(strings.Repeat("dữ liệu ", 10) + "\r\n")
	total := 0
	for total < 21<<20 {
		n, err := r.Write(line)
		if err != nil || n != len(line) {
			t.Fatalf("Write = %d, %v", n, err)
		}
		total += n
	}
	if err := r.End(true, "ok"); err != nil {
		t.Fatal(err)
	}
	if size := fileSize(t, l.path(r.ID())); size > maxOutput+1<<20 {
		t.Fatalf("file is %d bytes, cap not applied", size)
	}
	text, err := l.Read(r.ID())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(text, truncatedNote()) || !strings.HasSuffix(text, capNote()) {
		t.Fatalf("notes missing: %q ... %q", text[:100], text[len(text)-100:])
	}
	if len(text) > readCap+len(truncatedNote())+1 || !utf8.ValidString(text) {
		t.Fatalf("bad text: %d bytes, valid=%v", len(text), utf8.ValidString(text))
	}
}

func TestTornLastRecord(t *testing.T) {
	dir := t.TempDir()
	l := openLog(t, dir, key(1))
	// The second chunk splits "à" (c3 a0) between two records.
	e := buildRaw(t, l, 1_000_000, []string{"một\r\nch\xc3", "\xa0o\r\n", "ba\r\n"}, false)
	extra := sealFrame(l.rec, mustFID(e.id), 4, typeChunk, timedPayload(9_000_000, []byte("mất\r\n")))

	tails := map[string][]byte{
		"partial frame":     extra[:len(extra)/2],
		"partial head":      extra[:3],
		"zero filled":       make([]byte, 200),
		"garbage full size": append(extra[:frameHead:frameHead], bytes.Repeat([]byte{7}, len(extra)-frameHead)...),
	}
	for name, tail := range tails {
		e.write(t, l, tail)
		got, ok := find(list(t, l), e.id)
		if !ok {
			t.Fatalf("%s: entry not listed", name)
		}
		if got.Result != ResultInterrupted() || got.OK || got.End != 1_000_000+3000 {
			t.Fatalf("%s: got %+v", name, got)
		}
		text, err := l.Read(e.id)
		if err != nil || text != "một\nchào\nba" {
			t.Fatalf("%s: Read = %q, %v", name, text, err)
		}
	}

	// Header only: listed as interrupted at its start time.
	h := buildRaw(t, l, 5_000_000, nil, false)
	h.write(t, l, nil)
	if got, _ := find(list(t, l), h.id); got.Result != ResultInterrupted() || got.End != 5_000_000 {
		t.Fatalf("header only: %+v", got)
	}
}

func mustFID(id string) []byte {
	b, ok := parseID(id)
	if !ok {
		panic(id)
	}
	return b
}

func TestCrashOfRunningApp(t *testing.T) {
	dir := t.TempDir()
	l1, _ := Open(dir, key(1)) // never closed: the "process" dies
	r, _ := l1.Begin("a", "", "u@a:22", true)
	r.Write([]byte("trước khi tắt\r\n"))
	waitFor(t, "flush", func() bool { s, _ := l1.Read(r.ID()); return s != "" })

	l2 := openLog(t, dir, key(1))
	e, ok := find(list(t, l2), r.ID())
	if !ok || e.Result != ResultInterrupted() || e.End < e.Start {
		t.Fatalf("got %+v", e)
	}
	if text, _ := l2.Read(r.ID()); text != "trước khi tắt" {
		t.Fatalf("got %q", text)
	}
	r.End(true, "ok") // stop the goroutine of l1
}

func TestTamperAndSwap(t *testing.T) {
	l := openLog(t, t.TempDir(), key(1))
	chunks := []string{"một\r\n", "hai\r\n", "ba\r\n"}
	orig := buildRaw(t, l, 1_000_000, chunks, true)
	orig.write(t, l, nil)
	if text, err := l.Read(orig.id); err != nil || text != "một\nhai\nba" {
		t.Fatalf("intact: %q, %v", text, err)
	}

	clone := func() rawEntry {
		c := orig
		c.frames = make([][]byte, len(orig.frames))
		for i, f := range orig.frames {
			c.frames[i] = bytes.Clone(f)
		}
		return c
	}
	expectCorrupt := func(name string, e rawEntry) {
		t.Helper()
		e.write(t, l, nil)
		if text, err := l.Read(e.id); !errors.Is(err, ErrCorrupt) {
			t.Errorf("%s: Read = %q, %v; want ErrCorrupt", name, text, err)
		}
	}

	c := clone()
	c.frames[2][len(c.frames[2])-20] ^= 1
	expectCorrupt("flipped ciphertext bit", c)

	c = clone()
	c.frames[2][4] = typeNote
	expectCorrupt("changed type", c)

	c = clone()
	c.frames[1], c.frames[2] = c.frames[2], c.frames[1]
	expectCorrupt("swapped chunks", c)

	c = clone()
	c.frames = append(c.frames[:2:2], c.frames[3:]...)
	expectCorrupt("dropped middle chunk", c)

	c = clone()
	c.frames = append(c.frames[:2:2], c.frames[1:]...)
	expectCorrupt("duplicated chunk", c)

	// The same chunk, at the same position, from another file.
	other := buildRaw(t, l, 1_000_000, chunks, true)
	c = clone()
	c.frames[2] = other.frames[2]
	expectCorrupt("chunk from another file", c)

	// Renaming a file to another id makes it unreadable; it is skipped, not deleted.
	orig.write(t, l, nil)
	newName, _ := newID()
	if err := os.Rename(l.path(orig.id), l.path(newName)); err != nil {
		t.Fatal(err)
	}
	if _, ok := find(list(t, l), newName); ok {
		t.Fatal("renamed file was listed")
	}
	if _, err := l.Read(newName); !errors.Is(err, ErrUndecryptable) {
		t.Fatalf("renamed: %v", err)
	}
	if _, err := os.Stat(l.path(newName)); err != nil {
		t.Fatal("renamed file was deleted")
	}

	// A damaged end record is noticed as well.
	c = clone()
	c.frames[4][len(c.frames[4])-1] ^= 1
	expectCorrupt("damaged end", c)
}

func TestConcurrentWriters(t *testing.T) {
	l := openLog(t, t.TempDir(), key(1))
	const recorders, writers, lines = 8, 4, 300
	recs := make([]*Recorder, recorders)
	for i := range recs {
		r, err := l.Begin(fmt.Sprintf("phiên %d", i), "", "u@h:22", true)
		if err != nil {
			t.Fatal(err)
		}
		recs[i] = r
	}
	stop := make(chan struct{})
	var listing sync.WaitGroup
	listing.Add(1)
	go func() {
		defer listing.Done()
		for {
			select {
			case <-stop:
				return
			default:
				if _, err := l.List(); err != nil {
					t.Error(err)
					return
				}
			}
		}
	}()
	var wg sync.WaitGroup
	for i, r := range recs {
		for g := range writers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for n := range lines {
					r.Write([]byte(fmt.Sprintf("r%d-g%d-%d\r\n", i, g, n)))
				}
			}()
		}
	}
	wg.Add(1)
	go func() { // events at the same time
		defer wg.Done()
		for n := range 50 {
			if err := l.Event(KindVault, fmt.Sprintf("sự kiện %d", n), "ok", true); err != nil {
				t.Error(err)
			}
		}
	}()
	wg.Wait()
	for _, r := range recs {
		if err := r.End(true, "ok"); err != nil {
			t.Fatal(err)
		}
	}
	close(stop)
	listing.Wait()

	if es := list(t, l); len(es) != recorders+50 {
		t.Fatalf("got %d entries", len(es))
	}
	for i, r := range recs {
		text, err := l.Read(r.ID())
		if err != nil {
			t.Fatal(err)
		}
		got := strings.Split(text, "\n")
		if len(got) != writers*lines {
			t.Fatalf("recorder %d: %d lines", i, len(got))
		}
		seen := map[string]bool{}
		for _, s := range got {
			seen[s] = true
		}
		for g := range writers {
			for n := range lines {
				if !seen[fmt.Sprintf("r%d-g%d-%d", i, g, n)] {
					t.Fatalf("recorder %d lost line g%d-%d", i, g, n)
				}
			}
		}
	}
}

func TestList2000(t *testing.T) {
	dir := t.TempDir()
	l := openLog(t, dir, key(1))
	clock := setClock(t, 1_700_000_000_000)
	start := time.Now()
	for i := range 2000 {
		clock.Add(1000)
		if i%2 == 0 {
			if err := l.Event(KindSync, fmt.Sprintf("đồng bộ %d", i), "ok", true); err != nil {
				t.Fatal(err)
			}
			continue
		}
		r, err := l.Begin(fmt.Sprintf("phiên %d", i), "h", "u@h:22", true)
		if err != nil {
			t.Fatal(err)
		}
		r.Write([]byte("nội dung\r\n"))
		r.End(true, "ok")
	}
	t.Logf("writing 2000 entries took %v", time.Since(start))

	// On Windows the first open of a freshly written file is slow (antivirus
	// scan), whatever reads it. Pay that once here so the timings below
	// measure this package; in the app files are old by the time they are
	// listed, and the index means only new files are ever opened.
	start = time.Now()
	des, _ := os.ReadDir(dir)
	for _, de := range des {
		os.ReadFile(filepath.Join(dir, de.Name()))
	}
	t.Logf("first open of %d fresh files by the OS took %v", len(des), time.Since(start))

	timeList := func(name string) []Entry {
		start := time.Now()
		es := list(t, l)
		t.Logf("%s List of %d entries took %v", name, len(es), time.Since(start))
		return es
	}
	es := timeList("cold (builds index)")
	if len(es) != 2000 {
		t.Fatalf("got %d entries", len(es))
	}
	for i := 1; i < len(es); i++ {
		if es[i-1].Start < es[i].Start {
			t.Fatal("not newest first")
		}
	}
	timeList("warm")
	warmStart := time.Now()
	timeList("warm")
	if d := time.Since(warmStart); d > 2*time.Second {
		t.Fatalf("warm List too slow: %v", d)
	}

	clock.Add(1000)
	l.Event(KindShare, "mới", "ok", true)
	if es := timeList("one new"); len(es) != 2001 || es[0].Title != "mới" {
		t.Fatalf("new entry missing: %d, %q", len(es), es[0].Title)
	}

	os.Remove(filepath.Join(dir, indexName))
	if es := timeList("index deleted"); len(es) != 2001 {
		t.Fatalf("after index loss: %d", len(es))
	}
	os.WriteFile(filepath.Join(dir, indexName), []byte("TPLIgarbage-garbage-garbage-garbage-garbage"), 0o600)
	if es := timeList("index garbage"); len(es) != 2001 {
		t.Fatalf("after index damage: %d", len(es))
	}
}

func TestWrongKey(t *testing.T) {
	dir := t.TempDir()
	l1 := openLog(t, dir, key(1))
	r, _ := l1.Begin("a", "", "u@a:22", true)
	r.Write([]byte("bí mật\r\n"))
	r.End(true, "ok")
	l1.Event(KindVault, "Mở khóa", "ok", true)
	if n := len(list(t, l1)); n != 2 {
		t.Fatalf("got %d", n)
	}

	l2 := openLog(t, dir, key(2))
	if es := list(t, l2); len(es) != 0 {
		t.Fatalf("other key listed %d entries", len(es))
	}
	if _, err := l2.Read(r.ID()); !errors.Is(err, ErrUndecryptable) {
		t.Fatalf("Read with other key: %v", err)
	}
	setClock(t, time.Now().Add(1000*24*time.Hour).UnixMilli())
	if err := l2.Prune(1); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(l1.path(r.ID())); err != nil {
		t.Fatal("file of another key was deleted")
	}
	if es := list(t, l1); len(es) != 2 {
		t.Fatalf("original key lists %d entries after the other key rewrote the index", len(es))
	}
	if _, err := Open(dir, []byte("short")); err == nil {
		t.Fatal("short key accepted")
	}
}

func TestNoPlaintextOnDisk(t *testing.T) {
	dir := t.TempDir()
	l := openLog(t, dir, key(1))
	secrets := []string{"TIEUDE-BIMAT", "HOSTID-XYZ", "secret-host.example", "OUTPUT-SECRET", "mật khẩu", "SYNC-TITLE", "KET-QUA-RIENG", "session", "sync"}
	r, _ := l.Begin("TIEUDE-BIMAT", "HOSTID-XYZ", "root@secret-host.example:2222", true)
	r.Write([]byte("OUTPUT-SECRET mật khẩu\r\n"))
	open := r
	l.Event(KindSync, "SYNC-TITLE", "KET-QUA-RIENG", false)

	check := func(when string) {
		t.Helper()
		ents, _ := os.ReadDir(dir)
		for _, de := range ents {
			raw, err := os.ReadFile(filepath.Join(dir, de.Name()))
			if err != nil {
				t.Fatal(err)
			}
			for _, s := range secrets {
				if bytes.Contains(raw, []byte(s)) || strings.Contains(de.Name(), s) {
					t.Fatalf("%s: %q readable in %s", when, s, de.Name())
				}
			}
		}
	}
	waitFor(t, "flush", func() bool { s, _ := l.Read(open.ID()); return s != "" })
	list(t, l)
	check("while open")
	r.End(true, "KET-QUA-RIENG")
	list(t, l)
	check("after end")
}

func TestCloseEndsRecorders(t *testing.T) {
	dir := t.TempDir()
	l, _ := Open(dir, key(1))
	r1, _ := l.Begin("a", "", "u@a:22", true)
	r2, _ := l.Begin("b", "", "u@b:22", false)
	r1.Write([]byte("cuối\r\n"))
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := r1.Write([]byte("x")); !errors.Is(err, ErrEnded) {
		t.Fatalf("Write after Close: %v", err)
	}
	if _, err := l.Begin("c", "", "u@c:22", true); !errors.Is(err, ErrClosed) {
		t.Fatalf("Begin after Close: %v", err)
	}
	if err := l.Event(KindVault, "x", "y", true); !errors.Is(err, ErrClosed) {
		t.Fatalf("Event after Close: %v", err)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}

	l2 := openLog(t, dir, key(1))
	for _, id := range []string{r1.ID(), r2.ID()} {
		e, ok := find(list(t, l2), id)
		if !ok || e.Result != ResultAppClosed() || e.OK || e.End == 0 {
			t.Fatalf("got %+v", e)
		}
	}
	if text, _ := l2.Read(r1.ID()); text != "cuối" {
		t.Fatalf("got %q", text)
	}
}

func TestPrune(t *testing.T) {
	dir := t.TempDir()
	day := int64(24 * time.Hour / time.Millisecond)
	today := int64(1_800_000_000_000)
	clock := setClock(t, today-100*day)
	l := openLog(t, dir, key(1))

	l.Event(KindSync, "rất cũ", "ok", true)
	running, _ := l.Begin("đang mở từ lâu", "", "u@a:22", true)
	interrupted := buildRaw(t, l, today-60*day, []string{"x"}, false) // last record at -60 days
	interrupted.write(t, l, nil)

	foreign, _ := Open(dir, key(9))
	foreign.Event(KindSync, "kho khác", "ok", true)
	foreign.Close()

	clock.Store(today - 10*day)
	l.Event(KindSync, "mới", "ok", true)
	clock.Store(today)

	count := func() int {
		ents, _ := os.ReadDir(dir)
		n := 0
		for _, de := range ents {
			if strings.HasSuffix(de.Name(), fileExt) {
				n++
			}
		}
		return n
	}
	if err := l.Prune(0); err != nil || count() != 5 {
		t.Fatalf("Prune(0) removed files: %d, %v", count(), err)
	}
	if err := l.Prune(30); err != nil {
		t.Fatal(err)
	}
	var titles []string
	for _, e := range list(t, l) {
		titles = append(titles, e.Title)
	}
	if strings.Join(titles, ",") != "mới,đang mở từ lâu" {
		t.Fatalf("left %v", titles)
	}
	if count() != 3 {
		t.Fatalf("%d files left, want 3 (two entries and the foreign one)", count())
	}
	running.End(true, "ok")
}
