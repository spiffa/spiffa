package derive

import (
	"encoding/binary"
	"slices"
	"testing"
)

// procArgs2 is a kern.procargs2 buffer of argc, then the strings of rest.
func procArgs2(argc int32, rest string) []byte {
	return append(binary.LittleEndian.AppendUint32(nil, uint32(argc)), rest...)
}

// parseProcArgs2 reads a process's environment out of macOS's
// kern.procargs2: past the argument count, the program's path, its NUL
// padding and the arguments, empty ones too; the environment ends at an
// empty string, before the strings the system adds. A buffer that ends
// before its arguments do is an error.
func TestParseProcArgs2(t *testing.T) {
	for _, c := range []struct {
		name string
		buf  []byte
		want []string
	}{
		{"two arguments", procArgs2(2, "/bin/node\x00\x00\x00node\x00a.mjs\x00TMPDIR=/x\x00HOME=/h\x00\x00"), []string{"TMPDIR=/x", "HOME=/h"}},
		{"an empty argument", procArgs2(3, "/bin/node\x00\x00node\x00\x00a.mjs\x00TMPDIR=/x\x00\x00"), []string{"TMPDIR=/x"}},
		{"the system's strings after", procArgs2(1, "/bin/node\x00node\x00TMPDIR=/x\x00\x00executable_path=/bin/node\x00"), []string{"TMPDIR=/x"}},
		{"no environment", procArgs2(1, "/bin/node\x00node\x00\x00"), nil},
		{"a buffer ending in the environment", procArgs2(1, "/bin/node\x00node\x00TMPDIR=/x\x00HOME"), []string{"TMPDIR=/x"}},
	} {
		env, err := parseProcArgs2(c.buf)
		if err != nil || !slices.Equal(env, c.want) {
			t.Errorf("%s: parseProcArgs2 = %q, %v, want %q", c.name, env, err, c.want)
		}
	}
	for _, c := range []struct {
		name string
		buf  []byte
	}{
		{"no count", []byte{2, 0}},
		{"a negative count", procArgs2(-1, "/bin/node\x00node\x00")},
		{"no end to the program's path", procArgs2(1, "/bin/node")},
		{"fewer arguments than counted", procArgs2(2, "/bin/node\x00\x00node\x00")},
	} {
		if env, err := parseProcArgs2(c.buf); err == nil {
			t.Errorf("%s: parseProcArgs2 = %q, want an error", c.name, env)
		}
	}
}
