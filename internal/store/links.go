package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Link ties one asset, or a version of it, to another with a type.
type Link struct {
	ID          int64
	FromAsset   string
	FromVersion string // empty: the asset as a whole
	ToAsset     string
	ToVersion   string // empty: the asset as a whole
	// Type is made_from, implements, plans, part_of, replaces, uses,
	// reference or related.
	Type      string
	Note      string
	CreatedBy string
	Created   string
	// The slugs of both assets and the numbers of both versions (0 for
	// none) are read with the link by Links; AddLink leaves them empty.
	FromSlug, ToSlug     string
	FromNumber, ToNumber int
	// FromHandle and ToHandle are the handles of the assets' projects ("" for
	// no project), read with the link by Links.
	FromHandle, ToHandle string
}

const linkColumns = `l.id, l.from_asset, coalesce(l.from_version, ''), l.to_asset, coalesce(l.to_version, ''), l.type, l.note, coalesce(l.created_by, ''), l.created`

// scanLink reads the linkColumns, then dest.
func scanLink(row interface{ Scan(...any) error }, dest ...any) (Link, error) {
	var l Link
	err := row.Scan(append([]any{&l.ID, &l.FromAsset, &l.FromVersion, &l.ToAsset, &l.ToVersion, &l.Type, &l.Note, &l.CreatedBy, &l.Created}, dest...)...)
	return l, err
}

// linkTypes are the types a link can have; the links table's CHECK lists the
// same.
var linkTypes = []string{"made_from", "implements", "plans", "part_of", "replaces", "uses", "reference", "related"}

// CheckLinkType refuses, with an ErrInvalid that lists the types, a type a
// link cannot have.
func CheckLinkType(typ string) error {
	if !slices.Contains(linkTypes, typ) {
		return invalidf("link type %q: give one of %s", typ, strings.Join(linkTypes, ", "))
	}
	return nil
}

// AddLink adds a link and returns it with its ID, and with Created set to
// now unless it was given. A version it names must be its asset's. There is
// one link per from, to and type: adding it again returns the one there is,
// unchanged.
func (tx *Tx) AddLink(l Link) (Link, error) {
	if err := CheckLinkType(l.Type); err != nil {
		return Link{}, err
	}
	if l.FromVersion != "" {
		if err := tx.checkVersionOf(l.FromAsset, l.FromVersion); err != nil {
			return Link{}, err
		}
	}
	if l.ToVersion != "" {
		if err := tx.checkVersionOf(l.ToAsset, l.ToVersion); err != nil {
			return Link{}, err
		}
	}
	if l.Created == "" {
		l.Created = Now()
	}
	err := tx.tx.QueryRowContext(tx.ctx, `INSERT INTO links (from_asset, from_version, to_asset, to_version, type, note, created_by, created)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT DO NOTHING RETURNING id`,
		l.FromAsset, orNull(l.FromVersion), l.ToAsset, orNull(l.ToVersion), l.Type, l.Note, orNull(l.CreatedBy), l.Created).Scan(&l.ID)
	if errors.Is(err, sql.ErrNoRows) {
		l, err = scanLink(tx.tx.QueryRowContext(tx.ctx, "SELECT "+linkColumns+` FROM links l
			WHERE l.from_asset = ? AND coalesce(l.from_version, '') = ? AND l.to_asset = ? AND coalesce(l.to_version, '') = ? AND l.type = ?`,
			l.FromAsset, l.FromVersion, l.ToAsset, l.ToVersion, l.Type))
	}
	if err != nil {
		return Link{}, fmt.Errorf("linking %s to %s: %w", l.FromAsset, l.ToAsset, err)
	}
	return l, nil
}

// DeleteLink deletes a link.
func (tx *Tx) DeleteLink(id int64) error {
	err := tx.tx.QueryRowContext(tx.ctx, "DELETE FROM links WHERE id = ? RETURNING id", id).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("link %d: %w", id, ErrNotFound)
	}
	if err != nil {
		return fmt.Errorf("deleting link %d: %w", id, err)
	}
	return nil
}

// Links returns the links from and to an asset, oldest first, with the
// slugs and version numbers they name.
func (s *Store) Links(ctx context.Context, assetID string) ([]Link, error) {
	rows, err := s.read.QueryContext(ctx, `SELECT `+linkColumns+`, fa.slug, ta.slug, coalesce(fv.number, 0), coalesce(tv.number, 0),
			coalesce((SELECT p.handle FROM projects p WHERE p.id = fa.project), ''),
			coalesce((SELECT p.handle FROM projects p WHERE p.id = ta.project), '')
		FROM links l
		JOIN assets fa ON fa.id = l.from_asset
		JOIN assets ta ON ta.id = l.to_asset
		LEFT JOIN versions fv ON fv.id = l.from_version
		LEFT JOIN versions tv ON tv.id = l.to_version
		WHERE l.from_asset = ?1 OR l.to_asset = ?1 ORDER BY l.id`, assetID)
	if err != nil {
		return nil, fmt.Errorf("listing links: %w", err)
	}
	defer rows.Close()
	var out []Link
	for rows.Next() {
		var from, to, fromHandle, toHandle string
		var fromNumber, toNumber int
		l, err := scanLink(rows, &from, &to, &fromNumber, &toNumber, &fromHandle, &toHandle)
		if err != nil {
			return nil, fmt.Errorf("listing links: %w", err)
		}
		l.FromSlug, l.ToSlug, l.FromNumber, l.ToNumber = from, to, fromNumber, toNumber
		l.FromHandle, l.ToHandle = fromHandle, toHandle
		out = append(out, l)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing links: %w", err)
	}
	return out, nil
}
