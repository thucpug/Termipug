package conpty

import (
	"bytes"
	"strings"
	"sync"
	"testing"
	"time"
)

type rec struct {
	mu     sync.Mutex
	out    bytes.Buffer
	opened int
	closed chan error
	s      *Session
	noAck  bool
}

func (r *rec) Opened() { r.mu.Lock(); r.opened++; r.mu.Unlock() }
func (r *rec) Output(p []byte) {
	r.mu.Lock()
	r.out.Write(p)
	s, no := r.s, r.noAck
	r.mu.Unlock()
	if s != nil && !no {
		s.Ack(len(p))
	}
}
func (r *rec) Closed(err error) { r.closed <- err; close(r.closed) }

func (r *rec) text() string { r.mu.Lock(); defer r.mu.Unlock(); return r.out.String() }

func (r *rec) wait(t *testing.T, want string) {
	t.Helper()
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if strings.Contains(r.text(), want) {
			return
		}
	}
	t.Fatalf("%q not seen in %q", want, r.text())
}

func start(t *testing.T, cmd string, noAck bool) (*Session, *rec) {
	t.Helper()
	r := &rec{closed: make(chan error, 2), noAck: noAck}
	s, err := Start(cmd, 100, 30, r)
	if err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	r.s = s
	r.mu.Unlock()
	t.Cleanup(s.Close)
	return s, r
}

func (r *rec) end(t *testing.T) {
	t.Helper()
	select {
	case err := <-r.closed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("not closed")
	}
	if _, again := <-r.closed; again {
		t.Fatal("closed twice")
	}
}

func TestInputOutputExit(t *testing.T) {
	s, r := start(t, "cmd.exe /q /k prompt $g", false)
	r.wait(t, ">")
	if err := s.Write([]byte("echo xin-%USERNAME:~0,0%chao\r")); err != nil {
		t.Fatal(err)
	}
	r.wait(t, "xin-chao")
	if err := s.Resize(77, 21); err != nil {
		t.Fatal(err)
	}
	_ = s.Write([]byte("mode con\r"))
	r.wait(t, "77")
	_ = s.Write([]byte("exit\r"))
	r.end(t)
	if r.opened != 1 {
		t.Fatal("opened", r.opened)
	}
	if s.Write([]byte("x")) == nil {
		t.Fatal("write after the end succeeded")
	}
	s.Close()
	s.Ack(5)
	_ = s.Resize(10, 10)
}

func TestCloseEndsTheProgram(t *testing.T) {
	s, r := start(t, "cmd.exe /q /k prompt $g", false)
	r.wait(t, ">")
	s.Close()
	r.end(t)
}

func TestCloseWhileOutputIsHeldBack(t *testing.T) {
	s, r := start(t, `cmd.exe /q /c for /l %i in (1,1,200000) do @echo 0123456789012345678901234567890123456789`, true)
	time.Sleep(2 * time.Second)
	if n := len(r.text()); n > 2*maxOpen {
		t.Fatalf("%d bytes came without an acknowledgement", n)
	}
	s.Close()
	r.end(t)
}

func TestMissingProgram(t *testing.T) {
	_, err := Start("khong-co-chuong-trinh-nay.exe", 80, 24, &rec{closed: make(chan error, 1)})
	if !Missing(err) {
		t.Fatal(err)
	}
}
