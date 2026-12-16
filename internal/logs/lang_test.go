package logs

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/chacha20poly1305"

	"termipug/internal/i18n"
)

// What List and Read compute follows the language of the moment; what was
// written keeps the language it was written in; the index holds no text of ours.
func TestListAndReadFollowTheLanguage(t *testing.T) {
	defer i18n.Set(i18n.Vietnamese)
	dir := t.TempDir()
	l := openLog(t, dir, key(1))

	cut := buildRaw(t, l, 1_000_000, []string{"một\r\n"}, false)
	cut.write(t, l, nil)
	running, _ := l.Begin("đang chạy", "", "u@a:22", false)
	defer running.End(true, "ok")
	if err := l.Event(KindVault, "Đổi mật khẩu chính", "Đã đổi", true); err != nil {
		t.Fatal(err)
	}

	results := func() map[string]string {
		m := map[string]string{}
		for _, e := range list(t, l) {
			m[e.Title] = e.Result
		}
		return m
	}
	if r := results(); r["đang chạy"] != "Đang diễn ra" || r["Đổi mật khẩu chính"] != "Đã đổi" {
		t.Fatalf("vi: %q", r)
	}
	i18n.Set(i18n.English)
	r := results()
	if r["đang chạy"] != "In progress" || r["Đổi mật khẩu chính"] != "Đã đổi" {
		t.Fatalf("en: %q", r)
	}
	if e, _ := find(list(t, l), cut.id); e.Result != "Interrupted" {
		t.Fatalf("en, interrupted: %+v", e)
	}

	raw, err := os.ReadFile(filepath.Join(dir, indexName))
	if err != nil {
		t.Fatal(err)
	}
	n := len(indexMagic) + chacha20poly1305.NonceSizeX
	plain, err := l.idx.Open(nil, raw[len(indexMagic):n], raw[n:], []byte(indexAAD))
	if err != nil {
		t.Fatal(err)
	}
	if s := string(plain); strings.Contains(s, "Interrupted") || strings.Contains(s, "Bị ngắt") {
		t.Errorf("the index holds a translated text: %s", s)
	}

	i18n.Set(i18n.Vietnamese)
	if e, _ := find(list(t, l), cut.id); e.Result != "Bị ngắt giữa chừng" {
		t.Fatalf("vi again, from the index: %+v", e)
	}
}

// An index written while it still held the text is inspected again.
func TestOldIndexWithTextIsNotUsed(t *testing.T) {
	dir := t.TempDir()
	l := openLog(t, dir, key(1))
	cut := buildRaw(t, l, 1_000_000, []string{"một\r\n"}, false)
	cut.write(t, l, nil)
	list(t, l)
	items := l.loadIndex()
	it := items[cut.id]
	old := map[string]map[string]any{cut.id: {"s": it.Size, "e": map[string]any{"id": cut.id, "kind": "session", "result": "Bị ngắt giữa chừng", "end": 1}}}
	plain, _ := json.Marshal(old)
	nonce := make([]byte, chacha20poly1305.NonceSizeX)
	raw := l.idx.Seal(append([]byte(indexMagic), nonce...), nonce, plain, []byte(indexAAD))
	if err := os.WriteFile(filepath.Join(dir, indexName), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	defer i18n.Set(i18n.Vietnamese)
	i18n.Set(i18n.English)
	if e, _ := find(list(t, l), cut.id); e.Result != "Interrupted" {
		t.Fatalf("got %+v", e)
	}
}

func TestCapNoteFollowsTheLanguage(t *testing.T) {
	defer i18n.Set(i18n.Vietnamese)
	old := maxOutput
	maxOutput = 1000
	t.Cleanup(func() { maxOutput = old })
	l := openLog(t, t.TempDir(), key(1))
	r, _ := l.Begin("lớn", "", "u@a:22", true)
	r.Write([]byte(strings.Repeat("x", 2000)))
	if err := r.End(true, "ok"); err != nil {
		t.Fatal(err)
	}
	i18n.Set(i18n.English)
	text, err := l.Read(r.ID())
	if err != nil || !strings.HasSuffix(text, "over 20 MiB.]") {
		t.Fatalf("%q, %v", text, err)
	}
	i18n.Set(i18n.Vietnamese)
	if text, _ := l.Read(r.ID()); !strings.HasSuffix(text, capNote()) || strings.Contains(text, capMarker) {
		t.Fatalf("%q", text)
	}
}

// A sentinel held while the language changes shows the new language and keeps
// its identity.
func TestSentinelAcrossLanguages(t *testing.T) {
	defer i18n.Set(i18n.Vietnamese)
	l := openLog(t, t.TempDir(), key(1))
	l.Close()
	_, err := l.Read("x")
	i18n.Set(i18n.English)
	if !errors.Is(err, ErrClosed) || err.Error() != "the log is closed; unlock the app again" {
		t.Fatalf("%v", err)
	}
}
