package vault

import (
	"bytes"
	"crypto/sha256"
	"encoding/base32"
	"strings"
	"unicode"
)

// Codes that people copy use Crockford's alphabet: no I, L, O or U. When read
// back, O counts as 0, and I and L count as 1.
var codeEncoding = base32.NewEncoding("0123456789ABCDEFGHJKMNPQRSTVWXYZ").WithPadding(base32.NoPadding)

var lookAlikes = strings.NewReplacer("O", "0", "I", "1", "L", "1")

// cleanCode drops what copying, typing and chat apps add to a code: spaces,
// line breaks, any kind of dash and invisible characters.
func cleanCode(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || unicode.In(r, unicode.Pd, unicode.Cf) {
			return -1
		}
		return unicode.ToUpper(r)
	}, s)
}

func decodeCode(clean string) ([]byte, bool) {
	clean = lookAlikes.Replace(clean)
	b, err := codeEncoding.DecodeString(clean)
	// Encoding again catches stray bits in the last character.
	return b, err == nil && codeEncoding.EncodeToString(b) == clean
}

const recoveryBytes = 15 // 120 bits, 24 characters

func formatRecovery(code []byte) string {
	s := codeEncoding.EncodeToString(code)
	var groups []string
	for ; s != ""; s = s[4:] {
		groups = append(groups, s[:4])
	}
	return strings.Join(groups, "-")
}

func parseRecovery(s string) ([]byte, error) {
	if len(s) <= 1024 {
		if code, ok := decodeCode(cleanCode(s)); ok && len(code) == recoveryBytes {
			return code, nil
		}
	}
	return nil, errCodeShape
}

const (
	sharePrefix   = "TPUG1"
	shareSumSize  = 5
	maxFileIDSize = 256
)

// EncodeShareCode packs what a recipient needs to open a shared file. It
// returns "" if key is not 32 bytes or fileID is not a Drive file ID.
func EncodeShareCode(fileID string, key []byte) string {
	if len(key) != keySize || !validFileID(fileID) {
		return ""
	}
	body := append(bytes.Clone(key), fileID...)
	return sharePrefix + "-" + codeEncoding.EncodeToString(append(body, shareSum(body)...))
}

// DecodeShareCode reverses EncodeShareCode. It ignores case, spaces, line
// breaks and dashes; the checksum finds typos.
func DecodeShareCode(code string) (fileID string, key []byte, err error) {
	if len(code) > 4096 {
		return "", nil, errShareCode
	}
	rest, ok := strings.CutPrefix(cleanCode(code), sharePrefix)
	if !ok {
		return "", nil, errShareCode
	}
	b, ok := decodeCode(rest)
	if !ok || len(b) <= keySize+shareSumSize {
		return "", nil, errShareCode
	}
	body, sum := b[:len(b)-shareSumSize], b[len(b)-shareSumSize:]
	fileID = string(body[keySize:])
	if !bytes.Equal(sum, shareSum(body)) || !validFileID(fileID) {
		return "", nil, errShareCode
	}
	return fileID, bytes.Clone(body[:keySize]), nil
}

func shareSum(body []byte) []byte {
	h := sha256.Sum256(tuple(nil).str("termipug/v1/share-code").bytes(body))
	return h[:shareSumSize]
}

// validFileID also keeps a hostile code from reaching into a URL.
func validFileID(id string) bool {
	if id == "" || len(id) > maxFileIDSize {
		return false
	}
	return strings.IndexFunc(id, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_')
	}) < 0
}
