package logs

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"termipug/internal/i18n"
)

// Limits of the text returned by Read.
var readCap = 2 << 20

// Notes added by Read, in the current language.
func altScreenNote() string {
	return i18n.T("[màn hình toàn cục: vim/htop... nội dung không được ghi lại]")
}

func truncatedNote() string {
	return i18n.T("[Chỉ hiển thị 2 MiB cuối của nhật ký, phần trước đã được lược bớt.]")
}

type parseState int

const (
	stGround    parseState = iota
	stEsc                  // after ESC
	stEscArg               // ESC ( and friends: one more byte follows
	stCSI                  // ESC [
	stString               // OSC, DCS, SOS, PM, APC: until BEL or ST
	stStringEsc            // ESC seen inside a string
)

// textRenderer turns terminal output into plain text. It is fed in pieces
// and keeps its state between them, so escape sequences and UTF-8
// characters split across chunks are handled. It models a single line with
// a cursor (enough for \r, \b and erase-in-line); everything else that moves
// the cursor is dropped.
type textRenderer struct {
	state   parseState
	csi     []byte // parameters and intermediates of the current CSI
	isOSC   bool   // the current string ends at BEL as well as ST
	pend    []byte // bytes of an incomplete UTF-8 character
	alt     bool   // inside the alternate screen
	line    []rune
	col     int
	lines   []string
	size    int // bytes in lines, newline included
	trimmed bool
}

func (t *textRenderer) Write(p []byte) {
	for _, b := range p {
		t.byte(b)
	}
}

// Note adds a line of our own, outside of any escape sequence.
func (t *textRenderer) Note(s string) {
	t.flushPending()
	t.state = stGround
	t.commitIfAny()
	t.addLine(s)
}

func (t *textRenderer) byte(b byte) {
	switch t.state {
	case stGround:
		t.ground(b)
	case stEsc:
		t.esc(b)
	case stEscArg:
		t.state = stGround
	case stCSI:
		switch {
		case b >= 0x40 && b <= 0x7e:
			t.state = stGround
			t.doCSI(b)
		case b == 0x1b:
			t.state = stEsc
		case b >= 0x20:
			if len(t.csi) < 64 {
				t.csi = append(t.csi, b)
			}
		}
		// other C0 controls inside CSI are ignored
	case stString:
		switch {
		case b == 0x1b:
			t.state = stStringEsc
		case b == 0x07 && t.isOSC:
			t.state = stGround
		}
	case stStringEsc:
		if b == '\\' {
			t.state = stGround
		} else {
			t.state = stEsc
			t.esc(b)
		}
	}
}

func (t *textRenderer) ground(b byte) {
	if b < 0x80 {
		t.flushPending()
		switch b {
		case 0x1b:
			t.state = stEsc
		case '\r':
			t.col = 0
		case '\n':
			if !t.alt {
				t.commit()
			}
		case '\b':
			if t.col > 0 {
				t.col--
			}
		case '\t':
			t.put('\t')
		default:
			if b >= 0x20 && b != 0x7f {
				t.put(rune(b))
			}
		}
		return
	}
	t.pend = append(t.pend, b)
	for len(t.pend) > 0 && utf8.FullRune(t.pend) {
		r, n := utf8.DecodeRune(t.pend)
		t.pend = t.pend[n:]
		if r == utf8.RuneError || r >= 0xa0 {
			t.put(r) // invalid bytes become U+FFFD; C1 controls are dropped
		}
	}
}

// flushPending turns an incomplete UTF-8 character into U+FFFD.
func (t *textRenderer) flushPending() {
	if len(t.pend) > 0 {
		t.pend = t.pend[:0]
		t.put(utf8.RuneError)
	}
}

func (t *textRenderer) esc(b byte) {
	t.state = stGround
	switch b {
	case '[':
		t.state = stCSI
		t.csi = t.csi[:0]
	case ']':
		t.state, t.isOSC = stString, true
	case 'P', 'X', '^', '_':
		t.state, t.isOSC = stString, false
	case '(', ')', '*', '+', '-', '.', '/', '#', '%', ' ':
		t.state = stEscArg
	case 0x1b:
		t.state = stEsc
	}
}

func (t *textRenderer) doCSI(final byte) {
	params := string(t.csi)
	if strings.HasPrefix(params, "?") && (final == 'h' || final == 'l') {
		for _, p := range strings.Split(params[1:], ";") {
			if p == "1049" || p == "1047" || p == "47" {
				t.setAlt(final == 'h')
			}
		}
		return
	}
	if t.alt {
		return
	}
	n := 1
	if v, err := strconv.Atoi(params); err == nil && v > 0 {
		n = v
	}
	switch final {
	case 'K': // erase in line
		switch params {
		case "", "0":
			if t.col < len(t.line) {
				t.line = t.line[:t.col]
			}
		case "1":
			for i := 0; i < t.col && i < len(t.line); i++ {
				t.line[i] = ' '
			}
		case "2":
			t.line = t.line[:0]
		}
	case 'C': // cursor forward
		t.col += n
	case 'D': // cursor back
		t.col = max(0, t.col-n)
	case 'G': // cursor to column
		t.col = n - 1
	}
}

func (t *textRenderer) setAlt(on bool) {
	if on == t.alt {
		return
	}
	if on {
		t.commitIfAny()
		t.addLine(altScreenNote())
	}
	t.alt = on
	t.line, t.col = t.line[:0], 0
}

func (t *textRenderer) put(r rune) {
	if t.alt {
		return
	}
	for len(t.line) < t.col {
		t.line = append(t.line, ' ')
	}
	if t.col < len(t.line) {
		t.line[t.col] = r
	} else {
		t.line = append(t.line, r)
	}
	t.col++
}

func (t *textRenderer) commit() {
	t.addLine(strings.TrimRight(string(t.line), " "))
	t.line, t.col = t.line[:0], 0
}

func (t *textRenderer) commitIfAny() {
	if len(t.line) > 0 {
		t.commit()
	}
	t.col = 0
}

// addLine keeps at most about twice readCap in memory; String cuts the rest.
func (t *textRenderer) addLine(s string) {
	t.lines = append(t.lines, s)
	t.size += len(s) + 1
	if t.size > 2*readCap {
		drop := 0
		for t.size > readCap && drop < len(t.lines)-1 {
			t.size -= len(t.lines[drop]) + 1
			drop++
		}
		t.lines = append(t.lines[:0], t.lines[drop:]...)
		t.trimmed = true
	}
}

func (t *textRenderer) String() string {
	var sb strings.Builder
	sb.Grow(t.size + len(t.line) + 1)
	for _, s := range t.lines {
		sb.WriteString(s)
		sb.WriteByte('\n')
	}
	if len(t.pend) > 0 && !t.alt {
		sb.WriteString(strings.TrimRight(string(t.line), " "))
		sb.WriteRune(utf8.RuneError)
	} else {
		sb.WriteString(strings.TrimRight(string(t.line), " "))
	}
	out := strings.TrimRight(sb.String(), "\n")
	if len(out) <= readCap && !t.trimmed {
		return out
	}
	if len(out) > readCap {
		cut := len(out) - readCap
		if i := strings.IndexByte(out[cut:], '\n'); i >= 0 && i < 4096 {
			cut += i + 1
		} else {
			for cut < len(out) && !utf8.RuneStart(out[cut]) {
				cut++
			}
		}
		out = out[cut:]
	}
	return truncatedNote() + "\n" + out
}
