package service

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"uuid"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/assetsfile"
	"github.com/spiffa/spiffa/internal/store"
)

// initAsset is an asset the first fill writes: its name in the file, the
// stripped slug unless that clashes, and the version it maps to the
// entry's v1, its newest approved one ("" for none).
type initAsset struct {
	store.AssetRow
	name     string
	stripped bool
	approved string
}

// PlanAssetsInit is the first fill of the assets.json of the project in
// folder, a checkout of a project Spiffa knows that has no file yet in any
// checkout (hasNoAssetsFile): an entry for each whole asset of the project
// that is not a code review, a part or a test asset, named by its slug
// without the first of the prefixes strip gives that it starts with
// (stripPrefixes; none unless asked). Assets of one name and kind become
// one entry (Merges); a stripped name another kind's asset has keeps the
// full slug (Kept). An entry with an approved version is accepted at v1,
// any other wip at v0, and its use is the project's rule's (useFor). The
// fill writes each entry's category: the first of its assets' that has
// one (initAssets).
func (s *Service) PlanAssetsInit(ctx context.Context, folder string, strip []string) (api.AssetsInitPlan, error) {
	plan, _, _, err := s.planInit(ctx, folder, strip)
	return plan, err
}

// stripPrefixes are the prefixes strip gives, trimmed, blank and repeated
// ones dropped; each must be the start of a slug.
func stripPrefixes(strip []string) ([]string, error) {
	out := []string{}
	for _, prefix := range strip {
		prefix = strings.TrimSpace(prefix)
		if prefix == "" || slices.Contains(out, prefix) {
			continue
		}
		if store.CheckSlug(prefix+"x") != nil || strings.Contains(prefix, "/") {
			return nil, invalidf("strip: %q is not the start of a slug", prefix)
		}
		out = append(out, prefix)
	}
	return out, nil
}

// planInit is PlanAssetsInit's plan, with the project and the assets of
// each entry, in the plan's order.
func (s *Service) planInit(ctx context.Context, folder string, strip []string) (api.AssetsInitPlan, store.Project, [][]initAsset, error) {
	strip, err := stripPrefixes(strip)
	if err != nil {
		return api.AssetsInitPlan{}, store.Project{}, nil, err
	}
	c, err := s.checkoutNamed(ctx, folder)
	if err != nil {
		return api.AssetsInitPlan{}, store.Project{}, nil, err
	}
	p, err := s.st.Project(ctx, c.Project)
	if c.Folder == "" || errors.Is(err, store.ErrNotFound) {
		return api.AssetsInitPlan{}, store.Project{}, nil,
			invalidf("%s is not a checkout of a project Spiffa knows: a publish from it, or spiffa project add, makes it known", folder)
	}
	if err != nil {
		return api.AssetsInitPlan{}, store.Project{}, nil, err
	}
	plan := api.AssetsInitPlan{Folder: c.Folder, Project: p.ID, Path: assetsWrite(p, c.Folder).Path, Strip: strip,
		Entries: []api.InitEntry{}, Merges: []api.InitMerge{}, Kept: []api.InitNote{}, Left: []api.InitNote{}}
	rows, err := s.st.ListAssets(ctx, store.AssetFilter{Project: p.ID})
	if err != nil {
		return api.AssetsInitPlan{}, store.Project{}, nil, err
	}
	if err := s.hasNoAssetsFile(ctx, p, c.Folder); err != nil {
		return api.AssetsInitPlan{}, store.Project{}, nil, err
	}
	var assets []initAsset
	for _, r := range rows {
		why := ""
		switch {
		case r.Kind == "code":
			why = "a code review"
		case isGitText(r.Asset):
			why = "a text in git, whose record is its history"
		case strings.Contains(r.Slug, "/"):
			why = "a part, which belongs to its parent's entry"
		case r.DraftsOnly:
			why = "a test asset: it has no version but drafts"
		}
		if why != "" {
			plan.Left = append(plan.Left, api.InitNote{Slug: r.Slug, Why: why})
			continue
		}
		a := initAsset{AssetRow: r, name: r.Slug}
		if a.approved, err = s.approvedVersion(ctx, r.ID); err != nil {
			return api.AssetsInitPlan{}, store.Project{}, nil, err
		}
		for _, prefix := range strip {
			if name, ok := strings.CutPrefix(r.Slug, prefix); ok && store.CheckSlug(name) == nil {
				a.name, a.stripped = name, true
				break
			}
		}
		assets = append(assets, a)
	}
	plan.Kept = keepFullSlugs(assets)
	byName := map[string][]initAsset{}
	for _, a := range assets {
		byName[a.name] = append(byName[a.name], a)
	}
	var groups [][]initAsset
	for _, name := range slices.Sorted(maps.Keys(byName)) {
		group := byName[name]
		slices.SortFunc(group, func(a, b initAsset) int { return cmp.Compare(a.Slug, b.Slug) })
		e := api.InitEntry{Name: name, Kind: group[0].Kind, Use: useFor(p.UseRules, name), Status: "wip"}
		for _, a := range group {
			e.From = append(e.From, a.Slug)
			if a.approved != "" {
				e.Status, e.Version = "accepted", 1
			}
		}
		if len(group) > 1 {
			plan.Merges = append(plan.Merges, api.InitMerge{Name: name, Slugs: e.From})
		}
		plan.Entries = append(plan.Entries, e)
		groups = append(groups, group)
	}
	slices.SortFunc(plan.Left, func(a, b api.InitNote) int { return cmp.Compare(a.Slug, b.Slug) })
	return plan, p, groups, nil
}

// hasNoAssetsFile refuses, as an ErrConflict, the first fill of the
// project p in folder when p has an assets.json already: in folder or in
// any other checkout of p (listCheckouts), even uncommitted. The entry ids
// its assets carry from a fill whose file is gone from every checkout do
// not refuse it: the fill clears them (initAssets).
func (s *Service) hasNoAssetsFile(ctx context.Context, p store.Project, folder string) error {
	trees, _ := s.listCheckouts(ctx, p, nil)
	folders := []string{folder}
	for _, w := range trees {
		if w.Path != folder {
			folders = append(folders, w.Path)
		}
	}
	for _, f := range folders {
		if s.hasAssets(ctx, p, f) {
			return kindError{fmt.Sprintf("%s is in %s already: the first fill is only for a project without one", p.AssetsPath, f), store.ErrConflict}
		}
	}
	return nil
}

// keepFullSlugs gives back its full slug to each stripped asset whose name
// an asset of another kind has, until no name has two kinds, and lists
// them, by slug, each with why.
func keepFullSlugs(assets []initAsset) []api.InitNote {
	kept := []api.InitNote{}
	for changed := true; changed; {
		changed = false
		kinds := map[string][]string{}
		for _, a := range assets {
			if !slices.Contains(kinds[a.name], a.Kind) {
				kinds[a.name] = append(kinds[a.name], a.Kind)
			}
		}
		for i, a := range assets {
			other := slices.IndexFunc(kinds[a.name], func(k string) bool { return k != a.Kind })
			if a.stripped && other >= 0 {
				kept = append(kept, api.InitNote{Slug: a.Slug, Why: fmt.Sprintf("%s is a %s too", a.name, kinds[a.name][other])})
				assets[i].name, assets[i].stripped, changed = a.Slug, false, true
			}
		}
	}
	slices.SortFunc(kept, func(a, b api.InitNote) int { return cmp.Compare(a.Slug, b.Slug) })
	return kept
}

// approvedVersion is the id of the asset's newest version that counts
// whose latest verdict approved it, "" for none.
func (s *Service) approvedVersion(ctx context.Context, assetID string) (string, error) {
	versions, err := s.st.Versions(ctx, assetID) // newest first
	if err != nil {
		return "", err
	}
	verdicts, err := s.st.Verdicts(ctx, assetID) // oldest first
	if err != nil {
		return "", err
	}
	latest := map[string]string{}
	for _, v := range verdicts {
		latest[v.VersionID] = v.Value
	}
	for _, v := range versions {
		if counts(v) && latest[v.ID] == "approved" {
			return v.ID, nil
		}
	}
	return "", nil
}

// InitAssetsFile writes the first fill of the assets.json of the project
// in folder (PlanAssetsInit) at once. Only the owner writes it; an agent
// asks with a request of kind assets.
func (s *Service) InitAssetsFile(ctx context.Context, who Who, folder string, strip []string) (api.AssetsWrite, error) {
	if err := ownerOnly(who, "write the first assets.json"); err != nil {
		return api.AssetsWrite{}, err
	}
	return s.initAssets(ctx, who, folder, strip, nil, nil)
}

// errInitChanged refuses to allow an assets request whose plan is no
// longer the project's.
var errInitChanged = kindError{"the project's assets changed since this request was filed: deny it, and the agent can ask again", store.ErrConflict}

// initAssets plans the first fill in folder, stripping strip, again and
// writes it: a new
// file (assetsfile.WriteNew) of the entries with new UUID v7 ids, in the
// plan's order. Then, in one store write, the project's assets drop the
// entry ids and entry versions an earlier fill left (UnbindProject), each
// entry's assets carry its id,
// an accepted entry's approved versions map to its v1, decide runs (nil
// for none) and the write is told as an assets.written of who's (why
// init); when that write fails, the file goes again. A plan whose entries
// or merges are not filed's (nil for none) is refused (errInitChanged).
func (s *Service) initAssets(ctx context.Context, who Who, folder string, strip []string, filed *api.AssetsInitPlan, decide func(*store.Tx) error) (api.AssetsWrite, error) {
	plan, p, groups, err := s.planInit(ctx, folder, strip)
	if err != nil {
		return api.AssetsWrite{}, err
	}
	if filed != nil && (!reflect.DeepEqual(plan.Entries, filed.Entries) || !reflect.DeepEqual(plan.Merges, filed.Merges)) {
		return api.AssetsWrite{}, errInitChanged
	}
	entries := make([]assetsfile.Entry, len(plan.Entries))
	for i, e := range plan.Entries {
		entries[i] = assetsfile.Entry{ID: uuid.NewV7().String(), Name: e.Name, Kind: e.Kind, Use: e.Use, Status: e.Status, Version: e.Version}
		if a := slices.IndexFunc(groups[i], func(a initAsset) bool { return a.Asset.Category != "" }); a >= 0 {
			entries[i].Category = groups[i][a].Asset.Category
		}
	}
	w := assetsWrite(p, plan.Folder)
	data := assetsfile.New(assetsfile.DefaultReferencePath, entries)
	// the main checkout is never written: its first fill is held for a
	// branch, an entry a pending change
	held := heldFor(p, plan.Folder)
	if !held {
		if err := assetsfile.WriteNew(w.Path, data); err != nil {
			if errors.Is(err, fs.ErrExist) {
				err = fmt.Errorf("%s is in %s already", p.AssetsPath, plan.Folder)
			}
			return notWritten(p, w, err)
		}
		w.Message = fmt.Sprintf("%s written in %s: commit it with your work", p.AssetsPath, plan.Folder)
	}
	err = s.st.Write(ctx, func(tx *store.Tx) error {
		if err := tx.UnbindProject(p.ID); err != nil {
			return err
		}
		if held {
			f, err := assetsfile.Parse(data)
			if err != nil {
				return err
			}
			if _, err := s.holdTx(ctx, tx, p, act{who: who, why: "init"}, diffEntries(nil, f)); err != nil {
				return err
			}
		}
		for i, group := range groups {
			for _, a := range group {
				if err := tx.BindEntry(a.ID, entries[i].ID); err != nil {
					return err
				}
				if a.approved != "" {
					if err := tx.SetEntryVersion(a.approved, 1); err != nil {
						return err
					}
				}
			}
		}
		if decide != nil {
			if err := decide(tx); err != nil {
				return err
			}
		}
		if held {
			w.Files, w.Held = nil, true
			w.Message = fmt.Sprintf("%s first fill held for a branch, since Spiffa never writes the main checkout %s: pick it into your worktree with spiffa assets pick --all, and commit it with your work",
				p.AssetsPath, p.Main)
		}
		_, err := emitWritten(tx, who, "", w, "init")
		return err
	})
	if err != nil {
		if !held {
			os.Remove(w.Path)
		}
		return api.AssetsWrite{}, err
	}
	if err := s.SyncProject(ctx, p.ID); err != nil {
		log.Printf("reading the assets.json of %s after the first fill: %v", p.ID, err)
	}
	return w, nil
}

// askAssets files the assets request r of the first fill in folder,
// stripping strip: its target is the project's, and its input the plan
// (PlanAssetsInit), which carries strip.
func (s *Service) askAssets(ctx context.Context, r store.Request, folder string, strip []string) (api.Request, error) {
	if folder == "" {
		return api.Request{}, invalidf("an assets request gives the folder of the checkout to write")
	}
	plan, err := s.PlanAssetsInit(ctx, folder, strip)
	if err != nil {
		return api.Request{}, err
	}
	r.Target = "assets:" + plan.Project
	if r.Input, err = json.Marshal(plan); err != nil {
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

// allowAssets allows the assets request r: it writes the first fill as
// its plan showed it (initAssets), with the plan's strip, and decides r in
// the same store write.
// A request decided already writes nothing, and DecideRequest refuses it.
func (s *Service) allowAssets(ctx context.Context, who Who, r store.Request) (api.Request, error) {
	if r.Status != "pending" {
		return api.Request{}, s.st.Write(ctx, func(tx *store.Tx) error {
			_, err := tx.DecideRequest(r.ID, "allowed", who.Principal.ID)
			return noRequest(r.ID, err)
		})
	}
	filed, err := assetsPlanOf(r)
	if err != nil {
		return api.Request{}, err
	}
	var allowed store.Request
	_, err = s.initAssets(ctx, who, filed.Folder, filed.Strip, &filed, func(tx *store.Tx) error {
		var err error
		allowed, err = tx.DecideRequest(r.ID, "allowed", who.Principal.ID)
		return noRequest(r.ID, err)
	})
	if err != nil {
		return api.Request{}, decided(err)
	}
	return s.apiRequest(allowed), nil
}

// assetsPlanOf is the plan the assets request r was filed with.
func assetsPlanOf(r store.Request) (api.AssetsInitPlan, error) {
	var plan api.AssetsInitPlan
	if err := json.Unmarshal(r.Input, &plan); err != nil {
		return api.AssetsInitPlan{}, fmt.Errorf("reading assets request %s: %w", r.ID, err)
	}
	return plan, nil
}
