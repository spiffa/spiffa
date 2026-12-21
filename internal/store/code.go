package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
)

// CodeMeta is a code asset's meta: the repository and the branches under
// review, which are the asset; their head commits are its versions.
type CodeMeta struct {
	// Repo is the root of the checkout the review was opened in.
	Repo string `json:"repo"`
	// GitDir is the git directory the checkout shares with its worktrees,
	// where git still runs once the checkout is gone.
	GitDir string     `json:"gitDir"`
	Items  []CodeItem `json:"items"`
}

// CodeItem is a branch under review, diffed against its base. A stack of
// branches has an item for each.
type CodeItem struct {
	Name string `json:"name"`
	Base string `json:"base"`
	Head string `json:"head"`
}

// VersionCommit is what a code version saw of one item: the item, and the
// commits its base and head were at.
type VersionCommit struct {
	VersionID  string
	Item       int // the item's index in CodeMeta.Items
	Name       string
	Base, Head string // the refs, as the item names them
	BaseSHA    string // empty when the base could not be read
	HeadSHA    string
	Seen       string // when Spiffa first saw HeadSHA
}

// AddVersionCommits records what code versions saw of their items.
func (tx *Tx) AddVersionCommits(commits []VersionCommit) error {
	for _, c := range commits {
		err := tx.exec(`INSERT INTO version_commits (version_id, item, name, base, head, base_sha, head_sha, seen)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			c.VersionID, c.Item, c.Name, c.Base, c.Head, orNull(c.BaseSHA), c.HeadSHA, c.Seen)
		if err != nil {
			return fmt.Errorf("recording the commits of a version: %w", err)
		}
	}
	return nil
}

// VersionCommits returns what a code version saw of its items, in item
// order; none for a version of another kind.
func (s *Store) VersionCommits(ctx context.Context, versionID string) ([]VersionCommit, error) {
	rows, err := s.read.QueryContext(ctx, `SELECT version_id, item, name, base, head, coalesce(base_sha, ''), head_sha, seen
		FROM version_commits WHERE version_id = ? ORDER BY item`, versionID)
	if err != nil {
		return nil, fmt.Errorf("reading the commits of a version: %w", err)
	}
	defer rows.Close()
	var out []VersionCommit
	for rows.Next() {
		var c VersionCommit
		if err := rows.Scan(&c.VersionID, &c.Item, &c.Name, &c.Base, &c.Head, &c.BaseSHA, &c.HeadSHA, &c.Seen); err != nil {
			return nil, fmt.Errorf("reading the commits of a version: %w", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading the commits of a version: %w", err)
	}
	return out, nil
}

// CodeCommits returns what every version of a code asset saw of its items,
// by version number, each in item order.
func (s *Store) CodeCommits(ctx context.Context, assetID string) (map[int][]VersionCommit, error) {
	rows, err := s.read.QueryContext(ctx, `SELECT v.number, c.version_id, c.item, c.name, c.base, c.head, coalesce(c.base_sha, ''), c.head_sha, c.seen
		FROM version_commits c JOIN versions v ON v.id = c.version_id
		WHERE v.asset_id = ? ORDER BY v.number, c.item`, assetID)
	if err != nil {
		return nil, fmt.Errorf("reading the commits of the versions: %w", err)
	}
	defer rows.Close()
	out := map[int][]VersionCommit{}
	for rows.Next() {
		var n int
		var c VersionCommit
		if err := rows.Scan(&n, &c.VersionID, &c.Item, &c.Name, &c.Base, &c.Head, &c.BaseSHA, &c.HeadSHA, &c.Seen); err != nil {
			return nil, fmt.Errorf("reading the commits of the versions: %w", err)
		}
		out[n] = append(out[n], c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading the commits of the versions: %w", err)
	}
	return out, nil
}

// latestCodeVersion is the query for an asset's newest version that is not
// a draft and recorded commits.
const latestCodeVersion = "SELECT " + versionColumns + ` FROM versions v
	WHERE v.asset_id = ? AND v.draft = 0 AND EXISTS (SELECT 1 FROM version_commits c WHERE c.version_id = v.id)
	ORDER BY v.number DESC LIMIT 1`

// LatestCodeVersion returns a code asset's newest version that recorded its
// items' commits, or nil when there is none yet.
func (s *Store) LatestCodeVersion(ctx context.Context, assetID string) (*Version, error) {
	return optionalVersion(s.read.QueryRowContext(ctx, latestCodeVersion, assetID))
}

// LatestCodeVersion is (*Store).LatestCodeVersion inside the transaction.
func (tx *Tx) LatestCodeVersion(assetID string) (*Version, error) {
	return optionalVersion(tx.tx.QueryRowContext(tx.ctx, latestCodeVersion, assetID))
}

func optionalVersion(row *sql.Row) (*Version, error) {
	v, err := scanVersion(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading the latest code version: %w", err)
	}
	return &v, nil
}

// AssetByCodeKey returns the code asset of the project with that code key,
// archived or not.
func (tx *Tx) AssetByCodeKey(project, key string) (Asset, error) {
	var a Asset
	err := scanAsset(tx.tx.QueryRowContext(tx.ctx, "SELECT "+assetColumns+" FROM assets a WHERE a.project = ? AND a.code_key = ?", project, key), &a)
	if errors.Is(err, sql.ErrNoRows) {
		return Asset{}, fmt.Errorf("code review %s: %w", key, ErrNotFound)
	}
	if err != nil {
		return Asset{}, fmt.Errorf("reading code review %s: %w", key, err)
	}
	return a, nil
}

// FreeSlug is base when no asset of the project has that slug and it is no
// alias of one (refuseAlias), else the first of base-2, base-3… that is
// neither.
func (tx *Tx) FreeSlug(project, base string) (string, error) {
	slug := base
	for n := 2; ; n++ {
		var taken bool
		if err := tx.tx.QueryRowContext(tx.ctx, `SELECT EXISTS (SELECT 1 FROM assets WHERE project = ?1 AND slug = ?2)
			OR EXISTS (SELECT 1 FROM asset_aliases al JOIN assets a ON a.id = al.asset_id WHERE al.project = ?1 AND al.slug = ?2)`,
			project, slug).Scan(&taken); err != nil {
			return "", fmt.Errorf("finding a free slug for %s: %w", base, err)
		}
		if !taken {
			return slug, nil
		}
		slug = base + "-" + strconv.Itoa(n)
	}
}
