package service_test

import (
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/derive"
	"github.com/spiffa/spiffa/internal/files"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
)

// rows are a blob's derived files of a recipe as the store keeps them, with
// their priorities.
func (d *deriving) rows(t *testing.T, hash, recipe string) []store.Derivative {
	t.Helper()
	list, err := d.st.DerivativesOf(t.Context(), hash, recipe)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// A picture that needs zoom tiles (long side over 2048 px, or over 4 MB)
// gets them and a thumbnail of its own at priority 5 as its version is
// queued, whatever its role among image, variant:*, texture:*, render:* and
// reference, its place in the version, or the version a draft; a small
// picture and a model get none, and a small picture's version keeps its
// one thumbnail (none for a draft).
func TestTilesQueuedForLargePicturesOnly(t *testing.T) {
	type file struct{ fixture, role string }
	for _, c := range []struct {
		name  string
		kind  string
		draft bool
		files []file
		tiled string // the fixture that gets tiles, "" for none
	}{
		{"an image", "image", false, []file{{"big.png", "image"}}, "big.png"},
		{"a texture of a model", "model", false, []file{{"box.glb", "model"}, {"big.png", "texture:base"}}, "big.png"},
		{"a reference", "image", false, []file{{"small.png", "image"}, {"big.png", "reference"}}, "big.png"},
		{"the second picture", "image", false, []file{{"small.png", "image"}, {"big.png", "image"}}, "big.png"},
		{"a draft's image", "image", true, []file{{"big.png", "image"}}, "big.png"},
		{"a small image", "image", false, []file{{"small.png", "image"}}, ""},
		{"a small draft image", "image", true, []file{{"small.png", "image"}}, ""},
		{"a model", "model", false, []file{{"box.glb", "model"}}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := newDeriving(t, "20971520")
			var in []service.FileInput
			for _, f := range c.files {
				in = append(in, service.FileInput{Path: copyFixture(t, f.fixture, ""), Role: f.role})
			}
			v := publish(t, d.svc, agent, "sheet", service.PublishInput{Kind: c.kind, Draft: c.draft, Files: in})
			for _, f := range v.Files {
				tiles, thumbs := d.rows(t, f.Hash, derive.TilesRecipe), d.rows(t, f.Hash, derive.ThumbRecipe)
				switch {
				case f.Name == c.tiled:
					if len(tiles) != 1 || tiles[0].State != "queued" || tiles[0].Lane != "vips" || tiles[0].Priority != 5 {
						t.Errorf("%s (%s): tiles %+v, want one queued on the vips lane at priority 5", f.Name, f.Role, tiles)
					}
					if len(thumbs) != 1 || thumbs[0].Priority != 5 {
						t.Errorf("%s (%s): thumbnails %+v, want one at priority 5", f.Name, f.Role, thumbs)
					}
				case len(tiles) != 0:
					t.Errorf("%s (%s): tiles %+v, want none", f.Name, f.Role, tiles)
				case f.Role == "image" && f.Name == v.Files[0].Name && !c.draft:
					// the version's one thumbnail, at its priority
					if len(thumbs) != 1 || thumbs[0].Priority != 0 {
						t.Errorf("%s: thumbnails %+v, want the version's one", f.Name, thumbs)
					}
				case len(thumbs) != 0:
					t.Errorf("%s (%s): thumbnails %+v, want none", f.Name, f.Role, thumbs)
				}
			}
		})
	}
}

// A picture's zoom tiles, as a read of its version tells them: queued,
// then done with their zip and the picture's thumbnail, and queued again
// once a collection dropped them; a picture stored before Spiffa recorded
// sizes gets its tiles and thumbnail asked for on its first read; a small
// picture has none.
func TestFileTilesState(t *testing.T) {
	d := newDeriving(t, "20971520")
	v := publish(t, d.svc, agent, "sheet", service.PublishInput{Kind: "image", Files: []service.FileInput{
		{Path: copyFixture(t, "big.png", ""), Role: "image"},
		{Path: copyFixture(t, "small.png", ""), Role: "variant:b"},
	}})
	if small := fileNamed(t, v, "small.png"); small.Tiles != nil {
		t.Errorf("small.png's tiles = %+v, want none", small.Tiles)
	}
	big := fileNamed(t, v, "big.png")
	if big.Tiles == nil || *big.Tiles != (api.FileTiles{State: "queued"}) {
		t.Fatalf("big.png's tiles once published = %+v, want queued", big.Tiles)
	}
	tilesOf := func() *api.FileTiles {
		t.Helper()
		return fileNamed(t, d.version(t, "sheet", v.Number), "big.png").Tiles
	}

	d.cfg.DeriveLanes = append(d.cfg.DeriveLanes, "vips")
	d.upgrade(nil)
	stop := d.run(t)
	var got *api.FileTiles
	eventually(t, "big.png's tiles", func() bool {
		got = tilesOf()
		return got != nil && got.State == "done" && got.Thumb != ""
	})
	stop()
	thumbs := d.rows(t, big.Hash, derive.ThumbRecipe)
	if !files.ValidHash(got.Hash) || got.Error != "" || len(thumbs) != 1 || got.Thumb != thumbs[0].Output {
		t.Errorf("big.png's tiles = %+v, want their zip and the thumbnail %+v", got, thumbs)
	}

	// a collection drops tiles nothing used for 30 days: the next read asks
	// for them again
	d.collect(t, 31*24*time.Hour, false)
	if rows := d.rows(t, big.Hash, derive.TilesRecipe); len(rows) != 0 {
		t.Fatalf("the tiles after a collection 31 days on = %+v, want dropped", rows)
	}
	if got := tilesOf(); got == nil || *got != (api.FileTiles{State: "queued"}) {
		t.Errorf("big.png's tiles read after the collection = %+v, want queued", got)
	}
	if rows := d.rows(t, big.Hash, derive.TilesRecipe); len(rows) != 1 || rows[0].State != "queued" {
		t.Errorf("the tiles after that read = %+v, want asked for again", rows)
	}

	// an old row, as the import wrote it: no meta.pixels
	fresh := newDeriving(t, "20971520")
	old := oldVersion(t, fresh.svc, fresh.st, "old-sheet", map[string]string{"image": copyFixture(t, "big.png", "")})
	read := fileNamed(t, fresh.version(t, "old-sheet", old.Number), "big.png")
	if read.Tiles == nil || *read.Tiles != (api.FileTiles{State: "queued"}) {
		t.Errorf("the old row's tiles on its first read = %+v, want queued", read.Tiles)
	}
	if len(fresh.rows(t, read.Hash, derive.TilesRecipe)) != 1 || len(fresh.rows(t, read.Hash, derive.ThumbRecipe)) != 1 {
		t.Error("the old row's first read asked for no tiles or no thumbnail")
	}
}
