package sshkey

import (
	"errors"
	"io/fs"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ownerOnly gives access to the current user, SYSTEM and Administrators and
// inherits nothing. This is what ssh-keygen sets and what OpenSSH for Windows
// demands of a private key.
func ownerOnly(aceFlags string) (*windows.SecurityAttributes, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	sid := user.User.Sid.String()
	ace := func(who string) string { return "(A;" + aceFlags + ";FA;;;" + who + ")" }
	sd, err := windows.SecurityDescriptorFromString("O:" + sid + "D:P" + ace(sid) + ace("SY") + ace("BA"))
	if err != nil {
		return nil, err
	}
	sa := &windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(*sa))
	return sa, nil
}

// makePrivateDir creates dir unless it exists. An existing folder keeps its
// permissions.
func makePrivateDir(dir string) (made bool, err error) {
	if st, err := os.Stat(dir); err == nil {
		if !st.IsDir() {
			return false, fs.ErrExist
		}
		return false, nil
	}
	sa, err := ownerOnly("OICI")
	if err != nil {
		return false, err
	}
	name, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return false, err
	}
	err = windows.CreateDirectory(name, sa)
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return false, nil
	}
	return err == nil, err
}

// createPrivateFile is os.OpenFile with O_EXCL, with the permissions in place
// from the first moment.
func createPrivateFile(path string) (*os.File, error) {
	sa, err := ownerOnly("")
	if err != nil {
		return nil, err
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_WRITE, 0, sa, windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, &fs.PathError{Op: "create", Path: path, Err: err}
	}
	return os.NewFile(uintptr(h), path), nil
}
