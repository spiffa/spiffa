package service

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	lru "github.com/hashicorp/golang-lru/v2"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/assetsfile"
	"github.com/spiffa/spiffa/internal/git"
	"github.com/spiffa/spiffa/internal/store"
)

const (
	// assetsPoll is how often the watcher reads each checkout's assets.json.
	assetsPoll = 2 * time.Second
	// worktreePoll is how often it lists a project's checkouts again (git
	// worktree list), which also tells it their HEADs.
	worktreePoll = 30 * time.Second
	// headHashesKept is how many hashes of files at a HEAD headHash keeps.
	headHashesKept = 4096
)

// assetsFiles is what the watcher last read of each known project's
// checkouts (WatchAssetsFiles, SyncProject).
type assetsFiles struct {
	// poll is how often the watcher reads the files (assetsPoll).
	poll time.Duration
	// syncing lets one sync run at a time.
	syncing sync.Mutex
	mu      sync.RWMutex
	// projects holds each project's state by its id. A state is never
	// changed once stored: a sync stores a new one.
	projects map[string]*projectState
	// hashes are the SHA-256 of files at a commit (headHash).
	hashes *lru.Cache[headPath, headFile]
}

func newAssetsFiles() assetsFiles {
	hashes, err := lru.New[headPath, headFile](headHashesKept)
	if err != nil {
		panic(err) // lru.New refuses only a size below 1
	}
	return assetsFiles{poll: assetsPoll, projects: map[string]*projectState{}, hashes: hashes}
}

// projectState is a project's checkouts as a sync read them, the main
// folder first.
type projectState struct {
	checkouts []checkoutState
	// trees are the checkouts git listed at listed; with no git, the one
	// folder.
	trees  []git.Worktree
	git    bool
	listed time.Time
	// bindProblems are the main folder's entries that could not be bound,
	// as "<name>: <why>".
	bindProblems []string
}

// checkoutState is one checkout's assets.json as a sync read it: File, or
// Err when it cannot be read; neither when the checkout has no file.
// Uncommitted marks, by id, the entries that differ from those at the
// checkout's HEAD; nil with no git.
type checkoutState struct {
	Folder, Branch, Path string
	File                 *assetsfile.File
	Err                  error
	Uncommitted          map[string]bool
	// head is the checkout's HEAD commit as git last listed it, "" with
	// no git; data the file's bytes, nil when there is no file.
	head string
	data []byte
	// raw is the file on disk as it parses: File but in the main checkout,
	// whose File is its file as Spiffa sees it, with the held changes laid on
	// it (viewMain).
	raw *assetsfile.File
}

// main is the project's main folder's checkout; nil for none.
func (p *projectState) main() *checkoutState {
	if p == nil || len(p.checkouts) == 0 {
		return nil
	}
	return &p.checkouts[0]
}

// projectFiles is the state the last sync stored for the project; nil
// before its first.
func (s *Service) projectFiles(project string) *projectState {
	s.assets.mu.RLock()
	defer s.assets.mu.RUnlock()
	return s.assets.projects[project]
}

// WatchAssetsFiles reads the assets.json of every checkout of every known
// project every assetsPoll, and lists each project's checkouts again every
// worktreePoll, until ctx ends (syncProject).
func (s *Service) WatchAssetsFiles(ctx context.Context) {
	tick := time.NewTicker(s.assets.poll)
	defer tick.Stop()
	failing := map[string]string{} // the error each project failed with last, logged once
	for {
		projects, err := s.st.Projects(ctx)
		if err != nil && ctx.Err() == nil {
			logOnce(failing, "", "listing the projects", err)
		}
		for _, p := range projects {
			logOnce(failing, p.ID, "reading the assets.json of "+p.ID, s.syncProject(ctx, p, false))
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// logOnce logs err under key unless it is the error logged last under it.
func logOnce(last map[string]string, key, what string, err error) {
	if err == nil {
		delete(last, key)
		return
	}
	if last[key] != err.Error() {
		log.Printf("%s: %v", what, err)
	}
	last[key] = err.Error()
}

// SyncProject reads the assets.json of every checkout of the project now,
// listing its checkouts again.
func (s *Service) SyncProject(ctx context.Context, projectID string) error {
	p, err := s.st.Project(ctx, projectID)
	if errors.Is(err, store.ErrNotFound) {
		return notFoundf("no project %s", projectID)
	}
	if err != nil {
		return err
	}
	return s.syncProject(ctx, p, true)
}

// syncProject reads the project's checkouts' assets.json, listing the
// checkouts first when list is true or worktreePoll has passed. It binds
// the main folder's entries to assets when the main file changed or the
// checkouts were listed (bindEntries), and then gives each asset the
// category its main entry names when that differs (setFileCategories). It
// emits an assets.changed for each checkout whose entries, error or
// uncommitted marks changed.
func (s *Service) syncProject(ctx context.Context, p store.Project, list bool) error {
	s.assets.syncing.Lock()
	defer s.assets.syncing.Unlock()
	prev := s.projectFiles(p.ID)
	next := &projectState{}
	if prev != nil {
		next.trees, next.git, next.listed, next.bindProblems = prev.trees, prev.git, prev.listed, prev.bindProblems
	}
	listing := list || prev == nil || time.Since(prev.listed) >= worktreePoll
	if listing {
		next.trees, next.git = s.listCheckouts(ctx, p, next.trees)
		next.listed = time.Now()
	}
	old := map[string]checkoutState{}
	if prev != nil {
		for _, c := range prev.checkouts {
			old[c.Folder] = c
		}
	}
	var changed []string
	for _, w := range next.trees {
		was, seen := old[w.Path]
		c := s.readCheckout(ctx, p, w, next.git, was, seen)
		if len(next.checkouts) == 0 && next.git {
			s.viewMain(ctx, p, &c, next.trees, listing)
		}
		if stateKey(was) != stateKey(c) {
			changed = append(changed, c.Folder)
		}
		next.checkouts = append(next.checkouts, c)
	}
	if prev != nil {
		for _, c := range prev.checkouts { // the checkouts that are gone
			gone := !slices.ContainsFunc(next.checkouts, func(n checkoutState) bool { return n.Folder == c.Folder })
			if gone && stateKey(c) != stateKey(checkoutState{}) {
				changed = append(changed, c.Folder)
			}
		}
	}
	var entries []assetsfile.Entry
	var categories []fileCategory
	switch m := next.main(); {
	case m.File == nil:
		next.bindProblems = nil
	case listing || slices.Contains(changed, m.Folder):
		next.bindProblems = nil
		entries, categories = mainEntries(ctx, s.st, p.ID, m.File)
	}
	if len(entries) > 0 || len(categories) > 0 || len(changed) > 0 {
		err := s.st.Write(ctx, func(tx *store.Tx) error {
			if len(entries) > 0 {
				problems, err := bindEntries(tx, p.ID, entries)
				if err != nil {
					return err
				}
				next.bindProblems = problems
			}
			if err := setFileCategories(tx, categories); err != nil {
				return err
			}
			for _, folder := range changed {
				payload, err := json.Marshal(map[string]string{"project": p.ID, "folder": folder})
				if err != nil {
					return err
				}
				if _, err := tx.Emit(store.Event{Type: "assets.changed", Payload: payload}); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	s.assets.mu.Lock()
	s.assets.projects[p.ID] = next
	s.assets.mu.Unlock()
	return ctx.Err()
}

// listCheckouts is the project's checkouts as git lists them, main first,
// and whether it has git: a project with no git is its one folder, with no
// branch. When git fails to list them, the ones listed before stay, else
// the main folder alone.
func (s *Service) listCheckouts(ctx context.Context, p store.Project, before []git.Worktree) ([]git.Worktree, bool) {
	if p.ID == p.Main { // a project with no git is named by its folder
		return []git.Worktree{{Path: p.Main}}, false
	}
	trees, err := git.Worktrees(ctx, p.Main)
	if err == nil && len(trees) > 0 {
		// main first: for a bare repository git lists its linked worktrees
		// by path, and the main one is the default branch's (mainTree)
		if i := slices.IndexFunc(trees, func(w git.Worktree) bool { return w.Path == p.Main }); i > 0 {
			trees = slices.Concat(trees[i:i+1], trees[:i], trees[i+1:])
		}
		return trees, true
	}
	if len(before) > 0 {
		return before, true
	}
	return []git.Worktree{{Path: p.Main}}, true
}

// readCheckout reads the checkout w's assets.json. A file whose bytes and
// HEAD are as the checkout's state before (was, when seen) had them is not
// parsed again.
func (s *Service) readCheckout(ctx context.Context, p store.Project, w git.Worktree, hasGit bool, was checkoutState, seen bool) checkoutState {
	c := checkoutState{Folder: w.Path, Branch: w.Branch, Path: filepath.Join(w.Path, filepath.FromSlash(p.AssetsPath)), head: w.Head}
	data, err := os.ReadFile(c.Path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		c.Err = err
		return c
	}
	c.data = data
	if seen && was.Err == nil && was.head == c.head && (was.data == nil) == (data == nil) && bytes.Equal(was.data, data) {
		c.File, c.raw, c.Uncommitted = was.raw, was.raw, was.Uncommitted
		return c
	}
	if data == nil {
		return c
	}
	if c.File, c.Err = assetsfile.Parse(data); c.Err != nil {
		c.File = nil
		return c
	}
	c.raw = c.File
	if hasGit {
		c.Uncommitted = uncommitted(ctx, c.Folder, filepath.ToSlash(p.AssetsPath), c.File)
	}
	return c
}

// viewMain makes the main checkout's state c show its file as Spiffa sees
// it: the file on disk with the project's pending changes laid on it, once
// they are settled against it (settlePending, with trees when listed). A
// file that cannot be read stays so, and its pending changes wait.
func (s *Service) viewMain(ctx context.Context, p store.Project, c *checkoutState, trees []git.Worktree, listed bool) {
	if c.Err != nil {
		return
	}
	rows, err := s.settlePending(ctx, p, c.raw, trees, listed)
	if err != nil {
		log.Printf("settling the pending assets.json changes of %s: %v", p.ID, err)
	}
	if len(rows) == 0 {
		return
	}
	if f, err := assetsfile.Parse(overlay(c.data, rows)); err == nil {
		c.File = f
	}
}

// uncommitted marks, by id, f's entries that differ from the same id's
// entry in the file at rel as folder's HEAD has it, or that it lacks; nil
// when git cannot tell.
func uncommitted(ctx context.Context, folder, rel string, f *assetsfile.File) map[string]bool {
	committed := map[string]assetsfile.Entry{}
	there, err := git.HasFile(ctx, folder, "HEAD", rel)
	if err != nil {
		return nil
	}
	if there {
		data, err := catFile(ctx, folder, "HEAD", rel)
		if err != nil {
			return nil
		}
		if head, err := assetsfile.Parse(data); err == nil {
			for _, e := range head.Assets {
				if _, dup := committed[e.ID]; !dup {
					committed[e.ID] = e
				}
			}
		}
	}
	out := map[string]bool{}
	for _, e := range f.Assets {
		if _, dup := out[e.ID]; dup {
			continue
		}
		c, ok := committed[e.ID]
		out[e.ID] = !ok || !sameEntry(c, e)
	}
	return out
}

// catFile is the file at rel as the commit rev has it in folder.
func catFile(ctx context.Context, folder, rev, rel string) ([]byte, error) {
	r, wait, err := git.CatFile(ctx, folder, rev, rel)
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(r)
	r.Close()
	if werr := wait(); werr != nil {
		return nil, werr
	}
	return data, err
}

// sameEntry tells whether two entries say the same, as canonical JSON.
func sameEntry(a, b assetsfile.Entry) bool {
	ja, erra := json.Marshal(a)
	jb, errb := json.Marshal(b)
	return erra == nil && errb == nil && bytes.Equal(ja, jb)
}

// stateKey is what a checkout's state tells the page: its entries, its
// error and its uncommitted marks, as one comparable string.
func stateKey(c checkoutState) string {
	key := struct {
		Entries     []assetsfile.Entry `json:"entries"`
		Err         string             `json:"err"`
		Uncommitted map[string]bool    `json:"uncommitted"`
	}{Uncommitted: c.Uncommitted}
	if c.File != nil {
		key.Entries = c.File.Assets
	}
	if c.Err != nil {
		key.Err = c.Err.Error()
	}
	data, _ := json.Marshal(key) // entries, strings and bools always marshal
	return string(data)
}

// bindable tells whether an entry of the main folder's file can be bound
// to an asset: not a part (a name with "/"), which belongs to its
// parent's entry, nor one the file's problems reject: a kind outside
// assetsfile.Kinds (so never code) or an id that is not a UUID.
func bindable(e assetsfile.Entry) bool {
	return !strings.Contains(e.Name, "/") && slices.Contains(assetsfile.Kinds, e.Kind) && assetsfile.IsID(e.ID)
}

// bindEntries binds each entry to the unbound asset of the project with
// its name as slug and its kind, else to a new asset made from it, with no
// versions and made by no one; the asset takes the category the entry
// names, unless the rule refuses it. An entry whose name is another
// asset's slug, or that cannot be an asset, is a problem, "<name>: <why>".
// Code reviews and texts in git are never bound.
func bindEntries(tx *store.Tx, project string, entries []assetsfile.Entry) ([]string, error) {
	var problems []string
	for _, e := range entries {
		a, err := tx.AssetBySlug(project, e.Name)
		switch {
		case err == nil:
			if a.Project != project || a.Kind != e.Kind || a.Kind == "code" || isGitText(a) || a.EntryID != "" {
				problems = append(problems, e.Name+": the slug is another asset's")
				continue
			}
			if err := tx.BindEntry(a.ID, e.ID); err != nil {
				return nil, err
			}
			if c := fileCategoryOf(e); c != "" {
				if err := setFileCategories(tx, []fileCategory{{a.ID, c}}); err != nil {
					return nil, err
				}
			}
		case errors.Is(err, store.ErrNotFound):
			a, err := tx.CreateAsset(store.Asset{Slug: e.Name, Kind: e.Kind, Name: e.Name, Project: project, Category: fileCategoryOf(e)})
			if errors.Is(err, store.ErrInvalid) {
				problems = append(problems, e.Name+": "+err.Error())
				continue
			}
			if err != nil {
				return nil, err
			}
			if err := tx.BindEntry(a.ID, e.ID); err != nil {
				return nil, err
			}
		default:
			return nil, err
		}
	}
	return problems, nil
}

// fileCategoryOf is the category the entry e names, "" for none and for
// one the rule refuses.
func fileCategoryOf(e assetsfile.Entry) string {
	if assetsfile.CheckCategory(e.Category) != nil {
		return ""
	}
	return e.Category
}

// entryOf is what the project's main folder's assets.json says of the
// asset row r: the name of its entry, or that it is not in the file
// (api.AssetSummary).
func (s *Service) entryOf(r store.AssetRow) (name string, notInFile bool) {
	m := s.projectFiles(r.Project).main()
	if m == nil || m.File == nil {
		return "", false
	}
	e, found := m.File.ByID(r.EntryID)
	if found && r.EntryID != "" {
		return e.Name, false
	}
	whole := !strings.Contains(r.Slug, "/") && r.Kind != "code" && !isGitText(r.Asset)
	return "", whole && r.Archived == "" && !r.DraftsOnly
}

// addEntry adds to d what the project's checkouts' assets.json say of the
// asset: its main folder's entry, what other checkouts hold that differs
// or that their file cannot be read,
// the files of an accepted entry that are not the accepted version's
// (fileWarnings), and the main file's problem. Code reviews have none.
func (s *Service) addEntry(ctx context.Context, d *api.AssetDetail, asset store.Asset, versions []store.Version) {
	ps := s.projectFiles(asset.Project)
	m := ps.main()
	if m == nil || asset.Kind == "code" {
		return
	}
	d.FileProblem = fileProblem(m, ps.bindProblems)
	if asset.EntryID == "" {
		return
	}
	d.Pending = s.pendingOf(ctx, asset)
	var mainEntry *assetsfile.Entry
	if m.File != nil {
		if e, ok := m.File.ByID(asset.EntryID); ok {
			mainEntry = &e
			d.Entry = apiEntry(e, *m)
		}
	}
	for _, c := range ps.checkouts[1:] {
		if c.Err != nil {
			d.Elsewhere = append(d.Elsewhere, api.EntryCopy{Folder: c.Folder, Branch: c.Branch, Error: fmt.Sprintf("assets.json cannot be read: %v", c.Err)})
			continue
		}
		if c.File == nil {
			continue
		}
		if e, ok := c.File.ByID(asset.EntryID); ok && (mainEntry == nil || !sameEntry(e, *mainEntry)) {
			d.Elsewhere = append(d.Elsewhere, api.EntryCopy{Folder: c.Folder, Branch: c.Branch, Status: e.Status, Version: e.Version,
				Uncommitted: c.Uncommitted[e.ID]})
		}
	}
	d.FileWarnings = s.fileWarnings(ctx, ps, asset.EntryID, versions)
}

// fileProblem is what is wrong with the main folder's file m: that it
// cannot be read, else its problems and the entries that could not be
// bound, joined with "; ".
func fileProblem(m *checkoutState, bindProblems []string) string {
	if m.Err != nil {
		return fmt.Sprintf("assets.json in %s cannot be read: %v", m.Folder, m.Err)
	}
	if m.File == nil {
		return ""
	}
	return strings.Join(append(m.File.Problems(), bindProblems...), "; ")
}

// apiEntry is the entry e of the checkout c as the API answers it.
func apiEntry(e assetsfile.Entry, c checkoutState) *api.AssetEntry {
	out := &api.AssetEntry{ID: e.ID, Name: e.Name, Kind: e.Kind, Use: e.Use, Status: e.Status, Version: e.Version,
		Files: append([]string{}, e.Files...), Decisions: make([]api.Decision, len(e.Decisions)), Category: e.Category,
		Folder: c.Folder, Branch: c.Branch, Uncommitted: c.Uncommitted[e.ID]}
	for i, d := range e.Decisions {
		out.Decisions[i] = apiDecision(d)
	}
	return out
}

// apiDecision is a decision of an entry as the API answers it.
func apiDecision(d assetsfile.Decision) api.Decision {
	return api.Decision{ID: d.ID, Text: d.Text, From: append([]string{}, d.From...), Refs: append([]string{}, d.Refs...),
		By: api.DecisionBy{Asked: d.By.Asked, Agent: d.By.Agent}, At: d.At, Updated: d.Updated}
}

// fileWarnings are, for each checkout with git whose entry entryID is
// accepted at version N, the paths in its files whose bytes at the
// checkout's HEAD are not the matching file's (matchFile) of the asset's
// version that the entry maps to N, or that HEAD lacks: "<path> is not
// v<N>'s <role>".
func (s *Service) fileWarnings(ctx context.Context, ps *projectState, entryID string, versions []store.Version) []string {
	var out []string
	files := map[int][]store.File{} // the files of each entry version, read once
	for _, c := range ps.checkouts {
		if c.File == nil || c.head == "" {
			continue
		}
		e, ok := c.File.ByID(entryID)
		if !ok || e.Status != "accepted" {
			continue
		}
		i := slices.IndexFunc(versions, func(v store.Version) bool { return v.EntryVersion == e.Version && e.Version > 0 })
		if i < 0 {
			continue
		}
		list, read := files[e.Version]
		if !read {
			var err error
			if list, err = s.st.Files(ctx, versions[i].ID); err != nil {
				log.Printf("reading the files of %s: %v", versions[i].ID, err)
				continue
			}
			files[e.Version] = list
		}
		for _, p := range e.Files {
			f, ok := matchFile(p, list)
			if !ok {
				continue
			}
			got, err := s.headHash(ctx, c.Folder, c.head, p)
			if err != nil {
				log.Printf("hashing %s at %s in %s: %v", p, c.head, c.Folder, err)
				continue
			}
			if w := fmt.Sprintf("%s is not v%d's %s", p, e.Version, f.Role); (!got.found || got.hash != f.Hash) && !slices.Contains(out, w) {
				out = append(out, w)
			}
		}
	}
	return out
}

// matchFile is the file of a version a path of an entry's files names:
// the one with the same base name, else the only one with the same
// extension. A file without bytes matches nothing.
func matchFile(p string, list []store.File) (store.File, bool) {
	list = slices.DeleteFunc(slices.Clone(list), func(f store.File) bool { return f.Hash == "" })
	base := path.Base(p)
	if i := slices.IndexFunc(list, func(f store.File) bool { return path.Base(filepath.ToSlash(f.Name)) == base }); i >= 0 {
		return list[i], true
	}
	ext := path.Ext(p)
	var same []store.File
	for _, f := range list {
		if ext != "" && path.Ext(f.Name) == ext {
			same = append(same, f)
		}
	}
	if len(same) == 1 {
		return same[0], true
	}
	return store.File{}, false
}

// headPath is a file at a commit; headFile its SHA-256 in hex, or that the
// commit has no file there.
type (
	headPath struct{ head, path string }
	headFile struct {
		hash  string
		found bool
	}
)

// headHash is the SHA-256 of the file at rel in the commit head of folder,
// kept by commit and path.
func (s *Service) headHash(ctx context.Context, folder, head, rel string) (headFile, error) {
	key := headPath{head, rel}
	if f, ok := s.assets.hashes.Get(key); ok {
		return f, nil
	}
	there, err := git.HasFile(ctx, folder, head, rel)
	if err != nil {
		return headFile{}, err
	}
	var f headFile
	if there {
		r, wait, err := git.CatFile(ctx, folder, head, rel)
		if err != nil {
			return headFile{}, err
		}
		h := sha256.New()
		_, err = io.Copy(h, r) // streamed: a model may be big
		r.Close()
		if werr := wait(); werr != nil {
			return headFile{}, werr
		}
		if err != nil {
			return headFile{}, err
		}
		f = headFile{hash: hex.EncodeToString(h.Sum(nil)), found: true}
	}
	s.assets.hashes.Add(key, f)
	return f, nil
}

// EntryCopyWords is what another checkout holds of an asset, in words:
// "on <branch>: <status> v<N>, not merged", and ", not committed yet" when
// it is not; a file that cannot be read, "on <branch>: <its Error>". A
// detached checkout is named by its folder.
func EntryCopyWords(c api.EntryCopy) string {
	if c.Error != "" {
		return fmt.Sprintf("on %s: %s", cmp.Or(c.Branch, c.Folder), c.Error)
	}
	words := fmt.Sprintf("on %s: %s v%d, not merged", cmp.Or(c.Branch, c.Folder), c.Status, c.Version)
	if c.Uncommitted {
		words += ", not committed yet"
	}
	return words
}
