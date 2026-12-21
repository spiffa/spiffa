// Package media reads what ffmpeg and ffprobe say about video and sound
// files, and counts their frames and time. It imports nothing of Spiffa's.
package media

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
)

// Rate is a frame rate as a fraction, Num frames in Den seconds, such as
// 30000/1001 for 29.97 fps; in JSON [num, den].
type Rate struct{ Num, Den int }

// standardRates are the rates a variable frame rate is snapped to: 23.976,
// 24, 25, 29.97, 30, 48, 50, 59.94 and 60.
var standardRates = []Rate{{24000, 1001}, {24, 1}, {25, 1}, {30000, 1001}, {30, 1}, {48, 1}, {50, 1}, {60000, 1001}, {60, 1}}

// Seconds is when frame, 0-based, starts.
func (r Rate) Seconds(frame int) float64 {
	return float64(frame*r.Den) / float64(r.Num)
}

// FrameAt is the frame on screen at seconds: the last that starts at or
// before it, give or take a nanosecond of rounding.
func (r Rate) FrameAt(seconds float64) int {
	return int(math.Floor(seconds*float64(r.Num)/float64(r.Den) + 1e-9))
}

// String is the rate in frames per second, rounded to 3 decimals: "24",
// "29.97", "23.976".
func (r Rate) String() string {
	return strconv.FormatFloat(math.Round(r.fps()*1000)/1000, 'f', -1, 64)
}

func (r Rate) fps() float64 { return float64(r.Num) / float64(r.Den) }

func (r Rate) MarshalJSON() ([]byte, error) {
	return json.Marshal([2]int{r.Num, r.Den})
}

func (r *Rate) UnmarshalJSON(data []byte) error {
	var pair [2]int
	if err := json.Unmarshal(data, &pair); err != nil {
		return fmt.Errorf("a rate is [num, den]: %w", err)
	}
	r.Num, r.Den = pair[0], pair[1]
	return nil
}

// Timecode is seconds as mm:ss.mmm, with the hours first from an hour on.
func Timecode(seconds float64) string {
	ms := int64(math.Round(seconds * 1000))
	h, m, s, frac := ms/3_600_000, ms/60_000%60, ms/1000%60, ms%1000
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d.%03d", h, m, s, frac)
	}
	return fmt.Sprintf("%02d:%02d.%03d", m, s, frac)
}
