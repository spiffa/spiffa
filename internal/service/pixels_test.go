package service_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/logtest"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
)

// copyFixture copies a fixtures.mjs file into a folder of the test's, which
// agents of newService may publish from, as name (the fixture's own name
// when ""), and returns its path.
func copyFixture(t *testing.T, fixtureName, name string) string {
	t.Helper()
	data, err := os.ReadFile(fixture(t, fixtureName))
	if err != nil {
		t.Fatal(err)
	}
	if name == "" {
		name = fixtureName
	}
	return writeFile(t, t.TempDir(), name, string(data))
}

// pixelsOf is a file's meta.pixels, nil when it has none.
func pixelsOf(t *testing.T, meta json.RawMessage) []int {
	t.Helper()
	var m struct {
		Pixels []int `json:"pixels"`
	}
	if len(meta) > 0 {
		if err := json.Unmarshal(meta, &m); err != nil {
			t.Fatalf("meta %s: %v", meta, err)
		}
	}
	return m.Pixels
}

// fileNamed is the file of a version's detail with that name.
func fileNamed(t *testing.T, v api.VersionDetail, name string) api.File {
	t.Helper()
	for _, f := range v.Files {
		if f.Name == name {
			return f
		}
	}
	t.Fatalf("v%d has no %s", v.Number, name)
	return api.File{}
}

// A publish records a picture's type as its bytes say and its size in
// pixels: a JPEG named .png is image/jpeg; a 16-bit PNG has its size; a
// file that is no picture, or a .png Spiffa cannot decode, keeps the type of
// its name and gets no size. Its meta keeps what the agent gave.
func TestPublishRecordsPixelsAndSniffedType(t *testing.T) {
	svc, st := newService(t)
	broken := writeFile(t, t.TempDir(), "broken.png", "not a png")
	notes := writeFile(t, t.TempDir(), "notes.md", "# Notes\n")
	v := publish(t, svc, agent, "concept", service.PublishInput{Kind: "image", Files: []service.FileInput{
		{Path: copyFixture(t, "mislabelled.png", ""), Role: "image", Meta: json.RawMessage(`{"view": "front"}`)},
		{Path: copyFixture(t, "deep.png", ""), Role: "variant:a"},
		{Path: broken, Role: "variant:b"},
		{Path: notes, Role: "text"},
	}})
	for _, c := range []struct {
		name, mime string
		pixels     []int
	}{
		{"mislabelled.png", "image/jpeg", []int{848, 1264}},
		{"deep.png", "image/png", []int{512, 512}},
		{"broken.png", "image/png", nil},
		{"notes.md", "text/markdown", nil},
	} {
		f := fileNamed(t, v, c.name)
		if got := pixelsOf(t, f.Meta); f.MIME != c.mime || !slices.Equal(got, c.pixels) {
			t.Errorf("%s: %s, pixels %v; want %s, %v", c.name, f.MIME, got, c.mime, c.pixels)
		}
	}
	if meta := string(fileNamed(t, v, "mislabelled.png").Meta); !strings.Contains(meta, `"view":"front"`) {
		t.Errorf("the agent's meta is gone: %s", meta)
	}
	// the blob keeps the type of the name it was stored by (call 19)
	b, err := st.Blob(t.Context(), fileNamed(t, v, "mislabelled.png").Hash)
	if err != nil || b.MIME != "image/png" {
		t.Errorf("the blob: %+v, %v; want image/png", b, err)
	}
}

// oldVersion writes a version of the image asset slug as an older build's
// publish and the import wrote them, through the store: each file of paths (by
// its role) with the type of its name and no meta.pixels.
func oldVersion(t *testing.T, svc *service.Service, st *store.Store, slug string, paths map[string]string) store.Version {
	t.Helper()
	if _, err := svc.EnsureAsset(t.Context(), agent, service.AssetInput{Slug: slug, Kind: "image"}); err != nil {
		t.Fatal(err)
	}
	asset, err := st.AssetBySlug(t.Context(), "", slug)
	if err != nil {
		t.Fatal(err)
	}
	hashes := map[string]string{}
	for role, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		b, err := svc.Upload(t.Context(), owner, bytes.NewReader(data), filepath.Base(path))
		if err != nil {
			t.Fatal(err)
		}
		hashes[role] = b.Hash
	}
	var v store.Version
	err = st.Write(t.Context(), func(tx *store.Tx) error {
		var err error
		if v, err = tx.AddVersion(store.Version{AssetID: asset.ID, AuthorID: agent.Principal.ID}); err != nil {
			return err
		}
		ord := 0
		for role, path := range paths {
			if _, err := tx.AddFile(store.File{VersionID: v.ID, Role: role, Name: filepath.Base(path), Hash: hashes[role], Ord: ord,
				Meta: json.RawMessage(`{"imported": true}`)}); err != nil {
				return err
			}
			ord++
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// A picture stored before Spiffa recorded sizes, as an older build and the
// import wrote its row (the type of its name, no meta.pixels), gets its sniffed
// type and its size on its first read, written to its row so the next read
// need not decode it; an anchor check fills them on a row never read; a
// .png Spiffa cannot decode stays as it is, logged once.
func TestPixelsFilledForOldRows(t *testing.T) {
	logged := logtest.Capture(t)
	svc, st := newService(t)
	broken := writeFile(t, t.TempDir(), "broken.png", "not a png")
	oldVersion(t, svc, st, "concept", map[string]string{"image": copyFixture(t, "mislabelled.png", ""), "variant:b": broken})
	rows := func(slug string) map[string]store.File {
		t.Helper()
		asset, err := st.AssetBySlug(t.Context(), "", slug)
		if err != nil {
			t.Fatal(err)
		}
		v, err := st.VersionByNumber(t.Context(), asset.ID, 1)
		if err != nil {
			t.Fatal(err)
		}
		list, err := st.Files(t.Context(), v.ID)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]store.File{}
		for _, f := range list {
			out[f.Name] = f
		}
		return out
	}
	if f := rows("concept")["mislabelled.png"]; f.MIME != "image/png" || pixelsOf(t, f.Meta) != nil {
		t.Fatalf("the old row as written: %s, %s", f.MIME, f.Meta)
	}

	v, err := svc.GetVersion(t.Context(), "", "concept", 1)
	if err != nil {
		t.Fatal(err)
	}
	if f := fileNamed(t, v, "mislabelled.png"); f.MIME != "image/jpeg" || !slices.Equal(pixelsOf(t, f.Meta), []int{848, 1264}) ||
		!strings.Contains(string(f.Meta), "imported") {
		t.Errorf("GetVersion's mislabelled.png: %s, %s; want image/jpeg, [848,1264] and its meta kept", f.MIME, f.Meta)
	}
	if f := fileNamed(t, v, "broken.png"); f.MIME != "image/png" || pixelsOf(t, f.Meta) != nil {
		t.Errorf("GetVersion's broken.png: %s, %s; want it as it was", f.MIME, f.Meta)
	}
	stored := rows("concept")
	if f := stored["mislabelled.png"]; f.MIME != "image/jpeg" || !slices.Equal(pixelsOf(t, f.Meta), []int{848, 1264}) || !strings.Contains(string(f.Meta), "imported") {
		t.Errorf("the row after the first read: %s, %s; want image/jpeg, [848,1264] and its meta kept", f.MIME, f.Meta)
	}
	if f := stored["broken.png"]; f.MIME != "image/png" || pixelsOf(t, f.Meta) != nil {
		t.Errorf("broken.png's row after the first read: %s, %s", f.MIME, f.Meta)
	}
	if _, err := svc.GetVersion(t.Context(), "", "concept", 1); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(logged.String(), "broken.png"); n != 1 {
		t.Errorf("broken.png logged %d times, want once:\n%s", n, logged)
	}

	// an anchor on a row never read gets its size
	oldVersion(t, svc, st, "concept-2", map[string]string{"image": copyFixture(t, "mislabelled.png", ""), "variant:b": broken})
	th, err := svc.NewThread(t.Context(), owner, "", "concept-2", service.NewThreadInput{FileRole: "image", Body: "the edge",
		Anchor: json.RawMessage(`{"kind": "image", "name": "mislabelled.png", "point": [0.5, 0.25]}`)})
	if err != nil {
		t.Fatal(err)
	}
	if got := sizeOf(t, th.Anchor); !slices.Equal(got, []int{848, 1264}) {
		t.Errorf("the anchor on a row never read: %s, want size [848,1264]", th.Anchor)
	}
	if f := rows("concept-2")["mislabelled.png"]; f.MIME != "image/jpeg" || !slices.Equal(pixelsOf(t, f.Meta), []int{848, 1264}) {
		t.Errorf("the row after the anchor check: %s, %s", f.MIME, f.Meta)
	}
	// one on the picture Spiffa cannot decode has none
	th, err = svc.NewThread(t.Context(), owner, "", "concept-2", service.NewThreadInput{FileRole: "variant:b", Body: "this",
		Anchor: json.RawMessage(`{"kind": "image", "name": "broken.png", "point": [0.5, 0.25], "size": [10, 10]}`)})
	if err != nil {
		t.Fatal(err)
	}
	if sizeOf(t, th.Anchor) != nil {
		t.Errorf("the anchor on broken.png: %s, want no size", th.Anchor)
	}
}

// sizeOf is an image anchor's size, nil when it has none.
func sizeOf(t *testing.T, anchor json.RawMessage) []int {
	t.Helper()
	var a struct {
		Size []int `json:"size"`
	}
	if err := json.Unmarshal(anchor, &a); err != nil {
		t.Fatalf("anchor %s: %v", anchor, err)
	}
	return a.Size
}
