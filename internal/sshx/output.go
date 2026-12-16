package sshx

import (
	"io"
	"sync"
	"time"
)

const (
	maxChunk   = 32 << 10
	maxUnacked = 1 << 20
)

var coalesceDelay = 10 * time.Millisecond

// output sits between the SSH channel and Handler.Output. It joins small
// writes and holds the writer back while the UI is behind.
type output struct {
	deliver func([]byte)

	mu      sync.Mutex
	cond    *sync.Cond
	buf     []byte
	unacked int
	free    bool // the connection is gone: what is left is bounded, do not wait for acks
	ended   bool // no more writes are coming
	stopped bool

	wake chan struct{} // cuts the coalescing delay short
	done chan struct{} // closed when pump returns
}

func newOutput(deliver func([]byte)) *output {
	o := &output{deliver: deliver, wake: make(chan struct{}, 1), done: make(chan struct{})}
	o.cond = sync.NewCond(&o.mu)
	return o
}

// Write blocks while a full chunk is waiting. It is safe for the two copying
// goroutines (stdout, stderr) of an ssh.Session.
func (o *output) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	written := 0
	for len(p) > 0 {
		for len(o.buf) >= maxChunk && !o.stopped {
			o.cond.Wait()
		}
		if o.stopped {
			return written, io.ErrClosedPipe
		}
		n := min(maxChunk-len(o.buf), len(p))
		o.buf = append(o.buf, p[:n]...)
		p = p[n:]
		written += n
		if len(o.buf) >= maxChunk {
			o.hurry()
		}
		o.cond.Broadcast()
	}
	return written, nil
}

// pump delivers until finish or stop. Output after an idle moment goes out at
// once, so typing feels instant; a steady stream is joined.
func (o *output) pump() {
	defer close(o.done)
	var last time.Time
	var spare []byte
	o.mu.Lock()
	defer o.mu.Unlock()
	for {
		for !o.stopped && (len(o.buf) == 0 && !o.ended || len(o.buf) > 0 && o.unacked >= maxUnacked && !o.free && !o.ended) {
			o.cond.Wait()
		}
		if o.stopped || len(o.buf) == 0 {
			return
		}
		if d := coalesceDelay - time.Since(last); d > 0 && len(o.buf) < maxChunk && !o.ended {
			select { // drop a stale wake-up
			case <-o.wake:
			default:
			}
			o.mu.Unlock()
			t := time.NewTimer(d)
			select {
			case <-t.C:
			case <-o.wake:
			}
			t.Stop()
			o.mu.Lock()
			if o.stopped {
				return
			}
		}
		chunk := o.buf
		o.buf = spare[:0]
		o.unacked += len(chunk)
		o.cond.Broadcast()
		o.mu.Unlock()
		o.deliver(chunk)
		spare = chunk
		last = time.Now()
		o.mu.Lock()
	}
}

func (o *output) hurry() {
	select {
	case o.wake <- struct{}{}:
	default:
	}
}

func (o *output) set(flag *bool) {
	o.mu.Lock()
	*flag = true
	o.hurry()
	o.cond.Broadcast()
	o.mu.Unlock()
}

func (o *output) ack(n int) {
	if n <= 0 {
		return
	}
	o.mu.Lock()
	o.unacked = max(0, o.unacked-n)
	o.cond.Broadcast()
	o.mu.Unlock()
}

// release stops waiting for acks.
func (o *output) release() { o.set(&o.free) }

// finish delivers what is left (at most one chunk, acked or not) and waits for pump to return.
func (o *output) finish() {
	o.set(&o.ended)
	<-o.done
}

// stop drops what is left and unblocks everyone.
func (o *output) stop() { o.set(&o.stopped) }
