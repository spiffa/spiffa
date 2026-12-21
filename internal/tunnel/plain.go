package tunnel

import (
	"strings"
	"unicode"
)

// Plain is what another program or a server said, as one line of text that
// does nothing else where it is printed: without control characters, with
// which it could move a terminal's cursor or rename its window, and without
// those that turn the direction of the text.
func Plain(said string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case unicode.IsControl(r) || unicode.Is(unicode.Cf, r):
			return -1
		}
		return r
	}, strings.ToValidUTF8(said, ""))
}
