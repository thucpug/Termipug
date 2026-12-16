package main

import (
	"errors"
	"os"
	"strings"
	"time"

	"termipug/internal/i18n"
	"termipug/internal/logs"
	"termipug/internal/model"
)

type LogView struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Title     string `json:"title"`
	Target    string `json:"target"`
	Start     int64  `json:"start"`
	End       int64  `json:"end"`
	OK        bool   `json:"ok"`
	Result    string `json:"result"`
	HasOutput bool   `json:"hasOutput"`
}

func (a *App) openLog() (*logs.Log, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.log == nil {
		return nil, errors.New(i18n.T("Không mở được thư mục log trên máy này."))
	}
	return a.log, nil
}

func (a *App) Logs() ([]LogView, error) {
	l, err := a.openLog()
	if err != nil {
		return nil, err
	}
	list, err := l.List()
	out := make([]LogView, 0, len(list))
	for _, e := range list {
		out = append(out, LogView{ID: e.ID, Kind: string(e.Kind), Title: e.Title, Target: e.Target, Start: e.Start,
			End: e.End, OK: e.OK, Result: e.Result, HasOutput: e.HasOutput})
	}
	return out, err
}

func (a *App) ReadLog(id string) (string, error) {
	l, err := a.openLog()
	if err != nil {
		return "", err
	}
	return l.Read(id)
}

func (a *App) ExportLog(id string) error {
	text, err := a.ReadLog(id)
	if err != nil {
		return err
	}
	path, err := a.ask.save(i18n.T("Lưu nội dung phiên"), "termipug-log-"+time.Now().Format("20060102-150405")+".txt")
	if err != nil || path == "" {
		return err
	}
	return os.WriteFile(path, []byte(strings.ReplaceAll(text, "\n", "\r\n")), 0o600)
}

type Settings struct {
	FontFamily   string `json:"fontFamily"`
	FontSize     int    `json:"fontSize"`
	TermTheme    string `json:"termTheme"`
	NoSuggest    bool   `json:"noSuggest"`
	NoHighlight  bool   `json:"noHighlight"`
	NoStats      bool   `json:"noStats"`
	CopyOnSelect bool   `json:"copyOnSelect"`
	LogOutput    bool   `json:"logOutput"`
	LogKeepDays  int    `json:"logKeepDays"`
	Remember     bool   `json:"remember"` // changed through SetRemember
	DataPath     string `json:"dataPath"`
}

func (a *App) GetSettings() Settings {
	s := a.settings()
	return Settings{FontFamily: s.FontFamily, FontSize: s.FontSize, TermTheme: s.TermTheme, NoSuggest: s.NoSuggest, NoHighlight: s.NoHighlight, NoStats: s.NoStats, CopyOnSelect: s.CopyOnSelect, LogOutput: s.LogOutput,
		LogKeepDays: s.LogKeepDays, Remember: a.remembered(), DataPath: a.dataDir + `\vault.tpv`}
}

func (a *App) SaveSettings(s Settings) error {
	if s.LogKeepDays < 0 {
		s.LogKeepDays = 0
	}
	err := a.store.Update(func(d *model.Data) error {
		d.Settings = model.Settings{GroupOrder: d.Settings.GroupOrder, UpdatedAt: time.Now().UnixMilli(), FontFamily: s.FontFamily,
			FontSize: min(max(s.FontSize, 9), 28), TermTheme: s.TermTheme, NoSuggest: s.NoSuggest, NoHighlight: s.NoHighlight, NoStats: s.NoStats, CopyOnSelect: s.CopyOnSelect, LogOutput: s.LogOutput, LogKeepDays: s.LogKeepDays}
		return nil
	})
	if l, lerr := a.openLog(); err == nil && lerr == nil {
		go func() { _ = l.Prune(s.LogKeepDays) }()
	}
	return err
}

// ExportBackup saves a copy of the vault file. It stays encrypted.
func (a *App) ExportBackup() error {
	raw, err := a.store.Raw()
	if err != nil {
		return err
	}
	path, err := a.ask.save(i18n.T("Xuất bản sao lưu"), "termipug-"+time.Now().Format("20060102")+".tpv")
	if err != nil || path == "" {
		return err
	}
	return os.WriteFile(path, raw, 0o600)
}
