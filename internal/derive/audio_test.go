package derive

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"math"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/media"
	"github.com/spiffa/spiffa/internal/store"
	"github.com/spiffa/spiffa/internal/testenv"
)

// peaksOf is the waveform audio-peaks makes of a fixture.
func peaksOf(t *testing.T, fixture string) media.Peaks {
	t.Helper()
	res, data := makeOf(t, AudioPeaksRecipe, mediaFixture(t, fixture))
	var p media.Peaks
	if err := json.Unmarshal(data, &p); err != nil || res.Name != "peaks.json" {
		t.Fatalf("the peaks of %s (%s): %v\n%.200s", fixture, res.Name, err, data)
	}
	return p
}

// A 4 s stereo tone has 800 buckets a channel at 200 a second, each
// reaching the tone's sample peak, 290/32768.
func TestPeaksOfTone(t *testing.T) {
	p := peaksOf(t, "tone-1k.wav")
	if p.SpiffaPeaks != 1 || p.Rate != 200 || p.Channels != 2 || len(p.Data) != 2 || math.Abs(p.Duration-4) > 0.01 {
		t.Fatalf("the peaks of tone-1k.wav: %d channels at %d a second, %d channels of data, %g s", p.Channels, p.Rate, len(p.Data), p.Duration)
	}
	for c, values := range p.Data {
		if len(values) != 2*800 {
			t.Errorf("channel %d has %d buckets, want 800", c, len(values)/2)
			continue
		}
		var top float64
		for i := 0; i < len(values); i += 2 {
			top = max(top, values[i])
			if values[i] < values[i+1] {
				t.Fatalf("channel %d bucket %d: max %g under min %g", c, i/2, values[i], values[i+1])
			}
		}
		if math.Abs(top-0.0088) > 0.001 {
			t.Errorf("channel %d peaks at %g, want 0.0088", c, top)
		}
	}
}

// A video without sound has a waveform of no channels, as long as it.
func TestPeaksOfVideoWithoutSound(t *testing.T) {
	_, data := makeOf(t, AudioPeaksRecipe, mediaFixture(t, "count-24-noaudio.mp4"))
	var p media.Peaks
	if err := json.Unmarshal(data, &p); err != nil || p.Channels != 0 || !bytes.Contains(data, []byte(`"data":[]`)) ||
		math.Abs(p.Duration-4) > 0.05 {
		t.Errorf("the peaks of a video without sound = %s (%v), want channels 0 over 4 s", data, err)
	}
}

// tileOf is the spectrogram tile audio-spectrogram draws of the sound at
// path.
func tileOf(t *testing.T, path string, tile int, seconds float64) *image.Gray {
	t.Helper()
	res, data := makeWith(t, SpectrogramRecipe, path, Spectrogram{Tile: tile, Seconds: seconds})
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil || res.Name != "spectrogram.png" {
		t.Fatalf("the tile of %s (%s): %v", filepath.Base(path), res.Name, err)
	}
	g, ok := img.(*image.Gray)
	if !ok || g.Bounds() != image.Rect(0, 0, 512, 256) {
		t.Fatalf("the tile of %s is a %T of %v, want 512 × 256 grey", filepath.Base(path), img, img.Bounds())
	}
	return g
}

// brightestRow is the row of column x of img that is brightest.
func brightestRow(img *image.Gray, x int) int {
	at, brightest := 0, -1
	for y := range img.Bounds().Dy() {
		if v := int(img.GrayAt(x, y).Y); v > brightest {
			at, brightest = y, v
		}
	}
	return at
}

// tone writes a 2 s 48 kHz tone of hz Hz, and answers its path.
func tone(t *testing.T, hz int) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tone-"+strconv.Itoa(hz)+".wav")
	cmd := exec.Command(testenv.Tool(t, "ffmpeg"), "-nostdin", "-v", "error", "-f", "lavfi", "-i", "sine=f="+strconv.Itoa(hz)+":r=48000:d=2",
		"-c:a", "pcm_s16le", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("a %d Hz tone: %v\n%s", hz, err, out)
	}
	return path
}

// A tone is brightest on the row of its frequency on the log scale
// (media.HzToY), and the sweep's rising tone is, column by column, too.
func TestSpectrogramToneRows(t *testing.T) {
	near := func(row int, hz float64) bool { return math.Abs(float64(row)+0.5-media.HzToY(hz, 256, 20, 20000)) <= 2 }
	for _, hz := range []int{100, 1000, 10000} {
		tile := tileOf(t, tone(t, hz), 1, 1)
		for _, x := range []int{64, 256, 448} {
			if row := brightestRow(tile, x); !near(row, float64(hz)) {
				t.Errorf("%d Hz: column %d is brightest at row %d, want %.1f", hz, x, row, media.HzToY(float64(hz), 256, 20, 20000))
			}
		}
	}
	// 20 Hz to 20 kHz over 8 s, rising by equal ratios: 20·1000^(t/8)
	sweep := tileOf(t, mediaFixture(t, "sweep.wav"), 0, 8)
	for x := 96; x < 480; x += 32 {
		hz := 20 * math.Pow(1000, (float64(x)+0.5)/512)
		if row := brightestRow(sweep, x); !near(row, hz) {
			t.Errorf("the sweep at column %d (%.0f Hz) is brightest at row %d, want %.1f", x, hz, row, media.HzToY(hz, 256, 20, 20000))
		}
	}
	// the last tile is padded with silence; one past the end is refused
	last := tileOf(t, mediaFixture(t, "short.wav"), 0, 1)
	if row := brightestRow(last, 100); !near(row, 440) {
		t.Errorf("0.4 s of 440 Hz is brightest at row %d", row)
	}
	if v := last.GrayAt(400, brightestRow(last, 100)).Y; v > 16 {
		t.Errorf("after the sound's end the tile reads %d, want silence", v)
	}
	h, q := mediaQueue(t, "ffmpeg")
	past := request(t, q, Request{Source: h.store(t, mediaFixture(t, "short.wav")), Recipe: SpectrogramRecipe, Params: Spectrogram{Tile: 1, Seconds: 1}})
	start(t, q)
	if d := h.ended(t, past.DerivativeKey); d.State != "failed" || !strings.Contains(d.Error, "no tile 1") {
		t.Errorf("a tile past the end = %+v, want failed", d)
	}
}

// brightest is the brightest value of column x of img.
func brightest(img *image.Gray, x int) int {
	return int(img.GrayAt(x, brightestRow(img, x)).Y)
}

// A tile that starts inside a sound has no seam: its first column is as
// bright as the next ones on a steady tone and on the sweep, since its FFT
// windows reach back into the sound before the tile, not into silence.
func TestSpectrogramTileHasNoSeam(t *testing.T) {
	for _, c := range []struct {
		name    string
		path    string
		tile    int
		seconds float64
	}{
		{"a 1 kHz tone", tone(t, 1000), 1, 1},
		{"a 1 kHz tone", tone(t, 1000), 1, 0.5},
		{"the sweep", mediaFixture(t, "sweep.wav"), 1, 4},
	} {
		img := tileOf(t, c.path, c.tile, c.seconds)
		first, next := brightest(img, 0), brightest(img, 1)
		if next < 100 || math.Abs(float64(first-next)) > 8 {
			t.Errorf("%s, tile %d of %g s: column 0 reads %d, column 1 %d, want them within 8", c.name, c.tile, c.seconds, first, next)
		}
		if r0, r1 := brightestRow(img, 0), brightestRow(img, 1); math.Abs(float64(r0-r1)) > 2 {
			t.Errorf("%s, tile %d of %g s: column 0 is brightest at row %d, column 1 at %d", c.name, c.tile, c.seconds, r0, r1)
		}
	}
}

// A sound's proxy is a FLAC at 48 kHz, 16-bit, at most 2 channels.
func TestAudioProxyIsFLAC(t *testing.T) {
	proxy := madeFile(t, AudioProxyRecipe, mediaFixture(t, "tone-1k.opus"))
	streams := probed(t, proxy, "-show_streams")["streams"].([]any)
	a := streams[0].(map[string]any)
	if len(streams) != 1 || a["codec_name"] != "flac" || a["sample_rate"] != "48000" || a["channels"] != float64(2) || a["sample_fmt"] != "s16" {
		t.Errorf("the proxy of tone-1k.opus = %v, want one FLAC stream, 48 kHz s16 stereo", streams)
	}
}

// A sound ffmpeg cannot read fails its stats and its waveform at once with
// ffmpeg's reason, and neither is tried again; a truncated one is read as
// far as it goes.
func TestUnreadableAudioFailsWithReason(t *testing.T) {
	h, q := mediaQueue(t, "ffmpeg")
	garbage, trunc := h.store(t, mediaFixture(t, "garbage.wav")), h.store(t, mediaFixture(t, "trunc.wav"))
	var bad, cut []store.Derivative
	for _, recipe := range []string{MediaStatsRecipe, AudioPeaksRecipe} {
		bad = append(bad, request(t, q, Request{Source: garbage, Recipe: recipe}))
		cut = append(cut, request(t, q, Request{Source: trunc, Recipe: recipe}))
	}
	start(t, q)
	for _, d := range bad {
		if got := h.ended(t, d.DerivativeKey); got.State != "failed" || !strings.Contains(got.Error, "no 'fmt ' or 'XMA2' tag found") ||
			got.Attempts != 1 || got.NotBefore != "" {
			t.Errorf("%s of garbage.wav = %+v, want failed for good with ffmpeg's reason", d.Recipe, got)
		}
	}
	var stats media.Stats
	var peaks media.Peaks
	for i, out := range []any{&stats, &peaks} {
		d := h.ended(t, cut[i].DerivativeKey)
		if d.State != "done" {
			t.Fatalf("%s of trunc.wav = %+v, want done", cut[i].Recipe, d)
		}
		if err := json.Unmarshal([]byte(h.blobText(t, d.Output)), out); err != nil {
			t.Fatal(err)
		}
	}
	if math.Abs(stats.Duration-1) > 0.05 || stats.Audio == nil || math.Abs(peaks.Duration-1) > 0.05 || len(peaks.Data) != 2 {
		t.Errorf("trunc.wav: stats %+v, peaks of %g s and %d channels; want about 1 s", stats, peaks.Duration, len(peaks.Data))
	}
}

// A sound's picture of a range whose end lies far past the sound's end
// (seconds given as milliseconds) shows the range up to the sound's end,
// not a window of silence thousands of seconds long that ffmpeg would hold
// in memory whole.
func TestAudioShotPastTheEnd(t *testing.T) {
	_, data := makeWith(t, AudioShotRecipe, mediaFixture(t, "tone-1k.wav"), AudioShot{Start: 1, End: 1000})
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	g := img.(*image.Gray)
	// the spectrogram is lit about 1 kHz where the tone plays
	row := 80 + int(math.Round(media.HzToY(1000, 320, 20, 20000)))
	heard := 0
	for x := range 800 {
		for y := row - 4; y <= row+4; y++ {
			if g.GrayAt(x, y).Y > 32 {
				heard++
				break
			}
		}
	}
	if heard < 400 {
		t.Errorf("the 4 s tone is lit on %d of 800 columns, want most", heard)
	}
}

// A sound's picture is 800 × 400: the band's outline runs along the rows
// of its edges over the range's columns.
func TestAudioShot(t *testing.T) {
	low, high := 2000.0, 4000.0
	shot := AudioShot{Start: 1, End: 2, Low: &low, High: &high}
	res, data := makeWith(t, AudioShotRecipe, mediaFixture(t, "tone-1k.wav"), shot)
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil || res.Name != "shot.png" || img.Bounds() != image.Rect(0, 0, 800, 400) {
		t.Fatalf("the picture = %v (%v, %s), want an 800 × 400 PNG", img.Bounds(), err, res.Name)
	}
	g := img.(*image.Gray)
	// the window is 0.75 to 2.25 s: the range is columns 133 to 667
	start, seconds := shot.window()
	if start != 0.75 || seconds != 1.5 {
		t.Errorf("the window = %g + %g s, want 0.75 + 1.5", start, seconds)
	}
	top, bottom := shotBandRows(low, high, 48000)
	if want := 80 + int(math.Round(media.HzToY(high, 320, 20, 20000))); top != want {
		t.Errorf("the band's top row = %d, want %d", top, want)
	}
	for x := 140; x < 660; x += 20 {
		for _, y := range []int{top, bottom} {
			if v := g.GrayAt(x, y).Y; v != 255 {
				t.Errorf("the band's edge at %d, %d reads %d, want 255", x, y, v)
			}
		}
		if v := g.GrayAt(x, top-4).Y; v == 255 {
			t.Errorf("above the band at %d, %d reads 255", x, top-4)
		}
	}
	// the waveform's range is shaded, outside it is not
	if in, out := g.GrayAt(400, 2).Y, g.GrayAt(50, 2).Y; in <= out {
		t.Errorf("the waveform's background in the range reads %d, outside %d; want the range lighter", in, out)
	}
}
