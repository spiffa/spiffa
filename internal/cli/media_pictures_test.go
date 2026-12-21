package cli

import (
	"context"
	"image"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/derive"
	"github.com/spiffa/spiffa/internal/derive/derivetest"
	"github.com/spiffa/spiffa/internal/store"
)

// doneOutput is what the derived file of recipe made from source in home
// made, once done.
func doneOutput(t *testing.T, home, source, recipe string) string {
	t.Helper()
	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	rows, err := st.DerivativesOf(context.Background(), source, recipe)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range rows {
		if d.State == "done" {
			return d.Output
		}
	}
	t.Fatalf("no %s of %s is done: %+v", recipe, source, rows)
	return ""
}

// spiffa threads --images writes Spiffa's picture of a note on a video, its
// frame of the playable copy, as <thread>-frame.png, and of a note on a
// sound, the sound around its range, as <thread>-sound.png, once each is
// made, saying meanwhile that it is being made.
func TestCLIThreadsImagesWritesMedia(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	dir := e.writeFiles("clip.mp4", "hum.wav")
	// the ffmpeg and transcode lanes are off: the test makes the pictures
	e.vars = append(e.vars, "SPIFFA_DERIVE_LANES=gltf")
	e.ok("publish", "clip-01", "--kind", "video", "--file", "video="+filepath.Join(dir, "clip.mp4"))
	e.ok("publish", "sound-01", "--kind", "audio", "--file", "audio="+filepath.Join(dir, "hum.wav"))
	var frame, sound api.Thread
	e.call(http.MethodPost, "/api/assets/clip-01/-/threads", map[string]any{"body": "the jump", "fileRole": "video",
		"anchor": map[string]any{"kind": "video", "frames": []int{24, 30}, "rate": []int{24, 1}}}, &frame)
	e.call(http.MethodPost, "/api/assets/sound-01/-/threads", map[string]any{"body": "the hum", "fileRole": "audio",
		"anchor": map[string]any{"kind": "audio", "start": 1.25, "end": 3.25}}, &sound)

	pictures := filepath.Join(t.TempDir(), "pictures")
	frameWords := "Frame 24 of the playable copy, 1280 px wide"
	soundWords := "Picture of the sound from 00:01.250 to 00:03.250, the note's range outlined"
	out := e.ok("threads", "clip-01", "--images", pictures)
	if entries, _ := os.ReadDir(pictures); len(entries) != 0 ||
		!strings.Contains(out, "\n  image, "+frameWords+": being made; spiffa threads --images writes it once it is made\n") {
		t.Errorf("a frame not made yet: %d files:\n%s", len(entries), out)
	}
	out = e.ok("threads", "sound-01", "--images", pictures)
	if entries, _ := os.ReadDir(pictures); len(entries) != 0 ||
		!strings.Contains(out, "\n  image, "+soundWords+": being made; spiffa threads --images writes it once it is made\n") {
		t.Errorf("a sound's picture not made yet: %d files:\n%s", len(entries), out)
	}

	var clip, hum api.VersionDetail
	e.call(http.MethodGet, "/api/assets/clip-01/-/versions/1", nil, &clip)
	e.call(http.MethodGet, "/api/assets/sound-01/-/versions/1", nil, &hum)
	derivetest.FinishDerived(t, e.home, clip.Files[0].Hash, derive.ProxyRecipe, []byte("a playable copy"))
	e.ok("threads", "clip-01", "--images", pictures) // asks for the frame
	frameShot, err := os.ReadFile(writePNG(t, t.TempDir(), "frame.png", 1280, 720))
	if err != nil {
		t.Fatal(err)
	}
	derivetest.FinishDerived(t, e.home, doneOutput(t, e.home, clip.Files[0].Hash, derive.ProxyRecipe), derive.FrameRecipe, frameShot)
	soundShot, err := os.ReadFile(writePNG(t, t.TempDir(), "sound.png", 800, 400))
	if err != nil {
		t.Fatal(err)
	}
	derivetest.FinishDerived(t, e.home, hum.Files[0].Hash, derive.AudioShotRecipe, soundShot)

	for slug, c := range map[string]struct {
		file, words string
		size        image.Point
	}{
		"clip-01":  {id8(frame.ID) + "-frame.png", frameWords, image.Pt(1280, 720)},
		"sound-01": {id8(sound.ID) + "-sound.png", soundWords, image.Pt(800, 400)},
	} {
		out := e.ok("threads", slug, "--images", pictures)
		path := filepath.Join(pictures, c.file)
		if got := pngSize(t, path); got != c.size {
			t.Errorf("%s is %v, want %v", c.file, got, c.size)
		}
		if want := "\n  image, " + c.words + ": " + path + "\n"; !strings.Contains(out, want) {
			t.Errorf("spiffa threads %s does not say %q:\n%s", slug, want, out)
		}
	}
	if entries, _ := os.ReadDir(pictures); len(entries) != 2 {
		t.Errorf("%d files in the folder, want 2", len(entries))
	}
}
