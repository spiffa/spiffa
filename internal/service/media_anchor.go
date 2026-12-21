package service

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/spiffa/spiffa/internal/media"
	"github.com/spiffa/spiffa/internal/store"
)

// checkVideoAnchor checks the anchor of a new thread on a video of version
// v, the file of the thread's role fileRole ("" for any) named by the
// anchor (mediaFileOf), and returns it to store. None passes, for a general
// comment. Any other anchor must be a video anchor's shape
// (media.ParseVideoAnchor), with every Screenshot panel's role one Spiffa
// knows, on a video file of v; once the file's media stats are made, at
// the file's review rate. A refusal is a store.ErrInvalid that names the
// field, or the file.
func (s *Service) checkVideoAnchor(ctx context.Context, v store.Version, fileRole string, anchor json.RawMessage) (json.RawMessage, error) {
	if noAnchor(anchor) {
		return anchor, nil
	}
	a, err := media.ParseVideoAnchor(anchor)
	if err != nil {
		return nil, invalidf("%v", err)
	}
	if err := checkPanelRoles("video", a.Screenshot); err != nil {
		return nil, err
	}
	f, err := s.mediaFileOf(ctx, v, fileRole, a.Name, "video")
	if err != nil {
		return nil, err
	}
	if stats := s.madeMediaStats(ctx, v, f); stats != nil && stats.Video != nil && !sameRate(stats.Video.Rate, *a.Rate) {
		r := stats.Video.Rate
		return nil, invalidf("video anchor: rate: this video counts frames at %s fps, [%d, %d]", r, r.Num, r.Den)
	}
	return anchor, nil
}

// sameRate tells whether two rates count the same frames, as 24/1 and
// 48/2 do.
func sameRate(a, b media.Rate) bool {
	return a.Num*b.Den == b.Num*a.Den
}

// checkAudioAnchor checks the anchor of a new thread on a sound of version
// v, as checkVideoAnchor does a video's: an audio anchor's shape
// (media.ParseAudioAnchor) on a sound file of v, whose band, once the
// file's media stats are made, is under half its sample rate.
func (s *Service) checkAudioAnchor(ctx context.Context, v store.Version, fileRole string, anchor json.RawMessage) (json.RawMessage, error) {
	if noAnchor(anchor) {
		return anchor, nil
	}
	a, err := media.ParseAudioAnchor(anchor)
	if err != nil {
		return nil, invalidf("%v", err)
	}
	if err := checkPanelRoles("audio", a.Screenshot); err != nil {
		return nil, err
	}
	f, err := s.mediaFileOf(ctx, v, fileRole, a.Name, "audio")
	if err != nil {
		return nil, err
	}
	if stats := s.madeMediaStats(ctx, v, f); a.High != nil && stats != nil && stats.Audio != nil && *a.High > float64(stats.Audio.Rate)/2 {
		return nil, invalidf("audio anchor: high: %s holds pitches up to %d Hz, half its sample rate of %d Hz", f.Name, stats.Audio.Rate/2, stats.Audio.Rate)
	}
	return anchor, nil
}

// checkPanelRoles refuses a Screenshot of a kind's viewer with a panel of
// a role Spiffa does not know; none passes.
func checkPanelRoles(kind string, sh *media.Shot) error {
	if sh == nil {
		return nil
	}
	for i, p := range sh.Panels {
		if !store.ValidRole(p.Role) {
			return invalidf("%s anchor: screenshot.panels[%d].role: %q is no file role", kind, i, p.Role)
		}
	}
	return nil
}

// mediaFileOf is the file of version v a note on a video or a sound
// (medium "video" or "audio") is on: the one named name of the role (any
// role for ""), as fileOf finds it; without a name the role's one file,
// or with no role v's one file of the medium. It must be of the medium's
// MIME type; a refusal names the file, or how many there are to name one
// of.
func (s *Service) mediaFileOf(ctx context.Context, v store.Version, role, name, medium string) (store.File, error) {
	what := medium + " anchor"
	list, err := s.st.Files(ctx, v.ID)
	if err != nil {
		return store.File{}, err
	}
	of := func(f store.File) bool { return strings.HasPrefix(f.MIME, medium+"/") }
	var f store.File
	if name != "" {
		if f, err = fileOf(list, v, role, name, what); err != nil {
			return store.File{}, err
		}
	} else {
		var found []store.File
		for _, f := range list {
			if role != "" && f.Role == role || role == "" && of(f) {
				found = append(found, f)
			}
		}
		switch {
		case len(found) == 0 && role != "":
			return store.File{}, invalidf("%s: v%d has no %s file", what, v.Number, role)
		case len(found) == 0:
			return store.File{}, invalidf("%s: v%d has no %s file", what, v.Number, medium)
		case len(found) > 1 && role != "":
			return store.File{}, invalidf("%s: name: name the file: %s holds %d files", what, role, len(found))
		case len(found) > 1:
			return store.File{}, invalidf("%s: name: name the file and give the thread's file role: v%d has %d %s files", what, v.Number, len(found), medium)
		}
		f = found[0]
	}
	if !of(f) {
		return store.File{}, invalidf("%s: name: %s is not a %s file (%s)", what, f.Name, medium, f.MIME)
	}
	return f, nil
}

// madeMediaStats are the media stats of a video or sound file f of
// version v once they are made (shownMediaStats); nil meanwhile, or
// without a queue of derived files.
func (s *Service) madeMediaStats(ctx context.Context, v store.Version, f store.File) *media.Stats {
	if s.derive == nil {
		return nil
	}
	return s.shownMediaStats(ctx, v.AssetID, f)
}

// mediaNoteKind is the kind of note a video or audio anchor is, as its
// draft key names it (noteKind): a video's screenshot, rectangle or pin; a
// sound's screenshot, area (a band), span (a range) or pin; "" for an
// anchor that is neither's shape.
func mediaNoteKind(anchor json.RawMessage) string {
	if a, err := media.ParseVideoAnchor(anchor); err == nil {
		switch {
		case a.Screenshot != nil:
			return "screenshot"
		case a.Rect != nil:
			return "rectangle"
		}
		return "pin"
	}
	if a, err := media.ParseAudioAnchor(anchor); err == nil {
		switch {
		case a.Screenshot != nil:
			return "screenshot"
		case a.Low != nil:
			return "area"
		case a.End != nil:
			return "span"
		}
		return "pin"
	}
	return ""
}
