package media

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Info is what ffprobe says of a file: its length in seconds and its first
// video and first sound stream, each nil when it has none.
type Info struct {
	Duration float64
	Video    *VideoInfo
	Audio    *AudioInfo
}

// VideoInfo is a video stream. Width and Height are as stored; Rotation is
// the display matrix's turn anticlockwise in degrees, 0–359. Transfer is
// ffprobe's color_transfer, such as arib-std-b67 for HLG, empty when it
// names none.
type VideoInfo struct {
	Codec                    string
	Width, Height, Rotation  int
	RFrameRate, AvgFrameRate Rate
	PixFmt, Transfer         string
}

// AudioInfo is a sound stream.
type AudioInfo struct {
	Codec                string
	SampleRate, Channels int
}

// ParseProbe reads the JSON of ffprobe -print_format json -show_format
// -show_streams. A cover picture in a sound file is not its video.
func ParseProbe(ffprobeJSON []byte) (Info, error) {
	var probe struct {
		Format struct {
			Duration string `json:"duration"`
		} `json:"format"`
		Streams []struct {
			CodecType    string `json:"codec_type"`
			CodecName    string `json:"codec_name"`
			Width        int    `json:"width"`
			Height       int    `json:"height"`
			RFrameRate   string `json:"r_frame_rate"`
			AvgFrameRate string `json:"avg_frame_rate"`
			PixFmt       string `json:"pix_fmt"`
			Transfer     string `json:"color_transfer"`
			SampleRate   string `json:"sample_rate"`
			Channels     int    `json:"channels"`
			Disposition  struct {
				AttachedPic int `json:"attached_pic"`
			} `json:"disposition"`
			SideData []struct {
				Rotation *float64 `json:"rotation"`
			} `json:"side_data_list"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(ffprobeJSON, &probe); err != nil {
		return Info{}, fmt.Errorf("ffprobe's JSON: %w", err)
	}
	var info Info
	if d := probe.Format.Duration; d != "" {
		var err error
		if info.Duration, err = strconv.ParseFloat(d, 64); err != nil {
			return Info{}, fmt.Errorf("ffprobe's duration %q: %w", d, err)
		}
	}
	for _, s := range probe.Streams {
		switch {
		case s.CodecType == "video" && info.Video == nil && s.Disposition.AttachedPic == 0:
			v := &VideoInfo{Codec: s.CodecName, Width: s.Width, Height: s.Height, PixFmt: s.PixFmt, Transfer: s.Transfer}
			var err error
			if v.RFrameRate, err = parseRate(s.RFrameRate); err != nil {
				return Info{}, err
			}
			if v.AvgFrameRate, err = parseRate(s.AvgFrameRate); err != nil {
				return Info{}, err
			}
			for _, side := range s.SideData {
				if side.Rotation != nil {
					v.Rotation = (int(math.Round(*side.Rotation))%360 + 360) % 360
				}
			}
			info.Video = v
		case s.CodecType == "audio" && info.Audio == nil:
			rate, err := strconv.Atoi(s.SampleRate)
			if err != nil {
				return Info{}, fmt.Errorf("ffprobe's sample rate %q: %w", s.SampleRate, err)
			}
			info.Audio = &AudioInfo{Codec: s.CodecName, SampleRate: rate, Channels: s.Channels}
		}
	}
	return info, nil
}

// parseRate reads ffprobe's "30000/1001"; a stream without timing has
// "0/0".
func parseRate(s string) (Rate, error) {
	num, den, ok := strings.Cut(s, "/")
	n, err1 := strconv.Atoi(num)
	d, err2 := strconv.Atoi(den)
	if !ok || err1 != nil || err2 != nil {
		return Rate{}, fmt.Errorf("ffprobe's frame rate %q is not num/den", s)
	}
	return Rate{n, d}, nil
}

// ReviewRate is the constant rate a video is reviewed at, its frames
// counted on, and whether its source has a variable frame rate. A source is
// VFR when its r_frame_rate and avg_frame_rate differ by more than 0.1 %,
// or when r is above 120, a container's timebase such as 90000/1 rather
// than a frame rate. A constant rate source keeps r; a VFR source takes
// its average, snapped to the nearest standard rate within 2 %, else
// rounded to whole frames.
func ReviewRate(v VideoInfo) (r Rate, vfr bool) {
	avg := v.AvgFrameRate
	if avg.Num <= 0 || avg.Den <= 0 {
		avg = v.RFrameRate
	}
	fps, avgFPS := v.RFrameRate.fps(), avg.fps()
	if fps <= 120 && math.Abs(fps-avgFPS)/avgFPS <= 0.001 {
		return v.RFrameRate, false
	}
	nearest, gap := Rate{}, math.Inf(1)
	for _, s := range standardRates {
		if d := math.Abs(avgFPS - s.fps()); d <= 0.02*s.fps() && d < gap {
			nearest, gap = s, d
		}
	}
	if nearest == (Rate{}) {
		nearest = Rate{max(1, int(math.Round(avgFPS))), 1}
	}
	return nearest, true
}
