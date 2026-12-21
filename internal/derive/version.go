package derive

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spiffa/spiffa/internal/files"
	"github.com/spiffa/spiffa/internal/store"
)

// priorities order a version's files in their lanes: a model's stats, a
// picture's placement grid, a video's or a sound's stats and a sound's
// waveform first, as the viewer shows them and the notes placed by them at
// once, then a model's light copy, a picture's zoom tiles, a video's
// proxy, filmstrip, thumbnail and waveform (PeaksRequest), and a sound's
// proxy, then a video's frame hashes, which only notes from another
// version need, and the other thumbnails.
var priorities = map[string]int{StatsRecipe: 10, GridRecipe: 10, MediaStatsRecipe: 10, AudioPeaksRecipe: 10, ViewCopyRecipe: 5, TilesRecipe: 5,
	ProxyRecipe: 5, FilmstripRecipe: 5, VideoThumbRecipe: 5, AudioProxyRecipe: 5}

// Over tilesMinSide pixels on its long side, or tilesMinSize bytes, a
// picture gets zoom tiles (NeedsTiles); a smaller one loads as one image.
const (
	tilesMinSide = 2048
	tilesMinSize = 4 << 20
)

// thumbnailed are the pictures Spiffa makes thumbnails of, by MIME type.
var thumbnailed = []string{"image/png", "image/jpeg", "image/webp"}

// IsModel tells whether a version file is a model Spiffa makes stats of: a
// .glb in the role model, lod:* or variant:*.
func IsModel(f store.File) bool {
	return strings.EqualFold(filepath.Ext(f.Name), ".glb") &&
		(f.Role == "model" || strings.HasPrefix(f.Role, "lod:") || strings.HasPrefix(f.Role, "variant:"))
}

// IsVideo tells whether a version file is a video Spiffa makes a proxy of: a
// file of a video type in the role video, variant:* or reference.
func IsVideo(f store.File) bool {
	return strings.HasPrefix(f.MIME, "video/") && (f.Role == "video" || f.Role == "reference" || strings.HasPrefix(f.Role, "variant:"))
}

// IsDrawList tells whether a file of a scene's version is a draw list, as
// the scene viewer takes one (ui-spec.md section 19): of the role scene,
// scene:<key>, or variant:<name> with a JSON type.
func IsDrawList(f store.File) bool {
	return f.Role == "scene" || strings.HasPrefix(f.Role, "scene:") ||
		strings.HasPrefix(f.Role, "variant:") && strings.HasPrefix(f.MIME, "application/json")
}

// Pixels is a file's size in pixels from its meta, meta.pixels [w, h],
// which Spiffa records for each picture it reads; ok is false when the meta
// has none.
func Pixels(meta json.RawMessage) (w, h int, ok bool) {
	var m struct {
		Pixels []int `json:"pixels"`
	}
	if json.Unmarshal(meta, &m) != nil || len(m.Pixels) != 2 || m.Pixels[0] <= 0 || m.Pixels[1] <= 0 {
		return 0, 0, false
	}
	return m.Pixels[0], m.Pixels[1], true
}

// Orientation is a picture's EXIF orientation from its meta,
// meta.orientation, which Spiffa records with its size (files.Picture); 1
// when the meta has none.
func Orientation(meta json.RawMessage) int {
	var m struct {
		Orientation int `json:"orientation"`
	}
	if json.Unmarshal(meta, &m) != nil || m.Orientation < 1 || m.Orientation > 8 {
		return 1
	}
	return m.Orientation
}

// NeedsTiles tells whether a version file is a picture that gets zoom
// tiles: of the role image, variant:*, texture:*, render:* or reference,
// a type Spiffa reads (files.IsPictureType), stored, and either over
// tilesMinSide pixels on its long side, over tilesMinSize bytes, or turned
// by its EXIF orientation (Orientation): the tiles are upright, while a
// browser turns a picture it draws whole by its type (a JPEG, not a WebP),
// so the 2D viewer never draws such a picture's original. A picture whose
// size Spiffa has not recorded yet (meta.pixels) is not decided: it is,
// once a read records it.
func NeedsTiles(f store.File) bool {
	tiledRole := f.Role == "image" || f.Role == "reference" ||
		slices.ContainsFunc([]string{"variant:", "texture:", "render:"}, func(p string) bool { return strings.HasPrefix(f.Role, p) })
	if !tiledRole || f.Hash == "" || !files.IsPictureType(f.MIME) {
		return false
	}
	w, h, ok := Pixels(f.Meta)
	return ok && (max(w, h) > tilesMinSide || f.Size > tilesMinSize || Orientation(f.Meta) > 1)
}

// HasGrid tells whether a version file is a picture a version is queued
// with a placement grid of (GridRecipe): of the role image or variant:*, a
// type Spiffa reads (files.IsPictureType), stored, and read, its size
// recorded (meta.pixels). Notes on other pictures have theirs made when
// they are first placed.
func HasGrid(f store.File) bool {
	_, _, read := Pixels(f.Meta)
	return (f.Role == "image" || strings.HasPrefix(f.Role, "variant:")) && f.Hash != "" && files.IsPictureType(f.MIME) && read
}

// TileRequests ask for the zoom tiles of a picture that needs them
// (NeedsTiles), f of the asset assetID, and for its own thumbnail at the
// tiles' priority, which the 2D viewer fits while the tiles are made,
// whatever the picture's role or version.
func TileRequests(f store.File, assetID string) (tiles, thumb Request) {
	tiles = FileRequest(TilesRecipe, f, assetID)
	thumb = FileRequest(ThumbRecipe, f, assetID)
	thumb.Priority = tiles.Priority
	return tiles, thumb
}

// ViewCopied tells whether a version file gets a light copy: a model over
// Tools.ViewCopyMin bytes, when the queue makes copies.
func (q *Queue) ViewCopied(f store.File) bool {
	_, makes := q.byName[ViewCopyRecipe]
	return makes && IsModel(f) && f.Size > q.tools.ViewCopyMin
}

// FileRequest asks for recipe's derived file of the version file f of the
// asset assetID, at the priority it has among a version's files.
func FileRequest(recipe string, f store.File, assetID string) Request {
	return Request{Source: f.Hash, Recipe: recipe, Priority: priorities[recipe], AssetID: assetID, VersionID: f.VersionID}
}

// QueueVersion queues the derived files of a version, the one way they are
// queued: stats of every model
// (IsModel), a light copy of each over Tools.ViewCopyMin (ViewCopied), a
// gzip twin of each JSON, JS and CSS file (files.Gzipped), which is quiet,
// zoom tiles and a thumbnail of each picture that needs them (NeedsTiles)
// and a placement grid of each image and variant:* picture (HasGrid), the
// stats, proxy, frame hashes and waveform of each video (IsVideo), the
// stats and waveform of each sound (IsAudio), and its proxy when it gets
// one (AudioProxied), a draft's too,
// and, unless the version is a draft or withdrawn, its thumbnail
// (thumbnail); a missing or purged file has none of these (StoredFiles).
// They are queued in one write (RequestAll), all or none. A file already
// asked for keeps its row, so a version queued again (a draft promoted)
// adds only what it lacks. A recipe the queue does not make is left out.
func (q *Queue) QueueVersion(ctx context.Context, versionID string) error {
	v, err := q.st.VersionByID(ctx, versionID)
	if err != nil {
		return err
	}
	versionFiles, err := StoredFiles(ctx, q.st, versionID)
	if err != nil {
		return err
	}
	var wanted []Request
	for _, f := range versionFiles {
		switch {
		case IsModel(f):
			wanted = append(wanted, FileRequest(StatsRecipe, f, v.AssetID))
			if q.ViewCopied(f) {
				wanted = append(wanted, FileRequest(ViewCopyRecipe, f, v.AssetID))
			}
		case files.Gzipped(f.Name):
			wanted = append(wanted, FileRequest(GzipRecipe, f, v.AssetID))
		case NeedsTiles(f):
			tiles, thumb := TileRequests(f, v.AssetID)
			wanted = append(wanted, tiles, thumb)
		case IsVideo(f):
			for _, recipe := range []string{MediaStatsRecipe, ProxyRecipe, FrameHashRecipe} {
				wanted = append(wanted, FileRequest(recipe, f, v.AssetID))
			}
			wanted = append(wanted, PeaksRequest(f, v.AssetID))
		case IsAudio(f):
			wanted = append(wanted, FileRequest(MediaStatsRecipe, f, v.AssetID), PeaksRequest(f, v.AssetID))
			if q.AudioProxied(f) {
				wanted = append(wanted, FileRequest(AudioProxyRecipe, f, v.AssetID))
			}
		}
		if HasGrid(f) {
			wanted = append(wanted, FileRequest(GridRecipe, f, v.AssetID))
		}
	}
	thumb, ok, err := q.thumbnail(ctx, v, versionFiles, 0)
	if err != nil {
		return err
	}
	if ok {
		thumb.Priority = priorities[thumb.Recipe] // a video's at 5, so it does not wait behind other versions' filmstrips
		wanted = append(wanted, thumb)
	}
	if err := q.RequestAll(ctx, q.made(wanted)); err != nil {
		return fmt.Errorf("queueing the thumbnails and previews of version %s: %w", versionID, err)
	}
	return nil
}

// StoredFiles are the files of version versionID whose bytes Spiffa holds,
// which its derived files and pictures are made of: the one listing of a
// version's files for them (a purged or missing file has none).
func StoredFiles(ctx context.Context, st *store.Store, versionID string) ([]store.File, error) {
	versionFiles, err := st.Files(ctx, versionID)
	return slices.DeleteFunc(versionFiles, func(f store.File) bool { return f.Hash == "" }), err
}

// made are the requests of recipes the queue makes.
func (q *Queue) made(requests []Request) []Request {
	return slices.DeleteFunc(requests, func(r Request) bool {
		_, makes := q.byName[r.Recipe]
		return !makes
	})
}

// Thumbnailed is the file of a version's stored files (StoredFiles), of an
// asset of kind, whose thumbnail the asset list shows, and the recipe that
// makes it: the first render:* or image picture (ThumbRecipe), else the
// first video of the role video (VideoThumbRecipe), else the model
// (ModelThumbRecipe), else a scene's first draw list, its map
// (SceneMapRecipe); false for none. It is the one choice of a version's
// picture.
func Thumbnailed(kind string, versionFiles []store.File) (store.File, string, bool) {
	for _, f := range versionFiles {
		if (f.Role == "image" || strings.HasPrefix(f.Role, "render:")) && slices.Contains(thumbnailed, f.MIME) {
			return f, ThumbRecipe, true
		}
	}
	for _, f := range versionFiles {
		if f.Role == "video" && IsVideo(f) {
			return f, VideoThumbRecipe, true
		}
	}
	for _, f := range versionFiles {
		if f.Role == "model" && IsModel(f) {
			return f, ModelThumbRecipe, true
		}
	}
	if kind == "scene" {
		if i := slices.IndexFunc(versionFiles, IsDrawList); i >= 0 {
			return versionFiles[i], SceneMapRecipe, true
		}
	}
	return store.File{}, "", false
}

// thumbnail is the request, at priority, of the thumbnail of version v,
// whose files are versionFiles (Thumbnailed), or false for none: a version
// that is never an asset's latest, a draft or a withdrawn one, gets none,
// and a model with a light copy (ViewCopied) none until the copy is made,
// which it is then drawn from (Picture.Copy); its copy's end asks for it
// (afterViewCopy). A model's and a scene's map are drawn by Spiffa's viewer,
// the version's address keyed by the version alone (Picture,
// ScenePicture).
func (q *Queue) thumbnail(ctx context.Context, v store.Version, versionFiles []store.File, priority int) (Request, bool, error) {
	if v.Draft || v.Withdrawn != "" {
		return Request{}, false, nil
	}
	asset, err := q.st.AssetByID(ctx, v.AssetID)
	if err != nil {
		return Request{}, false, err
	}
	f, recipe, ok := Thumbnailed(asset.Kind, versionFiles)
	if !ok {
		return Request{}, false, nil
	}
	r := Request{Source: f.Hash, Recipe: recipe, Priority: priority, AssetID: v.AssetID, VersionID: v.ID}
	switch recipe {
	case ThumbRecipe, VideoThumbRecipe:
		return r, true, nil
	case SceneMapRecipe:
		r.Params = ScenePicture{Handle: asset.Handle, Slug: asset.Slug, N: v.Number, Role: f.Role, Size: sceneMapSize}
		return r, true, nil
	}
	copied := q.ViewCopied(f)
	if copied {
		made, err := q.st.NewestDone(ctx, f.Hash, ViewCopyRecipe)
		if err != nil || made == nil {
			return Request{}, false, err
		}
	}
	r.Params = Picture{Handle: asset.Handle, Slug: asset.Slug, N: v.Number, Role: f.Role, Size: modelThumbSize, Copy: copied}
	return r, true, nil
}

// afterViewCopy asks for the thumbnail of the version that asked for a
// light copy just made, d, which it waited for (thumbnail): at the copy's
// priority when that is a backfill's, so it stays quiet. A failure is
// logged; the next start's Backfill asks again.
func (q *Queue) afterViewCopy(ctx context.Context, d store.Derivative) {
	if d.VersionID == "" {
		return
	}
	err := func() error {
		v, err := q.st.VersionByID(ctx, d.VersionID)
		if err != nil {
			return err
		}
		versionFiles, err := StoredFiles(ctx, q.st, v.ID)
		if err != nil {
			return err
		}
		r, ok, err := q.thumbnail(ctx, v, versionFiles, min(d.Priority, 0))
		if err != nil || !ok {
			return err
		}
		_, err = q.Request(ctx, r)
		return err
	}()
	if err != nil && ctx.Err() == nil {
		log.Printf("asking for the thumbnail of version %s once its light copy was made: %v", d.VersionID, err)
	}
}

// afterProxy asks for the filmstrip of a video's proxy just made, d, whose
// file is proxy (FilmstripRecipe), for whoever asked for the proxy: at the
// proxy's priority when that is a backfill's, so it stays quiet. A failure
// is logged; the next read of the version asks again.
func (q *Queue) afterProxy(ctx context.Context, d store.Derivative, proxy files.Blob) {
	if _, makes := q.byName[FilmstripRecipe]; !makes {
		return
	}
	r := Request{Source: proxy.Hash, Recipe: FilmstripRecipe, Priority: priorities[FilmstripRecipe], AssetID: d.AssetID, VersionID: d.VersionID}
	if d.Priority < 0 {
		r = backfill(r)
	}
	if _, err := q.Request(ctx, r); err != nil && ctx.Err() == nil {
		log.Printf("asking for the filmstrip of %s once its proxy was made: %v", d.Source, err)
	}
}

// backfillPriority is a backfill's: below 0, so what it queues emits no
// events and goes after everything else.
const backfillPriority = -10

// Backfill queues, at start, what the latest version of each asset in the
// list lacks, at backfill priority, in one write: its thumbnail
// (thumbnail), and the stats of its models; a model whose thumbnail waits
// for its light copy gets the copy asked for too. What is queued, made or
// failed already keeps its row. The asset list shows the thumbnails once
// they are made, on its next read.
func (q *Queue) Backfill(ctx context.Context) error {
	assets, err := q.st.ListAssets(ctx, store.AssetFilter{})
	if err != nil {
		return err
	}
	var wanted []Request
	for _, a := range assets {
		if a.Latest == nil {
			continue
		}
		versionFiles, err := StoredFiles(ctx, q.st, a.Latest.ID)
		if err != nil {
			return err
		}
		for _, f := range versionFiles {
			if IsModel(f) {
				wanted = append(wanted, backfill(FileRequest(StatsRecipe, f, a.ID)))
			}
		}
		if f, recipe, ok := Thumbnailed(a.Kind, versionFiles); ok && recipe == ModelThumbRecipe && q.ViewCopied(f) {
			wanted = append(wanted, backfill(FileRequest(ViewCopyRecipe, f, a.ID)))
		}
		thumb, ok, err := q.thumbnail(ctx, *a.Latest, versionFiles, backfillPriority)
		if err != nil {
			return err
		}
		if ok {
			wanted = append(wanted, thumb)
		}
	}
	if err := q.RequestAll(ctx, q.made(wanted)); err != nil {
		return fmt.Errorf("queueing what the latest versions lack: %w", err)
	}
	return nil
}

// backfill is r at backfill priority.
func backfill(r Request) Request {
	r.Priority = backfillPriority
	return r
}
