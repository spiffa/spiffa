package mcp_test

import (
	"bytes"
	"image"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/derive"
	"github.com/spiffa/spiffa/internal/derive/derivetest"
)

// pictureSizes are the sizes of the PNGs a tool answered with; it fails
// the test on a picture of another type.
func pictureSizes(t *testing.T, tool string, res *mcp.CallToolResult) []image.Point {
	t.Helper()
	var sizes []image.Point
	for _, picture := range images(res) {
		cfg, _, err := image.DecodeConfig(bytes.NewReader(picture.Data))
		if err != nil || picture.MIMEType != "image/png" {
			t.Fatalf("%s: a picture %s: %v", tool, picture.MIMEType, err)
		}
		sizes = append(sizes, image.Pt(cfg.Width, cfg.Height))
	}
	return sizes
}

// output is what the derived file of recipe made from source made, once
// done.
func (e *env) output(source, recipe string) string {
	e.t.Helper()
	rows, err := e.st.DerivativesOf(e.t.Context(), source, recipe)
	if err != nil {
		e.t.Fatal(err)
	}
	for _, d := range rows {
		if d.State == "done" {
			return d.Output
		}
	}
	e.t.Fatalf("no %s of %s is done: %+v", recipe, source, rows)
	return ""
}

// mediaVersion is version n of slug, with its files.
func (e *env) mediaVersion(slug string, n int) api.VersionDetail {
	e.t.Helper()
	var v api.VersionDetail
	e.owner(http.MethodGet, "/api/assets/"+slug+"/-/versions/"+strconv.Itoa(n), nil, http.StatusOK, &v)
	return v
}

// A note on frames of a video gives an agent its frames in words and
// Spiffa's frame of the playable copy: get_thread says the frame is being
// made until the copy and the frame are, then sends it, as list_threads
// does.
func TestMCPVideoThreadHasFrame(t *testing.T) {
	// the ffmpeg and transcode lanes are off: the test makes the copy and the frame
	e := newDerivingEnv(t)
	cs := e.connect("", nil)
	ok(t, cs, "publish_version", map[string]any{"project": e.dir, "asset": "clip-01", "kind": "video",
		"files": []map[string]any{{"path": e.file("clip.mp4", []byte("a video")), "role": "video"}}})
	var th api.Thread
	e.owner(http.MethodPost, "/api/assets/clip-01/-/threads", map[string]any{"body": "the jump", "fileRole": "video",
		"anchor": map[string]any{"kind": "video", "name": "clip.mp4", "frames": []int{24, 30}, "rate": []int{24, 1}, "point": []float64{0.25, 0.4}}},
		http.StatusCreated, &th)

	being := "\nFrame 24 of the playable copy, 1280 px wide: being made; get_thread shows it once it is made"
	res := call(t, cs, "get_thread", map[string]any{"id": th.ID})
	if got := textOf(res); !strings.Contains(got, "(frames 24–30 at 24 fps)") || !strings.Contains(got, being) || len(images(res)) != 0 {
		t.Errorf("get_thread before the copy is made: %d pictures:\n%s", len(images(res)), got)
	}
	video := e.mediaVersion("clip-01", 1).Files[0].Hash
	derivetest.FinishDerived(t, e.cfg.Home, video, derive.ProxyRecipe, []byte("a playable copy"))
	if got := ok(t, cs, "get_thread", map[string]any{"id": th.ID}); !strings.Contains(got, being) { // asks for the frame
		t.Errorf("get_thread before the frame is made:\n%s", got)
	}
	derivetest.FinishDerived(t, e.cfg.Home, e.output(video, derive.ProxyRecipe), derive.FrameRecipe, pngOf(1280, 720))

	for tool, res := range map[string]*mcp.CallToolResult{"get_thread": call(t, cs, "get_thread", map[string]any{"id": th.ID}),
		"list_threads": call(t, cs, "list_threads", map[string]any{"project": e.dir, "asset": "clip-01"})} {
		sizes := pictureSizes(t, tool, res)
		got := textOf(res)
		if len(sizes) != 1 || sizes[0] != image.Pt(1280, 720) || !strings.Contains(got, "(frames 24–30 at 24 fps)") ||
			!strings.Contains(got, "\nFrame 24 of the playable copy, 1280 px wide, shown below") {
			t.Errorf("%s once the frame is made: pictures %v:\n%s", tool, sizes, got)
		}
	}
}

// A note on a range of a sound gives an agent Spiffa's picture of the
// sound there, with the note's range and band outlined, and the sound's
// loudness on the version: each said to be in the making until it is made.
func TestMCPAudioThreadHasShotAndLoudness(t *testing.T) {
	// the ffmpeg lane is off: the test makes the picture and the stats
	e := newDerivingEnv(t)
	cs := e.connect("", nil)
	ok(t, cs, "publish_version", map[string]any{"project": e.dir, "asset": "sound-01", "kind": "audio",
		"files": []map[string]any{{"path": e.file("hum.wav", []byte("a sound")), "role": "audio"}}})
	var th api.Thread
	e.owner(http.MethodPost, "/api/assets/sound-01/-/threads", map[string]any{"body": "the hum", "fileRole": "audio",
		"anchor": map[string]any{"kind": "audio", "start": 1.25, "end": 3.25, "low": 200, "high": 800}}, http.StatusCreated, &th)

	res := call(t, cs, "get_thread", map[string]any{"id": th.ID})
	for _, want := range []string{"\nAt: 00:01.250–00:03.250, 200–800 Hz",
		"\nPicture of the sound from 00:01.250 to 00:03.250, the note's range and band outlined: being made; get_thread shows it once it is made",
		"\nLoudness on v1: being measured"} {
		if got := textOf(res); !strings.Contains(got, want) {
			t.Errorf("get_thread before the picture and the stats are made does not say %q:\n%s", want, got)
		}
	}
	if n := len(images(res)); n != 0 {
		t.Errorf("get_thread before the picture is made sends %d pictures", n)
	}

	sound := e.mediaVersion("sound-01", 1).Files[0].Hash
	derivetest.FinishDerived(t, e.cfg.Home, sound, derive.AudioShotRecipe, pngOf(800, 400))
	derivetest.FinishDerived(t, e.cfg.Home, sound, derive.MediaStatsRecipe, []byte(`{"spiffaMedia": 1, "duration": 4, "video": null,
		"audio": {"codec": "pcm_s16le", "rate": 48000, "channels": 2, "integrated": -14.2, "lra": 3.1, "truePeak": -1}}`))
	for tool, res := range map[string]*mcp.CallToolResult{"get_thread": call(t, cs, "get_thread", map[string]any{"id": th.ID}),
		"list_threads": call(t, cs, "list_threads", map[string]any{"project": e.dir, "asset": "sound-01"})} {
		sizes := pictureSizes(t, tool, res)
		got := textOf(res)
		if len(sizes) != 1 || sizes[0] != image.Pt(800, 400) ||
			!strings.Contains(got, "\nPicture of the sound from 00:01.250 to 00:03.250, the note's range and band outlined, shown below") ||
			!strings.Contains(got, "\nIntegrated −14.2 LUFS, true peak −1.0 dBTP on v1") {
			t.Errorf("%s once the picture and the stats are made: pictures %v:\n%s", tool, sizes, got)
		}
	}
}

// A note on frames of a video placed on a version where the same frames
// sit elsewhere says where they moved to, by their time and numbers.
func TestMCPMovedLine(t *testing.T) {
	// the transcode lane is off: the test makes the frame hashes
	e := newDerivingEnv(t)
	cs := e.connect("", nil)
	hashes := func(first, last int) []byte {
		var b strings.Builder
		for n := first; n <= last; n++ {
			b.WriteString(strings.Repeat(string(rune('a'+n%26)), 8) + string(rune('a'+n/26)) + "\n")
		}
		return []byte(b.String())
	}
	var files []api.File
	for _, content := range []string{"a video", "a video trimmed"} {
		ok(t, cs, "publish_version", map[string]any{"project": e.dir, "asset": "clip-01", "kind": "video",
			"files": []map[string]any{{"path": e.file("clip.mp4", []byte(content)), "role": "video"}}})
		files = append(files, e.mediaVersion("clip-01", len(files)+1).Files[0])
	}
	derivetest.FinishDerived(t, e.cfg.Home, files[0].Hash, derive.FrameHashRecipe, hashes(0, 95))
	derivetest.FinishDerived(t, e.cfg.Home, files[1].Hash, derive.FrameHashRecipe, hashes(12, 95))
	var th api.Thread
	e.owner(http.MethodPost, "/api/assets/clip-01/-/threads", map[string]any{"body": "the jump", "fileRole": "video", "version": 1,
		"anchor": map[string]any{"kind": "video", "name": "clip.mp4", "frames": []int{40, 50}, "rate": []int{24, 1}}}, http.StatusCreated, &th)

	if got := ok(t, cs, "get_thread", map[string]any{"id": th.ID}); !strings.Contains(got,
		"\nMoved on v2 to 00:01.167–00:01.583 (frames 28–38 at 24 fps): the same frames sit there") {
		t.Errorf("get_thread of a note on frames trimmed in front:\n%s", got)
	}
}

// A video's UI zones, which the page's guide draws, reach agents in words:
// get_thread and list_threads give them for a note on the video and for a
// general one, on the version they are placed on, and get_asset for each
// version that has them.
func TestMCPVideoUIZones(t *testing.T) {
	e := newDerivingEnv(t)
	cs := e.connect("", nil)
	zones := map[string]any{"uiZones": []map[string]any{{"name": "caption", "top": 0.8, "bottom": 0.95, "left": 0.05, "right": 0.95}}}
	ok(t, cs, "publish_version", map[string]any{"project": e.dir, "asset": "clip-01", "kind": "video",
		"files": []map[string]any{{"path": e.file("clip.mp4", []byte("a video")), "role": "video", "meta": zones}}})
	var note, general api.Thread
	e.owner(http.MethodPost, "/api/assets/clip-01/-/threads", map[string]any{"body": "the title", "fileRole": "video", "version": 1,
		"anchor": map[string]any{"kind": "video", "name": "clip.mp4", "frames": []int{24, 30}, "rate": []int{24, 1}}}, http.StatusCreated, &note)
	e.owner(http.MethodPost, "/api/assets/clip-01/-/threads", map[string]any{"body": "check the title", "version": 1}, http.StatusCreated, &general)

	words := "UI zones of video (clip.mp4) on v1, read from the project's source, as parts of the frame from its top left:\n" +
		"- caption: left 5% to right 95%, top 80% to bottom 95%"
	for _, id := range []string{note.ID, general.ID} {
		if got := ok(t, cs, "get_thread", map[string]any{"id": id}); !strings.Contains(got, "\n"+words) {
			t.Errorf("get_thread %s does not give the UI zones:\n%s", id, got)
		}
	}
	if got := ok(t, cs, "list_threads", map[string]any{"project": e.dir, "asset": "clip-01"}); strings.Count(got, words) != 2 {
		t.Errorf("list_threads does not give the UI zones once a thread:\n%s", got)
	}
	ok(t, cs, "publish_version", map[string]any{"project": e.dir, "asset": "clip-01",
		"files": []map[string]any{{"path": e.file("clip.mp4", []byte("a video again")), "role": "video"}}})
	got := ok(t, cs, "get_asset", map[string]any{"project": e.dir, "asset": "clip-01"})
	if !strings.Contains(got, "\n  "+strings.ReplaceAll(words, "\n", "\n  ")) || strings.Contains(got, "on v2, read") {
		t.Errorf("get_asset does not give v1's UI zones alone:\n%s", got)
	}
}

// A note on a video of a project whose slug another project has too gives
// the UI zones of its own project's video.
func TestMCPVideoUIZonesOfASlugTwoProjectsHave(t *testing.T) {
	e := newDerivingEnv(t)
	cs := e.connect("", nil)
	other := filepath.Join(filepath.Dir(e.dir), "other")
	if err := os.Mkdir(other, 0o755); err != nil {
		t.Fatal(err)
	}
	for dir, zone := range map[string]string{e.dir: "caption", other: "score"} {
		zones := map[string]any{"uiZones": []map[string]any{{"name": zone, "top": 0.8, "bottom": 0.95, "left": 0.05, "right": 0.95}}}
		ok(t, cs, "publish_version", map[string]any{"project": dir, "asset": "clip-01", "kind": "video",
			"files": []map[string]any{{"path": e.file("clip.mp4", []byte("a video of "+zone)), "role": "video", "meta": zones}}})
	}
	var th api.Thread
	e.owner(http.MethodPost, "/api/assets/clip-01/-/threads?project=other", map[string]any{"body": "the score", "version": 1},
		http.StatusCreated, &th)
	if got := ok(t, cs, "get_thread", map[string]any{"id": th.ID}); !strings.Contains(got, "\n- score: left 5%") || strings.Contains(got, "caption") {
		t.Errorf("get_thread on other's clip-01 does not give other's UI zones:\n%s", got)
	}
}
