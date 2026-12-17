//go:build windows

package rdp

import (
	"errors"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	credGeneric         = 1
	persistSession      = 1 // gone when the user signs out of Windows
	persistLocalMachine = 2
)

// cred is a generic credential in Windows Credential Manager.
type cred struct {
	user, password, comment string
	persist                 uint32
}

// credentialW is CREDENTIALW of wincred.h.
type credentialW struct {
	flags          uint32
	kind           uint32
	targetName     *uint16
	comment        *uint16
	lastWritten    windows.Filetime
	blobSize       uint32
	blob           *byte
	persist        uint32
	attributeCount uint32
	attributes     uintptr
	targetAlias    *uint16
	userName       *uint16
}

var (
	advapi32       = windows.NewLazySystemDLL("advapi32.dll")
	procCredRead   = advapi32.NewProc("CredReadW")
	procCredWrite  = advapi32.NewProc("CredWriteW")
	procCredDelete = advapi32.NewProc("CredDeleteW")
	procCredFree   = advapi32.NewProc("CredFree")
)

// readCred returns nil when there is no such credential.
func readCred(target string) (*cred, error) {
	name, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return nil, err
	}
	var p *credentialW
	if ok, _, err := procCredRead.Call(uintptr(unsafe.Pointer(name)), credGeneric, 0, uintptr(unsafe.Pointer(&p))); ok == 0 {
		if errors.Is(err, windows.ERROR_NOT_FOUND) {
			return nil, nil
		}
		return nil, err
	}
	defer procCredFree.Call(uintptr(unsafe.Pointer(p)))
	c := &cred{user: windows.UTF16PtrToString(p.userName), comment: windows.UTF16PtrToString(p.comment), persist: p.persist}
	if n := p.blobSize / 2; n > 0 {
		c.password = string(utf16.Decode(unsafe.Slice((*uint16)(unsafe.Pointer(p.blob)), n)))
	}
	return c, nil
}

// writeCred replaces the credential of that name.
func writeCred(target string, c cred) error {
	name, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	user, err := windows.UTF16PtrFromString(c.user)
	if err != nil {
		return err
	}
	w := credentialW{kind: credGeneric, targetName: name, userName: user, persist: c.persist}
	if c.comment != "" {
		if w.comment, err = windows.UTF16PtrFromString(c.comment); err != nil {
			return err
		}
	}
	if blob := utf16.Encode([]rune(c.password)); len(blob) > 0 {
		defer clear(blob)
		w.blob, w.blobSize = (*byte)(unsafe.Pointer(&blob[0])), uint32(len(blob)*2)
	}
	if ok, _, err := procCredWrite.Call(uintptr(unsafe.Pointer(&w)), 0); ok == 0 {
		return err
	}
	return nil
}

func deleteCred(target string) {
	if name, err := windows.UTF16PtrFromString(target); err == nil {
		_, _, _ = procCredDelete.Call(uintptr(unsafe.Pointer(name)), credGeneric, 0)
	}
}
