package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

// PendingEntry is a change of a project's assets.json that Spiffa would have
// written into the main checkout, which it never writes: held until an
// agent picks it into its own worktree, and gone once main's file has it.
type PendingEntry struct {
	Project string
	EntryID string
	// Op is set (the entry's Fields, or the whole entry where the file
	// lacks it) or remove.
	Op string
	// Entry is the entry as the write made it; for a remove, as it was.
	Entry json.RawMessage
	// Fields are the members the change sets.
	Fields []string
	// Base is main's own entry when the change was first held; nil when
	// main had none.
	Base json.RawMessage
	// Picture is a reference picture {path, hash} to write beside the
	// entry; nil for none.
	Picture json.RawMessage
	// Why is the latest cause: approval, category, use, decision,
	// reference, unreference, init or adopt.
	Why              string
	Created, Updated string
	HeldBy           string
	// Picked is when an agent picked it, PickedBy who and PickedFolder
	// into which checkout; "" while it is pending.
	Picked, PickedBy, PickedFolder string
}

const pendingColumns = `project, entry_id, op, entry, fields, coalesce(base, ''), coalesce(picture, ''), why, created, updated,
	coalesce(held_by, ''), coalesce(picked, ''), coalesce(picked_by, ''), coalesce(picked_folder, '')`

func scanPending(row interface{ Scan(...any) error }) (PendingEntry, error) {
	var p PendingEntry
	var entry, fields, base, picture string
	if err := row.Scan(&p.Project, &p.EntryID, &p.Op, &entry, &fields, &base, &picture, &p.Why, &p.Created, &p.Updated,
		&p.HeldBy, &p.Picked, &p.PickedBy, &p.PickedFolder); err != nil {
		return PendingEntry{}, err
	}
	p.Entry, p.Base, p.Picture = json.RawMessage(entry), rawJSON(base), rawJSON(picture)
	if err := json.Unmarshal([]byte(fields), &p.Fields); err != nil {
		return PendingEntry{}, fmt.Errorf("reading the fields of pending entry %s: %w", p.EntryID, err)
	}
	return p, nil
}

// PendingEntries lists the project's pending changes, held and picked, the
// first held first.
func (s *Store) PendingEntries(ctx context.Context, project string) ([]PendingEntry, error) {
	return queryPending(s.read.QueryContext(ctx, "SELECT "+pendingColumns+" FROM pending_entries WHERE project = ? ORDER BY created, entry_id", project))
}

// PendingEntries lists the project's pending changes inside the
// transaction, as Store.PendingEntries does.
func (tx *Tx) PendingEntries(project string) ([]PendingEntry, error) {
	return queryPending(tx.tx.QueryContext(tx.ctx, "SELECT "+pendingColumns+" FROM pending_entries WHERE project = ? ORDER BY created, entry_id", project))
}

func queryPending(rows *sql.Rows, err error) ([]PendingEntry, error) {
	if err != nil {
		return nil, fmt.Errorf("listing pending entries: %w", err)
	}
	defer rows.Close()
	var out []PendingEntry
	for rows.Next() {
		p, err := scanPending(rows)
		if err != nil {
			return nil, fmt.Errorf("listing pending entries: %w", err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing pending entries: %w", err)
	}
	return out, nil
}

// PendingEntry is the project's pending change of the entry; none is an
// ErrNotFound.
func (tx *Tx) PendingEntry(project, entryID string) (PendingEntry, error) {
	p, err := scanPending(tx.tx.QueryRowContext(tx.ctx, "SELECT "+pendingColumns+" FROM pending_entries WHERE project = ? AND entry_id = ?",
		project, entryID))
	if errors.Is(err, sql.ErrNoRows) {
		return PendingEntry{}, fmt.Errorf("no pending change of entry %s: %w", entryID, ErrNotFound)
	}
	if err != nil {
		return PendingEntry{}, fmt.Errorf("reading the pending change of entry %s: %w", entryID, err)
	}
	return p, nil
}

// PutPendingEntry records p in place of the project's pending change of
// its entry, if any, with Created and Updated now unless given.
func (tx *Tx) PutPendingEntry(p PendingEntry) error {
	if p.Op != "set" && p.Op != "remove" {
		return invalidf("a pending change's op is set or remove, not %q", p.Op)
	}
	now := Now()
	if p.Created == "" {
		p.Created = now
	}
	if p.Updated == "" {
		p.Updated = now
	}
	fields, err := json.Marshal(append([]string{}, p.Fields...))
	if err != nil {
		return err
	}
	err = tx.exec(`INSERT INTO pending_entries (project, entry_id, op, entry, fields, base, picture, why, created, updated, held_by,
			picked, picked_by, picked_folder)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (project, entry_id) DO UPDATE SET op = excluded.op, entry = excluded.entry, fields = excluded.fields,
			base = excluded.base, picture = excluded.picture, why = excluded.why, created = excluded.created,
			updated = excluded.updated, held_by = excluded.held_by, picked = excluded.picked, picked_by = excluded.picked_by,
			picked_folder = excluded.picked_folder`,
		p.Project, p.EntryID, p.Op, string(p.Entry), string(fields), jsonOrNull(p.Base), jsonOrNull(p.Picture), p.Why, p.Created,
		p.Updated, orNull(p.HeldBy), orNull(p.Picked), orNull(p.PickedBy), orNull(p.PickedFolder))
	if err != nil {
		return fmt.Errorf("recording the pending change of entry %s: %w", p.EntryID, err)
	}
	return nil
}

// DeletePendingEntry removes the project's pending change of the entry;
// none is no error.
func (tx *Tx) DeletePendingEntry(project, entryID string) error {
	if err := tx.exec("DELETE FROM pending_entries WHERE project = ? AND entry_id = ?", project, entryID); err != nil {
		return fmt.Errorf("removing the pending change of entry %s: %w", entryID, err)
	}
	return nil
}
