// Package sshkey reads and creates the SSH key of this computer, checks private
// keys for import and builds the command that installs a public key on a server.
package sshkey

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"golang.org/x/crypto/ssh"

	"termipug/internal/i18n"
	"termipug/internal/model"
)

// Info describes the key pair of this computer. Nothing in it is secret.
type Info struct {
	Exists    bool
	Path      string // private key file
	Type      string // ssh-ed25519, ...
	Comment   string
	Public    string // authorized_keys line
	SHA256    string // "SHA256:...", as ssh-keygen -lf prints it
	MD5       string // "MD5:aa:bb:...", as ssh-keygen -E md5 -lf prints it
	Encrypted bool   // needs a passphrase
	CreatedAt int64  // Unix milliseconds, modification time of the file
}

// sshDir is replaced in tests.
var sshDir = func() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", errors.New(i18n.T("Không tìm thấy thư mục người dùng của máy này."))
	}
	return filepath.Join(home, ".ssh"), nil
}

const maxKeyFile = 64 << 10

// failure is an error whose whole text is meant for the user. The cause can be
// found with errors.Is/As but is not shown.
type failure struct {
	msg   string
	cause error
}

func (f *failure) Error() string { return f.msg }
func (f *failure) Unwrap() error { return f.cause }

// Machine returns the first key found in ~/.ssh, or Exists false.
func Machine() (Info, error) {
	i, _, err := find()
	return i, err
}

// LoadMachinePrivate returns the content of the file Machine describes.
func LoadMachinePrivate() ([]byte, error) {
	i, raw, err := find()
	if len(raw) > 0 {
		return raw, nil
	}
	if err == nil && !i.Exists {
		err = errors.New(i18n.T("Máy này chưa có SSH key. Hãy tạo key trước."))
	}
	return nil, err
}

// find prefers a later key over a broken earlier one, as ssh does, but reports
// the problem when there is nothing else.
func find() (Info, []byte, error) {
	dir, err := sshDir()
	if err != nil {
		return Info{}, nil, err
	}
	var broken Info
	var brokenRaw []byte
	var firstErr error
	for _, name := range []string{"id_ed25519", "id_ecdsa", "id_rsa"} {
		path := filepath.Join(dir, name)
		i, raw, err := read(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err == nil {
			return i, raw, nil
		}
		if firstErr == nil {
			broken, brokenRaw, firstErr = i, raw, err
		}
	}
	return broken, brokenRaw, firstErr
}

// read describes one key pair. raw is nil unless the private key is usable.
func read(path string) (i Info, raw []byte, err error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Info{}, nil, err
	}
	i = Info{Exists: true, Path: path}
	if err != nil {
		return i, nil, &failure{i18n.T("Không đọc được file %s. Kiểm tra quyền của file.", path), err}
	}
	defer f.Close()
	st, err := f.Stat()
	if err == nil {
		raw, err = io.ReadAll(io.LimitReader(f, maxKeyFile))
	}
	if err != nil {
		return i, nil, &failure{i18n.T("Không đọc được file %s.", path), err}
	}
	i.CreatedAt = st.ModTime().UnixMilli()

	pub, err := publicOf(raw)
	i.Encrypted = isMissingPassphrase(err)
	if err != nil && !i.Encrypted {
		return i, nil, &failure{i18n.T("File %s không phải private key hợp lệ.", path), err}
	}
	if line, err := os.ReadFile(path + ".pub"); err == nil {
		// The .pub file adds the comment, but may belong to another key.
		if k, comment, _, _, err := ssh.ParseAuthorizedKey(line); err == nil && (pub == nil || string(k.Marshal()) == string(pub.Marshal())) {
			pub, i.Comment = k, clean(comment)
		}
	}
	if pub == nil {
		return i, raw, errors.New(i18n.T("Key %[1]s có passphrase và thiếu file .pub nên không đọc được public key. Hãy chạy: ssh-keygen -y -f \"%[1]s\"", path))
	}
	i.Type = pub.Type()
	i.Public = authorizedLine(pub, i.Comment)
	i.SHA256 = ssh.FingerprintSHA256(pub)
	i.MD5 = "MD5:" + ssh.FingerprintLegacyMD5(pub)
	return i, raw, nil
}

// publicOf returns the public half. For an encrypted key the error satisfies
// isMissingPassphrase and the public key may be nil.
func publicOf(raw []byte) (ssh.PublicKey, error) {
	s, err := ssh.ParsePrivateKey(raw)
	if err == nil {
		return s.PublicKey(), nil
	}
	var missing *ssh.PassphraseMissingError
	if errors.As(err, &missing) {
		return missing.PublicKey, err
	}
	return nil, err
}

func isMissingPassphrase(err error) bool {
	var missing *ssh.PassphraseMissingError
	return errors.As(err, &missing)
}

func authorizedLine(k ssh.PublicKey, comment string) string {
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k)))
	if comment != "" {
		line += " " + comment
	}
	return line
}

// clean makes a comment fit on one line.
func clean(s string) string {
	return strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, s)), " ")
}

// CreateMachine makes an ed25519 key in ~/.ssh/id_ed25519. An empty passphrase
// leaves it unencrypted. Existing files are never replaced.
func CreateMachine(comment, passphrase string) (Info, error) {
	dir, err := sshDir()
	if err != nil {
		return Info{}, err
	}
	path := filepath.Join(dir, "id_ed25519")
	for _, p := range []string{path, path + ".pub"} {
		if _, err := os.Lstat(p); err == nil {
			return Info{}, &failure{i18n.T("Đã có file %s. Termipug không ghi đè key có sẵn.", p), fs.ErrExist}
		}
	}

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return Info{}, err
	}
	comment = clean(comment)
	var block *pem.Block
	if passphrase == "" {
		block, err = ssh.MarshalPrivateKey(priv, comment)
	} else {
		block, err = ssh.MarshalPrivateKeyWithPassphrase(priv, comment, []byte(passphrase))
	}
	if err != nil {
		return Info{}, &failure{i18n.T("Không tạo được SSH key."), err}
	}
	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		return Info{}, &failure{i18n.T("Không tạo được SSH key."), err}
	}

	madeDir, err := makePrivateDir(dir)
	if err != nil {
		return Info{}, &failure{i18n.T("Không tạo được thư mục %s.", dir), err}
	}
	if err := writePair(path, pem.EncodeToMemory(block), []byte(authorizedLine(sshPub, comment)+"\n")); err != nil {
		if madeDir {
			os.Remove(dir) // fails when somebody else put a file there, as it should
		}
		return Info{}, err
	}
	i, _, err := read(path)
	return i, err
}

// writePair creates path and path.pub, or neither.
func writePair(path string, private, public []byte) (err error) {
	write := func(name string, create func(string) (*os.File, error), data []byte) error {
		f, err := create(name)
		if err != nil {
			if errors.Is(err, fs.ErrExist) {
				return &failure{i18n.T("Đã có file %s. Termipug không ghi đè key có sẵn.", name), err}
			}
			return &failure{i18n.T("Không tạo được file %s. Kiểm tra quyền của thư mục.", name), err}
		}
		_, err = f.Write(data)
		if err == nil {
			err = f.Sync()
		}
		if e := f.Close(); err == nil {
			err = e
		}
		if err != nil {
			os.Remove(name)
			return &failure{i18n.T("Không ghi được file %s. Kiểm tra dung lượng ổ đĩa.", name), err}
		}
		return nil
	}
	if err := write(path, createPrivateFile, private); err != nil {
		return err
	}
	if err := write(path+".pub", func(name string) (*os.File, error) {
		return os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	}, public); err != nil {
		os.Remove(path)
		return err
	}
	return nil
}

// Inspect opens a private key for import. The result holds the key in OpenSSH
// format, still encrypted if it was; the passphrase is kept only when needed.
// ID, Name and UpdatedAt are left to the caller.
func Inspect(privatePEM []byte, passphrase string) (model.Key, error) {
	text := strings.ReplaceAll(strings.TrimSpace(string(privatePEM)), "\r\n", "\n") + "\n"
	if strings.HasPrefix(text, "PuTTY-User-Key-File") {
		return model.Key{}, errors.New(i18n.T("Đây là key của PuTTY (.ppk). Hãy mở bằng PuTTYgen, chọn Conversions > Export OpenSSH key rồi nhập file mới."))
	}
	if _, _, _, _, err := ssh.ParseAuthorizedKey([]byte(text)); err == nil {
		return model.Key{}, errors.New(i18n.T("Đây là public key. Hãy chọn file private key (không có đuôi .pub)."))
	}
	block, _ := pem.Decode([]byte(text))
	if block == nil {
		return model.Key{}, errors.New(i18n.T("File này không phải private key. Key phải ở định dạng OpenSSH hoặc PEM."))
	}
	if block.Type == "ENCRYPTED PRIVATE KEY" {
		return model.Key{}, errors.New(i18n.T("Chưa hỗ trợ key PKCS#8 có passphrase. Hãy chuyển sang định dạng OpenSSH bằng lệnh: ssh-keygen -p -f <file>"))
	}

	raw, err := ssh.ParseRawPrivateKey([]byte(text))
	if isMissingPassphrase(err) {
		if passphrase == "" {
			return model.Key{}, &failure{i18n.T("Key này có passphrase. Hãy nhập passphrase để mở key."), err}
		}
		raw, err = ssh.ParseRawPrivateKeyWithPassphrase([]byte(text), []byte(passphrase))
		if errors.Is(err, x509.IncorrectPasswordError) {
			return model.Key{}, &failure{i18n.T("Passphrase không đúng. Hãy nhập lại."), err}
		}
	} else {
		passphrase = ""
	}
	var signer ssh.Signer
	if err == nil {
		signer, err = ssh.NewSignerFromKey(raw)
	}
	if err != nil {
		return model.Key{}, &failure{i18n.T("Không đọc được private key. File bị hỏng hoặc loại key không được hỗ trợ (chỉ RSA, ECDSA, Ed25519)."), err}
	}

	if block.Type != "OPENSSH PRIVATE KEY" {
		if passphrase == "" {
			block, err = ssh.MarshalPrivateKey(raw, "")
		} else {
			block, err = ssh.MarshalPrivateKeyWithPassphrase(raw, "", []byte(passphrase))
		}
		if err != nil {
			return model.Key{}, &failure{i18n.T("Không chuyển được key sang định dạng OpenSSH."), err}
		}
	}
	pub := signer.PublicKey()
	return model.Key{
		Type:        pub.Type(),
		Private:     string(pem.EncodeToMemory(block)),
		Passphrase:  passphrase,
		Public:      authorizedLine(pub, ""),
		Fingerprint: ssh.FingerprintSHA256(pub),
	}, nil
}
