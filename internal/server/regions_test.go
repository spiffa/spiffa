package server

import (
	"bytes"
	"image"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/derive"
	"github.com/spiffa/spiffa/internal/files"
	"github.com/spiffa/spiffa/internal/store"
)

// The regions route answers a part of a picture to a paired device; one that
// is not paired gets a 401, as it does for zoom tiles.
func TestRegionRemotely(t *testing.T) {
	s := newTestServer(t)
	fs, err := files.Open(s.cfg.Home)
	if err != nil {
		t.Fatal(err)
	}
	// the test server's queue, not run, with the recipes of a picture
	recipes := slices.DeleteFunc(derive.Recipes(s.cfg), func(r derive.Recipe) bool {
		return r.Name != derive.ThumbRecipe && r.Name != derive.RegionRecipe
	})
	s.srv.svc.UseDerive(derive.New(s.st, fs, derive.Tools{TmpDir: files.TmpDir(s.cfg.Home)}, recipes...))

	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewGray(image.Rect(0, 0, 300, 200))); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "grey.png")
	if err := os.WriteFile(path, picture.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	var v api.VersionDetail
	s.json(http.MethodPost, "/api/assets/sheet/-/versions", map[string]any{"kind": "image",
		"files": []map[string]string{{"path": path, "role": "image"}}}, http.StatusCreated, &v)

	// the cell made already, as the queue leaves it, so the route need not
	// wait for a lane this test does not run
	ask := map[string]any{"role": "image", "name": "grey.png", "px": []int{0, 0, 256, 256}, "format": "raw"}
	cell, err := fs.IngestReader(t.Context(), bytes.NewReader([]byte("SPIFPX1\x00cell")), "region.raw", 64)
	if err != nil {
		t.Fatal(err)
	}
	hash, params, err := store.ParamsHash(derive.Region{Px: [4]int{0, 0, 256, 200}, Format: "raw"})
	if err != nil {
		t.Fatal(err)
	}
	key := store.DerivativeKey{Source: v.Files[0].Hash, Recipe: derive.RegionRecipe, Rev: derive.UprightRev, ParamsHash: hash}
	err = s.st.Write(t.Context(), func(tx *store.Tx) error {
		if _, err := tx.EnqueueDerivative(store.Derivative{DerivativeKey: key, Params: params, Lane: "image", Priority: 100}); err != nil {
			return err
		}
		if _, err := tx.ClaimDerivative("image", store.Now()); err != nil {
			return err
		}
		return tx.FinishDerivative(key, cell, "test")
	})
	if err != nil {
		t.Fatal(err)
	}

	const route = "/api/assets/sheet/-/versions/1/regions"
	paired := s.device("203.0.113.7")
	if msg := paired.errorOf(http.MethodPost, route, ask, http.StatusUnauthorized); msg != notPaired {
		t.Errorf("an unpaired device's region: %q, want %q", msg, notPaired)
	}
	if msg := paired.errorOf(http.MethodGet, "/api/tiles/"+cell.Hash+"/image.dzi", nil, http.StatusUnauthorized); msg != notPaired {
		t.Errorf("an unpaired device's tiles: %q, want %q", msg, notPaired)
	}
	paired.pair("paired")
	var got api.Region
	paired.json(http.MethodPost, route, ask, http.StatusOK, &got)
	if want := (api.Region{State: "done", Hash: cell.Hash, Px: [4]int{0, 0, 256, 200}, Size: [2]int{300, 200}}); got != want {
		t.Errorf("a paired device's region = %+v, want %+v", got, want)
	}
	if e := s.errorOf(http.MethodPost, route, map[string]any{"role": "image", "name": "grey.png", "px": []int{0, 0, 5000, 10}, "format": "raw"},
		http.StatusBadRequest); e == "" {
		t.Error("a region 5000 px wide: no error")
	}
}
