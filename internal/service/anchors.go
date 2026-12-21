package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"slices"

	"github.com/spiffa/spiffa/internal/derive"
	"github.com/spiffa/spiffa/internal/modelanchor"
	"github.com/spiffa/spiffa/internal/parts"
	"github.com/spiffa/spiffa/internal/store"
)

// withMeshHash is a model anchor whose pin carries Spiffa's meshHash alone
// (meshHash), on version v's file of the anchor's role (Anchor.Role): a
// meshHash the caller sent is dropped, so the pin has none while the stats
// are pending, and Placement reads the written version's stats instead.
func (s *Service) withMeshHash(ctx context.Context, assetID string, v store.Version, fileRole string, anchor json.RawMessage) (json.RawMessage, error) {
	a, err := modelanchor.Parse(anchor)
	if err != nil || a.Kind != "model" || a.Pin == nil {
		return anchor, nil
	}
	hash, err := s.meshHash(ctx, assetID, v, a.Role(fileRole), *a.Pin)
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(anchor, &fields); err != nil {
		return nil, err
	}
	pin, changed, err := pinWithHash(fields["pin"], hash)
	if err != nil || !changed {
		return anchor, err
	}
	fields["pin"] = pin
	return json.Marshal(fields)
}

// withDataHashes is a Screenshot's first comment's data (anchor's) whose
// pins on the model carry Spiffa's meshHash alone, as withMeshHash fills a
// pin's: each on the version and file of its panel, or of its lineup member
// (Screenshot.PanelOf). A pin on another asset's panel or member, that
// asset's spot, has none. Data of
// another shape stays as it is.
func (s *Service) withDataHashes(ctx context.Context, asset store.Asset, v store.Version, fileRole string, anchor, data json.RawMessage) (json.RawMessage, error) {
	a, err := modelanchor.Parse(anchor)
	var fields map[string]json.RawMessage
	var pins []map[string]json.RawMessage
	if err != nil || a.Kind != "model" || a.Screenshot == nil ||
		json.Unmarshal(data, &fields) != nil || json.Unmarshal(fields["pins"], &pins) != nil {
		return data, nil
	}
	changed := false
	for _, pin := range pins {
		var spot *modelanchor.Pin
		if pin == nil || json.Unmarshal(pin["pin"], &spot) != nil || spot == nil {
			continue // off the model
		}
		var panel, member *int
		_ = json.Unmarshal(pin["panel"], &panel)   // not an index: on no panel
		_ = json.Unmarshal(pin["member"], &member) // not an index: on its panel's model
		var hash string
		if n, role, ours := a.Screenshot.PanelOf(panel, member, asset.Slug, a.Role(fileRole)); ours {
			written := v
			var err error
			if n > 0 && n != v.Number {
				written, err = s.st.VersionByNumber(ctx, asset.ID, n)
			}
			switch {
			case err == nil:
				if hash, err = s.meshHash(ctx, asset.ID, written, role, *spot); err != nil {
					return nil, err
				}
			case !errors.Is(err, store.ErrNotFound): // a version the asset lacks: no hash
				return nil, err
			}
		}
		filled, again, err := pinWithHash(pin["pin"], hash)
		if err != nil {
			return nil, err
		}
		pin["pin"], changed = filled, changed || again
	}
	if !changed {
		return data, nil
	}
	if fields["pins"], err = json.Marshal(pins); err != nil {
		return nil, err
	}
	return json.Marshal(fields)
}

// meshHash is the hash of spot's mesh (meshOf) in the done stats of
// version v's model of role; "" when the spot names no node, while the
// stats are pending, when they list no such mesh, or when they cannot be
// read, which is logged: the note is written without the hash.
func (s *Service) meshHash(ctx context.Context, assetID string, v store.Version, role string, spot modelanchor.Pin) (string, error) {
	if spot.Node == "" {
		return "", nil
	}
	model, err := s.modelOf(ctx, v.ID, role)
	if err != nil {
		return "", err
	}
	stats, state, err := s.modelStats(ctx, assetID, model)
	if isUnreadable(err) {
		log.Printf("the stats of v%d's %s file for a pin: %v", v.Number, role, err)
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if mesh := meshOf(stats, spot.Node, spot.MeshName()); state == "done" && mesh != nil {
		return mesh.Hash, nil
	}
	return "", nil
}

// pinWithHash is a pin, a JSON object, with its meshHash hash, or with
// none for "", and whether that changed it. A pin that is no object stays
// as it is.
func pinWithHash(pin json.RawMessage, hash string) (json.RawMessage, bool, error) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(pin, &fields) != nil || fields == nil {
		return pin, false, nil
	}
	had, has := fields["meshHash"]
	if hash == "" {
		if !has {
			return pin, false, nil
		}
		delete(fields, "meshHash")
	} else {
		raw, err := json.Marshal(hash)
		if err != nil {
			return nil, false, err
		}
		if has && bytes.Equal(had, raw) {
			return pin, false, nil
		}
		fields["meshHash"] = raw
	}
	out, err := json.Marshal(fields)
	return out, true, err
}

// checkAdjustParts refuses an Adjust (anchor's) of a part that version v's
// parts file does not list, when v has one.
func (s *Service) checkAdjustParts(ctx context.Context, v store.Version, anchor json.RawMessage) error {
	a, err := modelanchor.Parse(anchor)
	if err != nil || a.Kind != "model" || a.Adjust == nil {
		return nil
	}
	listed, err := s.partsOf(ctx, v.ID)
	if err != nil || listed == nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(a.Adjust.Parts)) {
		if _, ok := listed[name]; !ok {
			return invalidf("model anchor: adjust.parts.%s: v%d's parts file has no part of that name", name, v.Number)
		}
	}
	return nil
}

// partsOf are the nodes of each part of the parts file of the version with
// that id (partsIn); nil when the version has none, or it was purged or is
// missing (derive.StoredFiles).
func (s *Service) partsOf(ctx context.Context, versionID string) (map[string][]string, error) {
	list, err := derive.StoredFiles(ctx, s.st, versionID)
	if err != nil {
		return nil, err
	}
	return s.partsIn(list)
}

// partsIn are the nodes of each part of the parts file among a version's
// files (role parts; its first that is not missing), by the part's name
// (parts.Nodes); nil when there is none. One that cannot be read is an
// unreadableFile.
func (s *Service) partsIn(list []store.File) (map[string][]string, error) {
	i := slices.IndexFunc(list, func(f store.File) bool { return f.Role == "parts" && f.Missing == "" })
	if i < 0 {
		return nil, nil
	}
	raw, err := s.readBlob(list[i].Hash)
	if err != nil {
		return nil, unreadableFile{err}
	}
	nodes, err := parts.Nodes(raw)
	if err != nil {
		return nil, unreadableFile{fmt.Errorf("reading the parts file %s: %w", list[i].Name, err)}
	}
	return nodes, nil
}
