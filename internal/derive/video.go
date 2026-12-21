package derive

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/spiffa/spiffa/internal/media"
)

// proxyLongSide is the most a proxy measures on its long side, in pixels.
const proxyLongSide = 1920

// FilmstripTiles is how many frames a filmstrip holds, side by side, each
// filmstripTile px wide.
const (
	FilmstripTiles = 64
	filmstripTile  = 160
)

// Frame is which frame of a video's proxy video-frame cuts, its derived
// file's params: frame Frame of the review timeline, 0-based, Width px
// wide.
type Frame struct {
	Frame int `json:"frame"`
	Width int `json:"width"`
}

// maxFrameWidth is the widest frame video-frame cuts.
const maxFrameWidth = 7680

// videoOf is the first video stream of a job's file, with its review rate.
func videoOf(ctx context.Context, j Job) (media.Info, media.VideoInfo, media.Rate, error) {
	info, err := ProbeMedia(ctx, j.Tools, j.SourcePath)
	if err != nil {
		return media.Info{}, media.VideoInfo{}, media.Rate{}, err
	}
	if info.Video == nil {
		return media.Info{}, media.VideoInfo{}, media.Rate{}, fmt.Errorf("the file has no video stream")
	}
	rate, _ := media.ReviewRate(*info.Video)
	return info, *info.Video, rate, nil
}

// proxyGOP is a proxy's keyframe interval in frames, at every rate: the
// largest whose exact frames the page decodes within 50 ms (median of 100
// random frames of a 1080 × 1920 proxy, docs/operations.md "Media"), as
// the page decodes a frame from its GOP's keyframe on.
const proxyGOP = 6

// proxySize is the size of a video's proxy: upright, as ffmpeg's
// autorotate turns it, at most proxyLongSide on its long side, never
// scaled up, each side even.
func proxySize(v media.VideoInfo) (w, h int) {
	w, h = v.Width, v.Height
	if v.Rotation == 90 || v.Rotation == 270 {
		w, h = h, w
	}
	scale := min(1, float64(proxyLongSide)/float64(max(w, h)))
	even := func(n int) int { return max(2, int(math.Round(float64(n)*scale))/2*2) }
	return even(w), even(h)
}

// videoProxy makes a video's proxy (ProxyRecipe), which every listener
// plays and every frame shown comes from: H.264 yuv420p at the review
// rate, constant, without B-frames, a keyframe every proxyGOP frames, at most
// 1920 px on its long side, upright, HDR tone-mapped, its first sound
// stream as AAC, and its index first.
func videoProxy(ctx context.Context, j Job) (Result, error) {
	_, v, rate, err := videoOf(ctx, j)
	if err != nil {
		return Result{}, err
	}
	w, h := proxySize(v)
	gop := strconv.Itoa(proxyGOP)
	res := ffmpegResult(j, "proxy.mp4")
	err = runFFmpeg(ctx, j, "-i", j.SourcePath, "-map", "0:v:0", "-map", "0:a:0?",
		"-vf", fmt.Sprintf("%s,scale=%d:%d,format=yuv420p", reviewChain(v, rate), w, h), "-fps_mode", "cfr",
		"-c:v", "libx264", "-preset", "veryfast", "-crf", "20", "-profile:v", "high", "-bf", "0", "-g", gop, "-sc_threshold", "0",
		"-c:a", "aac", "-b:a", "192k", "-ar", "48000", "-ac", "2", "-movflags", "+faststart", res.Path)
	return res, err
}

// frameHashes makes a video's frame hashes (FrameHashRecipe): the MD5 of
// each of the original's decoded frames at the review rate, one lowercase
// hash a line, so that line n is frame n of the proxy, and a change of
// Spiffa's own encoder never outdates a note. ffmpeg's framemd5
// goes straight into a file of the job's, never into memory.
func frameHashes(ctx context.Context, j Job) (Result, error) {
	_, _, rate, err := videoOf(ctx, j)
	if err != nil {
		return Result{}, err
	}
	raw, err := os.Create(filepath.Join(j.Dir, "framemd5.txt"))
	if err != nil {
		return Result{}, err
	}
	defer raw.Close()
	o := j.ExecOptions()
	o.Stdout = raw
	args := ffmpegArgs("error", "-i", j.SourcePath, "-map", "0:v:0", "-vf", fmt.Sprintf("fps=%d/%d", rate.Num, rate.Den), "-f", "framemd5", "-")
	if _, err := Exec(ctx, o, j.Tools.FFmpeg, args...); err != nil {
		return Result{}, err
	}
	if _, err := raw.Seek(0, 0); err != nil {
		return Result{}, err
	}
	hashes, err := media.ParseFrameMD5(raw)
	if err != nil {
		return Result{}, err
	}
	if len(hashes) == 0 {
		return Result{}, fmt.Errorf("ffmpeg decoded no frame of the video")
	}
	return writeResult(j, "framehash.txt", []byte(strings.Join(hashes, "\n")+"\n"))
}

// filmstrip makes a video's filmstrip (FilmstripRecipe) from its proxy:
// FilmstripTiles frames spread evenly over it, each filmstripTile px
// wide, side by side in one JPEG.
func filmstrip(ctx context.Context, j Job) (Result, error) {
	info, _, _, err := videoOf(ctx, j)
	if err != nil {
		return Result{}, err
	}
	ms := int(math.Round(info.Duration * 1000))
	if ms <= 0 {
		return Result{}, fmt.Errorf("the video has no duration")
	}
	res := ffmpegResult(j, "filmstrip.jpg")
	err = runFFmpeg(ctx, j, "-i", j.SourcePath, "-map", "0:v:0",
		"-vf", fmt.Sprintf("fps=%d/%d,scale=%d:-2,tile=%dx1", FilmstripTiles*1000, ms, filmstripTile, FilmstripTiles),
		"-frames:v", "1", "-q:v", "4", res.Path)
	return res, err
}

// videoThumb makes a video's thumbnail (VideoThumbRecipe) from the
// original, not the proxy, so that it outlives a proxy the collection
// dropped: through the proxy's chain (reviewChain), from a tenth of the
// way in, the frame ffmpeg's thumbnail filter finds most typical of the
// 50 after it, within 256 × 256 and never scaled up, as JPEG, which every
// ffmpeg writes: Homebrew's has no WebP.
func videoThumb(ctx context.Context, j Job) (Result, error) {
	info, v, rate, err := videoOf(ctx, j)
	if err != nil {
		return Result{}, err
	}
	res := ffmpegResult(j, "thumb.jpg")
	fit := fmt.Sprintf("scale=w='min(%[1]d,iw)':h='min(%[1]d,ih)':force_original_aspect_ratio=decrease", thumbSize)
	err = runFFmpeg(ctx, j, "-ss", strconv.FormatFloat(info.Duration/10, 'f', 3, 64), "-i", j.SourcePath, "-map", "0:v:0",
		"-vf", reviewChain(v, rate)+",thumbnail=50,"+fit, "-frames:v", "1", "-q:v", "3", res.Path)
	return res, err
}

// videoFrame makes a frame of a video's proxy (FrameRecipe), as its params
// (Frame) say, as PNG: an accurate seek to the frame's start, which on the
// constant-rate proxy lands on that frame exactly (frameSeek).
func videoFrame(ctx context.Context, j Job) (Result, error) {
	var p Frame
	if err := json.Unmarshal(j.Derivative.Params, &p); err != nil {
		return Result{}, fmt.Errorf("the frame's params %s: %w", j.Derivative.Params, err)
	}
	if p.Frame < 0 || p.Width < 1 || p.Width > maxFrameWidth {
		return Result{}, fmt.Errorf("the frame's params %s: give a frame from 0 and a width from 1 to %d", j.Derivative.Params, maxFrameWidth)
	}
	_, _, rate, err := videoOf(ctx, j)
	if err != nil {
		return Result{}, err
	}
	res := ffmpegResult(j, "frame.png")
	err = runFFmpeg(ctx, j, "-ss", frameSeek(p.Frame, rate), "-i", j.SourcePath, "-map", "0:v:0", "-frames:v", "1",
		"-vf", fmt.Sprintf("scale=%d:-2", p.Width), res.Path)
	if err != nil {
		return Result{}, err
	}
	if info, err := os.Stat(res.Path); err != nil || info.Size() == 0 {
		return Result{}, fmt.Errorf("the video has no frame %d", p.Frame)
	}
	return res, nil
}

// frameSeek is the start of frame n at rate, in seconds, in whole
// microseconds rounded down, so that float rounding never lands on frame
// n + 1.
func frameSeek(n int, rate media.Rate) string {
	us := int64(n) * int64(rate.Den) * 1_000_000 / int64(rate.Num)
	return fmt.Sprintf("%d.%06d", us/1_000_000, us%1_000_000)
}
