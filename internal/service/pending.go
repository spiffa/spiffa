package service

import (
	"bytes"
	"cmp"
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

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/assetsfile"
	"github.com/spiffa/spiffa/internal/git"
	"github.com/spiffa/spiffa/internal/store"
)

// Spiffa never writes assets.json in a project's main checkout. A write
// that would go there is held as a pending change, one per entry, in the
// database; an agent picks it into its own worktree (PickPending), and it
// is done once main's file has it (settlePending). Main's file as Spiffa
// sees it is the file on disk with every held and picked change laid on it
// (mainView).

// pendingFields are the members of an entry a pending change sets, in the
// order its words name them.
var pendingFields = []string{"name", "kind", "use", "status", "version", "category", "files", "decisions"}

// act is an owner's or an agent's act that writes assets.json: who, why
// (approval, category, use, decision, reference, unreference, init or
// adopt), and the reference pictures a held write keeps, by entry id.
type act struct {
	who      Who
	why      string
	pictures map[string]pendingPicture
}

// pendingPicture is a reference picture a pending change writes beside its
// entry: its path in the checkout and its blob.
type pendingPicture struct {
	Path string `json:"path"`
	Hash string `json:"hash"`
}

// heldFor tells whether a write of the project's assets.json in folder is
// held: folder is the main checkout of a project with git. A project with
// no git is its one folder, with no branch to pick into; it is written.
func heldFor(p store.Project, folder string) bool {
	return p.ID != p.Main && folder == p.Main
}

// memberOf is the value of the member field of e as the file has it.
func memberOf(e assetsfile.Entry, field string) any {
	switch field {
	case "name":
		return e.Name
	case "kind":
		return e.Kind
	case "use":
		return e.Use
	case "status":
		return e.Status
	case "version":
		return e.Version
	case "category":
		return e.Category
	case "files":
		return append([]string{}, e.Files...)
	case "decisions":
		return append([]assetsfile.Decision{}, e.Decisions...)
	}
	return nil
}

// memberText is the value of field of e as canonical JSON, for comparing.
func memberText(e assetsfile.Entry, field string) string {
	data, _ := json.Marshal(memberOf(e, field)) // strings, ints and lists always marshal
	return string(data)
}

// entryChange is how a write changed one entry: set the fields of entry,
// the entry as it is after (added, when it was not there), or remove it,
// entry as it was.
type entryChange struct {
	op     string
	fields []string
	entry  assetsfile.Entry
}

// diffEntries are the entries after changes from before (nil for no file),
// by id, the first of each id: the changed ones in after's order, then the
// removed ones in before's.
func diffEntries(before, after *assetsfile.File) []entryChange {
	var out []entryChange
	old := map[string]assetsfile.Entry{}
	if before != nil {
		for _, e := range before.Assets {
			if _, dup := old[e.ID]; !dup {
				old[e.ID] = e
			}
		}
	}
	seen := map[string]bool{}
	for _, e := range after.Assets {
		if seen[e.ID] {
			continue
		}
		seen[e.ID] = true
		was, ok := old[e.ID]
		var fields []string
		for _, f := range pendingFields {
			switch {
			case ok && memberText(was, f) != memberText(e, f):
				fields = append(fields, f)
			case !ok && memberText(e, f) != memberText(assetsfile.Entry{}, f):
				fields = append(fields, f)
			}
		}
		if len(fields) > 0 {
			out = append(out, entryChange{op: "set", fields: fields, entry: e})
		}
	}
	if before != nil {
		for _, e := range before.Assets {
			if !seen[e.ID] {
				seen[e.ID] = true
				out = append(out, entryChange{op: "remove", entry: e})
			}
		}
	}
	return out
}

// entryOfRow is the entry a pending change holds.
func entryOfRow(row store.PendingEntry) assetsfile.Entry {
	var e assetsfile.Entry
	if err := json.Unmarshal(row.Entry, &e); err != nil {
		log.Printf("reading the pending change of entry %s: %v", row.EntryID, err)
	}
	return e
}

// baseOfRow is main's own entry when the change was first held; false
// when main had none.
func baseOfRow(row store.PendingEntry) (assetsfile.Entry, bool) {
	if row.Base == nil {
		return assetsfile.Entry{}, false
	}
	var e assetsfile.Entry
	return e, json.Unmarshal(row.Base, &e) == nil
}

// rowEdits are the edits that make the pending change row in the file f:
// a set sets its fields on the entry, or adds the whole entry where f
// lacks it; a remove removes the entry, when f has it.
func rowEdits(f *assetsfile.File, row store.PendingEntry) []assetsfile.Edit {
	_, there := f.ByID(row.EntryID)
	if row.Op == "remove" {
		if there {
			return []assetsfile.Edit{assetsfile.RemoveEntry{ID: row.EntryID}}
		}
		return nil
	}
	e := entryOfRow(row)
	if !there {
		return []assetsfile.Edit{assetsfile.AddEntry{Entry: e}}
	}
	var edits []assetsfile.Edit
	set := assetsfile.SetMembers{ID: row.EntryID}
	for _, f := range row.Fields {
		if f == "category" && e.Category == "" {
			edits = append(edits, assetsfile.RemoveMember{ID: row.EntryID, Name: "category"})
			continue
		}
		set.Members = append(set.Members, assetsfile.Member{Name: f, Value: memberOf(e, f)})
	}
	if len(set.Members) > 0 {
		edits = append(edits, set)
	}
	return edits
}

// overlay lays the pending changes rows on the file data, one at a time; a
// change that cannot be laid (such as a name another entry has) is left
// out and logged. No data, for no file, starts from an empty file.
func overlay(data []byte, rows []store.PendingEntry) []byte {
	if data == nil {
		data = assetsfile.New(assetsfile.DefaultReferencePath, nil)
	}
	for _, row := range rows {
		f, err := assetsfile.Parse(data)
		if err != nil {
			return data
		}
		edits := rowEdits(f, row)
		if len(edits) == 0 {
			continue
		}
		next, err := assetsfile.Apply(data, edits...)
		if err != nil {
			log.Printf("laying the pending change of entry %s on main's assets.json: %v", row.EntryID, err)
			continue
		}
		data = next
	}
	return data
}

// mainFile is the project's assets.json in its main checkout as Spiffa sees
// it: the file on disk, raw, with every held and picked change laid on it,
// its bytes and as it parses. With no file on disk and no change, it is an
// error that is fs.ErrNotExist; a file that does not parse is its error.
func (s *Service) mainFile(ctx context.Context, p store.Project) ([]byte, *assetsfile.File, error) {
	raw, err := os.ReadFile(filepath.Join(p.Main, filepath.FromSlash(p.AssetsPath)))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, nil, err
	}
	rows, rerr := s.st.PendingEntries(ctx, p.ID)
	if rerr != nil {
		return nil, nil, rerr
	}
	if raw == nil && len(rows) == 0 {
		return nil, nil, noAssets(fmt.Sprintf("%s has no %s", p.Main, p.AssetsPath))
	}
	if raw != nil {
		if _, err := assetsfile.Parse(raw); err != nil {
			return raw, nil, err
		}
	}
	data := overlay(raw, rows)
	f, err := assetsfile.Parse(data)
	return data, f, err
}

// hold holds the change that edits make in the main checkout's file, as
// Spiffa sees it (mainFile), in place of writing it: each entry it changes
// becomes a pending change, merged into the entry's one there (holdTx).
// The answer says where it waits. The caller holds the file's lock.
func (s *Service) hold(ctx context.Context, p store.Project, a act, edits ...assetsfile.Edit) (api.AssetsWrite, error) {
	w := assetsWrite(p, p.Main)
	data, before, err := s.mainFile(ctx, p)
	if errors.Is(err, fs.ErrNotExist) {
		err = fmt.Errorf("%s has no %s", p.Main, p.AssetsPath)
	}
	if err != nil {
		return notWritten(p, w, err)
	}
	next, err := assetsfile.Apply(data, edits...)
	if err != nil {
		return notWritten(p, w, err)
	}
	after, err := assetsfile.Parse(next)
	if err != nil {
		return notWritten(p, w, err)
	}
	changes := diffEntries(before, after)
	var names []string
	err = s.st.Write(ctx, func(tx *store.Tx) error {
		var err error
		names, err = s.holdTx(ctx, tx, p, a, changes)
		return err
	})
	if err != nil {
		return notWritten(p, w, err)
	}
	return s.heldWrite(ctx, p, names), nil
}

// heldWrite is the answer of a write held for a branch, of the entries
// names, once the project's files are read again.
func (s *Service) heldWrite(ctx context.Context, p store.Project, names []string) api.AssetsWrite {
	if err := s.SyncProject(ctx, p.ID); err != nil {
		log.Printf("reading the assets.json of %s after a held write: %v", p.ID, err)
	}
	w := assetsWrite(p, p.Main)
	w.Files, w.Held = nil, true
	pick := "spiffa assets pick " + strings.Join(names, " ")
	if len(names) == 0 {
		pick = "spiffa assets pick"
	}
	w.Message = fmt.Sprintf("%s change held for a branch, since Spiffa never writes the main checkout %s: pick it into your worktree with %s, and commit it with your work",
		p.AssetsPath, p.Main, pick)
	return w
}

// holdTx merges each change into the project's pending change of its
// entry, inside tx: the fields join, the newest values win, the base stays
// main's own entry when it was first held, and a picked change is pending
// again. A removal of an entry whose held add was never picked cancels
// both; fields main's own file has already are dropped (trimDone). Each is
// an assets.held event of a.who's. It gives the names of the entries held.
func (s *Service) holdTx(ctx context.Context, tx *store.Tx, p store.Project, a act, changes []entryChange) ([]string, error) {
	raw := rawMain(p)
	var names []string
	for _, c := range changes {
		row, err := tx.PendingEntry(p.ID, c.entry.ID)
		fresh := errors.Is(err, store.ErrNotFound)
		if err != nil && !fresh {
			return nil, err
		}
		if fresh {
			row = store.PendingEntry{Project: p.ID, EntryID: c.entry.ID}
			if raw != nil {
				if e, ok := raw.ByID(c.entry.ID); ok {
					if row.Base, err = json.Marshal(e); err != nil {
						return nil, err
					}
				}
			}
		}
		if c.op == "remove" && row.Base == nil && row.Picked == "" {
			if err := tx.DeletePendingEntry(p.ID, c.entry.ID); err != nil {
				return nil, err
			}
			if err := emitPending(tx, a.who.Principal.ID, "assets.held", p, c.entry, map[string]any{"why": a.why, "op": "cancel"}); err != nil {
				return nil, err
			}
			continue
		}
		row.Op, row.Why, row.HeldBy, row.Updated = c.op, a.why, a.who.Principal.ID, ""
		row.Picked, row.PickedBy, row.PickedFolder = "", "", ""
		if !fresh {
			row.Updated = store.Now()
		}
		for _, f := range c.fields {
			if !slices.Contains(row.Fields, f) {
				row.Fields = append(row.Fields, f)
			}
		}
		slices.SortFunc(row.Fields, func(x, y string) int {
			return cmp.Compare(slices.Index(pendingFields, x), slices.Index(pendingFields, y))
		})
		if row.Entry, err = json.Marshal(c.entry); err != nil {
			return nil, err
		}
		if pic, ok := a.pictures[c.entry.ID]; ok {
			if row.Picture, err = json.Marshal(pic); err != nil {
				return nil, err
			}
		}
		if trimmed, done := trimDone(row, raw); done {
			if err := tx.DeletePendingEntry(p.ID, row.EntryID); err != nil {
				return nil, err
			}
		} else if err := tx.PutPendingEntry(trimmed); err != nil {
			return nil, err
		}
		if err := emitPending(tx, a.who.Principal.ID, "assets.held", p, c.entry, map[string]any{"why": a.why, "op": c.op, "fields": c.fields}); err != nil {
			return nil, err
		}
		names = append(names, c.entry.Name)
	}
	return names, nil
}

// rawMain is the main checkout's own file as it is on disk; nil for none,
// or one that does not parse.
func rawMain(p store.Project) *assetsfile.File {
	data, err := os.ReadFile(filepath.Join(p.Main, filepath.FromSlash(p.AssetsPath)))
	if err != nil {
		return nil
	}
	f, err := assetsfile.Parse(data)
	if err != nil {
		return nil
	}
	return f
}

// trimDone drops from the pending change row the fields that main's own
// file raw (nil for none) has already, and tells whether none is left:
// the change's commit reached main, or someone made the same edit. A
// remove is done when raw lacks the entry.
func trimDone(row store.PendingEntry, raw *assetsfile.File) (store.PendingEntry, bool) {
	var e assetsfile.Entry
	ok := false
	if raw != nil {
		e, ok = raw.ByID(row.EntryID)
	}
	if row.Op == "remove" {
		return row, !ok
	}
	if !ok {
		return row, false
	}
	want := entryOfRow(row)
	left := slices.DeleteFunc(slices.Clone(row.Fields), func(f string) bool { return memberText(e, f) == memberText(want, f) })
	row.Fields = left
	return row, len(left) == 0
}

// emitPending records an event of type on the asset bound to the entry e,
// when one is, with the payload {project, entry, name} and more.
func emitPending(tx *store.Tx, actor, typ string, p store.Project, e assetsfile.Entry, more map[string]any) error {
	payload := map[string]any{"project": p.ID, "entry": e.ID, "name": e.Name}
	for k, v := range more {
		payload[k] = v
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	assetID := ""
	if bound, err := tx.AssetsByEntry(p.ID, e.ID); err == nil && len(bound) > 0 {
		assetID = bound[0].ID
	}
	_, err = tx.Emit(store.Event{Type: typ, ActorID: actor, AssetID: assetID, Payload: data})
	return err
}

// settlePending settles the project's pending changes against main's own
// file raw (nil for none), as a sync reads it: each loses the fields raw
// has already, and is done when none is left (an assets.done event, with
// no actor); when listed, a picked change whose checkout is no longer one
// of trees is pending again (assets.unpicked). It gives the changes left.
func (s *Service) settlePending(ctx context.Context, p store.Project, raw *assetsfile.File, trees []git.Worktree, listed bool) ([]store.PendingEntry, error) {
	rows, err := s.st.PendingEntries(ctx, p.ID)
	if err != nil || len(rows) == 0 {
		return rows, err
	}
	settle := func(rows []store.PendingEntry) (left, changed, done, unpicked []store.PendingEntry) {
		for _, row := range rows {
			trimmed, isDone := trimDone(row, raw)
			if isDone {
				done = append(done, row)
				continue
			}
			moved := len(trimmed.Fields) != len(row.Fields)
			if listed && trimmed.PickedFolder != "" && !slices.ContainsFunc(trees, func(w git.Worktree) bool { return w.Path == trimmed.PickedFolder }) {
				trimmed.Picked, trimmed.PickedBy, trimmed.PickedFolder = "", "", ""
				unpicked, moved = append(unpicked, trimmed), true
			}
			if moved {
				changed = append(changed, trimmed)
			}
			left = append(left, trimmed)
		}
		return left, changed, done, unpicked
	}
	left, changed, done, _ := settle(rows)
	if len(changed) == 0 && len(done) == 0 {
		return left, nil
	}
	// settled again on the rows as they are inside the write, so that a
	// change held meanwhile is never lost
	err = s.st.Write(ctx, func(tx *store.Tx) error {
		rows, err := tx.PendingEntries(p.ID)
		if err != nil {
			return err
		}
		var unpicked []store.PendingEntry
		left, changed, done, unpicked = settle(rows)
		for _, row := range done {
			if err := tx.DeletePendingEntry(p.ID, row.EntryID); err != nil {
				return err
			}
			if err := emitPending(tx, "", "assets.done", p, entryOfRow(row), map[string]any{"why": row.Why}); err != nil {
				return err
			}
		}
		for _, row := range changed {
			if err := tx.PutPendingEntry(row); err != nil {
				return err
			}
		}
		for _, row := range unpicked {
			if err := emitPending(tx, "", "assets.unpicked", p, entryOfRow(row), nil); err != nil {
				return err
			}
		}
		return nil
	})
	return left, err
}

// pendingOf is the asset's pending change in its project, as the API
// answers it; nil for none.
func (s *Service) pendingOf(ctx context.Context, asset store.Asset) *api.PendingChange {
	if asset.EntryID == "" || asset.Project == "" {
		return nil
	}
	rows, err := s.st.PendingEntries(ctx, asset.Project)
	if err != nil {
		log.Printf("reading the pending changes of %s: %v", asset.Project, err)
		return nil
	}
	i := slices.IndexFunc(rows, func(r store.PendingEntry) bool { return r.EntryID == asset.EntryID })
	if i < 0 {
		return nil
	}
	c := s.apiPending(ctx, rows[i])
	return &c
}

// apiPending is the pending change row as the API answers it, with the
// assets bound to its entry and what it changes in words.
func (s *Service) apiPending(ctx context.Context, row store.PendingEntry) api.PendingChange {
	e := entryOfRow(row)
	out := api.PendingChange{Project: row.Project, EntryID: row.EntryID, Name: e.Name, Assets: []string{}, Op: row.Op,
		Fields: append([]string{}, row.Fields...), Changes: changeWords(row), Why: row.Why, Held: row.Created, Updated: row.Updated,
		By: row.HeldBy, Picked: row.Picked, PickedBy: row.PickedBy, PickedFolder: row.PickedFolder}
	if out.Fields == nil {
		out.Fields = []string{}
	}
	var pic pendingPicture
	if row.Picture != nil && json.Unmarshal(row.Picture, &pic) == nil {
		out.Picture = pic.Path
	}
	if ps := s.projectFiles(row.Project); ps != nil && row.PickedFolder != "" {
		if i := slices.IndexFunc(ps.trees, func(w git.Worktree) bool { return w.Path == row.PickedFolder }); i >= 0 {
			out.PickedBranch = ps.trees[i].Branch
		}
	}
	if bound, err := s.st.AssetsByEntry(ctx, row.Project, row.EntryID); err == nil {
		for _, a := range bound {
			out.Assets = append(out.Assets, a.Slug)
		}
	}
	return out
}

// changeWords is what the pending change row does, in words: "status
// accepted, version 5"; "new entry: model, use game, accepted v1"; or
// "removed".
func changeWords(row store.PendingEntry) string {
	e := entryOfRow(row)
	if row.Op == "remove" {
		return "removed"
	}
	if row.Base == nil {
		words := fmt.Sprintf("new entry: %s, use %s, %s v%d", e.Kind, e.Use, e.Status, e.Version)
		if e.Category != "" {
			words += ", category " + e.Category
		}
		if len(e.Decisions) > 0 {
			words += fmt.Sprintf(", %s", plural(len(e.Decisions), "decision"))
		}
		return words
	}
	parts := make([]string, 0, len(row.Fields))
	for _, f := range row.Fields {
		parts = append(parts, f+" "+memberWords(e, f))
	}
	return strings.Join(parts, ", ")
}

// memberWords is the value of field of e in words.
func memberWords(e assetsfile.Entry, field string) string {
	switch field {
	case "category":
		return cmp.Or(e.Category, "none")
	case "files":
		if len(e.Files) == 0 {
			return "none"
		}
		return strings.Join(e.Files, ", ")
	case "decisions":
		return fmt.Sprintf("(%d)", len(e.Decisions))
	case "version":
		return fmt.Sprintf("%d", e.Version)
	}
	return fmt.Sprint(memberOf(e, field))
}

// plural is n and noun, "1 decision" or "3 decisions".
func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// projectOf is the project of the checkout of folder, any folder of it,
// which Spiffa must know.
func (s *Service) projectOf(ctx context.Context, folder string) (store.Project, checkout, error) {
	c, err := s.checkoutNamed(ctx, folder)
	if err != nil {
		return store.Project{}, checkout{}, err
	}
	p, err := s.st.Project(ctx, c.Project)
	if errors.Is(err, store.ErrNotFound) {
		return store.Project{}, checkout{}, invalidf("%s is not a checkout of a project Spiffa knows: a publish from it, or spiffa project add, makes it known", folder)
	}
	return p, c, err
}

// PendingChanges lists the pending assets.json changes of the project of
// folder, any folder of one of its checkouts: the held ones, then the
// picked ones that wait for their merge, each the first held first.
func (s *Service) PendingChanges(ctx context.Context, folder string) (api.PendingList, error) {
	p, _, err := s.projectOf(ctx, folder)
	if err != nil {
		return api.PendingList{}, err
	}
	rows, err := s.st.PendingEntries(ctx, p.ID)
	if err != nil {
		return api.PendingList{}, err
	}
	out := api.PendingList{Project: p.ID, Main: p.Main, Changes: []api.PendingChange{}}
	for _, picked := range []bool{false, true} {
		for _, row := range rows {
			if (row.Picked != "") == picked {
				out.Changes = append(out.Changes, s.apiPending(ctx, row))
			}
		}
	}
	return out, nil
}

// PendingWords is the project's pending changes in words, one a line:
// "<asset> (<entry name>): <what>  · <why> · <when>"; a picked one ends
// "picked into <folder>, waiting for its merge".
func PendingWords(list api.PendingList) string {
	if len(list.Changes) == 0 {
		return "No assets.json changes are waiting for a branch."
	}
	var lines []string
	for _, c := range list.Changes {
		lines = append(lines, PendingLine(c))
	}
	return strings.Join(lines, "\n")
}

// PendingLine is one pending change in words (PendingWords).
func PendingLine(c api.PendingChange) string {
	who := cmp.Or(strings.Join(c.Assets, ", "), c.Name)
	if who != c.Name {
		who += " (" + c.Name + ")"
	}
	line := fmt.Sprintf("%s: %s · %s · %s", who, c.Changes, c.Why, cmp.Or(c.Updated, c.Held))
	if c.Picture != "" {
		line += " · picture " + c.Picture
	}
	if c.Picked != "" {
		line += fmt.Sprintf(" · picked into %s by %s, waiting for its merge", c.PickedFolder, c.PickedBy)
	}
	return line
}

// errPickFromMain refuses a pick from the main checkout of the project.
func errPickFromMain(main string) error {
	return invalidf("%s is the project's main checkout, which Spiffa never writes: pick from your own worktree of the project, where you commit your work", main)
}

// PickPending writes the pending changes of the assets named (slugs or
// entry names), or with all every one, into the assets.json of the
// checkout of folder, an agent's own worktree of the project; never its
// main checkout. A set sets its fields on the entry, or adds the whole
// entry where the file lacks it; a remove removes it; a reference picture
// is written beside it; a worktree with no file gets a new one. Each
// field the worktree's entry had changed itself (neither main's base nor
// the change's value) is overwritten, newest wins, and named. The picked
// changes are no longer pending (assets.picked).
func (s *Service) PickPending(ctx context.Context, who Who, folder string, names []string, all bool) (api.PendingPick, error) {
	p, c, err := s.projectOf(ctx, folder)
	if err != nil {
		return api.PendingPick{}, err
	}
	if p.ID == p.Main {
		return api.PendingPick{}, invalidf("%s has no git: Spiffa writes its assets.json, and nothing is held", p.Main)
	}
	if c.Folder == "" {
		return api.PendingPick{}, invalidf("%s is in no checkout of the project", folder)
	}
	if c.Folder == p.Main {
		return api.PendingPick{}, errPickFromMain(p.Main)
	}
	if !all && len(names) == 0 {
		return api.PendingPick{}, invalidf("name the assets whose changes to pick, or pick them all")
	}
	if ok, err := isCheckout(ctx, p, c.Folder); err != nil || !ok {
		return api.PendingPick{}, cmp.Or(err, invalidf("%s is not a checkout of the project", c.Folder))
	}
	defer s.lockAssetsFile(p, c.Folder)()
	rows, err := s.st.PendingEntries(ctx, p.ID)
	if err != nil {
		return api.PendingPick{}, err
	}
	rows = slices.DeleteFunc(rows, func(r store.PendingEntry) bool { return r.Picked != "" })
	chosen, err := s.choosePending(ctx, p, rows, names, all)
	if err != nil {
		return api.PendingPick{}, err
	}
	w := assetsWrite(p, c.Folder)
	out := api.PendingPick{Folder: c.Folder, Path: w.Path, Picked: []api.PickedChange{}}
	edit := func(current []byte) ([]byte, error) {
		f, err := assetsfile.Parse(current)
		if err != nil {
			return nil, err
		}
		out.Picked = out.Picked[:0]
		data := current
		for _, row := range chosen {
			picked := api.PickedChange{PendingChange: s.apiPending(ctx, row), Overwritten: overwritten(f, row)}
			if edits := rowEdits(f, row); len(edits) > 0 {
				if data, err = assetsfile.Apply(data, edits...); err != nil {
					return nil, fmt.Errorf("%s: %w", picked.Name, err)
				}
				if f, err = assetsfile.Parse(data); err != nil {
					return nil, err
				}
			}
			out.Picked = append(out.Picked, picked)
		}
		return data, nil
	}
	if _, err := os.Stat(w.Path); errors.Is(err, fs.ErrNotExist) {
		var data []byte
		if data, err = edit(assetsfile.New(assetsfile.DefaultReferencePath, nil)); err == nil {
			err = assetsfile.WriteNew(w.Path, data)
		}
		if err != nil {
			_, err = notWritten(p, w, err)
			return api.PendingPick{}, err
		}
	} else if _, err := assetsfile.Write(w.Path, edit); err != nil {
		_, err = notWritten(p, w, err)
		return api.PendingPick{}, err
	}
	files := []string{p.AssetsPath}
	for _, row := range chosen {
		var pic pendingPicture
		if row.Picture == nil || json.Unmarshal(row.Picture, &pic) != nil || pic.Path == "" {
			continue
		}
		if err := s.writePicture(c.Folder, pic); err != nil {
			return api.PendingPick{}, err
		}
		files = append(files, pic.Path)
	}
	now := store.Now()
	err = s.st.Write(ctx, func(tx *store.Tx) error {
		for _, chose := range chosen {
			// a change held again meanwhile stays pending, with its newer content
			row, err := tx.PendingEntry(p.ID, chose.EntryID)
			if errors.Is(err, store.ErrNotFound) {
				continue
			}
			if err != nil {
				return err
			}
			if row.Updated != chose.Updated || row.Picked != "" {
				continue
			}
			row.Picked, row.PickedBy, row.PickedFolder = now, who.Principal.ID, c.Folder
			if err := tx.PutPendingEntry(row); err != nil {
				return err
			}
			if err := emitPending(tx, who.Principal.ID, "assets.picked", p, entryOfRow(row), map[string]any{"folder": c.Folder}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return api.PendingPick{}, err
	}
	if err := s.SyncProject(ctx, p.ID); err != nil {
		log.Printf("reading the assets.json of %s after a pick: %v", p.ID, err)
	}
	out.Files = files
	out.Message = fmt.Sprintf("%s updated in %s: commit it with your work", p.AssetsPath, c.Folder)
	if len(files) > 1 {
		out.Message = fmt.Sprintf("%s updated in %s: commit them with your work", strings.Join(files, " and "), c.Folder)
	}
	return out, nil
}

// choosePending are the pending changes rows of the assets names names,
// each an asset's slug or an entry's name, or with all every one.
func (s *Service) choosePending(ctx context.Context, p store.Project, rows []store.PendingEntry, names []string, all bool) ([]store.PendingEntry, error) {
	if all {
		if len(rows) == 0 {
			return nil, notFoundf("no assets.json changes of the project are waiting for a branch")
		}
		return rows, nil
	}
	var out []store.PendingEntry
	for _, name := range names {
		id := ""
		if a, err := s.st.AssetBySlug(ctx, p.ID, name); err == nil {
			id = a.EntryID
		}
		i := slices.IndexFunc(rows, func(r store.PendingEntry) bool {
			return (id != "" && r.EntryID == id) || entryOfRow(r).Name == name
		})
		if i < 0 {
			return nil, notFoundf("no assets.json change of %s is waiting for a branch: spiffa assets pending lists them", name)
		}
		if !slices.ContainsFunc(out, func(r store.PendingEntry) bool { return r.EntryID == rows[i].EntryID }) {
			out = append(out, rows[i])
		}
	}
	return out, nil
}

// overwritten names each field the pending change row sets that f's entry
// had changed itself, its value neither main's base's nor the change's:
// "<field> <value on the branch> → <value>".
func overwritten(f *assetsfile.File, row store.PendingEntry) []string {
	out := []string{}
	e, ok := f.ByID(row.EntryID)
	if !ok || row.Op != "set" {
		return out
	}
	want := entryOfRow(row)
	base, hasBase := baseOfRow(row)
	for _, field := range row.Fields {
		now := memberText(e, field)
		if now == memberText(want, field) || (hasBase && now == memberText(base, field)) {
			continue
		}
		out = append(out, fmt.Sprintf("%s %s → %s", field, memberWords(e, field), memberWords(want, field)))
	}
	return out
}

// writePicture writes a pending change's reference picture into the
// checkout folder; one with those bytes there already is kept.
func (s *Service) writePicture(folder string, pic pendingPicture) error {
	dst := filepath.Join(folder, filepath.FromSlash(pic.Path))
	if !filepath.IsLocal(filepath.FromSlash(pic.Path)) {
		return invalidf("the picture %s is not inside the checkout", pic.Path)
	}
	if err := makeFolder(folder, filepath.ToSlash(filepath.Dir(filepath.FromSlash(pic.Path)))); err != nil {
		return err
	}
	if _, err := os.Stat(dst); err == nil {
		return nil // there already: never overwritten
	}
	_, err := s.savePicture(pic.Hash, dst)
	return err
}

// PickWords is a pick's answer in words: its message, a line a change
// picked, and a line for each field it overwrote.
func PickWords(pick api.PendingPick) string {
	lines := []string{pick.Message}
	for _, c := range pick.Picked {
		lines = append(lines, "  "+cmp.Or(strings.Join(c.Assets, ", "), c.Name)+": "+c.Changes)
		for _, o := range c.Overwritten {
			lines = append(lines, "    overwrote "+o+" (the branch's own change)")
		}
	}
	return strings.Join(lines, "\n")
}

// adoptPlan is what adopting the main checkout's uncommitted assets.json
// differences holds: the changes against HEAD, and HEAD's file (nil for
// none).
type adoptPlan struct {
	changes []entryChange
	head    []byte
	raw     []byte
}

// planAdopt reads the main checkout's assets.json and its HEAD for
// adopting: it refuses a file with a merge conflict, one that is not valid
// JSON, and one with no difference from HEAD.
func (s *Service) planAdopt(ctx context.Context, p store.Project) (adoptPlan, error) {
	if p.ID == p.Main {
		return adoptPlan{}, invalidf("%s has no git: Spiffa writes its assets.json, and there is nothing to adopt", p.Main)
	}
	rel := filepath.ToSlash(p.AssetsPath)
	if out, err := git.Run(ctx, p.Main, "ls-files", "-u", "--", rel); err != nil {
		return adoptPlan{}, err
	} else if strings.TrimSpace(out) != "" {
		return adoptPlan{}, kindError{fmt.Sprintf("%s in %s has a merge conflict: resolve it first", p.AssetsPath, p.Main), store.ErrConflict}
	}
	raw, err := os.ReadFile(filepath.Join(p.Main, filepath.FromSlash(p.AssetsPath)))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return adoptPlan{}, err
	}
	var rawF *assetsfile.File
	if raw != nil {
		if !json.Valid(raw) {
			return adoptPlan{}, kindError{fmt.Sprintf("%s in %s is not valid JSON: fix it first", p.AssetsPath, p.Main), store.ErrConflict}
		}
		if rawF, err = assetsfile.Parse(raw); err != nil {
			return adoptPlan{}, kindError{fmt.Sprintf("%s in %s cannot be read: %v", p.AssetsPath, p.Main, err), store.ErrConflict}
		}
	}
	var head []byte
	var headF *assetsfile.File
	if there, err := git.HasFile(ctx, p.Main, "HEAD", rel); err == nil && there {
		if head, err = catFile(ctx, p.Main, "HEAD", rel); err != nil {
			return adoptPlan{}, err
		}
		if headF, err = assetsfile.Parse(head); err != nil {
			headF = nil
		}
	}
	empty := &assetsfile.File{}
	switch {
	case rawF == nil && headF == nil:
		return adoptPlan{}, invalidf("%s has no %s to adopt", p.Main, p.AssetsPath)
	case rawF == nil:
		rawF = empty
	}
	changes := diffEntries(headF, rawF)
	if len(changes) == 0 && bytes.Equal(raw, head) {
		return adoptPlan{}, invalidf("%s in %s has no uncommitted change to adopt", p.AssetsPath, p.Main)
	}
	return adoptPlan{changes: changes, head: head, raw: raw}, nil
}

// AdoptAssets turns the uncommitted differences of the assets.json in the
// main checkout of the project of folder, against HEAD, into pending
// changes, and restores the file to HEAD's (removes it when HEAD has
// none). Only the owner adopts at once; an agent asks with a request of
// kind adopt (askAdopt).
func (s *Service) AdoptAssets(ctx context.Context, who Who, folder string) (api.AdoptResult, error) {
	if err := ownerOnly(who, "adopt the main checkout's assets.json changes"); err != nil {
		return api.AdoptResult{}, err
	}
	p, _, err := s.projectOf(ctx, folder)
	if err != nil {
		return api.AdoptResult{}, err
	}
	return s.adopt(ctx, who, p, nil)
}

// adopt holds the main checkout's own differences, so that main's file as
// Spiffa sees it stays as it was, and restores the file; decide runs in the
// same store write (nil for none). The store write comes first: a restore
// that fails then leaves main's file with changes the held ones repeat.
func (s *Service) adopt(ctx context.Context, who Who, p store.Project, decide func(*store.Tx) error) (api.AdoptResult, error) {
	defer s.lockAssetsFile(p, p.Main)()
	plan, err := s.planAdopt(ctx, p)
	if err != nil {
		return api.AdoptResult{}, err
	}
	_, seen, err := s.mainFile(ctx, p)
	if err != nil {
		return api.AdoptResult{}, err
	}
	var headF *assetsfile.File
	if plan.head != nil {
		headF, _ = assetsfile.Parse(plan.head)
	}
	a := act{who: who, why: "adopt"}
	var held []string
	err = s.st.Write(ctx, func(tx *store.Tx) error {
		for _, c := range plan.changes {
			row, err := tx.PendingEntry(p.ID, c.entry.ID)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				return err
			}
			row.Project, row.EntryID = p.ID, c.entry.ID
			row.Base = nil
			if headF != nil {
				if e, ok := headF.ByID(c.entry.ID); ok {
					if row.Base, err = json.Marshal(e); err != nil {
						return err
					}
				}
			}
			now, there := seen.ByID(c.entry.ID)
			if !there && row.Base == nil {
				if err := tx.DeletePendingEntry(p.ID, c.entry.ID); err != nil {
					return err
				}
				continue
			}
			row.Op, row.Entry = "set", nil
			if !there {
				row.Op, now = "remove", c.entry
			}
			if row.Entry, err = json.Marshal(now); err != nil {
				return err
			}
			for _, f := range c.fields {
				if !slices.Contains(row.Fields, f) {
					row.Fields = append(row.Fields, f)
				}
			}
			if row.Op == "set" && row.Base == nil {
				row.Fields = nil
				for _, f := range pendingFields {
					if memberText(now, f) != memberText(assetsfile.Entry{}, f) {
						row.Fields = append(row.Fields, f)
					}
				}
			}
			slices.SortFunc(row.Fields, func(x, y string) int {
				return cmp.Compare(slices.Index(pendingFields, x), slices.Index(pendingFields, y))
			})
			row.Why, row.HeldBy, row.Updated = a.why, who.Principal.ID, store.Now()
			row.Picked, row.PickedBy, row.PickedFolder = "", "", ""
			if err := tx.PutPendingEntry(row); err != nil {
				return err
			}
			if err := emitPending(tx, who.Principal.ID, "assets.held", p, now, map[string]any{"why": a.why, "op": row.Op, "fields": c.fields}); err != nil {
				return err
			}
			held = append(held, now.Name)
		}
		if decide != nil {
			return decide(tx)
		}
		return nil
	})
	if err != nil {
		return api.AdoptResult{}, err
	}
	path := filepath.Join(p.Main, filepath.FromSlash(p.AssetsPath))
	if plan.head == nil {
		err = os.Remove(path)
	} else {
		_, err = assetsfile.Write(path, func([]byte) ([]byte, error) { return plan.head, nil })
	}
	if err != nil {
		return api.AdoptResult{}, fmt.Errorf("restoring %s to HEAD's: %w", path, err)
	}
	if err := s.SyncProject(ctx, p.ID); err != nil {
		log.Printf("reading the assets.json of %s after adopting: %v", p.ID, err)
	}
	return api.AdoptResult{Folder: p.Main, Path: path, Held: held,
		Message: fmt.Sprintf("%s in %s restored to HEAD's; %s held for a branch: pick them into a worktree with spiffa assets pick",
			p.AssetsPath, p.Main, plural(len(held), "change"))}, nil
}

// askAdopt files the adopt request r of the main checkout of the project
// of folder, checked first as adopting checks it; its target is the
// project's, and its input {folder, project, entries}.
func (s *Service) askAdopt(ctx context.Context, r store.Request, folder string) (api.Request, error) {
	if folder == "" {
		return api.Request{}, invalidf("an adopt request gives a folder of the project")
	}
	p, _, err := s.projectOf(ctx, folder)
	if err != nil {
		return api.Request{}, err
	}
	plan, err := s.planAdopt(ctx, p)
	if err != nil {
		return api.Request{}, err
	}
	ask := api.AdoptAsk{Folder: p.Main, Project: p.ID, Entries: []string{}}
	for _, c := range plan.changes {
		ask.Entries = append(ask.Entries, c.entry.Name)
	}
	r.Target = "adopt:" + p.ID
	if r.Input, err = json.Marshal(ask); err != nil {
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

// allowAdopt allows the adopt request r: it adopts the main checkout's
// differences as they are now, and decides r in the same store write. A
// request decided already adopts nothing, and DecideRequest refuses it.
func (s *Service) allowAdopt(ctx context.Context, who Who, r store.Request) (api.Request, error) {
	if r.Status != "pending" {
		return api.Request{}, s.st.Write(ctx, func(tx *store.Tx) error {
			_, err := tx.DecideRequest(r.ID, "allowed", who.Principal.ID)
			return noRequest(r.ID, err)
		})
	}
	ask, err := adoptAskOf(r)
	if err != nil {
		return api.Request{}, err
	}
	p, err := s.st.Project(ctx, ask.Project)
	if err != nil {
		return api.Request{}, err
	}
	var allowed store.Request
	_, err = s.adopt(ctx, who, p, func(tx *store.Tx) error {
		var err error
		allowed, err = tx.DecideRequest(r.ID, "allowed", who.Principal.ID)
		return noRequest(r.ID, err)
	})
	if err != nil {
		return api.Request{}, decided(err)
	}
	return s.apiRequest(allowed), nil
}

// adoptAskOf is what the adopt request r was filed with.
func adoptAskOf(r store.Request) (api.AdoptAsk, error) {
	var ask api.AdoptAsk
	if err := json.Unmarshal(r.Input, &ask); err != nil {
		return api.AdoptAsk{}, fmt.Errorf("reading adopt request %s: %w", r.ID, err)
	}
	return ask, nil
}
