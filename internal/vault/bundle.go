package vault

import (
	"encoding/json"

	"termipug/internal/i18n"
	"termipug/internal/model"
)

// A bundle is a file with some hosts, to be taken to another computer. It is
// encrypted with a password of its own and has nothing to do with the vault or
// with Google.

const (
	bundleFormat  = "termipug-hosts"
	bundleVersion = 1
	// MinBundlePassword is in characters. The file may travel through a chat, so
	// anybody who gets it can try passwords for as long as they like.
	MinBundlePassword = 8
)

type Bundle struct {
	Hosts      []model.Host      `json:"hosts"`
	Groups     []model.Group     `json:"groups"` // those that Hosts are in
	Keys       []model.Key       `json:"keys"`   // those that Hosts log in with
	KnownHosts []model.KnownHost `json:"knownHosts"`
}

type bundleFile struct {
	Format  string    `json:"format"`
	Version int       `json:"version"`
	KDF     kdfParams `json:"kdf"`
	Payload sealed    `json:"payload"`
}

var (
	ErrBundlePassword = i18n.Error("Mật khẩu của file không đúng.")
	errBundle         = &kindError{ErrCorrupt, i18n.Error("Đây không phải file VPS xuất từ Termipug, hoặc file đã bị hỏng.")}
	errBundleNewer    = &kindError{ErrCorrupt, i18n.Error("File này do một bản Termipug mới hơn tạo ra. Hãy cập nhật Termipug rồi nhập lại.")}
	errBundleWeak     = i18n.Error("Mật khẩu của file cần ít nhất 8 ký tự.")
)

func (f *bundleFile) aad() []byte {
	return tuple(nil).str("termipug/v1/hosts-file").num(uint64(f.Version)).kdf(f.KDF)
}

// SealBundle encrypts b with a password.
func SealBundle(b Bundle, password string) ([]byte, error) {
	if len([]rune(password)) < MinBundlePassword {
		return nil, errBundleWeak
	}
	f := bundleFile{Format: bundleFormat, Version: bundleVersion, KDF: defaultKDF}
	f.KDF.Salt = randomBytes(saltSize)
	key := f.KDF.passwordKey(password)
	defer clear(key)
	plain := canonical(b)
	defer clear(plain)
	f.Payload = seal(key, plain, f.aad())
	raw := canonical(f)
	if len(raw) > maxFileSize {
		return nil, errTooLarge
	}
	return raw, nil
}

func parseBundle(raw []byte) (*bundleFile, error) {
	f := new(bundleFile)
	if len(raw) > maxFileSize || json.Unmarshal(raw, f) != nil || f.Format != bundleFormat {
		return nil, errBundle
	}
	if f.Version > bundleVersion {
		return nil, errBundleNewer
	}
	if !f.KDF.valid() {
		return nil, errBundle
	}
	return f, nil
}

// CheckBundle tells whether raw looks like a bundle, before the password is asked.
func CheckBundle(raw []byte) error {
	_, err := parseBundle(raw)
	return err
}

// OpenBundle returns ErrBundlePassword when the password does not fit. What is
// in it comes from somebody else and still has to be checked.
func OpenBundle(raw []byte, password string) (Bundle, error) {
	f, err := parseBundle(raw)
	if err != nil {
		return Bundle{}, err
	}
	key := f.KDF.passwordKey(password)
	defer clear(key)
	plain, err := f.Payload.open(key, f.aad())
	if err != nil {
		return Bundle{}, ErrBundlePassword
	}
	defer clear(plain)
	var b Bundle
	if json.Unmarshal(plain, &b) != nil {
		return Bundle{}, errBundle
	}
	return b, nil
}
