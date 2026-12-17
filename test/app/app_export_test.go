package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"termipug/internal/model"
	"termipug/internal/vault"
)

const filePass = "mật khẩu file"

// twoPCs returns an app with hosts and an empty one; a file saved by the first is
// what the second opens.
func twoPCs(t *testing.T) (from, to *App, ids map[string]string, file *string) {
	t.Helper()
	from, _ = testApp(t, t.TempDir())
	to, _ = testApp(t, t.TempDir())
	for _, a := range []*App{from, to} {
		if _, err := a.CreateVault(testMaster, false); err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	file = new(string)
	from.ask.save = func(_, name string) (string, error) { *file = filepath.Join(dir, name); return *file, nil }
	to.ask.open = func(string) (string, error) { return *file, nil }

	g, err := from.SaveGroup("", "Game")
	if err != nil {
		t.Fatal(err)
	}
	ids = map[string]string{}
	for _, in := range []HostInput{
		{Name: "A", Addr: "203.0.113.1", User: "root", Auth: model.AuthPassword, Password: pw("pw-A"), GroupIDs: []string{g.ID}, Note: "ghi chu rieng", ExpiresAt: "2027-01-02"},
		{Name: "Win", Addr: "203.0.113.2", User: "Administrator", Auth: model.AuthPassword, Password: pw("pw-W"), OS: osWindows},
		{Name: "May nay", Addr: "203.0.113.3", User: "root", Auth: model.AuthMachine},
		{Name: "Khong chon", Addr: "203.0.113.4", User: "root", Auth: model.AuthPassword, Password: pw("pw-X")},
	} {
		h, err := from.SaveHost(in)
		if err != nil {
			t.Fatal(err)
		}
		ids[h.Name] = h.ID
	}
	return from, to, ids, file
}

func byName(t *testing.T, a *App) map[string]HostView {
	t.Helper()
	l, err := a.List()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]HostView{}
	for _, h := range l.Hosts {
		out[h.Name] = h
	}
	return out
}

func TestExportImport(t *testing.T) {
	from, to, ids, file := twoPCs(t)
	in := ExportInput{IDs: []string{ids["A"], ids["Win"], ids["May nay"], "la"}, Password: filePass, Logins: true}
	name, err := from.ExportHosts(in)
	if err != nil || !strings.HasSuffix(name, bundleExt) {
		t.Fatal(name, err)
	}
	raw, _ := os.ReadFile(*file)
	for _, s := range []string{"pw-A", "203.0.113", "Game", "Administrator"} {
		if bytes.Contains(raw, []byte(s)) {
			t.Errorf("%s is readable in the file", s)
		}
	}

	if _, err := to.ImportHosts(filePass); err == nil {
		t.Fatal("imported without a file")
	}
	if n, err := to.PickImport(); err != nil || n != name {
		t.Fatal(n, err)
	}
	if _, err := to.ImportHosts("sai-mat-khau"); !errors.Is(err, vault.ErrBundlePassword) {
		t.Fatal(err)
	}
	res, err := to.ImportHosts(filePass)
	if err != nil || res != (ImportResult{Added: 3}) {
		t.Fatalf("%+v %v", res, err)
	}
	got := byName(t, to)
	if len(got) != 3 || got["A"].ID == ids["A"] || got["A"].Note != "" || got["A"].ExpiresAt != "" || !got["A"].CanEdit {
		t.Fatalf("%+v", got)
	}
	for n, want := range map[string]string{"A": "pw-A", "Win": "pw-W", "May nay": ""} {
		if p, err := to.RevealPassword(got[n].ID); err != nil || p != want || got[n].Auth != model.AuthPassword {
			t.Errorf("%s: %q %v", n, p, err)
		}
	}
	if got["Win"].OS != osWindows || got["Win"].Port != 3389 {
		t.Errorf("%+v", got["Win"])
	}
	if l, _ := to.List(); len(l.Groups) != 1 || l.Groups[0].Name != "Game" || l.Groups[0].Count != 1 {
		t.Errorf("%+v", l.Groups)
	}

	// Again, and into the list it came from: nothing is doubled or changed.
	for _, a := range []*App{to, from} {
		a.ask.open = func(string) (string, error) { return *file, nil }
		before := len(byName(t, a))
		if _, err := a.PickImport(); err != nil {
			t.Fatal(err)
		}
		if res, err := a.ImportHosts(filePass); err != nil || res != (ImportResult{Known: 3}) || len(byName(t, a)) != before {
			t.Errorf("%+v %v", res, err)
		}
	}
}

func TestExportChoices(t *testing.T) {
	from, to, ids, _ := twoPCs(t)
	if _, err := from.ExportHosts(ExportInput{IDs: []string{ids["A"]}, Password: "ngan"}); err == nil {
		t.Error("a short password")
	}
	if _, err := from.ExportHosts(ExportInput{Password: filePass}); err == nil {
		t.Error("nothing ticked")
	}
	if _, err := from.ExportHosts(ExportInput{IDs: []string{ids["A"]}, Password: filePass, Notes: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := to.PickImport(); err != nil {
		t.Fatal(err)
	}
	if _, err := to.ImportHosts(filePass); err != nil {
		t.Fatal(err)
	}
	if h := byName(t, to)["A"]; h.HasPassword || h.Note != "ghi chu rieng" || h.ExpiresAt != "2027-01-02" {
		t.Errorf("%+v", h)
	}
}

func TestBundleKeys(t *testing.T) {
	private := testPEM(t)
	k := model.Key{Meta: model.Meta{ID: "k1"}, Name: "Key chung", Private: private, Fingerprint: "SHA256:gia"}
	mine := model.Key{Meta: model.Meta{ID: "k2"}, Name: "Rieng", Private: private, Personal: true}
	d := &model.Data{Keys: []model.Key{k, mine}, Hosts: []model.Host{
		{Meta: model.Meta{ID: "1"}, Name: "a", Addr: "a.example", Port: 22, User: "root", Auth: model.AuthVault, KeyID: "k1"},
		{Meta: model.Meta{ID: "2"}, Name: "b", Addr: "b.example", Port: 22, User: "root", Auth: model.AuthVault, KeyID: "k1"},
		{Meta: model.Meta{ID: "3"}, Name: "c", Addr: "c.example", Port: 22, User: "root", Auth: model.AuthVault, KeyID: "k2"},
	}}
	b := bundleOf(d, ExportInput{IDs: []string{"1", "2", "3"}, Logins: true})
	if len(b.Keys) != 1 || b.Keys[0].ID != "k1" || b.Hosts[2].Auth != model.AuthPassword || b.Hosts[2].KeyID != "" {
		t.Fatalf("%+v", b)
	}
	to := &model.Data{}
	if res := takeBundle(to, b); res.Added != 3 || len(to.Keys) != 1 || to.Keys[0].ID == "k1" || to.Keys[0].Fingerprint == "SHA256:gia" ||
		to.Hosts[0].KeyID != to.Keys[0].ID || to.Hosts[1].KeyID != to.Keys[0].ID || to.Hosts[2].Auth != model.AuthPassword {
		t.Fatalf("%+v %+v", res, to)
	}
	if b := bundleOf(d, ExportInput{IDs: []string{"1"}}); len(b.Keys) != 0 || b.Hosts[0].Auth != model.AuthPassword {
		t.Errorf("keys without being asked: %+v", b)
	}
}

func TestHostileBundle(t *testing.T) {
	ok := model.Host{Name: "x", Addr: "203.0.113.9", Port: 22, User: "root", Auth: model.AuthVault, KeyID: "khong-co", ExpiresAt: "hom nay", GroupID: "khong-co"}
	bad := []model.Host{ok, ok, ok, ok, ok}
	bad[0].Addr = "203.0.113.9/../x"
	bad[1].Port = 70000
	bad[2].User = ""
	bad[3].Name = "\xff"
	bad[4].Password = strings.Repeat("x", 5000)
	mine := model.KnownHost{Meta: model.Meta{ID: "203.0.113.8:22 ssh-ed25519"}, Addr: "203.0.113.8:22", Type: "ssh-ed25519", Key: "cua-toi"}
	theirs := mine
	theirs.Key = "cua-ho"
	junk := model.KnownHost{Meta: model.Meta{ID: "203.0.113.9:22 ssh-ed25519"}, Addr: "203.0.113.9:22", Type: "ssh-ed25519", Key: "AAAA", Fingerprint: "SHA256:gia"}
	trusted := ok
	trusted.Addr = "203.0.113.8"
	d := &model.Data{KnownHosts: []model.KnownHost{mine}}
	res := takeBundle(d, vault.Bundle{Hosts: append(bad, ok, trusted), KnownHosts: []model.KnownHost{theirs, junk}})
	if res != (ImportResult{Added: 2, Skipped: 5}) {
		t.Fatalf("%+v", res)
	}
	if h := d.Hosts[0]; h.Auth != model.AuthPassword || h.ExpiresAt != "" || h.GroupID != "" {
		t.Errorf("%+v", h)
	}
	if len(d.KnownHosts) != 1 || d.KnownHosts[0].Key != "cua-toi" {
		t.Errorf("%+v", d.KnownHosts)
	}
}

func TestPickImportRefuses(t *testing.T) {
	a, _ := testApp(t, t.TempDir())
	p := filepath.Join(t.TempDir(), "x")
	a.ask.open = func(string) (string, error) { return p, nil }
	if _, err := a.PickImport(); err == nil {
		t.Error("a file that is not there")
	}
	for _, s := range []string{"", "{}", `{"format":"termipug-vault"}`, `{"format":"termipug-hosts","version":9}`,
		`{"format":"termipug-hosts","version":1,"kdf":{"name":"argon2id","memoryKiB":4000000000,"time":3,"threads":4,"salt":"AAAAAAAAAAAAAAAAAAAAAA=="}}`} {
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := a.PickImport(); !errors.Is(err, vault.ErrCorrupt) {
			t.Errorf("%.40s: %v", s, err)
		}
	}
}

func testPEM(t *testing.T) string {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	b, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(b))
}
