package derive

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/spiffa/spiffa/internal/media"
	"github.com/spiffa/spiffa/internal/store"
)

// pcmRate is the sample rate Spiffa decodes sound at for its waveforms and
// proxies.
const pcmRate = 48000

// A spectrogram is drawn by ffmpeg with a linear frequency axis of
// spectrumRows rows, which places tones exactly, then remapped to the pure
// log axis of media.HzToY from spectrumLow Hz to min(spectrumHigh,
// Nyquist) Hz. A tile is tileWidth × tileHeight px.
const (
	spectrumRows = 2048
	spectrumLow  = 20.0
	spectrumHigh = 20000.0
	tileWidth    = 512
	tileHeight   = 256
)

// A sound's picture (AudioShotRecipe) is shotWidth px wide: a waveform
// shotWave px high over a spectrogram shotSpectrum px high.
const (
	shotWidth    = 800
	shotWave     = 80
	shotSpectrum = 320
)

// The fixed neutral greys of a sound's picture, which is for agents, not
// the page's look.
var (
	shotBackground = color.Gray{Y: 24}
	shotRange      = color.Gray{Y: 64}
	shotWaveform   = color.Gray{Y: 200}
	shotEdge       = color.Gray{Y: 160}
	shotBand       = color.Gray{Y: 255}
)

// IsAudio tells whether a version file is a sound Spiffa makes a waveform
// of: a file of a sound type in the role audio, mix:*, situation:*,
// variant:* or reference.
func IsAudio(f store.File) bool {
	return strings.HasPrefix(f.MIME, "audio/") && (f.Role == "audio" || f.Role == "reference" ||
		slices.ContainsFunc([]string{"mix:", "situation:", "variant:"}, func(p string) bool { return strings.HasPrefix(f.Role, p) }))
}

// playedTypes are the sound types every browser plays as they are: PCM
// WAV, FLAC, MP3 and AAC.
var playedTypes = []string{"audio/wav", "audio/flac", "audio/mpeg", "audio/aac"}

// AudioProxied tells whether a sound (IsAudio) gets a light copy, its proxy
// (AudioProxyRecipe): over Tools.AudioCopyMin bytes, or of a type not
// every browser plays (playedTypes), when the queue makes proxies.
func (q *Queue) AudioProxied(f store.File) bool {
	_, makes := q.byName[AudioProxyRecipe]
	return makes && IsAudio(f) && (f.Size > q.tools.AudioCopyMin || !slices.Contains(playedTypes, f.MIME))
}

// PeaksRequest asks for the waveform of the version file f of the asset
// assetID (AudioPeaksRecipe): a sound's with its stats, a video's sound
// track's after them, beside its proxy.
func PeaksRequest(f store.File, assetID string) Request {
	r := FileRequest(AudioPeaksRecipe, f, assetID)
	if strings.HasPrefix(f.MIME, "video/") {
		r.Priority = priorities[ProxyRecipe]
	}
	return r
}

// soundOf is what ffprobe reads of a job's file, which must have a sound
// stream.
func soundOf(ctx context.Context, j Job) (media.Info, media.AudioInfo, error) {
	info, err := ProbeMedia(ctx, j.Tools, j.SourcePath)
	if err != nil {
		return media.Info{}, media.AudioInfo{}, err
	}
	if info.Audio == nil {
		return media.Info{}, media.AudioInfo{}, fmt.Errorf("the file has no sound stream")
	}
	return info, *info.Audio, nil
}

// audioPeaks makes the waveform of a sound, or of a video's sound track
// (AudioPeaksRecipe, media.Peaks): its first sound stream at pcmRate, at
// most 2 channels, streamed from ffmpeg into a media.Peaker. A video
// without sound has a waveform of no channels.
func audioPeaks(ctx context.Context, j Job) (Result, error) {
	info, err := ProbeMedia(ctx, j.Tools, j.SourcePath)
	if err != nil {
		return Result{}, err
	}
	var peaks media.Peaks
	switch {
	case info.Audio != nil:
		channels := min(info.Audio.Channels, 2)
		p := media.NewPeaker(channels, pcmRate, media.PeaksPerSecond(info.Duration))
		o := j.ExecOptions()
		o.Stdout = p
		args := ffmpegArgs("error", "-i", j.SourcePath, "-map", "0:a:0", "-ac", strconv.Itoa(channels), "-ar", strconv.Itoa(pcmRate), "-f", "f32le", "-")
		if _, err := Exec(ctx, o, j.Tools.FFmpeg, args...); err != nil {
			return Result{}, err
		}
		peaks = p.Peaks()
	case info.Video != nil:
		peaks = media.NewPeaker(0, pcmRate, media.PeaksPerSecond(info.Duration)).Peaks()
		peaks.Duration = info.Duration
	default:
		return Result{}, fmt.Errorf("the file has no video or sound stream")
	}
	data, err := json.Marshal(peaks)
	if err != nil {
		return Result{}, err
	}
	return writeResult(j, "peaks.json", data)
}

// Spectrogram is which tile of a sound's spectrogram audio-spectrogram
// draws, its derived file's params: tile Tile, 0-based, of the tiles
// Seconds long the sound is cut into from its start.
type Spectrogram struct {
	Tile    int     `json:"tile"`
	Seconds float64 `json:"seconds"`
}

// TileSeconds are how long a spectrogram's tiles may be: the powers of two
// from half a second to 64 s.
var TileSeconds = []float64{0.5, 1, 2, 4, 8, 16, 32, 64}

// audioSpectrogram draws a tile of a sound's spectrogram
// (SpectrogramRecipe), as its params (Spectrogram) say: tileWidth ×
// tileHeight px of its first sound stream, mixed to mono, on the log
// frequency axis (spectrumOf, media.RemapLog), as a grey PNG. A tile past
// the sound's end is refused; the last one is padded with silence.
func audioSpectrogram(ctx context.Context, j Job) (Result, error) {
	var p Spectrogram
	if err := json.Unmarshal(j.Derivative.Params, &p); err != nil {
		return Result{}, fmt.Errorf("the tile's params %s: %w", j.Derivative.Params, err)
	}
	if p.Tile < 0 || !slices.Contains(TileSeconds, p.Seconds) {
		return Result{}, fmt.Errorf("the tile's params %s: give a tile from 0 and seconds a power of two from 0.5 to 64", j.Derivative.Params)
	}
	info, a, err := soundOf(ctx, j)
	if err != nil {
		return Result{}, err
	}
	start := float64(p.Tile) * p.Seconds
	if start >= info.Duration {
		return Result{}, fmt.Errorf("the sound has no tile %d of %g s: it lasts %.3f s", p.Tile, p.Seconds, info.Duration)
	}
	tile, err := spectrumOf(ctx, j, a, start, p.Seconds, tileWidth, tileHeight)
	if err != nil {
		return Result{}, err
	}
	return pngResult(j, "spectrogram.png", tile)
}

// spectrumOf is the spectrogram of seconds of a job's sound, a, from
// start, w px wide and h rows high on the log axis: ffmpeg's
// showspectrumpic of it mixed to mono and padded with silence to its
// length, spectrumRows rows on a linear axis, remapped (media.RemapLog).
//
// Each of showspectrumpic's columns is the FFT of the window of
// 2·spectrumRows samples that ends at it, and the first windows of a cut
// reach back before the cut's start, where ffmpeg has only silence: the
// first columns came out dim and broadband, a line at every tile seam. So
// the cut starts lead columns early, at the same samples a column, with
// silence before the sound's start, and those columns are cropped away.
func spectrumOf(ctx context.Context, j Job, a media.AudioInfo, start, seconds float64, w, h int) (*image.Gray, error) {
	if a.SampleRate <= 0 {
		return nil, fmt.Errorf("the sound has no sample rate")
	}
	lead := leadColumns(float64(a.SampleRate), seconds, w)
	pre := float64(lead) * seconds / float64(w)
	from := max(0, start-pre)
	silence := int(math.Round((pre - (start - from)) * float64(a.SampleRate)))
	path := filepath.Join(j.Dir, "spectrum.png")
	graph := fmt.Sprintf("[0:a:0]aformat=channel_layouts=mono,adelay=delays=%dS:all=1,apad=whole_dur=%s,"+
		"showspectrumpic=s=%dx%d:fscale=lin:legend=0:color=intensity:scale=log:drange=96,format=gray[v]",
		silence, secondsExact(seconds+pre), w+lead, spectrumRows)
	err := runFFmpeg(ctx, j, "-ss", secondsExact(from), "-t", secondsExact(seconds+pre-float64(silence)/float64(a.SampleRate)),
		"-i", j.SourcePath, "-filter_complex", graph, "-map", "[v]", "-frames:v", "1", path)
	if err != nil {
		return nil, err
	}
	drawn, err := readGray(path)
	if err != nil {
		return nil, err
	}
	linear, ok := drawn.SubImage(image.Rect(lead, 0, lead+w, spectrumRows)).(*image.Gray)
	if !ok || linear.Bounds().Dx() != w {
		return nil, fmt.Errorf("ffmpeg's spectrogram is %v, want %d × %d", drawn.Bounds(), w+lead, spectrumRows)
	}
	nyquist := float64(a.SampleRate) / 2
	return media.RemapLog(linear, nyquist, h, spectrumLow, min(spectrumHigh, nyquist)), nil
}

// leadColumns is how many columns, of seconds drawn w px wide at rate
// samples a second, cover one FFT window of showspectrumpic's (2 ·
// spectrumRows samples), and one more.
func leadColumns(rate, seconds float64, w int) int {
	return int(math.Ceil(2*spectrumRows/(seconds*rate/float64(w)))) + 1
}

// secondsExact is s in seconds as ffmpeg takes a time, to the microsecond.
func secondsExact(s float64) string { return strconv.FormatFloat(s, 'f', 6, 64) }

// seconds3 is s in seconds to the millisecond, as ffmpeg takes a time.
func seconds3(s float64) string { return strconv.FormatFloat(s, 'f', 3, 64) }

// readGray reads the PNG at path as grey.
func readGray(path string) (*image.Gray, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		return nil, fmt.Errorf("reading ffmpeg's spectrogram: %w", err)
	}
	if g, ok := img.(*image.Gray); ok {
		return g, nil
	}
	g := image.NewGray(img.Bounds())
	draw.Draw(g, g.Bounds(), img, img.Bounds().Min, draw.Src)
	return g, nil
}

// pngResult writes img as an ffmpeg recipe's file name (ffmpegResult).
func pngResult(j Job, name string, img image.Image) (Result, error) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return Result{}, err
	}
	return writeResult(j, name, buf.Bytes())
}

// audioProxy makes a sound's light copy, its proxy (AudioProxyRecipe): its
// first sound stream as FLAC, 16-bit at pcmRate, at most 2 channels: a
// lossless type every browser plays (playedTypes).
func audioProxy(ctx context.Context, j Job) (Result, error) {
	_, a, err := soundOf(ctx, j)
	if err != nil {
		return Result{}, err
	}
	res := ffmpegResult(j, "proxy.flac")
	err = runFFmpeg(ctx, j, "-i", j.SourcePath, "-map", "0:a:0", "-c:a", "flac", "-sample_fmt", "s16",
		"-ar", strconv.Itoa(pcmRate), "-ac", strconv.Itoa(min(a.Channels, 2)), res.Path)
	return res, err
}

// AudioShot is what a sound's picture shows, its derived file's params:
// the range from Start to End seconds, and the band from Low to High Hz,
// when both are given.
type AudioShot struct {
	Start float64  `json:"start"`
	End   float64  `json:"end"`
	Low   *float64 `json:"low,omitempty"`
	High  *float64 `json:"high,omitempty"`
}

// window is the stretch of sound a picture of the range shows: the range
// padded on each side by a quarter of its length, at least shotPad
// seconds, from the sound's start at the earliest.
func (p AudioShot) window() (start, seconds float64) {
	pad := max((p.End-p.Start)/4, shotPad)
	start = max(0, p.Start-pad)
	return start, p.End + pad - start
}

// shotPad is the least a sound's picture pads its range by, in seconds.
const shotPad = 0.25

// check refuses a picture's params that show nothing: a range that does
// not start at 0 or later and end after its start, or half a band, or a
// band whose low is not above 0 and under its high.
func (p AudioShot) check() error {
	switch {
	case p.Start < 0 || p.End <= p.Start:
		return fmt.Errorf("give a start from 0 and an end after it")
	case (p.Low == nil) != (p.High == nil):
		return fmt.Errorf("give a band's low and high, or neither")
	case p.Low != nil && (*p.Low <= 0 || *p.High <= *p.Low):
		return fmt.Errorf("give a band's low above 0 and its high above its low")
	}
	return nil
}

// audioShot draws a sound's picture of a range (AudioShotRecipe), for
// agents, the range cut at the sound's end: shotWidth px wide, a waveform
// shotWave px high over the spectrogram shotSpectrum px high on the log
// axis of the range padded (AudioShot.window), the range shaded on the
// waveform and its edges marked, and the band, when given, outlined on the
// spectrogram.
func audioShot(ctx context.Context, j Job) (Result, error) {
	var p AudioShot
	if err := json.Unmarshal(j.Derivative.Params, &p); err != nil {
		return Result{}, fmt.Errorf("the picture's params %s: %w", j.Derivative.Params, err)
	}
	if err := p.check(); err != nil {
		return Result{}, fmt.Errorf("the picture's params %s: %w", j.Derivative.Params, err)
	}
	info, a, err := soundOf(ctx, j)
	if err != nil {
		return Result{}, err
	}
	if p.Start >= info.Duration {
		return Result{}, fmt.Errorf("the range starts at %.3f s, after the sound's end at %.3f s", p.Start, info.Duration)
	}
	// a range past the sound's end shows up to the end: the window's
	// silence after it would be held whole by showspectrumpic
	p.End = min(p.End, info.Duration)
	start, seconds := p.window()
	spectrum, err := spectrumOf(ctx, j, a, start, seconds, shotWidth, shotSpectrum)
	if err != nil {
		return Result{}, err
	}
	// the window's samples as one "second", so its buckets are columns
	frames := int(math.Round(seconds * pcmRate))
	wave := media.NewPeaker(1, frames, shotWidth)
	o := j.ExecOptions()
	o.Stdout = wave
	args := ffmpegArgs("error", "-ss", seconds3(start), "-t", seconds3(seconds), "-i", j.SourcePath, "-map", "0:a:0",
		"-af", "apad=whole_dur="+seconds3(seconds), "-ac", "1", "-ar", strconv.Itoa(pcmRate), "-f", "f32le", "-")
	if _, err := Exec(ctx, o, j.Tools.FFmpeg, args...); err != nil {
		return Result{}, err
	}

	img := image.NewGray(image.Rect(0, 0, shotWidth, shotWave+shotSpectrum))
	column := func(t float64) int { return int(math.Round((t - start) / seconds * shotWidth)) }
	x0, x1 := column(p.Start), column(p.End)
	draw.Draw(img, image.Rect(0, 0, shotWidth, shotWave), image.NewUniform(shotBackground), image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(x0, 0, x1, shotWave), image.NewUniform(shotRange), image.Point{}, draw.Src)
	peaks := wave.Peaks().Data[0]
	mid, reach := float64(shotWave)/2, float64(shotWave)/2-2
	for x := 0; x < shotWidth && 2*x+1 < len(peaks); x++ {
		top, bottom := int(math.Round(mid-peaks[2*x]*reach)), int(math.Round(mid-peaks[2*x+1]*reach))
		draw.Draw(img, image.Rect(x, top, x+1, max(bottom, top+1)), image.NewUniform(shotWaveform), image.Point{}, draw.Src)
	}
	draw.Draw(img, image.Rect(0, shotWave, shotWidth, shotWave+shotSpectrum), spectrum, image.Point{}, draw.Src)
	for _, x := range []int{x0, x1 - 1} {
		draw.Draw(img, image.Rect(x, 0, x+1, shotWave+shotSpectrum), image.NewUniform(shotEdge), image.Point{}, draw.Src)
	}
	if p.Low != nil {
		top, bottom := shotBandRows(*p.Low, *p.High, a.SampleRate)
		outline(img, image.Rect(x0, top, x1, bottom+1), shotBand)
	}
	return pngResult(j, "shot.png", img)
}

// shotBandRows are the rows of a sound's picture (AudioShotRecipe) of a
// sound at sampleRate whose band's outline runs along: its top edge at
// high Hz and its bottom edge at low Hz, each clamped into the
// spectrogram.
func shotBandRows(low, high float64, sampleRate int) (top, bottom int) {
	ceiling := min(spectrumHigh, float64(sampleRate)/2)
	row := func(hz float64) int {
		hz = min(max(hz, spectrumLow), ceiling)
		y := int(math.Round(media.HzToY(hz, shotSpectrum, spectrumLow, ceiling)))
		return shotWave + min(max(y, 0), shotSpectrum-1)
	}
	return row(high), row(low)
}

// outline draws the edges of r, 2 px wide, inside it, in c.
func outline(img draw.Image, r image.Rectangle, c color.Color) {
	u := image.NewUniform(c)
	for _, edge := range []image.Rectangle{
		{r.Min, image.Pt(r.Max.X, r.Min.Y+2)}, {image.Pt(r.Min.X, r.Max.Y-2), r.Max},
		{r.Min, image.Pt(r.Min.X+2, r.Max.Y)}, {image.Pt(r.Max.X-2, r.Min.Y), r.Max},
	} {
		draw.Draw(img, edge.Intersect(r), u, image.Point{}, draw.Src)
	}
}
