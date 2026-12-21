package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"uuid"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/assetsfile"
	"github.com/spiffa/spiffa/internal/git"
	"github.com/spiffa/spiffa/internal/store"
)

// writable tells whether Spiffa writes the asset's entry: a whole asset (no
// part), neither a code review nor a text in git, whose record is its
// history, of a project.
func writable(a store.Asset) bool {
	return !strings.Contains(a.Slug, "/") && a.Kind != "code" && !isGitText(a) && a.Project != ""
}

// writeTarget is the checkout whose assets.json an act on version v
// writes: the folder v was published from, while it is there and on v's
// branch; else the first checkout on that branch; else the project's main
// folder, which is also where an act with no version or no branch writes.
func (s *Service) writeTarget(ctx context.Context, p store.Project, v *store.Version) (string, error) {
	if v == nil || v.Branch == "" {
		return p.Main, nil
	}
	if info, err := os.Stat(v.Folder); err == nil && info.IsDir() {
		if branch, err := git.CurrentBranch(ctx, v.Folder); err == nil && branch == v.Branch {
			return v.Folder, nil
		}
	}
	trees, err := git.Worktrees(ctx, p.Main)
	if err != nil {
		return "", err
	}
	for _, w := range trees {
		if w.Branch == v.Branch {
			return w.Path, nil
		}
	}
	return p.Main, nil
}

// isCheckout tells whether folder is one of the project's checkouts now:
// a worktree git lists, or, with no git, the project's one folder.
func isCheckout(ctx context.Context, p store.Project, folder string) (bool, error) {
	if p.ID == p.Main {
		return folder == p.Main, nil
	}
	trees, err := git.Worktrees(ctx, p.Main)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(trees, func(w git.Worktree) bool { return w.Path == folder }), nil
}

// assetsWrite is a write of the project's assets.json in folder, before
// it is made.
func assetsWrite(p store.Project, folder string) api.AssetsWrite {
	return api.AssetsWrite{Folder: folder, Path: filepath.Join(folder, filepath.FromSlash(p.AssetsPath)), Files: []string{p.AssetsPath}}
}

// notWritten is w failed for why: its Error and Message say so, and the
// error is a conflict with the same words.
func notWritten(p store.Project, w api.AssetsWrite, why error) (api.AssetsWrite, error) {
	w.Files = nil
	w.Error = fmt.Sprintf("%s not updated: %v", p.AssetsPath, why)
	w.Message = w.Error
	return w, kindError{w.Error, store.ErrConflict}
}

// readAssets is the project's assets.json in folder, its bytes and as it
// parses; a missing file is an error that says so, and is fs.ErrNotExist.
// The main checkout's is its file as Spiffa sees it, with the held changes
// laid on it (mainFile).
func (s *Service) readAssets(ctx context.Context, p store.Project, folder string) ([]byte, *assetsfile.File, error) {
	if heldFor(p, folder) {
		return s.mainFile(ctx, p)
	}
	data, err := os.ReadFile(filepath.Join(folder, filepath.FromSlash(p.AssetsPath)))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, noAssets(fmt.Sprintf("%s has no %s", folder, p.AssetsPath))
	}
	if err != nil {
		return nil, nil, err
	}
	f, err := assetsfile.Parse(data)
	return data, f, err
}

// noAssets is the error of a missing assets.json, which says where; it is
// fs.ErrNotExist.
type noAssets string

func (e noAssets) Error() string { return string(e) }
func (noAssets) Unwrap() error   { return fs.ErrNotExist }

// lockAssetsFile locks the project's assets.json in folder within Spiffa,
// and returns its unlock: whoever reads the file to edit it holds the lock
// from that read to its rename (editLocked), so that no two of Spiffa's own
// acts lose each other's edit.
func (s *Service) lockAssetsFile(p store.Project, folder string) (unlock func()) {
	m, _ := s.fileLocks.LoadOrStore(assetsWrite(p, folder).Path, new(sync.Mutex))
	mu := m.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// editFile makes the edits in the project's assets.json in folder under
// its lock (lockAssetsFile, editLocked).
func (s *Service) editFile(ctx context.Context, p store.Project, folder string, a act, edits ...assetsfile.Edit) (api.AssetsWrite, error) {
	defer s.lockAssetsFile(p, folder)()
	return s.editLocked(ctx, p, folder, a, edits...)
}

// editLocked makes the edits of the act a in the project's assets.json in
// folder, which must be one of its checkouts, as the file is on disk then
// (assetsfile.Write), and reads the project's files again (SyncProject).
// The main checkout's is never written: the change is held for a branch
// (hold). The caller holds the file's lock (lockAssetsFile). A failed
// write is a conflict, and the write's Error says why.
func (s *Service) editLocked(ctx context.Context, p store.Project, folder string, a act, edits ...assetsfile.Edit) (api.AssetsWrite, error) {
	if heldFor(p, folder) {
		return s.hold(ctx, p, a, edits...)
	}
	w := assetsWrite(p, folder)
	ok, err := isCheckout(ctx, p, folder)
	if err == nil && !ok {
		err = fmt.Errorf("%s is not a checkout of the project", folder)
	}
	if err == nil {
		_, err = assetsfile.Write(w.Path, func(current []byte) ([]byte, error) { return assetsfile.Apply(current, edits...) })
	}
	if errors.Is(err, fs.ErrNotExist) {
		err = fmt.Errorf("%s has no %s", folder, p.AssetsPath)
	}
	if err != nil {
		return notWritten(p, w, err)
	}
	w.Message = fmt.Sprintf("%s updated in %s: commit it with your work", p.AssetsPath, folder)
	if err := s.SyncProject(ctx, p.ID); err != nil {
		log.Printf("reading the assets.json of %s after a write: %v", p.ID, err)
	}
	return w, nil
}

// accept writes the approval of version v of the asset to its project's
// assets.json (writeTarget): the asset's entry becomes accepted at its
// version plus one, or, with no entry there, one is added, accepted at 1.
// Then it runs commit with the write and what to record with the
// approval's event: the entry the asset now carries and the entry version
// v maps to. The entry it adds or writes takes the asset's category, when
// it has one. A checkout with no assets.json while another has one gives
// way to that one (checkoutWithAssets): the write's Target names the
// checkout it was for, and its Message both. It holds the file's lock
// (lockAssetsFile) from its read of v's entry version to commit's end, so
// that approves at once raise it once. Nothing is written, and the write
// is nil, for an asset Spiffa does not write (writable) and a version
// already mapped to its accepted entry's version; with no assets.json in
// any checkout, the write's Message says so. A failed write has its Error
// and records nothing.
func (s *Service) accept(ctx context.Context, who Who, asset store.Asset, v store.Version, commit func(w *api.AssetsWrite, record func(tx *store.Tx) error) error) error {
	if !writable(asset) {
		return commit(nil, nil)
	}
	p, err := s.st.Project(ctx, asset.Project)
	if errors.Is(err, store.ErrNotFound) {
		return commit(nil, nil)
	}
	failed := func(folder string, err error) error {
		w, _ := notWritten(p, assetsWrite(p, folder), err)
		return commit(&w, nil)
	}
	if err != nil {
		return failed(p.Main, err)
	}
	folder, err := s.writeTarget(ctx, p, &v)
	if err != nil {
		return failed(p.Main, err)
	}
	target := ""
	if !s.hasAssets(ctx, p, folder) {
		other := s.checkoutWithAssets(ctx, p)
		if other == "" {
			w := assetsWrite(p, folder)
			w.Files, w.Message = nil, fmt.Sprintf("no checkout of the project has %s: nothing written", p.AssetsPath)
			return commit(&w, nil)
		}
		target, folder = folder, other
	}
	defer s.lockAssetsFile(p, folder)()
	if v, err = s.st.VersionByID(ctx, v.ID); err != nil {
		return failed(folder, err)
	}
	_, f, err := s.readAssets(ctx, p, folder)
	if err != nil {
		return failed(folder, err)
	}
	var edit assetsfile.Edit
	n, id, bind := 1, asset.EntryID, false
	if e, ok := f.ByID(asset.EntryID); asset.EntryID != "" && ok {
		if e.Status == "accepted" && v.EntryVersion > 0 && v.EntryVersion == e.Version {
			return commit(nil, nil)
		}
		n = e.Version + 1
		members := []assetsfile.Member{{Name: "status", Value: "accepted"}, {Name: "version", Value: n}}
		if asset.Category != "" {
			members = append(members, assetsfile.Member{Name: "category", Value: asset.Category})
		}
		edit = assetsfile.SetMembers{ID: e.ID, Members: members}
	} else {
		if id == "" {
			id, bind = uuid.NewV7().String(), true
		}
		edit = assetsfile.AddEntry{Entry: assetsfile.Entry{ID: id, Name: s.newEntryName(ctx, p, folder, asset), Kind: asset.Kind,
			Use: useFor(p.UseRules, asset.Slug), Status: "accepted", Version: n, Category: asset.Category}}
	}
	w, err := s.editLocked(ctx, p, folder, act{who: who, why: "approval"}, edit)
	if err != nil {
		return commit(&w, nil)
	}
	if target != "" {
		w.Target = target
	}
	if target != "" && !w.Held {
		w.Message = fmt.Sprintf("%s updated in %s, since %s has none: commit it with your work", p.AssetsPath, folder, target)
	}
	return commit(&w, func(tx *store.Tx) error {
		if bind {
			if err := tx.BindEntry(asset.ID, id); err != nil {
				return err
			}
		}
		return tx.SetEntryVersion(v.ID, n)
	})
}

// newEntryName is the name of the entry Spiffa adds for the asset to the
// file in folder: the name the main folder's file gives the id the asset
// carries, when folder is another checkout and that file has it, so that
// a merge brings no second name for one id; else the asset's slug.
func (s *Service) newEntryName(ctx context.Context, p store.Project, folder string, asset store.Asset) string {
	if asset.EntryID == "" || folder == p.Main {
		return asset.Slug
	}
	if _, f, err := s.readAssets(ctx, p, p.Main); err == nil {
		if e, ok := f.ByID(asset.EntryID); ok {
			return e.Name
		}
	}
	return asset.Slug
}

// checkoutWithAssets is the project's checkout that has its assets.json:
// the main folder when it has, else the first other that has (in
// listCheckouts' order); "" for none.
func (s *Service) checkoutWithAssets(ctx context.Context, p store.Project) string {
	if s.hasAssets(ctx, p, p.Main) {
		return p.Main
	}
	trees, _ := s.listCheckouts(ctx, p, nil)
	for _, w := range trees {
		if s.hasAssets(ctx, p, w.Path) {
			return w.Path
		}
	}
	return ""
}

// hasAssets tells whether folder has the project's assets.json: the main
// checkout has while it holds changes for a branch, as a held first fill
// is a file Spiffa sees there (mainFile).
func (s *Service) hasAssets(ctx context.Context, p store.Project, folder string) bool {
	if _, err := os.Stat(filepath.Join(folder, filepath.FromSlash(p.AssetsPath))); err == nil {
		return true
	}
	if heldFor(p, folder) {
		rows, err := s.st.PendingEntries(ctx, p.ID)
		return err == nil && len(rows) > 0
	}
	return false
}

// SetEntryUse sets the use of the asset's entry, one of assetsfile.Uses,
// in its project's assets.json (writeTarget of its latest version). Only
// the owner sets it; the write is told as assets.written.
func (s *Service) SetEntryUse(ctx context.Context, who Who, project, slug, use string) (api.AssetsWrite, error) {
	if err := ownerOnly(who, "change an entry's use"); err != nil {
		return api.AssetsWrite{}, err
	}
	if !slices.Contains(assetsfile.Uses, use) {
		return api.AssetsWrite{}, invalidf("use: give game, marketing, store or reference, not %q", use)
	}
	asset, err := s.asset(ctx, project, slug)
	if err != nil {
		return api.AssetsWrite{}, err
	}
	if asset.EntryID == "" || !writable(asset) {
		return api.AssetsWrite{}, invalidf("%s has no entry in assets.json", slug)
	}
	p, folder, err := s.assetTarget(ctx, asset)
	if err != nil {
		return api.AssetsWrite{}, err
	}
	w, err := s.editFile(ctx, p, folder, act{who: who, why: "use"}, assetsfile.SetMembers{ID: asset.EntryID, Members: []assetsfile.Member{{Name: "use", Value: use}}})
	if err != nil {
		return w, err
	}
	return w, s.st.Write(ctx, func(tx *store.Tx) error {
		_, err := emitWritten(tx, who, asset.ID, w, "use")
		return err
	})
}

// assetTarget is the asset's project, and the checkout an act on the
// asset writes: writeTarget of its latest version.
func (s *Service) assetTarget(ctx context.Context, asset store.Asset) (store.Project, string, error) {
	p, err := s.st.Project(ctx, asset.Project)
	if errors.Is(err, store.ErrNotFound) {
		return store.Project{}, "", invalidf("%s is in no project Spiffa knows", asset.Slug)
	}
	if err != nil {
		return store.Project{}, "", err
	}
	versions, err := s.st.Versions(ctx, asset.ID) // newest first
	if err != nil {
		return store.Project{}, "", err
	}
	var latest *store.Version
	if i := slices.IndexFunc(versions, counts); i >= 0 {
		latest = &versions[i]
	} else if len(versions) > 0 {
		latest = &versions[0]
	}
	folder, err := s.writeTarget(ctx, p, latest)
	return p, folder, err
}

// emitWritten records the assets.written event of who's write w on the
// asset, and why it was made: use, reference, unreference, decision or
// init, or category. It gives the event's id.
func emitWritten(tx *store.Tx, who Who, assetID string, w api.AssetsWrite, why string) (int64, error) {
	payload, err := json.Marshal(map[string]any{"assetsFile": w, "why": why})
	if err != nil {
		return 0, err
	}
	return tx.Emit(store.Event{Type: "assets.written", ActorID: who.Principal.ID, AssetID: assetID, Payload: payload})
}
