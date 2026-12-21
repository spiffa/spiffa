package service

import (
	"cmp"
	"context"
	"encoding/json"
	"log"
	"slices"

	lru "github.com/hashicorp/golang-lru/v2"

	"github.com/spiffa/spiffa/internal/scene"
	"github.com/spiffa/spiffa/internal/store"
)

// drawListsKept is how many parsed draw lists a service keeps, by their
// blob's hash: a list of threads places them on two or so at a time, the
// version on screen's and the versions they were written on.
const drawListsKept = 16

// placedMoved is a scene thread whose spot moved with the scene: its anchor
// at the new place is the thread's placedAnchor.
const placedMoved = "moved"

// newDrawLists is the cache of parsed draw lists a service keeps.
func newDrawLists() *lru.Cache[string, *scene.DrawList] {
	c, err := lru.New[string, *scene.DrawList](drawListsKept)
	if err != nil {
		panic(err) // lru.New refuses only a size below 1
	}
	return c
}

// drawList is the draw list in the stored file with that hash
// (scene.Parse), parsed once while it is among the drawListsKept used last.
// Its readers must not change it.
func (s *Service) drawList(hash string) (*scene.DrawList, error) {
	if dl, ok := s.drawLists.Get(hash); ok {
		return dl, nil
	}
	f, err := s.OpenBlob(hash)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	dl, err := scene.Parse(f)
	if err != nil {
		return nil, err
	}
	s.drawLists.Add(hash, dl)
	return dl, nil
}

// checkSceneAnchor refuses the anchor of a new thread on a scene unless it
// is none, for a general comment, or a scene anchor scene.ParseAnchor
// takes; the refusal is ParseAnchor's reason.
func checkSceneAnchor(anchor json.RawMessage) error {
	if noAnchor(anchor) {
		return nil
	}
	if _, err := scene.ParseAnchor(anchor); err != nil {
		return invalidf("%s", err)
	}
	return nil
}

// scenePlacement is where a scene thread stands on the placer's version,
// on the draw list of its file role (else of its
// view's role): current when it was written on that version; a Screenshot
// current while that version's draw list is the very file it was made on,
// else outdated; any other shape as scene.Reanchor carries it from the draw
// list it was written on (none when that file is missing) to that
// version's, and when it moved, its anchor at the new place. It is unknown
// when a draw list cannot be read, which is logged, and none for an anchor
// scene.ParseAnchor refuses.
func (p *placer) scenePlacement(ctx context.Context, th store.Thread) (string, json.RawMessage, error) {
	a, err := scene.ParseAnchor(th.Anchor)
	switch {
	case err != nil:
		return placedNone, nil, nil
	case th.VersionID == p.on.ID:
		return placedCurrent, nil, nil
	}
	var view string
	if a.View != nil {
		view = a.View.Role
	}
	role := cmp.Or(th.FileRole, view)
	written, err := p.drawListFile(ctx, th.VersionID, role)
	if err != nil {
		return "", nil, err
	}
	shown, err := p.drawListFile(ctx, p.on.ID, role)
	if err != nil {
		return "", nil, err
	}
	if a.Shape == "screenshot" {
		if written != nil && shown != nil && written.Hash == shown.Hash {
			return placedCurrent, nil, nil
		}
		return placedOutdated, nil, nil
	}
	old, readOld := p.parsed(written)
	next, readNext := p.parsed(shown)
	if !readOld || !readNext {
		return placedUnknown, nil, nil
	}
	placed := scene.Reanchor(a, old, next)
	if placed.State != placedMoved {
		return placed.State, nil, nil
	}
	moved, err := json.Marshal(placed.Anchor)
	return placedMoved, moved, err
}

// drawListFile is a version's draw list of a role, nil when it has none of
// that role or it is missing.
func (p *placer) drawListFile(ctx context.Context, versionID, role string) (*store.File, error) {
	list, err := p.versionFiles(ctx, versionID)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(list, func(f store.File) bool { return f.Role == role && f.Missing == "" })
	if i < 0 {
		return nil, nil
	}
	return &list[i], nil
}

// parsed is a draw list file's draw list, nil for no file, and false when
// it cannot be read, which is logged.
func (p *placer) parsed(f *store.File) (*scene.DrawList, bool) {
	if f == nil {
		return nil, true
	}
	dl, err := p.s.drawList(f.Hash)
	if err != nil {
		log.Printf("the draw list %s of %s for placing its threads: %v", f.Name, p.asset.Slug, err)
		return nil, false
	}
	return dl, true
}
