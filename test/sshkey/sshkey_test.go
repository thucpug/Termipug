package sshkey

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// useTempHome points the package at a .ssh folder that does not exist yet.
func useTempHome(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), ".ssh")
	old := sshDir
	sshDir = func() (string, error) { return dir, nil }
	t.Cleanup(func() { sshDir = old })
	return dir
}

// keygens lists the ssh-keygen programs of this computer. The one from Windows
// comes with the strict permission check.
func keygens(t *testing.T) []string {
	t.Helper()
	var list []string
	win := filepath.Join(os.Getenv("SystemRoot"), "System32", "OpenSSH", "ssh-keygen.exe")
	if _, err := os.Stat(win); err == nil {
		list = append(list, win)
	}
	if p, err := exec.LookPath("ssh-keygen"); err == nil && !strings.EqualFold(p, win) {
		list = append(list, p)
	}
	if len(list) == 0 {
		t.Skip("ssh-keygen not present")
	}
	return list
}

func run(t *testing.T, name string, args ...string) string {
	t.Helper()
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
	return string(out)
}

func TestMachineWithoutKey(t *testing.T) {
	dir := useTempHome(t)
	i, err := Machine()
	if err != nil || i.Exists {
		t.Errorf("%+v %v", i, err)
	}
	if _, err := os.Stat(dir); err == nil {
		t.Error("Machine created .ssh")
	}
	if _, err := LoadMachinePrivate(); err == nil {
		t.Error("LoadMachinePrivate without a key succeeded")
	}
}

func TestCreateMachine(t *testing.T) {
	dir := useTempHome(t)
	before := time.Now().Add(-5 * time.Second).UnixMilli()
	i, err := CreateMachine("pug@\r\nhome\tpc ", "")
	if err != nil {
		t.Fatal(err)
	}
	if !i.Exists || i.Encrypted || i.Type != "ssh-ed25519" || i.Path != filepath.Join(dir, "id_ed25519") ||
		i.Comment != "pug@ home pc" || !strings.HasPrefix(i.Public, "ssh-ed25519 AAAA") || !strings.HasSuffix(i.Public, " pug@ home pc") ||
		i.CreatedAt < before || i.CreatedAt > time.Now().Add(5*time.Second).UnixMilli() {
		t.Errorf("%+v", i)
	}
	if again, err := Machine(); err != nil || again != i {
		t.Errorf("Machine() = %+v %v, want %+v", again, err, i)
	}
	raw, err := LoadMachinePrivate()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ssh.ParsePrivateKey(raw); err != nil {
		t.Error(err)
	}
	for _, kg := range keygens(t) {
		// -y refuses a key file that other users can read.
		if out := run(t, kg, "-y", "-P", "", "-f", i.Path); !strings.HasPrefix(i.Public, strings.TrimSpace(out)[:60]) {
			t.Errorf("%s -y: %s", kg, out)
		}
		if out := run(t, kg, "-lf", i.Path+".pub"); strings.Fields(out)[1] != i.SHA256 {
			t.Errorf("%s -lf: %s, want %s", kg, out, i.SHA256)
		}
		if out := run(t, kg, "-E", "md5", "-lf", i.Path+".pub"); strings.Fields(out)[1] != i.MD5 {
			t.Errorf("%s md5: %s, want %s", kg, out, i.MD5)
		}
	}
}

// Proves that the -y check above means something: the same key is refused once
// everyone can read it.
func TestWindowsRefusesOpenKey(t *testing.T) {
	useTempHome(t)
	i, err := CreateMachine("", "")
	if err != nil {
		t.Fatal(err)
	}
	kg := keygens(t)[0]
	if !strings.Contains(kg, "System32") {
		t.Skip("no OpenSSH for Windows")
	}
	run(t, "icacls", i.Path, "/grant", "*S-1-1-0:R")
	if out, err := exec.Command(kg, "-y", "-P", "", "-f", i.Path).CombinedOutput(); err == nil {
		t.Errorf("accepted: %s", out)
	}
}

func TestCreateMachineEncrypted(t *testing.T) {
	useTempHome(t)
	i, err := CreateMachine("me", "open sesame")
	if err != nil {
		t.Fatal(err)
	}
	if !i.Encrypted || i.Public == "" || i.Comment != "me" {
		t.Errorf("%+v", i)
	}
	for _, kg := range keygens(t) {
		run(t, kg, "-y", "-P", "open sesame", "-f", i.Path)
		if err := exec.Command(kg, "-y", "-P", "wrong", "-f", i.Path).Run(); err == nil {
			t.Error("key is not really encrypted")
		}
	}
	// Without the .pub file the header of the private key is enough.
	os.Remove(i.Path + ".pub")
	j, err := Machine()
	if err != nil || j.SHA256 != i.SHA256 || j.MD5 != i.MD5 || !j.Encrypted || j.Comment != "" {
		t.Errorf("%+v %v", j, err)
	}
}

func TestCreateMachineNeverOverwrites(t *testing.T) {
	for _, name := range []string{"id_ed25519", "id_ed25519.pub"} {
		dir := useTempHome(t)
		os.Mkdir(dir, 0o700)
		path := filepath.Join(dir, name)
		os.WriteFile(path, []byte("precious"), 0o600)
		if _, err := CreateMachine("x", ""); err == nil {
			t.Errorf("%s: no error", name)
		}
		if b, _ := os.ReadFile(path); string(b) != "precious" {
			t.Errorf("%s was changed to %q", name, b)
		}
		if list, _ := os.ReadDir(dir); len(list) != 1 {
			t.Errorf("%s: left %v", name, list)
		}
	}
}

func TestWritePairCleansUp(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "id_ed25519")
	// The second file cannot be created: its name is taken.
	os.WriteFile(path+".pub", []byte("precious"), 0o600)
	if err := writePair(path, []byte("priv"), []byte("pub")); err == nil {
		t.Fatal("no error")
	}
	if _, err := os.Stat(path); err == nil {
		t.Error("private key left behind")
	}
	if b, _ := os.ReadFile(path + ".pub"); string(b) != "precious" {
		t.Error("foreign file touched")
	}
}

func TestCreateMachineKeepsExistingFolder(t *testing.T) {
	dir := useTempHome(t)
	os.Mkdir(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "config"), []byte("Host *"), 0o600)
	i, err := CreateMachine("", "")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(i.Public, " ") != 1 {
		t.Errorf("public %q", i.Public)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "config")); string(b) != "Host *" {
		t.Error("config changed")
	}
	for _, kg := range keygens(t) {
		run(t, kg, "-y", "-P", "", "-f", i.Path)
	}
}

func marshal(t *testing.T, key any, passphrase string) []byte {
	t.Helper()
	var b *pem.Block
	var err error
	if passphrase == "" {
		b, err = ssh.MarshalPrivateKey(key, "a comment")
	} else {
		b, err = ssh.MarshalPrivateKeyWithPassphrase(key, "a comment", []byte(passphrase))
	}
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(b)
}

func TestMachineOrderAndOldFormats(t *testing.T) {
	dir := useTempHome(t)
	os.Mkdir(dir, 0o700)
	rk, _ := rsa.GenerateKey(rand.Reader, 2048)
	ek, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)

	// An old encrypted PEM says nothing about its public key.
	//lint:ignore SA1019 the format still exists in the wild
	enc, _ := x509.EncryptPEMBlock(rand.Reader, "RSA PRIVATE KEY", x509.MarshalPKCS1PrivateKey(rk), []byte("pw"), x509.PEMCipherAES128)
	os.WriteFile(filepath.Join(dir, "id_rsa"), pem.EncodeToMemory(enc), 0o600)
	if i, err := Machine(); err == nil || !i.Exists || !i.Encrypted {
		t.Errorf("no .pub: %+v %v", i, err)
	}
	pub, _ := ssh.NewPublicKey(&rk.PublicKey)
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pub))) + " old@pc"
	os.WriteFile(filepath.Join(dir, "id_rsa.pub"), []byte(line+"\r\n"), 0o600)
	i, err := Machine()
	if err != nil || i.Type != "ssh-rsa" || i.Public != line || i.Comment != "old@pc" || i.SHA256 != ssh.FingerprintSHA256(pub) {
		t.Errorf("%+v %v", i, err)
	}

	// id_ecdsa goes before id_rsa; a .pub of another key is not believed.
	os.WriteFile(filepath.Join(dir, "id_ecdsa"), marshal(t, ek, ""), 0o600)
	os.WriteFile(filepath.Join(dir, "id_ecdsa.pub"), []byte(line), 0o600)
	i, err = Machine()
	if err != nil || i.Type != "ecdsa-sha2-nistp256" || i.Comment != "" || i.Public == line {
		t.Errorf("%+v %v", i, err)
	}
	raw, err := LoadMachinePrivate()
	if err != nil || !bytes.Equal(raw, marshal(t, ek, "")) && !bytes.Contains(raw, []byte("OPENSSH")) {
		t.Error("LoadMachinePrivate picked another key")
	}

	// A broken file does not hide a good one, but is reported when alone.
	os.WriteFile(filepath.Join(dir, "id_ed25519"), []byte("junk"), 0o600)
	if i, err = Machine(); err != nil || i.Type != "ecdsa-sha2-nistp256" {
		t.Errorf("%+v %v", i, err)
	}
	os.Remove(filepath.Join(dir, "id_ecdsa"))
	os.Remove(filepath.Join(dir, "id_rsa"))
	if _, err = Machine(); err == nil {
		t.Error("broken key accepted")
	}
}

func TestInspect(t *testing.T) {
	_, ed, _ := ed25519.GenerateKey(rand.Reader)
	rk, _ := rsa.GenerateKey(rand.Reader, 2048)
	ek, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	pkcs8, _ := x509.MarshalPKCS8PrivateKey(ed)
	//lint:ignore SA1019 the format still exists in the wild
	encPEM, _ := x509.EncryptPEMBlock(rand.Reader, "RSA PRIVATE KEY", x509.MarshalPKCS1PrivateKey(rk), []byte("pw"), x509.PEMCipherAES128)

	for _, c := range []struct {
		name, typ, pass string
		in              []byte
		storedPass      string
	}{
		{"openssh ed25519", "ssh-ed25519", "", marshal(t, ed, ""), ""},
		{"openssh rsa crlf", "ssh-rsa", "", bytes.ReplaceAll(marshal(t, rk, ""), []byte("\n"), []byte("\r\n")), ""},
		{"openssh encrypted", "ecdsa-sha2-nistp384", "pw", marshal(t, ek, "pw"), "pw"},
		{"needless passphrase", "ssh-ed25519", "pw", marshal(t, ed, ""), ""},
		{"pkcs1", "ssh-rsa", "", pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(rk)}), ""},
		{"pkcs1 encrypted", "ssh-rsa", "pw", pem.EncodeToMemory(encPEM), "pw"},
		{"pkcs8", "ssh-ed25519", "", pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8}), ""},
	} {
		k, err := Inspect(c.in, c.pass)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if k.Type != c.typ || k.Passphrase != c.storedPass || !strings.HasPrefix(k.Public, c.typ+" AAAA") || !strings.HasPrefix(k.Fingerprint, "SHA256:") ||
			!strings.HasPrefix(k.Private, "-----BEGIN OPENSSH PRIVATE KEY-----\n") || strings.Contains(k.Private, "\r") {
			t.Errorf("%s: %+v", c.name, k)
		}
		// What is stored must open again with what is stored.
		var s ssh.Signer
		if k.Passphrase == "" {
			s, err = ssh.ParsePrivateKey([]byte(k.Private))
		} else {
			s, err = ssh.ParsePrivateKeyWithPassphrase([]byte(k.Private), []byte(k.Passphrase))
		}
		if err != nil || ssh.FingerprintSHA256(s.PublicKey()) != k.Fingerprint {
			t.Errorf("%s: stored key does not open: %v", c.name, err)
		}
	}

	for name, c := range map[string]struct {
		in         []byte
		pass, says string
	}{
		"missing passphrase": {marshal(t, ed, "hunter2"), "", "passphrase"},
		"wrong passphrase":   {marshal(t, ed, "hunter2"), "hunter3", "Passphrase"},
		"junk":               {[]byte("hunter2"), "", "private key"},
		"public key":         {[]byte(publicLine(t, "hunter2")), "", "public key"},
		"putty":              {[]byte("PuTTY-User-Key-File-3: ssh-ed25519\nhunter2"), "", "PuTTYgen"},
		"pkcs8 encrypted":    {pem.EncodeToMemory(&pem.Block{Type: "ENCRYPTED PRIVATE KEY", Bytes: []byte("x")}), "hunter2", "ssh-keygen"},
	} {
		_, err := Inspect(c.in, c.pass)
		if err == nil || !strings.Contains(err.Error(), c.says) || strings.Contains(err.Error(), "hunter") {
			t.Errorf("%s: %v", name, err)
		}
	}
}
