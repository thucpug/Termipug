package main

import (
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/chacha20poly1305"

	"termipug/internal/i18n"
)

// Commands typed in terminals, used for suggestions. They stay on this
// computer, encrypted like the logs, because commands may contain secrets.

const (
	maxHistory    = 2000
	maxHistoryCmd = 1000 // bytes
)

type HistoryEntry struct {
	Cmd  string `json:"cmd"`
	Host string `json:"host"` // host id, empty for quick connections
}

var historyAAD = []byte("termipug/history/v1")

func (a *App) historyFile() string { return filepath.Join(a.localDir, "history.dat") }

// loadHistory runs when the vault opens. A file that cannot be read gives an
// empty history; it is replaced at the next command.
func (a *App) loadHistory(logsKey []byte) {
	key, err := hkdf.Key(sha256.New, logsKey, nil, "termipug/history-key/v1", 32)
	if err != nil {
		return
	}
	var list []HistoryEntry
	if blob, err := os.ReadFile(a.historyFile()); err == nil {
		if aead, err := chacha20poly1305.NewX(key); err == nil && len(blob) > aead.NonceSize() {
			n := aead.NonceSize()
			if plain, err := aead.Open(nil, blob[:n], blob[n:], historyAAD); err == nil {
				_ = json.Unmarshal(plain, &list)
			}
		}
	}
	a.mu.Lock()
	a.history, a.historyKey = list, key
	a.mu.Unlock()
}

// CommandHistory is oldest first.
func (a *App) CommandHistory() []HistoryEntry {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]HistoryEntry{}, a.history...)
}

func (a *App) AddCommand(hostID, cmd string) {
	cmd = strings.TrimRight(cmd, " \t")
	// As in bash, a leading space means "do not remember this".
	if len(cmd) < 2 || len(cmd) > maxHistoryCmd || cmd[0] == ' ' || !utf8.ValidString(cmd) || strings.ContainsAny(cmd, "\r\n\x00\x1b") {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.historyKey == nil {
		return
	}
	for i, e := range a.history { // a repeated command moves to the end
		if e.Cmd == cmd && e.Host == hostID {
			a.history = append(a.history[:i:i], a.history[i+1:]...)
			break
		}
	}
	a.history = append(a.history, HistoryEntry{cmd, hostID})
	if extra := len(a.history) - maxHistory; extra > 0 {
		a.history = append([]HistoryEntry{}, a.history[extra:]...)
	}
	if a.historyTimer == nil {
		a.historyTimer = time.AfterFunc(3*time.Second, func() { _ = a.saveHistory() })
	}
}

func (a *App) saveHistory() error {
	a.historyMu.Lock() // one writer, so an older list never lands last
	defer a.historyMu.Unlock()
	a.mu.Lock()
	if a.historyTimer != nil {
		a.historyTimer.Stop()
		a.historyTimer = nil
	}
	key := a.historyKey
	plain, err := json.Marshal(a.history)
	a.mu.Unlock()
	if key == nil || err != nil {
		return err
	}
	aead, err := chacha20poly1305.NewX(key)
	if err != nil {
		return err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	return writeFile(a.historyFile(), aead.Seal(nonce, nonce, plain, historyAAD))
}

// closeHistory writes what is left and drops it from memory.
func (a *App) closeHistory() {
	a.mu.Lock()
	dirty := a.historyTimer != nil
	a.mu.Unlock()
	if dirty {
		_ = a.saveHistory()
	}
	a.historyMu.Lock() // not while the key is in use
	defer a.historyMu.Unlock()
	a.mu.Lock()
	clear(a.historyKey)
	a.history, a.historyKey = nil, nil
	a.mu.Unlock()
}

func (a *App) ClearHistory() error {
	a.mu.Lock()
	a.history = nil
	a.mu.Unlock()
	if err := a.saveHistory(); err != nil {
		return errors.New(i18n.T("Không xóa được lịch sử lệnh: %v", err))
	}
	return nil
}
