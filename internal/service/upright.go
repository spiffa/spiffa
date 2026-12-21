package service

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"

	"github.com/spiffa/spiffa/internal/derive"
	"github.com/spiffa/spiffa/internal/files"
	"github.com/spiffa/spiffa/internal/store"
)

// TurnPicturesUpright brings the pictures a release before this one
// recorded into Spiffa's upright frame (files.Picture), once, as the
// server starts: each picture whose size Spiffa recorded without its
// orientation (store.UnturnedPictures) is read again (files.ImageInfo) and
// gets its orientation and its size upright. For the ones that their EXIF
// turns, after a snapshot of the database (labelled before-upright), in
// one write:
//
//   - each note on such a picture gets its upright size, and a note pinned
//     in the stored frame gets its spot (point or rect) and its view's rect
//     turned upright (files.UprightPoint);
//   - each Screenshot pin on a panel that shows such a picture, on a note of
//     any picture, gets its point turned upright when it was pinned in the
//     stored frame: a pin is a point on its panel's picture, in the frame
//     the page drew that picture in;
//   - its zoom tiles, placement grid and regions of a rev before
//     derive.UprightRev are dropped, so none is shown stale, sideways, while
//     the upright ones are made; a collection removes their files.
//
// A note, or a pin, was made in the stored frame (storedFrame) when the
// page drew the picture's zoom tiles, which rev 1 cut as stored (the tiles
// were done before the note), when the picture is a WebP or a TIFF, which
// browsers do not turn (a TIFF they never draw), or when an agent wrote
// it, as Spiffa's sizes and crops were stored; else the page drew the
// picture whole, a JPEG or a PNG the browser turned upright, and the spot
// stays. How many of each moved and stayed is logged per picture.
//
// A picture whose bytes cannot be read is logged and left for the next
// start. A second run finds nothing to do.
func (s *Service) TurnPicturesUpright(ctx context.Context) error {
	rows, err := s.st.UnturnedPictures(ctx)
	if err != nil {
		return err
	}
	tilesAt := map[string]string{}
	var plain []uprightFile // upright as stored
	var turned []turnedFile
	for _, f := range rows {
		p, err := files.ImageInfo(s.fs.Path(f.Hash))
		if err != nil {
			log.Printf("%s (file %d) is no picture Spiffa reads (%v): its orientation is not recorded", f.Name, f.ID, cmp.Or(errors.Unwrap(err), err))
			continue
		}
		if p.Orientation == 1 {
			plain = append(plain, uprightFile{f, p})
			continue
		}
		at, ok := tilesAt[f.Hash] // versions may share the blob
		if !ok {
			if at, err = s.tilesDoneAt(ctx, f.Hash); err != nil {
				return err
			}
			tilesAt[f.Hash] = at
		}
		turned = append(turned, turnedFile{uprightFile: uprightFile{f, p}, tilesAt: at})
	}
	if err := s.recordUpright(ctx, plain); err != nil {
		return err
	}
	if len(turned) == 0 {
		return nil
	}
	m, err := s.uprightMoves(ctx, turned)
	if err != nil {
		return err
	}
	snap, err := s.st.Snapshot(ctx, "before-upright")
	if err != nil {
		return err
	}
	err = s.st.Write(ctx, func(tx *store.Tx) error {
		for _, t := range turned {
			if err := tx.SetFilePicture(t.f.ID, t.p.MIME, t.p.W, t.p.H, t.p.Orientation); err != nil && !errors.Is(err, store.ErrNotFound) {
				return err
			}
			for _, recipe := range derive.UprightRecipes {
				if err := tx.DropDerivativesBelow(t.f.Hash, recipe, derive.UprightRev); err != nil {
					return err
				}
			}
		}
		for id, anchor := range m.anchors {
			if err := tx.SetThreadAnchor(id, anchor); err != nil {
				return err
			}
		}
		for id, data := range m.data {
			if err := tx.SetCommentData(id, data); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, t := range turned {
		log.Printf("%s (file %d) turned upright as its EXIF says (orientation %d): %d notes and pins moved from the stored frame, %d kept as the page drew it upright",
			t.f.Name, t.f.ID, t.p.Orientation, t.moved, t.kept)
	}
	log.Printf("turned %d pictures upright; the database before is %s", len(turned), snap)
	return nil
}

// recordUpright records the orientation 1 of pictures upright as stored,
// in one write; a row gone meanwhile is passed by.
func (s *Service) recordUpright(ctx context.Context, plain []uprightFile) error {
	if len(plain) == 0 {
		return nil
	}
	return s.st.Write(ctx, func(tx *store.Tx) error {
		for _, u := range plain {
			if err := tx.SetFilePicture(u.f.ID, u.p.MIME, u.p.W, u.p.H, 1); err != nil && !errors.Is(err, store.ErrNotFound) {
				return err
			}
		}
		return nil
	})
}

// uprightFile is a version file and what it is as a picture.
type uprightFile struct {
	f store.File
	p files.Picture
}

// turnedFile is a picture its EXIF turns (TurnPicturesUpright): tilesAt
// is when its first tiles cut as stored were done (tilesDoneAt), moved
// and kept count its notes and pins turned upright and left as they were.
type turnedFile struct {
	uprightFile
	tilesAt     string
	moved, kept int
}

// uprightMoved are the new anchors of notes, by thread id, and the new
// data of Screenshots' root comments, by comment id, as the turned
// pictures move them upright (TurnPicturesUpright).
type uprightMoved struct {
	anchors map[string]json.RawMessage
	data    map[string]json.RawMessage
}

// uprightMoves reads every note and works out where the turned pictures
// move it (TurnPicturesUpright), counting into each turned file's moved
// and kept.
func (s *Service) uprightMoves(ctx context.Context, turned []turnedFile) (uprightMoved, error) {
	m := uprightMoved{anchors: map[string]json.RawMessage{}, data: map[string]json.RawMessage{}}
	threads, err := s.st.Threads(ctx, store.ThreadQuery{})
	if err != nil {
		return m, err
	}
	kinds, projects := map[string]string{}, map[string]string{}
	// stored tells whether thread th's spots on the turned picture t were
	// pinned in its stored frame
	stored := func(th store.Thread, t *turnedFile) (bool, error) {
		kind, ok := kinds[th.CreatedBy]
		if !ok {
			who, err := s.st.Principal(ctx, th.CreatedBy)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				return false, err
			}
			kind, kinds[th.CreatedBy] = who.Kind, who.Kind
		}
		yes := t.p.MIME == "image/webp" || t.p.MIME == "image/tiff" || kind == "agent" || (t.tilesAt != "" && t.tilesAt < th.Created)
		if yes {
			t.moved++
		} else {
			t.kept++
		}
		return yes, nil
	}
	// projectOf is the project of an asset, as a panel names its asset by
	// slug in the project of the note's asset
	projectOf := func(assetID string) (string, error) {
		p, ok := projects[assetID]
		if !ok {
			a, err := s.st.AssetByID(ctx, assetID)
			if err != nil {
				return "", err
			}
			p, projects[assetID] = a.Project, a.Project
		}
		return p, nil
	}
	// the turned files by what a panel names: project, asset slug, version
	// number, role and name
	byPanel := map[string]*turnedFile{}
	for i := range turned {
		t := &turned[i]
		v, err := s.st.VersionByID(ctx, t.f.VersionID)
		if err != nil {
			return m, err
		}
		a, err := s.st.AssetByID(ctx, v.AssetID)
		if err != nil {
			return m, err
		}
		projects[a.ID] = a.Project
		byPanel[panelKey(a.Project, a.Slug, v.Number, t.f.Role, t.f.Name)] = t
	}
	for _, th := range threads {
		var head struct {
			Kind       string           `json:"kind"`
			Name       string           `json:"name"`
			Screenshot *imageScreenshot `json:"screenshot"`
		}
		if json.Unmarshal(th.Anchor, &head) != nil || head.Kind != "image" {
			continue
		}
		for i := range turned {
			t := &turned[i]
			if th.VersionID != t.f.VersionID || head.Name != t.f.Name || (th.FileRole != "" && th.FileRole != t.f.Role) {
				continue
			}
			yes, err := stored(th, t)
			if err != nil {
				return m, err
			}
			anchor, err := uprightAnchor(th.Anchor, t.p, yes)
			if err != nil {
				log.Printf("thread %s's anchor on %s stays as it is: %v", th.ID, t.f.Name, err)
				continue
			}
			m.anchors[th.ID] = anchor
		}
		if head.Screenshot == nil || len(head.Screenshot.Panels) == 0 || len(th.Comments) == 0 || len(th.Comments[0].Data) == 0 {
			continue
		}
		project, err := projectOf(th.AssetID)
		if err != nil {
			return m, err
		}
		root := th.Comments[0]
		data, err := uprightPins(root.Data, func(panel int) *turnedFile {
			if panel < 0 || panel >= len(head.Screenshot.Panels) {
				return nil
			}
			pn := head.Screenshot.Panels[panel]
			return byPanel[panelKey(project, pn.Asset, pn.Version, pn.Role, pn.Name)]
		}, func(t *turnedFile) (bool, error) { return stored(th, t) })
		if err != nil {
			log.Printf("the pins of thread %s's Screenshot stay as they are: %v", th.ID, err)
			continue
		}
		if data != nil {
			m.data[root.ID] = data
		}
	}
	return m, nil
}

// panelKey is what a Screenshot's panel names a picture file by.
func panelKey(project, slug string, version int, role, name string) string {
	return fmt.Sprintf("%q %q %d %q %q", project, slug, version, role, name)
}

// uprightPins is a Screenshot's root comment data with each pin's point on
// a turned picture (turnedOf its panel, nil for none) turned upright when
// it was pinned in the stored frame (stored); every other field as it
// was. It is nil when no pin moves.
func uprightPins(data json.RawMessage, turnedOf func(panel int) *turnedFile, stored func(*turnedFile) (bool, error)) (json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil || fields["pins"] == nil {
		return nil, nil // not a Screenshot's pins: nothing on a picture
	}
	var pins []map[string]json.RawMessage
	if err := json.Unmarshal(fields["pins"], &pins); err != nil {
		return nil, err
	}
	moved := false
	for _, pin := range pins {
		var at struct {
			Point []float64 `json:"point"`
		}
		if raw := pin["pin"]; raw == nil || string(raw) == "null" || json.Unmarshal(raw, &at) != nil || len(at.Point) != 2 {
			continue // off the picture
		}
		var panel int
		if raw := pin["panel"]; raw != nil {
			if err := json.Unmarshal(raw, &panel); err != nil {
				return nil, err
			}
		}
		t := turnedOf(panel)
		if t == nil {
			continue
		}
		yes, err := stored(t)
		if err != nil {
			return nil, err
		}
		if !yes {
			continue
		}
		var spot map[string]json.RawMessage
		if err := json.Unmarshal(pin["pin"], &spot); err != nil {
			return nil, err
		}
		x, y := files.UprightPoint(t.p.Orientation, at.Point[0], at.Point[1])
		if spot["point"], err = json.Marshal([]float64{x, y}); err != nil {
			return nil, err
		}
		if pin["pin"], err = json.Marshal(spot); err != nil {
			return nil, err
		}
		moved = true
	}
	if !moved {
		return nil, nil
	}
	var err error
	if fields["pins"], err = json.Marshal(pins); err != nil {
		return nil, err
	}
	return json.Marshal(fields)
}

// tilesDoneAt is when the first zoom tiles of the blob hash cut as stored
// (a rev before derive.UprightRev) were done, as the store writes times;
// "" when none were.
func (s *Service) tilesDoneAt(ctx context.Context, hash string) (string, error) {
	rows, err := s.st.DerivativesOf(ctx, hash, derive.TilesRecipe)
	if err != nil {
		return "", err
	}
	first := ""
	for _, d := range rows {
		if d.State != "done" || d.Rev >= derive.UprightRev {
			continue
		}
		if at := cmp.Or(d.Finished, d.Created); first == "" || at < first {
			first = at
		}
	}
	return first, nil
}

// uprightAnchor is an image anchor on the picture p with its upright size
// and, when it was pinned in the stored frame, its point, rect and view's
// rect turned upright (files.UprightPoint); every other field as it was.
func uprightAnchor(anchor json.RawMessage, p files.Picture, stored bool) (json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(anchor, &fields); err != nil {
		return nil, err
	}
	var err error
	if fields["size"], err = json.Marshal([]int{p.W, p.H}); err != nil {
		return nil, err
	}
	if !stored {
		return json.Marshal(fields)
	}
	turn := func(raw json.RawMessage, rect bool) (json.RawMessage, error) {
		var v []float64
		if err := json.Unmarshal(raw, &v); err != nil {
			return nil, err
		}
		switch {
		case !rect && len(v) == 2:
			x, y := files.UprightPoint(p.Orientation, v[0], v[1])
			return json.Marshal([]float64{x, y})
		case rect && len(v) == 4:
			x0, y0 := files.UprightPoint(p.Orientation, v[0], v[1])
			x1, y1 := files.UprightPoint(p.Orientation, v[0]+v[2], v[1]+v[3])
			return json.Marshal([]float64{min(x0, x1), min(y0, y1), max(x0, x1) - min(x0, x1), max(y0, y1) - min(y0, y1)})
		}
		return raw, nil
	}
	if raw, ok := fields["point"]; ok && string(raw) != "null" {
		if fields["point"], err = turn(raw, false); err != nil {
			return nil, err
		}
	}
	if raw, ok := fields["rect"]; ok && string(raw) != "null" {
		if fields["rect"], err = turn(raw, true); err != nil {
			return nil, err
		}
	}
	if raw, ok := fields["view"]; ok && string(raw) != "null" {
		var view map[string]json.RawMessage
		if err := json.Unmarshal(raw, &view); err != nil {
			return nil, err
		}
		if r, ok := view["rect"]; ok && string(r) != "null" {
			if view["rect"], err = turn(r, true); err != nil {
				return nil, err
			}
			if fields["view"], err = json.Marshal(view); err != nil {
				return nil, err
			}
		}
	}
	return json.Marshal(fields)
}
