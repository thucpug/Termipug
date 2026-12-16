package vault

import (
	"errors"
	"io/fs"
	"testing"

	"termipug/internal/i18n"
)

// Errors keep their kind in both languages and show the language of the
// moment, also when they were made before it changed.
func TestErrorsInBothLanguages(t *testing.T) {
	defer i18n.Set(i18n.Vietnamese)
	s := New(t.TempDir())
	if _, err := s.Create("mat-khau-dai"); err != nil {
		t.Fatal(err)
	}
	s.Lock()
	held := s.UnlockRecovery("ngan")
	i18n.Set(i18n.English)
	if !errors.Is(held, ErrWrongSecret) || held.Error() != "The recovery code must have 24 letters and digits. Check for missing or extra characters." {
		t.Errorf("%v", held)
	}
	if err := s.UnlockPassword("sai-mat-khau"); !errors.Is(err, ErrWrongSecret) || err.Error() != "The master password or recovery code is wrong." {
		t.Errorf("%v", err)
	}
	_, _, err := New(t.TempDir()).readFile()
	if !errors.Is(err, fs.ErrNotExist) || err.Error() != "There is no vault on this computer yet." {
		t.Errorf("%v", err)
	}
	i18n.Set(i18n.Vietnamese)
	if !errors.Is(held, ErrWrongSecret) || held.Error() != "Mã khôi phục phải gồm 24 chữ cái và chữ số. Hãy kiểm tra xem có thiếu hoặc thừa ký tự không." {
		t.Errorf("%v", held)
	}
}
