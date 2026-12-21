package service

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"maps"
	"slices"
	"strconv"
	"strings"

	lru "github.com/hashicorp/golang-lru/v2"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/derive"
	"github.com/spiffa/spiffa/internal/lod"
	"github.com/spiffa/spiffa/internal/parts"
	"github.com/spiffa/spiffa/internal/store"
)

// glbJSONsKept is how many GLBs' JSON chunks a service keeps, by their
// blob's hash: a version's levels read its model and LOD files, and a page
// reads a version or two at a time.
const glbJSONsKept = 16

// errLevelsKind refuses levels on a version of an asset that is no model.
var errLevelsKind = invalidf("levels are for model versions")

// newGLBJSONs is the cache of GLBs' JSON chunks a service keeps.
func newGLBJSONs() *lru.Cache[string, []byte] {
	c, err := lru.New[string, []byte](glbJSONsKept)
	if err != nil {
		panic(err) // lru.New refuses only a size below 1
	}
	return c
}

// registeredLevels is what versions.lod holds: a version's registered
// levels, without their paths, which lod.Check finds again.
type registeredLevels struct {
	Levels []lod.Level `json:"levels"`
}

// LevelsChange is a change of a version's levels, exactly one of: Levels,
// registered in their place; Keep "detected", which registers the levels
// Spiffa detects; Clear, which registers none, so they are detected again;
// or From, the metres at which each level by its key starts, which
// registers the version's levels as they are with those starts.
type LevelsChange struct {
	Levels []lod.Level        `json:"levels"`
	Keep   string             `json:"keep"`
	Clear  bool               `json:"clear"`
	From   map[string]float64 `json:"from"`
}

// Levels are version n's LOD levels: its registered ones, else the ones
// Spiffa detects (lod.Resolve).
func (s *Service) Levels(ctx context.Context, project, slug string, n int) (api.Levels, error) {
	asset, err := s.asset(ctx, project, slug)
	if err != nil {
		return api.Levels{}, err
	}
	if asset.Kind != "model" {
		return api.Levels{}, errLevelsKind
	}
	v, err := s.version(ctx, asset, n)
	if err != nil {
		return api.Levels{}, err
	}
	files, err := s.storedLevelFiles(ctx, v.ID)
	if err != nil {
		return api.Levels{}, err
	}
	return resolveLevels(v.LOD, files)
}

// SetLevels changes version n's levels as ch says and answers them. Only
// the owner, locally or on a paired device, and the version's author may;
// levels lod.Check refuses are refused with its words. Each change is one
// version.lod event (store.SetVersionLOD).
func (s *Service) SetLevels(ctx context.Context, who Who, project, slug string, n int, ch LevelsChange) (api.Levels, error) {
	asset, err := s.asset(ctx, project, slug)
	if err != nil {
		return api.Levels{}, err
	}
	if asset.Kind != "model" {
		return api.Levels{}, errLevelsKind
	}
	v, err := s.version(ctx, asset, n)
	if err != nil {
		return api.Levels{}, err
	}
	if !who.IsOwner() && who.Principal.ID != v.AuthorID {
		return api.Levels{}, forbiddenf("only the owner or the version's author can change its levels")
	}
	given := 0
	for _, set := range []bool{ch.Levels != nil, ch.Keep != "", ch.Clear, ch.From != nil} {
		if set {
			given++
		}
	}
	if given != 1 {
		return api.Levels{}, invalidf("give exactly one of levels, keep, clear and from")
	}
	files, err := s.storedLevelFiles(ctx, v.ID)
	if err != nil {
		return api.Levels{}, err
	}
	var levels []lod.Level
	switch {
	case ch.Levels != nil:
		levels = ch.Levels
	case ch.Keep != "":
		if ch.Keep != "detected" {
			return api.Levels{}, invalidf(`keep: give "detected"`)
		}
		set, err := currentLevels(v.LOD, files)
		if err != nil {
			return api.Levels{}, err
		}
		if set.Source != "detected" {
			return api.Levels{}, invalidf("v%d has no detected levels to keep", n)
		}
		levels = set.Levels
	case ch.From != nil:
		set, err := currentLevels(v.LOD, files)
		if err != nil {
			return api.Levels{}, err
		}
		levels = set.Levels
		for _, key := range slices.Sorted(maps.Keys(ch.From)) {
			i := slices.IndexFunc(levels, func(l lod.Level) bool { return l.Key == key })
			if i < 0 {
				return api.Levels{}, invalidf("v%d has no level %s", n, key)
			}
			from := ch.From[key]
			levels[i].From, levels[i].Size = &from, nil
		}
	}
	var raw json.RawMessage
	if !ch.Clear {
		if raw, err = levelsJSON(levels, files); err != nil {
			return api.Levels{}, err
		}
	}
	if err := s.st.SetVersionLOD(ctx, v.ID, raw, who.Principal.ID); err != nil {
		return api.Levels{}, err
	}
	return resolveLevels(raw, files)
}

// levelsJSON is levels as versions.lod holds them, once lod.Check takes
// them against files: their paths left out.
func levelsJSON(levels []lod.Level, files []lod.File) (json.RawMessage, error) {
	if _, err := lod.Check(levels, files); err != nil {
		return nil, invalidf("%v", err)
	}
	kept := make([]lod.Level, len(levels))
	for i, l := range levels {
		l.Paths = nil
		kept[i] = l
	}
	return json.Marshal(registeredLevels{Levels: kept})
}

// currentLevels are the levels of a version whose versions.lod is raw, of
// its level files files (lod.Resolve).
func currentLevels(raw json.RawMessage, files []lod.File) (lod.Set, error) {
	var reg registeredLevels
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &reg); err != nil {
			return lod.Set{}, err
		}
	}
	return lod.Resolve(reg.Levels, files), nil
}

// resolveLevels is currentLevels as the API answers them.
func resolveLevels(raw json.RawMessage, files []lod.File) (api.Levels, error) {
	set, err := currentLevels(raw, files)
	if err != nil {
		return api.Levels{}, err
	}
	out := api.Levels{Levels: make([]api.Level, len(set.Levels)), Source: set.Source, Warnings: []string{}}
	for i, l := range set.Levels {
		out.Levels[i] = api.Level(l)
	}
	out.Warnings = append(out.Warnings, set.Warnings...)
	return out, nil
}

// levelFiles are the files of list that levels draw: the first .glb of
// role model and of each lod:* role (derive.IsModel), model first, each
// with its JSON chunk as read reads list[i]'s.
func levelFiles(list []store.File, read func(i int) ([]byte, error)) ([]lod.File, error) {
	var out []lod.File
	for i, f := range list {
		if !derive.IsModel(f) || strings.HasPrefix(f.Role, "variant:") ||
			slices.ContainsFunc(out, func(had lod.File) bool { return had.Role == f.Role }) {
			continue
		}
		raw, err := read(i)
		if err != nil {
			return nil, err
		}
		out = append(out, lod.File{Role: f.Role, JSON: raw})
	}
	if i := slices.IndexFunc(out, func(f lod.File) bool { return f.Role == "model" }); i > 0 {
		model := out[i]
		out = slices.Insert(slices.Delete(out, i, i+1), 0, model)
	}
	return out, nil
}

// storedLevelFiles are the level files (levelFiles) of the version with
// that id among the files Spiffa holds (derive.StoredFiles), each JSON chunk
// read once while it is among the glbJSONsKept used last. A file that is
// no GLB has none; one that cannot be read is logged and has none.
func (s *Service) storedLevelFiles(ctx context.Context, versionID string) ([]lod.File, error) {
	list, err := derive.StoredFiles(ctx, s.st, versionID)
	if err != nil {
		return nil, err
	}
	return levelFiles(list, func(i int) ([]byte, error) {
		hash := list[i].Hash
		if raw, ok := s.glbJSONs.Get(hash); ok {
			return raw, nil
		}
		f, err := s.OpenBlob(hash)
		if err != nil {
			log.Printf("the JSON of %s for its levels: %v", list[i].Name, err)
			return nil, nil
		}
		defer f.Close()
		raw, err := parts.ReadGLBJSON(f)
		switch {
		case errors.Is(err, parts.ErrNotGLB):
			raw = nil
		case err != nil:
			log.Printf("the JSON of %s for its levels: %v", list[i].Name, err)
			return nil, nil
		}
		s.glbJSONs.Add(hash, raw)
		return raw, nil
	})
}

// publishLevels are levels a publish registers, as versions.lod holds
// them (levelsJSON), against the level files among its files in, read
// where they are, by path from the allowed folders, before any is stored.
// Levels on an asset of another kind than model are refused, and so are
// files given as storeFiles refuses them.
func (s *Service) publishLevels(ctx context.Context, who Who, kind string, levels []lod.Level, in []FileInput, allowed folders) (json.RawMessage, error) {
	if kind != "model" {
		return nil, errLevelsKind
	}
	list, err := checkFiles(who, in)
	if err != nil {
		return nil, err
	}
	sources := make([]fileSource, len(in))
	for i, f := range in {
		sources[i] = fileSource{hash: f.Hash, path: f.Path}
	}
	if err := s.checkStored(ctx, "file", sources); err != nil {
		return nil, err
	}
	files, err := levelFiles(list, func(i int) ([]byte, error) {
		f, err := s.openInput(in[i], allowed)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		raw, err := parts.ReadGLBJSON(f)
		if errors.Is(err, parts.ErrNotGLB) {
			return nil, nil
		}
		return raw, err
	})
	if err != nil {
		return nil, err
	}
	return levelsJSON(levels, files)
}

// LevelLine is a level in words, as spiffa lod and get_asset list it: its
// key, its name, its file with the patterns of its nodes, where it starts,
// and where the version's levels come from (source), such as
// "lod:far  Far  model: body_far, wheel_*  from 14 m  (registered)".
func LevelLine(l api.Level, source string) string {
	words := []string{l.Key, lod.Name(lod.Level(l)), l.File}
	if len(l.Nodes) > 0 {
		words[2] += ": " + strings.Join(l.Nodes, ", ")
	}
	switch {
	case l.From != nil:
		words = append(words, "from "+strconv.FormatFloat(*l.From, 'f', -1, 64)+" m")
	case l.Size != nil:
		words = append(words, "under "+strconv.FormatFloat(*l.Size*100, 'g', 6, 64)+" % of the view")
	}
	return strings.Join(append(words, "("+source+")"), "  ")
}
