package store

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/spiffa/spiffa/internal/files"
)

// AddGitFile adds a file to a version whose bytes stay in git, at the
// commit ref, and returns it with its ID and the MIME type of its name: a
// text in git's file, whose meta names its path and blob.
func (tx *Tx) AddGitFile(f File, ref string) (File, error) {
	if err := tx.checkNewFile(f); err != nil {
		return File{}, err
	}
	if blank(ref) {
		return File{}, invalidf("a file in git needs its commit")
	}
	f.Hash, f.Size, f.MIME, f.Missing = "", 0, files.MIMEFor(f.Name), ""
	f.Meta = json.RawMessage(jsonOr(f.Meta))
	res, err := tx.tx.ExecContext(tx.ctx, "INSERT INTO version_files (version_id, role, name, mime, git_ref, meta, ord) VALUES (?, ?, ?, ?, ?, ?, ?)",
		f.VersionID, f.Role, f.Name, f.MIME, ref, string(f.Meta), f.Ord)
	if err == nil {
		f.ID, err = res.LastInsertId()
	}
	if err != nil {
		return File{}, fmt.Errorf("adding %s: %w", f.Name, err)
	}
	return f, nil
}

// TextCommits maps the number of each version of a text in git to the
// commit its text file is read from.
func (s *Store) TextCommits(ctx context.Context, assetID string) (map[int]string, error) {
	rows, err := s.read.QueryContext(ctx, `SELECT v.number, f.git_ref FROM version_files f JOIN versions v ON v.id = f.version_id
		WHERE v.asset_id = ? AND f.role = 'text' AND f.git_ref IS NOT NULL`, assetID)
	if err != nil {
		return nil, fmt.Errorf("reading the commits of the versions: %w", err)
	}
	defer rows.Close()
	out := map[int]string{}
	for rows.Next() {
		var n int
		var ref string
		if err := rows.Scan(&n, &ref); err != nil {
			return nil, fmt.Errorf("reading the commits of the versions: %w", err)
		}
		out[n] = ref
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading the commits of the versions: %w", err)
	}
	return out, nil
}

// SetAssetGitGone keeps the branch head that lacks a text in git's file
// as "gitGone" in the asset's meta; "" takes it away. The rest of the meta
// stays.
func (tx *Tx) SetAssetGitGone(assetID, head string) error {
	query, args := "UPDATE assets SET meta = json_remove(meta, '$.gitGone') WHERE id = ?", []any{assetID}
	if head != "" {
		query, args = "UPDATE assets SET meta = json_set(meta, '$.gitGone', ?) WHERE id = ?", []any{head, assetID}
	}
	return tx.exec(query, args...)
}
