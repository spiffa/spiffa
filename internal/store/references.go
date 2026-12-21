package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

// ReferenceMark is a picture of a thread, the blob BlobHash, saved into
// the checkout Folder at Path (relative to it) as the reference asset
// AssetID. Hash is the SHA-256 of the bytes written there.
type ReferenceMark struct {
	ID        string
	ThreadID  string
	BlobHash  string
	AssetID   string
	Folder    string
	Path      string
	Hash      string
	CreatedBy string
	Created   string
	// AssetSlug is read with the mark; AddReferenceMark ignores it.
	AssetSlug string
}

const markColumns = `m.id, m.thread_id, lower(hex(m.blob_hash)), m.asset_id, m.folder, m.path, m.hash, m.created_by, m.created, a.slug`

// AddReferenceMark records a mark, with Created now unless it was given.
// A thread's picture is marked once.
func (tx *Tx) AddReferenceMark(m ReferenceMark) (ReferenceMark, error) {
	key, err := blobKey(m.BlobHash)
	if err != nil {
		return ReferenceMark{}, err
	}
	if m.Created == "" {
		m.Created = Now()
	}
	err = tx.exec(`INSERT INTO reference_marks (id, thread_id, blob_hash, asset_id, folder, path, hash, created_by, created)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, m.ID, m.ThreadID, key, m.AssetID, m.Folder, m.Path, m.Hash, m.CreatedBy, m.Created)
	if err != nil {
		return ReferenceMark{}, fmt.Errorf("recording the reference mark of %s: %w", m.Path, err)
	}
	return m, nil
}

// DeleteReferenceMark removes the mark id.
func (tx *Tx) DeleteReferenceMark(id string) error {
	res, err := tx.tx.ExecContext(tx.ctx, "DELETE FROM reference_marks WHERE id = ?", id)
	if err != nil {
		return fmt.Errorf("removing reference mark %s: %w", id, err)
	}
	return oneRow(res, "reference mark "+id)
}

// ReferenceMark is the mark of the picture blobHash on the thread; none is
// an ErrNotFound.
func (s *Store) ReferenceMark(ctx context.Context, threadID, blobHash string) (ReferenceMark, error) {
	key, err := blobKey(blobHash)
	if err != nil {
		return ReferenceMark{}, err
	}
	m, err := scanMark(s.read.QueryRowContext(ctx, "SELECT "+markColumns+` FROM reference_marks m JOIN assets a ON a.id = m.asset_id
		WHERE m.thread_id = ? AND m.blob_hash = ?`, threadID, key))
	if errors.Is(err, sql.ErrNoRows) {
		return ReferenceMark{}, fmt.Errorf("no reference mark of %s on thread %s: %w", blobHash, threadID, ErrNotFound)
	}
	if err != nil {
		return ReferenceMark{}, fmt.Errorf("reading the reference mark of %s: %w", blobHash, err)
	}
	return m, nil
}

// ReferenceMarks lists the marks of the threads, oldest first.
func (s *Store) ReferenceMarks(ctx context.Context, threadIDs []string) ([]ReferenceMark, error) {
	ids, err := json.Marshal(append([]string{}, threadIDs...)) // [] rather than null
	if err != nil {
		return nil, err
	}
	rows, err := s.read.QueryContext(ctx, "SELECT "+markColumns+` FROM reference_marks m JOIN assets a ON a.id = m.asset_id
		WHERE m.thread_id IN (SELECT value FROM json_each(?)) ORDER BY m.created, m.rowid`, string(ids))
	if err != nil {
		return nil, fmt.Errorf("listing reference marks: %w", err)
	}
	defer rows.Close()
	var out []ReferenceMark
	for rows.Next() {
		m, err := scanMark(rows)
		if err != nil {
			return nil, fmt.Errorf("listing reference marks: %w", err)
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing reference marks: %w", err)
	}
	return out, nil
}

func scanMark(row interface{ Scan(...any) error }) (ReferenceMark, error) {
	var m ReferenceMark
	err := row.Scan(&m.ID, &m.ThreadID, &m.BlobHash, &m.AssetID, &m.Folder, &m.Path, &m.Hash, &m.CreatedBy, &m.Created, &m.AssetSlug)
	return m, err
}
