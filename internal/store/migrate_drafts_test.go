package store

import (
	"path/filepath"
	"slices"
	"testing"
)

// Migration 00055 names each stored draft's asset by its project in its key
// (ui-spec.md section 12): general:<slug>/<n> and new:<slug>/<n>… become
// general:<handle>:<slug>/<n> and new:<handle>:<slug>/<n>…, with '-' for an
// asset in no project, so two projects' assets of the same slug never share
// a draft. A draft goes to the asset its last save named (its asset_id);
// one with none goes to the asset of its key's slug that is not archived,
// else any, the one active last first. Its pictures go with it. A key that
// names no asset (reply:, edit:), one already named with its project and
// one whose slug no asset has stay as they are.
func TestMigration55NamesEachDraftsProject(t *testing.T) {
	ctx := t.Context()
	home := filepath.Join(t.TempDir(), "home")
	old, err := open(home, migrationsBefore(t, "00055"))
	if err != nil {
		t.Fatal(err)
	}
	seed := []string{
		`INSERT INTO projects (id, main, created, handle) VALUES ('P1', '/p1', '2026-01-01', 'garden'), ('P2', '/p2', '2026-01-01', 'harbor')`,
		`INSERT INTO assets (id, slug, kind, name, project, created, active) VALUES
			('G', 'lamp', 'model', 'Lamp', 'P1', '2026-01-01', '2026-01-03'),
			('H', 'lamp', 'model', 'Lamp', 'P2', '2026-01-01', '2026-01-02'),
			('N', 'char-06/head', 'model', 'Head', '', '2026-01-01', '2026-01-01'),
			('S', 'stool', 'model', 'Stool', 'P2', '2026-01-01', '2026-01-01'),
			('NS', 'stool', 'model', 'Stool', '', '2026-01-01', '2026-02-01')`,
		`UPDATE assets SET archived = '2026-02-02' WHERE id = 'NS'`,
		`INSERT INTO blobs (hash, size, mime, created) VALUES (X'00', 1, 'image/png', '2026-01-01')`,
		`INSERT INTO drafts (principal_id, key, asset_id, body, updated) VALUES
			('owner', 'general:lamp/1', 'H', 'harbor words', '2026-01-01'),
			('owner', 'new:lamp/2:pin:0b7d2c1e-8f43-4a7e-9a55-2f4f0c3c1a10', 'G', 'a garden pin', '2026-01-01'),
			('owner', 'new:lamp/1:0:new:4:src/a.js', 'G', 'a line', '2026-01-01'),
			('owner', 'general:char-06/head/12', 'N', 'no project words', '2026-01-01'),
			('owner', 'general:lamp/3', NULL, 'lost words', '2026-01-01'),
			('owner', 'general:stool/1', NULL, 'stool words', '2026-01-01'),
			('owner', 'general:gone/1', NULL, 'nobody''s', '2026-01-01'),
			('owner', 'reply:abc', 'G', 'a reply', '2026-01-01'),
			('owner', 'new:harbor:lamp/1:pin:5f0c1d2e-0000-4000-8000-000000000001', 'H', 'named already', '2026-01-01')`,
		`INSERT INTO draft_attachments (principal_id, key, blob_hash, role) VALUES ('owner', 'new:lamp/2:pin:0b7d2c1e-8f43-4a7e-9a55-2f4f0c3c1a10', X'00', 'preview')`,
	}
	for _, q := range seed {
		if _, err := old.write.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	keys := map[string]string{}
	rows, err := s.write.QueryContext(ctx, "SELECT key, body FROM drafts")
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var key, body string
		if err := rows.Scan(&key, &body); err != nil {
			t.Fatal(err)
		}
		keys[body] = key
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"harbor words":     "general:harbor:lamp/1",
		"a garden pin":     "new:garden:lamp/2:pin:0b7d2c1e-8f43-4a7e-9a55-2f4f0c3c1a10",
		"a line":           "new:garden:lamp/1:0:new:4:src/a.js",
		"no project words": "general:-:char-06/head/12",
		// no asset_id: the slug's asset active last (garden's lamp, harbor's stool), one not archived first (the
		// stool in no project is archived)
		"lost words":    "general:garden:lamp/3",
		"stool words":   "general:harbor:stool/1",
		"nobody's":      "general:gone/1",
		"a reply":       "reply:abc",
		"named already": "new:harbor:lamp/1:pin:5f0c1d2e-0000-4000-8000-000000000001",
	}
	for body, key := range want {
		if keys[body] != key {
			t.Errorf("the draft %q is under %q, want %q", body, keys[body], key)
		}
	}
	var assetOf string
	if err := s.write.QueryRowContext(ctx, "SELECT asset_id FROM drafts WHERE body = 'lost words'").Scan(&assetOf); err != nil || assetOf != "G" {
		t.Errorf("the draft with no asset is on %q, %v; want G, the asset its new key names", assetOf, err)
	}
	var attached []string
	rows, err = s.write.QueryContext(ctx, "SELECT key FROM draft_attachments")
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			t.Fatal(err)
		}
		attached = append(attached, key)
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(attached, []string{"new:garden:lamp/2:pin:0b7d2c1e-8f43-4a7e-9a55-2f4f0c3c1a10"}) {
		t.Errorf("the draft pictures' keys %q, want the pin's new key", attached)
	}
	// and the foreign keys still hold
	var broken int
	if err := s.write.QueryRowContext(ctx, "SELECT count(*) FROM pragma_foreign_key_check('draft_attachments')").Scan(&broken); err != nil || broken != 0 {
		t.Errorf("foreign key check of draft_attachments: %d rows, %v", broken, err)
	}
}
