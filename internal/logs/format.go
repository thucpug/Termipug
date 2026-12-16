package logs

import (
	"bufio"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"golang.org/x/crypto/chacha20poly1305"
)

// On-disk format of one entry file, named <id>.tpl where id is 16 random
// bytes in hex:
//
//	magic "TPLG"
//	frame*                      frame = u32 bodyLen | u8 type | body
//	trailer (after the end frame only) = u64 seq of end frame | u32 end frame length
//
// body is a 24-byte nonce followed by the XChaCha20-Poly1305 ciphertext.
// The AAD of a frame is aadPrefix | file id | u64 seq | u8 type, so a frame
// only opens in its own file, at its own position and as its own type.
// The first frame (seq 0) is the header, then chunk and note frames, then
// the end frame. A file without an end frame was interrupted.

const (
	fileMagic  = "TPLG"
	fileExt    = ".tpl"
	aadPrefix  = "termipug-log/v1"
	frameHead  = 5 // u32 length + u8 type
	trailerLen = 12

	typeHeader byte = 1
	typeChunk  byte = 2
	typeNote   byte = 3
	typeEnd    byte = 4

	minBody = chacha20poly1305.NonceSizeX + chacha20poly1305.Overhead
	maxBody = 4 << 20
)

// errTorn marks a frame that could not be read because the file ends inside
// it. Callers treat it like the end of the file.
var errTorn = errors.New("torn frame")

// errAuth marks a frame that did not decrypt: another key, tampering, or a
// frame moved from elsewhere.
var errAuth = errors.New("frame authentication failed")

func deriveAEAD(key []byte, purpose string) (cipher.AEAD, error) {
	sub, err := hkdf.Key(sha256.New, key, nil, "termipug/logs/"+purpose, chacha20poly1305.KeySize)
	if err != nil {
		return nil, err
	}
	return chacha20poly1305.NewX(sub)
}

func newID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// parseID checks that id is exactly 32 lowercase hex characters and returns
// its raw bytes. It also keeps ids from being used as paths.
func parseID(id string) ([]byte, bool) {
	if len(id) != 32 {
		return nil, false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return nil, false
		}
	}
	b, err := hex.DecodeString(id)
	return b, err == nil
}

func frameAAD(fid []byte, seq uint64, typ byte) []byte {
	aad := make([]byte, 0, len(aadPrefix)+len(fid)+9)
	aad = append(aad, aadPrefix...)
	aad = append(aad, fid...)
	aad = binary.BigEndian.AppendUint64(aad, seq)
	return append(aad, typ)
}

// sealFrame returns the complete frame bytes for one record.
func sealFrame(aead cipher.AEAD, fid []byte, seq uint64, typ byte, plain []byte) []byte {
	nonce := make([]byte, chacha20poly1305.NonceSizeX)
	if _, err := rand.Read(nonce); err != nil {
		panic(err) // crypto/rand never fails on supported platforms
	}
	bodyLen := len(nonce) + len(plain) + aead.Overhead()
	out := make([]byte, frameHead, frameHead+bodyLen)
	binary.BigEndian.PutUint32(out, uint32(bodyLen))
	out[4] = typ
	out = append(out, nonce...)
	return aead.Seal(out, nonce, plain, frameAAD(fid, seq, typ))
}

func openBody(aead cipher.AEAD, fid []byte, seq uint64, typ byte, body []byte) ([]byte, error) {
	n := chacha20poly1305.NonceSizeX
	plain, err := aead.Open(nil, body[:n], body[n:], frameAAD(fid, seq, typ))
	if err != nil {
		return nil, errAuth
	}
	return plain, nil
}

func trailer(seq uint64, frameLen int) []byte {
	b := binary.BigEndian.AppendUint64(nil, seq)
	return binary.BigEndian.AppendUint32(b, uint32(frameLen))
}

// timed payloads (chunk, note): u64 unix ms | data.
func timedPayload(ms int64, data []byte) []byte {
	b := make([]byte, 8, 8+len(data))
	binary.BigEndian.PutUint64(b, uint64(ms))
	return append(b, data...)
}

func splitTimed(p []byte) (int64, []byte, error) {
	if len(p) < 8 {
		return 0, nil, errAuth
	}
	return int64(binary.BigEndian.Uint64(p)), p[8:], nil
}

// header and end records are small JSON documents.
type headerRec struct {
	Kind   Kind   `json:"kind"`
	Title  string `json:"title"`
	HostID string `json:"hostId"`
	Target string `json:"target"`
	Start  int64  `json:"start"`
	Output bool   `json:"output"`
}

type endRec struct {
	End    int64  `json:"end"`
	OK     bool   `json:"ok"`
	Result string `json:"result"`
}

// frameReader walks the frames of one file in order, checking each one.
type frameReader struct {
	r    *bufio.Reader
	aead cipher.AEAD
	fid  []byte
	size int64
	off  int64
	seq  uint64
}

// newFrameReader opens path and checks the magic. size is taken from the
// open file so that bytes appended later are not read.
func newFrameReader(path string, aead cipher.AEAD, fid []byte) (*frameReader, *os.File, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	fr := &frameReader{r: bufio.NewReaderSize(f, 64<<10), aead: aead, fid: fid, size: st.Size()}
	magic := make([]byte, len(fileMagic))
	if _, err := io.ReadFull(fr.r, magic); err != nil || string(magic) != fileMagic {
		f.Close()
		return nil, nil, errAuth
	}
	fr.off = int64(len(fileMagic))
	return fr, f, nil
}

// next returns the next frame. It returns errTorn when the file ends inside
// a frame, or when the very last frame does not decrypt (a write cut short
// by a crash). A frame that fails to decrypt with more data after it is
// errAuth, so dropped, swapped or edited frames are noticed.
func (fr *frameReader) next() (byte, []byte, error) {
	left := fr.size - fr.off
	if left == 0 {
		return 0, nil, io.EOF
	}
	if left < frameHead {
		return 0, nil, errTorn
	}
	var head [frameHead]byte
	if _, err := io.ReadFull(fr.r, head[:]); err != nil {
		return 0, nil, fmt.Errorf("read frame: %w", err)
	}
	n := int64(binary.BigEndian.Uint32(head[:4]))
	typ := head[4]
	if n < minBody || n > maxBody || frameHead+n > left {
		return 0, nil, errTorn
	}
	body := make([]byte, n)
	if _, err := io.ReadFull(fr.r, body); err != nil {
		return 0, nil, fmt.Errorf("read frame: %w", err)
	}
	fr.off += frameHead + n
	plain, err := openBody(fr.aead, fr.fid, fr.seq, typ, body)
	if err != nil {
		if fr.off == fr.size {
			return 0, nil, errTorn
		}
		return 0, nil, errAuth
	}
	fr.seq++
	return typ, plain, nil
}

// readEndFromTrailer is the fast path for finished files: it reads only the
// trailer and the end frame. ok is false when the file has no valid trailer.
func readEndFromTrailer(f *os.File, size int64, aead cipher.AEAD, fid []byte) (endRec, bool) {
	var e endRec
	if size < int64(len(fileMagic))+trailerLen+frameHead+minBody {
		return e, false
	}
	var t [trailerLen]byte
	if _, err := f.ReadAt(t[:], size-trailerLen); err != nil {
		return e, false
	}
	seq := binary.BigEndian.Uint64(t[:8])
	flen := int64(binary.BigEndian.Uint32(t[8:]))
	off := size - trailerLen - flen
	if seq == 0 || flen < frameHead+minBody || flen > frameHead+maxBody || off < int64(len(fileMagic)) {
		return e, false
	}
	frame := make([]byte, flen)
	if _, err := f.ReadAt(frame, off); err != nil {
		return e, false
	}
	if int64(binary.BigEndian.Uint32(frame[:4]))+frameHead != flen || frame[4] != typeEnd {
		return e, false
	}
	plain, err := openBody(aead, fid, seq, typeEnd, frame[frameHead:])
	if err != nil {
		return e, false
	}
	if err := json.Unmarshal(plain, &e); err != nil {
		return e, false
	}
	return e, true
}
