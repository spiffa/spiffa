package assetsfile

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// span is the bytes [start, end) of the file.
type span struct{ start, end int }

// member is one "name": value of an object.
type member struct {
	name  string
	key   int // the name's opening quote
	value span
}

// element is one value of the assets list.
type element struct {
	span
	lead    int    // after the '[' or ',' before it
	id      string // its "id", when a string
	members []member
}

// spans are where the parts of a file are.
type spans struct {
	assetsKey  int // the opening quote of the root's "assets", or -1 when it holds no list
	open, shut int // after the assets list's '[', and at its ']'
	elements   []element
}

// scan finds the spans of a file that json.Unmarshal has read into a File,
// in one pass of json.Decoder.Token.
func scan(data []byte) (spans, error) {
	sp := spans{assetsKey: -1}
	dec := json.NewDecoder(bytes.NewReader(data))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return sp, parseError(data, skipSpace(data, 0), "the file is not a JSON object")
	}
	_, _, err := readObject(dec, data, func(m member) error {
		if m.name != "assets" || data[m.value.start] != '[' {
			return skipValue(dec)
		}
		if _, err := dec.Token(); err != nil {
			return err
		}
		sp.assetsKey, sp.open, sp.elements = m.key, offset(dec), nil
		for {
			before := offset(dec)
			if !dec.More() {
				break
			}
			el := element{lead: before} // the first element's: right after the '['
			if i := skipSpace(data, before); data[i] == ',' {
				el.lead = i + 1
			}
			el.start = skipSpace(data, el.lead)
			if data[el.start] != '{' {
				if err := skipValue(dec); err != nil {
					return err
				}
			} else {
				if _, err := dec.Token(); err != nil {
					return err
				}
				members, _, err := readObject(dec, data, func(m member) error {
					if m.name != "id" {
						return skipValue(dec)
					}
					tok, err := dec.Token()
					if s, ok := tok.(string); ok && el.id == "" {
						el.id = s
					}
					return err
				})
				if err != nil {
					return err
				}
				el.members = members
			}
			el.end = offset(dec)
			sp.elements = append(sp.elements, el)
		}
		if _, err := dec.Token(); err != nil {
			return err
		}
		sp.shut = offset(dec) - 1
		return nil
	})
	return sp, err
}

// readObject reads the members of an object whose '{' was just read, and
// its '}'. value reads each member's value, given the member with its key
// and its value's start. It gives the offset of the '}'.
func readObject(dec *json.Decoder, data []byte, value func(member) error) ([]member, int, error) {
	var members []member
	for {
		before := offset(dec)
		if !dec.More() {
			break
		}
		tok, err := dec.Token()
		if err != nil {
			return nil, 0, err
		}
		name, _ := tok.(string)
		m := member{name: name, key: skipSpace(data, skipComma(data, skipSpace(data, before)))}
		m.value.start = skipSpace(data, skipColon(data, skipSpace(data, offset(dec))))
		if err := value(m); err != nil {
			return nil, 0, err
		}
		m.value.end = offset(dec)
		members = append(members, m)
	}
	if _, err := dec.Token(); err != nil {
		return nil, 0, err
	}
	return members, offset(dec) - 1, nil
}

// skipValue reads one value, however deep.
func skipValue(dec *json.Decoder) error {
	depth := 0
	for {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		switch tok {
		case json.Delim('{'), json.Delim('['):
			depth++
		case json.Delim('}'), json.Delim(']'):
			depth--
		}
		if depth == 0 {
			return nil
		}
	}
}

func offset(dec *json.Decoder) int { return int(dec.InputOffset()) }

func skipSpace(data []byte, i int) int {
	for i < len(data) && strings.IndexByte(" \t\r\n", data[i]) >= 0 {
		i++
	}
	return i
}

func skipComma(data []byte, i int) int { return skipByte(data, i, ',') }
func skipColon(data []byte, i int) int { return skipByte(data, i, ':') }

func skipByte(data []byte, i int, c byte) int {
	if i < len(data) && data[i] == c {
		return i + 1
	}
	return i
}

// Edit is one change Apply makes.
type Edit interface{ apply(*editor) error }

// Member is a member's name and its new value.
type Member struct {
	Name  string
	Value any
}

// SetMembers sets members of the entry with the id. A member the entry lacks
// is added after its last one.
type SetMembers struct {
	ID      string
	Members []Member
}

// RemoveMember removes a member of the entry with the id; one the entry
// lacks is left so. The id is never removed.
type RemoveMember struct{ ID, Name string }

// AddEntry adds an entry after the last one.
type AddEntry struct{ Entry Entry }

// RemoveEntry removes the entry with the id.
type RemoveEntry struct{ ID string }

// editor holds the file as it is between edits.
type editor struct {
	data []byte
	file *File
	nl   string // the file's newline
	unit string // the file's first indentation step
}

// Apply makes the edits in order. Every byte outside the values, members
// and entries concerned stays as it was.
func Apply(data []byte, edits ...Edit) ([]byte, error) {
	f, err := Parse(data)
	if err != nil {
		return nil, err
	}
	e := &editor{data: data, file: f, nl: newline(data), unit: indentUnit(data)}
	for _, edit := range edits {
		if err := edit.apply(e); err != nil {
			return nil, err
		}
	}
	return e.data, nil
}

// New is a fresh file of the entries, indented by two spaces.
func New(referencePath string, entries []Entry) []byte {
	if referencePath == "" {
		referencePath = DefaultReferencePath
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(struct {
		Schema        int     `json:"schema"`
		ReferencePath string  `json:"referencePath"`
		Assets        []Entry `json:"assets"`
	}{SchemaVersion, referencePath, orEmpty(entries)}); err != nil {
		panic(err) // strings and numbers only
	}
	return b.Bytes()
}

func (s SetMembers) apply(e *editor) error {
	for _, m := range s.Members {
		el, ok := e.element(s.ID)
		if !ok {
			return noEntry(s.ID)
		}
		if i := slices.IndexFunc(el.members, func(x member) bool { return x.name == m.Name }); i >= 0 {
			v := el.members[i]
			text, err := e.render(m.Value, e.indent(v.key))
			if err != nil {
				return err
			}
			if err := e.splice(v.value.start, v.value.end, text); err != nil {
				return err
			}
			continue
		}
		// The entry has its "id", so it has a last member.
		last := el.members[len(el.members)-1]
		ind := e.indent(last.key)
		text, err := e.member(m, ind)
		if err != nil {
			return err
		}
		if err := e.splice(last.value.end, last.value.end, ","+e.nl+ind+text); err != nil {
			return err
		}
	}
	return nil
}

func (r RemoveMember) apply(e *editor) error {
	if r.Name == "id" {
		return errors.New("an entry keeps its id")
	}
	el, ok := e.element(r.ID)
	if !ok {
		return noEntry(r.ID)
	}
	i := slices.IndexFunc(el.members, func(x member) bool { return x.name == r.Name })
	switch {
	case i < 0:
		return nil
	case i == 0: // the entry has its "id", so a member follows
		return e.splice(el.members[0].key, el.members[1].key, "")
	default:
		return e.splice(el.members[i-1].value.end, el.members[i].value.end, "")
	}
}

func (a AddEntry) apply(e *editor) error {
	if _, ok := e.file.ByID(a.Entry.ID); ok {
		return fmt.Errorf("id %s is in assets.json already", a.Entry.ID)
	}
	if _, ok := e.file.ByName(a.Entry.Name); ok {
		return fmt.Errorf("name %s is in assets.json already", a.Entry.Name)
	}
	sp := e.file.spans
	if sp.assetsKey < 0 {
		return errors.New("assets.json has no assets list")
	}
	if n := len(sp.elements); n > 0 {
		last := sp.elements[n-1]
		text, err := e.render(a.Entry, e.indent(last.start))
		if err != nil {
			return err
		}
		return e.splice(last.end, last.end, ","+string(e.data[last.lead:last.start])+text)
	}
	ind := strings.Repeat(e.unit, 2)
	text, err := e.render(a.Entry, ind)
	if err != nil {
		return err
	}
	return e.splice(sp.open, sp.shut, e.nl+ind+text+e.nl+e.indent(sp.assetsKey))
}

func (r RemoveEntry) apply(e *editor) error {
	els := e.file.spans.elements
	i := slices.IndexFunc(els, func(el element) bool { return el.id == r.ID })
	switch {
	case i < 0:
		return noEntry(r.ID)
	case len(els) == 1:
		return e.splice(e.file.spans.open, e.file.spans.shut, "")
	case i == 0:
		return e.splice(els[0].start, els[1].start, "")
	default:
		return e.splice(els[i-1].end, els[i].end, "")
	}
}

func noEntry(id string) error { return fmt.Errorf("no entry %s in assets.json", id) }

// element gives the first entry with the id.
func (e *editor) element(id string) (element, bool) {
	els := e.file.spans.elements
	if i := slices.IndexFunc(els, func(el element) bool { return el.id == id }); i >= 0 {
		return els[i], true
	}
	return element{}, false
}

// splice puts text in place of the bytes [start, end) and reads the file
// again.
func (e *editor) splice(start, end int, text string) error {
	data := slices.Concat(e.data[:start], []byte(text), e.data[end:])
	f, err := Parse(data)
	if err != nil {
		return fmt.Errorf("an edit broke assets.json: %w", err)
	}
	e.data, e.file = data, f
	return nil
}

// member renders `"name": value` for a member on a line indented by prefix.
func (e *editor) member(m Member, prefix string) (string, error) {
	name, err := e.render(m.Name, "")
	if err != nil {
		return "", err
	}
	value, err := e.render(m.Value, prefix)
	if err != nil {
		return "", err
	}
	return name + ": " + value, nil
}

// render is v as JSON, its lines after the first indented by prefix and
// then the file's unit, with the file's newline.
func (e *editor) render(v any, prefix string) (string, error) {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent(prefix, e.unit)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return strings.ReplaceAll(strings.TrimSuffix(b.String(), "\n"), "\n", e.nl), nil
}

// indent is the whitespace that starts the line holding the byte at.
func (e *editor) indent(at int) string {
	start := bytes.LastIndexByte(e.data[:at], '\n') + 1
	end := start
	for end < at && (e.data[end] == ' ' || e.data[end] == '\t') {
		end++
	}
	return string(e.data[start:end])
}

// newline is "\r\n" when the file's first newline is, else "\n".
func newline(data []byte) string {
	if i := bytes.IndexByte(data, '\n'); i > 0 && data[i-1] == '\r' {
		return "\r\n"
	}
	return "\n"
}

// indentUnit is the indentation of the file's first indented line, else two
// spaces.
func indentUnit(data []byte) string {
	for line := range bytes.Lines(data) {
		if n := len(line) - len(bytes.TrimLeft(line, " \t")); n > 0 && n < len(bytes.TrimRight(line, "\r\n")) {
			return string(line[:n])
		}
	}
	return "  "
}
