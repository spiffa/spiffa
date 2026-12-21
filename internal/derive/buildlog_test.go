package derive

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A build log keeps all of an output that fits its head and tail, after
// what the log held before; of a longer one, the head, a line of its own
// that says how many bytes it left out, and the tail. The disk never holds
// more of the output than the head and twice the tail.
func TestOutputLogKeepsHeadAndTail(t *testing.T) {
	const before = "spiffa: running node build.mjs\n"
	for _, size := range []int{0, 100, logHead + logTail, logHead + logTail + 1, 3*logHead + 12345} {
		path := filepath.Join(t.TempDir(), buildLog)
		if err := os.WriteFile(path, []byte(before), 0o600); err != nil {
			t.Fatal(err)
		}
		// lines of 11 bytes, so the head ends inside one
		output := strings.Repeat("0123456789\n", size/11+1)[:size]
		o, err := openOutputLog(path)
		if err != nil {
			t.Fatal(err)
		}
		for rest := output; len(rest) > 0; {
			chunk := rest[:min(4099, len(rest))]
			if n, err := o.Write([]byte(chunk)); err != nil || n != len(chunk) {
				t.Fatalf("%d bytes: Write = %d, %v", size, n, err)
			}
			rest = rest[len(chunk):]
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if info.Size() > int64(len(before)+logHead+2*logTail) {
				t.Fatalf("%d bytes: the log on the disk has %d bytes, over its head and twice its tail", size, info.Size())
			}
		}
		if err := o.Close(); err != nil {
			t.Fatal(err)
		}

		want := before + output
		if size > logHead+logTail {
			want = before + output[:logHead] + "\n" + fmt.Sprintf("… %d bytes left out …\n", size-logHead-logTail) + output[size-logTail:]
		}
		if got, err := os.ReadFile(path); err != nil || string(got) != want {
			t.Errorf("%d bytes: the log has %d bytes, %v; want %d", size, len(got), err, len(want))
		}
	}
}
