// Package conpty runs a local console program in a Windows pseudo console, with
// the same calls as an SSH session.
package conpty

import (
	"errors"
	"os"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"termipug/internal/i18n"
)

const (
	gather  = 10 * time.Millisecond // output is collected this long
	chunk   = 32 << 10
	maxOpen = 1 << 20 // bytes not yet acknowledged before reading pauses
)

// ErrFailed reports a program that ended with an error right after it started.
var ErrFailed = errors.New("the program failed to start")

var errClosed = i18n.Error("Phiên này đã đóng.")

// Handler receives what happens. Closed is called exactly once, last.
type Handler interface {
	Opened()
	Output(p []byte) // p is only valid during the call
	Closed(err error)
}

type Session struct {
	mu      sync.Mutex
	console windows.Handle
	in      *os.File
	out     *os.File
	process windows.Handle
	closed  bool

	flow    *sync.Cond // guards pending
	flowMu  sync.Mutex
	pending int
}

// Start runs the command line cmd. Callbacks come from other goroutines.
func Start(cmd string, cols, rows int, h Handler) (*Session, error) {
	s := &Session{}
	s.flow = sync.NewCond(&s.flowMu)
	if err := s.start(cmd, cols, rows); err != nil {
		return nil, err
	}
	go s.run(h)
	return s, nil
}

func size(cols, rows int) windows.Coord {
	return windows.Coord{X: int16(min(max(cols, 2), 1000)), Y: int16(min(max(rows, 1), 1000))}
}

func (s *Session) start(cmd string, cols, rows int) error {
	var conIn, ourIn, ourOut, conOut windows.Handle
	if err := windows.CreatePipe(&conIn, &ourIn, nil, 0); err != nil {
		return err
	}
	if err := windows.CreatePipe(&ourOut, &conOut, nil, 0); err != nil {
		closeAll(conIn, ourIn)
		return err
	}
	err := windows.CreatePseudoConsole(size(cols, rows), conIn, conOut, 0, &s.console)
	closeAll(conIn, conOut) // the console has its own copies
	if err != nil {
		closeAll(ourIn, ourOut)
		return err
	}
	fail := func(err error) error {
		windows.ClosePseudoConsole(s.console)
		closeAll(ourIn, ourOut)
		return err
	}
	attrs, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return fail(err)
	}
	defer attrs.Delete()
	// This attribute takes the handle itself, not a pointer to it.
	if err := attrs.Update(windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, *(*unsafe.Pointer)(unsafe.Pointer(&s.console)), unsafe.Sizeof(s.console)); err != nil {
		return fail(err)
	}
	line, err := windows.UTF16PtrFromString(cmd)
	if err != nil {
		return fail(err)
	}
	var home *uint16
	if dir, err := os.UserHomeDir(); err == nil {
		home, _ = windows.UTF16PtrFromString(dir)
	}
	si := windows.StartupInfoEx{ProcThreadAttributeList: attrs.List()}
	si.Cb = uint32(unsafe.Sizeof(si))
	si.Flags = windows.STARTF_USESTDHANDLES // or the program would inherit ours
	var pi windows.ProcessInformation
	if err := windows.CreateProcess(nil, line, nil, nil, false, windows.EXTENDED_STARTUPINFO_PRESENT, nil, home, &si.StartupInfo, &pi); err != nil {
		return fail(err)
	}
	_ = windows.CloseHandle(pi.Thread)
	s.process = pi.Process
	s.in, s.out = os.NewFile(uintptr(ourIn), "conpty-in"), os.NewFile(uintptr(ourOut), "conpty-out")
	return nil
}

func closeAll(hs ...windows.Handle) {
	for _, h := range hs {
		_ = windows.CloseHandle(h)
	}
}

func (s *Session) run(h Handler) {
	h.Opened()
	var result error // set before the output ends
	began := time.Now()
	exited := make(chan struct{})
	go func() { // the program has ended: close the console, which ends the reading
		_, _ = windows.WaitForSingleObject(s.process, windows.INFINITE)
		var code uint32
		_ = windows.GetExitCodeProcess(s.process, &code)
		s.mu.Lock()
		if !s.closed && code != 0 && time.Since(began) < 2*time.Second {
			result = ErrFailed
		}
		s.mu.Unlock()
		close(exited) // the handle is not used here any more
		s.shut()
	}()

	data := make(chan []byte)
	go func() {
		defer close(data)
		for {
			b := make([]byte, chunk)
			n, err := s.out.Read(b)
			if n > 0 {
				data <- b[:n]
			}
			if err != nil {
				return
			}
		}
	}()
	var buf []byte
	for p := range data {
		buf = append(buf[:0], p...)
		timeout := time.After(gather)
	more:
		for len(buf) < chunk {
			select {
			case p, ok := <-data:
				if !ok {
					break more
				}
				buf = append(buf, p...)
			case <-timeout:
				break more
			}
		}
		s.wait(len(buf))
		h.Output(buf)
	}
	select {
	case <-exited:
	case <-time.After(3 * time.Second): // it ignored the closing of its console
		_ = windows.TerminateProcess(s.process, 1)
		<-exited
	}
	s.mu.Lock()
	_ = s.in.Close()
	_ = s.out.Close()
	closeAll(s.process)
	s.process = 0
	err := result
	s.mu.Unlock()
	h.Closed(err)
}

// wait blocks while too much output has not been drawn yet.
func (s *Session) wait(n int) {
	s.flowMu.Lock()
	for s.pending > maxOpen {
		s.flow.Wait()
	}
	s.pending += n
	s.flowMu.Unlock()
}

// Ack reports n bytes as drawn.
func (s *Session) Ack(n int) {
	s.flowMu.Lock()
	s.pending = max(s.pending-n, 0)
	s.flowMu.Unlock()
	s.flow.Broadcast()
}

func (s *Session) Write(p []byte) error {
	s.mu.Lock()
	in, closed := s.in, s.closed
	s.mu.Unlock()
	if closed {
		return errClosed
	}
	_, err := in.Write(p)
	return err
}

func (s *Session) Resize(cols, rows int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	return windows.ResizePseudoConsole(s.console, size(cols, rows))
}

// Latency is zero: nothing travels.
func (s *Session) Latency() time.Duration { return 0 }

// Close ends the program and returns at once.
func (s *Session) Close() { go s.shut() }

func (s *Session) shut() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	s.mu.Unlock()
	// Let the reader run dry: older Windows waits in ClosePseudoConsole until
	// the output has been read.
	s.flowMu.Lock()
	s.pending = -1 << 40
	s.flowMu.Unlock()
	s.flow.Broadcast()
	windows.ClosePseudoConsole(s.console)
}

// Missing tells whether the error means that a program is missing.
func Missing(err error) bool {
	return errors.Is(err, windows.ERROR_FILE_NOT_FOUND) || errors.Is(err, windows.ERROR_PATH_NOT_FOUND)
}
