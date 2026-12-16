package main

import (
	"context"
	"encoding/binary"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"

	"golang.org/x/sys/windows"

	"termipug/internal/conpty"
	"termipug/internal/i18n"
	"termipug/internal/model"
)

// Linux systems on this computer (WSL) open like hosts, without SSH. Their host
// id is the prefix and the name, and they are never stored.
const wslPrefix = "wsl:"

type WSLDistro struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	OS   string `json:"os"`
}

var errWSLStart = i18n.Error("WSL không mở được bản Linux này. Hãy thử mở nó từ menu Start để xem lỗi.")

// wslExe is the one that comes with Windows, not whatever PATH finds first.
func wslExe() string {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		dir = filepath.Join(os.Getenv("SystemRoot"), "System32")
	}
	return filepath.Join(dir, "wsl.exe")
}

// WSLDistros is empty on a computer without WSL.
func (a *App) WSLDistros() []WSLDistro {
	ctx, cancel := context.WithTimeout(a.ctx, 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, wslExe(), "--list", "--quiet")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	out, err := cmd.Output()
	if err != nil {
		return []WSLDistro{}
	}
	return parseWSLList(out)
}

// parseWSLList reads the output of wsl --list --quiet: UTF-16, or UTF-8 when
// WSL_UTF8 is set.
func parseWSLList(out []byte) []WSLDistro {
	text := string(out)
	if len(out) >= 2 && out[1] == 0 || strings.HasPrefix(text, "\xff\xfe") {
		u := make([]uint16, len(out)/2)
		for i := range u {
			u[i] = binary.LittleEndian.Uint16(out[2*i:])
		}
		text = string(utf16.Decode(u))
	}
	list := []WSLDistro{}
	for _, name := range strings.Split(text, "\n") {
		name = strings.Trim(name, "\uFEFF\r\x00 ")
		low := strings.ToLower(name)
		// These belong to other programs and have no shell for people.
		if name == "" || strings.HasPrefix(low, "docker-desktop") || strings.HasPrefix(low, "rancher-desktop") || strings.HasPrefix(low, "podman-machine") {
			continue
		}
		list = append(list, WSLDistro{ID: wslPrefix + name, Name: name, OS: wslOS(low)})
	}
	return list
}

func wslOS(name string) string {
	for _, p := range [][2]string{{"ubuntu", "ubuntu"}, {"debian", "debian"}, {"kali", "kali"}, {"alma", "almalinux"}, {"rocky", "rocky"},
		{"centos", "centos"}, {"fedora", "fedora"}, {"opensuse", "opensuse"}, {"suse", "suse"}, {"sles", "suse"}, {"oracle", "oracle"},
		{"arch", "arch"}, {"alpine", "alpine"}, {"nixos", "nixos"}, {"gentoo", "gentoo"}} {
		if strings.HasPrefix(name, p[0]) {
			return p[1]
		}
	}
	return "linux"
}

func wslHost(id string) (resolved, bool) {
	name, ok := strings.CutPrefix(id, wslPrefix)
	if !ok || name == "" {
		return resolved{}, false
	}
	return resolved{host: model.Host{Meta: model.Meta{ID: id}, Name: name, OS: wslOS(strings.ToLower(name)), OSManual: true}}, true
}

// startWSL is the local counterpart of sshx.Dial.
func (at *attempt) startWSL(name string) {
	ls := at.ls
	ls.mu.Lock()
	if !ls.live(at) {
		ls.mu.Unlock()
		at.Closed(nil)
		return
	}
	s, err := conpty.Start(windows.ComposeCommandLine([]string{wslExe(), "--distribution", name, "--cd", "~"}), at.cols, at.rows, wslHandler{at})
	if err == nil {
		at.sess = s
	}
	ls.mu.Unlock()
	if conpty.Missing(err) {
		err = errors.New(i18n.T("Máy này chưa cài WSL."))
	}
	if err != nil {
		at.Closed(err)
	}
}

// wslHandler puts the local reason in place of the general one.
type wslHandler struct{ *attempt }

func (h wslHandler) Closed(err error) {
	if err != nil {
		err = errWSLStart
	}
	h.attempt.Closed(err)
}
