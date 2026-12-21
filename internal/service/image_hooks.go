package service

import (
	"context"
	"log"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/derive"
	"github.com/spiffa/spiffa/internal/store"
)

// imageFileExtras adds to out what the 2D viewer reads of a picture file f
// of version v beside its row: its zoom tiles and thumbnail, for a picture
// that needs them (derive.NeedsTiles; tilesOf).
func (s *Service) imageFileExtras(ctx context.Context, asset store.Asset, v store.Version, f store.File, out *api.File) {
	if s.derive == nil || !derive.NeedsTiles(f) {
		return
	}
	out.Tiles = s.tilesOf(ctx, asset.ID, f)
}

// tilesOf are the zoom tiles of a picture f of the asset assetID that
// needs them, and its thumbnail: the ones Spiffa shows (derive.Queue.Shown),
// each asked for now when it never was or the collection dropped it, so a
// picture stored before Spiffa recorded sizes, or a version queued before,
// gets them on its first read. A thumbnail handed out has its use noted. A
// row that cannot be asked for or read is logged and answered as queued,
// and the next read asks again.
func (s *Service) tilesOf(ctx context.Context, assetID string, f store.File) *api.FileTiles {
	tilesReq, thumbReq := derive.TileRequests(f, assetID)
	tiles := &api.FileTiles{State: "queued"}
	if d, ok := s.shownOf(ctx, tilesReq); ok {
		tiles.State, tiles.Error = d.State, d.Error
		if d.State == "done" {
			tiles.Hash = d.Output
		}
	}
	if d, ok := s.shownOf(ctx, thumbReq); ok && d.State == "done" {
		tiles.Thumb = d.Output
		s.touch(ctx, d.DerivativeKey)
	}
	return tiles
}

// shownOf is the derived file Spiffa shows of what r asks for
// (derive.Queue.Shown); false when it cannot be read, which is logged.
func (s *Service) shownOf(ctx context.Context, r derive.Request) (store.Derivative, bool) {
	d, err := s.derive.Shown(ctx, r)
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("the %s of %s: %v", r.Recipe, r.Source, err)
		}
		return store.Derivative{}, false
	}
	return d, true
}

// afterImageThread asks, once a new thread on a picture is written, for the
// crop its preview shows (cropOf), so it is there by the time a card asks;
// a Screenshot has none.
func (s *Service) afterImageThread(ctx context.Context, _ store.Asset, _ store.Version, th store.Thread) error {
	if s.derive == nil {
		return nil
	}
	r, _, ok, err := s.cropOf(ctx, th)
	if err != nil || !ok {
		return err
	}
	_, err = s.derive.Request(ctx, r)
	return err
}
