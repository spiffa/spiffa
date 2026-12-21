// Package logline keeps the server's log readable whatever a record
// repeats. An error or a file's name may hold text a visitor sent: written
// as it is, a newline in it would start a line that looks like another
// record, and a long one would fill the disk.
package logline

import (
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// maxRecord is the most bytes of a record the log keeps, room for a stack
// trace.
const maxRecord = 16 << 10

// Writer is the output for a log.Logger, which writes each record in one
// call, that writes to w:
//   - a record's further lines, such as a stack trace's, start with a tab,
//     so only a record starts at a line's start;
//   - control characters other than newline and tab are escaped, as Go
//     quotes them;
//   - a record longer than 16 KiB is cut, and says by how much.
func Writer(w io.Writer) io.Writer { return writer{w} }

type writer struct{ w io.Writer }

func (l writer) Write(p []byte) (int, error) {
	record, cut := strings.TrimSuffix(string(p), "\n"), 0
	if len(record) > maxRecord {
		end := maxRecord
		for end > maxRecord-utf8.UTFMax && !utf8.RuneStart(record[end]) {
			end--
		}
		record, cut = record[:end], len(record)-end
	}
	var out strings.Builder
	for _, r := range record {
		switch {
		case r == '\n':
			out.WriteString("\n\t")
		case r != '\t' && unicode.IsControl(r):
			out.WriteString(strings.Trim(strconv.QuoteRune(r), "'"))
		default:
			out.WriteRune(r)
		}
	}
	if cut > 0 {
		fmt.Fprintf(&out, "… (%d more bytes)", cut)
	}
	out.WriteByte('\n')
	if _, err := io.WriteString(l.w, out.String()); err != nil {
		return 0, err
	}
	return len(p), nil
}
