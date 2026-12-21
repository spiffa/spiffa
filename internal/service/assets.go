package service

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/git"
	"github.com/spiffa/spiffa/internal/links"
	"github.com/spiffa/spiffa/internal/store"
)

// AssetQuery picks the assets ListAssets returns. Empty fields match all.
type AssetQuery struct {
	Kind string
	// Query finds assets by any part of their slug or name, or by the words
	// of their description, their versions' notes or their comments.
	Query   string
	Project string
	// NoProject keeps the assets in no project, such as a page's upload,
	// which the page lists under No project; it names no Project.
	NoProject bool
	// Repo keeps the code reviews opened in this checkout: its root, in
	// any form (checkoutOf).
	Repo string
	// Waiting keeps the assets with something for the owner to do
	// (api.AssetSummary.AwaitingOwner above 0).
	Waiting bool
	// ByActivity lists the asset someone last made, opened or acted on
	// first, such as the code review a checkout's agent opened last.
	ByActivity bool
	// Archived lists the archived assets in place of the others, the one
	// archived last first.
	Archived bool
	// Category keeps the assets in that category and those under it, a
	// part by its root's: environment keeps environment/trees.
	Category string
}

// ListAssets lists the assets that are not archived, or with q.Archived
// those that are, the one archived last first; the one with the newest
// version first, or with q.ByActivity the one someone acted on last.
// q.Project is a folder (projectOf) or a project's handle (ScopeOf), as the
// page names its project.
func (s *Service) ListAssets(ctx context.Context, q AssetQuery) ([]api.AssetSummary, error) {
	if q.NoProject && q.Project != "" {
		return nil, invalidf("noProject: give it or a project, not both")
	}
	var err error
	if filepath.IsAbs(q.Project) {
		q.Project, err = s.projectNamed(ctx, q.Project)
	} else {
		var sc Scope
		sc, err = s.ScopeOf(ctx, q.Project)
		q.Project, q.NoProject = sc.ID, q.NoProject || sc.None // - lists the assets in no project
	}
	if err != nil {
		return nil, err
	}
	if q.Repo != "" {
		if err := s.mayOpen(ctx, q.Repo); err != nil {
			return nil, err
		}
		repo, err := checkoutOf(q.Repo)
		if err != nil {
			return nil, err
		}
		q.Repo = repo
	}
	rows, err := s.st.ListAssets(ctx, store.AssetFilter{Kind: q.Kind, Query: q.Query, Project: q.Project, NoProject: q.NoProject, Repo: q.Repo,
		Waiting: q.Waiting, ByActivity: q.ByActivity, Archived: q.Archived, Category: q.Category})
	if err != nil {
		return nil, err
	}
	out := make([]api.AssetSummary, len(rows))
	for i, r := range rows {
		out[i] = s.summaryOf(ctx, r)
	}
	return out, nil
}

// checkoutOf is a checkout's root folder as OpenCode records it, which
// git gives with its symlinks resolved, from any form of it (folderOf).
func checkoutOf(dir string) (string, error) {
	return folderOf("repo", "the checkout's absolute folder", dir)
}

// projectOf is a project as assets record it, the git directory a
// checkout's worktrees share, from any folder of the checkout, or a file in
// it such as a worktree's .git: git reads it (git rev-parse
// --git-common-dir), so a worktree, the checkout's root and a subfolder are
// one project. A folder in no checkout, or one that is gone, stays as it is
// given (folderOf). "" stays "", every project to a filter.
func projectOf(ctx context.Context, dir string) (string, error) {
	if dir == "" {
		return "", nil
	}
	folder, err := folderOf("project", "an absolute folder of the checkout", dir)
	if err != nil {
		return "", err
	}
	in := folder
	if info, err := os.Stat(folder); err == nil && !info.IsDir() {
		in = filepath.Dir(folder)
	}
	common, err := git.CommonDir(ctx, in)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return folder, nil // in no checkout, or gone
	}
	return common, nil
}

// folderOf is an absolute folder, named what, cleaned and with its
// symlinks resolved while it is there: a folder that is gone, as a removed
// worktree is, stays as it was recorded. A relative one is refused with
// what to give (want).
func folderOf(what, want, dir string) (string, error) {
	if !filepath.IsAbs(dir) {
		return "", invalidf("%s %q: give %s", what, dir, want)
	}
	dir = filepath.Clean(dir)
	if resolved, err := links.Resolve(dir); err == nil {
		return resolved, nil
	}
	return dir, nil
}

// AssetInput is an asset as EnsureAsset makes it.
type AssetInput struct {
	Slug        string `json:"slug"`
	Kind        string `json:"kind"`
	Name        string `json:"name"`
	Description string `json:"description"`
	// Project is the git common dir of the checkout whose agents work on
	// the asset.
	Project string          `json:"project"`
	Meta    json.RawMessage `json:"meta"`
}

// EnsureAsset makes an asset unless one with its slug is there, made by
// who, and returns it. One of another kind is a store.ErrConflict.
func (s *Service) EnsureAsset(ctx context.Context, who Who, in AssetInput) (api.AssetSummary, error) {
	project, err := s.projectNamed(ctx, in.Project)
	if err != nil {
		return api.AssetSummary{}, err
	}
	in.Project = project
	var asset store.Asset
	err = s.st.Write(ctx, func(tx *store.Tx) error {
		var err error
		asset, err = ensureAsset(tx, in, who.Principal.ID)
		return err
	})
	if err != nil {
		return api.AssetSummary{}, err
	}
	return s.summary(ctx, asset)
}

// ensureAsset is the asset with in's slug, made from in by principal by
// when it is new: a new asset needs a kind, and its name is the slug unless
// one is given. The caller has read in.Project (projectOf), the project
// whose asset it is ("" for any, when it is there; store.InNoProject for
// the one in no project, and a new one there).
func ensureAsset(tx *store.Tx, in AssetInput, by string) (store.Asset, error) {
	a, err := tx.AssetBySlug(in.Project, in.Slug)
	if err == nil {
		if in.Kind != "" && in.Kind != a.Kind {
			return store.Asset{}, slugTaken(a.Kind)
		}
		return a, nil
	}
	if !errors.Is(err, store.ErrNotFound) {
		return store.Asset{}, err
	}
	if in.Kind == "" {
		return store.Asset{}, invalidf("%s is a new asset: give its kind", in.Slug)
	}
	if err := checkNewSlug(tx, in.Project, in.Slug); err != nil {
		return store.Asset{}, err
	}
	project := in.Project
	if project == store.InNoProject {
		project = ""
	}
	return tx.CreateAsset(store.Asset{Slug: in.Slug, Kind: in.Kind, Name: cmp.Or(in.Name, in.Slug),
		Description: in.Description, Project: project, Meta: in.Meta, CreatedBy: by})
}

// checkNewSlug refuses the slug of a new asset that has a '/' while its
// parent, the slug before its last '/', is no asset: a '/' makes a part of
// an asset of the project there is, and a flat slug with a category groups
// the others.
func checkNewSlug(tx *store.Tx, project, slug string) error {
	if err := store.CheckSlug(slug); err != nil {
		return err
	}
	i := strings.LastIndex(slug, "/")
	if i < 0 {
		return nil
	}
	parent := slug[:i]
	a, err := tx.AssetBySlug(project, parent)
	switch {
	case err == nil && a.Slug == parent:
		return nil
	case err != nil && !errors.Is(err, store.ErrNotFound):
		return err
	}
	return invalidf(`slug %s: "/" makes it a part of %s, which is no asset. Give a flat slug, such as %s, and group it with a category: `+
		`spiffa publish --category %s, or category in publish_version`, slug, parent, strings.ReplaceAll(slug, "/", "-"), parent)
}

// slugTaken refuses an asset of another kind than the asset of kind that has
// the slug.
func slugTaken(kind string) error {
	return kindError{"that slug is taken by " + withArticle(kind) + " asset", store.ErrConflict}
}

// withArticle is word after "a" or "an".
func withArticle(word string) string {
	if strings.ContainsAny(word[:min(1, len(word))], "aeiou") {
		return "an " + word
	}
	return "a " + word
}

// GetAsset is an asset with its versions and links, and what its
// project's checkouts' assets.json say of it (addEntry). Reading a code
// review or a text in git records its new commits as new versions first
// (noteHeadsOnRead); when that fails the read still answers, with what is
// recorded.
func (s *Service) GetAsset(ctx context.Context, project, slug string) (api.AssetDetail, error) {
	asset, err := s.asset(ctx, project, slug)
	if err != nil {
		return api.AssetDetail{}, err
	}
	asset = s.noteHeadsOnRead(ctx, asset)
	sum, err := s.summary(ctx, asset)
	if err != nil {
		return api.AssetDetail{}, err
	}
	versions, err := s.st.Versions(ctx, asset.ID)
	if err != nil {
		return api.AssetDetail{}, err
	}
	verdicts, err := s.st.Verdicts(ctx, asset.ID)
	if err != nil {
		return api.AssetDetail{}, err
	}
	names, err := s.principals(ctx)
	if err != nil {
		return api.AssetDetail{}, err
	}
	links, err := s.st.Links(ctx, asset.ID)
	if err != nil {
		return api.AssetDetail{}, err
	}
	d := api.AssetDetail{AssetSummary: sum, Description: asset.Description, Versions: briefs(versions, verdicts, names),
		Links: make([]api.Link, len(links)), Meta: asset.Meta, SceneStyle: metaSceneStyle(asset.Meta)}
	for i, v := range versions { // d.Versions in the same order
		if counts(v) && d.Versions[i].Status == "approved" {
			d.Approved = &v.Number
			break
		}
	}
	for i, l := range links {
		d.Links[i] = api.Link{ID: l.ID, From: l.FromSlug, FromVersion: l.FromNumber, To: l.ToSlug, ToVersion: l.ToNumber,
			FromHandle: l.FromHandle, ToHandle: l.ToHandle, Type: l.Type, Note: l.Note, Created: l.Created}
	}
	if slug != asset.Slug {
		d.RenamedFrom = slug
	}
	s.addEntry(ctx, &d, asset, versions)
	return d, nil
}

// noteHeadsOnRead records the moved heads of a code asset that is read
// (NoteHeads), or the new commits of a text in git (NoteTextHeads), and
// logs a failure, which the read does not wait on. It returns the asset as
// it is then: a text in git's meta may have changed (meta.gitGone).
func (s *Service) noteHeadsOnRead(ctx context.Context, asset store.Asset) store.Asset {
	switch {
	case asset.Kind == "code":
		if _, err := s.NoteHeads(ctx, asset); err != nil {
			log.Printf("recording the heads of %s: %v", asset.Slug, err)
		}
	case isGitText(asset):
		if _, err := s.NoteTextHeads(ctx, asset); err != nil {
			log.Printf("recording the commits of %s: %v", asset.Slug, err)
		}
		if fresh, err := s.st.AssetByID(ctx, asset.ID); err == nil {
			return fresh
		}
	}
	return asset
}

// counts tells whether a version counts as one of the asset's: neither a
// draft (a test build) nor withdrawn (kept as the evidence of its
// verdicts). Only such a version is the latest or the approved one, and
// only such a newer one supersedes a version or answers its request for
// changes; store.ListAssets and withReviewState say the same in SQL.
func counts(v store.Version) bool {
	return !v.Draft && v.Withdrawn == ""
}

// briefs are an asset's versions, newest first, as lists show them, each
// with its status: its latest verdict's, else superseded when a newer
// version that counts exists, else in_review.
func briefs(versions []store.Version, verdicts []store.Verdict, names map[string]store.Principal) []api.VersionBrief {
	latest := map[string]*store.Verdict{} // by version ID; verdicts come oldest first
	for i := range verdicts {
		latest[verdicts[i].VersionID] = &verdicts[i]
	}
	out := make([]api.VersionBrief, len(versions))
	newer := false // a version that counts came after this one
	for i, v := range versions {
		out[i] = brief(v, store.VersionStatus(latest[v.ID], newer), names)
		newer = newer || counts(v)
	}
	return out
}

// brief is a version as lists show it, with its status.
func brief(v store.Version, status string, names map[string]store.Principal) api.VersionBrief {
	author := names[v.AuthorID]
	return api.VersionBrief{Number: v.Number, Label: v.Label, Note: v.Note, Author: author.Name, AuthorKind: author.Kind,
		Created: v.Created, Status: status, Draft: v.Draft, Withdrawn: v.Withdrawn != "", Source: v.Source, EntryVersion: v.EntryVersion}
}

// SetAssetProfile sets the look the page draws an asset in when its
// address names none: profile is a registered profile's id or "three",
// Spiffa's own; nil takes the choice away, so the page takes the first
// profile that is the default for the asset's slug. Only the owner
// chooses.
func (s *Service) SetAssetProfile(ctx context.Context, who Who, project, slug string, profile *string) error {
	if err := ownerOnly(who, "choose an asset's look"); err != nil {
		return err
	}
	asset, err := s.asset(ctx, project, slug)
	if err != nil {
		return err
	}
	if profile != nil && *profile != "three" {
		_, err := s.st.Profile(ctx, asset.Project, *profile)
		if errors.Is(err, store.ErrNotFound) {
			return invalidf("profile %s: no such profile is registered", *profile)
		}
		if err != nil {
			return err
		}
	}
	return s.st.Write(ctx, func(tx *store.Tx) error { return tx.SetAssetProfile(asset.ID, profile) })
}

// ArchiveInput is why an agent archives an asset, and its session, for the
// request it files when it may not archive the asset itself.
type ArchiveInput struct {
	Reason  string `json:"reason"`
	Session string `json:"session"`
}

// Archive archives an asset: it leaves the asset list, and nothing on it
// awaits an agent any more. A code review's or a text in git's refs under
// refs/spiffa go, so git may collect the commits only its old versions kept;
// opening the review or registering the text again, or bringing it back
// (Unarchive), restores them. The owner
// archives at once, and so does an agent the asset it made while nothing of
// the owner's is on it (OwnerTouched); anyone else files an archive request
// for the owner to allow, with in's reason and session.
func (s *Service) Archive(ctx context.Context, who Who, project, slug string, in ArchiveInput) (api.Archived, error) {
	reason, err := requestReason(in.Reason)
	if err != nil {
		return api.Archived{}, err
	}
	asset, err := s.asset(ctx, project, slug)
	if err != nil {
		return api.Archived{}, err
	}
	defer s.lockAsset(asset.ID)()
	var out api.Archived
	err = s.st.Write(ctx, func(tx *store.Tx) error {
		atOnce := who.IsOwner()
		if !atOnce && asset.CreatedBy == who.Principal.ID {
			touched, err := tx.OwnerTouched(asset.ID)
			if err != nil {
				return err
			}
			atOnce = !touched
		}
		if atOnce {
			out.Archived = true
			return tx.ArchiveAsset(asset.ID, who.Principal.ID)
		}
		r, err := s.file(tx, store.Request{Kind: "archive", Target: "archive:" + asset.ID, AssetID: asset.ID,
			Reason: reason, RequestedBy: who.Principal.ID, Session: cmp.Or(in.Session, defaultSession)})
		out.Request = &r
		return err
	})
	if err != nil {
		return api.Archived{}, err
	}
	if out.Archived && keepsRefs(asset) {
		s.dropRefs(ctx, asset)
	}
	return out, nil
}

// Unarchive brings an archived asset back to the asset list, as it was,
// with an asset.unarchived event; a code review or a text in git gets its
// refs under refs/spiffa again. Only the owner brings an asset back, from any device. An
// asset that is not archived is left as it is.
func (s *Service) Unarchive(ctx context.Context, who Who, project, slug string) error {
	if err := ownerOnly(who, "bring an asset back"); err != nil {
		return err
	}
	asset, err := s.asset(ctx, project, slug)
	if err != nil {
		return err
	}
	if err := s.st.Write(ctx, func(tx *store.Tx) error { return tx.UnarchiveAsset(asset.ID, who.Principal.ID) }); err != nil {
		return err
	}
	if asset.Archived != "" && keepsRefs(asset) {
		return s.restoreRefs(ctx, asset)
	}
	return nil
}

// summary is the asset as the asset list shows it.
func (s *Service) summary(ctx context.Context, asset store.Asset) (api.AssetSummary, error) {
	rows, err := s.st.ListAssets(ctx, store.AssetFilter{Slug: asset.Slug, Project: asset.Project})
	if err != nil {
		return api.AssetSummary{}, err
	}
	for _, r := range rows {
		if r.ID == asset.ID {
			return s.summaryOf(ctx, r), nil
		}
	}
	return api.AssetSummary{}, notFoundf("no asset %s", asset.Slug)
}

// summaryOf is a row of the asset list as the API answers it, with its
// latest version's thumbnail (thumbOf) and what its project's main
// folder's assets.json says of it (entryOf).
func (s *Service) summaryOf(ctx context.Context, r store.AssetRow) api.AssetSummary {
	sum := api.AssetSummary{
		Slug: r.Slug, Kind: r.Kind, Name: r.Name, Project: r.Project, Handle: r.Handle, Status: r.Status,
		Open: r.Open, Awaiting: r.Awaiting, AwaitingOwner: r.AwaitingOwner, Updated: r.Created,
		URL: api.AssetURL(s.cfg.URL(), r.Handle, r.Slug, 0), Archived: r.Archived, EntryID: r.EntryID, Category: r.Category,
	}
	sum.EntryName, sum.NotInFile = s.entryOf(r)
	if r.Kind == "code" {
		// a meta that does not read leaves the checkout unknown
		if meta, err := codeMetaOf(r.Asset); err == nil {
			sum.Repo = meta.Repo
		}
	}
	if v := r.Latest; v != nil {
		sum.Latest = &api.VersionBrief{
			Number: v.Number, Label: v.Label, Note: v.Note, Author: r.LatestAuthor, AuthorKind: r.LatestAuthorKind,
			Created: v.Created, Status: r.Status, Draft: v.Draft, Source: v.Source, EntryVersion: v.EntryVersion,
		}
		sum.Updated = v.Created
		sum.Thumb = s.thumbOf(ctx, r.Slug, r.Kind, *v)
	}
	return sum
}

// LinkInput is a link between two assets, or versions of them (a number
// above 0).
type LinkInput struct {
	From        string `json:"from"`
	FromVersion int    `json:"fromVersion"`
	To          string `json:"to"`
	ToVersion   int    `json:"toVersion"`
	// Type is made_from, implements, plans, part_of, replaces, uses,
	// reference or related.
	Type string `json:"type"`
	Note string `json:"note"`
}

// Link links two assets of the project ref names, or versions of them. The
// same link again is the one there is. Both are assets already, so naming
// a project Spiffa does not know learns none (readScopeOf).
func (s *Service) Link(ctx context.Context, who Who, project string, in LinkInput) (api.Link, error) {
	sc, err := s.readScopeOf(ctx, project)
	if err != nil {
		return api.Link{}, err
	}
	from, fromVersion, fromHandle, err := s.linkEnd(ctx, sc.lookup(), in.From, in.FromVersion)
	if err != nil {
		return api.Link{}, err
	}
	to, toVersion, toHandle, err := s.linkEnd(ctx, sc.lookup(), in.To, in.ToVersion)
	if err != nil {
		return api.Link{}, err
	}
	var l store.Link
	err = s.st.Write(ctx, func(tx *store.Tx) error {
		var err error
		l, err = tx.AddLink(store.Link{FromAsset: from, FromVersion: fromVersion, ToAsset: to, ToVersion: toVersion,
			Type: in.Type, Note: in.Note, CreatedBy: who.Principal.ID})
		return err
	})
	if err != nil {
		return api.Link{}, err
	}
	return api.Link{ID: l.ID, From: in.From, FromVersion: in.FromVersion, To: in.To, ToVersion: in.ToVersion,
		FromHandle: fromHandle, ToHandle: toHandle, Type: l.Type, Note: l.Note, Created: l.Created}, nil
}

// linkEnd is the asset and version IDs of one end of a link, and the
// handle of the asset's project: version n of the asset with that slug in
// the project with that id ("" for any; assetIn), or the asset as a whole
// for 0.
func (s *Service) linkEnd(ctx context.Context, projectID, slug string, n int) (assetID, versionID, handle string, err error) {
	asset, err := s.assetIn(ctx, projectID, slug)
	if err != nil || n == 0 {
		return asset.ID, "", asset.Handle, err
	}
	v, err := s.version(ctx, asset, n)
	return asset.ID, v.ID, asset.Handle, err
}

// Unlink deletes a link.
func (s *Service) Unlink(ctx context.Context, id int64) error {
	return s.st.Write(ctx, func(tx *store.Tx) error { return tx.DeleteLink(id) })
}

// metaSceneStyle is the scene style an asset's meta names (sceneStyle), ""
// for none.
func metaSceneStyle(meta json.RawMessage) string {
	var m struct {
		SceneStyle string `json:"sceneStyle"`
	}
	if json.Unmarshal(meta, &m) != nil {
		return ""
	}
	return m.SceneStyle
}
