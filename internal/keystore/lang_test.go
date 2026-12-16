//go:build windows

package keystore

import (
	"errors"
	"testing"

	"termipug/internal/i18n"
)

func TestUnprotectErrorInEnglish(t *testing.T) {
	defer i18n.Set(i18n.Vietnamese)
	i18n.Set(i18n.English)
	_, err := Unprotect([]byte("not a blob"), "termipug/test")
	if !errors.Is(err, ErrUnprotect) || ErrUnprotect.Error() != "Couldn't open the data saved on this computer. Enter the master password again or sign in again." {
		t.Fatalf("%v", err)
	}
}
