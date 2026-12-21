package store

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/spiffa/spiffa/internal/files"
)

// File is one file of a version: what it is to the viewers (its role), its
// name and the blob that holds it. Size is the blob's. A missing file has
// no blob: Hash is "", Size 0, and Missing says why.
type File struct {
	ID        int64
	VersionID string
	Role      string // such as model or render:front; see rolePattern
	Name      string
	Hash      string // the blob's SHA-256 in hex; "" when there is none
	Size      int64
	// MIME is the type of the file's name (files.MIMEFor), else its blob's.
	MIME string
	Meta json.RawMessage
	Ord  int // the file's place among the version's files
	// Missing is why the file has no bytes, such as "not found when it was imported";
	// "" when its blob is stored.
	Missing string
	// Purged is when the owner purged the file (PurgeVersion), "" while it
	// is not: a purged file has no Hash and no Size.
	Purged string
}

// blobKey is a blob's hash as the database keys it, its 32 bytes.
func blobKey(hash string) ([]byte, error) {
	if !files.ValidHash(hash) {
		return nil, invalidf("blob hash %q: give a SHA-256 in 64 lowercase hex digits", hash)
	}
	return hex.DecodeString(hash)
}

// AddBlob records a blob of the file store, touched now: a sweep of unused
// blobs leaves one that was just stored, or stored again. A blob recorded
// already keeps its size, type and creation.
func (tx *Tx) AddBlob(b files.Blob) error {
	key, err := blobKey(b.Hash)
	if err != nil {
		return err
	}
	now := Now()
	err = tx.exec("INSERT INTO blobs (hash, size, mime, created, touched) VALUES (?, ?, ?, ?, ?) ON CONFLICT (hash) DO UPDATE SET touched = excluded.touched",
		key, b.Size, b.MIME, now, now)
	if err != nil {
		return fmt.Errorf("recording blob %s: %w", b.Hash, err)
	}
	return nil
}

// HasBlob tells whether the blob with that hash is recorded.
func (s *Store) HasBlob(ctx context.Context, hash string) (bool, error) {
	key, err := blobKey(hash)
	if err != nil {
		return false, err
	}
	var recorded bool
	if err := s.read.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM blobs WHERE hash = ?)", key).Scan(&recorded); err != nil {
		return false, fmt.Errorf("looking for blob %s: %w", hash, err)
	}
	return recorded, nil
}

// Blob is the recorded blob with that hash: its size and the MIME type it
// was first stored with. One that is not recorded is an ErrNotFound.
func (s *Store) Blob(ctx context.Context, hash string) (files.Blob, error) {
	key, err := blobKey(hash)
	if err != nil {
		return files.Blob{}, err
	}
	b := files.Blob{Hash: hash}
	err = s.read.QueryRowContext(ctx, "SELECT size, mime FROM blobs WHERE hash = ?", key).Scan(&b.Size, &b.MIME)
	if errors.Is(err, sql.ErrNoRows) {
		return files.Blob{}, fmt.Errorf("blob %s: %w", hash, ErrNotFound)
	}
	if err != nil {
		return files.Blob{}, fmt.Errorf("reading blob %s: %w", hash, err)
	}
	return b, nil
}

// AddFile adds a file to a version and returns it with its ID, its blob's
// size and its MIME type: the one its name's extension has, else its
// blob's. The blob must be recorded (AddBlob) first.
func (tx *Tx) AddFile(f File) (File, error) {
	if err := tx.checkNewFile(f); err != nil {
		return File{}, err
	}
	key, err := blobKey(f.Hash)
	if err != nil {
		return File{}, err
	}
	var blobMIME string
	err = tx.tx.QueryRowContext(tx.ctx, "SELECT size, mime FROM blobs WHERE hash = ?", key).Scan(&f.Size, &blobMIME)
	if errors.Is(err, sql.ErrNoRows) {
		return File{}, fmt.Errorf("blob %s: %w", f.Hash, ErrNotFound)
	}
	if err != nil {
		return File{}, fmt.Errorf("reading blob %s: %w", f.Hash, err)
	}
	f.MIME = cmp.Or(files.MIMEFor(f.Name), blobMIME)
	f.Meta, f.Missing = json.RawMessage(jsonOr(f.Meta)), ""
	res, err := tx.tx.ExecContext(tx.ctx, "INSERT INTO version_files (version_id, role, name, blob_hash, mime, meta, ord) VALUES (?, ?, ?, ?, ?, ?, ?)",
		f.VersionID, f.Role, f.Name, key, f.MIME, string(f.Meta), f.Ord)
	if err == nil {
		f.ID, err = res.LastInsertId()
	}
	if err != nil {
		return File{}, fmt.Errorf("adding %s: %w", f.Name, err)
	}
	return f, nil
}

// AddMissingFile adds a file to a version that Spiffa has no bytes of, such
// as one an import found no exact copy of, with the reason, and returns it
// with its ID and the MIME type of its name. It has no blob and no git ref;
// its meta is kept, such as the path it was looked for at.
func (tx *Tx) AddMissingFile(f File, reason string) (File, error) {
	if err := tx.checkNewFile(f); err != nil {
		return File{}, err
	}
	if blank(reason) {
		return File{}, invalidf("a missing file needs the reason it is missing")
	}
	f.Hash, f.Size, f.MIME, f.Missing = "", 0, files.MIMEFor(f.Name), reason
	f.Meta = json.RawMessage(jsonOr(f.Meta))
	res, err := tx.tx.ExecContext(tx.ctx, "INSERT INTO version_files (version_id, role, name, mime, meta, ord, missing) VALUES (?, ?, ?, ?, ?, ?, ?)",
		f.VersionID, f.Role, f.Name, f.MIME, string(f.Meta), f.Ord, f.Missing)
	if err == nil {
		f.ID, err = res.LastInsertId()
	}
	if err != nil {
		return File{}, fmt.Errorf("adding %s: %w", f.Name, err)
	}
	return f, nil
}

// checkNewFile refuses a file the version cannot take: a role Spiffa does not
// know, no name, meta that is not JSON, a version that does not exist, or a
// role and name another file of the version has.
func (tx *Tx) checkNewFile(f File) error {
	if !ValidRole(f.Role) {
		return invalidf("file role %q: Spiffa does not know it", f.Role)
	}
	if blank(f.Name) {
		return invalidf("a file needs a name")
	}
	if len(f.Meta) > 0 && !json.Valid(f.Meta) {
		return invalidf("the meta of %s is not JSON", f.Name)
	}
	v, err := tx.version(f.VersionID)
	if err != nil {
		return err
	}
	var taken bool
	err = tx.tx.QueryRowContext(tx.ctx, "SELECT EXISTS (SELECT 1 FROM version_files WHERE version_id = ? AND role = ? AND name = ?)",
		f.VersionID, f.Role, f.Name).Scan(&taken)
	if err != nil {
		return fmt.Errorf("adding %s: %w", f.Name, err)
	}
	if taken {
		return invalidf("v%d has a %s file named %s already", v.Number, f.Role, f.Name)
	}
	return nil
}

// Files lists a version's files in their order. A file without a blob, a
// missing or a purged one, has the Hash "", as SQLite gives hex(NULL) as
// empty text, and the Size 0.
func (s *Store) Files(ctx context.Context, versionID string) ([]File, error) {
	return s.files(ctx, "f.version_id = ?", versionID)
}

// files lists the version files f that meet where, by their version and
// their order in it.
func (s *Store) files(ctx context.Context, where string, args ...any) ([]File, error) {
	rows, err := s.read.QueryContext(ctx, `SELECT f.id, f.version_id, f.role, f.name, lower(hex(f.blob_hash)),
			coalesce(b.size, 0), f.mime, f.meta, f.ord, coalesce(f.missing, ''), coalesce(f.purged, '')
		FROM version_files f LEFT JOIN blobs b ON b.hash = f.blob_hash
		WHERE `+where+` ORDER BY f.version_id, f.ord, f.id`, args...)
	if err != nil {
		return nil, fmt.Errorf("listing files: %w", err)
	}
	defer rows.Close()
	var out []File
	for rows.Next() {
		var f File
		var meta string
		if err := rows.Scan(&f.ID, &f.VersionID, &f.Role, &f.Name, &f.Hash, &f.Size, &f.MIME, &meta, &f.Ord, &f.Missing, &f.Purged); err != nil {
			return nil, fmt.Errorf("listing files: %w", err)
		}
		f.Meta = json.RawMessage(meta)
		out = append(out, f)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing files: %w", err)
	}
	return out, nil
}
