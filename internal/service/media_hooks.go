package service

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/derive"
	"github.com/spiffa/spiffa/internal/files"
	"github.com/spiffa/spiffa/internal/media"
	"github.com/spiffa/spiffa/internal/store"
)

// isMediaType tells whether a MIME type is a video's or a sound's.
func isMediaType(mime string) bool {
	return strings.HasPrefix(mime, "video/") || strings.HasPrefix(mime, "audio/")
}

// mediaFileExtras adds to out what the video and sound viewers read of a
// video or sound file f of version v beside its row: a video's proxy as
// its view, for every listener, and its filmstrip once the proxy is made;
// a sound's proxy as its view when it gets one (derive.AudioProxied),
// which a paired device loads (else the original plays); the waveform of a
// sound or of a video's sound track; and, once the file's stats are made,
// its review rate and what it lacks (api.FileMedia). Each is the one Spiffa
// shows (derive.Queue.Shown), asked for now when it never was or the
// collection dropped it, so a dropped proxy is made again on the next
// read, and its filmstrip after it.
func (s *Service) mediaFileExtras(ctx context.Context, asset store.Asset, v store.Version, f store.File, out *api.File) {
	if s.derive == nil || f.Hash == "" {
		return
	}
	video := strings.HasPrefix(f.MIME, "video/")
	m := &api.FileMedia{NoVideo: !video}
	if stats := s.shownMediaStats(ctx, asset.ID, f); stats != nil {
		if sv := stats.Video; sv != nil {
			m.Rate, m.VFR, m.HDR = []int{sv.Rate.Num, sv.Rate.Den}, sv.VFR, sv.HDR
		} else {
			m.NoVideo = true
		}
		m.NoAudio = stats.Audio == nil
	}
	m.Peaks = s.shownView(ctx, derive.PeaksRequest(f, asset.ID))
	if s.derive.AudioProxied(f) {
		out.View = s.shownView(ctx, derive.FileRequest(derive.AudioProxyRecipe, f, asset.ID))
	}
	if video {
		m.FilmstripTiles = derive.FilmstripTiles
		out.View = s.shownView(ctx, derive.FileRequest(derive.ProxyRecipe, f, asset.ID))
		if out.View.State == "done" {
			strip := derive.FileRequest(derive.FilmstripRecipe, f, asset.ID)
			strip.Source = out.View.Hash
			m.Filmstrip = s.shownView(ctx, strip)
		}
	}
	out.Media = m
}

// shownMediaStats are the stats of a video or sound file f of the asset
// assetID once they are made, asked for now when they never were; nil
// meanwhile, once they failed, or when they cannot be read, which is
// logged.
func (s *Service) shownMediaStats(ctx context.Context, assetID string, f store.File) *media.Stats {
	d, ok := s.shownOf(ctx, derive.FileRequest(derive.MediaStatsRecipe, f, assetID))
	if !ok || d.State != "done" {
		return nil
	}
	raw, err := s.readBlob(d.Output)
	var stats media.Stats
	if err == nil {
		err = json.Unmarshal(raw, &stats)
	}
	if err != nil {
		log.Printf("the media stats of %s: %v", f.Hash, err)
		return nil
	}
	return &stats
}

// spectrogramPriority is a spectrogram tile's place in the ffmpeg lane,
// ahead of a version's stats and waveforms, as a page waits for it;
// spectrogramWait is how long Spectrogram waits for it.
const spectrogramPriority, spectrogramWait = 20, 15 * time.Second

// Spectrogram is tile tile, seconds long (derive.TileSeconds), of the
// spectrogram of hash, a version's video or sound file
// (derive.SpectrogramRecipe), for anyone who may read Spiffa: asked for at
// spectrogramPriority, waited for up to spectrogramWait
// (derive.Queue.Await), and answered as it then is; a done one has its use
// noted. A hash of no version's video or sound file is a store.ErrNotFound,
// and a length that is no tile's a store.ErrInvalid.
func (s *Service) Spectrogram(ctx context.Context, hash string, tile int, seconds float64) (store.Derivative, error) {
	if tile < 0 || !slices.Contains(derive.TileSeconds, seconds) {
		return store.Derivative{}, invalidf("spectrogram: give a tile from 0 and s a power of two from 0.5 to 64")
	}
	if s.derive == nil {
		return store.Derivative{}, errors.New("Spiffa makes no thumbnails and previews here")
	}
	missing := notFoundf("no video or sound file %s", hash)
	if !files.ValidHash(hash) {
		return store.Derivative{}, missing
	}
	f, assetID, err := s.versionMediaFile(ctx, hash)
	if err != nil {
		return store.Derivative{}, err
	}
	if f == nil {
		return store.Derivative{}, missing
	}
	d, err := s.derive.Await(ctx, derive.Request{Source: hash, Recipe: derive.SpectrogramRecipe, Priority: spectrogramPriority,
		Params: derive.Spectrogram{Tile: tile, Seconds: seconds}, AssetID: assetID, VersionID: f.VersionID}, spectrogramWait)
	if err == nil && d.State == "done" {
		s.touch(ctx, d.DerivativeKey)
	}
	return d, err
}

// versionMediaFile is a version's video or sound file whose blob is hash, with
// its asset's ID; nil when no version holds one, as for a hash of another
// type or only an attachment's. It is found from the hash's stats and
// waveform (derive.MediaStatsRecipe, AudioPeaksRecipe), which a version
// queues for each video and sound file on publish and on every read, and
// so only a version's: among the versions that first asked for them, else,
// when those no longer hold the file (one purged, its file published again
// in a later version), among their assets' other versions.
func (s *Service) versionMediaFile(ctx context.Context, hash string) (*store.File, string, error) {
	var rows []store.Derivative
	for _, recipe := range []string{derive.MediaStatsRecipe, derive.AudioPeaksRecipe} {
		list, err := s.st.DerivativesOf(ctx, hash, recipe)
		if err != nil {
			return nil, "", err
		}
		rows = append(rows, list...)
	}
	holds := func(versionID string) (*store.File, error) {
		list, err := derive.StoredFiles(ctx, s.st, versionID)
		if err != nil {
			return nil, err
		}
		for _, f := range list {
			if f.Hash == hash && isMediaType(f.MIME) {
				return &f, nil
			}
		}
		return nil, nil
	}
	tried := map[string]bool{}
	for _, d := range rows {
		if d.VersionID == "" || tried[d.VersionID] {
			continue
		}
		tried[d.VersionID] = true
		if f, err := holds(d.VersionID); f != nil || err != nil {
			return f, d.AssetID, err
		}
	}
	assets := map[string]bool{}
	for _, d := range rows {
		if d.AssetID == "" || assets[d.AssetID] {
			continue
		}
		assets[d.AssetID] = true
		versions, err := s.st.Versions(ctx, d.AssetID)
		if err != nil {
			return nil, "", err
		}
		for _, v := range versions {
			if tried[v.ID] {
				continue
			}
			tried[v.ID] = true
			if f, err := holds(v.ID); f != nil || err != nil {
				return f, d.AssetID, err
			}
		}
	}
	return nil, "", nil
}
