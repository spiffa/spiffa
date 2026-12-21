package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/spiffa/spiffa/internal/assetsfile"
)

// RootOf is the slug of the asset a part belongs to: its slug's first
// segment; an asset that is no part is its own root.
func RootOf(slug string) string {
	root, _, _ := strings.Cut(slug, "/")
	return root
}

// isPart tells whether an asset of that kind and slug is a part of another:
// a slug with '/', which a code review's is not.
func isPart(kind, slug string) bool {
	return kind != "code" && strings.Contains(slug, "/")
}

// checkCategory is assetsfile.CheckCategory as an ErrInvalid.
func checkCategory(c string) error {
	if err := assetsfile.CheckCategory(c); err != nil {
		return invalidf("%s", err)
	}
	return nil
}

// CheckOwnCategory refuses a category an asset of that kind and slug
// cannot have as its own: one assetsfile.CheckCategory refuses, and any
// on a part, which shows its root's.
func CheckOwnCategory(kind, slug, category string) error {
	if err := checkCategory(category); err != nil {
		return err
	}
	if category != "" && isPart(kind, slug) {
		return partCategory(slug)
	}
	return nil
}

// partCategory refuses a category of the part slug its own.
func partCategory(slug string) error {
	root := RootOf(slug)
	return invalidf("%s is a part: it shows %s's category; set it on %s", slug, root, root)
}

// SetCategory sets an asset's own category ("" for none), with an
// asset.category event {before, after} by by ("" when the project's
// assets.json set it); the category it has already changes nothing and
// answers false. A part is refused: it shows its root's.
func (tx *Tx) SetCategory(assetID, category, by string) (bool, error) {
	if err := checkCategory(category); err != nil {
		return false, err
	}
	var slug, kind, before string
	err := tx.tx.QueryRowContext(tx.ctx, "SELECT slug, kind, category FROM assets WHERE id = ?", assetID).Scan(&slug, &kind, &before)
	if errors.Is(err, sql.ErrNoRows) {
		return false, fmt.Errorf("asset %s: %w", assetID, ErrNotFound)
	}
	if err != nil {
		return false, fmt.Errorf("reading asset %s: %w", assetID, err)
	}
	if isPart(kind, slug) {
		return false, partCategory(slug)
	}
	if before == category {
		return false, nil
	}
	if err := tx.exec("UPDATE assets SET category = ? WHERE id = ?", category, assetID); err != nil {
		return false, fmt.Errorf("setting the category of %s: %w", slug, err)
	}
	payload, err := json.Marshal(map[string]string{"before": before, "after": category})
	if err != nil {
		return false, err
	}
	_, err = tx.Emit(Event{Type: "asset.category", ActorID: by, AssetID: assetID, Payload: payload})
	return err == nil, err
}

// SlugMove is one slug a rename changes.
type SlugMove struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// RenameSlug gives an asset the flat slug to, and each of its parts the
// same slug before its first '/', with an alias for each old slug, so that
// the old ones still lead to them; an alias of this asset that a new slug
// takes is dropped. It records one asset.slug event {from, to, parts} by
// by and returns the moves, the asset's first. It refuses a code review, a
// part (a slash slug whose root is an asset: one whose root is none, made
// before the slash rule, is renamed to a flat slug), a slug with '/', the
// slug it has, and a new slug that another asset of its project has or had
// (ErrConflict).
func (tx *Tx) RenameSlug(assetID, to, by string) ([]SlugMove, error) {
	var project, slug, kind string
	err := tx.tx.QueryRowContext(tx.ctx, "SELECT project, slug, kind FROM assets WHERE id = ?", assetID).Scan(&project, &slug, &kind)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("asset %s: %w", assetID, ErrNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("reading asset %s: %w", assetID, err)
	}
	var rootIsAsset bool
	if isPart(kind, slug) {
		err := tx.tx.QueryRowContext(tx.ctx, "SELECT EXISTS (SELECT 1 FROM assets WHERE project = ? AND slug = ?)", project, RootOf(slug)).
			Scan(&rootIsAsset)
		if err != nil {
			return nil, fmt.Errorf("reading the root of %s: %w", slug, err)
		}
	}
	switch {
	case kind == "code":
		return nil, invalidf("a code review is named by its branches: it cannot be renamed")
	case rootIsAsset:
		return nil, invalidf("%s is a part: rename %s, and its parts follow", slug, RootOf(slug))
	case strings.Contains(to, "/"):
		return nil, invalidf(`rename to a flat slug: "/" names a part`)
	case to == slug:
		return nil, invalidf("%s has that slug already", slug)
	}
	if err := CheckSlug(to); err != nil {
		return nil, err
	}
	moves := []SlugMove{{From: slug, To: to}}
	rows, err := tx.tx.QueryContext(tx.ctx, `SELECT id, slug FROM assets
		WHERE project = ?2 AND kind <> 'code' AND substr(slug, 1, length(?1) + 1) = ?1 || '/' ORDER BY slug`, slug, project)
	if err != nil {
		return nil, fmt.Errorf("reading the parts of %s: %w", slug, err)
	}
	ids := []string{assetID}
	for rows.Next() {
		var id, part string
		if err := rows.Scan(&id, &part); err != nil {
			rows.Close()
			return nil, fmt.Errorf("reading the parts of %s: %w", slug, err)
		}
		ids = append(ids, id)
		moves = append(moves, SlugMove{From: part, To: to + strings.TrimPrefix(part, slug)})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading the parts of %s: %w", slug, err)
	}
	for i, m := range moves {
		if err := CheckSlug(m.To); err != nil {
			return nil, err
		}
		var taken bool
		if err := tx.tx.QueryRowContext(tx.ctx, "SELECT EXISTS (SELECT 1 FROM assets WHERE project = ? AND slug = ?)", project, m.To).Scan(&taken); err != nil {
			return nil, fmt.Errorf("renaming %s: %w", slug, err)
		}
		if taken {
			return nil, conflict(m.To + " is taken by an asset")
		}
		if err := tx.refuseAlias(project, m.To, ids[i]); err != nil {
			return nil, err
		}
	}
	at := Now()
	for i, m := range moves {
		if err := tx.exec("DELETE FROM asset_aliases WHERE project = ? AND slug = ? AND asset_id = ?", project, m.To, ids[i]); err != nil {
			return nil, fmt.Errorf("renaming %s: %w", m.From, err)
		}
		if err := tx.exec("UPDATE assets SET slug = ? WHERE id = ?", m.To, ids[i]); err != nil {
			return nil, fmt.Errorf("renaming %s: %w", m.From, err)
		}
		if err := tx.exec("INSERT INTO asset_aliases (project, slug, asset_id, created, created_by) SELECT project, ?, id, ?, ? FROM assets WHERE id = ?",
			m.From, at, orNull(by), ids[i]); err != nil {
			return nil, fmt.Errorf("keeping %s as an alias: %w", m.From, err)
		}
	}
	payload, err := json.Marshal(struct {
		From  string     `json:"from"`
		To    string     `json:"to"`
		Parts []SlugMove `json:"parts"`
	}{slug, to, moves[1:]})
	if err != nil {
		return nil, err
	}
	if _, err := tx.Emit(Event{Type: "asset.slug", ActorID: by, AssetID: assetID, At: at, Payload: payload}); err != nil {
		return nil, err
	}
	return moves, nil
}

// refuseAlias refuses, with an ErrConflict, a slug that is an alias in the
// project of an asset other than self ("" for none).
func (tx *Tx) refuseAlias(project, slug, self string) error {
	var owner, current string
	err := tx.tx.QueryRowContext(tx.ctx, `SELECT a.id, a.slug FROM asset_aliases al JOIN assets a ON a.id = al.asset_id
		WHERE al.project = ? AND al.slug = ?`, project, slug).Scan(&owner, &current)
	if errors.Is(err, sql.ErrNoRows) || err == nil && owner == self {
		return nil
	}
	if err != nil {
		return fmt.Errorf("reading the alias %s: %w", slug, err)
	}
	return conflict(fmt.Sprintf("%s was the slug of %s before a rename, and still leads there", slug, current))
}

// MoveEntry passes the assets.json entry id the asset fromAssetID is bound
// to over to toAssetID, which must carry none, and unbinds fromAssetID.
func (tx *Tx) MoveEntry(fromAssetID, toAssetID string) error {
	from, err := tx.assetEntry(fromAssetID)
	if err != nil {
		return err
	}
	to, err := tx.assetEntry(toAssetID)
	if err != nil {
		return err
	}
	if from.entry == "" {
		return invalidf("%s carries no assets.json entry", from.slug)
	}
	if to.entry != "" {
		return conflict(to.slug + " carries an assets.json entry already")
	}
	if err := tx.BindEntry(toAssetID, from.entry); err != nil {
		return err
	}
	return tx.setOne("assets", "entry_id", nil, fromAssetID)
}

// assetEntry is an asset's slug and entry id ("" for none).
type assetEntry struct{ slug, entry string }

// assetEntry reads the asset's slug and entry id.
func (tx *Tx) assetEntry(assetID string) (assetEntry, error) {
	var e assetEntry
	err := tx.tx.QueryRowContext(tx.ctx, "SELECT slug, coalesce(entry_id, '') FROM assets WHERE id = ?", assetID).Scan(&e.slug, &e.entry)
	if errors.Is(err, sql.ErrNoRows) {
		return e, fmt.Errorf("asset %s: %w", assetID, ErrNotFound)
	}
	if err != nil {
		return e, fmt.Errorf("reading asset %s: %w", assetID, err)
	}
	return e, nil
}

// CurrentSlug returns the slug of the asset that slug names in the project
// ("" for any, as AssetBySlug): slug itself for an asset that has it, or,
// with renamed, the slug of the asset that had it before a rename.
func (s *Store) CurrentSlug(ctx context.Context, project, slug string) (current string, renamed bool, err error) {
	a, err := s.AssetBySlug(ctx, project, slug)
	if err != nil {
		return "", false, err
	}
	return a.Slug, a.Slug != slug, nil
}
