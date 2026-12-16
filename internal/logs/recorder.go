package logs

import (
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"time"

	"termipug/internal/i18n"
)

// Limits of the recorder. Variables so tests can shorten the interval.
var (
	flushInterval       = time.Second
	flushSize           = 64 << 10
	maxOutput     int64 = 20 << 20
	maxChunk            = 1 << 20 // largest chunk record
)

// capMarker is written into the file in place of the note, so that Read shows
// capNote in the language of the moment.
const capMarker = "\x00capped"

func capNote() string {
	return i18n.T("[Phần còn lại của phiên không được ghi vì đã vượt quá 20 MiB.]")
}

// Recorder records the output of one session. Write only copies into a
// buffer; a background goroutine writes the buffer to disk about every
// second or every 64 KiB.
type Recorder struct {
	log    *Log
	id     string
	fid    []byte
	entry  Entry // as shown by List while the session is open
	output bool

	mu        sync.Mutex
	buf       []byte
	recorded  int64
	capped    bool
	ended     bool
	endOK     bool
	endResult string

	kick chan struct{}
	stop chan struct{}
	done chan struct{}

	// owned by the run goroutine until done is closed
	f       *os.File
	seq     uint64
	noted   bool
	lastErr error
}

// Begin starts a session entry. With withOutput false only the entry itself
// is kept and Write discards the output.
func (l *Log) Begin(title, hostID, target string, withOutput bool) (*Recorder, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return nil, ErrClosed
	}
	id, fid, f, err := l.createFile()
	if err != nil {
		return nil, err
	}
	start := now()
	hdr, _ := json.Marshal(headerRec{Kind: KindSession, Title: title, HostID: hostID, Target: target, Start: start, Output: withOutput})
	buf := append([]byte(fileMagic), sealFrame(l.rec, fid, 0, typeHeader, hdr)...)
	if _, err := f.Write(buf); err != nil {
		f.Close()
		os.Remove(l.path(id))
		return nil, fmt.Errorf("%s: %w", i18n.T("không ghi được nhật ký"), err)
	}
	r := &Recorder{
		log: l, id: id, fid: fid, output: withOutput,
		entry: Entry{ID: id, Kind: KindSession, Title: title, HostID: hostID, Target: target,
			Start: start, Result: ResultRunning(), HasOutput: withOutput},
		kick: make(chan struct{}, 1),
		stop: make(chan struct{}),
		done: make(chan struct{}),
		f:    f,
		seq:  1,
	}
	l.active[id] = r
	go r.run()
	return r, nil
}

// ID is the entry id, as returned by List.
func (r *Recorder) ID() string { return r.id }

// Write never waits for the disk. p is copied, so the caller may reuse it.
func (r *Recorder) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ended {
		return 0, ErrEnded
	}
	if !r.output || r.capped {
		return len(p), nil
	}
	q := p
	if room := maxOutput - r.recorded; int64(len(q)) > room {
		q = q[:room]
		r.capped = true
	}
	r.buf = append(r.buf, q...)
	r.recorded += int64(len(q))
	if len(r.buf) >= flushSize || r.capped {
		select {
		case r.kick <- struct{}{}:
		default:
		}
	}
	return len(p), nil
}

// End writes what is left and closes the entry. It waits for the disk.
func (r *Recorder) End(ok bool, result string) error {
	r.mu.Lock()
	if r.ended {
		r.mu.Unlock()
		return ErrEnded
	}
	r.ended, r.endOK, r.endResult = true, ok, result
	r.mu.Unlock()

	close(r.stop)
	<-r.done

	r.log.mu.Lock()
	delete(r.log.active, r.id)
	r.log.mu.Unlock()
	if r.lastErr != nil {
		return fmt.Errorf("%s: %w", i18n.T("không ghi được nhật ký phiên"), r.lastErr)
	}
	return nil
}

func (r *Recorder) run() {
	defer close(r.done)
	t := time.NewTicker(flushInterval)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			r.flush()
		case <-r.kick:
			r.flush()
		case <-r.stop:
			r.flush()
			r.finish()
			return
		}
	}
}

// writeFrame appends one record. After a failed write nothing more is
// written, so the file never gets frames at the wrong offset.
func (r *Recorder) writeFrame(typ byte, plain []byte) []byte {
	if r.lastErr != nil {
		return nil
	}
	frame := sealFrame(r.log.rec, r.fid, r.seq, typ, plain)
	if _, err := r.f.Write(frame); err != nil {
		r.lastErr = err
		return nil
	}
	r.seq++
	return frame
}

func (r *Recorder) flush() {
	r.mu.Lock()
	data := r.buf
	r.buf = nil
	capped := r.capped
	r.mu.Unlock()

	t := now()
	for len(data) > 0 {
		n := min(len(data), maxChunk)
		r.writeFrame(typeChunk, timedPayload(t, data[:n]))
		data = data[n:]
	}
	if capped && !r.noted {
		r.noted = true
		r.writeFrame(typeNote, timedPayload(t, []byte(capMarker)))
	}
}

func (r *Recorder) finish() {
	defer r.f.Close()
	if r.lastErr != nil {
		return
	}
	end, _ := json.Marshal(endRec{End: now(), OK: r.endOK, Result: r.endResult})
	seq := r.seq
	frame := sealFrame(r.log.rec, r.fid, seq, typeEnd, end)
	// End frame and trailer go out in one write.
	if _, err := r.f.Write(append(frame, trailer(seq, len(frame))...)); err != nil {
		r.lastErr = err
		return
	}
	r.seq++
	if err := r.f.Sync(); err != nil {
		r.lastErr = err
	}
}
