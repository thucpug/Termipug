//go:build windows

package keystore

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	for _, plain := range [][]byte{{}, {0}, []byte("super-secret-key"), bytes.Repeat([]byte{0xA5}, 100_000)} {
		for _, entropy := range []string{"", "termipug/dek"} {
			blob, err := Protect(plain, entropy)
			if err != nil {
				t.Fatalf("Protect(%d bytes, %q): %v", len(plain), entropy, err)
			}
			if len(plain) > 8 && bytes.Contains(blob, plain[:8]) {
				t.Fatal("blob contains plaintext")
			}
			got, err := Unprotect(blob, entropy)
			if err != nil {
				t.Fatalf("Unprotect(%d bytes, %q): %v", len(plain), entropy, err)
			}
			if !bytes.Equal(got, plain) {
				t.Fatalf("round trip changed %d bytes", len(plain))
			}
		}
	}
}

func TestUnprotectRejects(t *testing.T) {
	const secret = "super-secret-key"
	blob, err := Protect([]byte(secret), "right")
	if err != nil {
		t.Fatal(err)
	}
	flipped := bytes.Clone(blob)
	flipped[len(flipped)-5] ^= 1
	for name, c := range map[string]struct {
		blob    []byte
		entropy string
	}{
		"wrong entropy": {blob, "wrong"},
		"no entropy":    {blob, ""},
		"flipped":       {flipped, "right"},
		"truncated":     {blob[:len(blob)/2], "right"},
		"empty":         {nil, "right"},
		"garbage":       {[]byte("not a blob"), "right"},
	} {
		got, err := Unprotect(c.blob, c.entropy)
		if !errors.Is(err, ErrUnprotect) || got != nil {
			t.Errorf("%s: got %d bytes, err %v", name, len(got), err)
		} else if strings.Contains(err.Error(), secret) {
			t.Errorf("%s: error leaks the secret", name)
		}
	}
}
