//go:build windows

// Package rdp opens the Remote Desktop window of Windows (mstsc.exe) and signs
// in with a given password.
//
// mstsc takes no password on its command line. It looks in Windows Credential
// Manager for an entry named after the address, so the password is lent to it
// there while the window is open.
package rdp

import (
	"net"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Target is the computer to open. Without Password, Windows asks for it.
type Target struct {
	Addr     string
	Port     int
	User     string
	Password string
}

// Window is a running mstsc.
type Window struct {
	pid  uint32
	done chan struct{}
}

// command is replaced in tests.
var command = func(t Target) *exec.Cmd {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		dir = `C:\Windows\System32`
	}
	return exec.Command(filepath.Join(dir, "mstsc.exe"), "/v:"+net.JoinHostPort(t.Addr, strconv.Itoa(t.Port)))
}

// Open returns as soon as the window is starting. Whether the login works is
// between Windows, the user and the server.
func Open(t Target) (*Window, error) {
	var l *loan
	if t.Password != "" {
		l = lend(t) // when Windows does not keep passwords, it asks
	}
	cmd := command(t)
	if err := cmd.Start(); err != nil {
		l.giveBack()
		return nil, err
	}
	w := &Window{pid: uint32(cmd.Process.Pid), done: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		l.giveBack()
		close(w.done)
	}()
	return w, nil
}

// Wait returns when the window is closed and the password is taken back.
func (w *Window) Wait() { <-w.done }

// ---- the password ----

// mark tells the entries of Termipug, also those left by a crash, from what
// the user has saved in Windows.
const mark = "Termipug"

// loan is an entry used by one or more windows to the same address.
type loan struct {
	target  string
	windows int
	own     *cred // what the user had there
}

var (
	loansMu sync.Mutex
	loans   = map[string]*loan{}
)

func lend(t Target) *loan {
	loansMu.Lock()
	defer loansMu.Unlock()
	target := "TERMSRV/" + strings.ToLower(t.Addr)
	l := loans[target]
	if l == nil {
		l = &loan{target: target}
		own, err := readCred(target)
		if err != nil {
			return nil // it could not be put back
		}
		if own != nil && own.comment != mark {
			l.own = own
		}
	}
	if writeCred(target, cred{user: t.User, password: t.Password, comment: mark, persist: persistSession}) != nil {
		return nil
	}
	loans[target] = l
	l.windows++
	return l
}

func (l *loan) giveBack() {
	if l == nil {
		return
	}
	loansMu.Lock()
	defer loansMu.Unlock()
	if l.windows--; l.windows == 0 && loans[l.target] == l {
		l.end()
	}
}

// end is called with loansMu held.
func (l *loan) end() {
	delete(loans, l.target)
	if l.own == nil || writeCred(l.target, *l.own) != nil {
		deleteCred(l.target)
	}
}

// Forget takes back every password now. Open windows stay connected.
func Forget() {
	loansMu.Lock()
	defer loansMu.Unlock()
	for _, l := range loans {
		l.end()
	}
}

// ---- the window ----

var (
	user32         = windows.NewLazySystemDLL("user32.dll")
	procIsIconic   = user32.NewProc("IsIconic")
	procShowWindow = user32.NewProc("ShowWindow")
	procForeground = user32.NewProc("SetForegroundWindow")

	findMu   sync.Mutex // guards findPID and found
	findPID  uint32
	found    windows.HWND
	findNext = sync.OnceValue(func() uintptr { // callbacks are never freed, so there is one
		return windows.NewCallback(func(h windows.HWND, _ uintptr) uintptr {
			var pid uint32
			if _, err := windows.GetWindowThreadProcessId(h, &pid); err == nil && pid == findPID && windows.IsWindowVisible(h) {
				found = h
				return 0
			}
			return 1
		})
	})
)

// Focus brings the window to the front. It does nothing while the window is
// still starting.
func (w *Window) Focus() {
	findMu.Lock()
	defer findMu.Unlock()
	findPID, found = w.pid, 0
	_ = windows.EnumWindows(findNext(), unsafe.Pointer(nil)) // reports an error when stopped early
	if found == 0 {
		return
	}
	if min, _, _ := procIsIconic.Call(uintptr(found)); min != 0 {
		_, _, _ = procShowWindow.Call(uintptr(found), windows.SW_RESTORE)
	}
	_, _, _ = procForeground.Call(uintptr(found))
}
