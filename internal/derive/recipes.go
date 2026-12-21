package derive

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/layout"
)

// The derived files Spiffa makes, by their recipes' names.
const (
	// StatsRecipe is a model's stats JSON (derive/stats.mjs).
	StatsRecipe = "model-stats"
	// ViewCopyRecipe is a model's light copy: every triangle, positions
	// exact, textures at most 2048 px (derive/viewcopy.mjs).
	ViewCopyRecipe = "model-viewcopy"
	// ThumbRecipe is a picture's thumbnail (derive/thumb.mjs).
	ThumbRecipe = "image-thumb"
	// TilesRecipe is a picture's zoom tiles, its Deep Zoom pyramid in one
	// zip (derive/tiles.mjs), for a picture that needs them (NeedsTiles).
	TilesRecipe = "image-tiles"
	// RegionRecipe is a part of a picture cut from its master
	// (derive/region.mjs), as its params (Region) say: a cell of raw
	// samples for the 2D viewer's readout, or a PNG crop.
	RegionRecipe = "image-region"
	// GridRecipe is a picture's placement grid (derive/grid.mjs): the
	// picture fitted inside 512 × 512 as 8-bit RGBA samples, which the
	// placement of notes on pictures compares across versions.
	GridRecipe = "image-grid"
	// GzipRecipe is a text file's gzip twin, served to a client that takes
	// gzip (files.Gzip).
	GzipRecipe = "gzip"
	// ModelThumbRecipe is a model's thumbnail, and ModelShotRecipe the
	// picture of a note that has none, from the note's camera: Spiffa's
	// viewer drawing the model in plain Three.js (derive/shot.mjs), never
	// in a render profile's look, which only the owner's browser draws.
	ModelThumbRecipe = "model-thumb"
	ModelShotRecipe  = "model-shot"
	// SceneMapRecipe is a scene's thumbnail, the map of its draw list, and
	// SceneShotRecipe the picture of a scene note that has none, from the
	// note's camera: Spiffa's scene viewer drawing the version
	// (ScenePicture).
	SceneMapRecipe  = "scene-map"
	SceneShotRecipe = "scene-shot"
	// MediaStatsRecipe is a video's or a sound's stats JSON (media.Stats):
	// its streams, a video's review rate, a sound's loudness.
	MediaStatsRecipe = "media-stats"
	// ProxyRecipe is a video's proxy, the MP4 every listener plays and
	// every frame comes from; FrameHashRecipe the MD5 of each of the
	// original's frames on the proxy's timeline, which places notes.
	ProxyRecipe     = "video-proxy"
	FrameHashRecipe = "video-framehash"
	// FilmstripRecipe is a video's filmstrip, cut from its proxy;
	// VideoThumbRecipe its thumbnail, from the original; FrameRecipe a
	// frame of its proxy (Frame).
	FilmstripRecipe  = "video-filmstrip"
	VideoThumbRecipe = "video-thumb"
	FrameRecipe      = "video-frame"
	// AudioPeaksRecipe is a sound's waveform, or a video's sound track's
	// (media.Peaks); SpectrogramRecipe a tile of its spectrogram
	// (Spectrogram); AudioProxyRecipe a sound's light copy, a FLAC proxy
	// (AudioProxied); AudioShotRecipe a sound's picture of a range, for
	// agents (AudioShot).
	AudioPeaksRecipe  = "audio-peaks"
	SpectrogramRecipe = "audio-spectrogram"
	AudioProxyRecipe  = "audio-proxy"
	AudioShotRecipe   = "audio-shot"
)

// thumbSize is the most a picture's thumbnail's sides measure, in pixels;
// modelThumbSize, sceneMapSize and ShotSize are the sizes of the viewer's
// pictures (Picture.Size, ScenePicture.Size): a model's thumbnail, a
// scene's, and a note's shot.
const (
	thumbSize      = 256
	modelThumbSize = "256x256"
	sceneMapSize   = "512x512"
	ShotSize       = "800x600"
)

// pictureTimeout is how long a picture of the viewer may take; shot.mjs
// gives up pictureSlack before it, to say why.
const pictureTimeout, pictureSlack = 2 * time.Minute, 10 * time.Second

// browserLane is the lane of the viewer's pictures (pictureRecipe).
const browserLane = "browser"

// Recipes are the derived files Spiffa makes: by the pinned node tools
// (Tools.DeriveDir) in the lanes gltf, image, vips and browser, by ffmpeg
// in the lanes ffmpeg and transcode, and a text file's gzip twin in Spiffa,
// in the lane gzip, which is quiet: no page waits for it.
func Recipes(cfg config.Config) []Recipe {
	stats := nodeRecipe(StatsRecipe, "gltf", time.Minute, "stats.mjs", "stats.json")
	stats.Rev = 2 // each mesh's materials and GPU bytes, each material's textures
	tiles := nodeRecipe(TilesRecipe, "vips", 10*time.Minute, "tiles.mjs", "tiles.zip")
	tiles.Rev = UprightRev
	grid := nodeRecipe(GridRecipe, "image", 2*time.Minute, "grid.mjs", "grid.raw")
	grid.Rev = UprightRev
	return []Recipe{
		stats,
		nodeRecipe(ViewCopyRecipe, "gltf", 5*time.Minute, "viewcopy.mjs", "view.glb"),
		nodeRecipe(ThumbRecipe, "image", time.Minute, "thumb.mjs", "thumb.webp", strconv.Itoa(thumbSize)),
		tiles,
		regionRecipe(),
		grid,
		pictureRecipe[Picture](ModelThumbRecipe),
		pictureRecipe[Picture](ModelShotRecipe),
		pictureRecipe[ScenePicture](SceneMapRecipe),
		pictureRecipe[ScenePicture](SceneShotRecipe),
		{Name: GzipRecipe, Rev: 1, Lane: "gzip", Timeout: time.Minute, Quiet: true, Run: gzipTwin},
		{Name: MediaStatsRecipe, Rev: 1, Lane: FFmpegLane, Timeout: 10 * time.Minute, Run: mediaStats},
		{Name: ProxyRecipe, Rev: 2, Lane: TranscodeLane, Timeout: time.Hour, Run: videoProxy},
		{Name: FrameHashRecipe, Rev: 1, Lane: TranscodeLane, Timeout: 30 * time.Minute, Run: frameHashes},
		{Name: FilmstripRecipe, Rev: 1, Lane: FFmpegLane, Timeout: 2 * time.Minute, Run: filmstrip},
		{Name: VideoThumbRecipe, Rev: 1, Lane: FFmpegLane, Timeout: 2 * time.Minute, Run: videoThumb},
		{Name: FrameRecipe, Rev: 1, Lane: FFmpegLane, Timeout: time.Minute, Run: videoFrame},
		{Name: AudioPeaksRecipe, Rev: 1, Lane: FFmpegLane, Timeout: 10 * time.Minute, Run: audioPeaks},
		{Name: SpectrogramRecipe, Rev: 2, Lane: FFmpegLane, Timeout: time.Minute, Run: audioSpectrogram},
		{Name: AudioProxyRecipe, Rev: 1, Lane: TranscodeLane, Timeout: 10 * time.Minute, Run: audioProxy},
		{Name: AudioShotRecipe, Rev: 2, Lane: FFmpegLane, Timeout: time.Minute, Run: audioShot},
		audioCompareRecipe(),
	}
}

// UprightRev is the rev of a picture's zoom tiles, placement grid and
// regions since they are cut from the picture turned upright as its EXIF
// orientation says, as its thumbnail always was: rev 1 cut them as
// stored, so a phone photo's were sideways, and they are made again.
const UprightRev = 2

// UprightRecipes are the recipes UprightRev turned upright.
var UprightRecipes = []string{TilesRecipe, GridRecipe, RegionRecipe}

// nodeRecipe is a recipe that runs `node <script> <source> <out> <args>` of
// the derive tools (runScript).
func nodeRecipe(name, lane string, timeout time.Duration, script, out string, args ...string) Recipe {
	return Recipe{Name: name, Rev: 1, Lane: lane, Timeout: timeout, Run: func(ctx context.Context, j Job) (Result, error) {
		return runScript(ctx, j, j.ExecOptions(), script, out, func(path string) []string {
			return append([]string{j.SourcePath, path}, args...)
		})
	}}
}

// cannotStart is the exit status by which a script of the node tools says that
// a tool could not start, whatever kept it from that: a package or one of its
// libraries that Node.js does not load, or the headless shell (start.mjs,
// tool.mjs).
const cannotStart = 69

// runScript runs `node <script> <args>` of the derive tools with o, args
// given the path of out in the job's folder, which the script writes; it
// says on stdout which tools made it ({"tool": …}). One that could not start
// (cannotStart) is a missingTool.
func runScript(ctx context.Context, j Job, o ExecOptions, script, out string, args func(path string) []string) (Result, error) {
	if err := j.Tools.installed(); err != nil {
		return Result{}, err
	}
	path := filepath.Join(j.Dir, out)
	said, err := Exec(ctx, o, j.Tools.Node, append([]string{filepath.Join(j.Tools.DeriveDir, "start.mjs"), script}, args(path)...)...)
	if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.ExitCode() == cannotStart {
		err = missingTool{err}
	}
	if err != nil {
		return Result{}, err
	}
	return Result{Path: path, Name: out, ToolVersion: toolOf(said)}, nil
}

// Region is what a part of a picture is cut as, its derived file's params
// (region.mjs): Px, [x, y, w, h] in the picture's pixels from its top left,
// inside it; resized to Long px on its long side, or at its native size for
// 0; as Format, png or raw (SPIFPX1 samples).
type Region struct {
	Px     [4]int `json:"px"`
	Long   int    `json:"long"`
	Format string `json:"format"`
}

// regionRecipe cuts a Region (RegionRecipe) in the lane image with
// region.mjs, as region.png or region.raw.
func regionRecipe() Recipe {
	return Recipe{Name: RegionRecipe, Rev: UprightRev, Lane: "image", Timeout: time.Minute, Run: func(ctx context.Context, j Job) (Result, error) {
		var p Region
		if err := json.Unmarshal(j.Derivative.Params, &p); err != nil {
			return Result{}, fmt.Errorf("the region's params %s: %w", j.Derivative.Params, err)
		}
		if p.Format != "png" && p.Format != "raw" {
			return Result{}, fmt.Errorf("the region's format %q: Spiffa cuts png or raw", p.Format)
		}
		return runScript(ctx, j, j.ExecOptions(), "region.mjs", "region."+p.Format, func(path string) []string {
			return []string{j.SourcePath, path, string(j.Derivative.Params)}
		})
	}}
}

// Picture is what a picture of Spiffa's viewer shows, its derived file's
// params: version N of the asset Slug in the project whose handle is Handle
// ("" for none), its file of Role, at Size (WxH), from that file's light
// copy when Copy is set (a model over ViewCopyMin, so SwiftShader never
// loads the original). A thumbnail has the viewer's first view, a 3/4
// view; a note's shot the note's camera (Cam, the viewer's cam: position,
// target and field of view), override view (O) and projection (Ortho).
type Picture struct {
	Handle string `json:"handle,omitempty"`
	Slug   string `json:"slug"`
	N      int    `json:"n"`
	Role   string `json:"role"`
	Size   string `json:"size"`
	Copy   bool   `json:"copy"`
	Cam    string `json:"cam,omitempty"`
	O      string `json:"o,omitempty"`
	Ortho  bool   `json:"ortho,omitempty"`
}

// URL is the picture's page on the local listener at port: the version's
// address in capture mode, drawn in plain Three.js (profile=three) whatever
// the asset's default look.
func (p Picture) URL(port int) string {
	q := url.Values{"capture": {"1"}, "size": {p.Size}, "role": {p.Role}, "profile": {"three"}}
	if p.Copy {
		q.Set("copy", "1")
	}
	if p.Cam != "" {
		q.Set("cam", p.Cam)
	}
	if p.O != "" {
		q.Set("o", p.O)
	}
	if p.Ortho {
		q.Set("ortho", "1")
	}
	return api.AssetURL(localBase(port), p.Handle, p.Slug, p.N) + "?" + q.Encode()
}

// localBase is the address of the local listener at port.
func localBase(port int) string {
	return "http://127.0.0.1:" + strconv.Itoa(port)
}

// ScenePicture is what a picture of Spiffa's scene viewer shows, its derived
// file's params: version N of the scene Slug in the project whose handle is
// Handle ("" for none), its draw list of Role, at Size (WxH). A thumbnail
// is the map, on the scene's own map camera; a note's shot is from the
// note's camera, Cam (position, target, field of view and, for one that
// keeps it, the orthographic height: the viewer's cam), in the note's
// Mode, map or 3d. Slug and N name the version, not the draw list, so two
// versions that share a draw list but not their kits get pictures of their
// own.
type ScenePicture struct {
	Handle string    `json:"handle,omitempty"`
	Slug   string    `json:"slug"`
	N      int       `json:"n"`
	Role   string    `json:"role"`
	Size   string    `json:"size"`
	Mode   string    `json:"mode,omitempty"`
	Cam    []float64 `json:"cam,omitempty"`
}

// URL is the picture's page on the local listener at port: the version's
// address in capture mode, in Map on the map camera (preset=map) for a
// picture without a camera, else in its mode from its camera. A scene
// always draws in Spiffa's own Three.js, so it names no profile.
func (p ScenePicture) URL(port int) string {
	q := url.Values{"capture": {"1"}, "size": {p.Size}, "role": {p.Role}}
	if p.Cam == nil {
		q.Set("mode", "map")
		q.Set("preset", "map")
	} else {
		words := make([]string, len(p.Cam))
		for i, v := range p.Cam {
			words[i] = strconv.FormatFloat(v, 'f', -1, 64)
		}
		q.Set("mode", p.Mode)
		q.Set("cam", strings.Join(words, ","))
	}
	return api.AssetURL(localBase(port), p.Handle, p.Slug, p.N) + "?" + q.Encode()
}

// pictureRecipe is a recipe, in the lane browser, that draws its picture
// P (the job's params: Picture or ScenePicture) with shot.mjs: the
// picture's page opened in the headless shell Tools.Chromium names, as the
// owner, and its PNG.
func pictureRecipe[P interface{ URL(port int) string }](name string) Recipe {
	return Recipe{Name: name, Rev: 1, Lane: browserLane, Timeout: pictureTimeout, Run: func(ctx context.Context, j Job) (Result, error) {
		var p P
		if err := json.Unmarshal(j.Derivative.Params, &p); err != nil {
			return Result{}, fmt.Errorf("the picture's params %s: %w", j.Derivative.Params, err)
		}
		o := j.ExecOptions()
		o.Env = append(o.Env, "SPIFFA_CHROMIUM="+j.Tools.Chromium)
		wait := strconv.FormatInt((pictureTimeout - pictureSlack).Milliseconds(), 10)
		return runScript(ctx, j, o, "shot.mjs", "picture.png", func(path string) []string { return []string{p.URL(j.Tools.Port), path, wait} })
	}}
}

// partial says that the tools in deriveDir are not this version's, and what
// to do.
func partial(deriveDir string) string {
	return "the thumbnail tools in " + deriveDir + " are not all of this version: Spiffa could not unpack them, and its log says why (spiffa status shows where); once that is mended, restart Spiffa, then retry"
}

// Installed refuses, with what to do, derive tools whose npm packages are
// not installed in deriveDir, or were installed from an older
// package-lock.json, as the Makefile judges them: npm ci writes
// node_modules/.package-lock.json last, so its time is the install's. It
// refuses too a folder whose unpacking stopped before its end, which may
// hold two releases' tools (layout.Unfinished). Such a failure is not tried
// again.
func Installed(deriveDir string) error {
	if layout.Unfinished(deriveDir) {
		return errors.New(partial(deriveDir))
	}
	packages, err := os.Stat(filepath.Join(deriveDir, "node_modules", ".package-lock.json"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err == nil {
		lock, err := os.Stat(filepath.Join(deriveDir, "package-lock.json"))
		if errors.Is(err, fs.ErrNotExist) || err == nil && !packages.ModTime().Before(lock.ModTime()) {
			return nil
		}
		if err != nil {
			return err
		}
	}
	return fmt.Errorf("the thumbnail tools in %s are missing or older than their lock file: run spiffa setup (in a checkout: make derive), then retry", deriveDir)
}

// toolOf is the tools a script says it ran with on its last line of
// stdout, {"tool": …}; "" when it says none.
func toolOf(stdout []byte) string {
	lines := bytes.Split(bytes.TrimSpace(stdout), []byte("\n"))
	var said struct {
		Tool string `json:"tool"`
	}
	if json.Unmarshal(lines[len(lines)-1], &said) != nil {
		return ""
	}
	return said.Tool
}

// gzipTwin stores the gzip of a text file (files.Gzip).
func gzipTwin(ctx context.Context, j Job) (Result, error) {
	b, err := j.Files.Gzip(ctx, j.Derivative.Source)
	return Result{Blob: b, ToolVersion: "Go " + runtime.Version() + " compress/gzip 9"}, err
}
