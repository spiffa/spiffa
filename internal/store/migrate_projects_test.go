package store

import (
	"database/sql"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Migration 00054 scopes slugs, aliases, code keys and profiles to their
// project and keeps every row, index and trigger of the tables it rebuilds.
func TestMigration54KeepsEverythingAndScopes(t *testing.T) {
	ctx := t.Context()
	home := filepath.Join(t.TempDir(), "home")
	old, err := open(home, migrationsBefore(t, "00054"))
	if err != nil {
		t.Fatal(err)
	}
	seed := []string{
		`INSERT INTO projects (id, main, created) VALUES ('P1', '/p1', '2026-01-01'), ('P2', '/p2', '2026-01-01')`,
		`INSERT INTO assets (id, slug, kind, name, project, created, active) VALUES
			('A', 'a', 'model', 'Alpha', 'P1', '2026-01-01', '2026-01-01'),
			('B', 'b', 'model', 'Beta', 'P1', '2026-01-01', '2026-01-01')`,
		`INSERT INTO assets (id, slug, kind, name, project, code_key, created, active) VALUES
			('C', 'review', 'code', 'Review', 'P1', 'k', '2026-01-01', '2026-01-01')`,
		`INSERT INTO asset_aliases (slug, asset_id, created) VALUES ('old-a', 'A', '2026-01-01')`,
		// An alias whose asset row is gone, which only a database with its
		// foreign keys off could hold: the migration keeps it too.
		`PRAGMA foreign_keys = OFF`,
		`INSERT INTO asset_aliases (slug, asset_id, created) VALUES ('stray', 'GONE', '2026-01-01')`,
		`PRAGMA foreign_keys = ON`,
		`INSERT INTO versions (id, asset_id, number, created) VALUES ('V', 'A', 1, '2026-01-01')`,
		`INSERT INTO threads (id, asset_id, version_id, created_by, created, updated) VALUES ('T', 'A', 'V', 'owner', '2026-01-01', '2026-01-01')`,
		`INSERT INTO comments (id, thread_id, author_id, body, created) VALUES ('M', 'T', 'owner', 'looks good', '2026-01-01')`,
		`INSERT INTO profiles (id, title, form, path, entry, created, updated) VALUES ('game', 'Game', 'file', '/x.js', 'x.js', '2026-01-01', '2026-01-01')`,
		`INSERT INTO profile_builds (id, profile_id, output_hash, state, created) VALUES ('PB', 'game', 'h', 'done', '2026-01-01')`,
		`INSERT INTO requests (id, kind, target, asset_id, requested_by, created) VALUES
			('R1', 'archive', 'archive:A', 'A', 'claude-code', '2026-01-01'),
			('R2', 'assets', 'assets:P1', NULL, 'claude-code', '2026-01-02'),
			('R3', 'import', 'import:x', NULL, 'claude-code', '2026-01-03')`,
	}
	for _, q := range seed {
		if _, err := old.write.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	counted := []string{"assets", "versions", "threads", "comments", "search", "search_names", "profile_builds", "asset_aliases", "requests"}
	count := func(s *Store) map[string]int {
		out := map[string]int{}
		for _, table := range counted {
			var n int
			if err := s.write.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&n); err != nil {
				t.Fatal(err)
			}
			out[table] = n
		}
		return out
	}
	schema := func(s *Store) []string {
		rows, err := s.write.QueryContext(ctx, "SELECT name FROM sqlite_schema WHERE type IN ('index', 'trigger') ORDER BY name")
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				t.Fatal(err)
			}
			out = append(out, name)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}
	before, beforeSchema := count(old), schema(old)
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	exec := func(q string, args ...any) error {
		_, err := s.write.ExecContext(ctx, q, args...)
		return err
	}

	if after := count(s); !maps.Equal(after, before) {
		t.Errorf("counts after 00054 %v, want %v", after, before)
	}
	wantSchema := slices.Concat(beforeSchema, []string{"projects_by_handle", "sqlite_autoindex_project_handles_1"})
	slices.Sort(wantSchema)
	if got := schema(s); !slices.Equal(got, wantSchema) {
		t.Errorf("indexes and triggers after 00054 %v, want %v", got, wantSchema)
	}

	if err := exec(`INSERT INTO assets (id, slug, kind, name, project, created, active) VALUES ('A2', 'a', 'model', 'Alpha two', 'P2', '2026-01-02', '2026-01-02')`); err != nil {
		t.Errorf("a second a in P2: %v", err)
	}
	if err := exec(`INSERT INTO assets (id, slug, kind, name, project, created, active) VALUES ('A3', 'a', 'model', 'Alpha three', 'P1', '2026-01-02', '2026-01-02')`); err == nil || !strings.Contains(err.Error(), "UNIQUE") {
		t.Errorf("a second a in P1: %v, want a UNIQUE error", err)
	}
	if err := exec(`INSERT INTO assets (id, slug, kind, name, project, code_key, created, active) VALUES ('C2', 'review', 'code', 'Review', 'P2', 'k', '2026-01-02', '2026-01-02')`); err != nil {
		t.Errorf("a second code key k in P2: %v", err)
	}

	var aliasProject string
	if err := s.write.QueryRowContext(ctx, "SELECT project FROM asset_aliases WHERE slug = 'old-a'").Scan(&aliasProject); err != nil || aliasProject != "P1" {
		t.Errorf("alias old-a's project %q, %v, want P1", aliasProject, err)
	}
	if err := s.write.QueryRowContext(ctx, "SELECT project FROM asset_aliases WHERE slug = 'stray'").Scan(&aliasProject); err != nil || aliasProject != "" {
		t.Errorf("alias stray's project %q, %v, want ''", aliasProject, err)
	}
	if err := exec("DELETE FROM asset_aliases WHERE slug = 'stray'"); err != nil {
		t.Fatal(err)
	}
	var profileProject, buildProject string
	var retired sql.NullString
	if err := s.write.QueryRowContext(ctx, "SELECT project, retired FROM profiles WHERE id = 'game'").Scan(&profileProject, &retired); err != nil ||
		profileProject != "" || retired.Valid {
		t.Errorf("profile game's project %q, retired %v, %v, want '' and NULL", profileProject, retired, err)
	}
	if err := s.write.QueryRowContext(ctx, "SELECT project FROM profile_builds WHERE id = 'PB'").Scan(&buildProject); err != nil || buildProject != "" {
		t.Errorf("build PB's project %q, %v, want ''", buildProject, err)
	}
	for id, want := range map[string]sql.NullString{"R1": {String: "P1", Valid: true}, "R2": {String: "P1", Valid: true}, "R3": {}} {
		var got sql.NullString
		if err := s.write.QueryRowContext(ctx, "SELECT project FROM requests WHERE id = ?", id).Scan(&got); err != nil || got != want {
			t.Errorf("request %s's project %v, %v, want %v", id, got, err, want)
		}
	}
	if err := exec(`INSERT INTO requests (id, kind, target, project, requested_by, created) VALUES ('R4', 'settings', 'settings:P1', 'P1', 'spiffa', '2026-01-04')`); err != nil {
		t.Errorf("a settings request by spiffa: %v", err)
	}

	var found string
	if err := s.write.QueryRowContext(ctx, `SELECT doc_id FROM search_names WHERE search_names MATCH '"Alpha two"'`).Scan(&found); err != nil || found != "A2" {
		t.Errorf("search_names for the new asset: %q, %v, want A2", found, err)
	}

	if err := exec(`UPDATE projects SET handle = 'one', name = 'One', settings = '{"roots": []}', heads = '{"/p1": "abc"}' WHERE id = 'P1'`); err != nil {
		t.Errorf("setting P1's handle and settings: %v", err)
	}
	if err := exec(`UPDATE projects SET handle = 'one' WHERE id = 'P2'`); err == nil || !strings.Contains(err.Error(), "UNIQUE") {
		t.Errorf("P2 taking P1's handle: %v, want a UNIQUE error", err)
	}
	if err := exec(`UPDATE projects SET settings = 'not json' WHERE id = 'P2'`); err == nil {
		t.Error("settings that are not JSON were stored")
	}
	if p, err := s.Project(ctx, "P1"); err != nil || p.Handle != "one" || p.Name != "One" || !jsonSame(t, p.Settings, `{"roots": []}`) ||
		!maps.Equal(p.Heads, map[string]string{"/p1": "abc"}) {
		t.Errorf("project P1 = %+v, %v", p, err)
	}
	if p, err := s.Project(ctx, "P2"); err != nil || p.Handle != "" || p.Settings != nil || len(p.Heads) != 0 || p.SettingsError != "" {
		t.Errorf("project P2 = %+v, %v, want no handle, settings or heads", p, err)
	}
	if r, err := s.Request(ctx, "R2"); err != nil || r.Project != "P1" {
		t.Errorf("request R2 = %+v, %v, want project P1", r, err)
	}
	filed, err := write(t, s, func(tx *Tx) (Request, error) {
		return tx.FileRequest(Request{Kind: "settings", Target: "settings:P2", Project: "P2", RequestedBy: "spiffa", Session: "default"})
	})
	if err != nil || filed.Project != "P2" {
		t.Errorf("a filed settings request = %+v, %v, want project P2", filed, err)
	}
	if err := exec(`INSERT INTO project_handles (handle, project, created) VALUES ('first', 'P1', '2026-01-04')`); err != nil {
		t.Errorf("an old handle of P1: %v", err)
	}

	rows, err := s.write.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		t.Fatal(err)
	}
	if rows.Next() {
		t.Error("PRAGMA foreign_key_check found rows after 00054")
	}
	if err := rows.Err(); err != nil {
		t.Error(err)
	}
	rows.Close()
	var fk int
	if err := s.write.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&fk); err != nil || fk != 1 {
		t.Errorf("foreign_keys on the writer %d, %v, want 1", fk, err)
	}
}

// The Spiffa principal is no agent a token can act as.
func TestCheckAgentRefusesSpiffa(t *testing.T) {
	if err := CheckAgent("spiffa"); err == nil {
		t.Error("CheckAgent(spiffa) = nil, want an error")
	}
}
