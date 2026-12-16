//go:build windows

// Package keystore protects small secrets with Windows DPAPI, so that only the
// current Windows user on this computer can read them back.
package keystore

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"

	"termipug/internal/i18n"
)

// ErrUnprotect means the blob belongs to another user, computer or purpose, or
// is damaged. The caller should fall back to asking for the password.
var ErrUnprotect = i18n.Error("Không mở được dữ liệu đã lưu trên máy này. Hãy nhập lại mật khẩu chính hoặc đăng nhập lại.")

// Protect encrypts plain for the current Windows user. The same entropy, a name
// for the purpose of the secret, is needed to read it back.
func Protect(plain []byte, entropy string) ([]byte, error) {
	var out windows.DataBlob
	err := windows.CryptProtectData(newBlob(plain), nil, newBlob([]byte(entropy)), 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", i18n.T("Windows không mã hóa được dữ liệu để lưu trên máy này"), err)
	}
	return take(&out), nil
}

// Unprotect reverses Protect. Every failure matches ErrUnprotect.
func Unprotect(blob []byte, entropy string) ([]byte, error) {
	if len(blob) == 0 {
		return nil, ErrUnprotect
	}
	var out windows.DataBlob
	err := windows.CryptUnprotectData(newBlob(blob), nil, newBlob([]byte(entropy)), 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	if err != nil {
		return nil, fmt.Errorf("%w (%w)", ErrUnprotect, err)
	}
	return take(&out), nil
}

func newBlob(b []byte) *windows.DataBlob {
	if len(b) == 0 {
		// DPAPI wants a valid pointer even when there is nothing to read.
		return &windows.DataBlob{Data: new(byte)}
	}
	return &windows.DataBlob{Size: uint32(len(b)), Data: unsafe.SliceData(b)}
}

// take copies a buffer that Windows allocated, then wipes and frees it.
func take(b *windows.DataBlob) []byte {
	if b.Data == nil {
		return []byte{}
	}
	native := unsafe.Slice(b.Data, b.Size)
	out := make([]byte, len(native))
	copy(out, native)
	clear(native)
	windows.LocalFree(windows.Handle(unsafe.Pointer(b.Data)))
	return out
}
