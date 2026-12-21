package service

import (
	"context"
	"encoding/json"
	"log"
	"strings"

	lru "github.com/hashicorp/golang-lru/v2"

	"github.com/spiffa/spiffa/internal/derive"
	"github.com/spiffa/spiffa/internal/media"
	"github.com/spiffa/spiffa/internal/store"
)

// frameHashesKept is how many videos' parsed frame hashes Spiffa keeps, by
// their blob's hash: a list of threads compares the same two many times.
const frameHashesKept = 16

// frameHashes are the parsed frame hashes Spiffa keeps (videoFrameHashes).
var frameHashes = func() *lru.Cache[string, media.FrameHashes] {
	c, err := lru.New[string, media.FrameHashes](frameHashesKept)
	if err != nil {
		panic(err) // lru.New refuses only a size below 1
	}
	return c
}()

// momentSeconds is the stretch of sound from a moment's start that stands
// for a note on a moment of a sound, which has no end: compared and
// pictured as a range.
const momentSeconds = 0.5

// lowestBand is the least low edge of a band Spiffa filters by, in Hz: a
// note's band from 0 Hz passes everything under its high edge.
const lowestBand = 1.0

// videoPlacement is where a note on a video stands on the placer's
// version (mediaFiles): current on the same file; else, once both files'
// frame hashes are made (derive.FrameHashRecipe, asked for now when they
// never were or a collection dropped them), as media.ReanchorVideo places
// its frames, with its anchor at the new frames when it moved; unknown
// meanwhile, when either file's hashes failed or cannot be read, or
// without a queue of derived files.
func (p *placer) videoPlacement(ctx context.Context, th store.Thread) (string, json.RawMessage, error) {
	a, err := media.ParseVideoAnchor(th.Anchor)
	if err != nil || a.Screenshot != nil && !shotOnAsset(a.Screenshot, th.AssetSlug) {
		return placedNone, nil, nil
	}
	then, now, state, err := p.mediaFiles(ctx, th, a.Name, "video")
	if err != nil || state != "" {
		return state, nil, err
	}
	old := p.s.videoFrameHashes(ctx, th.AssetID, then)
	shown := p.s.videoFrameHashes(ctx, th.AssetID, now)
	if old == nil || shown == nil {
		return placedUnknown, nil, nil
	}
	placed := media.ReanchorVideo(a, old, shown)
	return placed.State, placed.Anchor, nil
}

// audioPlacement is where a note on a sound stands on the placer's
// version (mediaFiles): current on the same file; else, once the note's
// range (audioRange) of the written file is compared with the shown one
// (derive.AudioCompareRecipe, asked for now when it never was or a
// collection dropped it), as media.ReanchorAudio places it at
// media.AudioTolerance, with its anchor at the new place when it moved;
// unknown meanwhile, or when the comparison failed (the other file gone)
// or cannot be read.
func (p *placer) audioPlacement(ctx context.Context, th store.Thread) (string, json.RawMessage, error) {
	a, err := media.ParseAudioAnchor(th.Anchor)
	if err != nil || a.Screenshot != nil && !shotOnAsset(a.Screenshot, th.AssetSlug) {
		return placedNone, nil, nil
	}
	then, now, state, err := p.mediaFiles(ctx, th, a.Name, "audio")
	if err != nil || state != "" {
		return state, nil, err
	}
	if p.s.derive == nil {
		return placedUnknown, nil, nil
	}
	start, end := audioRange(a)
	low, high := audioBand(a)
	d, err := p.s.derive.Request(ctx, derive.Request{Source: then.Hash, Recipe: derive.AudioCompareRecipe, Priority: comparePriority,
		Params: derive.AudioCompare{Other: now.Hash, Start: start, End: end, Low: low, High: high}, AssetID: th.AssetID, VersionID: then.VersionID})
	if err != nil {
		if ctx.Err() != nil {
			return "", nil, ctx.Err()
		}
		log.Printf("comparing the sound of a note of %s: %v", p.asset.Slug, err)
		return placedUnknown, nil, nil
	}
	if d.State != "done" {
		return placedUnknown, nil, nil
	}
	p.s.touch(ctx, d.DerivativeKey)
	raw, err := p.s.readBlob(d.Output)
	var c media.AudioCompare
	if err == nil {
		err = json.Unmarshal(raw, &c)
	}
	if err != nil {
		log.Printf("the comparison of a note's sound of %s: %v", p.asset.Slug, err)
		return placedUnknown, nil, nil
	}
	placed := media.ReanchorAudio(a, c, media.AudioTolerance)
	return placed.State, placed.Anchor, nil
}

// comparePriority is a comparison's place in the ffmpeg lane: as a
// picture's placement grid, the notes placed by it are on screen.
const comparePriority = 10

// mediaFiles are the file a note on a video or a sound (medium "video" or
// "audio") was written on, by the thread's role and the anchor's name
// (noteMediaFile), and the file it stands on in the placer's version: the
// one of the same role and name, else the role's first. state is current
// when they are the same blob, outdated when that version has no file of
// the role, unknown when either file is purged or missing or the written
// one is no longer found; "" when the two are to be compared.
func (p *placer) mediaFiles(ctx context.Context, th store.Thread, name, medium string) (then, now store.File, state string, err error) {
	then, held, err := p.s.noteMediaFile(ctx, th, name, medium)
	if err != nil || !held {
		return then, now, placedUnknown, err
	}
	list, err := p.s.st.Files(ctx, p.on.ID)
	if err != nil {
		return then, now, "", err
	}
	found := false
	for _, f := range list {
		if f.Role != then.Role {
			continue
		}
		if !found || f.Name == then.Name {
			now, found = f, true
		}
		if f.Name == then.Name {
			break
		}
	}
	switch {
	case !found:
		return then, now, placedOutdated, nil
	case now.Hash == "":
		return then, now, placedUnknown, nil
	case now.Hash == then.Hash:
		return then, now, placedCurrent, nil
	}
	return then, now, "", nil
}

// shotOnAsset tells whether a Screenshot shows a panel of the asset slug.
func shotOnAsset(sh *media.Shot, slug string) bool {
	for _, panel := range sh.Panels {
		if panel.Asset == slug {
			return true
		}
	}
	return false
}

// audioRange is the range of a sound a note is about: its start to its
// end, or for a moment momentSeconds from it.
func audioRange(a media.AudioAnchor) (start, end float64) {
	if a.End != nil {
		return *a.Start, *a.End
	}
	return *a.Start, *a.Start + momentSeconds
}

// audioBand is the band a note on a sound is about, nil for none; its low
// edge is at least lowestBand.
func audioBand(a media.AudioAnchor) (low, high *float64) {
	if a.Low == nil {
		return nil, nil
	}
	l := max(*a.Low, lowestBand)
	return &l, a.High
}

// videoFrameHashes are the frame hashes of a video file f of the asset
// assetID (derive.FrameHashRecipe), asked for when they never were, parsed
// once while they are among the frameHashesKept used last; nil while they
// are pending or failed, or when they cannot be read, which is logged.
// Their readers must not change them.
func (s *Service) videoFrameHashes(ctx context.Context, assetID string, f store.File) media.FrameHashes {
	if s.derive == nil {
		return nil
	}
	d, ok := s.shownOf(ctx, derive.FileRequest(derive.FrameHashRecipe, f, assetID))
	if !ok || d.State != "done" {
		return nil
	}
	if hashes, ok := frameHashes.Get(d.Output); ok {
		return hashes
	}
	raw, err := s.readBlob(d.Output)
	if err != nil {
		log.Printf("the frame hashes of %s for placing its notes: %v", f.Hash, err)
		return nil
	}
	hashes := media.FrameHashes(strings.Fields(string(raw)))
	frameHashes.Add(d.Output, hashes)
	return hashes
}
