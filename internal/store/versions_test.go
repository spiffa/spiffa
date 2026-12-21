package store

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

// 00050 gives versions their LOD levels: none on the versions before it.
// A version's levels are added with it, and SetVersionLOD changes them
// with one version.lod event that says what they were and became.
func TestVersionLOD(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	s, err := open(home, migrationsBefore(t, "00050"))
	if err != nil {
		t.Fatal(err)
	}
	a := oldAsset(t, s, Asset{Slug: "bodies", Kind: "model", Name: "Bodies"})
	// a version as the code before 00050 wrote it
	mustExec(t, s, `INSERT INTO versions (id, asset_id, number, author_id, created) VALUES ('v1', ?, 1, 'claude-code', '2026-12-12T10:00:00.000Z')`, a.ID)
	old := Version{ID: "v1"}
	s.Close()

	s, err = Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := t.Context()
	if got, err := s.VersionByID(ctx, old.ID); err != nil || got.LOD != nil {
		t.Fatalf("a version from before 00050: lod %s, %v; want none", got.LOD, err)
	}

	levels := json.RawMessage(`{"levels":[{"key":"model","file":"model"}]}`)
	added := mustVersion(t, s, Version{AssetID: a.ID, AuthorID: "claude-code", LOD: levels})
	if got, err := s.VersionByNumber(ctx, a.ID, added.Number); err != nil || string(got.LOD) != string(levels) {
		t.Errorf("a version added with levels: lod %s, %v", got.LOD, err)
	}

	if err := s.SetVersionLOD(ctx, old.ID, levels, "owner"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetVersionLOD(ctx, old.ID, nil, "owner"); err != nil {
		t.Fatal(err)
	}
	if got, err := s.VersionByID(ctx, old.ID); err != nil || got.LOD != nil {
		t.Errorf("after the levels are cleared: lod %s, %v", got.LOD, err)
	}
	events, err := s.EventsAfter(ctx, 0, Scope{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	var payloads []json.RawMessage
	for _, e := range events {
		if e.Type == "version.lod" && e.VersionID == old.ID && e.AssetID == a.ID && e.ActorID == "owner" {
			payloads = append(payloads, e.Payload)
		}
	}
	want := []string{`{"before":null,"after":` + string(levels) + `}`, `{"before":` + string(levels) + `,"after":null}`}
	if len(payloads) != 2 || !jsonSame(t, payloads[0], want[0]) || !jsonSame(t, payloads[1], want[1]) {
		t.Errorf("version.lod payloads = %s, want %q", payloads, want)
	}

	if err := s.SetVersionLOD(ctx, old.ID, json.RawMessage(`{"levels":`), "owner"); err == nil {
		t.Error("levels that are not JSON were written")
	}
}
