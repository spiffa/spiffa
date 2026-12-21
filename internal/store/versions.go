package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
)

// Version is one reviewable state of an asset, numbered 1, 2, 3… per asset.
// Drafts take numbers too, so a number is never used twice.
type Version struct {
	ID       string
	AssetID  string
	Number   int
	Label    string
	Note     string // the change note
	AuthorID string
	// Source says where the version came from: branch, commit, build, tool.
	Source json.RawMessage
	// Profile is the render profile and build the version was published with.
	Profile   json.RawMessage
	Draft     bool
	Withdrawn string
	Created   string
	// Folder is the checkout folder the version was published from and
	// Branch the branch it was on then, "" for none or when detached.
	Folder, Branch string
	// EntryVersion is the version number the asset's assets.json entry
	// gives it, 0 for none (SetEntryVersion).
	EntryVersion int
	// LOD is a model version's registered LOD levels, {"levels": [...]}
	// (internal/lod); nil when none are registered (SetVersionLOD).
	LOD json.RawMessage
}

// AddVersion adds the asset's next version, numbered in the same
// transaction, and returns it with its ID and Number, and with Created set to
// now unless it was given.
func (tx *Tx) AddVersion(v Version) (Version, error) {
	if len(v.Source) > 0 && !json.Valid(v.Source) {
		return Version{}, invalidf("the version's source is not JSON")
	}
	if len(v.Profile) > 0 && !json.Valid(v.Profile) {
		return Version{}, invalidf("the version's profile is not JSON")
	}
	if len(v.LOD) > 0 && !json.Valid(v.LOD) {
		return Version{}, invalidf("the version's levels are not JSON")
	}
	if err := tx.tx.QueryRowContext(tx.ctx, "SELECT coalesce(max(number), 0) + 1 FROM versions WHERE asset_id = ?", v.AssetID).Scan(&v.Number); err != nil {
		return Version{}, fmt.Errorf("numbering a version: %w", err)
	}
	v.ID = newID()
	if v.Created == "" {
		v.Created = Now()
	}
	v.Source = json.RawMessage(jsonOr(v.Source))
	v.Profile = json.RawMessage(jsonOr(v.Profile))
	_, err := tx.tx.ExecContext(tx.ctx, `INSERT INTO versions (id, asset_id, number, label, note, author_id, source, profile, draft, withdrawn, created,
			folder, branch, lod)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		v.ID, v.AssetID, v.Number, orNull(v.Label), v.Note, orNull(v.AuthorID), string(v.Source), string(v.Profile), v.Draft, orNull(v.Withdrawn), v.Created,
		orNull(v.Folder), orNull(v.Branch), orNull(string(v.LOD)))
	if err != nil {
		return Version{}, fmt.Errorf("adding v%d: %w", v.Number, err)
	}
	return v, nil
}

// NoteVersion gives a version the note, unless it has one, and tells
// whether it did.
func (tx *Tx) NoteVersion(versionID, note string) (bool, error) {
	res, err := tx.tx.ExecContext(tx.ctx, "UPDATE versions SET note = ? WHERE id = ? AND note = ''", note, versionID)
	if err != nil {
		return false, fmt.Errorf("noting a version: %w", err)
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

const versionColumns = `id, asset_id, number, coalesce(label, ''), note, coalesce(author_id, ''), source, profile, draft, coalesce(withdrawn, ''), created,
	coalesce(folder, ''), coalesce(branch, ''), coalesce(entry_version, 0), coalesce(lod, '')`

func scanVersion(row interface{ Scan(...any) error }) (Version, error) {
	var v Version
	var source, profile, lod string
	err := row.Scan(&v.ID, &v.AssetID, &v.Number, &v.Label, &v.Note, &v.AuthorID, &source, &profile, &v.Draft, &v.Withdrawn, &v.Created,
		&v.Folder, &v.Branch, &v.EntryVersion, &lod)
	v.Source, v.Profile = json.RawMessage(source), json.RawMessage(profile)
	if lod != "" {
		v.LOD = json.RawMessage(lod)
	}
	return v, err
}

// SetVersionLOD sets the registered LOD levels of the version with that
// ID, nil for none, and records a version.lod event by actor whose payload
// is {"before", "after"}, the levels it had and has (null for none), in
// one write.
func (s *Store) SetVersionLOD(ctx context.Context, versionID string, levels json.RawMessage, actor string) error {
	if len(levels) > 0 && !json.Valid(levels) {
		return invalidf("the version's levels are not JSON")
	}
	return s.Write(ctx, func(tx *Tx) error {
		v, err := tx.version(versionID)
		if err != nil {
			return err
		}
		if _, err := tx.tx.ExecContext(tx.ctx, "UPDATE versions SET lod = ? WHERE id = ?", orNull(string(levels)), versionID); err != nil {
			return fmt.Errorf("setting the levels of v%d: %w", v.Number, err)
		}
		payload, err := json.Marshal(struct {
			Before json.RawMessage `json:"before"`
			After  json.RawMessage `json:"after"`
		}{orJSONNull(v.LOD), orJSONNull(levels)})
		if err != nil {
			return err
		}
		_, err = tx.Emit(Event{Type: "version.lod", ActorID: actor, AssetID: v.AssetID, VersionID: v.ID, Payload: payload})
		return err
	})
}

// Versions lists an asset's versions, drafts included, newest first.
func (s *Store) Versions(ctx context.Context, assetID string) ([]Version, error) {
	return listVersions(s.read.QueryContext(ctx, versionsQuery, assetID))
}

// Versions is (*Store).Versions inside the transaction.
func (tx *Tx) Versions(assetID string) ([]Version, error) {
	return listVersions(tx.tx.QueryContext(tx.ctx, versionsQuery, assetID))
}

// versionsQuery lists an asset's versions, newest first.
const versionsQuery = "SELECT " + versionColumns + " FROM versions WHERE asset_id = ? ORDER BY number DESC"

// listVersions reads the versions of a versionsQuery.
func listVersions(rows *sql.Rows, err error) ([]Version, error) {
	if err != nil {
		return nil, fmt.Errorf("listing versions: %w", err)
	}
	defer rows.Close()
	var out []Version
	for rows.Next() {
		v, err := scanVersion(rows)
		if err != nil {
			return nil, fmt.Errorf("listing versions: %w", err)
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing versions: %w", err)
	}
	return out, nil
}

// VersionByNumber returns the asset's version n.
func (s *Store) VersionByNumber(ctx context.Context, assetID string, n int) (Version, error) {
	v, err := scanVersion(s.read.QueryRowContext(ctx, "SELECT "+versionColumns+" FROM versions WHERE asset_id = ? AND number = ?", assetID, n))
	if errors.Is(err, sql.ErrNoRows) {
		return Version{}, fmt.Errorf("v%d: %w", n, ErrNotFound)
	}
	if err != nil {
		return Version{}, fmt.Errorf("reading v%d: %w", n, err)
	}
	return v, nil
}

// VersionByID returns the version with that ID, as a version's derived
// files are queued by it.
func (s *Store) VersionByID(ctx context.Context, id string) (Version, error) {
	v, err := scanVersion(s.read.QueryRowContext(ctx, "SELECT "+versionColumns+" FROM versions WHERE id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return Version{}, fmt.Errorf("version %s: %w", id, ErrNotFound)
	}
	if err != nil {
		return Version{}, fmt.Errorf("reading version %s: %w", id, err)
	}
	return v, nil
}

// version reads a version inside the transaction.
func (tx *Tx) version(id string) (Version, error) {
	v, err := scanVersion(tx.tx.QueryRowContext(tx.ctx, "SELECT "+versionColumns+" FROM versions WHERE id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return Version{}, fmt.Errorf("version %s: %w", id, ErrNotFound)
	}
	if err != nil {
		return Version{}, fmt.Errorf("reading version %s: %w", id, err)
	}
	return v, nil
}

// checkVersionOf refuses, as an ErrInvalid, a version that is not one of the
// asset's, so no row can tie an asset to another asset's version.
func (tx *Tx) checkVersionOf(assetID, versionID string) error {
	var ok bool
	err := tx.tx.QueryRowContext(tx.ctx, "SELECT EXISTS (SELECT 1 FROM versions WHERE id = ? AND asset_id = ?)", versionID, assetID).Scan(&ok)
	if err != nil {
		return fmt.Errorf("reading version %s: %w", versionID, err)
	}
	if !ok {
		return invalidf("version %s is not a version of asset %s", versionID, assetID)
	}
	return nil
}

// orJSONNull is raw, or JSON's null for none.
func orJSONNull(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return json.RawMessage("null")
	}
	return raw
}

// rolePattern is what a file role looks like (spec, "File roles"), such as
// model, render:front, variant:nohat, parts (a model's parts file),
// lineup (a lineup's members, the models it shows together),
// flow:<mesh> (one mesh's paint flow map), scene:<key> and data:<key> (a
// scene's draw list and the project's own data it was made from, the key
// such as a seed, or a seed and -rev) or source (what the version was made
// from). A thread names the role of the file it is on.
var rolePattern = regexp.MustCompile(`^(model|image|video|audio|text|scene|data|kit|reference|attachment|flow|source|parts|lineup|(lod|variant|texture|render|mix|situation|flow|scene|data):[a-z0-9_-]+)$`)

// ValidRole tells whether role is a file role Spiffa knows (rolePattern).
func ValidRole(role string) bool {
	return rolePattern.MatchString(role)
}

// Promote makes a draft a real version and the asset's newest: it takes the
// next number unless it already has the highest, and Created becomes now,
// its publish time. Threads marked fixed in its old number follow it. A
// version that is not a draft is returned unchanged, so promoting twice does
// no harm; promoted tells whether this call promoted it.
func (tx *Tx) Promote(versionID string) (v Version, promoted bool, err error) {
	v, err = tx.version(versionID)
	if err != nil {
		return Version{}, false, err
	}
	if !v.Draft {
		return v, false, nil
	}
	var highest int
	if err := tx.tx.QueryRowContext(tx.ctx, "SELECT max(number) FROM versions WHERE asset_id = ?", v.AssetID).Scan(&highest); err != nil {
		return Version{}, false, fmt.Errorf("promoting v%d: %w", v.Number, err)
	}
	old := v.Number
	if old < highest {
		v.Number = highest + 1
	}
	v.Draft, v.Created = false, Now()
	if _, err := tx.tx.ExecContext(tx.ctx, "UPDATE versions SET number = ?, draft = 0, created = ? WHERE id = ?", v.Number, v.Created, v.ID); err != nil {
		return Version{}, false, fmt.Errorf("promoting v%d: %w", old, err)
	}
	if v.Number != old {
		if _, err := tx.tx.ExecContext(tx.ctx, "UPDATE threads SET resolved_in = ? WHERE asset_id = ? AND resolved_in = ?", v.Number, v.AssetID, old); err != nil {
			return Version{}, false, fmt.Errorf("promoting v%d: %w", old, err)
		}
	}
	return v, true, nil
}
