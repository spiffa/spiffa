package media

// Stats is the media-stats recipe's JSON of a video or sound file:
// spiffaMedia is its format's version, 1; video and audio are null when the
// file has no such stream.
type Stats struct {
	SpiffaMedia int         `json:"spiffaMedia"`
	Duration    float64     `json:"duration"`
	Video       *VideoStats `json:"video"`
	Audio       *AudioStats `json:"audio"`
}

// VideoStats is a file's first video stream: Rate is its review rate
// (ReviewRate) and VFR whether its source's rate varies; HDR is whether
// its transfer is HLG or PQ.
type VideoStats struct {
	Codec    string `json:"codec"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	Rotation int    `json:"rotation"`
	Rate     Rate   `json:"rate"`
	VFR      bool   `json:"vfr"`
	PixFmt   string `json:"pixFmt"`
	Transfer string `json:"transfer"`
	HDR      bool   `json:"hdr"`
}

// AudioStats is a file's first sound stream, Rate its sample rate, and its
// loudness.
type AudioStats struct {
	Codec    string `json:"codec"`
	Rate     int    `json:"rate"`
	Channels int    `json:"channels"`
	Loudness
}

// StatsChanges is how much cur differs from prev, cur's value less prev's,
// under the keys duration, integrated, lra and truePeak; a key is present
// only when both have its value.
func StatsChanges(prev, cur Stats) map[string]float64 {
	changes := map[string]float64{"duration": cur.Duration - prev.Duration}
	if prev.Audio == nil || cur.Audio == nil {
		return changes
	}
	for key, pair := range map[string][2]*float64{
		"integrated": {prev.Audio.Integrated, cur.Audio.Integrated},
		"lra":        {prev.Audio.LRA, cur.Audio.LRA},
		"truePeak":   {prev.Audio.TruePeak, cur.Audio.TruePeak},
	} {
		if pair[0] != nil && pair[1] != nil {
			changes[key] = *pair[1] - *pair[0]
		}
	}
	return changes
}
