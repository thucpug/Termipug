package vault

import (
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"runtime/debug"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/chacha20poly1305"
	"golang.org/x/text/unicode/norm"
)

const (
	keySize  = chacha20poly1305.KeySize
	saltSize = 16
	kdfName  = "argon2id"

	// Limits for parameters read from a file, checked before any use. The
	// memory is in KiB.
	minMemory, maxMemory = 8 * 1024, 256 * 1024
	maxTime              = 10
	maxThreads           = 16
)

type kdfParams struct {
	Name    string `json:"name"`
	Memory  uint32 `json:"memoryKiB"`
	Time    uint32 `json:"time"`
	Threads uint8  `json:"threads"`
	Salt    []byte `json:"salt"`
}

var defaultKDF = kdfParams{Name: kdfName, Memory: 64 * 1024, Time: 3, Threads: 4}

func (k kdfParams) valid() bool {
	return k.Name == kdfName && k.Memory >= minMemory && k.Memory <= maxMemory &&
		k.Time >= 1 && k.Time <= maxTime && k.Threads >= 1 && k.Threads <= maxThreads &&
		len(k.Salt) == saltSize
}

// passwordKey is slow on purpose. The password is normalized first, because
// Vietnamese input methods produce different bytes for the same letters.
func (k kdfParams) passwordKey(password string) []byte {
	pw := norm.NFC.Bytes([]byte(password))
	key := argon2.IDKey(pw, k.Salt, k.Time, k.Memory, k.Threads, keySize)
	clear(pw)
	debug.FreeOSMemory() // give the Argon2 buffer back now instead of minutes later
	return key
}

// recoveryKey can be fast: the code has 120 random bits.
func recoveryKey(code []byte, vaultID string) []byte {
	return derive(code, []byte(vaultID), "termipug/v1/recovery")
}

func payloadKey(dek []byte) []byte { return derive(dek, nil, "termipug/v1/payload") }

func derive(secret, salt []byte, info string) []byte {
	key, err := hkdf.Key(sha256.New, secret, salt, info, keySize)
	if err != nil {
		panic(err) // only possible for an absurd key length
	}
	return key
}

// sealed is an XChaCha20-Poly1305 message with its random nonce.
type sealed struct {
	Nonce []byte `json:"nonce"`
	Data  []byte `json:"data"`
}

func seal(key, plain, aad []byte) sealed {
	nonce := randomBytes(chacha20poly1305.NonceSizeX)
	return sealed{nonce, newAEAD(key).Seal(nil, nonce, plain, aad)}
}

var errOpen = errors.New("vault: message authentication failed")

func (s sealed) open(key, aad []byte) ([]byte, error) {
	if len(s.Nonce) != chacha20poly1305.NonceSizeX {
		return nil, errOpen
	}
	plain, err := newAEAD(key).Open(nil, s.Nonce, s.Data, aad)
	if err != nil {
		return nil, errOpen
	}
	return plain, nil
}

func newAEAD(key []byte) cipher.AEAD {
	a, err := chacha20poly1305.NewX(key)
	if err != nil {
		panic(err) // every key in this package has the right size
	}
	return a
}

func randomBytes(n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return b
}

// tuple joins fields so that no two different lists give the same bytes. It
// does not depend on how the JSON in the file is written.
type tuple []byte

func (t tuple) bytes(b []byte) tuple {
	return append(binary.BigEndian.AppendUint64(t, uint64(len(b))), b...)
}
func (t tuple) str(s string) tuple { return t.bytes([]byte(s)) }
func (t tuple) num(n uint64) tuple { return binary.BigEndian.AppendUint64(t, n) }
func (t tuple) kdf(k kdfParams) tuple {
	return t.str(k.Name).num(uint64(k.Memory)).num(uint64(k.Time)).num(uint64(k.Threads)).bytes(k.Salt)
}

// A wrapped key is bound to its vault, its purpose and the KDF settings.
func passwordAAD(vaultID string, k kdfParams) []byte {
	return tuple(nil).str("termipug/v1/wrap/password").str(vaultID).kdf(k)
}

func recoveryAAD(vaultID string) []byte {
	return tuple(nil).str("termipug/v1/wrap/recovery").str(vaultID)
}
