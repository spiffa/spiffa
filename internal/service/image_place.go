package service

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"

	lru "github.com/hashicorp/golang-lru/v2"

	"github.com/spiffa/spiffa/internal/derive"
	"github.com/spiffa/spiffa/internal/store"
)

// A note on a picture stands on another version by the difference of its
// spot between the two versions' placement grids (derive.GridRecipe): its
// mean absolute difference over all cells and channels above
// imageDiffMean, or any one cell's above imageDiffCell, out of 255, is
// outdated. docs/operations.md says what they were tuned on.
const (
	imageDiffMean = 2.0
	imageDiffCell = 24
)

const (
	// aspectTolerance is how far two pictures' aspect ratios may differ,
	// as a fraction, for a note on one to be placed on the other.
	aspectTolerance = 0.005
	// pointBox is the side of the box around a pin a note is about, as a
	// fraction of the picture's, and pointCells the fewest grid cells it
	// spans on a side.
	pointBox, pointCells = 0.03, 3
	// gridsKept is how many decoded placement grids Spiffa keeps, by their
	// blob's hash: a list of threads compares two or so at a time.
	gridsKept = 64
)

// grids are the decoded placement grids Spiffa keeps (placementGrid).
var grids = func() *lru.Cache[string, *grid] {
	c, err := lru.New[string, *grid](gridsKept)
	if err != nil {
		panic(err) // lru.New refuses only a size below 1
	}
	return c
}()

// grid is a picture's placement grid: w × h cells of 8-bit RGBA, row by
// row from the top left.
type grid struct {
	w, h int
	rgba []byte
}

// imagePlacement is where a thread on a picture stands on the placer's
// version: none for a Screenshot without a panel on this asset; outdated
// when that version has no picture of the thread's file's role (by the
// anchor's name when it has several), or one of another aspect ratio
// (aspectTolerance); current for the same blob; else, once both pictures'
// placement grids are made, outdated when the note's spots changed
// (changed), else current. It is unknown while a grid is pending, when the
// written version's picture is gone (purged), or when a picture, its size
// or its grid cannot be read. A picture's note never moves.
func (p *placer) imagePlacement(ctx context.Context, th store.Thread) (string, json.RawMessage, error) {
	a, err := parseImageAnchor(th.Anchor)
	if err != nil || a.Screenshot != nil && !a.onAsset(th.AssetSlug) {
		return placedNone, nil, nil
	}
	written, err := p.versionFiles(ctx, th.VersionID)
	if err != nil {
		return "", nil, err
	}
	then, err := fileOf(written, store.Version{ID: th.VersionID, Number: th.Version}, th.FileRole, a.Name, "image anchor")
	if errors.Is(err, store.ErrInvalid) {
		return placedUnknown, nil, nil
	}
	if err != nil {
		return "", nil, err
	}
	shown, err := p.versionFiles(ctx, p.on.ID)
	if err != nil {
		return "", nil, err
	}
	now, ok := fileOfRole(shown, then.Role, a.Name)
	switch {
	case !ok:
		return placedOutdated, nil, nil
	case now.Hash == then.Hash:
		return placedCurrent, nil, nil
	}
	same, known, err := p.s.sameAspect(ctx, then, now)
	switch {
	case err != nil:
		return "", nil, err
	case !known:
		return placedUnknown, nil, nil
	case !same:
		return placedOutdated, nil, nil
	}
	before, err := p.s.placementGrid(ctx, th.AssetID, then)
	if err != nil {
		return "", nil, err
	}
	after, err := p.s.placementGrid(ctx, th.AssetID, now)
	if err != nil {
		return "", nil, err
	}
	if before == nil || after == nil {
		return placedUnknown, nil, nil
	}
	if changed(before, after, a.spots(before)) {
		return placedOutdated, nil, nil
	}
	return placedCurrent, nil, nil
}

// fileOfRole is the file of list of the role, the one named name when
// the role has several; false when there is none.
func fileOfRole(list []store.File, role, name string) (store.File, bool) {
	var ofRole []store.File
	for _, f := range list {
		if f.Role == role {
			ofRole = append(ofRole, f)
		}
	}
	if len(ofRole) == 1 {
		return ofRole[0], true
	}
	for _, f := range ofRole {
		if f.Name == name {
			return f, true
		}
	}
	return store.File{}, false
}

// sameAspect tells whether two version files' aspect ratios differ by at
// most aspectTolerance; known is false when either is no picture Spiffa
// reads (pictureSize).
func (s *Service) sameAspect(ctx context.Context, a, b store.File) (same, known bool, err error) {
	aw, ah, err := s.pictureSize(ctx, a)
	if err == nil {
		var bw, bh int
		if bw, bh, err = s.pictureSize(ctx, b); err == nil {
			ra, rb := float64(aw)/float64(ah), float64(bw)/float64(bh)
			return math.Abs(ra-rb) <= aspectTolerance*ra, true, nil
		}
	}
	if errors.Is(err, store.ErrInvalid) {
		return false, false, nil
	}
	return false, false, err
}

// placementGrid is the placement grid of a version file f of the asset
// assetID (derive.GridRecipe), asked for when it never was, decoded once
// while it is among the gridsKept used last; nil while it is pending or
// failed, or when it cannot be read, which is logged. Its readers must not
// change it.
func (s *Service) placementGrid(ctx context.Context, assetID string, f store.File) (*grid, error) {
	if s.derive == nil {
		return nil, nil
	}
	d, err := s.derive.Shown(ctx, derive.FileRequest(derive.GridRecipe, f, assetID))
	if err != nil || d.State != "done" {
		return nil, err
	}
	if g, ok := grids.Get(d.Output); ok {
		return g, nil
	}
	raw, err := s.readBlob(d.Output)
	var g *grid
	if err == nil {
		g, err = parseGrid(raw)
	}
	if err != nil {
		log.Printf("the placement grid of %s (file %d) for placing its notes: %v", f.Name, f.ID, err)
		return nil, nil
	}
	grids.Add(d.Output, g)
	return g, nil
}

// parseGrid reads a placement grid: samples in Spiffa's raw format (SPIFPX1,
// derive/tool.mjs rawCell) of 4 channels of 1 byte.
func parseGrid(data []byte) (*grid, error) {
	if len(data) < 16 || string(data[:8]) != "SPIFPX1\x00" {
		return nil, errors.New("not a raw cell (SPIFPX1)")
	}
	g := &grid{w: int(binary.LittleEndian.Uint16(data[8:])), h: int(binary.LittleEndian.Uint16(data[10:])), rgba: data[16:]}
	switch {
	case data[12] != 4 || data[13] != 1:
		return nil, fmt.Errorf("%d channels of %d bytes, not 8-bit RGBA", data[12], data[13])
	case g.w < 1 || g.h < 1 || len(g.rgba) != g.w*g.h*4:
		return nil, fmt.Errorf("%d bytes for %d × %d cells", len(g.rgba), g.w, g.h)
	}
	return g, nil
}

// onAsset tells whether a Screenshot shows a panel of the asset slug.
func (a imageAnchor) onAsset(slug string) bool {
	for _, panel := range a.Screenshot.Panels {
		if panel.Asset == slug {
			return true
		}
	}
	return false
}

// spots are the parts of the picture a note on it is about, [x, y, w, h]
// from 0 to 1, on grid g: a pin's box of pointBox on a side, at least
// pointCells cells, moved inside the picture; a rect; for a Screenshot,
// the part of the picture its view showed (view.rect, which the 2D
// view's panels share), or the whole picture when it has no view. A
// Screenshot panel's rect is its place in the Screenshot, not a part of
// the picture, so it is never compared.
func (a imageAnchor) spots(g *grid) [][]float64 {
	switch {
	case a.Point != nil:
		w, h := min(max(pointBox, pointCells/float64(g.w)), 1), min(max(pointBox, pointCells/float64(g.h)), 1)
		return [][]float64{{inside(a.Point[0]-w/2, w), inside(a.Point[1]-h/2, h), w, h}}
	case a.Rect != nil:
		return [][]float64{a.Rect}
	case a.View != nil:
		return [][]float64{a.View.Rect}
	}
	return [][]float64{{0, 0, 1, 1}}
}

// inside is where a span of side from 0 to 1 starts, moved from start to
// lie between 0 and 1.
func inside(start, side float64) float64 {
	return min(max(start, 0), 1-side)
}

// changed tells whether the cells of grid a under spots differ from b's:
// their mean absolute difference over every cell and channel is above
// imageDiffMean, or one cell's (cellDiff) is above imageDiffCell. Each cell
// of a is compared with the cell of b at its middle, so grids a pixel
// apart in size compare.
func changed(a, b *grid, spots [][]float64) bool {
	covered := make([]bool, a.w*a.h)
	for _, r := range spots {
		x0, x1 := cellSpan(r[0], r[2], a.w)
		y0, y1 := cellSpan(r[1], r[3], a.h)
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				covered[y*a.w+x] = true
			}
		}
	}
	var sum, cells int
	for i, in := range covered {
		if !in {
			continue
		}
		x, y := i%a.w, i/a.w
		bx, by := min((2*x+1)*b.w/(2*a.w), b.w-1), min((2*y+1)*b.h/(2*a.h), b.h-1)
		total, worst := cellDiff(a.rgba[i*4:i*4+4], b.rgba[(by*b.w+bx)*4:(by*b.w+bx)*4+4])
		if worst > imageDiffCell {
			return true
		}
		sum += total
		cells++
	}
	return cells > 0 && float64(sum)/float64(cells*4) > imageDiffMean
}

// cellSpan is the cells, from first to past last, a span of side from start
// covers on an axis of n cells (fractions from 0 to 1): at least one.
func cellSpan(start, side float64, n int) (int, int) {
	first := min(max(int(math.Floor(start*float64(n)+edge)), 0), n-1)
	return first, min(max(int(math.Ceil((start+side)*float64(n)-edge)), first+1), n)
}

// cellDiff is the sum of the absolute differences of two cells' channels,
// and the largest of them.
func cellDiff(a, b []byte) (total, worst int) {
	for i := range a {
		d := int(a[i]) - int(b[i])
		if d < 0 {
			d = -d
		}
		total += d
		worst = max(worst, d)
	}
	return total, worst
}
