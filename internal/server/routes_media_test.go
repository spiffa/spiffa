package server

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/derive"
	"github.com/spiffa/spiffa/internal/derive/derivetest"
	"github.com/spiffa/spiffa/internal/files"
	"github.com/spiffa/spiffa/internal/testenv"
)

// The media stats of a version's sound file, on both listeners: pending
// while they are made, then done; a name the version lacks is a 404.
func TestMediaStatsRoute(t *testing.T) {
	s := newTestServer(t)
	path := filepath.Join(t.TempDir(), "tone.wav")
	if err := os.WriteFile(path, []byte("RIFF tone"), 0o644); err != nil {
		t.Fatal(err)
	}
	var v api.VersionDetail
	body := map[string]any{"kind": "audio", "files": []map[string]string{{"path": path, "role": "audio"}}}
	s.json(http.MethodPost, "/api/assets/sound-01/-/versions", body, http.StatusCreated, &v)
	route := "/api/assets/sound-01/-/versions/1/media-stats?role=audio&name=tone.wav"
	var got api.MediaStats
	s.json(http.MethodGet, route, nil, http.StatusOK, &got)
	if got.State != "pending" || string(got.Stats) != "null" {
		t.Errorf("GET %s = %+v, want pending", route, got)
	}

	stats := `{"spiffaMedia":1,"duration":4,"video":null,"audio":{"codec":"pcm_s16le","rate":48000,"channels":2,"integrated":-41.1,"lra":0,"truePeak":-41.1}}`
	derivetest.FinishDerived(t, s.cfg.Home, v.Files[0].Hash, derive.MediaStatsRecipe, []byte(stats))
	paired := s.device("203.0.113.7")
	paired.pair("paired")
	for _, get := range []func(path string, status int, out any){
		func(path string, status int, out any) { s.json(http.MethodGet, path, nil, status, out) },
		func(path string, status int, out any) { paired.json(http.MethodGet, path, nil, status, out) },
	} {
		got = api.MediaStats{}
		get(route, http.StatusOK, &got)
		if got.State != "done" || string(got.Stats) != stats || got.Previous != 0 {
			t.Errorf("GET %s = %+v, want the stats made", route, got)
		}
		var missing map[string]string
		get("/api/assets/sound-01/-/versions/1/media-stats?role=audio&name=gone.wav", http.StatusNotFound, &missing)
		if missing["error"] != "v1 of sound-01 has no sound or video file gone.wav in role audio" {
			t.Errorf("a name the version lacks: %v", missing)
		}
	}
}

// A tile of a sound's spectrogram, on both listeners: the first call waits
// for it and answers the PNG, a later one answers it at once, for the
// browser to keep; a hash of no video or sound file is a 404, a tile
// length that is no power of two a 400.
func TestSpectrogramRoute(t *testing.T) {
	ffmpeg := testenv.Tool(t, "ffmpeg")
	s := newTestServer(t)
	fs, err := files.Open(s.cfg.Home)
	if err != nil {
		t.Fatal(err)
	}
	// a queue of a sound's recipes in the ffmpeg lane, working it
	recipes := slices.DeleteFunc(derive.Recipes(s.cfg), func(r derive.Recipe) bool {
		return !slices.Contains([]string{derive.SpectrogramRecipe, derive.MediaStatsRecipe, derive.AudioPeaksRecipe}, r.Name)
	})
	q := derive.New(s.st, fs, derive.Tools{TmpDir: files.TmpDir(s.cfg.Home), FFmpeg: ffmpeg, FFprobe: testenv.Tool(t, "ffprobe"),
		Lanes: []string{derive.FFmpegLane}}, recipes...)
	s.srv.svc.UseDerive(q)
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() { defer close(stopped); q.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-stopped })

	path := filepath.Join(t.TempDir(), "tone.wav")
	if out, err := exec.Command(ffmpeg, "-nostdin", "-v", "error", "-f", "lavfi", "-i", "sine=f=1000:r=48000:d=3", path).
		CombinedOutput(); err != nil {
		t.Fatalf("a tone: %v\n%s", err, out)
	}
	var v api.VersionDetail
	s.json(http.MethodPost, "/api/assets/sound-01/-/versions", map[string]any{"kind": "audio",
		"files": []map[string]string{{"path": path, "role": "audio"}}}, http.StatusCreated, &v)
	route := "/api/media/" + v.Files[0].Hash + "/spectrogram?tile=1&s=2&r=1"

	tile := func(res *http.Response, data []byte) {
		t.Helper()
		img, err := png.Decode(bytes.NewReader(data))
		etag := res.Header.Get("ETag")
		if res.StatusCode != http.StatusOK || err != nil || img.Bounds() != image.Rect(0, 0, 512, 256) || len(etag) != 66 ||
			!strings.Contains(res.Header.Get("Cache-Control"), "immutable") {
			t.Fatalf("GET %s = %d %v (%v), %v; want a 512 × 256 PNG kept for good", route, res.StatusCode, res.Header, err, img)
		}
		if rows, err := s.st.DerivativesOf(t.Context(), v.Files[0].Hash, derive.SpectrogramRecipe); err != nil || len(rows) != 1 ||
			etag != `"`+rows[0].Output+`"` {
			t.Errorf("the tile's ETag %s, rows %+v (%v); want the tile's hash", etag, rows, err)
		}
	}
	// it is drawn while the request waits, or on a busy machine after that
	var res *http.Response
	var data []byte
	derivetest.Eventually(t, "the tile", func() bool {
		res, data = s.do(http.MethodGet, route, nil)
		return res.StatusCode != http.StatusAccepted
	})
	tile(res, data)
	tile(s.do(http.MethodGet, route, nil))
	paired := s.device("203.0.113.7")
	paired.pair("paired")
	tile(paired.do(http.MethodGet, route, nil))

	for _, get := range []func(path string, status int) string{
		func(path string, status int) string { return s.errorOf(http.MethodGet, path, nil, status) },
		func(path string, status int) string { return paired.errorOf(http.MethodGet, path, nil, status) },
	} {
		other := strings.Repeat("ab", 32)
		if e := get("/api/media/"+other+"/spectrogram?tile=0&s=1", http.StatusNotFound); e != "no video or sound file "+other {
			t.Errorf("a hash of no media file: %q", e)
		}
		if e := get(strings.Replace(route, "s=2", "s=3", 1), http.StatusBadRequest); e == "" {
			t.Error("s=3: no error")
		}
	}
}
