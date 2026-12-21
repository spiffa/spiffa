package service

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"maps"
	"slices"
	"strings"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/derive"
	"github.com/spiffa/spiffa/internal/modelanchor"
	"github.com/spiffa/spiffa/internal/parts"
	"github.com/spiffa/spiffa/internal/store"
)

// Where a model thread stands on the version on screen: its surface
// references, the spots on the model's surface it is about, against that
// version's meshes. A reference is current while its mesh's content hash is
// the one it had when the note was written, outdated once the hash changed
// or the mesh is gone, and unknown while stats are pending or when it names
// no node (an imported pin with a point only).
const (
	placedCurrent  = "current"
	placedOutdated = "outdated"
	placedUnknown  = "unknown"
	// placedNone is a thread with no spot to place: a general comment, a
	// model's camera-only note or Screenshot without pins on the model, or
	// a thread of a kind other than model, scene, image and text.
	placedNone = "none"
)

// surfaceRef is a spot on a model's surface a thread refers to: a node (a
// node path, or a name) and its mesh's name, or an Adjust's part by its
// name, on the written version's file of a role, with the mesh's hash when
// Spiffa filled it (a pin's meshHash, withMeshHash). writtenID is "" when the
// written version is not there.
type surfaceRef struct {
	writtenID string
	role      string
	node      string
	mesh      string
	meshHash  string
	part      string
}

// placer places threads of an asset on version on. It reads what a list
// of threads needs once: each version's files and the version of each
// number, the stats of each version file, the parts file of each version
// and the node paths of each model.
type placer struct {
	s        *Service
	asset    store.Asset
	on       store.Version
	files    map[string][]store.File // by version id
	versions map[int]string          // a version's id by its number; "" when the asset has none
	stats    map[[2]string]fileStats // by version id and role
	parts    map[string]partsFile    // by version id
	paths    map[string][]string     // a model's node paths, by its hash; nil when they cannot be read
}

// partsFile is a version's parts file, the nodes of each part by its name
// (parts.Nodes); listed is false when the version has none. One that
// cannot be read lists no part.
type partsFile struct {
	nodes  map[string][]string
	listed bool
}

// fileStats are a version file's stats, with their state: done, pending,
// failed, missing when the version has no model of the role, or unreadable
// when made stats cannot be read.
type fileStats struct {
	stats ModelStats
	state string
}

func (s *Service) placer(asset store.Asset, on store.Version) *placer {
	return &placer{s: s, asset: asset, on: on, files: map[string][]store.File{}, versions: map[int]string{}, stats: map[[2]string]fileStats{},
		parts: map[string]partsFile{}, paths: map[string][]string{}}
}

// placerOn is the placer of the asset with id assetID on its version n, or
// for 0 on its latest (versionOnScreen).
func (s *Service) placerOn(ctx context.Context, assetID string, n int) (*placer, error) {
	asset, err := s.st.AssetByID(ctx, assetID)
	if err != nil {
		return nil, err
	}
	on, err := s.versionOnScreen(ctx, asset, n)
	if err != nil {
		return nil, err
	}
	return s.placer(asset, on), nil
}

// place sets, in out (th as the API gives it), where th stands on the
// placer's version: its Placement, its anchor at the new place when it
// moved (PlacedAnchor), and that version's number, PlacedOn.
func (p *placer) place(ctx context.Context, th store.Thread, out *api.Thread) error {
	placement, placed, err := p.placement(ctx, th)
	if err != nil {
		return err
	}
	out.Placement, out.PlacedAnchor, out.PlacedOn = placement, placed, p.on.Number
	return nil
}

// versionFiles are the files of the version with that id whose bytes Spiffa
// holds (derive.StoredFiles: none that is missing or purged), listed once.
func (p *placer) versionFiles(ctx context.Context, versionID string) ([]store.File, error) {
	if got, ok := p.files[versionID]; ok {
		return got, nil
	}
	list, err := derive.StoredFiles(ctx, p.s.st, versionID)
	if err != nil {
		return nil, err
	}
	p.files[versionID] = list
	return list, nil
}

// model is a version's model of a role (modelIn), nil when it has none.
func (p *placer) model(ctx context.Context, versionID, role string) (*store.File, error) {
	list, err := p.versionFiles(ctx, versionID)
	if err != nil {
		return nil, err
	}
	return modelIn(list, role), nil
}

// versionID is the id of the asset's version numbered n, looked up once;
// "" when the asset has none.
func (p *placer) versionID(ctx context.Context, n int) (string, error) {
	if id, ok := p.versions[n]; ok {
		return id, nil
	}
	v, err := p.s.st.VersionByNumber(ctx, p.asset.ID, n)
	switch {
	case errors.Is(err, store.ErrNotFound):
		v.ID = ""
	case err != nil:
		return "", err
	}
	p.versions[n] = v.ID
	return v.ID, nil
}

// placement is where th stands on the placer's version, by its anchor's
// kind: a model thread's as modelPlacement says, a scene thread's as
// scenePlacement says, a picture's as imagePlacement, a passage's as
// textPlacement, a video's as videoPlacement and a sound's as
// audioPlacement say, with its anchor at the new place when it moved; a
// general comment and a thread of another kind are none.
func (p *placer) placement(ctx context.Context, th store.Thread) (string, json.RawMessage, error) {
	var head struct {
		Kind string `json:"kind"`
	}
	_ = json.Unmarshal(th.Anchor, &head) // none, or not an object: no kind
	switch head.Kind {
	case "model":
		state, err := p.modelPlacement(ctx, th)
		return state, nil, err
	case "scene":
		return p.scenePlacement(ctx, th)
	case "image":
		return p.imagePlacement(ctx, th)
	case "text":
		return p.textPlacement(ctx, th)
	case "video":
		return p.videoPlacement(ctx, th)
	case "audio":
		return p.audioPlacement(ctx, th)
	}
	return placedNone, nil, nil
}

// modelPlacement is where a model thread stands on the placer's version:
// none without a surface reference; otherwise outdated when any reference
// is, else unknown when any is, else current. A reference written on that
// version (a pin of a Screenshot on another version's panel was written on
// that one) is current.
func (p *placer) modelPlacement(ctx context.Context, th store.Thread) (string, error) {
	refs, err := p.references(ctx, th)
	if err != nil || len(refs) == 0 {
		return placedNone, err
	}
	placed := placedCurrent
	for _, ref := range refs {
		if ref.writtenID == p.on.ID {
			continue
		}
		state, err := p.refState(ctx, ref)
		if err != nil {
			return "", err
		}
		switch state {
		case placedOutdated:
			return placedOutdated, nil
		case placedUnknown:
			placed = placedUnknown
		}
	}
	return placed, nil
}

// references are a model thread's surface references: its pin; each pin
// of its Screenshot on the model (from the root comment's data), on the
// version and file of its panel or its lineup member (Screenshot.PanelOf;
// one of another asset is that asset's spot, not this one's); and each part its Adjust moves, by
// the part's name. Threads of other kinds have none.
func (p *placer) references(ctx context.Context, th store.Thread) ([]surfaceRef, error) {
	a, err := modelanchor.Parse(th.Anchor)
	if err != nil || a.Kind != "model" {
		return nil, nil
	}
	role := a.Role(th.FileRole)
	var refs []surfaceRef
	if a.Pin != nil {
		refs = append(refs, surfaceRef{writtenID: th.VersionID, role: role, node: a.Pin.Node, mesh: a.Pin.MeshName(), meshHash: a.Pin.MeshHash})
	}
	if a.Screenshot != nil && len(th.Comments) > 0 {
		for _, mark := range modelanchor.ParseMarks(th.Comments[0].Data).Pins {
			if mark.Pin == nil {
				continue // off the model
			}
			n, panelRole, ours := a.Screenshot.PanelOf(mark.Panel, mark.Member, th.AssetSlug, role)
			if !ours {
				continue
			}
			ref := surfaceRef{writtenID: th.VersionID, role: panelRole, node: mark.Pin.Node, mesh: mark.Pin.MeshName(), meshHash: mark.Pin.MeshHash}
			if n > 0 && n != th.Version {
				if ref.writtenID, err = p.versionID(ctx, n); err != nil {
					return nil, err
				}
			}
			refs = append(refs, ref)
		}
	}
	if a.Adjust != nil {
		for _, part := range slices.Sorted(maps.Keys(a.Adjust.Parts)) {
			refs = append(refs, surfaceRef{writtenID: th.VersionID, role: role, part: part})
		}
	}
	return refs, nil
}

// refState is where one surface reference stands on the placer's version:
// its mesh's hash when written (the note's, else the written version's
// stats') against the hash of that version's mesh of the node, then of the
// mesh's name. An Adjust's part stands as partState says.
func (p *placer) refState(ctx context.Context, ref surfaceRef) (string, error) {
	if ref.part != "" {
		return p.partState(ctx, ref)
	}
	if ref.node == "" || ref.writtenID == "" {
		return placedUnknown, nil
	}
	written := ref.meshHash
	if written == "" {
		then, err := p.fileStats(ctx, ref.writtenID, ref.role)
		if err != nil {
			return "", err
		}
		mesh := meshOf(then.stats, ref.node, ref.mesh)
		if then.state != "done" || mesh == nil {
			return placedUnknown, nil
		}
		written = mesh.Hash
	}
	now, err := p.fileStats(ctx, p.on.ID, ref.role)
	switch {
	case err != nil:
		return "", err
	case now.state == "missing":
		return placedOutdated, nil
	case now.state != "done":
		return placedUnknown, nil
	}
	if mesh := meshOf(now.stats, ref.node, ref.mesh); mesh != nil && mesh.Hash == written {
		return placedCurrent, nil
	}
	return placedOutdated, nil
}

// partState is where an Adjust's part stands on the placer's version: the
// meshes at and under its nodes, as the parts file of the version it was
// written on lists them and Resolve finds them among that version's model's
// node paths, each against the shown version's mesh of the same node path.
// It is outdated once any of their hashes changed or one is gone, unknown
// while stats are pending, when the part or one of its nodes is not found,
// or when no mesh is at or under them. Written on a version without a parts
// file, the part's name is a node's, as a pin's node.
func (p *placer) partState(ctx context.Context, ref surfaceRef) (string, error) {
	if ref.writtenID == "" {
		return placedUnknown, nil
	}
	file, err := p.partsFile(ctx, ref.writtenID)
	if err != nil {
		return "", err
	}
	if !file.listed {
		return p.refState(ctx, surfaceRef{writtenID: ref.writtenID, role: ref.role, node: ref.part})
	}
	nodes, ok := file.nodes[ref.part]
	if !ok {
		return placedUnknown, nil
	}
	then, err := p.fileStats(ctx, ref.writtenID, ref.role)
	if err != nil || then.state != "done" {
		return placedUnknown, err
	}
	paths, err := p.nodePaths(ctx, ref.writtenID, ref.role)
	if err != nil || paths == nil {
		return placedUnknown, err
	}
	var meshes []MeshStats
	for _, node := range nodes {
		path, err := parts.Resolve(node, paths)
		if err != nil {
			return placedUnknown, nil
		}
		for _, m := range then.stats.Meshes {
			if m.Node == path || strings.HasPrefix(m.Node, path+"/") {
				meshes = append(meshes, m)
			}
		}
	}
	if len(meshes) == 0 {
		return placedUnknown, nil
	}
	now, err := p.fileStats(ctx, p.on.ID, ref.role)
	switch {
	case err != nil:
		return "", err
	case now.state == "missing":
		return placedOutdated, nil
	case now.state != "done":
		return placedUnknown, nil
	}
	for _, m := range meshes {
		if !slices.ContainsFunc(now.stats.Meshes, func(shown MeshStats) bool { return shown.Node == m.Node && shown.Hash == m.Hash }) {
			return placedOutdated, nil
		}
	}
	return placedCurrent, nil
}

// partsFile is the parts file of the version with that id, read once. One
// that cannot be read is logged and lists no part: its Adjusts are
// unknown.
func (p *placer) partsFile(ctx context.Context, versionID string) (partsFile, error) {
	if got, ok := p.parts[versionID]; ok {
		return got, nil
	}
	list, err := p.versionFiles(ctx, versionID)
	if err != nil {
		return partsFile{}, err
	}
	nodes, err := p.s.partsIn(list)
	switch {
	case isUnreadable(err):
		log.Printf("the parts file of a version of %s for placing its Adjusts: %v", p.asset.Slug, err)
		p.parts[versionID] = partsFile{nodes: map[string][]string{}, listed: true}
	case err != nil:
		return partsFile{}, err
	default:
		p.parts[versionID] = partsFile{nodes: nodes, listed: nodes != nil}
	}
	return p.parts[versionID], nil
}

// nodePaths are the node paths of a version's model of a role
// (parts.ReadGLBNodePaths), read once per model; nil when the version has
// no such model or its paths cannot be read, which is logged.
func (p *placer) nodePaths(ctx context.Context, versionID, role string) ([]string, error) {
	model, err := p.model(ctx, versionID, role)
	if err != nil || model == nil {
		return nil, err
	}
	if got, ok := p.paths[model.Hash]; ok {
		return got, nil
	}
	f, err := p.s.OpenBlob(model.Hash)
	var paths []string
	if err == nil {
		paths, err = parts.ReadGLBNodePaths(f)
		f.Close()
	}
	if err != nil {
		log.Printf("the node paths of %s's %s file for placing its Adjusts: %v", p.asset.Slug, role, err)
	}
	p.paths[model.Hash] = paths
	return paths, nil
}

// fileStats are the stats of a version's model of a role, read once. Made
// stats that cannot be read are logged and unreadable: the threads on them
// are unknown, and a store that fails fails the list.
func (p *placer) fileStats(ctx context.Context, versionID, role string) (fileStats, error) {
	key := [2]string{versionID, role}
	if got, ok := p.stats[key]; ok {
		return got, nil
	}
	model, err := p.model(ctx, versionID, role)
	if err != nil {
		return fileStats{}, err
	}
	stats, state, err := p.s.modelStats(ctx, p.asset.ID, model)
	if isUnreadable(err) {
		log.Printf("the stats of %s's %s file for placing its threads: %v", p.asset.Slug, role, err)
		state, err = "unreadable", nil
	}
	if err != nil {
		return fileStats{}, err
	}
	p.stats[key] = fileStats{stats: stats, state: state}
	return p.stats[key], nil
}

// meshOf is the mesh of stats on node: a node path, or a node's name (no
// slash) that is the last segment of exactly one path (parts.Resolve, over
// the paths of the nodes with a mesh); else the one mesh named mesh; nil
// when there is none.
func meshOf(stats ModelStats, node, mesh string) *MeshStats {
	paths := make([]string, len(stats.Meshes))
	for i, m := range stats.Meshes {
		paths[i] = m.Node
	}
	if path, err := parts.Resolve(node, paths); err == nil {
		return &stats.Meshes[slices.Index(paths, path)]
	}
	if mesh == "" {
		return nil
	}
	return onlyMesh(stats, func(m MeshStats) bool { return m.Name == mesh })
}

// onlyMesh is the one mesh of stats that matches, nil for none or several.
func onlyMesh(stats ModelStats, match func(MeshStats) bool) *MeshStats {
	var found *MeshStats
	for i := range stats.Meshes {
		if !match(stats.Meshes[i]) {
			continue
		}
		if found != nil {
			return nil
		}
		found = &stats.Meshes[i]
	}
	return found
}
