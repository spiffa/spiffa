package service

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/assetsfile"
	"github.com/spiffa/spiffa/internal/store"
)

// SetCategory sets the category of the asset with that slug ("" for none),
// as any agent or the owner may, and writes it into the asset's entry in
// the assets.json of the checkout of folder, the caller's: its working
// directory, any folder of the checkout (writeCategory). A part is refused:
// it shows its root's category. The answer is the asset's category as it
// is after the write, read back, so it is what the list shows: the main
// folder's assets.json entry, when it names one, keeps the asset in it
// (mainCategory), so a set from a branch shows once the branch merges.
func (s *Service) SetCategory(ctx context.Context, who Who, project, slug, category, folder string) (api.CategorySet, error) {
	asset, err := s.asset(ctx, project, slug)
	if err != nil {
		return api.CategorySet{}, err
	}
	var from checkout
	if folder != "" {
		if from, err = s.checkoutNamed(ctx, folder); err != nil {
			return api.CategorySet{}, err
		}
	}
	column := cmp.Or(s.mainCategory(asset, from), category)
	err = s.st.Write(ctx, func(tx *store.Tx) error {
		_, err := tx.SetCategory(asset.ID, column, who.Principal.ID)
		return err
	})
	if err != nil {
		return api.CategorySet{}, err
	}
	written := s.writeCategory(ctx, who, asset, from, category)
	if asset, err = s.st.AssetByID(ctx, asset.ID); err != nil {
		return api.CategorySet{}, err
	}
	return api.CategorySet{Slug: asset.Slug, Category: asset.Category, AssetsFile: written}, nil
}

// CategoryWords tell the answer of a set of category: the asset's
// category now, a line saying that main's assets.json entry wins when it
// is not the one set, and the write's message when there is one.
func CategoryWords(set api.CategorySet, category string) string {
	words := "Category of " + set.Slug + ": " + cmp.Or(set.Category, "none")
	if set.Category != category {
		words += fmt.Sprintf("\nmain's assets.json entry names %s: it wins over %s until your branch merges",
			cmp.Or(set.Category, "none"), cmp.Or(category, "none"))
	}
	if set.AssetsFile != nil {
		words += "\n" + set.AssetsFile.Message
	}
	return words
}

// mainCategory is the category the main folder's assets.json, as the last
// sync read it, names for the asset's entry, which keeps the asset in it
// whatever a set from another checkout than the main folder, c, gives; ""
// when it names none, or one the rule refuses, and when c is the main
// folder, whose file the set writes.
func (s *Service) mainCategory(asset store.Asset, c checkout) string {
	m := s.projectFiles(asset.Project).main()
	if asset.EntryID == "" || m == nil || m.File == nil || c.Folder == m.Folder {
		return ""
	}
	e, ok := m.File.ByID(asset.EntryID)
	if !ok || !bindable(e) {
		return ""
	}
	return fileCategoryOf(e)
}

// writeCategory writes category into the asset's entry in the assets.json
// of the checkout c, one of the asset's project's, as its category member
// ("" takes the member away), told as an assets.written of who's (why
// category). It is nil when there is nothing to write: no checkout, an
// asset Spiffa does not write (writable), no file or no entry of the asset
// in c, or an entry with that category already. A write that fails is
// answered with its Error: the asset keeps its category.
func (s *Service) writeCategory(ctx context.Context, who Who, asset store.Asset, c checkout, category string) *api.AssetsWrite {
	if c.Folder == "" || c.Project != asset.Project || asset.EntryID == "" || !writable(asset) {
		return nil
	}
	p, err := s.st.Project(ctx, asset.Project)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		w := api.AssetsWrite{Folder: c.Folder, Error: fmt.Sprintf("%s: %v", c.Folder, err)}
		w.Message = w.Error
		return &w
	}
	defer s.lockAssetsFile(p, c.Folder)()
	_, f, err := s.readAssets(ctx, p, c.Folder)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		w, _ := notWritten(p, assetsWrite(p, c.Folder), err)
		return &w
	}
	e, ok := f.ByID(asset.EntryID)
	if !ok || e.Category == category {
		return nil
	}
	var edit assetsfile.Edit = assetsfile.SetMembers{ID: e.ID, Members: []assetsfile.Member{{Name: "category", Value: category}}}
	if category == "" {
		edit = assetsfile.RemoveMember{ID: e.ID, Name: "category"}
	}
	w, err := s.editLocked(ctx, p, c.Folder, act{who: who, why: "category"}, edit)
	if err != nil {
		return &w
	}
	err = s.st.Write(ctx, func(tx *store.Tx) error {
		_, err := emitWritten(tx, who, asset.ID, w, "category")
		return err
	})
	if err != nil {
		log.Printf("recording the write of %s's category: %v", asset.Slug, err)
	}
	return &w
}

// fileCategory is a category the main folder's assets.json gives an asset
// that has another.
type fileCategory struct{ assetID, category string }

// mainEntries reads the main folder's file f of the project for binding:
// its entries, the first of each id, that no asset carries (to bind,
// bindEntries), and the categories its entries name for the assets that
// carry them and have another (to set, setFileCategories). Parts (a name
// with "/"), which belong to their parent's entry, and entries the file's
// problems reject (a kind outside assetsfile.Kinds, so never code, or an
// id that is not a UUID) are skipped, and so is a category the rule
// refuses.
func mainEntries(ctx context.Context, st *store.Store, project string, f *assetsfile.File) ([]assetsfile.Entry, []fileCategory) {
	var unbound []assetsfile.Entry
	var categories []fileCategory
	seen := map[string]bool{}
	for _, e := range f.Assets {
		if seen[e.ID] || !bindable(e) {
			continue
		}
		seen[e.ID] = true
		carried, err := st.AssetsByEntry(ctx, project, e.ID)
		if err != nil {
			continue // a read that fails binds nothing until the next sync
		}
		if len(carried) == 0 {
			unbound = append(unbound, e)
			continue
		}
		c := fileCategoryOf(e)
		if c == "" {
			continue
		}
		for _, a := range carried {
			if a.Category != c {
				categories = append(categories, fileCategory{a.ID, c})
			}
		}
	}
	return unbound, categories
}

// setFileCategories gives each asset the category the main folder's file
// names for it, with no actor. One it cannot have (a part) is skipped.
func setFileCategories(tx *store.Tx, categories []fileCategory) error {
	for _, c := range categories {
		if _, err := tx.SetCategory(c.assetID, c.category, ""); err != nil && !errors.Is(err, store.ErrInvalid) {
			return err
		}
	}
	return nil
}
