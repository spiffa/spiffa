package service

import (
	"context"
	"encoding/json"
	"log"
	"slices"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/lod"
	"github.com/spiffa/spiffa/internal/store"
)

// LevelStats are the stats of version n's LOD level key (Levels): those of
// the meshes it shows of its file, with the change since the newest
// earlier version that counts and has a model, at the same level. When
// that version has no level of the key, PreviousMissing says so and there
// is no change. Stats not made yet, of either, are asked for and pending
// meanwhile, and so are stats of rev 1, which cannot be split by level.
func (s *Service) LevelStats(ctx context.Context, project, slug string, n int, key string) (api.VersionStats, error) {
	asset, err := s.asset(ctx, project, slug)
	if err != nil {
		return api.VersionStats{}, err
	}
	if asset.Kind != "model" {
		return api.VersionStats{}, errLevelsKind
	}
	v, err := s.version(ctx, asset, n)
	if err != nil {
		return api.VersionStats{}, err
	}
	out, cur, found, err := s.levelStatsOf(ctx, asset.ID, v, key)
	if err != nil {
		return api.VersionStats{}, err
	}
	if !found {
		return api.VersionStats{}, notFoundf("v%d of %s has no level %s", n, slug, key)
	}
	prevNumber, prevModel, err := s.previousModel(ctx, asset, v, "model")
	if err != nil || prevModel == nil {
		return out, err
	}
	out.Previous = prevNumber
	before, err := s.version(ctx, asset, prevNumber)
	if err != nil {
		return api.VersionStats{}, err
	}
	prev, prevStats, found, err := s.levelStatsOf(ctx, asset.ID, before, key)
	switch {
	case err != nil:
		// the stats asked for stand without the change since
		if ctx.Err() != nil {
			return api.VersionStats{}, ctx.Err()
		}
		log.Printf("the stats of %s of v%d of %s: %v", key, prevNumber, slug, err)
	case !found:
		out.PreviousMissing = true
	case out.State == "done" && prev.State == "done":
		delta := StatsDelta(prevStats, cur)
		out.Delta = &delta
	}
	return out, nil
}

// levelStatsOf are the stats of level key of version v (statsOf), once
// done those of the meshes the level shows (levelOf); found tells whether
// v has the level.
func (s *Service) levelStatsOf(ctx context.Context, assetID string, v store.Version, key string) (out api.VersionStats, stats ModelStats, found bool, err error) {
	files, err := s.storedLevelFiles(ctx, v.ID)
	if err != nil {
		return api.VersionStats{}, ModelStats{}, false, err
	}
	set, err := currentLevels(v.LOD, files)
	if err != nil {
		return api.VersionStats{}, ModelStats{}, false, err
	}
	i := slices.IndexFunc(set.Levels, func(l lod.Level) bool { return l.Key == key })
	if i < 0 {
		return api.VersionStats{}, ModelStats{}, false, nil
	}
	file := set.Levels[i].File
	model, err := s.modelOf(ctx, v.ID, file)
	if err != nil || model == nil {
		return api.VersionStats{}, ModelStats{}, model != nil, err
	}
	out, whole, err := s.statsOf(ctx, assetID, *model)
	if err != nil {
		return api.VersionStats{}, ModelStats{}, true, err
	}
	out.Level = key
	if out.State != "done" {
		return out, ModelStats{}, true, nil
	}
	if whole.MaterialTextures == nil || whole.AccessorBytes == nil {
		// rev 1's, shown while rev 2's are made
		return api.VersionStats{State: "pending", Level: key}, ModelStats{}, true, nil
	}
	paths := make([]string, len(whole.Meshes))
	for i, m := range whole.Meshes {
		paths[i] = m.Node
	}
	hidden := lod.Hidden(set, key, file, paths)
	stats = levelOf(whole, slices.DeleteFunc(paths, func(p string) bool { return slices.Contains(hidden, p) }))
	if out.Stats, err = json.Marshal(stats); err != nil {
		return api.VersionStats{}, ModelStats{}, true, err
	}
	return out, stats, true, nil
}

// LevelTotals are the totals of the meshes of st whose node path is among
// shown: their triangles, vertices and primitives, per node as drawn; the
// meshes, materials and textures they use, each once; and gpuBytes, the
// bytes of their accessors and textures on the GPU, each once however many
// nodes or meshes share it, as the whole file's totals count them.
func LevelTotals(st ModelStats, shown []string) map[string]int64 {
	meshes := shownMeshes(st, shown)
	totals := map[string]int64{"triangles": 0, "vertices": 0, "primitives": 0, "gpuBytes": 0}
	unique, materials, accessors := map[int]bool{}, map[int]bool{}, map[int]bool{}
	for _, m := range meshes {
		totals["triangles"] += m.Triangles
		totals["vertices"] += m.Vertices
		totals["primitives"] += m.Primitives
		unique[m.Mesh] = true
		for _, i := range m.Materials {
			materials[i] = true
		}
		for _, i := range m.Accessors {
			if i >= 0 && i < len(st.AccessorBytes) && !accessors[i] {
				accessors[i] = true
				totals["gpuBytes"] += st.AccessorBytes[i]
			}
		}
	}
	totals["meshes"] = int64(len(unique))
	textures := levelTextures(st, meshes)
	for _, t := range textures {
		totals["gpuBytes"] += st.Textures[t].GPUBytes
	}
	totals["materials"] = int64(len(materials))
	totals["textures"] = int64(len(textures))
	return totals
}

// levelOf are st as a level that shows the meshes whose node path is among
// shown: those meshes, the textures their materials use, and their totals
// (LevelTotals); MaterialTextures, by the file's texture indices, are left
// out.
func levelOf(st ModelStats, shown []string) ModelStats {
	out := st
	out.Totals = LevelTotals(st, shown)
	out.Meshes = shownMeshes(st, shown)
	out.Textures = []TextureStats{}
	for _, t := range levelTextures(st, out.Meshes) {
		out.Textures = append(out.Textures, st.Textures[t])
	}
	out.MaterialTextures = nil
	return out
}

// shownMeshes are the meshes of st whose node path is among shown.
func shownMeshes(st ModelStats, shown []string) []MeshStats {
	return slices.DeleteFunc(slices.Clone(st.Meshes), func(m MeshStats) bool { return !slices.Contains(shown, m.Node) })
}

// levelTextures are the indices of st's textures that meshes' materials
// use, in order.
func levelTextures(st ModelStats, meshes []MeshStats) []int {
	var out []int
	for _, m := range meshes {
		for _, i := range m.Materials {
			if i < 0 || i >= len(st.MaterialTextures) {
				continue
			}
			for _, t := range st.MaterialTextures[i] {
				if t >= 0 && t < len(st.Textures) && !slices.Contains(out, t) {
					out = append(out, t)
				}
			}
		}
	}
	slices.Sort(out)
	return out
}
