package service

import (
	"cmp"
	"context"
	"errors"
	"slices"

	"github.com/spiffa/spiffa/internal/derive"
	"github.com/spiffa/spiffa/internal/modelanchor"
	"github.com/spiffa/spiffa/internal/store"
)

// maxLineupFile is the most a lineup file holds: its 16 members take a few
// kilobytes.
const maxLineupFile = 64 << 10

// lineup is a lineup file (role lineup): the models a lineup shows
// together, side by side in the listed order (layout row) or each at its
// own position (layout given).
type lineup struct {
	SpiffaLineup int                      `json:"spiffaLineup"`
	Layout       string                   `json:"layout"`
	Members      []modelanchor.LineMember `json:"members"`
}

// checkLineups refuses a version's lineup files (role lineup) unless
// checkLineup takes each. in are the files as the publish names them, out
// as checkFiles returns them. It reads them where they are, by path or by
// hash, before any is stored, and returns the bytes it checked of each, by
// its index, which the publish stores.
func (s *Service) checkLineups(ctx context.Context, project string, in []FileInput, out []store.File, allowed folders) (map[int][]byte, error) {
	checked := map[int][]byte{}
	for i, f := range out {
		if f.Role != "lineup" {
			continue
		}
		raw, err := s.readInput(in[i], maxLineupFile, allowed)
		switch {
		case err != nil:
			return nil, err
		case len(raw) > maxLineupFile:
			return nil, invalidf("file %d: a lineup file holds at most %d KB", i+1, maxLineupFile>>10)
		}
		if err := s.checkLineup(ctx, project, raw); errors.Is(err, store.ErrInvalid) {
			return nil, invalidf("file %d: %v", i+1, err)
		} else if err != nil {
			return nil, err
		}
		checked[i] = raw
	}
	return checked, nil
}

// checkLineup refuses a lineup file that is not of lineup's shape (a key
// it lacks, a value of the wrong type, spiffaLineup other than 1, a layout
// other than row or given), that lists no member or more than
// modelanchor.MostMembers, or one of whose members is not one: a member
// whose fields LineMember.Check refuses; whose asset is not a model asset
// Spiffa has; whose version the asset lacks, is withdrawn, is a draft or is
// itself a lineup (it holds a lineup file); whose role (model unless given) is no
// .glb file of that version; or, in a given layout, without its position.
// A member's refusal names it by its place in the list, from 1, its asset
// and version. Refusals are store.ErrInvalid errors.
func (s *Service) checkLineup(ctx context.Context, project string, raw []byte) error {
	var l lineup
	wrong := modelanchor.StrictFault(raw, &l)
	switch {
	case wrong != "":
	case l.SpiffaLineup != 1:
		wrong = "spiffaLineup: give 1"
	case l.Layout != "row" && l.Layout != "given":
		wrong = "layout: give row or given"
	case len(l.Members) == 0 || len(l.Members) > modelanchor.MostMembers:
		return invalidf("a lineup lists 1 to %d members", modelanchor.MostMembers)
	}
	if wrong != "" {
		return invalidf("a lineup file: %s", wrong)
	}
	for i, m := range l.Members {
		wrong, err := s.memberFault(ctx, project, m, l.Layout)
		switch {
		case err != nil:
			return err
		case wrong != "":
			return invalidf("member %d (%s v%d): %s", i+1, m.Asset, m.Version, wrong)
		}
	}
	return nil
}

// memberFault says what keeps m from being a member of a lineup of layout,
// "" for nothing (checkLineup), its asset one of the project ("" for any);
// its error is a read's that failed.
func (s *Service) memberFault(ctx context.Context, project string, m modelanchor.LineMember, layout string) (string, error) {
	if err := m.Check(); err != nil {
		return err.Error(), nil
	}
	if layout == "given" && m.Position == nil {
		return "position: a given layout places every member: give its position", nil
	}
	asset, err := s.st.AssetBySlug(ctx, project, m.Asset)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return "no asset has that slug", nil
	case err != nil:
		return "", err
	case asset.Kind != "model":
		return "it is " + withArticle(asset.Kind) + " asset: a member is a model", nil
	}
	v, err := s.st.VersionByNumber(ctx, asset.ID, m.Version)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return "the asset has no such version", nil
	case err != nil:
		return "", err
	case v.Withdrawn != "":
		return "the version is withdrawn", nil
	case v.Draft:
		// promoting a draft renumbers it, and a lineup file, stored as
		// checked, would go on naming a number that no longer is
		return "the version is a draft: a lineup never lists a draft, promote it first", nil
	}
	files, err := s.st.Files(ctx, v.ID)
	if err != nil {
		return "", err
	}
	role := cmp.Or(m.Role, "model")
	switch {
	case slices.ContainsFunc(files, func(f store.File) bool { return f.Role == "lineup" }):
		return "it is a lineup: a member is a model, never another lineup", nil
	case !slices.ContainsFunc(files, func(f store.File) bool { return f.Role == role && derive.IsModel(f) }):
		return "the version has no .glb file of role " + role, nil
	}
	return "", nil
}
