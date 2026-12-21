package service

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/git"
	"github.com/spiffa/spiffa/internal/store"
)

// maxNoteLines is how many commit subjects a code version's note keeps.
const maxNoteLines = 20

// maxSlugBase is the longest slug OpenCode makes, so that a suffix such as
// -2 still fits a slug's 120 characters.
const maxSlugBase = 110

// revisionSyntax is what git reads in a revision beyond a commit id or a ref
// name, such as main~2, @{1}, a..b or :/text, which can search the history.
var revisionSyntax = regexp.MustCompile(`[\x00-\x20\x7f~^:?*\[\\]|\.\.|@\{`)

// versionAlias is v<k>, which names the head that version k recorded.
var versionAlias = regexp.MustCompile(`^v([1-9][0-9]*)$`)

// OpenCodeInput is the code review OpenCode opens.
type OpenCodeInput struct {
	// Repo is a folder of the checkout.
	Repo string `json:"repo"`
	// Items are the branches under review, each with its base. An item's
	// Name is its Head when empty.
	Items []store.CodeItem `json:"items"`
	// Title is the asset's name; the item names joined by " → " when empty.
	// Opening a review again with a title renames it; without one, its name
	// stays.
	Title string `json:"title"`
	// Note is the agent's note on the review's newest code: the version
	// opening it records, when a head moved, has it; otherwise the newest
	// version gets it, unless that version has a note already.
	Note string `json:"note"`
}

// OpenCode opens a code review: the code asset of the repository's items,
// made when it is new. Opening the same bases and heads of the same checkout
// again, from any folder in it, gives the same asset, marked active now, so
// the checkout's commands read it by default (AssetQuery.ByActivity); a
// title renames it, with an asset.renamed event by the caller; an archived
// one comes back to the asset list, and the refs that keep its versions'
// heads are written again. Either way the heads are recorded
// (NoteHeads), so a new review gets its v1 and a review opened again its new
// commits. Only a local request opens one, since it names a folder on
// the local machine.
func (s *Service) OpenCode(ctx context.Context, who Who, in OpenCodeInput) (api.AssetSummary, error) {
	if !who.Local {
		return api.AssetSummary{}, forbiddenf("a code review is opened locally only")
	}
	if err := s.mayOpen(ctx, in.Repo); err != nil {
		return api.AssetSummary{}, err
	}
	meta, err := codeMetaFor(ctx, in)
	if err != nil {
		return api.AssetSummary{}, err
	}
	data, err := json.Marshal(meta)
	if err != nil {
		return api.AssetSummary{}, fmt.Errorf("encoding the review: %w", err)
	}
	titled := strings.TrimSpace(in.Title) != ""
	name := in.Title
	if !titled {
		names := make([]string, len(meta.Items))
		for i, item := range meta.Items {
			names[i] = item.Name
		}
		name = strings.Join(names, " → ")
	}
	key := codeKey(meta)
	// the review's project is known as a publish knows it, with a handle
	// for the review's address
	c, err := checkoutAt(ctx, meta.Repo)
	if err != nil {
		return api.AssetSummary{}, err
	}
	if err := s.refuseHome(c); err != nil {
		return api.AssetSummary{}, err
	}
	var asset store.Asset
	var unarchived bool
	err = s.st.Write(ctx, func(tx *store.Tx) error {
		var err error
		asset, err = tx.AssetByCodeKey(meta.GitDir, key)
		if err == nil {
			if asset.Archived != "" {
				unarchived, asset.Archived = true, ""
				if err := tx.UnarchiveAsset(asset.ID, who.Principal.ID); err != nil {
					return err
				}
			}
			if titled {
				if err := tx.RenameAsset(asset.ID, name, who.Principal.ID); err != nil {
					return err
				}
			}
			return tx.TouchAsset(asset.ID)
		}
		if !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if c.Project == meta.GitDir {
			if err := learn(tx, c); err != nil {
				return err
			}
		}
		slug, err := tx.FreeSlug(meta.GitDir, slugFor(meta))
		if err != nil {
			return err
		}
		asset, err = tx.CreateAsset(store.Asset{Slug: slug, Kind: "code", Name: name, Project: meta.GitDir, Meta: data, CodeKey: key,
			CreatedBy: who.Principal.ID})
		return err
	})
	if err != nil {
		return api.AssetSummary{}, err
	}
	if unarchived {
		if err := s.restoreRefs(ctx, asset); err != nil {
			return api.AssetSummary{}, err
		}
	}
	if _, err := s.noteHeads(ctx, asset, in.Note); err != nil {
		return api.AssetSummary{}, err
	}
	return s.summary(ctx, asset)
}

// rangeSeparator splits a range such as main..feat or main...feat.
var rangeSeparator = regexp.MustCompile(`\.\.\.?`)

// CodeItems are the items of the code review of refs in the checkout repo,
// an absolute folder, as Spiffa's open takes them: each ref is a branch under
// review against the one before it, the first against base, or a range
// base..head of its own. Without refs the review is of the checked-out
// branch, or of the commit of a detached HEAD; without a base, of the
// default branch (git.DefaultBase), unless the first ref is a range.
func CodeItems(ctx context.Context, repo string, refs []string, base string) ([]store.CodeItem, error) {
	if !filepath.IsAbs(repo) {
		return nil, invalidf("repo %q: give the checkout's absolute folder", repo)
	}
	if len(refs) == 0 {
		refs = []string{"HEAD"} // pinned to its branch or commit (pin)
	}
	previous := base
	if previous == "" && !strings.Contains(refs[0], "..") {
		var err error
		if previous, err = git.DefaultBase(ctx, repo); err != nil {
			return nil, invalidf("%v", err)
		}
	}
	items := make([]store.CodeItem, len(refs))
	for i, ref := range refs {
		base, head := previous, ref
		if strings.Contains(ref, "..") {
			parts := rangeSeparator.Split(ref, -1)
			base, head = parts[0], parts[1]
		}
		previous = head
		item, err := pinItem(ctx, repo, store.CodeItem{Base: base, Head: head})
		if err != nil {
			return nil, err
		}
		items[i] = item
	}
	return items, nil
}

// pinItem is an item with its base and head pinned (pin), named as its
// head is unless it has a name of its own.
func pinItem(ctx context.Context, repo string, item store.CodeItem) (store.CodeItem, error) {
	base, _, err := pin(ctx, repo, item.Base)
	if err != nil {
		return store.CodeItem{}, err
	}
	head, name, err := pin(ctx, repo, item.Head)
	if err != nil {
		return store.CodeItem{}, err
	}
	if item.Name == "" || item.Name == item.Head {
		item.Name = name
	}
	item.Base, item.Head = base, head
	return item, nil
}

// pin is a ref of a review as Spiffa keeps it, and its name. HEAD and @,
// which git reads in each worktree as that checkout's, become the branch
// checked out in repo now, or on a detached HEAD its commit's full id, named
// by its short id: so a review goes on following what it was opened on
// after its checkout switches branches or its worktree is removed. Any
// other ref stays as it is.
func pin(ctx context.Context, repo string, ref string) (pinned string, name string, err error) {
	if ref != "HEAD" && ref != "@" {
		return ref, ref, nil
	}
	branch, err := git.CurrentBranch(ctx, repo)
	if err != nil {
		return "", "", invalidf("%v", err)
	}
	if branch != "HEAD" {
		return branch, branch, nil
	}
	sha, err := git.Verify(ctx, repo, "HEAD")
	if err != nil {
		return "", "", invalidf("%v", err)
	}
	short, err := git.ShortSHA(ctx, repo, sha)
	if err != nil {
		return "", "", invalidf("%v", err)
	}
	return sha, short, nil
}

// codeMetaFor is the meta of the code review in names, once git has read
// its folder and refs: the checkout's root, its shared git directory, and
// each item with its name.
func codeMetaFor(ctx context.Context, in OpenCodeInput) (store.CodeMeta, error) {
	if in.Repo == "" || len(in.Items) == 0 {
		return store.CodeMeta{}, invalidf("repo and items required")
	}
	repo, err := git.Toplevel(ctx, in.Repo)
	if err != nil {
		return store.CodeMeta{}, invalidf("%v", err)
	}
	gitDir, err := git.CommonDir(ctx, repo)
	if err != nil {
		return store.CodeMeta{}, invalidf("%v", err)
	}
	items := make([]store.CodeItem, len(in.Items))
	for i, item := range in.Items {
		if item.Base == "" || item.Head == "" {
			return store.CodeMeta{}, invalidf("each item needs base and head")
		}
		for _, ref := range []string{item.Base, item.Head} {
			if _, err := git.Verify(ctx, repo, ref); err != nil {
				return store.CodeMeta{}, invalidf("%v", err)
			}
		}
		if items[i], err = pinItem(ctx, repo, item); err != nil {
			return store.CodeMeta{}, err
		}
		shared, err := git.SharesHistory(ctx, repo, items[i].Base, items[i].Head)
		if err != nil {
			return store.CodeMeta{}, err
		}
		if !shared {
			return store.CodeMeta{}, invalidf("%s shares no history with %s", item.Head, item.Base)
		}
	}
	return store.CodeMeta{Repo: repo, GitDir: gitDir, Items: items}, nil
}

// codeKey names a code review by its checkout, bases and heads: the hex
// SHA-256 of repo, base1, head1, base2… joined by NUL characters.
func codeKey(meta store.CodeMeta) string {
	var b strings.Builder
	b.WriteString(meta.Repo)
	for _, item := range meta.Items {
		b.WriteString("\x00" + item.Base + "\x00" + item.Head)
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

// slugFor is a new code review's slug before a suffix: the repository's
// name and the first item's name, such as tools/feat-spiffa. Two parts
// the store refuses together, a repository v and a branch that is a number
// (store.CheckSlug), are joined with '-' instead: v-2.
func slugFor(meta store.CodeMeta) string {
	slug := slugPart(repoName(meta.GitDir)) + "/" + slugPart(meta.Items[0].Name)
	if len(slug) > maxSlugBase {
		slug = strings.TrimSuffix(slug[:maxSlugBase], "/")
	}
	if store.CheckSlug(slug) != nil {
		slug = strings.Replace(slug, "/", "-", 1)
	}
	return slug
}

// repoName is the name of the repository whose git directory gitDir is:
// the folder of its main checkout, which its worktrees share, or the bare
// repository's folder without .git.
func repoName(gitDir string) string {
	if filepath.Base(gitDir) == ".git" {
		return filepath.Base(filepath.Dir(gitDir))
	}
	return strings.TrimSuffix(filepath.Base(gitDir), ".git")
}

// slugPart is name as a part of a slug: lowercase, with '-' for every
// character a part cannot have ('/' included), and starting with a letter or
// digit; "code" when nothing is left.
func slugPart(name string) string {
	part := strings.Map(func(r rune) rune {
		if 'a' <= r && r <= 'z' || '0' <= r && r <= '9' || r == '.' || r == '_' || r == '-' {
			return r
		}
		return '-'
	}, strings.ToLower(name))
	return cmp.Or(strings.TrimLeft(part, "._-"), "code")
}

// codeMetaOf reads a code asset's meta.
func codeMetaOf(asset store.Asset) (store.CodeMeta, error) {
	if asset.Kind != "code" {
		return store.CodeMeta{}, invalidf("%s is not a code review", asset.Slug)
	}
	var meta store.CodeMeta
	if err := json.Unmarshal(asset.Meta, &meta); err != nil {
		return store.CodeMeta{}, fmt.Errorf("reading the review %s: %w", asset.Slug, err)
	}
	return meta, nil
}

// gitDirOf is where git runs for a code review: the checkout while it
// exists, else the shared git directory, so a review outlives the worktree
// it was opened in.
func gitDirOf(meta store.CodeMeta) string {
	if _, err := os.Stat(meta.Repo); err == nil || meta.GitDir == "" {
		return meta.Repo
	}
	return meta.GitDir
}

// refFolder holds the refs that keep an asset's commits: a code review's
// heads, a text in git's commits.
func refFolder(assetID string) string {
	return git.RefPrefix + assetID + "/"
}

// refName is the ref that keeps an item's head in version n:
// refs/spiffa/<asset id>/v<n>, and v<n>-<item number> when a review has
// several items.
func refName(assetID string, n, item, items int) string {
	ref := refFolder(assetID) + "v" + strconv.Itoa(n)
	if items > 1 {
		ref += "-" + strconv.Itoa(item+1)
	}
	return ref
}

// NoteHeads records the heads of a code review as its next version when any
// head moved since the latest version, as Spiffa records heads on a read. The
// version's note is the subjects of the new commits, newest first, at most
// maxNoteLines; for an item whose branch is gone it keeps the last head. A
// ref under refs/spiffa keeps each version's heads from git's garbage
// collection, so its diff still opens after a rebase; every call writes the
// refs that went missing again, while git has their commits. It returns the
// new version, or nil when no head moved or the asset is archived.
//
// GetAsset and NewThread call it on a code asset, so a comment is on the
// head it was written on. It runs git and its own writes, so it must never
// be called inside a store.Write: the write would wait on itself.
func (s *Service) NoteHeads(ctx context.Context, asset store.Asset) (*store.Version, error) {
	return s.noteHeads(ctx, asset, "")
}

// noteHeads is NoteHeads with an agent's note on the review's newest code
// (OpenCodeInput.Note): the new version has it in place of its commits'
// subjects; with no new version, the newest version gets it unless it has a
// note already.
func (s *Service) noteHeads(ctx context.Context, asset store.Asset, given string) (*store.Version, error) {
	meta, err := codeMetaOf(asset)
	if err != nil || asset.Archived != "" {
		return nil, err
	}
	latest, err := s.st.LatestCodeVersion(ctx, asset.ID)
	if err != nil {
		return nil, err
	}
	var prev []store.VersionCommit
	if latest != nil {
		if prev, err = s.st.VersionCommits(ctx, latest.ID); err != nil {
			return nil, err
		}
	}
	dir := gitDirOf(meta)
	var next []store.VersionCommit
	var note string
	if heads := headsNow(ctx, dir, meta.Items); moved(prev, heads) {
		if next, note, err = nextCommits(ctx, dir, meta.Items, prev, heads); err != nil {
			return nil, err
		}
	}

	defer s.lockAsset(asset.ID)()
	if fresh, err := s.st.AssetByID(ctx, asset.ID); err != nil || fresh.Archived != "" {
		return nil, err
	}
	var added *store.Version
	if next != nil {
		if added, err = s.addCodeVersion(ctx, asset.ID, latest, cmp.Or(given, note), next); err != nil {
			return nil, err
		}
	}
	if added == nil && given != "" {
		if err := s.noteNewest(ctx, asset.ID, given); err != nil {
			return nil, err
		}
	}
	s.keepRefs(ctx, asset)
	return added, nil
}

// noteNewest gives a code asset's newest version the note, unless it has
// one.
func (s *Service) noteNewest(ctx context.Context, assetID, note string) error {
	return s.st.Write(ctx, func(tx *store.Tx) error {
		v, err := tx.LatestCodeVersion(assetID)
		if err != nil || v == nil {
			return err
		}
		_, err = tx.NoteVersion(v.ID, note)
		return err
	})
}

// headsNow is each item's head commit in full; empty where its ref no longer
// resolves.
func headsNow(ctx context.Context, dir string, items []store.CodeItem) []string {
	shas := make([]string, len(items))
	var wg sync.WaitGroup
	for i, item := range items {
		wg.Go(func() { shas[i], _ = git.Verify(ctx, dir, item.Head) })
	}
	wg.Wait()
	return shas
}

// moved tells whether an item's head differs from the one prev recorded.
func moved(prev []store.VersionCommit, heads []string) bool {
	for i, sha := range heads {
		if sha != "" && (i >= len(prev) || prev[i].HeadSHA != sha) {
			return true
		}
	}
	return false
}

// nextCommits is what the next version records of each item: its base and
// head now, and the head prev recorded where the head did not move or its
// branch is gone; and the note, the subjects of the commits each moved head
// has that the head before it lacks.
func nextCommits(ctx context.Context, dir string, items []store.CodeItem, prev []store.VersionCommit, heads []string) ([]store.VersionCommit, string, error) {
	seen := store.Now()
	commits := make([]store.VersionCommit, len(items))
	var subjects []string
	for i, item := range items {
		c := store.VersionCommit{Item: i, Name: item.Name, Base: item.Base, Head: item.Head, HeadSHA: heads[i], Seen: seen}
		c.BaseSHA, _ = git.Verify(ctx, dir, item.Base)
		from := c.BaseSHA // a new review's commits are those since the base
		if i < len(prev) {
			last := prev[i]
			c.BaseSHA = cmp.Or(c.BaseSHA, last.BaseSHA)
			if c.HeadSHA == "" || c.HeadSHA == last.HeadSHA {
				// not moved, or the branch is gone: the head as first seen
				c.HeadSHA, c.Seen = last.HeadSHA, last.Seen
				commits[i] = c
				continue
			}
			from = last.HeadSHA
		}
		if c.HeadSHA == "" {
			return nil, "", fmt.Errorf("can't read %s in %s", item.Head, dir)
		}
		commits[i] = c
		if from == "" {
			continue
		}
		news, err := git.Subjects(ctx, dir, from, c.HeadSHA, maxNoteLines)
		if err != nil {
			log.Printf("reading the new commits of %s in %s: %v", item.Head, dir, err)
		}
		subjects = append(subjects, news...)
	}
	return commits, strings.Join(subjects[:min(len(subjects), maxNoteLines)], "\n"), nil
}

// addCodeVersion adds an asset's next version with what it saw of its
// items, unless a version was added since latest was read: then it returns
// nil, since that version recorded the heads.
func (s *Service) addCodeVersion(ctx context.Context, assetID string, latest *store.Version, note string, commits []store.VersionCommit) (*store.Version, error) {
	var added *store.Version
	err := s.st.Write(ctx, func(tx *store.Tx) error {
		now, err := tx.LatestCodeVersion(assetID)
		if err != nil || versionID(now) != versionID(latest) {
			return err
		}
		v, err := tx.AddVersion(store.Version{AssetID: assetID, Note: note})
		if err != nil {
			return err
		}
		for i := range commits {
			commits[i].VersionID = v.ID
		}
		if err := tx.AddVersionCommits(commits); err != nil {
			return err
		}
		if _, err := tx.Emit(store.Event{Type: "version.published", AssetID: assetID, VersionID: v.ID}); err != nil {
			return err
		}
		added = &v
		return nil
	})
	return added, err
}

// versionID is v's ID, empty for none.
func versionID(v *store.Version) string {
	if v == nil {
		return ""
	}
	return v.ID
}

// goneHead is the commit of a version that git collected (Service.gone).
type goneHead struct{ assetID, sha string }

// keepsRefs tells whether an asset keeps its versions' commits under
// refs/spiffa: a code review, and a text in git.
func keepsRefs(asset store.Asset) bool {
	return asset.Kind == "code" || isGitText(asset)
}

// refDir is where git runs for an asset's refs: a code review's checkout,
// or its git directory once that is gone (gitDirOf); a text in git's
// common git directory; "" for an asset that keeps none (keepsRefs).
func refDir(asset store.Asset) (string, error) {
	if meta, ok := gitTextOf(asset); ok {
		return meta.Git.Repo, nil
	}
	if asset.Kind != "code" {
		return "", nil
	}
	meta, err := codeMetaOf(asset)
	if err != nil {
		return "", err
	}
	return gitDirOf(meta), nil
}

// refsOf is where git runs for an asset's refs (refDir), and the refs its
// versions want, each to the commit it keeps: a code review's item heads
// (refName), and a text in git's commits, refs/spiffa/<asset id>/v<n>.
func (s *Service) refsOf(ctx context.Context, asset store.Asset) (dir string, want map[string]string, err error) {
	if dir, err = refDir(asset); err != nil || dir == "" {
		return "", nil, err
	}
	want = map[string]string{}
	if isGitText(asset) {
		commits, err := s.st.TextCommits(ctx, asset.ID)
		if err != nil {
			return "", nil, err
		}
		for n, sha := range commits {
			want[refName(asset.ID, n, 0, 1)] = sha
		}
		return dir, want, nil
	}
	versions, err := s.st.CodeCommits(ctx, asset.ID)
	if err != nil {
		return "", nil, err
	}
	for n, commits := range versions {
		for _, c := range commits {
			want[refName(asset.ID, n, c.Item, len(commits))] = c.HeadSHA
		}
	}
	return dir, want, nil
}

// keepRefs writes the refs that keep the commits of every version of an
// asset (refsOf), where git has the commit and the ref is missing or
// points elsewhere; one for-each-ref lists those there are. A commit git
// says it does not have was collected and is gone for good: it is skipped
// from then on. A failure, a failed lookup of a commit too, is logged, not
// returned: a read still answers, and the next read tries again. The
// caller holds the asset's lock.
func (s *Service) keepRefs(ctx context.Context, asset store.Asset) {
	dir, want, err := s.refsOf(ctx, asset)
	if err != nil || dir == "" {
		if err != nil {
			log.Printf("reading the refs %s wants: %v", asset.Slug, err)
		}
		return
	}
	have, err := git.Refs(ctx, dir, refFolder(asset.ID))
	if err != nil {
		log.Printf("reading the refs of %s in %s: %v", asset.Slug, dir, err)
		return
	}
	for _, ref := range slices.Sorted(maps.Keys(want)) {
		sha := want[ref]
		if have[ref] == sha {
			continue
		}
		head := goneHead{asset.ID, sha}
		if _, gone := s.gone.Load(head); gone {
			continue
		}
		has, err := git.HasCommit(ctx, dir, sha)
		if err != nil {
			if ctx.Err() == nil { // not a request that ran out of time
				log.Printf("looking for %s in %s: %v", sha, dir, err)
			}
			continue
		}
		if !has {
			s.gone.Store(head, true) // collected: nothing to keep
			continue
		}
		if err := git.KeepRef(ctx, dir, ref, sha); err != nil {
			log.Printf("keeping %s at %s in %s: %v", ref, sha, dir, err)
		}
	}
}

// dropRefs deletes the refs that keep an asset's commits (keepsRefs), so
// git may collect the commits only its versions kept. A failure is
// logged. The caller holds the asset's lock.
func (s *Service) dropRefs(ctx context.Context, asset store.Asset) {
	dir, err := refDir(asset)
	if err == nil && dir != "" {
		err = git.DeleteRefs(ctx, dir, refFolder(asset.ID))
	}
	if err != nil {
		log.Printf("deleting the refs of %s: %v", asset.Slug, err)
	}
}

// restoreRefs writes again the refs of every version of an asset that
// came back from the archive, which deleted them, unless it was archived
// again since. A commit git collected meanwhile cannot be kept.
func (s *Service) restoreRefs(ctx context.Context, asset store.Asset) error {
	if _, err := refDir(asset); err != nil {
		return err
	}
	defer s.lockAsset(asset.ID)()
	if fresh, err := s.st.AssetByID(ctx, asset.ID); err != nil || fresh.Archived != "" {
		return err
	}
	s.keepRefs(ctx, asset)
	return nil
}

// CodeVersions lists every version of a code review with what it saw of
// each item, newest first: the heads the review has had, in one read. It
// records no moved heads; GetAsset does.
func (s *Service) CodeVersions(ctx context.Context, project, slug string) ([]api.CodeVersion, error) {
	asset, err := s.asset(ctx, project, slug)
	if err != nil {
		return nil, err
	}
	if _, err := codeMetaOf(asset); err != nil {
		return nil, err
	}
	byNumber, err := s.st.CodeCommits(ctx, asset.ID)
	if err != nil {
		return nil, err
	}
	numbers := slices.Sorted(maps.Keys(byNumber))
	slices.Reverse(numbers)
	out := make([]api.CodeVersion, len(numbers))
	for i, n := range numbers {
		out[i] = api.CodeVersion{Version: n, Commits: make([]api.VersionCommit, len(byNumber[n]))}
		for j, c := range byNumber[n] {
			out[i].Commits[j] = apiCommit(c)
		}
	}
	return out, nil
}

// apiCommit is what a code version saw of an item, as the API answers it.
func apiCommit(c store.VersionCommit) api.VersionCommit {
	return api.VersionCommit{Item: c.Item, Name: c.Name, Base: c.Base, Head: c.Head, BaseSHA: c.BaseSHA, HeadSHA: c.HeadSHA, Seen: c.Seen}
}

// CodeDiff is an item's change in version n of a code review, as Spiffa's
// diff: without from, the change the version's head made since it left the
// base, with the commits it has that the base lacks; with from, a comparison from that commit to the version's head, or
// to to. from and to are commit ids or refs of the repository, without
// revision syntax such as main~2, or v<k>: the head version k recorded for
// the item. A version whose commits git collected is a store.ErrNotFound
// that says so.
func (s *Service) CodeDiff(ctx context.Context, project, slug string, n, item int, from, to string) (api.Comparison, error) {
	asset, err := s.asset(ctx, project, slug)
	if err != nil {
		return api.Comparison{}, err
	}
	meta, err := codeMetaOf(asset)
	if err != nil {
		return api.Comparison{}, err
	}
	c, err := s.itemAt(ctx, asset, n, item)
	if err != nil {
		return api.Comparison{}, err
	}
	dir := gitDirOf(meta)
	// the commits each version recorded, to tell a failure of git from a
	// commit git collected
	recorded := []versionHead{{n, c.HeadSHA}}
	if c.BaseSHA != "" {
		recorded = append(recorded, versionHead{n, c.BaseSHA})
	}
	if from == "" {
		// the diff is taken at the version's head, so the page knows which commit it shows
		sha, err := git.ShortSHA(ctx, dir, c.HeadSHA)
		if err != nil {
			return api.Comparison{}, goneOr(ctx, dir, recorded, err)
		}
		base := cmp.Or(c.BaseSHA, c.Base)
		diff, err := git.Diff(ctx, dir, base, c.HeadSHA)
		if errors.Is(err, git.ErrNoMergeBase) {
			// the head moved to history of its own, as a force-push may
			return api.Comparison{}, kindError{fmt.Sprintf("%s shares no history with %s", c.Head, c.Base), store.ErrConflict}
		}
		if err != nil {
			return api.Comparison{}, goneOr(ctx, dir, recorded, err)
		}
		commits, err := git.Log(ctx, dir, base, c.HeadSHA)
		if err != nil {
			return api.Comparison{}, goneOr(ctx, dir, recorded, err)
		}
		diff, tooBig := capDiff(diff, s.maxPatch, s.maxDiff)
		return api.Comparison{SHA: sha, Diff: diff, Commits: commits, TooBig: tooBig}, nil
	}
	start, err := s.commitOf(ctx, dir, asset, item, from)
	if err != nil {
		return api.Comparison{}, err
	}
	end := versionHead{n, c.HeadSHA}
	if to != "" {
		if end, err = s.commitOf(ctx, dir, asset, item, to); err != nil {
			return api.Comparison{}, err
		}
	}
	compared := []versionHead{start, end}
	sha, err := git.ShortSHA(ctx, dir, end.sha)
	if err != nil {
		return api.Comparison{}, goneOr(ctx, dir, compared, err)
	}
	diff, err := git.Compare(ctx, dir, start.sha, end.sha)
	if err != nil {
		return api.Comparison{}, goneOr(ctx, dir, compared, err)
	}
	text, tooBig := capDiff(diff.Diff, s.maxPatch, s.maxDiff)
	return api.Comparison{SHA: sha, From: start.sha, Diff: text, Commits: diff.Commits, Ancestor: diff.Ancestor, TooBig: tooBig}, nil
}

// versionHead is a commit a comparison names: the full id, and the version
// that recorded it, 0 for one named by its id or a ref.
type versionHead struct {
	version int
	sha     string
}

// goneOr is the store.ErrNotFound for the first of the recorded commits
// that git no longer has, or err when it has them all.
func goneOr(ctx context.Context, dir string, commits []versionHead, err error) error {
	for _, c := range commits {
		if c.version == 0 {
			continue
		}
		if _, verr := git.Verify(ctx, dir, c.sha); verr != nil {
			return notFoundf("the commits of v%d are gone from the repository", c.version)
		}
	}
	return err
}

// itemAt is what version n of a code asset recorded of an item.
func (s *Service) itemAt(ctx context.Context, asset store.Asset, n, item int) (store.VersionCommit, error) {
	v, err := s.version(ctx, asset, n)
	if err != nil {
		return store.VersionCommit{}, err
	}
	commits, err := s.st.VersionCommits(ctx, v.ID)
	if err != nil {
		return store.VersionCommit{}, err
	}
	if item < 0 || item >= len(commits) {
		return store.VersionCommit{}, notFoundf("no such item")
	}
	return commits[item], nil
}

// commitOf is the commit named for a comparison: v<k>, the head version k
// recorded for the item; or a commit id or a ref of the review's
// repository.
func (s *Service) commitOf(ctx context.Context, dir string, asset store.Asset, item int, name string) (versionHead, error) {
	if m := versionAlias.FindStringSubmatch(name); m != nil {
		k, err := strconv.Atoi(m[1])
		if err != nil {
			return versionHead{}, invalidf("no version %s of %s", name, asset.Slug)
		}
		c, err := s.itemAt(ctx, asset, k, item)
		if errors.Is(err, store.ErrNotFound) {
			return versionHead{}, invalidf("no version %s of %s", name, asset.Slug)
		}
		return versionHead{k, c.HeadSHA}, err
	}
	if !revisionSyntax.MatchString(name) {
		if sha, err := git.Verify(ctx, dir, name); err == nil {
			return versionHead{0, sha}, nil
		}
	}
	return versionHead{}, invalidf("no commit %s in this repository", name)
}
