package store

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
)

// 00053 keeps every request as it was, lets adopt requests be filed, and
// starts with no pending change.
func TestMigration00053KeepsRequestsAndAddsPending(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	s, err := open(home, migrationsBefore(t, "00053"))
	if err != nil {
		t.Fatal(err)
	}
	a := oldAsset(t, s, Asset{Slug: "char-06", Kind: "image", Name: "Hero 06"})
	mustExec(t, s, `INSERT INTO requests (id, kind, target, asset_id, input, reason, status, requested_by, session, created)
		VALUES ('r1', 'rename', ?, ?, '{"to":"char-07"}', 'tidy', 'pending', 'claude-code', 's1', '2026-12-10T10:00:00.000Z')`,
		"rename:"+a.ID, a.ID)
	adopt := func(tx *Tx) (Request, error) {
		return tx.FileRequest(Request{Kind: "adopt", Target: "adopt:/p/.git", RequestedBy: "claude-code"})
	}
	if _, err := write(t, s, adopt); err == nil {
		t.Error("an adopt request was filed before 00053")
	}
	s.Close()

	s, err = Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := s.Request(t.Context(), "r1")
	if err != nil || got.Kind != "rename" || got.AssetSlug != "char-06" || got.Reason != "tidy" || got.Status != "pending" || got.Session != "s1" {
		t.Errorf("the request after 00053 = %+v, %v", got, err)
	}
	if r, err := write(t, s, adopt); err != nil || r.Kind != "adopt" {
		t.Errorf("an adopt request after 00053 = %+v, %v", r, err)
	}
	if list, err := s.PendingEntries(t.Context(), "/p/.git"); err != nil || len(list) != 0 {
		t.Errorf("the pending changes after 00053 = %+v, %v; want none", list, err)
	}
}

// A pending change is recorded, read back, replaced in place, and removed.
func TestPendingEntryRoundTrip(t *testing.T) {
	s := openTest(t)
	ensureProject(t, s, Project{ID: "/p/.git", Main: "/p"})
	held := PendingEntry{Project: "/p/.git", EntryID: "e1", Op: "set", Entry: json.RawMessage(`{"id":"e1","status":"accepted"}`),
		Fields: []string{"status", "version"}, Base: json.RawMessage(`{"id":"e1","status":"wip"}`), Why: "approval", HeldBy: "owner"}
	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.PutPendingEntry(held) }); err != nil {
		t.Fatal(err)
	}
	list, err := s.PendingEntries(t.Context(), "/p/.git")
	if err != nil || len(list) != 1 {
		t.Fatalf("PendingEntries = %+v, %v", list, err)
	}
	got := list[0]
	if got.Op != "set" || string(got.Entry) != string(held.Entry) || !reflect.DeepEqual(got.Fields, held.Fields) || string(got.Base) != string(held.Base) ||
		got.Picture != nil || got.Why != "approval" || got.HeldBy != "owner" || got.Created == "" || got.Updated == "" || got.Picked != "" {
		t.Errorf("the pending change read back = %+v", got)
	}
	got.Why, got.Picked, got.PickedBy, got.PickedFolder = "category", "2026-12-13T10:00:00.000Z", "claude-code", "/p-wt"
	got.Picture = json.RawMessage(`{"path":"a.png","hash":"ab"}`)
	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.PutPendingEntry(got) }); err != nil {
		t.Fatal(err)
	}
	again := must(t, s, func(tx *Tx) (PendingEntry, error) { return tx.PendingEntry("/p/.git", "e1") })
	if again.Why != "category" || again.PickedBy != "claude-code" || again.PickedFolder != "/p-wt" || string(again.Picture) != string(got.Picture) {
		t.Errorf("the pending change replaced = %+v", again)
	}
	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.DeletePendingEntry("/p/.git", "e1") }); err != nil {
		t.Fatal(err)
	}
	if _, err := write(t, s, func(tx *Tx) (PendingEntry, error) { return tx.PendingEntry("/p/.git", "e1") }); !errors.Is(err, ErrNotFound) {
		t.Errorf("the pending change after its delete: %v, want ErrNotFound", err)
	}
	if err := s.Write(t.Context(), func(tx *Tx) error {
		return tx.PutPendingEntry(PendingEntry{Project: "/p/.git", EntryID: "e2", Op: "move"})
	}); !errors.Is(err, ErrInvalid) {
		t.Errorf("an op move: %v, want ErrInvalid", err)
	}
}
