package service

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/derive"
	"github.com/spiffa/spiffa/internal/store"
)

const (
	// maxRegionSide is the most pixels a region measures on a side as it is
	// cut: as asked at native size, or resized to its long side (a larger
	// part of the picture resized, such as a Screenshot of a zoomed-out view).
	maxRegionSide = 4096
	// regionPriority is a region's place in the image lane, ahead of
	// thumbnails and notes' crops, as a page waits for it; regionWait is
	// how long Region waits for it.
	regionPriority, regionWait = 30, 20 * time.Second
	// cropPriority is a note's crop's place in the image lane.
	cropPriority = 10
	// pointCrop is the side of a point's crop, at native size; rectCropLong
	// a rect's crop's long side, and rectPad the least it is padded by on
	// each side, besides a tenth of its own.
	pointCrop, rectCropLong, rectPad = 512, 1024, 64
)

// RegionInput is a part of a picture to cut from its master: the version's
// file of Role named Name, the part Px, [x, y, w, h] in its pixels from its
// top left, resized to Long px on its long side (0: native) as Format, png
// or raw. The 2D viewer reads values from raw cells: px on a 256 px grid,
// long 0.
type RegionInput struct {
	Role   string `json:"role"`
	Name   string `json:"name"`
	Px     [4]int `json:"px"`
	Long   int    `json:"long"`
	Format string `json:"format"`
}

// Region cuts a part of a picture of version n of slug from its master
// (derive.RegionRecipe), for anyone who may read the asset: in.Px clamped
// into the picture, as its size says (pictureOf). It asks for the cut at
// regionPriority and waits up to regionWait for it (derive.Queue.Await),
// then answers it as it is; a done one has its use noted. A part over
// maxRegionSide on a side at native size, a long side over it, or a part
// of no picture Spiffa reads, is a store.ErrInvalid.
func (s *Service) Region(ctx context.Context, _ Who, project, slug string, n int, in RegionInput) (api.Region, error) {
	if err := in.check(); err != nil {
		return api.Region{}, err
	}
	if s.derive == nil {
		return api.Region{}, errors.New("Spiffa makes no thumbnails and previews here")
	}
	asset, err := s.asset(ctx, project, slug)
	if err != nil {
		return api.Region{}, err
	}
	v, err := s.version(ctx, asset, n)
	if err != nil {
		return api.Region{}, err
	}
	list, err := s.st.Files(ctx, v.ID)
	if err != nil {
		return api.Region{}, err
	}
	f, err := fileOf(list, v, in.Role, in.Name, "region")
	if err != nil {
		return api.Region{}, err
	}
	w, h, err := s.pictureSize(ctx, f)
	if err != nil {
		return api.Region{}, err
	}
	px := clampRegion(in.Px, w, h)
	d, err := s.derive.Await(ctx, derive.Request{Source: f.Hash, Recipe: derive.RegionRecipe, Priority: regionPriority,
		Params: derive.Region{Px: px, Long: in.Long, Format: in.Format}, AssetID: asset.ID, VersionID: v.ID}, regionWait)
	if err != nil {
		return api.Region{}, err
	}
	out := api.Region{State: d.State, Px: px, Size: [2]int{w, h}}
	if d.State == "done" {
		out.Hash = d.Output
		s.touch(ctx, d.DerivativeKey)
	}
	return out, nil
}

// check refuses a region that cannot be cut: a side under 1 px, a side
// over maxRegionSide at native size (long 0), a long side under 0 or over
// it, or a format other than png and raw.
func (in RegionInput) check() error {
	switch {
	case in.Px[2] < 1 || in.Px[3] < 1:
		return invalidf("region: px: give [x, y, w, h], w and h from 1")
	case in.Long == 0 && (in.Px[2] > maxRegionSide || in.Px[3] > maxRegionSide):
		return invalidf("region: px: at most %d px on a side at native size; give a long side to resize a larger part to", maxRegionSide)
	case in.Long < 0 || in.Long > maxRegionSide:
		return invalidf("region: long: give 0 for native, or at most %d px", maxRegionSide)
	case in.Format != "png" && in.Format != "raw":
		return invalidf("region: format: give png or raw")
	}
	return nil
}

// pictureSize is the size in pixels of a version file Spiffa reads as a
// picture (pictureOf); any other is a store.ErrInvalid that names it.
func (s *Service) pictureSize(ctx context.Context, f store.File) (w, h int, err error) {
	if f.Hash == "" || !namesPicture(f) {
		return 0, 0, invalidf("region: %s is no picture Spiffa reads", f.Name)
	}
	_, w, h, err = s.pictureOf(ctx, f)
	return w, h, err
}

// clampRegion is px, [x, y, w, h], moved inside a picture of w × h pixels:
// its start into the picture, its end between the start's next pixel and
// the picture's edge.
func clampRegion(px [4]int, w, h int) [4]int {
	x0, x1 := clampSpan(px[0], px[0]+px[2], w)
	y0, y1 := clampSpan(px[1], px[1]+px[3], h)
	return [4]int{x0, y0, x1 - x0, y1 - y0}
}

// clampSpan is the span from start to end (exclusive) inside 0 to n, at
// least one pixel long.
func clampSpan(start, end, n int) (int, int) {
	start = min(max(start, 0), n-1)
	return start, min(max(end, start+1), n)
}

// cropOf is the crop of a note on a picture, th, as its preview shows it
// (derive.RegionRecipe at cropPriority): a point's pointCrop square at
// native size, centred on it and moved inside the picture; a rect's the
// rect padded on each side by a tenth of its side, at least rectPad, at
// rectCropLong on its long side; px is the crop's place in the picture.
// False for a Screenshot, a note without a spot, and one on a file the
// version lacks or that is no picture Spiffa reads.
func (s *Service) cropOf(ctx context.Context, th store.Thread) (r derive.Request, px [4]int, ok bool, err error) {
	a, err := parseImageAnchor(th.Anchor)
	if err != nil || (a.Point == nil && a.Rect == nil) {
		return derive.Request{}, px, false, nil
	}
	list, err := s.st.Files(ctx, th.VersionID)
	if err != nil {
		return derive.Request{}, px, false, err
	}
	f, err := fileOf(list, store.Version{ID: th.VersionID, Number: th.Version}, th.FileRole, a.Name, "image anchor")
	var w, h int
	if err == nil {
		w, h, err = s.pictureSize(ctx, f)
	}
	if errors.Is(err, store.ErrInvalid) {
		return derive.Request{}, px, false, nil
	}
	if err != nil {
		return derive.Request{}, px, false, err
	}
	size := []int{w, h}
	var region derive.Region
	if a.Point != nil {
		x, y := min(pixel(a.Point[0], w), w-1), min(pixel(a.Point[1], h), h-1)
		region = derive.Region{Px: [4]int{centred(x, w), centred(y, h), min(pointCrop, w), min(pointCrop, h)}, Format: "png"}
	} else {
		x1, y1, x2, y2 := pixelBox(a.Rect, size)
		padX, padY := padOf(x2-x1), padOf(y2-y1)
		region = derive.Region{Px: clampRegion([4]int{x1 - padX, y1 - padY, x2 - x1 + 2*padX, y2 - y1 + 2*padY}, w, h),
			Long: rectCropLong, Format: "png"}
	}
	return derive.Request{Source: f.Hash, Recipe: derive.RegionRecipe, Params: region, Priority: cropPriority,
		AssetID: th.AssetID, VersionID: th.VersionID}, region.Px, true, nil
}

// centred is where a point crop starts on an axis of n pixels to have the
// pixel at in its middle, moved inside the picture.
func centred(at, n int) int {
	return min(max(at-pointCrop/2, 0), max(n-pointCrop, 0))
}

// padOf is what a rect's crop pads a side of length pixels by.
func padOf(length int) int {
	return max(int(math.Round(float64(length)/10)), rectPad)
}

// pictureCrop is the preview of a note on a picture (Preview): its crop
// (cropOf), asked for when it never was, with the crop's place so the page
// draws the pin over it, and its use noted once made. False for a note
// that has none, such as a Screenshot, and where Spiffa makes no derived
// files.
func (s *Service) pictureCrop(ctx context.Context, th store.Thread) (api.Preview, bool, error) {
	if s.derive == nil {
		return api.Preview{}, false, nil
	}
	r, px, ok, err := s.cropOf(ctx, th)
	if err != nil || !ok {
		return api.Preview{}, false, err
	}
	d, err := s.derive.Request(ctx, r)
	if err != nil {
		return api.Preview{}, false, err
	}
	p := api.Preview{State: d.State, Px: &px}
	if d.State == "done" {
		p.Hash = d.Output
		s.touch(ctx, d.DerivativeKey)
	}
	return p, true, nil
}
