package sshx

import (
	"bytes"
	"sync"
	"testing"
	"time"
)

type sink struct {
	mu     sync.Mutex
	chunks [][]byte
	times  []time.Time
}

func (s *sink) deliver(p []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.chunks = append(s.chunks, bytes.Clone(p))
	s.times = append(s.times, time.Now())
}

func (s *sink) total() (n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.chunks {
		n += len(c)
	}
	return n
}

func (s *sink) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.chunks)
}

func startOutput(t *testing.T) (*output, *sink) {
	s := &sink{}
	o := newOutput(s.deliver)
	go o.pump()
	t.Cleanup(o.stop)
	return o, s
}

func TestOutputIdleIsImmediate(t *testing.T) {
	setVar(t, &coalesceDelay, time.Hour)
	o, s := startOutput(t)
	o.Write([]byte("a"))
	eventually(t, "first byte delivered without waiting for the delay", func() bool { return s.total() == 1 })
}

func TestOutputCoalesces(t *testing.T) {
	setVar(t, &coalesceDelay, 50*time.Millisecond)
	o, s := startOutput(t)
	for range 200 {
		o.Write([]byte("x"))
	}
	eventually(t, "all bytes delivered", func() bool { return s.total() == 200 })
	if n := s.count(); n > 5 {
		t.Errorf("200 quick writes became %d callbacks", n)
	}
}

func TestOutputFullChunkDoesNotWait(t *testing.T) {
	setVar(t, &coalesceDelay, time.Hour)
	o, s := startOutput(t)
	o.Write([]byte("x"))
	eventually(t, "first byte", func() bool { return s.total() == 1 })
	o.Write(make([]byte, 4*maxChunk))
	eventually(t, "full chunks delivered", func() bool { return s.total() == 1+4*maxChunk })
	for _, c := range s.chunks {
		if len(c) > maxChunk {
			t.Errorf("chunk of %d bytes", len(c))
		}
	}
}

func TestOutputBackPressure(t *testing.T) {
	o, s := startOutput(t)
	const size = 3 << 20
	done := make(chan struct{})
	go func() { o.Write(make([]byte, size)); close(done) }()
	eventually(t, "limit reached", func() bool { return s.total() >= maxUnacked })
	time.Sleep(50 * time.Millisecond)
	if n := s.total(); n > maxUnacked+maxChunk {
		t.Fatalf("%d bytes delivered without any ack", n)
	}
	select {
	case <-done:
		t.Fatal("writer was not held back")
	default:
	}
	acked := 0
	eventually(t, "everything delivered", func() bool {
		n := s.total()
		o.ack(n - acked)
		acked = n
		return n == size
	})
	waitFor(t, "writer", done)
}

func TestOutputFinishFlushesDespiteMissingAcks(t *testing.T) {
	o, s := startOutput(t)
	done := make(chan struct{})
	go func() { o.Write(make([]byte, 3<<20)); o.finish(); close(done) }()
	eventually(t, "limit reached", func() bool { return s.total() >= maxUnacked })
	o.release()
	waitFor(t, "finish", done)
	if s.total() != 3<<20 {
		t.Errorf("got %d bytes", s.total())
	}
}

func TestOutputStopUnblocks(t *testing.T) {
	o := newOutput(func([]byte) {})
	done := make(chan struct{})
	go func() {
		if _, err := o.Write(make([]byte, 2*maxChunk)); err == nil {
			t.Error("write succeeded after stop")
		}
		close(done)
	}()
	time.Sleep(10 * time.Millisecond)
	o.stop()
	o.stop()
	waitFor(t, "writer", done)
	o.ack(10)
	o.pump() // must return at once
}
