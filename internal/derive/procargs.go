package derive

import (
	"bytes"
	"encoding/binary"
	"errors"
)

// parseProcArgs2 is the environment of a process, out of what macOS's
// sysctl kern.procargs2 gives for it: the argument count (a little-endian
// int32), the program's path, NUL padding, the arguments, then the
// environment, each NUL-terminated, until an empty string, after which the
// system adds strings of its own. An environment string the buffer cuts off
// is left out. It is here for every OS, so that its test runs everywhere.
func parseProcArgs2(buf []byte) (env []string, err error) {
	if len(buf) < 4 {
		return nil, errors.New("procargs2: no argument count")
	}
	argc := int32(binary.LittleEndian.Uint32(buf))
	if argc < 0 {
		return nil, errors.New("procargs2: a negative argument count")
	}
	rest := buf[4:]
	end := bytes.IndexByte(rest, 0)
	if end < 0 {
		return nil, errors.New("procargs2: no end to the program's path")
	}
	rest = bytes.TrimLeft(rest[end:], "\x00")
	for range argc {
		end := bytes.IndexByte(rest, 0)
		if end < 0 {
			return nil, errors.New("procargs2: it ends within the arguments")
		}
		rest = rest[end+1:]
	}
	for {
		end := bytes.IndexByte(rest, 0)
		if end <= 0 {
			return env, nil
		}
		env = append(env, string(rest[:end]))
		rest = rest[end+1:]
	}
}
