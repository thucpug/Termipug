package vault

import (
	"encoding/json"

	"termipug/internal/model"

	"golang.org/x/crypto/chacha20poly1305"
)

// A shared file is the magic, a nonce and the ciphertext. The magic is
// authenticated together with the content.
const shareMagic = "termipug-share-1"

// SealShare encrypts p with a 32-byte key.
func SealShare(p model.SharePayload, key []byte) ([]byte, error) {
	if len(key) != keySize {
		return nil, errShareKeySize
	}
	plain := canonical(p)
	defer clear(plain)
	s := seal(key, plain, []byte(shareMagic))
	raw := append([]byte(shareMagic), s.Nonce...)
	raw = append(raw, s.Data...)
	if len(raw) > maxFileSize {
		return nil, errTooLarge
	}
	return raw, nil
}

// OpenShare returns ErrWrongSecret when the key does not fit, which is what
// happens after the owner has changed it.
func OpenShare(raw, key []byte) (model.SharePayload, error) {
	var p model.SharePayload
	if len(key) != keySize {
		return p, errShareKeySize
	}
	const head = len(shareMagic) + chacha20poly1305.NonceSizeX
	if len(raw) < head+chacha20poly1305.Overhead || len(raw) > maxFileSize || string(raw[:len(shareMagic)]) != shareMagic {
		return p, errShareCorrupt
	}
	plain, err := sealed{raw[len(shareMagic):head], raw[head:]}.open(key, []byte(shareMagic))
	if err != nil {
		return p, errShareKey
	}
	defer clear(plain)
	if json.Unmarshal(plain, &p) != nil {
		return model.SharePayload{}, errShareCorrupt
	}
	return p, nil
}
