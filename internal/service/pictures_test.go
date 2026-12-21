package service_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io/fs"
	"math"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/derive"
	"github.com/spiffa/spiffa/internal/hub"
	"github.com/spiffa/spiffa/internal/server"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
	"github.com/spiffa/spiffa/web"
)

// servePictures serves d's service as the local listener its browser lane
// draws pictures of: on a port of its own, with the page this checkout
// built (web.Page; make page), and d's queue working every lane. It
// answers the addresses the listener was asked for, as they came. Without
// a page build the test is skipped, unless make check requires one
// (SPIFFA_REQUIRE_BUILD=1). A live install's home or port is refused
// first (refuseLive).
func servePictures(t testing.TB, d *deriving) (asked func() []string) {
	t.Helper()
	refuseLive(t, d.cfg)
	if _, err := fs.Stat(web.Page, "dist/index.html"); err != nil {
		if os.Getenv("SPIFFA_REQUIRE_BUILD") == "1" {
			t.Fatalf("no page build to draw pictures with: %v", err)
		}
		t.Skip("no page build to draw pictures with: run make page")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	d.cfg.Port = ln.Addr().(*net.TCPAddr).Port
	d.cfg.DeriveLanes = nil
	d.upgrade(nil)
	h := hub.New(d.st)
	d.svc.UseHub(h)
	srv, err := server.New(d.cfg, d.svc, h, web.Page)
	if err != nil {
		h.Close()
		t.Fatal(err)
	}
	var mu sync.Mutex
	var got []string
	listener := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got = append(got, r.URL.RequestURI())
		mu.Unlock()
		srv.ServeHTTP(w, r)
	})}
	go func() { _ = listener.Serve(ln) }()
	t.Cleanup(func() {
		listener.Close()
		h.Close()
	})
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(got)
	}
}

// drawsFakes is d's service and queue with the browser lane on, its
// pictures drawn by fakePicture: no browser opens, and no page is asked
// for.
func (d *deriving) drawsFakes() {
	d.cfg.DeriveLanes = nil
	d.upgrade(func(r *derive.Recipe) {
		switch r.Name {
		case derive.ModelThumbRecipe, derive.ModelShotRecipe, derive.SceneMapRecipe, derive.SceneShotRecipe:
			r.Run = fakePicture
		}
	})
}

// fakePicture draws a 2 × 2 PNG whose colour comes from its params, so
// pictures of other params differ.
func fakePicture(_ context.Context, j derive.Job) (derive.Result, error) {
	sum := sha256.Sum256(j.Derivative.Params)
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	for i := range 4 {
		img.Set(i%2, i/2, color.NRGBA{sum[0], sum[1], sum[2], 255})
	}
	path := filepath.Join(j.Dir, "picture.png")
	f, err := os.Create(path)
	if err != nil {
		return derive.Result{}, err
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		return derive.Result{}, err
	}
	return derive.Result{Path: path, Name: "picture.png"}, f.Close()
}

// rowsOf are the derivatives of recipe made from the blob hash, every rev
// and params.
func (d *deriving) rowsOf(t *testing.T, hash, recipe string) []store.Derivative {
	t.Helper()
	rows, err := d.st.DerivativesOf(t.Context(), hash, recipe)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

// thumbOf is the thumbnail the asset list shows of slug.
func (d *deriving) thumbOf(t *testing.T, slug string) string {
	t.Helper()
	list, err := d.svc.ListAssets(t.Context(), service.AssetQuery{})
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range list {
		if a.Slug == slug {
			return a.Thumb
		}
	}
	t.Fatalf("no asset %s in the list", slug)
	return ""
}

// pixelAt is the colour pngFile gives the pixel at (x, y): every pixel of
// a picture up to 4096 × 4096 has its own.
func pixelAt(x, y int) color.NRGBA {
	return color.NRGBA{uint8(x), uint8(y), uint8(x>>8 | y>>8<<4), 255}
}

// sameColor tells whether two colours are the same, whatever their models.
func sameColor(a, b color.Color) bool {
	r1, g1, b1, a1 := a.RGBA()
	r2, g2, b2, a2 := b.RGBA()
	return r1 == r2 && g1 == g2 && b1 == b2 && a1 == a2
}

// pngFile writes a w × h PNG named name into dir, each pixel pixelAt its
// place, and answers its path.
func pngFile(t *testing.T, dir, name string, w, h int) string {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, pixelAt(x, y))
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return writeFile(t, dir, name, buf.String())
}

// greySpread is the standard deviation of a picture's grey levels: 0 for a
// blank one.
func greySpread(img image.Image) float64 {
	var sum, squares, n float64
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			g := float64(color.GrayModel.Convert(img.At(x, y)).(color.Gray).Y)
			sum, squares, n = sum+g, squares+g*g, n+1
		}
	}
	mean := sum / n
	return math.Sqrt(squares/n - mean*mean)
}

// The browser lane draws a model's thumbnail in Spiffa's viewer in plain
// Three.js: the box as a 256 × 256 PNG that is not blank, the same bytes
// when drawn again, from the version's address with profile=three, also
// for a hero whose default profile is another look.
func TestShotCapturesTheViewer(t *testing.T) {
	d := newDeriving(t, "20971520")
	asked := servePictures(t, d)
	look := fold(t, map[string]string{"look.js": "export function render() {}\n"})
	putProfile(t, d.st, store.Profile{ID: "char-look", Form: "folder", Path: look, Entry: "look.js", DefaultFor: []string{"char-*"}})
	if _, err := d.svc.RecordBuild(t.Context(), owner, "", service.RecordBuildInput{Profile: "char-look", Dir: look, Entry: "look.js"}); err != nil {
		t.Fatal(err)
	}
	box := d.publishModel(t, "char-07", false, service.FileInput{Path: fixture(t, "box.glb"), Role: "model"}).Files[0]
	d.run(t)
	var made store.Derivative
	eventually(t, "the box's thumbnail", func() bool {
		rows := d.rowsOf(t, box.Hash, derive.ModelThumbRecipe)
		if len(rows) != 1 {
			return false
		}
		if made = rows[0]; made.State == "failed" {
			t.Fatalf("the box's thumbnail failed: %s", made.Error)
		}
		return made.State == "done"
	})
	if want := `{"copy":false,"n":1,"role":"model","size":"256x256","slug":"char-07"}`; string(made.Params) != want {
		t.Errorf("the thumbnail's params = %s, want %s: the version alone, no profile or build", made.Params, want)
	}
	data, err := os.ReadFile(d.fs.Path(made.Output))
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("the thumbnail is no PNG: %v", err)
	}
	if b := img.Bounds(); b.Dx() != 256 || b.Dy() != 256 || greySpread(img) <= 4 {
		t.Errorf("the thumbnail is %v with grey levels spread %.2f, want 256 × 256 and not blank", b, greySpread(img))
	}

	var recipe derive.Recipe
	for _, r := range derive.Recipes(d.cfg) {
		if r.Name == derive.ModelThumbRecipe {
			recipe = r
		}
	}
	again, err := recipe.Run(t.Context(), derive.Job{Derivative: made, Dir: t.TempDir(), Tools: derive.ToolsFor(d.cfg)})
	if err != nil {
		t.Fatal(err)
	}
	redrawn, err := os.ReadFile(again.Path)
	if err != nil {
		t.Fatal(err)
	}
	if sum := sha256.Sum256(redrawn); hex.EncodeToString(sum[:]) != made.Output {
		t.Errorf("the thumbnail drawn again differs from the first")
	}

	var pages []string
	for _, uri := range asked() {
		if strings.HasPrefix(uri, "/p/-/a/char-07/v/1?") {
			pages = append(pages, uri)
		}
		if strings.HasPrefix(uri, "/api/profiles/char-look/builds/") {
			t.Errorf("the picture's page asked for the hero's default look: %s", uri)
		}
	}
	if len(pages) != 2 {
		t.Fatalf("the pages asked for: %v, want the version's address twice", pages)
	}
	for _, page := range pages {
		for _, want := range []string{"capture=1", "size=256x256", "role=model", "profile=three"} {
			if !strings.Contains(page, want) {
				t.Errorf("the picture's address %s lacks %s", page, want)
			}
		}
	}
}

// A version's thumbnail is queued when it is published, and a draft's when
// it is promoted: of its first render:* or image picture, else of its model,
// keyed by the version alone.
func TestThumbQueuedOnPublishAndPromote(t *testing.T) {
	d := newDeriving(t, "20971520")
	box := d.publishModel(t, "box", false, service.FileInput{Path: fixture(t, "box.glb"), Role: "model"}).Files[0]
	if rows := d.rowsOf(t, box.Hash, derive.ModelThumbRecipe); len(rows) != 1 || rows[0].State != "queued" ||
		string(rows[0].Params) != `{"copy":false,"n":1,"role":"model","size":"256x256","slug":"box"}` {
		t.Errorf("the published model's thumbnails = %+v, want one queued of box v1", rows)
	}

	figure := d.publishModel(t, "figure", true, service.FileInput{Path: fixture(t, "parts-v1.glb"), Role: "model"}).Files[0]
	if rows := d.rowsOf(t, figure.Hash, derive.ModelThumbRecipe); len(rows) != 0 {
		t.Errorf("the draft's thumbnails = %+v, want none", rows)
	}
	if _, err := d.svc.Promote(t.Context(), owner, "", "figure", 1); err != nil {
		t.Fatal(err)
	}
	if rows := d.rowsOf(t, figure.Hash, derive.ModelThumbRecipe); len(rows) != 1 || rows[0].State != "queued" ||
		string(rows[0].Params) != `{"copy":false,"n":1,"role":"model","size":"256x256","slug":"figure"}` {
		t.Errorf("the promoted draft's thumbnails = %+v, want one queued of figure v1", rows)
	}

	front := pngFile(t, t.TempDir(), "front.png", 64, 48)
	prop := publish(t, d.svc, agent, "prop", service.PublishInput{Kind: "model", Files: []service.FileInput{
		{Path: fixture(t, "parts-v2.glb"), Role: "model"}, {Path: front, Role: "render:front"}}})
	if rows := d.rowsOf(t, prop.Files[1].Hash, derive.ThumbRecipe); len(rows) != 1 {
		t.Errorf("the render's thumbnails = %+v, want one", rows)
	}
	if rows := d.rowsOf(t, prop.Files[0].Hash, derive.ModelThumbRecipe); len(rows) != 0 {
		t.Errorf("the model beside a render has thumbnails %+v, want none: the render is the version's picture", rows)
	}
}

// A model with a light copy gets its thumbnail only once the copy is
// made, drawn from the copy, so SwiftShader never loads the original; a
// copy that fails gives none.
func TestBigModelThumbWaitsForViewCopy(t *testing.T) {
	d := newDeriving(t, "100")
	hero := d.publishModel(t, "hero", false, service.FileInput{Path: fixture(t, "parts-v1.glb"), Role: "model"}).Files[0]
	broken := d.publishModel(t, "broken", false, service.FileInput{Path: fixture(t, "corrupt.glb"), Role: "model"}).Files[0]
	if rows := d.rowsOf(t, hero.Hash, derive.ModelThumbRecipe); len(rows) != 0 {
		t.Fatalf("the big model's thumbnails before its copy = %+v, want none", rows)
	}
	d.run(t)
	eventually(t, "the light copies", func() bool {
		return d.derived(t, hero.Hash, derive.ViewCopyRecipe)[0].State == "done" && d.derived(t, broken.Hash, derive.ViewCopyRecipe)[0].State == "failed"
	})
	eventually(t, "the big model's thumbnail", func() bool { return len(d.rowsOf(t, hero.Hash, derive.ModelThumbRecipe)) == 1 })
	if row := d.rowsOf(t, hero.Hash, derive.ModelThumbRecipe)[0]; string(row.Params) != `{"copy":true,"n":1,"role":"model","size":"256x256","slug":"hero"}` {
		t.Errorf("the big model's thumbnail = %s, want one drawn from its copy", row.Params)
	}
	if rows := d.rowsOf(t, broken.Hash, derive.ModelThumbRecipe); len(rows) != 0 {
		t.Errorf("the model whose copy failed has thumbnails %+v, want none", rows)
	}
}

// The asset list shows the newest thumbnail made of the latest version's
// file, also one of an earlier version while the latest's is made, and
// notes its use; an asset without one shows none.
func TestAssetThumbShowsStaleWhileNewQueued(t *testing.T) {
	d := newDeriving(t, "20971520")
	d.drawsFakes()
	stop := d.run(t)
	box := d.publishModel(t, "box", false, service.FileInput{Path: fixture(t, "box.glb"), Role: "model"}).Files[0]
	eventually(t, "v1's thumbnail", func() bool { return d.rowsOf(t, box.Hash, derive.ModelThumbRecipe)[0].State == "done" })
	first := d.rowsOf(t, box.Hash, derive.ModelThumbRecipe)[0]
	if got := d.thumbOf(t, "box"); got != first.Output {
		t.Errorf("box's thumbnail = %q, want v1's, %s", got, first.Output)
	}
	if used, err := d.st.Derivative(t.Context(), first.DerivativeKey); err != nil || used.LastUsed == "" {
		t.Errorf("v1's thumbnail once listed = %+v, %v, want its use noted", used, err)
	}

	stop()
	d.publishModel(t, "box", false, service.FileInput{Path: fixture(t, "box.glb"), Role: "model"})
	if rows := d.rowsOf(t, box.Hash, derive.ModelThumbRecipe); len(rows) != 2 || !slices.ContainsFunc(rows, func(r store.Derivative) bool {
		return r.State == "queued" && strings.Contains(string(r.Params), `"n":2`)
	}) {
		t.Fatalf("box's thumbnails after v2 = %+v, want v2's queued", rows)
	}
	if got := d.thumbOf(t, "box"); got != first.Output {
		t.Errorf("box's thumbnail while v2's is queued = %q, want v1's, %s", got, first.Output)
	}
	publishImage(t, d.svc, "poster", "")
	if got := d.thumbOf(t, "poster"); got != "" {
		t.Errorf("the poster's thumbnail before one is made = %q, want none", got)
	}

	d.run(t)
	var second store.Derivative
	eventually(t, "v2's thumbnail", func() bool {
		rows := d.rowsOf(t, box.Hash, derive.ModelThumbRecipe)
		second = rows[slices.IndexFunc(rows, func(r store.Derivative) bool { return r.DerivativeKey != first.DerivativeKey })]
		return second.State == "done"
	})
	if got := d.thumbOf(t, "box"); got != second.Output || got == first.Output {
		t.Errorf("box's thumbnail once v2's is made = %q, want v2's, %s", got, second.Output)
	}
}

// At start the queue asks, quietly, for what the latest version of every
// asset lacks: its thumbnail and its models' stats, at backfill priority,
// which emits no events; asked again, it adds nothing.
func TestBackfillQueuesQuietly(t *testing.T) {
	d := newDeriving(t, "20971520")
	// published by a service without a queue, so nothing is derived yet
	bare := service.New(d.cfg, d.st, d.fs)
	dir := t.TempDir()
	poster := publish(t, bare, agent, "poster", service.PublishInput{Kind: "image",
		Files: []service.FileInput{{Path: pngFile(t, dir, "poster.png", 64, 48), Role: "image"}}}).Files[0]
	backdrop := publish(t, bare, agent, "backdrop", service.PublishInput{Kind: "image",
		Files: []service.FileInput{{Path: pngFile(t, dir, "backdrop.png", 80, 40), Role: "image"}}}).Files[0]
	box := publish(t, bare, agent, "box", service.PublishInput{Kind: "model",
		Files: []service.FileInput{{Path: fixture(t, "box.glb"), Role: "model"}}}).Files[0]
	publish(t, bare, agent, "sketch", service.PublishInput{Kind: "image", Draft: true,
		Files: []service.FileInput{{Path: pngFile(t, dir, "sketch.png", 32, 32), Role: "image"}}})
	publish(t, bare, agent, "notes", service.PublishInput{Kind: "text",
		Files: []service.FileInput{{Path: writeFile(t, dir, "notes.md", "# Notes\n"), Role: "text"}}})
	publish(t, bare, agent, "scene-yard-t", service.PublishInput{Kind: "scene",
		Files: []service.FileInput{{Path: sceneFile(t, dir, "yard-t.json", 0), Role: "scene:7"}}})

	backfilled := func() map[string][]int {
		t.Helper()
		rows, err := d.st.Read().QueryContext(t.Context(), "SELECT recipe, priority FROM derivatives ORDER BY recipe")
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		got := map[string][]int{}
		for rows.Next() {
			var recipe string
			var priority int
			if err := rows.Scan(&recipe, &priority); err != nil {
				t.Fatal(err)
			}
			got[recipe] = append(got[recipe], priority)
		}
		return got
	}
	if err := d.queue.Backfill(t.Context()); err != nil {
		t.Fatal(err)
	}
	want := map[string][]int{derive.ThumbRecipe: {-10, -10}, derive.ModelThumbRecipe: {-10}, derive.SceneMapRecipe: {-10}, derive.StatsRecipe: {-10}}
	if got := backfilled(); !reflect.DeepEqual(got, want) {
		t.Errorf("backfilled %v, want %v: the poster's, the backdrop's and the box's thumbnails, the scene's map, the box's stats", got, want)
	}
	if rows := d.rowsOf(t, box.Hash, derive.ModelThumbRecipe); len(rows) != 1 || string(rows[0].Params) != `{"copy":false,"n":1,"role":"model","size":"256x256","slug":"box"}` {
		t.Errorf("the box's backfilled thumbnail = %+v", rows)
	}

	d.run(t)
	eventually(t, "the backfilled pictures and stats", func() bool {
		return d.rowsOf(t, poster.Hash, derive.ThumbRecipe)[0].State == "done" && d.rowsOf(t, backdrop.Hash, derive.ThumbRecipe)[0].State == "done" &&
			d.rowsOf(t, box.Hash, derive.StatsRecipe)[0].State == "done"
	})
	if err := d.queue.Backfill(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := backfilled(); !reflect.DeepEqual(got, want) {
		t.Errorf("a second backfill left %v, want %v", got, want)
	}
	if got := d.events(t); len(got) != 0 {
		t.Errorf("derivative events %v, want none from a backfill", got)
	}
}

// importedVersion adds a version to slug as the import wrote one, past
// the service: withdrawn or not, each file of list stored, or missing when
// its Hash is "".
func importedVersion(t *testing.T, st *store.Store, slug string, withdrawn bool, list ...store.File) store.Version {
	t.Helper()
	var v store.Version
	err := st.Write(t.Context(), func(tx *store.Tx) error {
		a, err := tx.AssetBySlug("", slug)
		if err != nil {
			return err
		}
		v = store.Version{AssetID: a.ID}
		if withdrawn {
			v.Withdrawn = store.Now()
		}
		if v, err = tx.AddVersion(v); err != nil {
			return err
		}
		for i, f := range list {
			f.VersionID, f.Ord = v.ID, i
			if f.Hash == "" {
				_, err = tx.AddMissingFile(f, "not found when it was imported")
			} else {
				_, err = tx.AddFile(f)
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// A withdrawn version is no asset's latest, so it queues no thumbnail;
// its other derived files it queues as ever.
func TestWithdrawnVersionQueuesNoThumb(t *testing.T) {
	d := newDeriving(t, "20971520")
	box := d.publishModel(t, "box", false, service.FileInput{Path: fixture(t, "box.glb"), Role: "model"}).Files[0]
	v := importedVersion(t, d.st, "box", true, store.File{Role: "model", Name: "box.glb", Hash: box.Hash})
	if err := d.queue.QueueVersion(t.Context(), v.ID); err != nil {
		t.Fatal(err)
	}
	if rows := d.rowsOf(t, box.Hash, derive.ModelThumbRecipe); len(rows) != 1 || !strings.Contains(string(rows[0].Params), `"n":1`) {
		t.Errorf("the box's thumbnails = %+v, want v1's alone", rows)
	}
	if rows := d.rowsOf(t, box.Hash, derive.StatsRecipe); len(rows) != 1 {
		t.Errorf("the box's stats = %+v, want one", rows)
	}
}

// The asset list's thumbnail and a backfill's are of the latest version
// that counts, and of its first picture whose bytes Spiffa has: a newer
// withdrawn version is never the one shown, and a missing picture is
// passed over for the next.
func TestThumbOfTheLatestThatCountsSkipsMissingFiles(t *testing.T) {
	d := newDeriving(t, "20971520")
	dir := t.TempDir()
	v1 := publish(t, d.svc, agent, "poster", service.PublishInput{Kind: "image", Files: []service.FileInput{
		{Path: pngFile(t, dir, "front.png", 64, 48), Role: "image"}, {Path: pngFile(t, dir, "side.png", 80, 40), Role: "render:side"}}})
	front, side := v1.Files[0], v1.Files[1]
	importedVersion(t, d.st, "poster", false, store.File{Role: "image", Name: "front.png"}, store.File{Role: "render:side", Name: "side.png", Hash: side.Hash})
	importedVersion(t, d.st, "poster", true, store.File{Role: "image", Name: "front.png", Hash: front.Hash})

	if err := d.queue.Backfill(t.Context()); err != nil {
		t.Fatal(err)
	}
	if rows := d.rowsOf(t, side.Hash, derive.ThumbRecipe); len(rows) != 1 || rows[0].Priority != -10 {
		t.Errorf("the side render's thumbnails = %+v, want one a backfill asked for, as v2's picture", rows)
	}
	d.run(t)
	var made store.Derivative
	eventually(t, "the thumbnails", func() bool {
		made = d.rowsOf(t, side.Hash, derive.ThumbRecipe)[0]
		return made.State == "done" && d.rowsOf(t, front.Hash, derive.ThumbRecipe)[0].State == "done"
	})
	if got := d.thumbOf(t, "poster"); got != made.Output {
		t.Errorf("the poster's thumbnail = %q, want v2's side render's, %s", got, made.Output)
	}
}

// preview is the preview of a thread, which must answer.
func (d *deriving) preview(t *testing.T, threadID string) api.Preview {
	t.Helper()
	p, err := d.svc.Preview(t.Context(), threadID)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// A note's preview is the picture the browser that wrote it took, a
// Screenshot before a pin's preview, in the look it was written in: the
// anchor's profile and build, or three for Spiffa's own Three.js. Nothing is
// drawn for it.
func TestPreviewPrefersAttachment(t *testing.T) {
	d := newDeriving(t, "20971520")
	box := d.publishModel(t, "hero", false, service.FileInput{Path: fixture(t, "box.glb"), Role: "model"}).Files[0]
	upload := func(name string) string {
		b, err := d.svc.Upload(t.Context(), owner, strings.NewReader(name+" png"), name+".png")
		if err != nil {
			t.Fatal(err)
		}
		return b.Hash
	}
	pin, marked := upload("pin"), upload("marked")
	note := func(view string, attachments ...service.AttachmentInput) string {
		th, err := d.svc.NewThread(t.Context(), owner, "", "hero", service.NewThreadInput{Body: "the cap",
			Anchor: json.RawMessage(`{"kind": "model", ` + testCamera + `, ` + view + `}`), Attachments: attachments})
		if err != nil {
			t.Fatal(err)
		}
		return th.ID
	}

	inLook := note(testView, service.AttachmentInput{Hash: pin, Role: "preview"})
	if p := d.preview(t, inLook[:8]); p.State != "done" || p.Hash != pin || !jsonEqual(p.Look, json.RawMessage(`{"id": "game", "build": "abc"}`)) {
		t.Errorf("a pin's preview = %+v (look %s), want its picture in the game look, build abc", p, p.Look)
	}
	both := note(`"view": {"role": "model"}`, service.AttachmentInput{Hash: pin, Role: "preview"}, service.AttachmentInput{Hash: marked, Role: "screenshot"})
	if p := d.preview(t, both); p.State != "done" || p.Hash != marked || string(p.Look) != `"three"` {
		t.Errorf("a note with a Screenshot and a preview = %+v (look %s), want the Screenshot, in Three.js", p, p.Look)
	}
	if rows := d.rowsOf(t, box.Hash, derive.ModelShotRecipe); len(rows) != 0 {
		t.Errorf("shots of notes with pictures: %+v, want none", rows)
	}
}

// A note with a camera and no picture, on a file the version has, gets a
// shot from its camera drawn in plain Three.js, asked for on its first look
// and noted as used on each; a note without a camera, or on a file the
// version lacks, has none.
func TestPreviewQueuesShotForCameraNotes(t *testing.T) {
	d := newDeriving(t, "20971520")
	d.drawsFakes()
	box := d.publishModel(t, "hero", false, service.FileInput{Path: fixture(t, "box.glb"), Role: "model"}).Files[0]
	note := func(anchor string) string {
		th, err := d.svc.NewThread(t.Context(), owner, "", "hero", service.NewThreadInput{Body: "the light", Anchor: json.RawMessage(anchor)})
		if err != nil {
			t.Fatal(err)
		}
		return th.ID
	}
	inLook := note(`{"kind": "model", ` + testCamera + `, ` + testView + `}`)
	if p := d.preview(t, inLook); p.State != "queued" || p.Hash != "" || string(p.Look) != `"three"` {
		t.Errorf("a camera note's first preview = %+v (look %s), want a shot queued, in Three.js", p, p.Look)
	}
	d.preview(t, inLook)
	rows := d.rowsOf(t, box.Hash, derive.ModelShotRecipe)
	if want := `{"cam":"1,1.6,1,0,1.6,0,28","copy":false,"n":1,"o":"normals","role":"model","size":"800x600","slug":"hero"}`; len(rows) != 1 || string(rows[0].Params) != want {
		t.Fatalf("the shots once looked at twice = %+v, want one of %s", rows, want)
	}
	ortho := note(`{"kind": "model", "camera": {"position": [0, 1.6, 2], "target": [0, 1.6, 0], "projection": "orthographic", "height": 2}}`)
	d.preview(t, ortho)
	if rows := d.rowsOf(t, box.Hash, derive.ModelShotRecipe); len(rows) != 2 ||
		!slices.ContainsFunc(rows, func(r store.Derivative) bool {
			return string(r.Params) == `{"cam":"0,1.6,2,0,1.6,0,53.13010235415598","copy":false,"n":1,"ortho":true,"role":"model","size":"800x600","slug":"hero"}`
		}) {
		t.Errorf("the shots with an orthographic note = %+v, want its own, the field of view showing its height", rows)
	}

	d.run(t)
	var p api.Preview
	eventually(t, "the shot", func() bool {
		p = d.preview(t, inLook)
		return p.State == "done"
	})
	shot := d.rowsOf(t, box.Hash, derive.ModelShotRecipe)
	i := slices.IndexFunc(shot, func(r store.Derivative) bool { return r.Output == p.Hash })
	if i < 0 || string(p.Look) != `"three"` || !strings.Contains(string(shot[i].Params), `"o":"normals"`) {
		t.Errorf("the camera note's preview once drawn = %+v (look %s), want its shot in Three.js", p, p.Look)
	} else if used, err := d.st.Derivative(t.Context(), shot[i].DerivativeKey); err != nil || used.LastUsed == "" {
		t.Errorf("the shot once looked at = %+v, %v, want its use noted", used, err)
	}

	general := newThread(t, d.svc, owner, "hero", "a general note")
	elsewhere := note(`{"kind": "model", ` + testCamera + `, "view": {"role": "lod:far"}}`)
	for _, id := range []string{general.ID, elsewhere} {
		if p := d.preview(t, id); p.State != "none" || p.Hash != "" || p.Look != nil {
			t.Errorf("the preview of %s = %+v, want none", id, p)
		}
	}
}

// A note with a camera on a version whose model is missing has nothing
// to draw: its preview is none, and no shot is asked for.
func TestPreviewOfAMissingFileIsNone(t *testing.T) {
	d := newDeriving(t, "20971520")
	d.drawsFakes()
	box := d.publishModel(t, "hero", false, service.FileInput{Path: fixture(t, "box.glb"), Role: "model"}).Files[0]
	importedVersion(t, d.st, "hero", false, store.File{Role: "model", Name: "box.glb"})
	th, err := d.svc.NewThread(t.Context(), owner, "", "hero", service.NewThreadInput{Version: 2, Body: "the light",
		Anchor: json.RawMessage(`{"kind": "model", ` + testCamera + `}`)})
	if err != nil {
		t.Fatal(err)
	}
	if p := d.preview(t, th.ID); p.State != "none" || p.Hash != "" || p.Look != nil {
		t.Errorf("the preview of a note on a missing model = %+v, want none", p)
	}
	if rows := d.rowsOf(t, box.Hash, derive.ModelShotRecipe); len(rows) != 0 {
		t.Errorf("the shots = %+v, want none", rows)
	}
}

// sceneFixture is a folder holding the page tests' scene, as
// page/tests/fixtures/scene.mjs writes it (writeSceneFiles): the draw
// lists scene-7.json and scene-7-rev.json of scene-test-straight, and its
// kit, test-kit.glb.
func sceneFixture(t *testing.T, node string) string {
	t.Helper()
	module, err := filepath.Abs(filepath.Join("..", "..", "page", "tests", "fixtures", "scene.mjs"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	const write = "import { pathToFileURL } from 'node:url'; const [module, dir] = process.argv.slice(1); await (await import(pathToFileURL(module))).writeSceneFiles(dir);"
	if out, err := exec.Command(node, "--input-type=module", "-e", write, module, dir).CombinedOutput(); err != nil {
		t.Fatalf("writing the test scene with %s: %v\n%s", module, err, out)
	}
	return dir
}

// wantPicture fails the test unless the blob hash, what it names, is a PNG
// of w × h pixels that is not blank.
func (d *deriving) wantPicture(t *testing.T, what, hash string, w, h int) {
	t.Helper()
	data, err := os.ReadFile(d.fs.Path(hash))
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("%s is no PNG: %v", what, err)
	}
	if b := img.Bounds(); b.Dx() != w || b.Dy() != h || greySpread(img) <= 4 {
		t.Errorf("%s is %v with grey levels spread %.2f, want %d × %d and not blank", what, b, greySpread(img), w, h)
	}
}

// made waits for the one derivative of recipe made from the blob hash, and
// answers it once it is done; it must not fail.
func (d *deriving) made(t *testing.T, what, hash, recipe string) store.Derivative {
	t.Helper()
	var made store.Derivative
	eventually(t, what, func() bool {
		rows := d.rowsOf(t, hash, recipe)
		if len(rows) != 1 {
			return false
		}
		if made = rows[0]; made.State == "failed" {
			t.Fatalf("%s failed: %s", what, made.Error)
		}
		return made.State == "done"
	})
	return made
}

// The browser lane draws a scene in Spiffa's scene viewer, from the page
// tests' scene with its kit: the version's thumbnail, the map of its draw
// list, as a 512 × 512 PNG, and the shots of notes from their cameras, in
// 3D and in Map, as 800 × 600 PNGs, none blank, each from the version's
// address in capture mode.
func TestSceneShotCaptures(t *testing.T) {
	d := newDeriving(t, "20971520")
	asked := servePictures(t, d)
	dir := sceneFixture(t, d.cfg.Node)
	drawList := publish(t, d.svc, agent, "scene-test-straight", service.PublishInput{Kind: "scene", Files: []service.FileInput{
		{Path: filepath.Join(dir, "scene-7.json"), Role: "scene:7"}, {Path: filepath.Join(dir, "test-kit.glb"), Role: "kit"}}}).Files[0]
	const point = `"kind": "scene", "shape": "point", "point": [-15.9, -0.2, 13.5], "path": {"along": 63.5, "side": "right", "fromEdge": 4.9}`
	notes := map[string]api.Thread{
		"3D": sceneNote(t, d.svc, "scene-test-straight", 1, "the bank", `{`+point+`,
			"camera": {"projection": "perspective", "position": [-40, 30, -20], "target": [-15.9, -0.2, 13.5], "fov": 50}}`),
		"Map": sceneNote(t, d.svc, "scene-test-straight", 1, "the bank from above", `{`+point+`, "view": {"mode": "map"},
			"camera": {"projection": "orthographic", "position": [-15.9, 80, 13.5], "target": [-15.9, 0, 13.5], "height": 40}}`),
	}
	for name, note := range notes {
		if p := d.preview(t, note.ID); p.State != "queued" {
			t.Fatalf("the %s note's first preview = %+v, want its shot queued", name, p)
		}
	}
	d.run(t)

	thumb := d.made(t, "the scene's map", drawList.Hash, derive.SceneMapRecipe)
	if want := `{"n":1,"role":"scene:7","size":"512x512","slug":"scene-test-straight"}`; string(thumb.Params) != want {
		t.Errorf("the map's params = %s, want %s", thumb.Params, want)
	}
	d.wantPicture(t, "the scene's map", thumb.Output, 512, 512)
	if got := d.thumbOf(t, "scene-test-straight"); got != thumb.Output {
		t.Errorf("the scene's thumbnail = %q, want its map, %s", got, thumb.Output)
	}
	for name, note := range notes {
		var p api.Preview
		eventually(t, "the "+name+" note's shot", func() bool {
			if p = d.preview(t, note.ID); p.State == "failed" {
				t.Fatalf("the %s note's shot failed: %+v", name, d.rowsOf(t, drawList.Hash, derive.SceneShotRecipe))
			}
			return p.State == "done"
		})
		if string(p.Look) != `"three"` {
			t.Errorf("the %s note's preview = %+v (look %s), want its shot in Three.js", name, p, p.Look)
		}
		d.wantPicture(t, "the "+name+" note's shot", p.Hash, 800, 600)
	}

	var pages []string
	for _, uri := range asked() {
		if strings.HasPrefix(uri, "/p/-/a/scene-test-straight/v/1?") {
			pages = append(pages, uri)
		}
	}
	// the Map camera, 80 m over its target, shows 40 m
	mapFov := strconv.FormatFloat(2*math.Atan(20.0/80)*180/math.Pi, 'f', -1, 64)
	want := []string{
		"/p/-/a/scene-test-straight/v/1?capture=1&mode=map&preset=map&role=scene%3A7&size=512x512",
		"/p/-/a/scene-test-straight/v/1?cam=-40%2C30%2C-20%2C-15.9%2C-0.2%2C13.5%2C50&capture=1&mode=3d&role=scene%3A7&size=800x600",
		"/p/-/a/scene-test-straight/v/1?cam=-15.9%2C80%2C13.5%2C-15.9%2C0%2C13.5%2C" + mapFov + "%2C40&capture=1&mode=map&role=scene%3A7&size=800x600",
	}
	slices.Sort(pages)
	slices.Sort(want)
	if !slices.Equal(pages, want) {
		t.Errorf("the pages asked for: %v, want %v", pages, want)
	}
}

// A scene version's map is queued when it is published, at the live
// priority, and a draft's when it is promoted: the map of its first draw
// list, keyed by the version, so two versions that share a draw list but
// not their kits each get their own; its kits get none.
func TestSceneMapQueuedOnPublish(t *testing.T) {
	d := newDeriving(t, "20971520")
	dir := t.TempDir()
	file := sceneFile(t, dir, "yard-t.json", 0)
	v1 := publish(t, d.svc, agent, "scene-yard-t", service.PublishInput{Kind: "scene", Files: []service.FileInput{
		{Path: file, Role: "scene:7"}, {Path: sceneFile(t, dir, "yard-t-rev.json", 1), Role: "scene:7-rev"},
		{Path: writeFile(t, dir, "architecture-kit.glb", "kit 1"), Role: "kit"}}})
	drawList := v1.Files[0]
	rows := d.rowsOf(t, drawList.Hash, derive.SceneMapRecipe)
	if len(rows) != 1 || rows[0].State != "queued" || rows[0].Priority != 0 ||
		string(rows[0].Params) != `{"n":1,"role":"scene:7","size":"512x512","slug":"scene-yard-t"}` {
		t.Errorf("the published scene's maps = %+v, want one queued of scene-yard-t v1's scene:7, at priority 0", rows)
	}
	for _, f := range v1.Files[1:] {
		if rows := d.rowsOf(t, f.Hash, derive.SceneMapRecipe); len(rows) != 0 {
			t.Errorf("the maps of %s = %+v, want none: the first draw list is the version's", f.Role, rows)
		}
	}

	publish(t, d.svc, agent, "scene-yard-t", service.PublishInput{Kind: "scene", Draft: true, Files: []service.FileInput{
		{Path: file, Role: "scene:7"}, {Path: writeFile(t, dir, "architecture-kit.glb", "kit 2"), Role: "kit"}}})
	if rows := d.rowsOf(t, drawList.Hash, derive.SceneMapRecipe); len(rows) != 1 {
		t.Errorf("the maps once a draft shares the draw list = %+v, want v1's alone", rows)
	}
	if _, err := d.svc.Promote(t.Context(), owner, "", "scene-yard-t", 2); err != nil {
		t.Fatal(err)
	}
	rows = d.rowsOf(t, drawList.Hash, derive.SceneMapRecipe)
	if len(rows) != 2 || !slices.ContainsFunc(rows, func(r store.Derivative) bool {
		return r.State == "queued" && r.Priority == 0 && string(r.Params) == `{"n":2,"role":"scene:7","size":"512x512","slug":"scene-yard-t"}`
	}) {
		t.Errorf("the maps once the draft is promoted = %+v, want v2's of its own beside v1's", rows)
	}
}

// The asset list shows a scene's map as its thumbnail: of the latest
// version's first draw list whose bytes Spiffa has, unless the version has a
// picture of its own, a render or an image, which comes first, as for a
// model. A JSON variant of an asset of another kind is no draw list.
func TestSceneThumbInAssetSummary(t *testing.T) {
	d := newDeriving(t, "20971520")
	d.drawsFakes()
	d.run(t)
	dir := t.TempDir()
	v1 := publish(t, d.svc, agent, "scene-yard-t", service.PublishInput{Kind: "scene", Files: []service.FileInput{
		{Path: sceneFile(t, dir, "yard-t.json", 0), Role: "scene:7"}, {Path: sceneFile(t, dir, "yard-t-rev.json", 1), Role: "scene:7-rev"}}})
	first := d.made(t, "v1's map", v1.Files[0].Hash, derive.SceneMapRecipe)
	if got := d.thumbOf(t, "scene-yard-t"); got != first.Output {
		t.Errorf("the scene's thumbnail = %q, want v1's map, %s", got, first.Output)
	}

	reversed := v1.Files[1]
	v2 := importedVersion(t, d.st, "scene-yard-t", false, store.File{Role: "scene:7", Name: "yard-t.json"},
		store.File{Role: "scene:7-rev", Name: "yard-t-rev.json", Hash: reversed.Hash})
	if err := d.queue.QueueVersion(t.Context(), v2.ID); err != nil {
		t.Fatal(err)
	}
	next := d.made(t, "v2's map", reversed.Hash, derive.SceneMapRecipe)
	if want := `{"n":2,"role":"scene:7-rev","size":"512x512","slug":"scene-yard-t"}`; string(next.Params) != want {
		t.Errorf("v2's map = %s, want %s: its first draw list Spiffa has", next.Params, want)
	}
	if got := d.thumbOf(t, "scene-yard-t"); got != next.Output {
		t.Errorf("the scene's thumbnail once v2's map is made = %q, want it, %s", got, next.Output)
	}

	pond := publish(t, d.svc, agent, "scene-pond", service.PublishInput{Kind: "scene", Files: []service.FileInput{
		{Path: sceneFile(t, dir, "pond.json", 2), Role: "scene:7"}, {Path: pngFile(t, dir, "front.png", 64, 48), Role: "render:front"}}})
	render := d.made(t, "the pond's render's thumbnail", pond.Files[1].Hash, derive.ThumbRecipe)
	if rows := d.rowsOf(t, pond.Files[0].Hash, derive.SceneMapRecipe); len(rows) != 0 {
		t.Errorf("the maps of a scene with a render = %+v, want none: the render is its picture", rows)
	}
	if got := d.thumbOf(t, "scene-pond"); got != render.Output {
		t.Errorf("the pond's thumbnail = %q, want its render's, %s", got, render.Output)
	}

	notes := publish(t, d.svc, agent, "notes", service.PublishInput{Kind: "text", Files: []service.FileInput{
		{Path: writeFile(t, dir, "notes-a.json", `{"text": "a"}`), Role: "variant:a"}}})
	if rows := d.rowsOf(t, notes.Files[0].Hash, derive.SceneMapRecipe); len(rows) != 0 {
		t.Errorf("the maps of a text's JSON variant = %+v, want none", rows)
	}
}

// A scene's thumbnail is its own version's map, drawn from that version's
// address: of two versions or two assets that share a draw list, each
// shows the map whose params name it, whichever was made last, and
// another's only while its own is being made.
func TestSceneThumbIsItsVersionsMap(t *testing.T) {
	d := newDeriving(t, "20971520")
	d.drawsFakes()
	stop := d.run(t)
	dir := t.TempDir()
	file := sceneFile(t, dir, "yard-t.json", 0)
	drawList := publish(t, d.svc, agent, "scene-yard-t", service.PublishInput{Kind: "scene", Files: []service.FileInput{
		{Path: file, Role: "scene:7"}, {Path: writeFile(t, dir, "architecture-kit.glb", "kit 1"), Role: "kit"}}}).Files[0]
	first := d.made(t, "v1's map", drawList.Hash, derive.SceneMapRecipe)

	stop()
	publish(t, d.svc, agent, "scene-yard-t", service.PublishInput{Kind: "scene", Files: []service.FileInput{
		{Path: file, Role: "scene:7"}, {Path: writeFile(t, dir, "architecture-kit-2.glb", "kit 2"), Role: "kit"}}})
	publish(t, d.svc, agent, "scene-barn-copy", service.PublishInput{Kind: "scene", Files: []service.FileInput{{Path: file, Role: "scene:7"}}})
	for _, slug := range []string{"scene-yard-t", "scene-barn-copy"} {
		if got := d.thumbOf(t, slug); got != first.Output {
			t.Errorf("%s's thumbnail while its map is queued = %q, want the newest made, v1's, %s", slug, got, first.Output)
		}
	}

	d.run(t)
	mapOf := map[string]string{}
	eventually(t, "every map", func() bool {
		rows := d.rowsOf(t, drawList.Hash, derive.SceneMapRecipe)
		for _, r := range rows {
			if r.State == "failed" {
				t.Fatalf("a map failed: %+v", r)
			}
			if r.State != "done" {
				return false
			}
			var p derive.ScenePicture
			if err := json.Unmarshal(r.Params, &p); err != nil {
				t.Fatal(err)
			}
			mapOf[fmt.Sprintf("%s v%d", p.Slug, p.N)] = r.Output
		}
		return len(rows) == 3
	})
	if mapOf["scene-yard-t v2"] == mapOf["scene-barn-copy v1"] {
		t.Fatalf("the two maps are one picture, %s: the test cannot tell them apart", mapOf["scene-yard-t v2"])
	}
	for slug, want := range map[string]string{"scene-yard-t": mapOf["scene-yard-t v2"], "scene-barn-copy": mapOf["scene-barn-copy v1"]} {
		if got := d.thumbOf(t, slug); got != want {
			t.Errorf("%s's thumbnail once every map is made = %q, want its latest version's, %s (maps %v)", slug, got, want, mapOf)
		}
	}
}

// A note on a scene with a camera and no picture of its own, on a draw
// list its version holds, gets Spiffa's shot from its camera, in the mode it
// was made in (its view's, else its camera's: Map for an orthographic
// one), with the camera's height in Map alone, asked for on its first look
// and noted as used on each once made, in Three.js; a note without a
// camera, or on a draw list that is missing, has none.
func TestScenePreviewQueuesSceneShot(t *testing.T) {
	d := newDeriving(t, "20971520")
	d.drawsFakes()
	drawList := publish(t, d.svc, agent, "scene-yard-t", service.PublishInput{Kind: "scene", Files: []service.FileInput{
		{Path: sceneFile(t, t.TempDir(), "yard-t.json", 0), Role: "scene:7"}}}).Files[0]
	onMap := sceneNote(t, d.svc, "scene-yard-t", 1, "the edge", scenePoint)
	if p := d.preview(t, onMap.ID); p.State != "queued" || p.Hash != "" || string(p.Look) != `"three"` {
		t.Errorf("a map note's first preview = %+v (look %s), want a shot queued, in Three.js", p, p.Look)
	}
	d.preview(t, onMap.ID)
	shotOf := func(mode string, cam ...float64) json.RawMessage {
		raw, err := json.Marshal(map[string]any{"slug": "scene-yard-t", "n": 1, "role": "scene:7", "size": "800x600", "mode": mode, "cam": cam})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	// the map camera, 80 m over its target, shows 60 m: the field of view
	// that shows them, and its height
	mapShot := shotOf("map", 3, 80, 0, 3, 0, 0, 2*math.Atan(30.0/80)*180/math.Pi, 60)
	if rows := d.rowsOf(t, drawList.Hash, derive.SceneShotRecipe); len(rows) != 1 || !jsonEqual(rows[0].Params, mapShot) {
		t.Fatalf("the shots once looked at twice = %+v, want one of %s", rows, mapShot)
	}
	in3D := sceneNote(t, d.svc, "scene-yard-t", 1, "the barn", `{"kind": "scene", "shape": "point", "point": [10, 0, 4],
		"path": {"along": 54, "side": "left", "fromEdge": 6},
		"camera": {"projection": "perspective", "position": [-20, 15, -10], "target": [10, 0, 4], "fov": 45, "height": 30}}`)
	d.preview(t, in3D.ID)
	threeDShot := shotOf("3d", -20, 15, -10, 10, 0, 4, 45)
	if rows := d.rowsOf(t, drawList.Hash, derive.SceneShotRecipe); len(rows) != 2 ||
		!slices.ContainsFunc(rows, func(r store.Derivative) bool { return jsonEqual(r.Params, threeDShot) }) {
		t.Errorf("the shots with a 3D note = %+v, want its own, %s", rows, threeDShot)
	}

	d.run(t)
	var p api.Preview
	eventually(t, "the map note's shot", func() bool {
		p = d.preview(t, onMap.ID)
		return p.State == "done"
	})
	rows := d.rowsOf(t, drawList.Hash, derive.SceneShotRecipe)
	i := slices.IndexFunc(rows, func(r store.Derivative) bool { return r.Output == p.Hash })
	if i < 0 || string(p.Look) != `"three"` || !jsonEqual(rows[i].Params, mapShot) {
		t.Errorf("the map note's preview once drawn = %+v (look %s), want its shot in Three.js", p, p.Look)
	} else if used, err := d.st.Derivative(t.Context(), rows[i].DerivativeKey); err != nil || used.LastUsed == "" {
		t.Errorf("the shot once looked at = %+v, %v, want its use noted", used, err)
	}

	missing := missingDrawList(t, d.st, "scene-yard-t")
	for name, th := range map[string]api.Thread{
		"a note without a camera":       sceneNote(t, d.svc, "scene-yard-t", 1, "by the path", sceneStored),
		"a general note":                newThread(t, d.svc, owner, "scene-yard-t", "the light"),
		"a note on a missing draw list": sceneNote(t, d.svc, "scene-yard-t", missing, "the edge again", scenePoint),
	} {
		if p := d.preview(t, th.ID); p.State != "none" || p.Hash != "" || p.Look != nil {
			t.Errorf("the preview of %s = %+v, want none", name, p)
		}
	}
	if rows := d.rowsOf(t, drawList.Hash, derive.SceneShotRecipe); len(rows) != 2 {
		t.Errorf("the shots = %+v, want the two notes' alone", rows)
	}
}

// Agents get a 512 × 512 crop around each pin of a Screenshot, kept inside
// the picture, at most 4 a thread.
func TestPinCrops(t *testing.T) {
	d := newDeriving(t, "20971520")
	d.publishModel(t, "hero", false, service.FileInput{Path: fixture(t, "box.glb"), Role: "model"})
	shot := pngFile(t, t.TempDir(), "shot.png", 1400, 900)
	screenshot := func(points ...[2]int) api.Thread {
		t.Helper()
		var pins []map[string]any
		for i, p := range points {
			pins = append(pins, map[string]any{"n": i + 1, "screen": p, "text": "", "panel": 0, "pin": nil})
		}
		data, err := json.Marshal(map[string]any{"pins": pins, "shapes": []any{}})
		if err != nil {
			t.Fatal(err)
		}
		th, err := d.svc.NewThread(t.Context(), owner, "", "hero", service.NewThreadInput{Body: "look here", Data: data,
			Anchor:      json.RawMessage(`{"kind": "model", ` + testCamera + `, "view": {"role": "model"}, "screenshot": {"image": [1400, 900], "panels": [{"label": "A", "asset": "hero", "version": 1, "role": "model"}]}}`),
			Attachments: []service.AttachmentInput{{Path: shot, Role: "screenshot"}}})
		if err != nil {
			t.Fatal(err)
		}
		return th
	}

	crops, tooLarge, err := d.svc.PinCrops(t.Context(), screenshot([2]int{10, 10}, [2]int{700, 450}))
	if err != nil || tooLarge != nil {
		t.Fatal(tooLarge, err)
	}
	if len(crops) != 2 {
		t.Fatalf("%d crops of two pins, want 2", len(crops))
	}
	for i, at := range []image.Point{{0, 0}, {700 - 256, 450 - 256}} {
		img, err := png.Decode(bytes.NewReader(crops[i].PNG))
		if err != nil {
			t.Fatalf("crop %d is no PNG: %v", i+1, err)
		}
		b := img.Bounds()
		if crops[i].Pin != i+1 || b.Dx() != 512 || b.Dy() != 512 || !sameColor(img.At(b.Min.X, b.Min.Y), pixelAt(at.X, at.Y)) {
			t.Errorf("crop %d: pin %d, %v from %v, want pin %d, 512 × 512 from %v", i+1, crops[i].Pin, b, img.At(b.Min.X, b.Min.Y), i+1, at)
		}
	}

	crops, tooLarge, err = d.svc.PinCrops(t.Context(), screenshot([2]int{100, 100}, [2]int{300, 300}, [2]int{500, 500}, [2]int{700, 700}, [2]int{1395, 895}))
	if err != nil || tooLarge != nil {
		t.Fatal(tooLarge, err)
	}
	var pins []int
	for _, c := range crops {
		pins = append(pins, c.Pin)
	}
	if !slices.Equal(pins, []int{1, 2, 3, 4}) {
		t.Errorf("the crops of five pins are of pins %v, want the first four", pins)
	}
}

// A note on a video or a sound without a Screenshot is pictured by Spiffa:
// a video's by the first frame of its range, cut from the proxy 1280 px
// wide, asked for on the first look (or the proxy first, once a
// collection dropped it, the preview answering the proxy's state
// meanwhile); a sound's by a picture of its range and band. A preview the
// browser took is passed over for them; a Screenshot is the note's
// picture, and nothing is asked for.
func TestMediaPreviews(t *testing.T) {
	d := newDeriving(t, "20971520")
	clip := d.publishMedia(t, "clip-01", "video", "video", false, "count-24.mp4").Files[0]
	sound := d.publishMedia(t, "sound-01", "audio", "audio", false, "tone-1k.wav").Files[0]
	upload := func(name string) string {
		b, err := d.svc.Upload(t.Context(), owner, strings.NewReader(name+" png"), name+".png")
		if err != nil {
			t.Fatal(err)
		}
		return b.Hash
	}
	note := func(slug, anchor string, attachments ...service.AttachmentInput) string {
		th, err := d.svc.NewThread(t.Context(), owner, "", slug, service.NewThreadInput{Body: "here", Anchor: json.RawMessage(anchor), Attachments: attachments})
		if err != nil {
			t.Fatal(err)
		}
		return th.ID
	}
	const frames = `{"kind": "video", "frames": [30, 40], "rate": [24, 1], "point": [0.5, 0.5]}`
	frame := note("clip-01", frames)
	previewed := note("clip-01", frames, service.AttachmentInput{Hash: upload("pin"), Role: "preview"})
	marked := upload("marked")
	shot := note("clip-01", `{"kind": "video", "frames": [60, 60], "rate": [24, 1], "screenshot": {"image": [1400, 788],
		"panels": [{"label": "A", "asset": "clip-01", "version": 1, "role": "video", "name": "count-24.mp4", "rect": [0, 0, 1, 1]}]}}`,
		service.AttachmentInput{Hash: marked, Role: "screenshot"})
	band := note("sound-01", `{"kind": "audio", "start": 1, "end": 2, "low": 200, "high": 800}`)

	stop := d.working(t, "transcode")
	proxy := d.rowOf(t, clip.Hash, derive.ProxyRecipe, "done")
	stop()
	if p := d.preview(t, frame); p.State != "queued" || p.Hash != "" || p.Look != nil {
		t.Errorf("a video note's first preview = %+v, want its frame queued", p)
	}
	if rows := d.rowsOf(t, proxy.Output, derive.FrameRecipe); len(rows) != 1 || string(rows[0].Params) != `{"frame":30,"width":1280}` {
		t.Fatalf("the frames of the proxy once looked at = %+v, want frame 30, 1280 px wide", rows)
	}
	stop = d.working(t, "ffmpeg")
	var p api.Preview
	eventually(t, "the frame", func() bool {
		p = d.preview(t, frame)
		return p.State == "done"
	})
	made := d.rowsOf(t, proxy.Output, derive.FrameRecipe)[0]
	if p.Hash != made.Output || p.Look != nil {
		t.Errorf("the video note's preview once cut = %+v, want frame 30 of the proxy", p)
	} else if used, err := d.st.Derivative(t.Context(), made.DerivativeKey); err != nil || used.LastUsed == "" {
		t.Errorf("the frame once looked at = %+v, %v, want its use noted", used, err)
	}
	d.wantPicture(t, "the frame", p.Hash, 1280, 720)
	if got := d.preview(t, previewed); got.State != "done" || got.Hash != made.Output {
		t.Errorf("the preview of a video note with the browser's preview = %+v, want its frame", got)
	}
	if got := d.preview(t, shot); got.State != "done" || got.Hash != marked || got.Look != nil {
		t.Errorf("the preview of a video note's Screenshot = %+v, want the Screenshot", got)
	}
	if rows := d.rowsOf(t, proxy.Output, derive.FrameRecipe); len(rows) != 1 {
		t.Errorf("the frames once the Screenshot was looked at = %+v, want frame 30's only", rows)
	}
	eventually(t, "the sound's picture", func() bool {
		p = d.preview(t, band)
		return p.State == "done"
	})
	rows := d.rowsOf(t, sound.Hash, derive.AudioShotRecipe)
	if len(rows) != 1 || string(rows[0].Params) != `{"end":2,"high":800,"low":200,"start":1}` || p.Hash != rows[0].Output || p.Look != nil {
		t.Errorf("a sound note's preview = %+v of %+v, want its range and band pictured", p, rows)
	}
	d.wantPicture(t, "the sound's picture", p.Hash, 800, 400)
	stop()

	// a collection drops the proxy, and the frames cut from it with it
	if _, err := d.db(t).ExecContext(t.Context(), "DELETE FROM derivatives WHERE recipe IN (?, ?)", derive.ProxyRecipe, derive.FrameRecipe); err != nil {
		t.Fatal(err)
	}
	if p := d.preview(t, frame); p.State != "queued" || p.Hash != "" {
		t.Errorf("a video note's preview once its proxy was dropped = %+v, want the proxy's state, queued", p)
	}
	if rows := d.rowsOf(t, clip.Hash, derive.ProxyRecipe); len(rows) != 1 || rows[0].State != "queued" {
		t.Errorf("the proxy once the preview was looked at = %+v, want it asked for again", rows)
	}
	d.working(t, "ffmpeg", "transcode")
	eventually(t, "the frame of the proxy made again", func() bool {
		p = d.preview(t, frame)
		return p.State == "done"
	})
	d.wantPicture(t, "the frame of the proxy made again", p.Hash, 1280, 720)
}
