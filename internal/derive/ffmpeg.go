package derive

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/media"
)

// The lanes of ffmpeg's jobs: FFmpegLane runs the short ones, such as a
// file's stats or a frame, and TranscodeLane proxies and the hashes of a
// whole file, so that a long proxy never holds up a short job.
const (
	FFmpegLane    = "ffmpeg"
	TranscodeLane = "transcode"
)

// stampWait is how long FFmpegStamp waits for ffmpeg to say its version.
const stampWait = 10 * time.Second

// FFmpegStamp is the stamp of the ffmpeg lanes' tools (Tools.Stamps): the
// first line of `ffmpeg -version` of the ffmpeg at ffmpegPath, read once
// at start, or "none" when it does not run. A job that failed under
// another stamp is queued again at start, so a new ffmpeg, or one found
// at last, makes what failed.
func FFmpegStamp(ffmpegPath string) string {
	if ffmpegPath == "" {
		return notInstalled
	}
	ctx, cancel := context.WithTimeout(context.Background(), stampWait)
	defer cancel()
	out, err := Exec(ctx, ExecOptions{}, ffmpegPath, "-hide_banner", "-version")
	first, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	if err != nil || first == "" {
		return notInstalled
	}
	return first
}

// ffmpegFound refuses, with what to do, tools of the ffmpeg lanes that are
// not there: ffmpeg first, then ffprobe. Such a failure is not tried again
// until new tools are (FFmpegStamp).
func ffmpegFound(t Tools) error {
	for _, tool := range []struct{ name, path, env string }{{"ffmpeg", t.FFmpeg, "SPIFFA_FFMPEG"}, {"ffprobe", t.FFprobe, "SPIFFA_FFPROBE"}} {
		if tool.path == "" {
			return missingTool{config.MissingTool(tool.name, tool.env)}
		}
		if info, err := os.Stat(tool.path); err != nil || info.IsDir() {
			return missingTool{fmt.Errorf("%s not found at %s (%s)", tool.name, tool.path, tool.env)}
		}
	}
	return nil
}

// ffmpegArgs are the arguments every ffmpeg run of Spiffa's starts with: no
// reading of stdin, no banner, what it logs at level, and an output
// overwritten.
func ffmpegArgs(level string, args ...string) []string {
	return append([]string{"-nostdin", "-hide_banner", "-nostats", "-loglevel", level, "-y"}, args...)
}

// errNoHDR is an ffmpeg without the filter that toneMap needs.
var errNoHDR = errors.New("this ffmpeg cannot read HDR video: it was built without the library zimg, as Homebrew's ffmpeg is. " +
	"Install one that has it, such as Homebrew's ffmpeg-full, name it in SPIFFA_FFMPEG and SPIFFA_FFPROBE, then run spiffa setup")

// runFFmpeg runs a job's ffmpeg with args, saying only its errors, which
// a failure's error carries.
func runFFmpeg(ctx context.Context, j Job, args ...string) error {
	_, err := Exec(ctx, j.ExecOptions(), j.Tools.FFmpeg, ffmpegArgs("error", args...)...)
	if err != nil && strings.Contains(err.Error(), "No such filter: 'zscale'") {
		return errNoHDR
	}
	return err
}

// ProbeMedia is what ffprobe reads of the video or sound file at path
// (media.ParseProbe). A file ffprobe cannot read fails with its words, as
// a deterministic failure.
func ProbeMedia(ctx context.Context, t Tools, path string) (media.Info, error) {
	if err := ffmpegFound(t); err != nil {
		return media.Info{}, err
	}
	out, err := Exec(ctx, ExecOptions{}, t.FFprobe, "-hide_banner", "-v", "error", "-print_format", "json", "-show_format", "-show_streams", path)
	if err != nil {
		return media.Info{}, err
	}
	return media.ParseProbe(out)
}

// isHDR tells whether a video's transfer is HDR's: HLG or PQ, which the
// proxy and the thumbnail tone-map to SDR.
func isHDR(transfer string) bool {
	return transfer == "arib-std-b67" || transfer == "smpte2084"
}

// toneMap maps HDR to SDR BT.709 with hable, untuned until a real HLG source
// is at hand (docs/notes/measurements.md, *Video proxies, HDR and frame
// hashes*).
const toneMap = "zscale=t=linear:npl=100,format=gbrpf32le,zscale=p=bt709,tonemap=hable:desat=0,zscale=t=bt709:m=bt709:r=tv"

// reviewChain is the start of the filters that put a video on its review
// timeline, the proxy's and the thumbnail's: an HDR video tone-mapped,
// then at its review rate. ffmpeg's autorotate has turned it upright
// before them.
func reviewChain(v media.VideoInfo, rate media.Rate) string {
	fps := fmt.Sprintf("fps=%d/%d", rate.Num, rate.Den)
	if isHDR(v.Transfer) {
		return toneMap + "," + fps
	}
	return fps
}

// mediaStats makes a video's or a sound's stats (MediaStatsRecipe): what
// ffprobe reads, the video's review rate (media.ReviewRate), and the
// loudness of its first sound stream (loudnessOf).
func mediaStats(ctx context.Context, j Job) (Result, error) {
	info, err := ProbeMedia(ctx, j.Tools, j.SourcePath)
	if err != nil {
		return Result{}, err
	}
	if info.Video == nil && info.Audio == nil {
		return Result{}, fmt.Errorf("the file has no video or sound stream")
	}
	stats := media.Stats{SpiffaMedia: 1, Duration: info.Duration}
	if v := info.Video; v != nil {
		rate, vfr := media.ReviewRate(*v)
		stats.Video = &media.VideoStats{Codec: v.Codec, Width: v.Width, Height: v.Height, Rotation: v.Rotation, Rate: rate, VFR: vfr,
			PixFmt: v.PixFmt, Transfer: v.Transfer, HDR: isHDR(v.Transfer)}
	}
	if a := info.Audio; a != nil {
		loudness, err := loudnessOf(ctx, j)
		if err != nil {
			return Result{}, err
		}
		stats.Audio = &media.AudioStats{Codec: a.Codec, Rate: a.SampleRate, Channels: a.Channels, Loudness: loudness}
	}
	data, err := json.Marshal(stats)
	if err != nil {
		return Result{}, err
	}
	return writeResult(j, "stats.json", data)
}

// loudnessOf is the EBU R128 loudness of a job's file's first sound
// stream, as ffmpeg's ebur128 filter sums it up (media.ParseEBUR128); its
// frame by frame lines are left out.
func loudnessOf(ctx context.Context, j Job) (media.Loudness, error) {
	var said bytes.Buffer
	o := j.ExecOptions()
	o.Stderr = &said
	args := ffmpegArgs("info", "-i", j.SourcePath, "-map", "0:a:0", "-filter:a", "ebur128=peak=true:framelog=quiet", "-f", "null", "-")
	if _, err := Exec(ctx, o, j.Tools.FFmpeg, args...); err != nil {
		return media.Loudness{}, err
	}
	return media.ParseEBUR128(said.Bytes())
}

// ffmpegResult is a file an ffmpeg recipe wrote, name in the job's folder,
// stamped with the ffmpeg lanes' tools.
func ffmpegResult(j Job, name string) Result {
	return Result{Path: filepath.Join(j.Dir, name), Name: name, ToolVersion: j.Tools.StampOf(FFmpegLane)}
}

// writeResult writes data as an ffmpeg recipe's file name (ffmpegResult).
func writeResult(j Job, name string, data []byte) (Result, error) {
	res := ffmpegResult(j, name)
	return res, os.WriteFile(res.Path, data, 0o644)
}
