package service_test

import (
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/derive"
	"github.com/spiffa/spiffa/internal/derive/derivetest"
	"github.com/spiffa/spiffa/internal/files"
	"github.com/spiffa/spiffa/internal/livetest"
	"github.com/spiffa/spiffa/internal/lod"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
)

// deriving is a service whose queue makes derived files with the tools of
// this checkout (make derive), as a server does.
type deriving struct {
	svc   *service.Service
	st    *store.Store
	fs    *files.Files
	cfg   config.Config
	home  string
	queue *derive.Queue
}

// refuseLive ends the test when cfg's home or ports are the live install's
// (livetest.Refuse).
func refuseLive(t testing.TB, cfg config.Config) {
	t.Helper()
	if err := livetest.Refuse(cfg.Home, cfg.Port, cfg.Remote.ListenPort()); err != nil {
		t.Fatal(err)
	}
}

// newDeriving is a service in a new home whose queue gives a model over
// viewCopyMin bytes a light copy (SPIFFA_VIEWCOPY_MIN); the queue runs once
// run is called. Agents may publish files from the temporary folders,
// the fixtures' included. Its queue works every lane but browser, whose
// pictures are pages of the local listener, which it has not: its ports are
// ones no server holds, never the live install's (refuseLive; a test that
// draws pictures serves one, servePictures, or fakes them, drawsFakes).
func newDeriving(t testing.TB, viewCopyMin string) *deriving {
	t.Helper()
	home := t.TempDir()
	t.Setenv("SPIFFA_HOME", home)
	t.Setenv("SPIFFA_CACHE", derivetest.Cache())
	t.Setenv("SPIFFA_DERIVE", derivetest.Dir())
	t.Setenv("SPIFFA_VIEWCOPY_MIN", viewCopyMin)
	t.Setenv("SPIFFA_DERIVE_LANES", "gltf,image,gzip")
	t.Setenv("SPIFFA_PORT", "1")
	t.Setenv("SPIFFA_REMOTE", "quick-tunnel")
	t.Setenv("SPIFFA_REMOTE_LISTEN", "127.0.0.1:2")
	cfg, err := config.Load("test")
	if err != nil {
		t.Fatal(err)
	}
	// agents publish from the temporary folder, which holds the home: Load
	// leaves such a SPIFFA_ROOTS out, and the service still spares the home
	cfg.Roots = []string{os.TempDir()}
	refuseLive(t, cfg)
	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	fs, err := files.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	d := &deriving{st: st, fs: fs, cfg: cfg, home: home}
	d.upgrade(nil)
	return d
}

// upgrade is the service and queue of a release whose recipes are
// derive.Recipes as change leaves them, such as one that bumps a rev, on
// d's home.
func (d *deriving) upgrade(change func(r *derive.Recipe)) {
	recipes := derive.Recipes(d.cfg)
	if change != nil {
		for i := range recipes {
			change(&recipes[i])
		}
	}
	d.svc = service.New(d.cfg, d.st, d.fs)
	d.queue = derive.New(d.st, d.fs, derive.ToolsFor(d.cfg), recipes...)
	d.svc.UseDerive(d.queue)
}

// run works the queue until the test ends, before the store closes, or
// until stop is called.
func (d *deriving) run(t *testing.T) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func(q *derive.Queue) {
		defer close(done)
		q.Run(ctx)
	}(d.queue)
	stop = func() {
		cancel()
		<-done
	}
	t.Cleanup(stop)
	return stop
}

// fixture is the path of a fixtures.mjs file.
func fixture(t *testing.T, name string) string {
	return filepath.Join(derivetest.Fixtures(t), name)
}

// publishModel publishes a version of the model asset slug with files.
func (d *deriving) publishModel(t *testing.T, slug string, draft bool, files ...service.FileInput) api.VersionDetail {
	t.Helper()
	return publish(t, d.svc, agent, slug, service.PublishInput{Kind: "model", Files: files, Draft: draft})
}

// derived lists a blob's files of a recipe.
func (d *deriving) derived(t *testing.T, hash, recipe string) []api.Derivative {
	t.Helper()
	list, err := d.svc.Derived(t.Context(), hash, recipe)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// version is version n of slug as GetVersion answers it.
func (d *deriving) version(t *testing.T, slug string, n int) api.VersionDetail {
	t.Helper()
	v, err := d.svc.GetVersion(t.Context(), "", slug, n)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// eventually waits up to 60 seconds, for tools on a busy machine, for ok.
func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for until := time.Now().Add(time.Minute); !ok(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(until) {
			t.Fatalf("waited a minute for %s", what)
		}
	}
}

func TestStatsDeltaAgainstPreviousVersion(t *testing.T) {
	d := newDeriving(t, "20971520")
	d.run(t)
	d.publishModel(t, "hero", false, service.FileInput{Path: fixture(t, "parts-v1.glb"), Role: "model"})
	d.publishModel(t, "hero", false, service.FileInput{Path: fixture(t, "parts-v2.glb"), Role: "model"})
	stats := func(n int) api.VersionStats {
		t.Helper()
		var got api.VersionStats
		eventually(t, fmt.Sprintf("the stats of v%d and of the one before", n), func() bool {
			var err error
			if got, err = d.svc.Stats(t.Context(), "", "hero", n, "model"); err != nil {
				t.Fatal(err)
			}
			return got.State == "done" && (got.Previous == 0 || got.Delta != nil)
		})
		return got
	}

	got := stats(2)
	var s service.ModelStats
	if err := json.Unmarshal(got.Stats, &s); err != nil || len(s.Meshes) != 6 || s.Totals["triangles"] != 72 {
		t.Fatalf("v2's stats = %s (%v), want the figure's 6 meshes", got.Stats, err)
	}
	if got.Previous != 1 || got.Error != "" {
		t.Errorf("v2's stats = %+v, want them since v1", got)
	}
	want := api.StatsDelta{Totals: map[string]int64{"vertices": 0, "triangles": 0, "primitives": 0, "meshes": 0, "materials": 0, "textures": 0,
		"gpuBytes": 0, "textureBytes": 0}, Changed: []string{"figure/hand_L"}, Added: []string{}, Removed: []string{}, TexturesChanged: []string{}}
	if !reflect.DeepEqual(*got.Delta, want) {
		t.Errorf("v2's change since v1 = %+v, want %+v", *got.Delta, want)
	}
	if first := stats(1); first.Previous != 0 || first.Delta != nil {
		t.Errorf("v1's stats = %+v, want no previous version", first)
	}

	// a draft, a withdrawn version and one whose model is missing are no
	// versions to compare with: v6 compares with v2
	box := d.publishModel(t, "hero", true, service.FileInput{Path: fixture(t, "box.glb"), Role: "model"}).Files[0]
	err := d.st.Write(t.Context(), func(tx *store.Tx) error {
		a, err := tx.AssetBySlug("", "hero")
		if err != nil {
			return err
		}
		withdrawn, err := tx.AddVersion(store.Version{AssetID: a.ID, Withdrawn: store.Now()})
		if err != nil {
			return err
		}
		if _, err := tx.AddFile(store.File{VersionID: withdrawn.ID, Role: "model", Name: "box.glb", Hash: box.Hash}); err != nil {
			return err
		}
		lost, err := tx.AddVersion(store.Version{AssetID: a.ID})
		if err != nil {
			return err
		}
		_, err = tx.AddMissingFile(store.File{VersionID: lost.ID, Role: "model", Name: "box.glb"}, "not found when it was imported")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	d.publishModel(t, "hero", false, service.FileInput{Path: fixture(t, "parts-v1.glb"), Role: "model"})
	if got := stats(6); got.Previous != 2 || !slices.Equal(got.Delta.Changed, []string{"figure/hand_L"}) {
		t.Errorf("v6's stats = %+v, want them since v2, with hand_L back", got)
	}
	if _, err := d.svc.Stats(t.Context(), "", "hero", 5, "model"); err == nil || !strings.Contains(err.Error(), "v5 of hero has no .glb file in role model") {
		t.Errorf("the stats of v5, whose model is missing: %v", err)
	}

	if _, err := d.svc.Stats(t.Context(), "", "hero", 1, "lod:far"); err == nil || !strings.Contains(err.Error(), "v1 of hero has no .glb file in role lod:far") {
		t.Errorf("the stats of a role v1 has no model in: %v", err)
	}
}

func TestPublishQueuesStatsAndViewCopy(t *testing.T) {
	d := newDeriving(t, "1024")
	png := writeFile(t, t.TempDir(), "front.png", "\x89PNG\r\n\x1a\nfront")
	v := d.publishModel(t, "hero", false, service.FileInput{Path: fixture(t, "textured.glb"), Role: "model"}, service.FileInput{Path: png, Role: "render:front"})
	model := v.Files[0]
	for _, recipe := range []string{"model-stats", "model-viewcopy"} {
		if got := d.derived(t, model.Hash, recipe); len(got) != 1 || got[0].State != "queued" {
			t.Errorf("%s after the publish = %+v, want one queued", recipe, got)
		}
	}
	if model.View == nil || model.View.State != "queued" || v.Files[1].View != nil {
		t.Errorf("the published files' views = %+v and %+v, want the model's copy queued and none for the picture", model.View, v.Files[1].View)
	}

	d.run(t)
	var view *api.FileView
	eventually(t, "the light copy", func() bool {
		view = d.version(t, "hero", 1).Files[0].View
		return view != nil && view.State != "queued" && view.State != "running"
	})
	if view.State != "done" || len(view.Hash) != 64 || view.Size == 0 || view.Size >= model.Size || view.Error != "" {
		t.Errorf("the model's view = %+v, want a done copy smaller than the original's %d bytes", view, model.Size)
	}
	eventually(t, "the stats", func() bool { return d.derived(t, model.Hash, "model-stats")[0].State == "done" })
	// handing out the copy notes its use, which keeps it from the sweep
	if rows, err := d.st.DerivativesOf(t.Context(), model.Hash, "model-viewcopy"); err != nil || rows[0].LastUsed == "" {
		t.Errorf("the copy's row after GetVersion = %+v, %v, want its use noted", rows, err)
	}
}

// A view copy whose row is gone, as the sweep drops copies unused for 30
// days, is asked for again when the version is read.
func TestDroppedViewCopyRequestedAgain(t *testing.T) {
	d := newDeriving(t, "1024")
	model := d.publishModel(t, "hero", false, service.FileInput{Path: fixture(t, "textured.glb"), Role: "model"}).Files[0]
	db, err := sql.Open("sqlite", "file:"+filepath.Join(d.home, "spiffa.db")+"?_pragma=busy_timeout(10000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(t.Context(), "DELETE FROM derivatives WHERE recipe = 'model-viewcopy'"); err != nil {
		t.Fatal(err)
	}
	if got := d.derived(t, model.Hash, "model-viewcopy"); len(got) != 0 {
		t.Fatalf("the copies after the drop = %+v", got)
	}
	if view := d.version(t, "hero", 1).Files[0].View; view == nil || view.State != "queued" {
		t.Errorf("the view of a dropped copy = %+v, want queued", view)
	}
	if got := d.derived(t, model.Hash, "model-viewcopy"); len(got) != 1 || got[0].State != "queued" {
		t.Errorf("the copies once the version was read = %+v, want one queued", got)
	}
}

// A draft is a test build: its picture gets no thumbnail until it is
// promoted.
func TestDraftGetsNoThumbnailUntilPromoted(t *testing.T) {
	d := newDeriving(t, "20971520")
	png := writeFile(t, t.TempDir(), "front.png", "\x89PNG\r\n\x1a\nfront")
	v := publish(t, d.svc, agent, "poster", service.PublishInput{Kind: "image", Draft: true, Files: []service.FileInput{{Path: png, Role: "image"}}})
	hash := v.Files[0].Hash
	if got := d.derived(t, hash, "image-thumb"); len(got) != 0 {
		t.Fatalf("the draft's thumbnails = %+v, want none", got)
	}
	if _, err := d.svc.Promote(t.Context(), owner, "", "poster", v.Number); err != nil {
		t.Fatal(err)
	}
	if got := d.derived(t, hash, "image-thumb"); len(got) != 1 || got[0].State != "queued" {
		t.Errorf("the thumbnails once promoted = %+v, want one queued", got)
	}
}

// A missing file has no bytes to derive anything from: a version with one
// queues the derived files of the others only.
func TestMissingFilesQueueNothing(t *testing.T) {
	d := newDeriving(t, "1024")
	png := writeFile(t, t.TempDir(), "front.png", "\x89PNG\r\n\x1a\nfront")
	front := publish(t, d.svc, agent, "poster", service.PublishInput{Kind: "image", Draft: true, Files: []service.FileInput{{Path: png, Role: "image"}}}).Files[0]
	var v store.Version
	err := d.st.Write(t.Context(), func(tx *store.Tx) error {
		a, err := tx.AssetBySlug("", "poster")
		if err != nil {
			return err
		}
		if v, err = tx.AddVersion(store.Version{AssetID: a.ID}); err != nil {
			return err
		}
		for i, f := range []store.File{{Role: "model", Name: "poster.glb"}, {Role: "render:front", Name: "front.png"}, {Role: "text", Name: "notes.json"}} {
			f.VersionID, f.Ord = v.ID, i
			if _, err := tx.AddMissingFile(f, "not found when it was imported"); err != nil {
				return err
			}
		}
		_, err = tx.AddFile(store.File{VersionID: v.ID, Role: "image", Name: "front.png", Hash: front.Hash, Ord: 3})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.queue.QueueVersion(t.Context(), v.ID); err != nil {
		t.Fatalf("queueing a version with missing files: %v", err)
	}
	if got := d.derived(t, front.Hash, "image-thumb"); len(got) != 1 || got[0].State != "queued" {
		t.Errorf("the stored picture's thumbnails = %+v, want one queued", got)
	}
}

// JSON, JS and CSS go gzip-compressed to a client that takes gzip and asks
// for no range; a GLB never, so its Range and ETag stay exact. Every answer
// of a file that has a twin varies by Accept-Encoding, the plain ones and
// those before the twin is made included, so a cache never gives one
// client's answer to another.
func TestGzipTwinForTextOnly(t *testing.T) {
	d := newDeriving(t, "20971520")
	dir := t.TempDir()
	scene := strings.Repeat(`{"tree": "kuusi", "at": [1, 2, 3]}`, 200)
	css := strings.Repeat("body { color: ochre; }\n", 200)
	v := d.publishModel(t, "hero", false, service.FileInput{Path: fixture(t, "box.glb"), Role: "model"},
		service.FileInput{Path: writeFile(t, dir, "scene.json", scene), Role: "scene"}, service.FileInput{Path: writeFile(t, dir, "look.css", css), Role: "text"})
	glb, jsonFile, cssFile := v.Files[0], v.Files[1], v.Files[2]
	serve := func(f api.File, header http.Header) *http.Response {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "/api/blobs/"+f.Hash+"?name="+f.Name, nil)
		r.Header = header
		w := httptest.NewRecorder()
		if err := d.svc.ServeBlob(w, r, f.Hash, f.Name); err != nil {
			t.Fatal(err)
		}
		return w.Result()
	}
	takesGzip := http.Header{"Accept-Encoding": {"gzip, deflate, br"}}
	if early := serve(jsonFile, takesGzip); early.Header.Get("Content-Encoding") != "" || early.Header.Get("Vary") != "Accept-Encoding" {
		t.Errorf("the JSON before its twin is made: %v, want it plain, varying by Accept-Encoding", early.Header)
	}

	d.run(t)
	for _, f := range []api.File{jsonFile, cssFile} {
		eventually(t, "the gzip twin of "+f.Name, func() bool {
			got := d.derived(t, f.Hash, "gzip")
			return len(got) == 1 && got[0].State == "done"
		})
	}
	if got := d.derived(t, glb.Hash, "gzip"); len(got) != 0 {
		t.Errorf("the GLB's gzip twins = %+v, want none", got)
	}

	for _, c := range []struct {
		file      api.File
		body, typ string
	}{{jsonFile, scene, "application/json"}, {cssFile, css, "text/css"}} {
		res := serve(c.file, takesGzip)
		if res.StatusCode != http.StatusOK || res.Header.Get("Content-Encoding") != "gzip" || res.Header.Get("ETag") != `"`+c.file.Hash+`.gz"` ||
			res.Header.Get("Vary") != "Accept-Encoding" || res.Header.Get("Content-Type") != c.typ {
			t.Errorf("%s to a client that takes gzip: %d %v", c.file.Name, res.StatusCode, res.Header)
		}
		if got := gunzip(t, res.Body); got != c.body {
			t.Errorf("%s's twin holds %.40q…", c.file.Name, got)
		}
		if plain := serve(c.file, http.Header{}); plain.Header.Get("Content-Encoding") != "" || plain.Header.Get("ETag") != `"`+c.file.Hash+`"` ||
			plain.Header.Get("Vary") != "Accept-Encoding" {
			t.Errorf("%s to a client without gzip: %v, want it plain, varying by Accept-Encoding", c.file.Name, plain.Header)
		}
	}
	ranged := serve(jsonFile, http.Header{"Accept-Encoding": {"gzip"}, "Range": {"bytes=0-9"}})
	if body, _ := io.ReadAll(ranged.Body); ranged.StatusCode != http.StatusPartialContent || ranged.Header.Get("Content-Encoding") != "" || string(body) != scene[:10] ||
		ranged.Header.Get("Vary") != "Accept-Encoding" {
		t.Errorf("a range of the JSON: %d %v %q, want its plain bytes 0-9, varying by Accept-Encoding", ranged.StatusCode, ranged.Header, body)
	}
	if res := serve(glb, takesGzip); res.Header.Get("Content-Encoding") != "" || res.Header.Get("ETag") != `"`+glb.Hash+`"` || res.Header.Get("Vary") != "" {
		t.Errorf("the GLB to a client that takes gzip: %v, want it as it is, varying by nothing", res.Header)
	}
	// serving a twin notes its use
	if rows, err := d.st.DerivativesOf(t.Context(), jsonFile.Hash, "gzip"); err != nil || rows[0].LastUsed == "" {
		t.Errorf("the JSON's twin after serving it = %+v, %v, want its use noted", rows, err)
	}
}

// gunzip is what r's gzip holds.
func gunzip(t *testing.T, r io.Reader) string {
	t.Helper()
	z, err := gzip.NewReader(r)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// levelStats are the stats of level key of version n of bodies once they
// are made, and the change since the version before once it is known.
func (d *deriving) levelStats(t *testing.T, n int, key string) (api.VersionStats, service.ModelStats) {
	t.Helper()
	return d.levelStatsOf(t, "bodies", n, key)
}

// levelStatsOf are the stats of level key of v<n> of slug, once done.
func (d *deriving) levelStatsOf(t *testing.T, slug string, n int, key string) (api.VersionStats, service.ModelStats) {
	t.Helper()
	var got api.VersionStats
	eventually(t, fmt.Sprintf("the stats of %s of v%d of %s", key, n, slug), func() bool {
		var err error
		if got, err = d.svc.LevelStats(t.Context(), "", slug, n, key); err != nil {
			t.Fatal(err)
		}
		return got.State == "done" && (got.Previous == 0 || got.Delta != nil || got.PreviousMissing)
	})
	var s service.ModelStats
	if err := json.Unmarshal(got.Stats, &s); err != nil {
		t.Fatal(err)
	}
	return got, s
}

// A level's stats are those of the meshes it shows: Model body and the
// wheels, Far body_far and the wheels, each 12 triangles.
func TestLevelStatsBodies(t *testing.T) {
	d := newDeriving(t, "20971520")
	d.run(t)
	d.publishModel(t, "bodies", false, service.FileInput{Path: fixture(t, "bodies.glb"), Role: "model"})

	model, s := d.levelStats(t, 1, "model")
	if model.Level != "model" || model.Previous != 0 || model.Delta != nil || model.PreviousMissing {
		t.Errorf("Model's stats = %+v, want level model and no version before", model)
	}
	if s.Totals["triangles"] != 60 || s.Totals["meshes"] != 5 || s.Totals["materials"] != 2 || s.Totals["textures"] != 0 {
		t.Errorf("Model's totals = %v, want 60 triangles, 5 meshes, 2 materials", s.Totals)
	}
	var nodes []string
	for _, m := range s.Meshes {
		nodes = append(nodes, m.Node)
	}
	if !slices.Equal(nodes, []string{"body", "wheel_a", "wheel_b", "wheel_c", "wheel_d"}) {
		t.Errorf("Model's meshes = %v, want body and the wheels", nodes)
	}
	var geometry int64
	for _, m := range s.Meshes {
		geometry += m.GPUBytes
	}
	if geometry == 0 || s.Totals["gpuBytes"] != geometry {
		t.Errorf("Model's gpuBytes = %d, want its meshes' %d", s.Totals["gpuBytes"], geometry)
	}

	_, far := d.levelStats(t, 1, "lod:far")
	if far.Totals["triangles"] != 60 || far.Totals["materials"] != 2 {
		t.Errorf("Far's totals = %v, want 60 triangles and 2 materials", far.Totals)
	}
	if bodyFar, body := far.Meshes[0], s.Meshes[0]; bodyFar.Node != "body_far" || slices.Equal(bodyFar.Materials, body.Materials) {
		t.Errorf("Far's first mesh = %+v, want body_far with another material than body's %v", bodyFar, body.Materials)
	}

	if _, err := d.svc.LevelStats(t.Context(), "", "bodies", 1, "lod:mid"); err == nil || err.Error() != "v1 of bodies has no level lod:mid" {
		t.Errorf("the stats of a level v1 has not: %v", err)
	}
}

// A mesh that several shown nodes use is drawn once per node but held
// once: a level counts its triangles per node, and its geometry and
// itself once, as the whole file's stats do.
func TestLevelStatsInstancedMesh(t *testing.T) {
	d := newDeriving(t, "20971520")
	d.run(t)
	d.publishModel(t, "instanced", false, service.FileInput{Path: fixture(t, "instanced.glb"), Role: "model"})

	var whole service.ModelStats
	eventually(t, "the stats of instanced", func() bool {
		stats, err := d.svc.Stats(t.Context(), "", "instanced", 1, "model")
		if err != nil {
			t.Fatal(err)
		}
		if stats.State != "done" {
			return false
		}
		if err := json.Unmarshal(stats.Stats, &whole); err != nil {
			t.Fatal(err)
		}
		return true
	})
	geometry := map[string]int64{}
	for _, m := range whole.Meshes {
		geometry[m.Node] = m.GPUBytes
	}
	if whole.Totals["meshes"] != 3 || geometry["wheel_a"] == 0 || geometry["wheel_a"] != geometry["wheel_d"] {
		t.Fatalf("the whole file's stats = %v %v, want 3 meshes, the wheels' alike", whole.Totals, geometry)
	}

	_, model := d.levelStatsOf(t, "instanced", 1, "model")
	if model.Totals["triangles"] != 60 || model.Totals["meshes"] != 2 {
		t.Errorf("Model's totals = %v, want 60 triangles and 2 meshes (body and wheel)", model.Totals)
	}
	if want := whole.Totals["gpuBytes"] - geometry["body_far"]; model.Totals["gpuBytes"] != want {
		t.Errorf("Model's gpuBytes = %d, want the whole file's %d less body_far's %d: %d",
			model.Totals["gpuBytes"], whole.Totals["gpuBytes"], geometry["body_far"], want)
	}
	_, far := d.levelStatsOf(t, "instanced", 1, "lod:far")
	if want := whole.Totals["gpuBytes"] - geometry["body"]; far.Totals["meshes"] != 2 || far.Totals["gpuBytes"] != want {
		t.Errorf("Far's totals = %v, want 2 meshes and gpuBytes %d", far.Totals, want)
	}
}

// A level's change is since the version before at the same level.
func TestLevelStatsDelta(t *testing.T) {
	d := newDeriving(t, "20971520")
	d.run(t)
	d.publishModel(t, "bodies", false, service.FileInput{Path: fixture(t, "bodies.glb"), Role: "model"})
	d.publishModel(t, "bodies", false, service.FileInput{Path: fixture(t, "bodies-v2.glb"), Role: "model"})

	far, s := d.levelStats(t, 2, "lod:far")
	if s.Totals["triangles"] != 62 || far.Previous != 1 || far.Delta.Totals["triangles"] != 2 ||
		!slices.Equal(far.Delta.Changed, []string{"body_far"}) {
		t.Errorf("Far of v2 = %+v (%v), want 62 triangles, 2 more than v1's Far, body_far changed", far, s.Totals)
	}
	model, _ := d.levelStats(t, 2, "model")
	if model.Previous != 1 || model.Delta.Totals["triangles"] != 0 || len(model.Delta.Changed) != 0 {
		t.Errorf("Model of v2 = %+v, want no change since v1", model)
	}
}

// A level the version before has not has no change: PreviousMissing names
// that version.
func TestLevelStatsNoPrevious(t *testing.T) {
	d := newDeriving(t, "20971520")
	d.run(t)
	d.publishModel(t, "bodies", false, service.FileInput{Path: fixture(t, "bodies.glb"), Role: "model"})
	publish(t, d.svc, agent, "bodies", service.PublishInput{LOD: []lod.Level{{Key: "model", File: "model"}},
		Files: []service.FileInput{{Path: fixture(t, "bodies.glb"), Role: "model"}}})
	d.publishModel(t, "bodies", false, service.FileInput{Path: fixture(t, "bodies-v2.glb"), Role: "model"})

	far, _ := d.levelStats(t, 3, "lod:far")
	if !far.PreviousMissing || far.Previous != 2 || far.Delta != nil {
		t.Errorf("Far of v3 = %+v, want no change, v2 having no Far", far)
	}
	if model, s := d.levelStats(t, 2, "model"); model.PreviousMissing || model.Previous != 1 || s.Totals["triangles"] != 72 {
		t.Errorf("Model of v2, the whole file = %+v (%v), want 72 triangles since v1", model, s.Totals)
	}
}

// Stats rev 2 adds to each mesh, and keeps the rule of its hash: the
// hashes rev 1 gave stay.
func TestStatsRev2KeepsMeshHashes(t *testing.T) {
	d := newDeriving(t, "20971520")
	d.run(t)
	d.publishModel(t, "box", false, service.FileInput{Path: fixture(t, "box.glb"), Role: "model"})
	d.publishModel(t, "hero", false, service.FileInput{Path: fixture(t, "parts-v1.glb"), Role: "model"})
	want := map[string]string{
		"box":           "40aa843d3de50579060e131019a050d4ccd5e39c550a1f17cef16d596dd17ee1",
		"figure/body":   "c904ce50f417e21035ab7f100d8d2df0e672598eb5cdca8bf2409e7dfebdc3ed",
		"figure/head":   "c15415c51dd6fbcb5eeb91c56534891c4fddfc561ad819ccb75005f01dbdfde2",
		"figure/hand_L": "b25e0574d3fdef99c3f3cee3d4ec3e57c7ba9104573f8f06a4efd124162374ef",
		"figure/hand_R": "b2a050e87da28f87bc9dd6d4f4b61c2f7601ea4b3dc3e0541f5cfb763bb6dfba",
		"figure/shoe_L": "e393d24964a8478ccab55a99ea25e35711261583fc95574a2bc941a8f0552b35",
		"figure/shoe_R": "9ad3c65ddfe0183bbba3488e2f8ea81dd1c0c4dd822fe9c45fc751d99d449f57",
	}
	got := map[string]string{}
	for _, slug := range []string{"box", "hero"} {
		var stats api.VersionStats
		eventually(t, "the stats of "+slug, func() bool {
			var err error
			if stats, err = d.svc.Stats(t.Context(), "", slug, 1, "model"); err != nil {
				t.Fatal(err)
			}
			return stats.State == "done"
		})
		var s service.ModelStats
		if err := json.Unmarshal(stats.Stats, &s); err != nil {
			t.Fatal(err)
		}
		for _, m := range s.Meshes {
			got[m.Node] = m.Hash
			if len(m.Materials) == 0 || m.GPUBytes == 0 {
				t.Errorf("%s's mesh %s = %+v, want its materials and GPU bytes", slug, m.Node, m)
			}
		}
		if len(s.MaterialTextures) != int(s.Totals["materials"]) {
			t.Errorf("%s's materialTextures = %v, want one list per material", slug, s.MaterialTextures)
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the mesh hashes = %v, want rev 1's %v", got, want)
	}
}

// A level's totals count each texture its meshes' materials use once.
func TestLevelTotals(t *testing.T) {
	st := service.ModelStats{
		Meshes: []service.MeshStats{
			{Node: "a", Mesh: 0, Primitives: 1, Vertices: 4, Triangles: 2, Materials: []int{0}, GPUBytes: 100, Accessors: []int{0}},
			{Node: "b", Mesh: 1, Primitives: 2, Vertices: 8, Triangles: 4, Materials: []int{0, 1}, GPUBytes: 200, Accessors: []int{1}},
			{Node: "c", Mesh: 2, Primitives: 1, Vertices: 3, Triangles: 1, Materials: []int{2}, GPUBytes: 50, Accessors: []int{2}},
		},
		AccessorBytes:    []int64{100, 200, 50},
		Textures:         []service.TextureStats{{Name: "x", GPUBytes: 1000}, {Name: "y", GPUBytes: 2000}, {Name: "z", GPUBytes: 4000}},
		MaterialTextures: [][]int{{0}, {0, 1}, {2}},
	}
	want := map[string]int64{"triangles": 6, "vertices": 12, "primitives": 3, "meshes": 2, "materials": 2, "textures": 2, "gpuBytes": 3300}
	if got := service.LevelTotals(st, []string{"a", "b"}); !reflect.DeepEqual(got, want) {
		t.Errorf("LevelTotals of a and b = %v, want %v", got, want)
	}
}

// A level's totals hold a mesh that several shown nodes use, and an
// accessor that several meshes share, once; triangles count per node.
func TestLevelTotalsInstanced(t *testing.T) {
	st := service.ModelStats{
		Meshes: []service.MeshStats{
			{Node: "a", Mesh: 0, Primitives: 1, Vertices: 4, Triangles: 2, Materials: []int{0}, GPUBytes: 30, Accessors: []int{0, 1}},
			{Node: "b", Mesh: 0, Primitives: 1, Vertices: 4, Triangles: 2, Materials: []int{0}, GPUBytes: 30, Accessors: []int{0, 1}},
			{Node: "c", Mesh: 1, Primitives: 1, Vertices: 4, Triangles: 2, Materials: []int{0}, GPUBytes: 120, Accessors: []int{0, 2}},
		},
		AccessorBytes:    []int64{10, 20, 100},
		Textures:         []service.TextureStats{},
		MaterialTextures: [][]int{{}},
	}
	want := map[string]int64{"triangles": 6, "vertices": 12, "primitives": 3, "meshes": 2, "materials": 1, "textures": 0, "gpuBytes": 130}
	if got := service.LevelTotals(st, []string{"a", "b", "c"}); !reflect.DeepEqual(got, want) {
		t.Errorf("LevelTotals of a, b and c = %v, want %v", got, want)
	}
}
