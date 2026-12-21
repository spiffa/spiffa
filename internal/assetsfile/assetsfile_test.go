package assetsfile

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
)

const (
	idHero   = "0193a5c0-7e1f-7a3b-9c4d-1e2f3a4b5c6d"
	idBarn   = "0193a5c0-7e1f-7a3b-9c4d-1e2f3a4b5c6e"
	idTree   = "0193a5c0-7e1f-7a3b-9c4d-1e2f3a4b5c6f"
	idNew    = "0193a5c0-7e1f-7a3b-9c4d-1e2f3a4b5c70"
	idChoice = "0193a5c0-7e1f-7a3b-9c4d-1e2f3a4b5c71"
)

// sample is a file without referencePath: two entries, the first with a
// decision.
const sample = `{
  "schema": 1,
  "assets": [
    {
      "id": "` + idHero + `",
      "name": "char-06",
      "kind": "model",
      "use": "game",
      "status": "accepted",
      "version": 3,
      "files": ["public/models/char-06.glb"],
      "decisions": [
        {
          "id": "` + idChoice + `",
          "text": "Keep the scarf red.",
          "from": ["th-1"],
          "refs": [],
          "by": {"asked": "owner", "agent": "claude"},
          "at": "2026-12-10T10:00:00Z"
        }
      ]
    },
    {
      "id": "` + idBarn + `",
      "name": "barn",
      "kind": "model",
      "use": "game",
      "status": "wip",
      "version": 0,
      "files": [],
      "decisions": []
    }
  ]
}
`

// three is a file with three entries, for adding and removing.
func three() string {
	return string(New("assets/reference", []Entry{
		{ID: idHero, Name: "char-06", Kind: "model", Use: "game", Status: "accepted", Version: 3, Files: []string{"a.glb"}},
		{ID: idBarn, Name: "barn", Kind: "model", Use: "game", Status: "wip"},
		{ID: idTree, Name: "tree", Kind: "image", Use: "reference", Status: "accepted", Version: 1},
	}))
}

func mustApply(t *testing.T, data string, edits ...Edit) string {
	t.Helper()
	out, err := Apply([]byte(data), edits...)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	return string(out)
}

func mustParse(t *testing.T, data string) *File {
	t.Helper()
	f, err := Parse([]byte(data))
	if err != nil {
		t.Fatalf("Parse: %v\n%s", err, data)
	}
	return f
}

func TestParseReadsEntriesAndDefaults(t *testing.T) {
	f := mustParse(t, sample)
	if f.Schema != 1 || f.ReferencePath != "assets/reference" {
		t.Fatalf("schema %d, referencePath %q", f.Schema, f.ReferencePath)
	}
	if len(f.Assets) != 2 {
		t.Fatalf("%d entries, want 2", len(f.Assets))
	}
	hero := f.Assets[0]
	if hero.ID != idHero || hero.Name != "char-06" || hero.Kind != "model" || hero.Use != "game" || hero.Status != "accepted" || hero.Version != 3 || !slices.Equal(hero.Files, []string{"public/models/char-06.glb"}) {
		t.Fatalf("first entry %+v", hero)
	}
	if len(hero.Decisions) != 1 {
		t.Fatalf("decisions %+v", hero.Decisions)
	}
	d := hero.Decisions[0]
	if d.ID != idChoice || d.Text != "Keep the scarf red." || !slices.Equal(d.From, []string{"th-1"}) || d.By != (DecisionBy{Asked: "owner", Agent: "claude"}) || d.At != "2026-12-10T10:00:00Z" {
		t.Fatalf("decision %+v", d)
	}
	if f.Assets[1].Name != "barn" || len(f.Assets[1].Decisions) != 0 {
		t.Fatalf("second entry %+v", f.Assets[1])
	}
	if p := f.Problems(); len(p) != 0 {
		t.Fatalf("problems %v", p)
	}
}

func TestParseErrorNamesTheLine(t *testing.T) {
	data := "{\n  \"schema\": 1,\n<<<<<<< HEAD\n  \"assets\": []\n=======\n  \"assets\": [ ]\n>>>>>>> feat\n}\n"
	_, err := Parse([]byte(data))
	var pe *ParseError
	if !errors.As(err, &pe) {
		t.Fatalf("err %v (%T), want *ParseError", err, err)
	}
	if pe.Line != 3 || pe.Col != 1 {
		t.Fatalf("line %d col %d, want 3 and 1", pe.Line, pe.Col)
	}
	if !strings.HasPrefix(err.Error(), "line 3: ") {
		t.Fatalf("Error() = %q", err.Error())
	}
}

func TestDuplicateNamesAndIdsProblems(t *testing.T) {
	data := New("", []Entry{
		{ID: idHero, Name: "char-06", Kind: "model", Use: "game", Status: "accepted", Version: 3},
		{ID: idBarn, Name: "char-06", Kind: "model", Use: "game", Status: "wip"},
		{ID: idBarn, Name: "barn", Kind: "sound", Use: "web", Status: "done"},
		{ID: "not-a-uuid", Name: "odd", Kind: "text", Use: "store", Status: "retired"},
	})
	f := mustParse(t, string(data))
	want := []string{
		"duplicate name char-06",
		"duplicate id " + idBarn,
		`barn: kind "sound": give one of model, image, scene, audio, video, text`,
		`barn: use "web": give one of game, marketing, store, reference`,
		`barn: status "done": give one of wip, in-review, accepted, retired`,
		"odd: id is not a UUID",
	}
	got := f.Problems()
	for _, w := range want {
		if !slices.Contains(got, w) {
			t.Errorf("Problems() lacks %q: %q", w, got)
		}
	}
	if len(got) != len(want) {
		t.Errorf("Problems() = %q, want %d", got, len(want))
	}
	if e, ok := f.ByName("char-06"); !ok || e.ID != idHero {
		t.Fatalf("ByName = %+v %v, want the first", e, ok)
	}
	if e, ok := f.ByID(idBarn); !ok || e.Name != "char-06" {
		t.Fatalf("ByID = %+v %v, want the first", e, ok)
	}
	if _, ok := f.ByID(idNew); ok {
		t.Fatal("ByID found an id not in the file")
	}
}

func TestSetMembersChangesOnlyTheirValues(t *testing.T) {
	out := mustApply(t, sample, SetMembers{ID: idBarn, Members: []Member{{"status", "accepted"}, {"version", 1}}})
	status := strings.Index(sample, `"wip"`)
	version := strings.Index(sample[status:], `"version": 0`) + status + len(`"version": `)
	want := sample[:status] + `"accepted"` + sample[status+len(`"wip"`):version] + "1" + sample[version+1:]
	if out != want {
		t.Fatalf("got\n%s\nwant\n%s", out, want)
	}
	if e, _ := mustParse(t, out).ByID(idBarn); e.Status != "accepted" || e.Version != 1 {
		t.Fatalf("entry %+v", e)
	}
}

func TestEditKeepsCRLFTabsAndUnknownMembers(t *testing.T) {
	data := strings.Join([]string{
		"{",
		"\t\"schema\": 1,",
		"\t\"referencePath\": \"art/ref\",",
		"\t\"assets\": [",
		"\t\t{",
		"\t\t\t\"id\": \"" + idHero + "\",",
		"\t\t\t\"name\": \"char-06\",",
		"\t\t\t\"kind\": \"model\",",
		"\t\t\t\"use\": \"game\",",
		"\t\t\t\"status\": \"wip\",",
		"\t\t\t\"version\": 0,",
		"\t\t\t\"files\": [],",
		"\t\t\t\"notes\": \"x\"",
		"\t\t}",
		"\t]",
		"}",
	}, "\r\n")
	d := Decision{ID: idChoice, Text: "Red & <warm>", By: DecisionBy{Asked: "owner", Agent: "claude"}, At: "2026-12-10T10:00:00Z"}
	out := mustApply(t, data, SetMembers{ID: idHero, Members: []Member{{"decisions", []Decision{d}}}})

	if strings.Count(out, "\n") != strings.Count(out, "\r\n") {
		t.Fatalf("a bare LF in\n%q", out)
	}
	if strings.HasSuffix(out, "\n") {
		t.Fatal("a final newline was added")
	}
	if !strings.Contains(out, "\t\t\t\"notes\": \"x\",\r\n") {
		t.Fatalf("notes changed:\n%q", out)
	}
	added := out[strings.Index(out, `"notes": "x"`):]
	lines := strings.Split(added, "\r\n")[1:]
	lines = lines[:len(lines)-3] // the entry's, the array's and the root's closing lines
	if len(lines) < 3 {
		t.Fatalf("decisions lines %q", lines)
	}
	for _, l := range lines {
		if !strings.HasPrefix(l, "\t\t") {
			t.Fatalf("line %q does not start with two tabs:\n%s", l, out)
		}
	}
	if !strings.Contains(out, `"text": "Red & <warm>"`) {
		t.Fatalf("text escaped:\n%s", out)
	}
	if !strings.HasPrefix(out, data[:strings.Index(data, `"notes"`)]) {
		t.Fatal("the bytes before the change moved")
	}
	f := mustParse(t, out)
	if e, _ := f.ByID(idHero); len(e.Decisions) != 1 || !reflect.DeepEqual(e.Decisions[0], Decision{ID: idChoice, Text: "Red & <warm>", From: []string{}, Refs: []string{}, By: d.By, At: d.At}) {
		t.Fatalf("decisions %+v", e.Decisions)
	}
}

func TestAddEntryMatchesNeighbours(t *testing.T) {
	entry := Entry{ID: idNew, Name: "kiosk", Kind: "model", Use: "game", Status: "accepted", Version: 1, Files: []string{"k.glb"}}
	out := mustApply(t, sample, AddEntry{Entry: entry})
	want := strings.TrimSuffix(sample, "\n  ]\n}\n") + `,
    {
      "id": "` + idNew + `",
      "name": "kiosk",
      "kind": "model",
      "use": "game",
      "status": "accepted",
      "version": 1,
      "files": [
        "k.glb"
      ],
      "decisions": []
    }
  ]
}
`
	if out != want {
		t.Fatalf("got\n%s\nwant\n%s", out, want)
	}

	first := Entry{ID: idHero, Name: "char-06", Kind: "model", Use: "game", Status: "wip"}
	one, both := New("", []Entry{first}), New("", []Entry{first, entry})
	if out := mustApply(t, string(one), AddEntry{Entry: entry}); out != string(both) {
		t.Fatalf("into a one-entry list, got\n%s\nwant\n%s", out, both)
	}

	empty := "{\n\t\"schema\": 1,\n\t\"assets\": []\n}"
	out = mustApply(t, empty, AddEntry{Entry: entry})
	if !strings.Contains(out, "\t\"assets\": [\n\t\t{\n\t\t\t\"id\": ") || !strings.HasSuffix(out, "\t\t}\n\t]\n}") {
		t.Fatalf("into an empty list:\n%s", out)
	}
	if e, ok := mustParse(t, out).ByName("kiosk"); !ok || e.ID != idNew {
		t.Fatalf("entry %+v", e)
	}
}

func TestAddEntryRefusesDuplicateName(t *testing.T) {
	_, err := Apply([]byte(sample), AddEntry{Entry: Entry{ID: idNew, Name: "barn", Kind: "model", Use: "game", Status: "wip"}})
	if err == nil || err.Error() != "name barn is in assets.json already" {
		t.Fatalf("err %v", err)
	}
	_, err = Apply([]byte(sample), AddEntry{Entry: Entry{ID: idBarn, Name: "barn-2", Kind: "model", Use: "game", Status: "wip"}})
	if err == nil || err.Error() != "id "+idBarn+" is in assets.json already" {
		t.Fatalf("err %v", err)
	}
}

func TestRemoveEntryLeavesValidJSON(t *testing.T) {
	data := three()
	segment := func(s, name string) string {
		f := mustParse(t, s)
		for i, e := range f.Assets {
			if e.Name == name {
				sp := f.spans.elements[i].span
				return s[sp.start:sp.end]
			}
		}
		t.Fatalf("no %s", name)
		return ""
	}
	for _, gone := range []struct{ id, name string }{{idHero, "char-06"}, {idBarn, "barn"}, {idTree, "tree"}} {
		out := mustApply(t, data, RemoveEntry{ID: gone.id})
		f := mustParse(t, out)
		if len(f.Assets) != 2 {
			t.Fatalf("removing %s left %d entries", gone.name, len(f.Assets))
		}
		if _, ok := f.ByID(gone.id); ok {
			t.Fatalf("%s still there", gone.name)
		}
		for _, kept := range []string{"char-06", "barn", "tree"} {
			if kept != gone.name && segment(out, kept) != segment(data, kept) {
				t.Fatalf("removing %s changed %s:\n%s", gone.name, kept, out)
			}
		}
		if again := New("assets/reference", f.Assets); string(again) != out {
			t.Fatalf("removing %s: got\n%s\nwant\n%s", gone.name, out, again)
		}
	}
	one := New("", []Entry{{ID: idHero, Name: "char-06", Kind: "model", Use: "game", Status: "wip"}})
	out := mustApply(t, string(one), RemoveEntry{ID: idHero})
	if f := mustParse(t, out); len(f.Assets) != 0 || !strings.Contains(out, `"assets": []`) {
		t.Fatalf("removing the only entry:\n%s", out)
	}
}

func TestSchemaHoldsTheAllowedValues(t *testing.T) {
	var schema struct {
		Properties struct {
			Schema struct{ Const int }
		}
		Defs struct {
			Entry struct {
				Properties map[string]struct{ Enum []string }
			}
		} `json:"$defs"`
	}
	if err := json.Unmarshal(Schema, &schema); err != nil {
		t.Fatal(err)
	}
	if schema.Properties.Schema.Const != SchemaVersion {
		t.Fatalf("schema const %d", schema.Properties.Schema.Const)
	}
	for member, allowed := range map[string][]string{"kind": Kinds, "use": Uses, "status": Statuses} {
		if got := schema.Defs.Entry.Properties[member].Enum; !slices.Equal(got, allowed) {
			t.Errorf("%s enum %q, want %q", member, got, allowed)
		}
	}
}

func TestNewIsSchemaValidShape(t *testing.T) {
	entries := []Entry{{ID: idHero, Name: "char-06", Kind: "model", Use: "game", Status: "wip", Files: []string{}, Decisions: []Decision{}}}
	out := New("art/ref", entries)
	if !bytes.HasSuffix(out, []byte("}\n")) {
		t.Fatalf("no final }\\n:\n%s", out)
	}
	if !bytes.HasPrefix(out, []byte("{\n  \"schema\": 1,\n  \"referencePath\": \"art/ref\",\n  \"assets\": [\n    {\n")) {
		t.Fatalf("head:\n%s", out)
	}
	f := mustParse(t, string(out))
	if f.Schema != SchemaVersion || f.ReferencePath != "art/ref" || len(f.Assets) != 1 {
		t.Fatalf("parsed %+v", f)
	}
	if e := f.Assets[0]; e.ID != idHero || e.Name != "char-06" || len(e.Files) != 0 || len(e.Decisions) != 0 {
		t.Fatalf("entry %+v", e)
	}
	if f := mustParse(t, string(New("", nil))); f.ReferencePath != DefaultReferencePath || len(f.Assets) != 0 {
		t.Fatalf("empty file %+v", f)
	}
}

// writeSample puts sample at <temp>/assets.json.
func writeSample(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), DefaultPath)
	if err := os.WriteFile(path, []byte(sample), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func handEdit(t *testing.T, path, text string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	out, err := Apply(data, SetMembers{ID: idHero, Members: []Member{{"files", []string{text}}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, out, 0o644); err != nil {
		t.Fatal(err)
	}
}

func accept(runs *int) func([]byte) ([]byte, error) {
	return func(current []byte) ([]byte, error) {
		*runs++
		return Apply(current, SetMembers{ID: idBarn, Members: []Member{{"status", "accepted"}}})
	}
}

func setHook(t *testing.T, hook func()) {
	t.Helper()
	testHookBeforeRename = hook
	t.Cleanup(func() { testHookBeforeRename = nil })
}

func TestWriteRetriesWhenTheFileChangesUnderIt(t *testing.T) {
	path := writeSample(t)
	hooked := false
	setHook(t, func() {
		if !hooked {
			hooked = true
			handEdit(t, path, "hand.glb")
		}
	})
	runs := 0
	written, err := Write(path, accept(&runs))
	if err != nil {
		t.Fatal(err)
	}
	if runs != 2 {
		t.Fatalf("edit ran %d times, want 2", runs)
	}
	data, _ := os.ReadFile(path)
	if !bytes.Equal(data, written) {
		t.Fatal("Write returned other bytes than it wrote")
	}
	f := mustParse(t, string(data))
	if hero, _ := f.ByID(idHero); !slices.Equal(hero.Files, []string{"hand.glb"}) {
		t.Fatalf("hand edit lost: %+v", hero)
	}
	if barn, _ := f.ByID(idBarn); barn.Status != "accepted" {
		t.Fatalf("Spiffa's edit lost: %+v", barn)
	}
	if info, _ := os.Stat(path); runtime.GOOS != "windows" && info.Mode().Perm() != 0o644 {
		t.Fatalf("mode %v", info.Mode())
	}
}

func TestWriteGivesUpAfterThreeChanges(t *testing.T) {
	path := writeSample(t)
	n := 0
	setHook(t, func() {
		n++
		handEdit(t, path, "hand-"+string(rune('0'+n))+".glb")
	})
	runs := 0
	_, err := Write(path, accept(&runs))
	if !errors.Is(err, ErrChangedUnderUs) {
		t.Fatalf("err %v", err)
	}
	if runs != 3 {
		t.Fatalf("edit ran %d times, want 3", runs)
	}
	f := mustParse(t, string(must(os.ReadFile(path))))
	if hero, _ := f.ByID(idHero); !slices.Equal(hero.Files, []string{"hand-3.glb"}) {
		t.Fatalf("hand edit %+v", hero)
	}
	if barn, _ := f.ByID(idBarn); barn.Status != "wip" {
		t.Fatalf("Spiffa wrote: %+v", barn)
	}
}

func TestWriteLeavesNoTempFile(t *testing.T) {
	onlyTheFile := func(path string) {
		t.Helper()
		names, err := os.ReadDir(filepath.Dir(path))
		if err != nil {
			t.Fatal(err)
		}
		if len(names) != 1 || names[0].Name() != DefaultPath {
			t.Fatalf("directory holds %v", names)
		}
	}
	runs := 0
	path := writeSample(t)
	if _, err := Write(path, accept(&runs)); err != nil {
		t.Fatal(err)
	}
	onlyTheFile(path)

	path = writeSample(t)
	n := 0
	setHook(t, func() {
		n++
		handEdit(t, path, "hand-"+string(rune('0'+n))+".glb")
	})
	if _, err := Write(path, accept(&runs)); !errors.Is(err, ErrChangedUnderUs) {
		t.Fatalf("err %v", err)
	}
	onlyTheFile(path)

	testHookBeforeRename = nil
	path = writeSample(t)
	if _, err := Write(path, func([]byte) ([]byte, error) { return nil, errors.New("no") }); err == nil {
		t.Fatal("an edit's error was not returned")
	}
	onlyTheFile(path)
}

func TestWriteRefusesAMissingFileOrDirectory(t *testing.T) {
	runs := 0
	dir := t.TempDir()
	for _, path := range []string{filepath.Join(dir, DefaultPath), filepath.Join(dir, "gone", DefaultPath)} {
		if _, err := Write(path, accept(&runs)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s: err %v", path, err)
		}
	}
	if runs != 0 {
		t.Fatalf("edit ran %d times", runs)
	}
}

func TestWriteNewRefusesExisting(t *testing.T) {
	path := filepath.Join(t.TempDir(), DefaultPath)
	if err := WriteNew(path, New("", nil)); err != nil {
		t.Fatal(err)
	}
	if err := WriteNew(path, []byte("{}")); !errors.Is(err, os.ErrExist) {
		t.Fatalf("err %v", err)
	}
	if data := must(os.ReadFile(path)); !bytes.Equal(data, New("", nil)) {
		t.Fatalf("file %s", data)
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// An entry's category is read, a set adds the member after the last one and
// keeps every other byte, a clear takes it away again, and a category the
// rule refuses is a problem of the entry.
func TestEntryCategoryRoundTrip(t *testing.T) {
	data := string(New("", []Entry{{ID: idHero, Name: "char-06", Kind: "model", Use: "game", Status: "wip"}}))
	out := mustApply(t, data, SetMembers{ID: idHero, Members: []Member{{"category", "characters/heroes"}}})
	last := strings.Index(data, `"decisions": []`) + len(`"decisions": []`)
	want := data[:last] + ",\n      \"category\": \"characters/heroes\"" + data[last:]
	if out != want {
		t.Fatalf("got\n%s\nwant\n%s", out, want)
	}
	f := mustParse(t, out)
	if e, _ := f.ByID(idHero); e.Category != "characters/heroes" {
		t.Fatalf("entry %+v, want category characters/heroes", e)
	}
	if p := f.Problems(); len(p) != 0 {
		t.Fatalf("problems %v", p)
	}
	if back := mustApply(t, out, RemoveMember{ID: idHero, Name: "category"}); back != data {
		t.Fatalf("removing the category gave\n%s\nwant\n%s", back, data)
	}

	bad := mustParse(t, mustApply(t, data, SetMembers{ID: idHero, Members: []Member{{"category", "Characters"}}}))
	wantProblem := `char-06: category "Characters": use lowercase words of letters, digits and '-', joined by '/', at most 4 levels, such as environment/trees`
	if got := bad.Problems(); !slices.Equal(got, []string{wantProblem}) {
		t.Fatalf("Problems() = %q, want %q", got, wantProblem)
	}
}

// RemoveMember never takes an entry's id, also of an entry with no other
// member.
func TestRemoveMemberKeepsTheID(t *testing.T) {
	full := string(New("", []Entry{{ID: idHero, Name: "char-06", Kind: "model", Use: "game", Status: "wip"}}))
	alone := `{"assets": [{"id": "` + idHero + `"}]}`
	for _, data := range []string{full, alone} {
		if out, err := Apply([]byte(data), RemoveMember{ID: idHero, Name: "id"}); err == nil || err.Error() != "an entry keeps its id" {
			t.Errorf("removing the id gave %v, %q; want the error an entry keeps its id", err, out)
		}
	}
}

// The schema allows a category by the same rule as CheckCategory.
func TestSchemaHoldsTheCategoryRule(t *testing.T) {
	var schema struct {
		Defs struct {
			Entry struct {
				Properties map[string]struct {
					Type      string
					Pattern   string
					MaxLength int
				}
			}
		} `json:"$defs"`
	}
	if err := json.Unmarshal(Schema, &schema); err != nil {
		t.Fatal(err)
	}
	c := schema.Defs.Entry.Properties["category"]
	if c.Type != "string" || c.Pattern != category.String() || c.MaxLength != maxCategory {
		t.Fatalf("category in the schema = %+v, want a string of %s, at most %d", c, category, maxCategory)
	}
}
