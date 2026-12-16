package vault

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"termipug/internal/model"

	"golang.org/x/crypto/chacha20poly1305"
)

const (
	fileFormat  = "termipug-vault"
	fileVersion = 1
	maxFileSize = 32 << 20
)

// header is everything in the file except the payload. All of it is
// authenticated when the payload is opened. Treat a header as immutable.
type header struct {
	Format          string    `json:"format"`
	Version         int       `json:"version"`
	VaultID         string    `json:"vaultId"`
	HeaderUpdatedAt int64     `json:"headerUpdatedAt"` // Unix ms of the last password or recovery change
	KDF             kdfParams `json:"kdf"`
	PasswordWrap    sealed    `json:"passwordWrap"` // the DEK under the password
	RecoveryWrap    sealed    `json:"recoveryWrap"` // the DEK under the recovery code
}

type vaultFile struct {
	header
	Payload sealed `json:"payload"` // model.Data as JSON
	// Checksum tells a damaged file from a wrong password. It is no protection
	// against tampering; the ciphers are.
	Checksum []byte `json:"checksum"`
}

func (h *header) aad() tuple {
	return tuple(nil).str(h.Format).num(uint64(h.Version)).str(h.VaultID).num(uint64(h.HeaderUpdatedAt)).kdf(h.KDF).
		bytes(h.PasswordWrap.Nonce).bytes(h.PasswordWrap.Data).
		bytes(h.RecoveryWrap.Nonce).bytes(h.RecoveryWrap.Data)
}

func (h *header) wrapPassword(dek []byte, password string, k kdfParams) {
	k.Salt = randomBytes(saltSize)
	kek := k.passwordKey(password)
	defer clear(kek)
	h.KDF, h.PasswordWrap = k, seal(kek, dek, passwordAAD(h.VaultID, k))
}

func (h *header) wrapRecovery(dek, code []byte) {
	kek := recoveryKey(code, h.VaultID)
	defer clear(kek)
	h.RecoveryWrap = seal(kek, dek, recoveryAAD(h.VaultID))
}

// unwrapPassword returns the DEK. It runs Argon2.
func (h *header) unwrapPassword(password string) ([]byte, error) {
	kek := h.KDF.passwordKey(password)
	defer clear(kek)
	dek, err := h.PasswordWrap.open(kek, passwordAAD(h.VaultID, h.KDF))
	if err != nil {
		return nil, ErrWrongSecret
	}
	return dek, nil
}

func (h *header) unwrapRecovery(code []byte) ([]byte, error) {
	kek := recoveryKey(code, h.VaultID)
	defer clear(kek)
	dek, err := h.RecoveryWrap.open(kek, recoveryAAD(h.VaultID))
	if err != nil {
		return nil, ErrWrongSecret
	}
	return dek, nil
}

// newerThan orders headers of the same vault: the last change wins, and equal
// times are settled by content so that every machine picks the same one.
func (h *header) newerThan(o *header) bool {
	if h.HeaderUpdatedAt != o.HeaderUpdatedAt {
		return h.HeaderUpdatedAt > o.HeaderUpdatedAt
	}
	return bytes.Compare(h.aad(), o.aad()) > 0
}

func (f *vaultFile) checksum() []byte {
	sum := sha256.Sum256(f.aad().bytes(f.Payload.Nonce).bytes(f.Payload.Data))
	return sum[:]
}

// encode sets the checksum and returns the file content.
func (f *vaultFile) encode() []byte {
	f.Checksum = f.checksum()
	return canonical(f)
}

// newFile encrypts data under h.
func newFile(h header, dek []byte, data *model.Data) (raw []byte, err error) {
	plain := canonical(data)
	defer clear(plain)
	key := payloadKey(dek)
	defer clear(key)
	f := vaultFile{header: h, Payload: seal(key, plain, h.aad())}
	if raw = f.encode(); len(raw) > maxFileSize {
		return nil, errTooLarge
	}
	return raw, nil
}

// decrypt fails if the DEK is wrong or any part of the file was changed.
func (f *vaultFile) decrypt(dek []byte) (*model.Data, error) {
	if len(dek) != keySize {
		return nil, errOpen
	}
	key := payloadKey(dek)
	defer clear(key)
	plain, err := f.Payload.open(key, f.aad())
	if err != nil {
		return nil, err
	}
	defer clear(plain)
	d := new(model.Data)
	if json.Unmarshal(plain, d) != nil {
		return nil, errOpen // json errors can quote the content, so drop them
	}
	return d, nil
}

// parseFile checks everything that can be checked without a key.
func parseFile(raw []byte) (*vaultFile, error) {
	if len(raw) > maxFileSize {
		return nil, ErrCorrupt
	}
	f := new(vaultFile)
	if json.Unmarshal(raw, f) != nil || f.Format != fileFormat {
		return nil, ErrCorrupt
	}
	if f.Version > fileVersion {
		return nil, errNewerVersion
	}
	// Go's JSON decoder forgives a lot: other letter case in names, unknown or
	// repeated fields, stray bits in base64. Only spaces may differ here.
	var compact bytes.Buffer
	if json.Compact(&compact, raw) != nil || !bytes.Equal(compact.Bytes(), canonical(f)) {
		return nil, ErrCorrupt
	}
	const wrapped = keySize + chacha20poly1305.Overhead
	id, err := hex.DecodeString(f.VaultID)
	if err != nil || len(id) != 16 || f.Version != fileVersion || f.HeaderUpdatedAt <= 0 || !f.KDF.valid() ||
		len(f.PasswordWrap.Nonce) != chacha20poly1305.NonceSizeX || len(f.PasswordWrap.Data) != wrapped ||
		len(f.RecoveryWrap.Nonce) != chacha20poly1305.NonceSizeX || len(f.RecoveryWrap.Data) != wrapped ||
		len(f.Payload.Nonce) != chacha20poly1305.NonceSizeX || len(f.Payload.Data) < chacha20poly1305.Overhead ||
		!bytes.Equal(f.Checksum, f.checksum()) {
		return nil, ErrCorrupt
	}
	return f, nil
}
