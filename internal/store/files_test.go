package store

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/files"
)

// testBlob is a blob of data as the file store would give it.
func testBlob(data, mime string) files.Blob {
	sum := sha256.Sum256([]byte(data))
	return files.Blob{Hash: hex.EncodeToString(sum[:]), Size: int64(len(data)), MIME: mime}
}

func addBlob(t *testing.T, s *Store, b files.Blob) {
	t.Helper()
	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.AddBlob(b) }); err != nil {
		t.Fatal(err)
	}
}

func TestRolePattern(t *testing.T) {
	for _, role := range []string{
		"model", "image", "video", "audio", "text", "scene", "kit", "reference", "attachment", "flow", "parts", "lineup",
		"lod:far", "variant:nohat", "variant:a", "texture:base_color", "render:front-3q", "mix:night", "situation:jam-1", "flow:shirt_body",
	} {
		if !ValidRole(role) {
			t.Errorf("ValidRole(%q) = false, want true", role)
		}
	}
	s, v := openWithVersion(t)
	b := testBlob("glb", "model/gltf-binary")
	addBlob(t, s, b)
	for _, role := range []string{
		"", "Model", "models", "picture", "lod", "lod:", "lod:Far", "render:front view", "render:front/back",
		"flow:", "flow:Shirt", "parts:shoes", "model ", "variant:nohat\n", "texture:a:b",
	} {
		if ValidRole(role) {
			t.Errorf("ValidRole(%q) = true, want false", role)
		}
		_, err := write(t, s, func(tx *Tx) (File, error) {
			return tx.AddFile(File{VersionID: v.ID, Role: role, Name: "hero.glb", Hash: b.Hash})
		})
		if !errors.Is(err, ErrInvalid) {
			t.Errorf("a file of role %q: %v, want ErrInvalid", role, err)
		}
	}
	if n := count(t, s, "version_files"); n != 0 {
		t.Fatalf("%d files stored, want 0", n)
	}
}

// A scene's draw lists and the project's data behind them are scene:<key>
// and data:<key>, the key being a seed, or a seed and -rev; source is what a
// version was made from. The older roles stay.
func TestNewRoles(t *testing.T) {
	for _, role := range []string{"scene:7", "scene:7-rev", "data:7", "data", "source", "scene", "parts", "flow:hand_l"} {
		if !ValidRole(role) {
			t.Errorf("ValidRole(%q) = false, want true", role)
		}
	}
	for _, role := range []string{"scene:", "Scene:7", "scene:7/x", "data:", "data:7 rev", "source:x", "level:7"} {
		if ValidRole(role) {
			t.Errorf("ValidRole(%q) = true, want false", role)
		}
	}
}

// A file an import found no exact copy of is a missing file: its role, name
// and meta, and why its bytes are not there, with no blob and no git ref. A
// missing file may be purged too, and keeps its reason; it never has a blob.
func TestMissingFileRow(t *testing.T) {
	s, v := openWithVersion(t)
	ctx := t.Context()
	missing := must(t, s, func(tx *Tx) (File, error) {
		return tx.AddMissingFile(File{VersionID: v.ID, Role: "model", Name: "hero.glb", Meta: json.RawMessage(`{"path":"/old/hero.glb"}`), Ord: 1},
			"not found when it was imported")
	})
	want := File{ID: missing.ID, VersionID: v.ID, Role: "model", Name: "hero.glb", MIME: "model/gltf-binary", Meta: json.RawMessage(`{"path":"/old/hero.glb"}`),
		Ord: 1, Missing: "not found when it was imported"}
	if missing.ID == 0 || !sameFile(missing, want) {
		t.Fatalf("AddMissingFile = %+v, want %+v", missing, want)
	}
	got, err := s.Files(ctx, v.ID)
	if err != nil || len(got) != 1 || !sameFile(got[0], want) {
		t.Fatalf("Files = %+v, %v; want %+v", got, err, want)
	}

	// refused as AddFile refuses, and without a reason
	for name, c := range map[string]struct {
		f      File
		reason string
	}{
		"an unknown role":               {File{VersionID: v.ID, Role: "scene:", Name: "x.json"}, "gone"},
		"no name":                       {File{VersionID: v.ID, Role: "model", Name: " "}, "gone"},
		"meta that is not JSON":         {File{VersionID: v.ID, Role: "model", Name: "x.glb", Meta: json.RawMessage(`{`)}, "gone"},
		"a role and name taken":         {File{VersionID: v.ID, Role: "model", Name: "hero.glb"}, "gone"},
		"no reason":                     {File{VersionID: v.ID, Role: "model", Name: "x.glb"}, " "},
		"a version that does not exist": {File{VersionID: "no-such-version", Role: "model", Name: "x.glb"}, "gone"},
	} {
		_, err := write(t, s, func(tx *Tx) (File, error) { return tx.AddMissingFile(c.f, c.reason) })
		if !errors.Is(err, ErrInvalid) && !errors.Is(err, ErrNotFound) {
			t.Errorf("a missing file with %s: %v, want it refused", name, err)
		}
	}
	if _, err := write(t, s, func(tx *Tx) (File, error) {
		return tx.AddFile(File{VersionID: v.ID, Role: "image", Name: "front.png"})
	}); !errors.Is(err, ErrInvalid) {
		t.Errorf("AddFile without a hash: %v, want ErrInvalid", err)
	}
	if n := count(t, s, "version_files"); n != 1 {
		t.Fatalf("%d files stored, want the missing one", n)
	}

	glb := testBlob("glb", "model/gltf-binary")
	addBlob(t, s, glb)
	key, err := blobKey(glb.Hash)
	if err != nil {
		t.Fatal(err)
	}
	stored := must(t, s, func(tx *Tx) (File, error) {
		return tx.AddFile(File{VersionID: v.ID, Role: "lod:far", Name: "far.glb", Hash: glb.Hash})
	})
	for _, bad := range []struct {
		query string
		args  []any
	}{
		{"UPDATE version_files SET blob_hash = ?, missing = 'gone' WHERE id = ?", []any{key, missing.ID}},
		{"UPDATE version_files SET missing = 'gone' WHERE id = ?", []any{stored.ID}},
		{"UPDATE version_files SET git_ref = 'HEAD' WHERE id = ?", []any{missing.ID}},
	} {
		err := s.Write(ctx, func(tx *Tx) error { return tx.exec(bad.query, bad.args...) })
		if err == nil || !strings.Contains(err.Error(), "CHECK constraint failed") {
			t.Errorf("%s: %v, want the CHECK to fail", bad.query, err)
		}
	}
	mustExec(t, s, "UPDATE version_files SET purged = ? WHERE id = ?", Now(), missing.ID)
	if got, err := s.Files(ctx, v.ID); err != nil || len(got) != 2 || got[1].ID != missing.ID || got[1].Missing != "not found when it was imported" || got[1].Hash != "" {
		t.Errorf("the files once the missing one is purged = %+v, %v; want it with its reason", got, err)
	}
}

func TestAddBlobAndFiles(t *testing.T) {
	s, v := openWithVersion(t)
	glb := testBlob("glb", "model/gltf-binary")
	png := testBlob("png", "image/png")
	addBlob(t, s, glb)
	addBlob(t, s, png)
	// The same blob again, as another ingest names it, is left as it is.
	addBlob(t, s, files.Blob{Hash: glb.Hash, Size: glb.Size, MIME: "application/octet-stream"})
	if n := count(t, s, "blobs"); n != 2 {
		t.Fatalf("%d blobs, want 2", n)
	}
	if got, err := s.Blob(t.Context(), glb.Hash); err != nil || got != glb {
		t.Errorf("Blob = %+v, %v, want %+v as first recorded", got, err, glb)
	}
	if _, err := s.Blob(t.Context(), testBlob("not recorded", "text/plain").Hash); !errors.Is(err, ErrNotFound) {
		t.Errorf("a blob that is not recorded: %v, want ErrNotFound", err)
	}

	front := must(t, s, func(tx *Tx) (File, error) {
		return tx.AddFile(File{VersionID: v.ID, Role: "render:front", Name: "front.png", Hash: png.Hash, Ord: 1})
	})
	model := must(t, s, func(tx *Tx) (File, error) {
		return tx.AddFile(File{VersionID: v.ID, Role: "model", Name: "hero.glb", Hash: glb.Hash, Meta: json.RawMessage(`{"tris":5000}`)})
	})
	if model.ID == 0 || model.ID == front.ID || model.Size != glb.Size || model.MIME != glb.MIME || string(model.Meta) != `{"tris":5000}` {
		t.Fatalf("AddFile = %+v, want an ID and the blob's size and MIME type", model)
	}
	if string(front.Meta) != "{}" {
		t.Errorf("a file without meta has meta %s, want {}", front.Meta)
	}
	// A file's type is its own name's, whatever the blob was first stored as;
	// a name Spiffa knows no type for keeps the blob's.
	upload := testBlob("<svg/>", "text/xml; charset=utf-8")
	addBlob(t, s, upload)
	svg := must(t, s, func(tx *Tx) (File, error) {
		return tx.AddFile(File{VersionID: v.ID, Role: "reference", Name: "Sketch.SVG", Hash: upload.Hash, Ord: 2})
	})
	raw := must(t, s, func(tx *Tx) (File, error) {
		return tx.AddFile(File{VersionID: v.ID, Role: "attachment", Name: "sketch", Hash: upload.Hash, Ord: 3})
	})
	if svg.MIME != "image/svg+xml" || raw.MIME != upload.MIME {
		t.Errorf("MIME types %q and %q, want image/svg+xml and the blob's %q", svg.MIME, raw.MIME, upload.MIME)
	}

	got, err := s.Files(t.Context(), v.ID)
	if err != nil {
		t.Fatal(err)
	}
	if want := []File{model, front, svg, raw}; !slices.EqualFunc(got, want, sameFile) {
		t.Fatalf("Files = %+v, want %+v", got, want)
	}

	other := mustVersion(t, s, Version{AssetID: v.AssetID})
	if got, err := s.Files(t.Context(), other.ID); err != nil || len(got) != 0 {
		t.Fatalf("the files of a version with none = %+v, %v", got, err)
	}
	if got := eventTypes(t, s); len(got) != 0 {
		t.Fatalf("events %v, want none: publishing records the version", got)
	}
}

func sameFile(a, b File) bool {
	return a.ID == b.ID && a.VersionID == b.VersionID && a.Role == b.Role && a.Name == b.Name && a.Hash == b.Hash &&
		a.Size == b.Size && a.MIME == b.MIME && string(a.Meta) == string(b.Meta) && a.Ord == b.Ord && a.Missing == b.Missing
}

func TestAddFileOfWhatDoesNotExist(t *testing.T) {
	s, v := openWithVersion(t)
	b := testBlob("glb", "model/gltf-binary")
	add := func(name string, f File) {
		t.Helper()
		_, err := write(t, s, func(tx *Tx) (File, error) { return tx.AddFile(f) })
		if !errors.Is(err, ErrNotFound) || errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v, want an ErrNotFound only", name, err)
		}
	}
	add("a blob that was never added", File{VersionID: v.ID, Role: "model", Name: "hero.glb", Hash: b.Hash})
	addBlob(t, s, b)
	add("a version that does not exist", File{VersionID: "no-such-version", Role: "model", Name: "hero.glb", Hash: b.Hash})
	if n := count(t, s, "version_files"); n != 0 {
		t.Fatalf("%d files stored, want 0", n)
	}
}
