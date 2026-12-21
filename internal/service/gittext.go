package service

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"sync"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/git"
	"github.com/spiffa/spiffa/internal/links"
	"github.com/spiffa/spiffa/internal/store"
)

// maxTextVersions is the most versions one read of a text in git makes:
// the newest commits, when more changed the file since the last read.
const maxTextVersions = 20

// textHeads holds the branch head NoteTextHeads last saw of each text in
// git, by asset ID, so that a read of an unchanged branch costs one git
// call. It is the process's one map, not a Service's: asset ids are random
// UUIDs, so services never share a key.
var textHeads sync.Map

// uncommittedNotice is what registering a text in git says when the
// checkout's file is not the branch's.
const uncommittedNotice = "Uncommitted changes are not in Spiffa until committed"

// GitTextInput is a text in git as Publish registers it: a file of a
// checkout, by its absolute path, followed on a branch, the checkout's
// own when Branch is empty.
type GitTextInput struct {
	Path   string `json:"path"`
	Branch string `json:"branch"`
}

// gitTextMeta is the meta of a text in git: the file it follows, and the
// branch head that no longer has it, while it has not.
type gitTextMeta struct {
	Git     gitTextFile `json:"git"`
	GitGone string      `json:"gitGone,omitempty"`
}

// gitTextFile is the file a text in git follows: its repository's common
// git directory, where git runs, so the text outlives the worktree it was
// registered from; the branch; and the path from the repository's root.
type gitTextFile struct {
	Repo   string `json:"repo"`
	Branch string `json:"branch"`
	Path   string `json:"path"`
}

// gitTextOf is the meta of a text in git, and false for any other asset.
func gitTextOf(asset store.Asset) (gitTextMeta, bool) {
	if asset.Kind != "text" {
		return gitTextMeta{}, false
	}
	var meta gitTextMeta
	if json.Unmarshal(asset.Meta, &meta) != nil || meta.Git.Repo == "" {
		return gitTextMeta{}, false
	}
	return meta, true
}

// isGitText tells whether an asset is a text in git.
func isGitText(asset store.Asset) bool {
	_, ok := gitTextOf(asset)
	return ok
}

// errPublishGitText refuses a publish of files on a text in git.
var errPublishGitText = invalidf("a text in git gets its versions from its commits: register it again with its git path")

// gitTextAt is the file a GitTextInput names, once it is checked: an
// absolute path of a file inside the allowed folders, in a checkout, on a
// branch that has it; and the checkout.
func (s *Service) gitTextAt(ctx context.Context, in GitTextInput, allowed folders) (gitTextFile, checkout, error) {
	if err := allowed.spared(in.Path); err != nil {
		return gitTextFile{}, checkout{}, err
	}
	f, err := s.fs.OpenInRoots(in.Path, allowed.allowed)
	if err != nil {
		return gitTextFile{}, checkout{}, allowed.refusal(err)
	}
	f.Close()
	file, err := links.Resolve(in.Path)
	if err != nil {
		return gitTextFile{}, checkout{}, invalidf("git: %v", err)
	}
	from, err := checkoutAt(ctx, file)
	if err != nil {
		return gitTextFile{}, checkout{}, err
	}
	if from.Folder == "" || from.Project == from.Folder {
		return gitTextFile{}, checkout{}, invalidf("git: %s is in no git checkout", in.Path)
	}
	holder, rel, err := links.Holder(file, from.Folder)
	if err != nil || holder == "" {
		return gitTextFile{}, checkout{}, invalidf("git: %s is not in %s", in.Path, from.Folder)
	}
	at := gitTextFile{Repo: from.Project, Branch: cmp.Or(in.Branch, from.Branch), Path: filepath.ToSlash(rel)}
	if at.Branch == "" {
		return gitTextFile{}, checkout{}, invalidf("git: the checkout is on no branch: give the branch to follow")
	}
	head, err := git.FindCommit(ctx, at.Repo, "refs/heads/"+at.Branch)
	if err != nil || head == "" {
		return gitTextFile{}, checkout{}, invalidf("git: no branch %s in %s", at.Branch, from.Folder)
	}
	blob, err := git.BlobID(ctx, at.Repo, head, at.Path)
	if err != nil {
		return gitTextFile{}, checkout{}, err
	}
	if blob == "" {
		return gitTextFile{}, checkout{}, invalidf("git: %s is not on %s: commit it first", at.Path, at.Branch)
	}
	return at, from, nil
}

// registerGitText makes or finds the text in git that in.Git names, and
// records its commits (NoteTextHeads): a new one's v1 is the newest commit
// of the branch that changed the file. The file and branch of a checkout
// are one asset, found by its code key text:<common dir>:<branch>:<path>,
// and registered as another slug it is a conflict that names it. An
// archived one comes back, with its refs. In's category, when it gives
// one, is set in the same write. The answer is the newest
// version, with a notice when the checkout's file is not the branch's. The
// file must be in the allowed folders of the project the publish is in
// (publishProject).
func (s *Service) registerGitText(ctx context.Context, who Who, project, slug string, in PublishInput) (api.VersionDetail, error) {
	if !who.Local {
		return api.VersionDetail{}, forbiddenf("a text in git is registered locally only")
	}
	if len(in.Files) > 0 || in.Draft || len(in.Answers) > 0 || len(in.Links) > 0 || in.Note != "" || in.Label != "" ||
		given(in.Profile) != nil || given(in.Source) != nil {
		return api.VersionDetail{}, invalidf("a text in git takes its versions, notes and sources from its commits: give git alone, " +
			"with a new asset's name and description")
	}
	if in.Kind != "" && in.Kind != "text" {
		return api.VersionDetail{}, invalidf("a text in git is a text, not %s", withArticle(in.Kind))
	}
	scope, err := s.publishProject(ctx, project, in)
	if err != nil {
		return api.VersionDetail{}, err
	}
	allowed, err := s.foldersOf(ctx, scope)
	if err != nil {
		return api.VersionDetail{}, err
	}
	at, from, err := s.gitTextAt(ctx, *in.Git, allowed)
	if err != nil {
		return api.VersionDetail{}, err
	}
	data, err := json.Marshal(gitTextMeta{Git: at})
	if err != nil {
		return api.VersionDetail{}, err
	}
	key := "text:" + at.Repo + ":" + at.Branch + ":" + at.Path
	var asset store.Asset
	var unarchived bool
	err = s.st.Write(ctx, func(tx *store.Tx) error {
		var err error
		asset, err = tx.AssetByCodeKey(at.Repo, key)
		switch {
		case err == nil && asset.Slug != slug:
			return kindError{fmt.Sprintf("%s on %s is the text %s already", at.Path, at.Branch, asset.Slug), store.ErrConflict}
		case err == nil && asset.Archived != "":
			unarchived, asset.Archived = true, ""
			if err := tx.UnarchiveAsset(asset.ID, who.Principal.ID); err != nil {
				return err
			}
		case errors.Is(err, store.ErrNotFound):
			if err := checkNewSlug(tx, at.Repo, slug); err != nil {
				return err
			}
			asset, err = tx.CreateAsset(store.Asset{Slug: slug, Kind: "text", Name: cmp.Or(in.Name, at.Path), Description: in.Description,
				Project: at.Repo, Meta: data, CodeKey: key, CreatedBy: who.Principal.ID})
			if err != nil {
				return err
			}
		case err != nil:
			return err
		}
		if in.Category != "" {
			if _, err := tx.SetCategory(asset.ID, in.Category, who.Principal.ID); err != nil {
				return err
			}
		}
		return learn(tx, from)
	})
	if err != nil {
		return api.VersionDetail{}, err
	}
	if unarchived {
		if err := s.restoreRefs(ctx, asset); err != nil {
			return api.VersionDetail{}, err
		}
	}
	if _, err := s.NoteTextHeads(ctx, asset); err != nil {
		return api.VersionDetail{}, err
	}
	commits, err := s.st.TextCommits(ctx, asset.ID)
	if err != nil {
		return api.VersionDetail{}, err
	}
	if len(commits) == 0 {
		return api.VersionDetail{}, notFoundf("%s has no version yet", slug)
	}
	d, err := s.versionDetail(ctx, asset, slices.Max(slices.Collect(maps.Keys(commits))))
	if err != nil {
		return api.VersionDetail{}, err
	}
	// only the checkout on the branch has the branch's file to change
	if from.Branch == at.Branch {
		differs, err := git.Differs(ctx, from.Folder, at.Branch, at.Path)
		if err != nil {
			return api.VersionDetail{}, err
		}
		if differs {
			d.Notice = uncommittedNotice
		}
	}
	return d, nil
}

// textCommit is a commit that becomes a version of a text in git: the
// commit, the file's blob there and when it was committed.
type textCommit struct {
	git.Commit
	blob, created string
}

// NoteTextHeads records the commits of a text in git that changed its file
// since its latest version, each as the next version, as Spiffa records them
// on a read (noteHeadsOnRead): the note is the commit's subject, the source
// its branch and commit, the time its commit time, and its one file, role
// text, is read from git at the commit (Text). Its refs under refs/spiffa
// keep each version's commit from git's garbage collection. A branch whose
// head it saw last makes no version, for one git call. A branch head that
// lacks the file, deleted or renamed, makes none either, and the asset's
// meta.gitGone names that head until the file is back; a branch rewritten
// past the latest version's commit, as a rebase does, makes the next
// version at its newest commit that changed the file. It returns the
// newest version it made, or nil.
//
// It runs git and its own writes, so it must never be called inside a
// store.Write: the write would wait on itself.
func (s *Service) NoteTextHeads(ctx context.Context, asset store.Asset) (*store.Version, error) {
	meta, ok := gitTextOf(asset)
	if !ok || asset.Archived != "" {
		return nil, nil
	}
	// a branch that is gone keeps the versions there are
	head, err := git.FindCommit(ctx, meta.Git.Repo, "refs/heads/"+meta.Git.Branch)
	if err != nil || head == "" {
		return nil, err
	}
	if seen, ok := textHeads.Load(asset.ID); ok && seen == head {
		return nil, nil
	}
	defer s.lockAsset(asset.ID)()
	fresh, err := s.st.AssetByID(ctx, asset.ID)
	if err != nil || fresh.Archived != "" {
		return nil, err
	}
	meta, _ = gitTextOf(fresh)
	next, gone, err := s.nextTextCommits(ctx, fresh.ID, meta.Git, head)
	if err != nil {
		return nil, err
	}
	var added *store.Version
	if len(next) > 0 || gone != meta.GitGone {
		meta.GitGone = gone
		if added, err = s.addTextVersions(ctx, fresh.ID, meta, next); err != nil {
			return nil, err
		}
	}
	s.keepRefs(ctx, fresh)
	textHeads.Store(asset.ID, head)
	return added, nil
}

// nextTextCommits are the commits of a text in git's branch, at head, to
// record as its next versions, oldest first, and the head when it lacks
// the file (gone).
func (s *Service) nextTextCommits(ctx context.Context, assetID string, at gitTextFile, head string) (next []textCommit, gone string, err error) {
	blob, err := git.BlobID(ctx, at.Repo, head, at.Path)
	if err != nil || blob == "" {
		return nil, head, err
	}
	commits, err := s.st.TextCommits(ctx, assetID)
	if err != nil {
		return nil, "", err
	}
	since, limit := "", 1 // a new text's v1 is the newest commit
	if len(commits) > 0 {
		latest := commits[slices.Max(slices.Collect(maps.Keys(commits)))]
		kept, err := git.IsAncestor(ctx, at.Repo, latest, head)
		if err != nil {
			// a commit git collected is not in the branch either
			if has, herr := git.HasCommit(ctx, at.Repo, latest); herr != nil || has {
				return nil, "", err
			}
		}
		if kept {
			since, limit = latest, maxTextVersions
		}
	}
	log, err := git.PathLog(ctx, at.Repo, head, at.Path, since, limit)
	if err != nil {
		return nil, "", err
	}
	for _, c := range log {
		blob, err := git.BlobID(ctx, at.Repo, c.SHA, at.Path)
		if err != nil {
			return nil, "", err
		}
		if blob == "" { // the commit deleted or renamed the file
			continue
		}
		when, err := git.CommitTime(ctx, at.Repo, c.SHA)
		if err != nil {
			return nil, "", err
		}
		next = append(next, textCommit{Commit: c, blob: blob, created: when.Format(store.TimeFormat)})
	}
	return next, "", nil
}

// addTextVersions adds a text in git's next versions, one per commit, and
// sets its meta.gitGone, in one write; the meta's other keys stay.
func (s *Service) addTextVersions(ctx context.Context, assetID string, meta gitTextMeta, commits []textCommit) (*store.Version, error) {
	var added *store.Version
	err := s.st.Write(ctx, func(tx *store.Tx) error {
		if err := tx.SetAssetGitGone(assetID, meta.GitGone); err != nil {
			return err
		}
		for _, c := range commits {
			source, err := json.Marshal(map[string]string{"branch": meta.Git.Branch, "commit": c.SHA})
			if err != nil {
				return err
			}
			v, err := tx.AddVersion(store.Version{AssetID: assetID, Note: c.Subject, Source: source, Created: c.created})
			if err != nil {
				return err
			}
			fileMeta, err := json.Marshal(map[string]string{"path": meta.Git.Path, "blob": c.blob})
			if err != nil {
				return err
			}
			if _, err := tx.AddGitFile(store.File{VersionID: v.ID, Role: "text", Name: path.Base(meta.Git.Path), Meta: fileMeta}, c.SHA); err != nil {
				return err
			}
			if _, err := tx.Emit(store.Event{Type: "version.published", AssetID: assetID, VersionID: v.ID}); err != nil {
				return err
			}
			added = &v
		}
		return nil
	})
	return added, err
}
