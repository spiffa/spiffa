package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/store"
)

// RenameInput is a rename of the asset Asset to the flat slug To, which
// takes the assets.json entry of the asset EntryOf ("" for none), such as
// the older duplicate it replaces. Reason and Session are an agent's
// request's (RequestInput), which the rename route never files.
type RenameInput struct {
	Asset   string `json:"asset"`
	To      string `json:"to"`
	EntryOf string `json:"entryOf"`
	Reason  string `json:"reason"`
	Session string `json:"session"`
}

// errRenameChecked ends the write that checks a rename an agent asks for:
// the rename went through, and the write rolls it back.
var errRenameChecked = errors.New("the rename was checked")

// Rename renames an asset at once, with its parts, as the owner: the old
// slugs keep leading to them, and everything on them stays. With EntryOf
// it takes that asset's assets.json entry. Its answer says when the main
// folder's assets.json names the asset's entry otherwise: a rename never
// writes the file. Agents ask for a rename (Ask, kind rename).
func (s *Service) Rename(ctx context.Context, who Who, project string, in RenameInput) (api.Renamed, error) {
	if !who.IsOwner() {
		return api.Renamed{}, forbiddenf("agents ask: spiffa rename files a request for the owner")
	}
	if in.Asset == "" || in.To == "" {
		return api.Renamed{}, invalidf("a rename gives the asset and its new slug (to)")
	}
	asset, err := s.asset(ctx, project, in.Asset)
	if err != nil {
		return api.Renamed{}, err
	}
	var moves []store.SlugMove
	err = s.st.Write(ctx, func(tx *store.Tx) error {
		var err error
		moves, err = renameAsset(tx, asset, in.To, in.EntryOf, who.Principal.ID)
		return err
	})
	if err != nil {
		return api.Renamed{}, err
	}
	out := api.Renamed{Slug: moves[0].To, From: moves[0].From, Parts: make([]api.SlugMove, len(moves)-1)}
	for i, m := range moves[1:] {
		out.Parts[i] = api.SlugMove(m)
	}
	if out.Message, err = s.entryNameLeft(ctx, asset.ID); err != nil {
		return api.Renamed{}, err
	}
	return out, nil
}

// renameAsset renames the asset to the flat slug to, with its parts
// (store.RenameSlug), by by; with entryOf, the asset whose assets.json
// entry it takes first, of the same project (store.MoveEntry).
func renameAsset(tx *store.Tx, asset store.Asset, to, entryOf, by string) ([]store.SlugMove, error) {
	if entryOf != "" {
		other, err := tx.AssetBySlug(asset.Project, entryOf)
		if errors.Is(err, store.ErrNotFound) {
			return nil, notFoundf("no asset %s", entryOf)
		}
		if err != nil {
			return nil, err
		}
		if other.Project != asset.Project {
			return nil, invalidf("%s is in another project than %s: %s cannot take its assets.json entry", other.Slug, asset.Slug, asset.Slug)
		}
		if err := tx.MoveEntry(other.ID, asset.ID); err != nil {
			return nil, err
		}
	}
	return tx.RenameSlug(asset.ID, to, by)
}

// entryNameLeft is what is left to do in assets.json after the asset
// assetID was renamed: rename its entry when the project's main folder's
// file names it other than the asset's slug now; "" for nothing.
func (s *Service) entryNameLeft(ctx context.Context, assetID string) (string, error) {
	asset, err := s.st.AssetByID(ctx, assetID)
	if err != nil || asset.EntryID == "" {
		return "", err
	}
	m := s.projectFiles(asset.Project).main()
	if m == nil || m.File == nil {
		return "", nil
	}
	if e, ok := m.File.ByID(asset.EntryID); ok && e.Name != asset.Slug {
		return fmt.Sprintf("assets.json still names its entry %s: rename it there in your branch if it should match", e.Name), nil
	}
	return "", nil
}

// askRename files the rename request r that in gives, of target
// rename:<asset id>, checked first as Rename checks it: the rename is made
// in a write that is rolled back.
func (s *Service) askRename(ctx context.Context, project string, r store.Request, in RequestInput) (api.Request, error) {
	if in.Asset == "" || in.To == "" {
		return api.Request{}, invalidf("a rename request gives the asset and its new slug (to)")
	}
	asset, err := s.asset(ctx, project, in.Asset)
	if err != nil {
		return api.Request{}, err
	}
	err = s.st.Write(ctx, func(tx *store.Tx) error {
		if _, err := renameAsset(tx, asset, in.To, in.EntryOf, r.RequestedBy); err != nil {
			return err
		}
		return errRenameChecked
	})
	if !errors.Is(err, errRenameChecked) {
		return api.Request{}, err
	}
	r.Target, r.AssetID = "rename:"+asset.ID, asset.ID
	if r.Input, err = json.Marshal(api.RenameAsk{From: asset.Slug, To: in.To, EntryOf: in.EntryOf}); err != nil {
		return api.Request{}, err
	}
	var out api.Request
	err = s.st.Write(ctx, func(tx *store.Tx) error {
		var err error
		out, err = s.file(tx, r)
		return err
	})
	return out, err
}

// renameChange is the write that carries out the rename request r, as who:
// the rename, checked again, whose refusal is a store.ErrConflict in its
// words, so that the request stays pending. A request decided already
// changes nothing, and DecideRequest refuses it.
func (s *Service) renameChange(ctx context.Context, who Who, r store.Request) (func(*store.Tx) error, error) {
	if r.Status != "pending" {
		return func(*store.Tx) error { return nil }, nil
	}
	ask, err := renameAskOf(r)
	if err != nil {
		return nil, err
	}
	asset, err := s.st.AssetByID(ctx, r.AssetID)
	if err != nil {
		return nil, err
	}
	return func(tx *store.Tx) error {
		_, err := renameAsset(tx, asset, ask.To, ask.EntryOf, who.Principal.ID)
		if errors.Is(err, store.ErrInvalid) || errors.Is(err, store.ErrNotFound) {
			return kindError{err.Error(), store.ErrConflict}
		}
		return err
	}, nil
}

// renameAskOf is what the rename request r asks for, read from its input.
func renameAskOf(r store.Request) (api.RenameAsk, error) {
	var ask api.RenameAsk
	if err := json.Unmarshal(r.Input, &ask); err != nil {
		return api.RenameAsk{}, fmt.Errorf("reading rename request %s: %w", r.ID, err)
	}
	return ask, nil
}

// renameChanges names what the rename request r changes against before,
// the pending one it replaces: to and entryOf, when they differ.
func renameChanges(before, r store.Request) ([]string, error) {
	was, err := renameAskOf(before)
	if err != nil {
		return nil, err
	}
	is, err := renameAskOf(r)
	if err != nil {
		return nil, err
	}
	changed := []string{}
	if was.To != is.To {
		changed = append(changed, "to")
	}
	if was.EntryOf != is.EntryOf {
		changed = append(changed, "entryOf")
	}
	return changed, nil
}

// AssetAt is where the asset named by slug in the project ref names
// (ScopeOf) is: the handle of its project ("" for none) and its slug now,
// which is not slug when slug is one it had before a rename. With no
// project, a slug that more than one project has is a
// *store.AmbiguousError.
func (s *Service) AssetAt(ctx context.Context, project, slug string) (handle, current string, err error) {
	a, err := s.asset(ctx, project, slug)
	return a.Handle, a.Slug, err
}

// OldAssetAt is AssetAt for an old address, /a/<slug>, that more than one
// project's asset has: the one asset of the slug, or an alias of it,
// created before the projects migration (store.AssetsBeforeProjects), when
// there is exactly one, which the old address named; found is false when
// there is none or more.
func (s *Service) OldAssetAt(ctx context.Context, slug string) (handle, current string, found bool, err error) {
	old, err := s.st.AssetsBeforeProjects(ctx, slug)
	if err != nil || len(old) != 1 {
		return "", "", false, err
	}
	return old[0].Handle, old[0].Slug, true, nil
}
