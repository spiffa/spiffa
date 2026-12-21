// Package assetsfile reads and edits a project's assets.json: the list of
// its assets under permanent UUIDs. An edit changes only the entries and
// members concerned and keeps the rest of the file byte for byte: its order,
// indentation, newlines and members Spiffa does not know.
package assetsfile

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"uuid"
)

const (
	// SchemaVersion is the format's version, the file's "schema".
	SchemaVersion = 1
	// DefaultPath is where the file is in a checkout, unless the project
	// names another path.
	DefaultPath = "assets.json"
	// DefaultReferencePath is the folder for reference pictures when the
	// file names none.
	DefaultReferencePath = "assets/reference"
)

// The values an entry's kind, use and status can have.
var (
	Kinds    = []string{"model", "image", "scene", "audio", "video", "text"}
	Uses     = []string{"game", "marketing", "store", "reference"}
	Statuses = []string{"wip", "in-review", "accepted", "retired"}
)

// Schema is the format as a JSON Schema (draft 2020-12).
//
//go:embed schema.json
var Schema []byte

// Decision is one entry of an asset's decision log.
type Decision struct {
	ID      string     `json:"id"`
	Text    string     `json:"text"`
	From    []string   `json:"from"`
	Refs    []string   `json:"refs"`
	By      DecisionBy `json:"by"`
	At      string     `json:"at"`
	Updated string     `json:"updated,omitempty"`
}

// DecisionBy names who asked for a decision and which agent wrote it.
type DecisionBy struct {
	Asked string `json:"asked"`
	Agent string `json:"agent"`
}

// Entry is one asset of the file.
type Entry struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	Kind      string     `json:"kind"`
	Use       string     `json:"use"`
	Status    string     `json:"status"`
	Version   int        `json:"version"`
	Files     []string   `json:"files"`
	Decisions []Decision `json:"decisions"`
	// Category is the asset's category path, such as environment/trees
	// (CheckCategory); "" for none.
	Category string `json:"category,omitempty"`
}

// File is a parsed assets.json.
type File struct {
	Schema        int     `json:"schema"`
	ReferencePath string  `json:"referencePath"`
	Assets        []Entry `json:"assets"`

	spans spans
}

// ParseError is a file that is not the format's JSON, with the place where
// reading stopped.
type ParseError struct {
	Line, Col int
	Msg       string
}

func (e *ParseError) Error() string { return fmt.Sprintf("line %d: %s", e.Line, e.Msg) }

// Parse reads a file. A missing referencePath reads as DefaultReferencePath.
func Parse(data []byte) (*File, error) {
	var f File
	if err := json.Unmarshal(data, &f); err != nil {
		var syntax *json.SyntaxError
		var typ *json.UnmarshalTypeError
		switch {
		case errors.As(err, &syntax):
			return nil, parseError(data, int(syntax.Offset)-1, err.Error())
		case errors.As(err, &typ):
			return nil, parseError(data, int(typ.Offset)-1, err.Error())
		}
		return nil, parseError(data, 0, err.Error())
	}
	sp, err := scan(data)
	if err != nil {
		return nil, err
	}
	f.spans = sp
	if f.ReferencePath == "" {
		f.ReferencePath = DefaultReferencePath
	}
	return &f, nil
}

// parseError places msg at the byte at.
func parseError(data []byte, at int, msg string) *ParseError {
	at = max(0, min(at, len(data)))
	lineStart := bytes.LastIndexByte(data[:at], '\n') + 1
	return &ParseError{Line: bytes.Count(data[:at], []byte("\n")) + 1, Col: at - lineStart + 1, Msg: msg}
}

// Problems lists what is wrong in the entries: duplicate ids and names,
// values outside Kinds, Uses and Statuses, categories CheckCategory
// refuses, and ids that are not UUIDs.
func (f *File) Problems() []string {
	var out []string
	ids, names := map[string]bool{}, map[string]bool{}
	for _, e := range f.Assets {
		if ids[e.ID] {
			out = append(out, "duplicate id "+e.ID)
		}
		if names[e.Name] {
			out = append(out, "duplicate name "+e.Name)
		}
		ids[e.ID], names[e.Name] = true, true
		for _, c := range []struct {
			member, value string
			allowed       []string
		}{{"kind", e.Kind, Kinds}, {"use", e.Use, Uses}, {"status", e.Status, Statuses}} {
			if !slices.Contains(c.allowed, c.value) {
				out = append(out, fmt.Sprintf("%s: %s %q: give one of %s", e.Name, c.member, c.value, strings.Join(c.allowed, ", ")))
			}
		}
		if err := CheckCategory(e.Category); err != nil {
			out = append(out, e.Name+": "+err.Error())
		}
		if !IsID(e.ID) {
			out = append(out, e.Name+": id is not a UUID")
		}
	}
	return out
}

// IsID tells whether id is an entry id: a UUID in its canonical form.
func IsID(id string) bool {
	u, err := uuid.Parse(id)
	return err == nil && u.String() == id
}

// ByID gives the first entry with the id.
func (f *File) ByID(id string) (Entry, bool) {
	return f.first(func(e Entry) bool { return e.ID == id })
}

// ByName gives the first entry with the name.
func (f *File) ByName(name string) (Entry, bool) {
	return f.first(func(e Entry) bool { return e.Name == name })
}

func (f *File) first(match func(Entry) bool) (Entry, bool) {
	if i := slices.IndexFunc(f.Assets, match); i >= 0 {
		return f.Assets[i], true
	}
	return Entry{}, false
}

// MarshalJSON writes nil lists as [], as the format has them.
func (e Entry) MarshalJSON() ([]byte, error) {
	type plain Entry
	e.Files = orEmpty(e.Files)
	e.Decisions = orEmpty(e.Decisions)
	return marshal(plain(e))
}

// MarshalJSON writes nil lists as [], as the format has them.
func (d Decision) MarshalJSON() ([]byte, error) {
	type plain Decision
	d.From, d.Refs = orEmpty(d.From), orEmpty(d.Refs)
	return marshal(plain(d))
}

func orEmpty[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// marshal is json.Marshal without HTML escaping, so text keeps its < and &.
func marshal(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}
