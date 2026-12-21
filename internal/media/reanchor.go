package media

import (
	"encoding/json"
	"math"
	"slices"
)

// Placement is where a note on a video or a sound stands on another
// version of its file: State is current, moved or outdated, and Anchor the
// note's anchor at its new place when it moved.
type Placement struct {
	State  string
	Anchor json.RawMessage
}

// placedOutdated and placedCurrent are a Placement of no new place.
var (
	placedOutdated = Placement{State: "outdated"}
	placedCurrent  = Placement{State: "current"}
)

// ReanchorVideo is where a note on a video, a, written where the frame
// hashes were old, stands where they are new: current when its run
// of hashes, its frames first to last, is the same at the same frames;
// moved, to the frames of the run, when the run is found elsewhere, at the
// place nearest the note's (ties go to the earlier); outdated when the run
// is not found, or its frames are past the end of old or of new.
func ReanchorVideo(a VideoAnchor, old, new FrameHashes) Placement {
	first, last := a.Frames[0], a.Frames[1]
	if last >= len(old) || last >= len(new) {
		return placedOutdated
	}
	run := old[first : last+1]
	if slices.Equal(new[first:last+1], run) {
		return placedCurrent
	}
	found := -1
	for at := 0; at+len(run) <= len(new); at++ {
		if slices.Equal(new[at:at+len(run)], run) && (found < 0 || abs(at-first) < abs(found-first)) {
			found = at
		}
	}
	if found < 0 {
		return placedOutdated
	}
	a.Frames = []int{found, found + len(run) - 1}
	return moved(a)
}

// currentWithin is how far, in ms, a range of a sound may be found from its
// place and still be current.
const currentWithin = 10

// ReanchorAudio is where a note on a sound, a, stands on another sound by
// the comparison c of its range (CompareAudio): current when the least
// difference is at most tol dBFS less than currentWithin ms off its place;
// moved by the shift it was found at when that is further, its start not
// before the sound's; outdated when the difference is over tol, or the
// range would end before the sound starts.
func ReanchorAudio(a AudioAnchor, c AudioCompare, tol float64) Placement {
	switch {
	case c.DiffDB > tol:
		return placedOutdated
	case abs(c.OffsetMs) < currentWithin:
		return placedCurrent
	}
	shift := func(t float64) float64 { return math.Round(t*1000+float64(c.OffsetMs)) / 1000 }
	start := max(0, shift(*a.Start))
	a.Start = &start
	if a.End != nil {
		end := shift(*a.End)
		if end <= start {
			return placedOutdated
		}
		a.End = &end
	}
	return moved(a)
}

// moved is a Placement moved to anchor a.
func moved(a any) Placement {
	raw, err := json.Marshal(a)
	if err != nil {
		panic(err) // an anchor's fields always marshal
	}
	return Placement{State: "moved", Anchor: raw}
}
