package main

import (
	"errors"
	"path/filepath"

	"termipug/internal/i18n"
)

// The language belongs to this computer and is needed before the vault opens,
// so it has a small file of its own.
type uiFile struct {
	Lang string `json:"lang"`
}

func (a *App) uiFile() string { return filepath.Join(a.localDir, "ui.json") }

// loadLang returns "" when nobody has chosen yet; the frontend then follows
// Windows and calls SetLanguage.
func (a *App) loadLang() string {
	l := loadJSON[uiFile](a.uiFile()).Lang
	if l == "" && a.store.Exists() {
		l = i18n.Vietnamese // used before there was a choice
	}
	i18n.Set(l)
	return l
}

func (a *App) SetLanguage(lang string) error {
	if lang != i18n.Vietnamese && lang != i18n.English {
		return errors.New("unknown language")
	}
	i18n.Set(lang)
	a.mu.Lock()
	a.lang = lang
	s, told := a.syncer, a.sync.Message != ""
	a.mu.Unlock()
	if s != nil && told {
		s.Kick() // its message is still in the other language
	}
	return saveJSON(a.uiFile(), uiFile{lang})
}
