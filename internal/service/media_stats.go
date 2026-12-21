package service

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/derive"
	"github.com/spiffa/spiffa/internal/media"
	"github.com/spiffa/spiffa/internal/store"
)

// MediaStats are the stats of version n's video or sound file of a role
// (the asset's kind when ""), the one named name, or the role's first
// when name is "", with how its duration and loudness changed since the
// newest earlier version that counts and has a video or sound file in the
// role: its file of the same name, else that role's first. Stats not made
// yet, of either, are asked for and pending meanwhile.
func (s *Service) MediaStats(ctx context.Context, project, slug string, n int, role, name string) (api.MediaStats, error) {
	asset, err := s.asset(ctx, project, slug)
	if err != nil {
		return api.MediaStats{}, err
	}
	role = cmp.Or(role, asset.Kind)
	if !store.ValidRole(role) {
		return api.MediaStats{}, invalidf("role %q: Spiffa does not know it", role)
	}
	v, err := s.version(ctx, asset, n)
	if err != nil {
		return api.MediaStats{}, err
	}
	list, err := derive.StoredFiles(ctx, s.st, v.ID)
	if err != nil {
		return api.MediaStats{}, err
	}
	f := mediaFileIn(list, role, name)
	if f == nil {
		file := "file"
		if name != "" {
			file += " " + name
		}
		return api.MediaStats{}, notFoundf("v%d of %s has no sound or video %s in role %s", n, slug, file, role)
	}
	out, cur, err := s.mediaStatsOf(ctx, asset.ID, *f)
	if err != nil {
		return api.MediaStats{}, err
	}
	prevVersion, prevFile, err := s.previousMedia(ctx, asset, v, role, f.Name)
	if err != nil || prevFile == nil {
		return out, err
	}
	out.Previous = prevVersion
	prev, prevStats, err := s.mediaStatsOf(ctx, asset.ID, *prevFile)
	if err != nil {
		// the stats asked for stand without the change since
		if ctx.Err() != nil {
			return api.MediaStats{}, ctx.Err()
		}
		log.Printf("the media stats of v%d of %s: %v", prevVersion, slug, err)
		return out, nil
	}
	if out.State == "done" && prev.State == "done" {
		out.Changes = media.StatsChanges(prevStats, cur)
	}
	return out, nil
}

// mediaFileIn is the video or sound file of a role among a version's
// files named name, or the role's first when name is ""; nil for none.
func mediaFileIn(list []store.File, role, name string) *store.File {
	for _, f := range list {
		if f.Role == role && isMediaType(f.MIME) && (name == "" || f.Name == name) {
			return &f
		}
	}
	return nil
}

// previousMedia is the newest version before v that counts and has a video
// or sound file in role, by its number, with its file named name, else
// the role's first; nil when none has.
func (s *Service) previousMedia(ctx context.Context, asset store.Asset, v store.Version, role, name string) (int, *store.File, error) {
	versions, err := s.st.Versions(ctx, asset.ID) // newest first
	if err != nil {
		return 0, nil, err
	}
	for _, earlier := range versions {
		if earlier.Number >= v.Number || !counts(earlier) {
			continue
		}
		list, err := derive.StoredFiles(ctx, s.st, earlier.ID)
		if err != nil {
			return 0, nil, err
		}
		if f := cmp.Or(mediaFileIn(list, role, name), mediaFileIn(list, role, "")); f != nil {
			return earlier.Number, f, nil
		}
	}
	return 0, nil, nil
}

// mediaStatsOf are a video's or a sound's stats as MediaStats answers
// them, and once made, read: those Spiffa shows (derive.Queue.Shown), asked
// for now when they never were. Made stats that cannot be read are an
// unreadableFile.
func (s *Service) mediaStatsOf(ctx context.Context, assetID string, f store.File) (api.MediaStats, media.Stats, error) {
	if s.derive == nil {
		return api.MediaStats{}, media.Stats{}, errors.New("media stats need the queue of thumbnails and previews (UseDerive)")
	}
	d, err := s.derive.Shown(ctx, derive.FileRequest(derive.MediaStatsRecipe, f, assetID))
	if err != nil {
		return api.MediaStats{}, media.Stats{}, err
	}
	switch d.State {
	case "done":
		raw, err := s.readBlob(d.Output)
		if err != nil {
			return api.MediaStats{}, media.Stats{}, unreadableFile{err}
		}
		var stats media.Stats
		if err := json.Unmarshal(raw, &stats); err != nil {
			return api.MediaStats{}, media.Stats{}, unreadableFile{fmt.Errorf("reading the media stats of %s: %w", f.Hash, err)}
		}
		return api.MediaStats{State: "done", Stats: raw}, stats, nil
	case "failed":
		return api.MediaStats{State: "failed", Error: d.Error}, media.Stats{}, nil
	}
	return api.MediaStats{State: "pending"}, media.Stats{}, nil
}

// VideoFiles are version n's video files, by their rows as GetVersion
// gives them, without their extras: what UIZoneWords reads of them,
// without the rest GetVersion works out. None for an asset without
// video files.
func (s *Service) VideoFiles(ctx context.Context, project, slug string, n int) ([]api.File, error) {
	asset, err := s.asset(ctx, project, slug)
	if err != nil {
		return nil, err
	}
	v, err := s.version(ctx, asset, n)
	if err != nil {
		return nil, err
	}
	rows, err := s.st.Files(ctx, v.ID)
	if err != nil {
		return nil, err
	}
	var out []api.File
	for _, f := range rows {
		if strings.HasPrefix(f.MIME, "video/") {
			out = append(out, api.File{ID: f.ID, Role: f.Role, Name: f.Name, Hash: f.Hash, Size: f.Size, MIME: f.MIME, Meta: f.Meta, Missing: f.Missing, Purged: f.Purged})
		}
	}
	return out, nil
}
