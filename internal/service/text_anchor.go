package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/spiffa/spiffa/internal/store"
	"github.com/spiffa/spiffa/internal/textmatch"
)

// TextSel is the text file a thread is on: a file of a version by its role
// ("" for any) and name, or, on a code review, an item's file by its path
// and side (new or old).
type TextSel struct {
	Role, Name string
	Item       int
	Path, Side string
}

// textAnchor is a passage of a text: as a caller sends it, the file by its
// name, or a code review's by its item, path and side; the quote, the
// passage's exact source; and its place in the source as code points,
// [start, end), both or neither. As Spiffa stores it, also what Spiffa fills
// (fillTextAnchor): the 32 code points before and after the quote, its
// first and last line (from 1), the heading of its section, and for a
// text in git its commit.
type textAnchor struct {
	Kind    string  `json:"kind"`
	Name    *string `json:"name,omitempty"`
	Item    *int    `json:"item,omitempty"`
	Path    *string `json:"path,omitempty"`
	Side    *string `json:"side,omitempty"`
	Quote   *string `json:"quote"`
	Start   *int    `json:"start,omitempty"`
	End     *int    `json:"end,omitempty"`
	Prefix  *string `json:"prefix,omitempty"`
	Suffix  *string `json:"suffix,omitempty"`
	Lines   []int   `json:"lines,omitempty"`
	Section string  `json:"section,omitempty"`
	SHA     string  `json:"sha,omitempty"`
}

// maxTextQuote is the most code points a passage's quote holds.
const maxTextQuote = 2000

// textFilled are the fields of a passage's anchor that Spiffa fills from the
// source: its context, its lines, its section and its commit.
var textFilled = []string{"prefix", "suffix", "lines", "section", "sha"}

// textContext is how many code points of the source before and after a
// passage its anchor keeps.
const textContext = 32

// checkTextAnchor checks the anchor of a new thread on a passage of the
// text file sel of version v, and returns the anchor to store. None
// passes, for a general comment. Any other anchor must be a passage's
// shape as a caller sends it, with no field Spiffa does not know and none it
// fills: on a code review an item's file by item, path and side, else a
// text file of v by its name. That file's passage is read (Text): a quote
// with its start and end must be the source there; a quote alone is
// placed where it is, when it is there exactly once. Spiffa fills the rest
// (fillTextAnchor), and for a text in git or a code review's file the
// commit it is read at. A refusal is a
// store.ErrInvalid that names the field.
func (s *Service) checkTextAnchor(ctx context.Context, v store.Version, sel TextSel, anchor json.RawMessage) (json.RawMessage, error) {
	if noAnchor(anchor) {
		return anchor, nil
	}
	a, err := parseTextAnchor(anchor)
	if err != nil {
		return nil, err
	}
	asset, err := s.st.AssetByID(ctx, v.AssetID)
	if err != nil {
		return nil, err
	}
	if asset.Kind == "code" {
		if err := a.checkReviewFile(); err != nil {
			return nil, err
		}
	} else if sel, err = s.textFileSel(ctx, v, sel, a); err != nil {
		return nil, err
	}
	text, err := s.text(ctx, asset, v.Number, sel)
	if err != nil {
		return nil, err
	}
	start, err := passageStart(text, a)
	if err != nil {
		return nil, err
	}
	a = fillTextAnchor(text.Source, a, start, start+utf8.RuneCountInString(*a.Quote))
	a.SHA = text.Commit
	return json.Marshal(a)
}

// textFileSel is the text file of version v that a passage a names by its
// name (sel's role, "" for any, and name), by its own role and name; a
// passage that names no such file is refused.
func (s *Service) textFileSel(ctx context.Context, v store.Version, sel TextSel, a textAnchor) (TextSel, error) {
	if a.Item != nil || a.Path != nil || a.Side != nil {
		return sel, invalidf("text anchor: item, path and side name a code review's file; give the text file's name")
	}
	if a.Name == nil || strings.TrimSpace(*a.Name) == "" {
		return sel, invalidf("text anchor: name: give the text file's name")
	}
	list, err := s.st.Files(ctx, v.ID)
	if err != nil {
		return sel, err
	}
	f, err := fileOf(list, v, sel.Role, sel.Name, "text anchor")
	if err != nil {
		return sel, err
	}
	if !isText(f.MIME) {
		return sel, invalidf("text anchor: name: %s is not a text (%s)", f.Name, f.MIME)
	}
	return TextSel{Role: f.Role, Name: f.Name}, nil
}

// passageStart is where a's quote starts in text, in code points: its
// start, when the quote is the source there; for a quote alone, its one
// exact occurrence. Any other is refused.
func passageStart(text TextFile, a textAnchor) (int, error) {
	if a.Start != nil {
		runes := []rune(text.Source)
		if *a.End > len(runes) || string(runes[*a.Start:*a.End]) != *a.Quote {
			return 0, invalidf("the quote is not at %d–%d of %s", *a.Start, *a.End, text.Name)
		}
		return *a.Start, nil
	}
	found := textmatch.Exact(text.Source, *a.Quote)
	switch {
	case len(found) == 0:
		return 0, invalidf("the quote is not in %s", text.Name)
	case len(found) == 1:
		return found[0], nil
	}
	lines := linesOf([]rune(text.Source), found)
	var where string
	switch {
	case len(lines) == 1:
		where = fmt.Sprintf("line %s of %s %d times", lines[0], text.Name, len(found))
	case len(lines) > maxQuoteLines:
		where = fmt.Sprintf("lines %s and %d more of %s", strings.Join(lines[:maxQuoteLines], ", "), len(lines)-maxQuoteLines, text.Name)
	default:
		where = fmt.Sprintf("lines %s and %s of %s", strings.Join(lines[:len(lines)-1], ", "), lines[len(lines)-1], text.Name)
	}
	return 0, invalidf("the quote is at %s: send a longer quote, or its start and end", where)
}

// maxQuoteLines is the most lines a refusal of a quote found on several
// names.
const maxQuoteLines = 10

// linesOf are the lines, from 1, of the code points at (in order) of
// source, each once.
func linesOf(source []rune, at []int) []string {
	var lines []string
	line, from := 1, 0
	for _, i := range at {
		for _, r := range source[from:i] {
			if r == '\n' {
				line++
			}
		}
		from = i
		if n := strconv.Itoa(line); len(lines) == 0 || lines[len(lines)-1] != n {
			lines = append(lines, n)
		}
	}
	return lines
}

// fillTextAnchor is a passage's anchor a at code points [start, end) of
// source, with all Spiffa fills there: the quote, its start and end, the
// textContext code points before and after it, its first and last line
// and its section (sectionAt). Its commit is left as it is.
func fillTextAnchor(source string, a textAnchor, start, end int) textAnchor {
	runes := []rune(source)
	quote, prefix, suffix := string(runes[start:end]), string(runes[max(0, start-textContext):start]), string(runes[end:min(len(runes), end+textContext)])
	a.Quote, a.Prefix, a.Suffix, a.Start, a.End = &quote, &prefix, &suffix, &start, &end
	a.Lines = []int{lineAt(runes, start), lineAt(runes, max(start, end-1))}
	a.Section = sectionAt(runes, start)
	return a
}

// lineAt is the line, from 1, of the code point at of source.
func lineAt(source []rune, at int) int {
	return 1 + strings.Count(string(source[:at]), "\n")
}

// atxHeading is a markdown heading line (#, ##, … ######) and its text,
// without closing #s.
var atxHeading = regexp.MustCompile(`^ {0,3}#{1,6}(?:[ \t]+(.*?))?(?:[ \t]+#+)?[ \t]*$`)

// fence opens or closes a markdown code block.
var fence = regexp.MustCompile("^ {0,3}(`{3,}|~{3,})")

// sectionAt is the text of the nearest markdown heading at or before the
// line of the code point at of source, outside code blocks; "" for none.
func sectionAt(source []rune, at int) string {
	section, open := "", ""
	lines := strings.Split(string(source[:at]), "\n")
	// the whole line of at, so its own heading counts
	lines[len(lines)-1] += strings.SplitN(string(source[at:]), "\n", 2)[0]
	for _, line := range lines {
		if f := fence.FindStringSubmatch(line); f != nil {
			switch {
			case open == "":
				open = f[1]
			case f[1][0] == open[0] && len(f[1]) >= len(open) && strings.TrimSpace(line[strings.Index(line, f[1])+len(f[1]):]) == "":
				open = ""
			}
			continue
		}
		if m := atxHeading.FindStringSubmatch(line); m != nil && open == "" {
			section = strings.TrimSpace(m[1])
		}
	}
	return section
}

// checkReviewFile refuses a code review's passage that does not name its
// file by item, path and side.
func (a textAnchor) checkReviewFile() error {
	switch {
	case a.Name != nil:
		return invalidf("text anchor: name: a code review's passage names its file by item, path and side")
	case a.Item == nil || *a.Item < 0:
		return invalidf("text anchor: item: give the review's item (from 0)")
	case a.Path == nil || strings.TrimSpace(*a.Path) == "":
		return invalidf("text anchor: path: give the file's path")
	case a.Side == nil || *a.Side != "new" && *a.Side != "old":
		return invalidf(`text anchor: side: give "new" or "old"`)
	}
	return nil
}

// parseTextAnchor is a passage's anchor that has the shape a caller sends
// (checkTextAnchor), whichever file it names; any other is a
// store.ErrInvalid that names the field.
func parseTextAnchor(anchor json.RawMessage) (textAnchor, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(anchor, &fields); err != nil {
		return textAnchor{}, invalidf("text anchor: %s", strings.TrimPrefix(err.Error(), "json: "))
	}
	var kind string
	_ = json.Unmarshal(fields["kind"], &kind) // not a string: no kind
	if kind != "text" {
		return textAnchor{}, invalidf(`text anchor: kind %q: a note on a text is {"kind": "text", "name": …, "quote": …}`, kind)
	}
	for _, filled := range textFilled {
		if _, ok := fields[filled]; ok {
			return textAnchor{}, invalidf("text anchor: %s is filled by Spiffa: leave it out", filled)
		}
	}
	var a textAnchor
	dec := json.NewDecoder(bytes.NewReader(anchor))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&a); err != nil {
		return textAnchor{}, invalidf("text anchor: %s", strings.TrimPrefix(err.Error(), "json: "))
	}
	if a.Name != nil && (a.Item != nil || a.Path != nil || a.Side != nil) {
		return textAnchor{}, invalidf("text anchor: give a text file's name, or a code review's item, path and side, not both")
	}
	n := 0
	if a.Quote != nil {
		n = utf8.RuneCountInString(*a.Quote)
	}
	switch {
	case n == 0 || n > maxTextQuote:
		return textAnchor{}, invalidf("text anchor: quote: give the passage as it is in the source, 1 to %d characters", maxTextQuote)
	case (a.Start == nil) != (a.End == nil):
		return textAnchor{}, invalidf("text anchor: start and end: give both or neither")
	case a.Start != nil && *a.Start < 0:
		return textAnchor{}, invalidf("text anchor: start: give a place in the source, from 0")
	case a.Start != nil && *a.End-*a.Start != n:
		return textAnchor{}, invalidf("text anchor: end: end − start must be the quote's length, %d characters", n)
	}
	return a, nil
}

// isText tells whether a file of the MIME type mime is a text: text/* or
// JSON, as the page shows it (api.js mediaOf).
func isText(mime string) bool {
	return strings.HasPrefix(mime, "text/") || strings.HasPrefix(mime, "application/json")
}
