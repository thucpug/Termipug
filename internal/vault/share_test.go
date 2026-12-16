package vault

import (
	"bytes"
	"errors"
	"reflect"
	"strings"
	"testing"

	"termipug/internal/model"
)

func samplePayload() model.SharePayload {
	return model.SharePayload{
		GroupName: "Khách hàng", Owner: "a@example.com", UpdatedAt: 5,
		Hosts:      []model.Host{{Meta: model.Meta{ID: "h", UpdatedAt: 1}, Addr: "203.0.113.7", Password: "hunter2-root"}},
		Keys:       []model.Key{{Meta: model.Meta{ID: "k", UpdatedAt: 1}, Private: "PEM"}},
		KnownHosts: []model.KnownHost{},
	}
}

func TestShareRoundTrip(t *testing.T) {
	key := randomBytes(32)
	raw, err := SealShare(samplePayload(), key)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"hunter2-root", "203.0.113.7", "example.com"} {
		if bytes.Contains(raw, []byte(s)) {
			t.Errorf("%q is readable in the shared file", s)
		}
	}
	got, err := OpenShare(raw, key)
	if err != nil || !reflect.DeepEqual(got, samplePayload()) {
		t.Fatalf("got %+v, %v", got, err)
	}
	if _, err := OpenShare(raw, randomBytes(32)); !errors.Is(err, ErrWrongSecret) {
		t.Errorf("wrong key: %v", err)
	}
	if _, err := OpenShare(raw, key[:5]); err == nil {
		t.Error("short key accepted")
	}
	if _, err := SealShare(samplePayload(), nil); err == nil {
		t.Error("missing key accepted")
	}
	for i := range raw {
		bad := bytes.Clone(raw)
		bad[i] ^= 0x20
		if _, err := OpenShare(bad, key); err == nil {
			t.Fatalf("flipped byte %d accepted", i)
		}
		if _, err := OpenShare(raw[:i], key); err == nil {
			t.Fatalf("file cut to %d bytes accepted", i)
		}
	}
}

func TestShareCode(t *testing.T) {
	const fileID = "1AbC_dEf-GhIjKlMnOpQrStUvWxYz012345"
	key := randomBytes(32)
	code := EncodeShareCode(fileID, key)
	if !strings.HasPrefix(code, "TPUG1-") {
		t.Fatal(code)
	}
	for name, in := range map[string]string{
		"exact":        code,
		"surrounded":   " \r\n\t" + code + " \n",
		"wrapped":      code[:20] + "\r\n" + code[20:50] + "\n  " + code[50:],
		"lower case":   strings.ToLower(code),
		"zero width":   code[:10] + "\u200b" + code[10:] + "\ufeff",
		"look-alikes":  "TPUG1-" + strings.NewReplacer("0", "O", "1", "l").Replace(code[6:]),
		"extra dashes": "TPUG1-" + code[6:15] + "\u2013" + code[15:],
	} {
		id, k, err := DecodeShareCode(in)
		if err != nil || id != fileID || !bytes.Equal(k, key) {
			t.Errorf("%s: id %q, err %v", name, id, err)
		}
	}
}

func TestShareCodeTypos(t *testing.T) {
	code := EncodeShareCode("1AbC_dEf-GhIjKlMnOpQrStUvWxYz012345", randomBytes(32))
	rejects := func(in string) {
		t.Helper()
		id, key, err := DecodeShareCode(in)
		if err == nil || id != "" || key != nil {
			t.Fatalf("accepted a wrong code")
		}
		if !strings.Contains(err.Error(), "Mã chia sẻ") || strings.Contains(err.Error(), code[10:30]) {
			t.Fatalf("bad message: %v", err)
		}
	}
	for i := range code {
		repl := byte('7')
		if code[i] == '7' {
			repl = '8'
		}
		if code[i] != '-' { // dashes are ignored
			rejects(code[:i] + string(repl) + code[i+1:])
			rejects(code[:i] + code[i+1:])
		}
		if i > 6 && code[i] != code[i-1] {
			rejects(code[:i-1] + string(code[i]) + string(code[i-1]) + code[i+1:])
		}
	}
	for _, in := range []string{"", "TPUG1", "TPUG1-", "xin chào", "TPUG1-***", strings.Repeat("A", 1<<20), "TPUG1-" + strings.Repeat("A", 1<<20)} {
		rejects(in)
	}
}

func TestShareCodeRefusesBadInput(t *testing.T) {
	if EncodeShareCode("id", []byte("short")) != "" || EncodeShareCode("", randomBytes(32)) != "" || EncodeShareCode("a/../b?x", randomBytes(32)) != "" {
		t.Fatal("made a code that could not be used")
	}
}
