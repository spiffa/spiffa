package service

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"slices"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/derive"
	"github.com/spiffa/spiffa/internal/store"
)

// ModelStats are a model's stats as derive/stats.mjs writes them
// (model-stats).
type ModelStats struct {
	SpiffaStats int `json:"spiffaStats"`
	File        struct {
		Bytes int64 `json:"bytes"`
	} `json:"file"`
	// Totals are vertices, triangles, primitives, meshes, materials,
	// textures, gpuBytes and textureBytes.
	Totals   map[string]int64 `json:"totals"`
	Meshes   []MeshStats      `json:"meshes"`
	Textures []TextureStats   `json:"textures"`
	// MaterialTextures are, for each material by its index, the indices of
	// the textures it uses (rev 2 on).
	MaterialTextures [][]int `json:"materialTextures"`
	// AccessorBytes are each accessor's bytes, by its index (rev 2 on).
	AccessorBytes []int64     `json:"accessorBytes"`
	Clips         []ClipStats `json:"clips"`
	Joints        int         `json:"joints"`
	Morphs        []string    `json:"morphs"`
	Bounds        *Bounds     `json:"bounds"`
	Extensions    []string    `json:"extensions"`
}

// MeshStats are a node's mesh: Node is its node path, Mesh the mesh's
// index, Materials the indices of its primitives' materials, GPUBytes its
// vertex and index data, Accessors the indices of the accessors that hold
// them, Hash its content's.
type MeshStats struct {
	Node       string `json:"node"`
	Mesh       int    `json:"mesh"`
	Name       string `json:"name"`
	Primitives int64  `json:"primitives"`
	Vertices   int64  `json:"vertices"`
	Triangles  int64  `json:"triangles"`
	Materials  []int  `json:"materials"`
	GPUBytes   int64  `json:"gpuBytes"`
	Accessors  []int  `json:"accessors"`
	Hash       string `json:"hash"`
}

// TextureStats are a texture: its bytes in the file and on the GPU.
type TextureStats struct {
	Name     string `json:"name"`
	MIME     string `json:"mime"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	Bytes    int64  `json:"bytes"`
	GPUBytes int64  `json:"gpuBytes"`
}

// ClipStats are an animation clip; Duration is in seconds.
type ClipStats struct {
	Name     string  `json:"name"`
	Duration float64 `json:"duration"`
}

// Bounds are the default scene's box, in glTF's axes.
type Bounds struct {
	Min [3]float64 `json:"min"`
	Max [3]float64 `json:"max"`
}

// StatsDelta is how a model's stats changed from prev to cur: each total's
// change, the meshes whose content changed, came or went by node path, and
// the textures that changed, came or went by name, each list sorted.
func StatsDelta(prev, cur ModelStats) api.StatsDelta {
	d := api.StatsDelta{Totals: map[string]int64{}, Changed: []string{}, Added: []string{}, Removed: []string{}, TexturesChanged: []string{}}
	for k, v := range cur.Totals {
		d.Totals[k] = v - prev.Totals[k]
	}
	for k, v := range prev.Totals {
		if _, ok := cur.Totals[k]; !ok {
			d.Totals[k] = -v
		}
	}
	before := map[string]string{}
	for _, m := range prev.Meshes {
		before[m.Node] = m.Hash
	}
	for _, m := range cur.Meshes {
		hash, ok := before[m.Node]
		switch {
		case !ok:
			d.Added = append(d.Added, m.Node)
		case hash != m.Hash:
			d.Changed = append(d.Changed, m.Node)
		}
		delete(before, m.Node)
	}
	d.Removed = append(d.Removed, slices.Sorted(maps.Keys(before))...)
	textures := map[string]TextureStats{}
	for _, t := range prev.Textures {
		textures[t.Name] = t
	}
	for _, t := range cur.Textures {
		if was, ok := textures[t.Name]; !ok || was != t {
			d.TexturesChanged = append(d.TexturesChanged, t.Name)
		}
		delete(textures, t.Name)
	}
	d.TexturesChanged = append(d.TexturesChanged, slices.Collect(maps.Keys(textures))...)
	slices.Sort(d.Changed)
	slices.Sort(d.Added)
	slices.Sort(d.TexturesChanged)
	return d
}

// Stats are the stats of version n's model of a role (model when ""), the
// first .glb of the role that is not missing, with the change since the
// newest earlier version that counts and has a model of the role. Stats
// not made yet, of either, are asked for and pending meanwhile.
func (s *Service) Stats(ctx context.Context, project, slug string, n int, role string) (api.VersionStats, error) {
	role = cmp.Or(role, "model")
	if !store.ValidRole(role) {
		return api.VersionStats{}, invalidf("role %q: Spiffa does not know it", role)
	}
	asset, err := s.asset(ctx, project, slug)
	if err != nil {
		return api.VersionStats{}, err
	}
	v, err := s.version(ctx, asset, n)
	if err != nil {
		return api.VersionStats{}, err
	}
	model, err := s.modelOf(ctx, v.ID, role)
	if err != nil {
		return api.VersionStats{}, err
	}
	if model == nil {
		return api.VersionStats{}, notFoundf("v%d of %s has no .glb file in role %s", n, slug, role)
	}
	out, cur, err := s.statsOf(ctx, asset.ID, *model)
	if err != nil {
		return api.VersionStats{}, err
	}
	prevVersion, prevModel, err := s.previousModel(ctx, asset, v, role)
	if err != nil {
		return api.VersionStats{}, err
	}
	if prevModel == nil {
		return out, nil
	}
	out.Previous = prevVersion
	prev, prevStats, err := s.statsOf(ctx, asset.ID, *prevModel)
	if err != nil {
		// the stats asked for stand without the change since
		if ctx.Err() != nil {
			return api.VersionStats{}, ctx.Err()
		}
		log.Printf("the stats of v%d of %s: %v", prevVersion, slug, err)
		return out, nil
	}
	if out.State == "done" && prev.State == "done" {
		delta := StatsDelta(prevStats, cur)
		out.Delta = &delta
	}
	return out, nil
}

// modelOf is the model in a role of the version with that ID (modelIn), or
// nil; a purged or missing one is none (derive.StoredFiles).
func (s *Service) modelOf(ctx context.Context, versionID, role string) (*store.File, error) {
	list, err := derive.StoredFiles(ctx, s.st, versionID)
	if err != nil {
		return nil, err
	}
	return modelIn(list, role), nil
}

// modelIn is the first .glb in a role of a version's files that is not
// missing, or nil.
func modelIn(list []store.File, role string) *store.File {
	for _, f := range list {
		if f.Role == role && f.Missing == "" && derive.IsModel(f) {
			return &f
		}
	}
	return nil
}

// previousModel is the newest version before v that counts and has a
// model in role, by its number, with that model; nil when none has.
func (s *Service) previousModel(ctx context.Context, asset store.Asset, v store.Version, role string) (int, *store.File, error) {
	versions, err := s.st.Versions(ctx, asset.ID) // newest first
	if err != nil {
		return 0, nil, err
	}
	for _, earlier := range versions {
		if earlier.Number >= v.Number || !counts(earlier) {
			continue
		}
		model, err := s.modelOf(ctx, earlier.ID, role)
		if err != nil || model != nil {
			return earlier.Number, model, err
		}
	}
	return 0, nil, nil
}

// statsOf are a model's stats as Stats answers them, and once made, read:
// those Spiffa shows (derive.Queue.Shown), asked for now when the current
// ones never were; stats that cannot be asked for are pending. Made stats
// that cannot be read are an unreadableFile.
func (s *Service) statsOf(ctx context.Context, assetID string, model store.File) (api.VersionStats, ModelStats, error) {
	if s.derive == nil {
		return api.VersionStats{}, ModelStats{}, errors.New("stats need the queue of thumbnails and previews (UseDerive)")
	}
	d, err := s.derive.Shown(ctx, derive.FileRequest(derive.StatsRecipe, model, assetID))
	if err != nil {
		return api.VersionStats{}, ModelStats{}, err
	}
	switch d.State {
	case "done":
		raw, err := s.readBlob(d.Output)
		if err != nil {
			return api.VersionStats{}, ModelStats{}, unreadableFile{err}
		}
		var stats ModelStats
		if err := json.Unmarshal(raw, &stats); err != nil {
			return api.VersionStats{}, ModelStats{}, unreadableFile{fmt.Errorf("reading the stats of %s: %w", model.Hash, err)}
		}
		return api.VersionStats{State: "done", Stats: raw}, stats, nil
	case "failed":
		return api.VersionStats{State: "failed", Error: d.Error}, ModelStats{}, nil
	}
	return api.VersionStats{State: "pending"}, ModelStats{}, nil
}

// modelStats are the stats of a model as statsOf reads them, with their
// state: done, pending, failed, or missing for no model (nil).
func (s *Service) modelStats(ctx context.Context, assetID string, model *store.File) (ModelStats, string, error) {
	if model == nil {
		return ModelStats{}, "missing", nil
	}
	out, stats, err := s.statsOf(ctx, assetID, *model)
	return stats, out.State, err
}

// unreadableFile is a stored file Spiffa cannot read or make sense of, such as
// stats gone from disk or cut short: a fault of that file, which a list of
// threads logs and shows as not known, where a fault of the store fails it.
type unreadableFile struct{ err error }

func (u unreadableFile) Error() string { return u.err.Error() }
func (u unreadableFile) Unwrap() error { return u.err }

// isUnreadable tells whether err is a stored file that cannot be read
// (unreadableFile).
func isUnreadable(err error) bool {
	_, ok := errors.AsType[unreadableFile](err)
	return ok
}

// readBlob is what a stored file holds.
func (s *Service) readBlob(hash string) ([]byte, error) {
	f, err := s.OpenBlob(hash)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}
