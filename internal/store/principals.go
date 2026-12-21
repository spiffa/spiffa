package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/spiffa/spiffa/internal/agents"
)

// Principal is someone who writes: the owner, or an agent tool such as
// Claude Code or Codex. The first migration adds these three.
type Principal struct {
	ID   string
	Kind string // owner, agent or viewer
	Name string
}

// OwnerID is the owner's principal, which the first migration adds.
const OwnerID = "owner"

// Owner is the owner's principal as the first migration adds it, so a
// request without a token is the owner's without a read of the database.
func Owner() Principal {
	return Principal{ID: OwnerID, Kind: "owner", Name: "You"}
}

// Principal returns the principal with that ID.
func (s *Store) Principal(ctx context.Context, id string) (Principal, error) {
	p := Principal{ID: id}
	err := s.read.QueryRowContext(ctx, "SELECT kind, display_name FROM principals WHERE id = ?", id).Scan(&p.Kind, &p.Name)
	if errors.Is(err, sql.ErrNoRows) {
		return Principal{}, fmt.Errorf("principal %s: %w", id, ErrNotFound)
	}
	if err != nil {
		return Principal{}, fmt.Errorf("reading principal %s: %w", id, err)
	}
	return p, nil
}

// Principals lists everyone, in the order they were added.
func (s *Store) Principals(ctx context.Context) ([]Principal, error) {
	rows, err := s.read.QueryContext(ctx, "SELECT id, kind, display_name FROM principals ORDER BY rowid")
	if err != nil {
		return nil, fmt.Errorf("listing principals: %w", err)
	}
	defer rows.Close()
	var out []Principal
	for rows.Next() {
		var p Principal
		if err := rows.Scan(&p.ID, &p.Kind, &p.Name); err != nil {
			return nil, fmt.Errorf("listing principals: %w", err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing principals: %w", err)
	}
	return out, nil
}

// SpiffaID is the principal Spiffa itself files requests as, which no
// token can act as.
const SpiffaID = "spiffa"

// CheckAgent refuses, with an ErrInvalid, an ID that is not an agent's
// (agents.ValidID), which could not name its token file, and Spiffa's own.
func CheckAgent(id string) error {
	if !agents.ValidID(id) {
		return invalidf("agent %q: use at most 40 lowercase letters, digits and '-', starting with a letter", id)
	}
	if id == SpiffaID {
		return invalidf("agent %q is Spiffa itself: give another name", id)
	}
	return nil
}

// EnsureAgent adds the agent principal id, unless it is there, named as
// the agents table names it (agents.DisplayName: its ID when the table does
// not know it). An ID that is not an agent's is an ErrInvalid.
func (tx *Tx) EnsureAgent(id string) error {
	if err := CheckAgent(id); err != nil {
		return err
	}
	err := tx.exec("INSERT INTO principals (id, kind, display_name, created) VALUES (?, 'agent', ?, ?) ON CONFLICT (id) DO NOTHING", id, agents.DisplayName(id), Now())
	if err != nil {
		return fmt.Errorf("adding agent %s: %w", id, err)
	}
	var kind string
	if err := tx.tx.QueryRowContext(tx.ctx, "SELECT kind FROM principals WHERE id = ?", id).Scan(&kind); err != nil {
		return fmt.Errorf("reading principal %s: %w", id, err)
	}
	if kind != "agent" {
		return invalidf("%s is not an agent: tokens are for agents", id)
	}
	return nil
}
