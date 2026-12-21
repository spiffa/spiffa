package derive

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/derive/derivetest"
	"github.com/spiffa/spiffa/internal/media"
	"github.com/spiffa/spiffa/internal/store"
	"github.com/spiffa/spiffa/internal/testenv"
)

// mediaFixture is the path of a media-fixtures.mjs file.
func mediaFixture(t *testing.T, name string) string {
	t.Helper()
	return filepath.Join(derivetest.MediaFixtures(t), name)
}

// configIn is the config of a server whose home is home, with this
// checkout's derive tools, the test cache, and the local machine's ffmpeg
// unless the test set SPIFFA_FFMPEG.
func configIn(t *testing.T, home string) config.Config {
	t.Helper()
	t.Setenv("SPIFFA_HOME", home)
	t.Setenv("SPIFFA_CACHE", testCache)
	t.Setenv("SPIFFA_DERIVE", derivetest.Dir())
	cfg, err := config.Load("test")
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

// mediaQueue is a queue of Spiffa's recipes in a new home, with the tools of
// configIn, working lanes; start runs it.
func mediaQueue(t *testing.T, lanes ...string) (home, *Queue) {
	t.Helper()
	h := newHome(t)
	cfg := configIn(t, h.dir)
	tools := ToolsFor(cfg)
	tools.Lanes = lanes
	return h, New(h.st, h.fs, tools, Recipes(cfg)...)
}

// store records the file at path as a blob, named as the file, and
// returns its hash.
func (h home) store(t *testing.T, path string) string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	b, err := h.fs.IngestReader(t.Context(), f, filepath.Base(path), 1<<30)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.st.Write(t.Context(), func(tx *store.Tx) error { return tx.AddBlob(b) }); err != nil {
		t.Fatal(err)
	}
	return b.Hash
}

// ended waits up to two minutes, for ffmpeg on a busy machine, for the
// row of k to be done or failed, and answers it.
func (h home) ended(t *testing.T, k store.DerivativeKey) store.Derivative {
	t.Helper()
	for until := time.Now().Add(2 * time.Minute); ; time.Sleep(50 * time.Millisecond) {
		if d := h.derivative(t, k); d.State == "done" || d.State == "failed" {
			return d
		}
		if time.Now().After(until) {
			t.Fatalf("waited two minutes for %s of %s", k.Recipe, k.Source)
		}
	}
}

// makeWith runs a recipe on the file at source with params, as a job of
// the queue does, and returns what it made and its bytes.
func makeWith(t *testing.T, recipe, source string, params any) (Result, []byte) {
	t.Helper()
	_, canonical, err := store.ParamsHash(params)
	if err != nil {
		t.Fatal(err)
	}
	j := Job{Derivative: store.Derivative{Params: canonical}, SourcePath: source, Dir: t.TempDir(), Tools: checkoutTools(t)}
	res, err := recipeNamed(t, recipe).Run(t.Context(), j)
	if err != nil {
		t.Fatalf("%s of %s: %v", recipe, filepath.Base(source), err)
	}
	data, err := os.ReadFile(res.Path)
	if err != nil {
		t.Fatal(err)
	}
	return res, data
}

// madeFile is makeOf's file, written where a next recipe can read it.
func madeFile(t *testing.T, recipe, source string) string {
	t.Helper()
	res, data := makeOf(t, recipe, source)
	path := filepath.Join(t.TempDir(), res.Name)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// mediaStatsOf are the media-stats of a fixture, and their JSON.
func mediaStatsOf(t *testing.T, fixture string) (media.Stats, []byte) {
	t.Helper()
	_, data := makeOf(t, MediaStatsRecipe, mediaFixture(t, fixture))
	var s media.Stats
	if err := json.Unmarshal(data, &s); err != nil {
		t.Fatalf("the media-stats of %s: %v\n%s", fixture, err, data)
	}
	return s, data
}

// probed is what ffprobe says of the file at path, with args, as JSON.
func probed(t *testing.T, path string, args ...string) map[string]any {
	t.Helper()
	cmd := exec.Command(testenv.Tool(t, "ffprobe"), append(append([]string{"-v", "error", "-of", "json"}, args...), path)...)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("ffprobe %s: %v", path, err)
	}
	var said map[string]any
	if err := json.Unmarshal(out, &said); err != nil {
		t.Fatal(err)
	}
	return said
}

// videoStream is ffprobe's first video stream of the file at path, its
// frames counted.
func videoStream(t *testing.T, path string) map[string]any {
	t.Helper()
	streams := probed(t, path, "-select_streams", "v:0", "-count_frames", "-show_streams")["streams"].([]any)
	if len(streams) != 1 {
		t.Fatalf("%s has %d video streams", path, len(streams))
	}
	return streams[0].(map[string]any)
}

// frameNumber reads the number media-fixtures.mjs draws on a frame: 8
// blocks across the top 40 rows, the most significant bit on the left,
// white a 1.
func frameNumber(t *testing.T, img image.Image) int {
	t.Helper()
	b := img.Bounds()
	n := 0
	for i := range 8 {
		x := b.Min.X + (2*i+1)*b.Dx()/16
		y := b.Min.Y + 20*b.Dy()/180
		r, g, bl, _ := img.At(x, y).RGBA()
		n = n<<1 | int(min(1, (r+g+bl)/3/0x8000))
	}
	return n
}

// frameOf is frame n of the file at path, as ffmpeg decodes it.
func frameOf(t *testing.T, path string, n int) image.Image {
	t.Helper()
	out, err := exec.Command(testenv.Tool(t, "ffmpeg"), "-nostdin", "-v", "error", "-i", path, "-vf", "select=eq(n\\,"+strconv.Itoa(n)+")",
		"-frames:v", "1", "-f", "image2pipe", "-c:v", "png", "-").Output()
	if err != nil {
		t.Fatalf("frame %d of %s: %v", n, path, err)
	}
	img, err := png.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	return img
}

// topBoxes are the types of an MP4's top-level boxes, in order.
func topBoxes(t *testing.T, path string) []string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var boxes []string
	for {
		var head [8]byte
		if _, err := io.ReadFull(f, head[:]); err != nil {
			return boxes
		}
		size := int64(binary.BigEndian.Uint32(head[:4]))
		boxes = append(boxes, string(head[4:]))
		skip := size - 8
		if size == 1 {
			var large [8]byte
			if _, err := io.ReadFull(f, large[:]); err != nil {
				t.Fatal(err)
			}
			skip = int64(binary.BigEndian.Uint64(large[:])) - 16
		}
		if size == 0 {
			return boxes
		}
		if _, err := f.Seek(skip, io.SeekCurrent); err != nil {
			t.Fatal(err)
		}
	}
}

// keyframes are the numbers of the video frames of the file at path that
// are keyframes, in display order (which is decode order without
// B-frames).
func keyframes(t *testing.T, path string) []int {
	t.Helper()
	frames := probed(t, path, "-select_streams", "v:0", "-show_entries", "frame=key_frame")["frames"].([]any)
	var keys []int
	for i, f := range frames {
		if f.(map[string]any)["key_frame"].(float64) == 1 {
			keys = append(keys, i)
		}
	}
	return keys
}

// Each lane's failures are queued again at start under that lane's new
// tools only: an ffmpeg-lane failure under an older ffmpeg is, a node
// lane's under the unchanged node tools is not; a queued row of a recipe
// no longer made fails under its lane's tools, and so stays failed at the
// next start. A job failed for want of ffmpeg (stamp "none") runs again
// once ffmpeg is found.
func TestToolStampsPerLane(t *testing.T) {
	h := newHome(t)
	failed := func(recipe, lane, stamp string) store.DerivativeKey {
		t.Helper()
		k := store.DerivativeKey{Source: h.source(t, recipe+" source"), Recipe: recipe, Rev: 1}
		err := h.st.Write(t.Context(), func(tx *store.Tx) error {
			if _, err := tx.EnqueueDerivative(store.Derivative{DerivativeKey: k, Lane: lane}); err != nil {
				return err
			}
			if _, err := tx.ClaimDerivative(lane, store.Now()); err != nil {
				return err
			}
			return tx.FailDerivative(k, "failed", stamp, 0)
		})
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	olderFFmpeg := failed("probe", "ffmpeg", "ffmpeg version 7.1")
	node := failed("stats", "gltf", "node tools 1")
	gone := request(t, New(h.st, h.fs, h.tools(), makes("gone", "ffmpeg", "x")), Request{Source: h.source(t, "gone"), Recipe: "gone"})

	tools := h.tools()
	tools.Stamps = map[string]string{"": "node tools 1", "ffmpeg": "ffmpeg version 8.0.1", "transcode": "ffmpeg version 8.0.1"}
	tools.Lanes = []string{} // the start-up writes, and no lane
	restart := func() {
		New(h.st, h.fs, tools, makes("probe", "ffmpeg", "x"), makes("stats", "gltf", "x")).Run(t.Context())
	}
	restart()
	if d := h.derivative(t, olderFFmpeg); d.State != "queued" || d.Attempts != 0 {
		t.Errorf("an ffmpeg failure under an older ffmpeg = %+v, want queued again", d)
	}
	if d := h.derivative(t, node); d.State != "failed" {
		t.Errorf("a node failure under the same node tools = %+v, want failed still", d)
	}
	if d := h.derivative(t, gone.DerivativeKey); d.State != "failed" || d.ToolVersion != "ffmpeg version 8.0.1" {
		t.Errorf("a queued ffmpeg row no longer made = %+v, want failed under the ffmpeg stamp", d)
	}
	restart()
	if d := h.derivative(t, gone.DerivativeKey); d.State != "failed" {
		t.Errorf("the row no longer made after a second start = %+v, want failed still", d)
	}

	// without ffmpeg the job fails under the stamp none; found, it runs
	// again (the fixtures are made with it first)
	video := mediaFixture(t, "count-24.mp4")
	t.Setenv("SPIFFA_FFMPEG", filepath.Join(t.TempDir(), "ffmpeg"))
	cfg := configIn(t, h.dir)
	if got := ToolsFor(cfg).StampOf("ffmpeg"); got != "none" {
		t.Errorf("the ffmpeg lane's stamp without ffmpeg = %q, want none", got)
	}
	without := ToolsFor(cfg)
	without.Lanes = []string{"ffmpeg"}
	q := New(h.st, h.fs, without, Recipes(cfg)...)
	stats := request(t, q, Request{Source: h.store(t, video), Recipe: MediaStatsRecipe})
	stop := start(t, q)
	if d := h.ended(t, stats.DerivativeKey); d.State != "failed" || d.ToolVersion != "none" {
		t.Fatalf("media-stats without ffmpeg = %+v, want failed under none", d)
	}
	stop()
	t.Setenv("SPIFFA_FFMPEG", "")
	found := ToolsFor(configIn(t, h.dir))
	if stamp := found.StampOf("transcode"); !strings.HasPrefix(stamp, "ffmpeg version ") || stamp != found.StampOf("ffmpeg") {
		t.Errorf("the ffmpeg lanes' stamps = %q and %q, want ffmpeg's first -version line", stamp, found.StampOf("ffmpeg"))
	}
	if found.StampOf("gltf") != found.StampOf("") || found.StampOf("gltf") == found.StampOf("ffmpeg") {
		t.Errorf("the node lanes' stamp = %q, want the node tools'", found.StampOf("gltf"))
	}
	found.Lanes = []string{}
	New(h.st, h.fs, found, Recipes(cfg)...).Run(t.Context())
	if d := h.derivative(t, stats.DerivativeKey); d.State != "queued" {
		t.Errorf("media-stats once ffmpeg is found = %+v, want queued again", d)
	}
}

// Tools that Load found nowhere are told with what to do: ffmpeg first,
// then ffprobe, and node, whose jobs are made once there is one.
func TestFFmpegMissingSaysWhat(t *testing.T) {
	here := filepath.Join(t.TempDir(), "ffmpeg")
	if err := os.WriteFile(here, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	for want, tools := range map[string]Tools{
		"ffmpeg is not installed: put it on the PATH or set SPIFFA_FFMPEG, then run spiffa setup":   {},
		"ffprobe is not installed: put it on the PATH or set SPIFFA_FFPROBE, then run spiffa setup": {FFmpeg: here},
	} {
		if _, err := ProbeMedia(t.Context(), tools, "x.mp4"); err == nil || err.Error() != want || isTransient(err) {
			t.Errorf("probing with %+v: %v, want %q", tools, err, want)
		}
	}
	if got := FFmpegStamp(""); got != "none" {
		t.Errorf("the stamp of no ffmpeg is %q, want none", got)
	}

	cfg := configIn(t, t.TempDir())
	cfg.Node = ""
	tools := ToolsFor(cfg)
	if err := tools.installed(); err == nil || err.Error() != "Node.js 20.9 or later is not installed: put it on the PATH or set SPIFFA_NODE, then run spiffa setup" {
		t.Errorf("the node tools without node: %v", err)
	}
	if got := tools.StampOf(""); got != "none" {
		t.Errorf("the stamp of the node tools without node is %q, want none", got)
	}
}

// Without ffmpeg at SPIFFA_FFMPEG, every ffmpeg job fails at once, saying
// where it looked, and is not tried again; a SPIFFA_FFMPEG that is not an
// absolute path is refused.
func TestMissingFFmpegIsClearError(t *testing.T) {
	video := mediaFixture(t, "count-24.mp4") // made with ffmpeg
	nowhere := filepath.Join(t.TempDir(), "nowhere")
	t.Setenv("SPIFFA_FFMPEG", nowhere)
	h, q := mediaQueue(t, "ffmpeg", "transcode")
	src := h.store(t, video)
	var asked []store.Derivative
	for _, recipe := range []string{MediaStatsRecipe, ProxyRecipe, FrameHashRecipe, VideoThumbRecipe} {
		asked = append(asked, request(t, q, Request{Source: src, Recipe: recipe}))
	}
	start(t, q)
	for _, d := range asked {
		if got := h.ended(t, d.DerivativeKey); got.State != "failed" || got.Error != "ffmpeg not found at "+nowhere+" (SPIFFA_FFMPEG)" ||
			got.Attempts != 1 || got.NotBefore != "" {
			t.Errorf("%s without ffmpeg = %+v, want failed for good, once, saying where ffmpeg was looked for", d.Recipe, got)
		}
	}

	t.Setenv("SPIFFA_FFMPEG", "ffmpeg")
	if _, err := config.Load("test"); err == nil || err.Error() != "SPIFFA_FFMPEG is not an absolute path: ffmpeg" {
		t.Errorf("SPIFFA_FFMPEG=ffmpeg: %v, want refused", err)
	}
}

// A video's stats: its review rate, size and sound; none for a video
// without sound; a phone video's turn.
func TestMediaStatsVideo(t *testing.T) {
	s, _ := mediaStatsOf(t, "count-24.mp4")
	if s.SpiffaMedia != 1 || math.Abs(s.Duration-4) > 0.05 || s.Video == nil || s.Video.Rate != (media.Rate{Num: 24, Den: 1}) || s.Video.VFR ||
		s.Video.Width != 320 || s.Video.Height != 180 || s.Video.Codec != "h264" || s.Video.HDR || s.Audio == nil ||
		s.Audio.Rate != 48000 || s.Audio.Integrated == nil {
		t.Errorf("the stats of count-24.mp4 = %+v (video %+v, audio %+v)", s, s.Video, s.Audio)
	}
	if _, data := mediaStatsOf(t, "count-24-noaudio.mp4"); !bytes.Contains(data, []byte(`"audio":null`)) {
		t.Errorf("the stats of a video without sound = %s, want audio null", data)
	}
	if s, _ := mediaStatsOf(t, "rotated.mov"); s.Video == nil || s.Video.Rotation != 90 {
		t.Errorf("the stats of rotated.mov = %+v, want rotation 90", s.Video)
	}
}

// A proxy is constant-rate H.264 without B-frames, every frame of its
// source, a keyframe every proxyGOP frames, and its index before its
// samples, so a browser plays it from its start.
func TestProxyIsCFRWithoutBFrames(t *testing.T) {
	proxy := madeFile(t, ProxyRecipe, mediaFixture(t, "count-24-bf.mp4"))
	v := videoStream(t, proxy)
	if v["codec_name"] != "h264" || v["has_b_frames"] != float64(0) || v["nb_read_frames"] != "96" || v["r_frame_rate"] != "24/1" ||
		v["avg_frame_rate"] != "24/1" || v["pix_fmt"] != "yuv420p" {
		t.Errorf("the proxy's video = %v, want 96 frames of CFR H.264 yuv420p without B-frames", v)
	}
	var want []int
	for n := 0; n < 96; n += proxyGOP {
		want = append(want, n)
	}
	if got := keyframes(t, proxy); !slices.Equal(got, want) {
		t.Errorf("the proxy's keyframes = %v, want %v", got, want)
	}
	boxes := topBoxes(t, proxy)
	if moov, mdat := slices.Index(boxes, "moov"), slices.Index(boxes, "mdat"); moov < 0 || mdat < 0 || moov > mdat {
		t.Errorf("the proxy's boxes = %v, want moov before mdat", boxes)
	}
}

// Frame n of a proxy, as video-frame cuts it, is frame n of its source.
func TestProxyFrameNumbersMatchSource(t *testing.T) {
	proxy := madeFile(t, ProxyRecipe, mediaFixture(t, "count-24.mp4"))
	for _, n := range []int{0, 30, 95} {
		res, data := makeWith(t, FrameRecipe, proxy, Frame{Frame: n, Width: 320})
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("frame %d: %v", n, err)
		}
		if got := frameNumber(t, img); got != n || img.Bounds().Dx() != 320 || img.Bounds().Dy() != 180 || res.Name != "frame.png" {
			t.Errorf("video-frame %d reads %d (%v, %s), want frame %d at 320 × 180", n, got, img.Bounds(), res.Name, n)
		}
	}
	if s := frameSeek(1, media.Rate{Num: 30000, Den: 1001}); s != "0.033366" {
		t.Errorf("the seek to frame 1 at 29.97 = %s, want whole microseconds rounded down", s)
	}
}

// A ProRes and an HLG source both get H.264 yuv420p proxies; the HLG's
// stats say it is HDR.
func TestProxyOfProResAndHLG(t *testing.T) {
	for _, fixture := range []string{"prores.mov", "hlg.mp4"} {
		v := videoStream(t, madeFile(t, ProxyRecipe, mediaFixture(t, fixture)))
		if v["codec_name"] != "h264" || v["pix_fmt"] != "yuv420p" || v["nb_read_frames"] != "24" {
			t.Errorf("the proxy of %s = %v, want 24 frames of H.264 yuv420p", fixture, v)
		}
	}
	if s, _ := mediaStatsOf(t, "hlg.mp4"); s.Video == nil || !s.Video.HDR || s.Video.Transfer != "arib-std-b67" {
		t.Errorf("the stats of hlg.mp4 = %+v, want HDR", s.Video)
	}
	if s, _ := mediaStatsOf(t, "prores.mov"); s.Video == nil || s.Video.HDR || s.Video.Codec != "prores" {
		t.Errorf("the stats of prores.mov = %+v, want SDR ProRes", s.Video)
	}
}

// An ffmpeg that cannot read HDR, as Homebrew's, says what to install instead.
func TestHDRNeedsAnotherFFmpeg(t *testing.T) {
	testenv.SkipOnWindows(t, "fakes ffmpeg with a POSIX shell script")
	video := mediaFixture(t, "hlg.mp4")
	ffmpeg := filepath.Join(t.TempDir(), "ffmpeg")
	script := "#!/bin/sh\necho \"[AVFilterGraph @ 0x1] No such filter: 'zscale'\" >&2\nexit 8\n"
	if err := os.WriteFile(ffmpeg, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	tools := checkoutTools(t)
	tools.FFmpeg = ffmpeg
	for _, recipe := range []string{ProxyRecipe, VideoThumbRecipe} {
		_, err := recipeNamed(t, recipe).Run(t.Context(), Job{SourcePath: video, Dir: t.TempDir(), Tools: tools})
		if err == nil || !strings.Contains(err.Error(), "ffmpeg-full") || isTransient(err) {
			t.Errorf("%s of an HDR video by an ffmpeg without zimg: %v, want what to install, for good", recipe, err)
		}
	}
}

// A phone video stored on its side gets an upright proxy: its numbers
// read left to right across the top, and it says no turn of its own.
func TestProxyOfRotated(t *testing.T) {
	proxy := madeFile(t, ProxyRecipe, mediaFixture(t, "rotated.mov"))
	v := videoStream(t, proxy)
	if v["width"] != float64(320) || v["height"] != float64(180) || v["side_data_list"] != nil {
		t.Errorf("the proxy of rotated.mov = %v, want 320 × 180 with no display matrix", v)
	}
	if tags, _ := v["tags"].(map[string]any); tags["rotate"] != nil {
		t.Errorf("the proxy's tags = %v, want no rotate", tags)
	}
	for _, n := range []int{0, 5, 23} {
		if got := frameNumber(t, frameOf(t, proxy, n)); got != n {
			t.Errorf("frame %d of the proxy reads %d, want it upright", n, got)
		}
	}
}

// A corrupt video fails its stats and its proxy at once, with ffmpeg's
// reason, and neither is tried again.
func TestProxyOfCorruptFailsWithReason(t *testing.T) {
	h, q := mediaQueue(t, "ffmpeg", "transcode")
	src := h.store(t, mediaFixture(t, "corrupt.mp4"))
	stats, proxy := request(t, q, Request{Source: src, Recipe: MediaStatsRecipe}), request(t, q, Request{Source: src, Recipe: ProxyRecipe})
	start(t, q)
	for _, d := range []store.Derivative{stats, proxy} {
		if got := h.ended(t, d.DerivativeKey); got.State != "failed" || !strings.Contains(got.Error, "moov atom not found") || got.Attempts != 1 ||
			got.NotBefore != "" {
			t.Errorf("%s of corrupt.mp4 = %+v, want failed for good with ffmpeg's reason", d.Recipe, got)
		}
	}
}

// A variable-rate video is renumbered at its review rate: its proxy has
// as many frames as its frame hashes, at 29.97.
func TestProxyOfVFRRenumbers(t *testing.T) {
	s, _ := mediaStatsOf(t, "vfr.mp4")
	if s.Video == nil || s.Video.Rate != (media.Rate{Num: 30000, Den: 1001}) || !s.Video.VFR {
		t.Fatalf("the stats of vfr.mp4 = %+v, want 30000/1001, vfr", s.Video)
	}
	v := videoStream(t, madeFile(t, ProxyRecipe, mediaFixture(t, "vfr.mp4")))
	_, hashes := makeOf(t, FrameHashRecipe, mediaFixture(t, "vfr.mp4"))
	lines := strings.Count(string(hashes), "\n")
	if v["r_frame_rate"] != "30000/1001" || v["nb_read_frames"] != strconv.Itoa(lines) || lines < 100 {
		t.Errorf("the proxy of vfr.mp4 = %v with %d frame hashes, want one frame per hash at 29.97", v, lines)
	}
}

var md5Line = regexp.MustCompile(`^[0-9a-f]{32}$`)

// hashesOf are the frame hashes video-framehash makes of a fixture.
func hashesOf(t *testing.T, fixture string) []string {
	t.Helper()
	res, data := makeOf(t, FrameHashRecipe, mediaFixture(t, fixture))
	if res.Name != "framehash.txt" || !strings.HasPrefix(res.ToolVersion, "ffmpeg version ") {
		t.Errorf("the frame hashes of %s = %+v, want framehash.txt by ffmpeg", fixture, res)
	}
	var lines []string
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		if !md5Line.MatchString(sc.Text()) {
			t.Fatalf("a frame hash of %s is %q", fixture, sc.Text())
		}
		lines = append(lines, sc.Text())
	}
	return lines
}

// Frame hashes are the original's decoded frames: one edited frame
// changes one line, and 12 frames trimmed off the start leave the rest.
func TestFrameHashesFromOriginal(t *testing.T) {
	count, edit, trim := hashesOf(t, "count-24.mp4"), hashesOf(t, "count-24-edit.mp4"), hashesOf(t, "count-24-trim.mp4")
	if len(count) != 96 || len(edit) != 96 {
		t.Fatalf("%d and %d frame hashes, want 96", len(count), len(edit))
	}
	for i := range count {
		if (count[i] != edit[i]) != (i == 30) {
			t.Errorf("line %d: %s and %s, want only line 30 to differ", i, count[i], edit[i])
		}
	}
	if !slices.Equal(trim, count[12:]) {
		t.Errorf("the trimmed video's hashes = %d lines, want lines 12-95 of the whole", len(trim))
	}
}

// A filmstrip is 64 tiles of 160 px in one JPEG; a video's thumbnail is a
// JPEG within 256 × 256, made from the original with the transcode lane
// off, and upright for a phone video.
func TestFilmstripAndThumb(t *testing.T) {
	proxy := madeFile(t, ProxyRecipe, mediaFixture(t, "count-24.mp4"))
	res, data := makeOf(t, FilmstripRecipe, proxy)
	strip, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil || strip.Width != 10240 || strip.Height != 90 || res.Name != "filmstrip.jpg" {
		t.Errorf("the filmstrip = %+v (%v, %+v), want a 10240 × 90 JPEG", strip, err, res)
	}

	h, q := mediaQueue(t, "ffmpeg")
	thumbs := map[string]store.Derivative{}
	for _, fixture := range []string{"count-24.mp4", "rotated.mov"} {
		thumbs[fixture] = request(t, q, Request{Source: h.store(t, mediaFixture(t, fixture)), Recipe: VideoThumbRecipe})
	}
	start(t, q)
	for fixture, d := range thumbs {
		d = h.ended(t, d.DerivativeKey)
		if d.State != "done" {
			t.Fatalf("the thumbnail of %s = %+v", fixture, d)
		}
		f, err := h.fs.Open(d.Output)
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := jpeg.DecodeConfig(f)
		f.Close()
		if err != nil || cfg.Width > 256 || cfg.Height > 256 || max(cfg.Width, cfg.Height) != 256 || cfg.Width <= cfg.Height {
			t.Errorf("the thumbnail of %s = %+v (%v), want a wide JPEG 256 px on its long side", fixture, cfg, err)
		}
	}
}

// A version's thumbnail is its picture before its video, and its first
// video file of the role video before its model.
func TestThumbnailedVideo(t *testing.T) {
	picture := store.File{Role: "image", Name: "poster.png", MIME: "image/png", Hash: "p"}
	video := store.File{Role: "video", Name: "clip.mp4", MIME: "video/mp4", Hash: "v"}
	model := store.File{Role: "model", Name: "box.glb", MIME: "model/gltf-binary", Hash: "m"}
	reference := store.File{Role: "reference", Name: "ref.mp4", MIME: "video/mp4", Hash: "r"}
	for _, c := range []struct {
		name   string
		files  []store.File
		hash   string
		recipe string
	}{
		{"a picture and a video", []store.File{video, picture}, "p", ThumbRecipe},
		{"a video alone", []store.File{video}, "v", VideoThumbRecipe},
		{"a video and a model", []store.File{model, video}, "v", VideoThumbRecipe},
		{"a reference video alone", []store.File{reference}, "", ""},
	} {
		f, recipe, ok := Thumbnailed("video", c.files)
		if f.Hash != c.hash || recipe != c.recipe || ok != (c.hash != "") {
			t.Errorf("%s: Thumbnailed = %s, %s, %v; want %q by %q", c.name, f.Hash, recipe, ok, c.hash, c.recipe)
		}
	}
}
