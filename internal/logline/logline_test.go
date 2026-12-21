package logline

import (
	"bytes"
	"log"
	"strings"
	"testing"
)

// A record keeps to itself whatever text it repeats: no text starts a line
// of its own, moves a terminal's cursor, or fills the disk.
func TestARecordKeepsToItself(t *testing.T) {
	for name, c := range map[string]struct{ text, want string }{
		"plain text":         {"reading x.png: äå 🙂\tno", "reading x.png: äå 🙂\tno\n"},
		"a newline":          {"x\n2026/01/02 03:04:05 FORGED", "x\n\t2026/01/02 03:04:05 FORGED\n"},
		"a newline last":     {"x\n", "x\n"},
		"a carriage return":  {"x\rFORGED\r\ny", `x\rFORGED\r` + "\n\ty\n"},
		"an escape sequence": {"x\x1b[2J\x00\x7f\u0085y", `x\x1b[2J\x00\x7f\u0085y` + "\n"},
		"a stack trace":      {"panicked: x\ngoroutine 1\n\tmain.go:1", "panicked: x\n\tgoroutine 1\n\t\tmain.go:1\n"},
		"nothing":            {"", "\n"},
	} {
		var out bytes.Buffer
		log.New(Writer(&out), "", 0).Print(c.text)
		if got := out.String(); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// A long record is cut between characters, and says how much is missing.
func TestALongRecordIsCut(t *testing.T) {
	for _, char := range []string{"x", "ä", "🙂"} {
		var out bytes.Buffer
		text := "é" + strings.Repeat(char, 900_000)
		n, err := Writer(&out).Write([]byte(text + "\n"))
		if err != nil || n != len(text)+1 {
			t.Fatalf("Write = %d, %v; want the %d bytes it was given", n, err, len(text)+1)
		}
		kept, said, ok := strings.Cut(strings.TrimSuffix(out.String(), "\n"), "… (")
		if !ok || len(kept) > maxRecord || len(kept) < maxRecord-4 || !strings.HasPrefix(text, kept) || !strings.HasSuffix(said, " more bytes)") {
			t.Errorf("a record of %d %q: %d bytes kept, then %q", 900_000, char, len(kept), said)
		}
	}
}
