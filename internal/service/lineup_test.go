package service_test

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
)

// A lineup file is checked as it is published, before any file is stored:
// 1 to 16 members, each a .glb file of a model version that exists, is
// neither withdrawn nor a draft (promoting a draft renumbers it) and is no
// lineup, and each with its position when the layout is given. A refusal is a 400 that names the member and its asset, and
// stores nothing; a valid row publishes, and its bytes are stored.
func TestLineupCheckedOnPublish(t *testing.T) {
	d := newDeriving(t, "20971520")
	ctx := t.Context()
	dir := t.TempDir()
	glb := func(name string) service.FileInput {
		return service.FileInput{Path: writeFile(t, dir, name, "glTF "+name), Role: "model"}
	}
	for _, slug := range []string{"char-01", "char-02", "char-03"} {
		d.publishModel(t, slug, false, glb(slug+".glb"))
	}
	d.publishModel(t, "char-03", false, glb("char-03-v2.glb"),
		service.FileInput{Path: writeFile(t, dir, "char-03-hat.glb", "glTF hat"), Role: "variant:hat"},
		service.FileInput{Path: writeFile(t, dir, "char-03-picture.png", "png"), Role: "variant:png"})
	d.publishModel(t, "char-03", true, glb("char-03-v3.glb"))
	addWithdrawn(t, d.st, "char-02")
	publishImage(t, d.svc, "concept-03", "")

	lineup := func(name, body string) service.FileInput {
		return service.FileInput{Path: writeFile(t, dir, name, body), Role: "lineup"}
	}
	member := func(slug string, n int, more string) string {
		return fmt.Sprintf(`{"asset": %q, "version": %d%s}`, slug, n, more)
	}
	row := func(members ...string) string {
		return `{"spiffaLineup": 1, "layout": "row", "members": [` + strings.Join(members, ", ") + `]}`
	}
	three := row(member("char-01", 1, `, "label": "char-01 · 5k"`), member("char-02", 1, ""), member("char-03", 2, `, "role": "variant:hat", "yaw": 90`))
	v := publish(t, d.svc, agent, "lineup-heroes", service.PublishInput{Kind: "model", Files: []service.FileInput{lineup("heroes.json", three)}})
	if len(v.Files) != 1 || v.Files[0].Role != "lineup" || v.Files[0].Hash != sha(three) {
		t.Fatalf("the lineup's files = %+v, want its lineup file", v.Files)
	}

	seventeen := make([]string, 17)
	for i := range seventeen {
		seventeen[i] = member("char-01", 1, "")
	}
	blobs := func() []string {
		t.Helper()
		var out []string
		err := filepath.WalkDir(filepath.Join(d.home, "blobs"), func(path string, e fs.DirEntry, err error) error {
			if err == nil && !e.IsDir() {
				out = append(out, path)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	before := blobs()
	for _, c := range []struct {
		name, body, says string
	}{
		{"17 members", row(seventeen...), "file 2: a lineup lists 1 to 16 members"},
		{"no members", row(), "file 2: a lineup lists 1 to 16 members"},
		{"an unknown asset", row(member("char-01", 1, ""), member("char-09", 1, "")),
			"file 2: member 2 (char-09 v1): no asset has that slug"},
		{"an asset that is no model", row(member("concept-03", 1, "")),
			"file 2: member 1 (concept-03 v1): it is an image asset: a member is a model"},
		{"a version the asset lacks", row(member("char-01", 7, "")),
			"file 2: member 1 (char-01 v7): the asset has no such version"},
		{"a withdrawn version", row(member("char-01", 1, ""), member("char-03", 1, ""), member("char-02", 2, "")),
			"file 2: member 3 (char-02 v2): the version is withdrawn"},
		{"a draft version", row(member("char-01", 1, ""), member("char-03", 3, "")),
			"file 2: member 2 (char-03 v3): the version is a draft: a lineup never lists a draft, promote it first"},
		{"a variant the version lacks", row(member("char-03", 2, `, "role": "variant:x"`)),
			"file 2: member 1 (char-03 v2): the version has no .glb file of role variant:x"},
		{"a variant that is no .glb", row(member("char-03", 2, `, "role": "variant:png"`)),
			"file 2: member 1 (char-03 v2): the version has no .glb file of role variant:png"},
		{"a member that is itself a lineup", row(member("char-01", 1, ""), member("lineup-heroes", 1, "")),
			"file 2: member 2 (lineup-heroes v1): it is a lineup: a member is a model, never another lineup"},
		{"given without a position", `{"spiffaLineup": 1, "layout": "given", "members": [` +
			member("char-01", 1, `, "position": [0, 0, 0]`) + `, ` + member("char-03", 1, "") + `]}`,
			"file 2: member 2 (char-03 v1): position: a given layout places every member: give its position"},
		{"a member's field", row(member("char-01", 1, `, "scale": 0`)),
			"file 2: member 1 (char-01 v1): scale: give a size above 0"},
		{"an unknown member key", row(member("char-01", 1, `, "colour": "red"`)),
			`file 2: a lineup file: unknown field "colour"`},
		{"another layout", `{"spiffaLineup": 1, "layout": "circle", "members": [` + member("char-01", 1, "") + `]}`,
			"file 2: a lineup file: layout: give row or given"},
		{"another format", `{"spiffaLineup": 2, "layout": "row", "members": [` + member("char-01", 1, "") + `]}`,
			"file 2: a lineup file: spiffaLineup: give 1"},
		{"a file over 64 KB", row(member("char-01", 1, "")) + strings.Repeat(" ", 64<<10),
			"file 2: a lineup file holds at most 64 KB"},
	} {
		files := []service.FileInput{glb("refused-" + strings.ReplaceAll(c.name, " ", "-") + ".glb"), lineup("refused.json", c.body)}
		_, err := d.svc.Publish(ctx, agent, "", "lineup-refused", service.PublishInput{Kind: "model", Files: files})
		if !errors.Is(err, store.ErrInvalid) || err.Error() != c.says {
			t.Errorf("%s: %v, want the 400 %q", c.name, err, c.says)
		}
	}
	if after := blobs(); !slices.Equal(after, before) {
		t.Errorf("the refused publishes stored blobs:\n%s\nwas\n%s", strings.Join(after, "\n"), strings.Join(before, "\n"))
	}
	if _, err := d.svc.GetAsset(ctx, "", "lineup-refused"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a refused publish made lineup-refused: %v", err)
	}
}
