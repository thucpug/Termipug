package main

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/crypto/chacha20poly1305"

	"termipug/internal/i18n"
)

// writeFile replaces path atomically.
func writeFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = rename(f.Name(), path)
	}
	if err != nil {
		_ = os.Remove(f.Name())
	}
	return err
}

// rename tries a few times: on Windows a virus scanner or indexer may hold the
// old file for a moment.
func rename(from, to string) (err error) {
	for wait := 10 * time.Millisecond; ; wait *= 2 {
		if err = os.Rename(from, to); err == nil || wait > 320*time.Millisecond {
			return err
		}
		time.Sleep(wait)
	}
}

// loadJSON reads a small local file; a missing or damaged one gives the zero value.
func loadJSON[T any](path string) T {
	var v T
	b, err := os.ReadFile(path)
	if err != nil {
		return v
	}
	if json.Unmarshal(b, &v) != nil {
		var zero T
		return zero
	}
	return v
}

func saveJSON(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return writeFile(path, b)
}

// writeSealed encrypts a small local file. aad names what it is.
func writeSealed(path string, key, aad, data []byte) error {
	aead, err := chacha20poly1305.NewX(key)
	if err != nil {
		return err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	return writeFile(path, aead.Seal(nonce, nonce, data, aad))
}

func readSealed(path string, key, aad []byte) ([]byte, error) {
	blob, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	aead, err := chacha20poly1305.NewX(key)
	if err != nil {
		return nil, err
	}
	n := aead.NonceSize()
	if len(blob) < n {
		return nil, io.ErrUnexpectedEOF
	}
	return aead.Open(nil, blob[:n], blob[n:], aad)
}

var sealedKeyAAD = []byte("termipug/logs-key/v1")

func saveSealedKey(path string, key, wrap []byte) error {
	aead, err := chacha20poly1305.NewX(wrap)
	if err != nil {
		return err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	return writeFile(path, aead.Seal(nonce, nonce, key, sealedKeyAAD))
}

// loadSealedKey opens the key at path, creating it on first use. A key sealed
// under another vault is set aside, not deleted, and a new one takes its place.
func loadSealedKey(path string, wrap []byte) ([]byte, error) {
	blob, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	if err == nil {
		aead, err := chacha20poly1305.NewX(wrap)
		if err != nil {
			return nil, err
		}
		if len(blob) > aead.NonceSize() {
			n := aead.NonceSize()
			if key, err := aead.Open(nil, blob[:n], blob[n:], sealedKeyAAD); err == nil && len(key) == 32 {
				return key, nil
			}
		}
		if err := os.Rename(path, path+".old"); err != nil {
			return nil, errors.New(i18n.T("không thay được khóa log cũ: %v", err))
		}
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	return key, saveSealedKey(path, key, wrap)
}
