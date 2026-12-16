package logs

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func render(chunks ...string) string {
	var t textRenderer
	for _, c := range chunks {
		t.Write([]byte(c))
	}
	return t.String()
}

func TestRender(t *testing.T) {
	cases := []struct {
		name string
		in   []string
		want string
	}{
		{"colors", []string{"\x1b[1;31mred\x1b[0m text"}, "red text"},
		{"osc bel", []string{"\x1b]0;user@host: ~\x07prompt$ ls"}, "prompt$ ls"},
		{"osc st", []string{"\x1b]2;title\x1b\\x"}, "x"},
		{"dcs", []string{"a\x1bPq#0;1;2\x1b\\b"}, "ab"},
		{"charset", []string{"\x1b(Bok\x1b="}, "ok"},
		{"cr overwrite", []string{"abc\rX"}, "Xbc"},
		{"progress", []string{"10%\r20%\r100%\r\ndone"}, "100%\ndone"},
		{"backspace", []string{"abc\b\bX"}, "aXc"},
		{"crlf", []string{"a\r\nb\r\n\r\nc"}, "a\nb\n\nc"},
		{"lf only", []string{"a\nb"}, "a\nb"},
		{"erase line", []string{"abcdef\r\x1b[Kxy"}, "xy"},
		{"erase after cursor", []string{"abcdef\b\b\b\x1b[K"}, "abc"},
		{"cursor forward", []string{"a\x1b[3Cb"}, "a   b"},
		{"bell and nul", []string{"a\x07\x00b"}, "ab"},
		{"invalid utf8", []string{"a\xffb"}, "a�b"},
		{"truncated utf8 at end", []string{"a\xe1\xba"}, "a�"},
		{"utf8 cut by control", []string{"a\xe1\r\nb"}, "a�\nb"},
		{"esc split", []string{"\x1b", "[3", "1mred"}, "red"},
		{"osc split", []string{"\x1b]0;ti", "tle\x07", "x"}, "x"},
		{"st split", []string{"\x1b]0;t\x1b", "\\x"}, "x"},
		{"alt screen", []string{"$ vim a\r\n\x1b[?1049h\x1b[Hfile content\r\n~\r\n\x1b[?1049l$ ok\r\n"},
			"$ vim a\n" + altScreenNote() + "\n$ ok"},
		{"alt screen 47", []string{"x\x1b[?47hhidden\x1b[?47ly"}, "x\n" + altScreenNote() + "\ny"},
		{"trailing spaces", []string{"a   \r\nb"}, "a\nb"},
	}
	for _, c := range cases {
		if got := render(c.in...); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestRenderUTF8SplitEveryByte(t *testing.T) {
	s := "Xin chào thế giới 🙂 – đã kết nối\r\n"
	var chunks []string
	for i := 0; i < len(s); i++ {
		chunks = append(chunks, s[i:i+1])
	}
	if got, want := render(chunks...), strings.TrimSpace(s); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestRenderNoteResetsState(t *testing.T) {
	var r textRenderer
	r.Write([]byte("abc\x1b]0;unterminated title"))
	r.Note("NOTE")
	r.Write([]byte("tiếp"))
	if got, want := r.String(), "abc\nNOTE\ntiếp"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestRenderCap(t *testing.T) {
	var r textRenderer
	line := strings.Repeat("ă", 50) + "\r\n" // 2-byte runes
	for i := 0; i < (3<<20)/len(line)+1; i++ {
		r.Write([]byte(line))
	}
	r.Write([]byte("cuối cùng"))
	out := r.String()
	if !strings.HasPrefix(out, truncatedNote()+"\n") {
		t.Fatalf("missing truncation note: %q", out[:80])
	}
	if !strings.HasSuffix(out, "cuối cùng") {
		t.Fatal("lost the end of the text")
	}
	if len(out) > readCap+len(truncatedNote())+1 {
		t.Fatalf("text too long: %d", len(out))
	}
	if !utf8.ValidString(out) {
		t.Fatal("invalid UTF-8 after cut")
	}
	body := strings.TrimPrefix(out, truncatedNote()+"\n")
	if !strings.HasPrefix(body, strings.Repeat("ă", 50)+"\n") {
		t.Fatal("cut is not on a line boundary")
	}

	// A small text is returned whole, with no note.
	if got := render("ngắn"); got != "ngắn" {
		t.Fatalf("got %q", got)
	}
}
