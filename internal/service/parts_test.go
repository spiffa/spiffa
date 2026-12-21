package service_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
	"github.com/spiffa/spiffa/internal/testenv"
)

// mustRead is the bytes of the file at path.
func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// fileSHA is the SHA-256 of the file at path, the hash its blob would have.
func fileSHA(t *testing.T, path string) string {
	t.Helper()
	return sha(string(mustRead(t, path)))
}

// A version's parts file is checked as it is published, against the node
// paths of the version's model, before any file is stored: one that names a
// node the model lacks, or a name two nodes share, is a 400 that names the
// part and the node, and stores nothing. One that names the model's nodes,
// by path or by name, publishes; files given by hash are read too.
func TestPartsFileCheckedOnPublish(t *testing.T) {
	d := newDeriving(t, "20971520")
	ctx := t.Context()
	dir := t.TempDir()
	v1, names, corrupt, valid := fixture(t, "parts-v1.glb"), fixture(t, "names.glb"), fixture(t, "corrupt.glb"), fixture(t, "parts.json")
	shoe := func(name, nodes string) string {
		return writeFile(t, dir, name, `{"spiffaParts": 1, "parts": [{"name": "shoe_L", "nodes": `+nodes+`, "pivot": [0.1, 0.08, 0], "axes": "pca"}]}`)
	}
	unknown, shared, byPath := shoe("unknown.json", `["shoe_L", "shoe_X"]`), shoe("shared.json", `["Cube.001"]`), shoe("path.json", `["figure/shoe_L"]`)
	big := writeFile(t, dir, "big.json", strings.Repeat(" ", 1<<20+1))
	uploaded, err := d.svc.Upload(ctx, owner, strings.NewReader(`{"spiffaParts": 1, "parts": [{"name": "cap", "nodes": ["cap"], "pivot": [0, 1.7, 0], "axes": "body"}]}`), "parts.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name  string
		files []service.FileInput
		want  error
		says  string
	}{
		{"a node the model lacks", []service.FileInput{{Path: v1, Role: "model"}, {Path: unknown, Role: "parts"}},
			store.ErrInvalid, "file 2: part shoe_L, node shoe_X: the model has no node of that path or name"},
		{"a name two nodes share", []service.FileInput{{Path: shared, Role: "parts"}, {Path: names, Role: "model"}},
			store.ErrInvalid, "file 1: part shoe_L, node Cube.001: 2 nodes of the model have that name; give its path: Cube.001#0, Cube.001#2"},
		{"an uploaded parts file naming a node the model lacks", []service.FileInput{{Path: v1, Role: "model"}, {Hash: uploaded.Hash, Role: "parts", Name: "parts.json"}},
			store.ErrInvalid, "file 2: part cap, node cap: the model has no node of that path or name"},
		{"a parts file without a model", []service.FileInput{{Path: valid, Role: "parts"}, {Path: v1, Role: "lod:far"}},
			store.ErrInvalid, "file 1: a parts file names nodes of the version's model: publish it with the model, a .glb of role model"},
		{"a model whose nodes cannot be read", []service.FileInput{{Path: corrupt, Role: "model"}, {Path: valid, Role: "parts"}},
			store.ErrInvalid, "file 1: the parts file is checked against this model's nodes: not a GLB: its JSON chunk is cut short"},
		{"a parts file over 1 MB", []service.FileInput{{Path: v1, Role: "model"}, {Path: big, Role: "parts"}},
			store.ErrInvalid, "file 2: a parts file holds at most 1 MB"},
		{"a model outside the allowed folders", []service.FileInput{{Path: testenv.SystemFile(), Role: "model", Name: "hero.glb"}, {Path: valid, Role: "parts"}},
			service.ErrForbidden, testenv.SystemFile() + " is outside the allowed folders"},
	} {
		_, err := d.svc.Publish(ctx, agent, "", "hero", service.PublishInput{Kind: "model", Files: c.files})
		if !errors.Is(err, c.want) || !strings.HasPrefix(err.Error(), c.says) {
			t.Errorf("%s: %v, want %v %q", c.name, err, c.want, c.says)
		}
	}
	for _, path := range []string{v1, names, corrupt, valid, unknown, shared, big} {
		err := d.svc.ServeBlob(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil), fileSHA(t, path), "")
		if !errors.Is(err, store.ErrNotFound) {
			t.Errorf("a refused publish stored %s: %v", path, err)
		}
	}
	if _, err := d.svc.GetAsset(ctx, "", "hero"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a refused publish made hero: %v", err)
	}

	model, err := d.svc.Upload(ctx, owner, bytes.NewReader(mustRead(t, v1)), "hero.glb")
	if err != nil {
		t.Fatal(err)
	}
	for _, files := range [][]service.FileInput{
		{{Path: v1, Role: "model"}, {Path: valid, Role: "parts"}},
		{{Hash: model.Hash, Role: "model", Name: "hero.glb"}, {Path: byPath, Role: "parts"}},
	} {
		v := publish(t, d.svc, agent, "hero", service.PublishInput{Kind: "model", Files: files})
		if len(v.Files) != 2 || v.Files[1].Role != "parts" || v.Files[1].Hash != fileSHA(t, files[1].Path) {
			t.Errorf("v%d's files = %+v, want the model and its parts file", v.Number, v.Files)
		}
	}
}

// A version whose parts file is missing has no parts file to check an
// Adjust against: the Adjust is taken, as on a version without one.
func TestAdjustOnAMissingPartsFile(t *testing.T) {
	svc, st := newService(t)
	ctx := t.Context()
	publish(t, svc, agent, "hero", service.PublishInput{Kind: "model", Files: []service.FileInput{{Path: writeFile(t, t.TempDir(), "hero.glb", "glTF hero"), Role: "model"}}})
	a, err := st.AssetBySlug(ctx, "", "hero")
	if err != nil {
		t.Fatal(err)
	}
	v, err := st.VersionByNumber(ctx, a.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	err = st.Write(ctx, func(tx *store.Tx) error {
		_, err := tx.AddMissingFile(store.File{VersionID: v.ID, Role: "parts", Name: "parts.json"}, "not found when it was imported")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	anchor := `{"kind": "model", "adjust": ` + adjustWith(map[string]any{"parts": map[string]any{"shoe_R": adjustPart(nil)}}) + `}`
	if _, err := svc.NewThread(ctx, owner, "", "hero", service.NewThreadInput{Anchor: json.RawMessage(anchor), Body: "shoe_R"}); err != nil {
		t.Errorf("an Adjust on a version whose parts file is missing: %v", err)
	}
}
