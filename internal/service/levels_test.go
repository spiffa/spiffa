package service_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/lod"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
)

// bodiesFile is a copy of fixtures.mjs's bodies.glb in a folder agents may
// publish from: body, body_far and wheel_a … wheel_d.
func bodiesFile(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(fixture(t, "bodies.glb"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "bodies.glb")
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func from(m float64) *float64 { return &m }

// bodyLevels are Model (body and the wheels) and Far (body_far and the
// wheels, from 14 m) on the model file.
func bodyLevels() []lod.Level {
	return []lod.Level{
		{Key: "model", File: "model", Nodes: []string{"body", "wheel_*"}},
		{Key: "lod:far", File: "model", Nodes: []string{"body_far", "wheel_*"}, From: from(14)},
	}
}

// publishBodies publishes a version of the model asset bodies, by who,
// with levels when given.
func publishBodies(t *testing.T, svc *service.Service, who service.Who, levels []lod.Level) api.VersionDetail {
	t.Helper()
	return publish(t, svc, who, "bodies", service.PublishInput{Kind: "model", LOD: levels,
		Files: []service.FileInput{{Path: bodiesFile(t), Role: "model"}}})
}

func levelsOf(t *testing.T, svc *service.Service, n int) api.Levels {
	t.Helper()
	set, err := svc.Levels(t.Context(), "", "bodies", n)
	if err != nil {
		t.Fatal(err)
	}
	return set
}

// keys are the keys of levels, in order.
func keys(set api.Levels) []string {
	var out []string
	for _, l := range set.Levels {
		out = append(out, l.Key)
	}
	return out
}

// level is the level of set with key; it fails the test when there is none.
func level(t *testing.T, set api.Levels, key string) api.Level {
	t.Helper()
	i := slices.IndexFunc(set.Levels, func(l api.Level) bool { return l.Key == key })
	if i < 0 {
		t.Fatalf("no level %s among %v", key, keys(set))
	}
	return set.Levels[i]
}

// lodEvents are the version.lod events in st's log.
func lodEvents(t *testing.T, st *store.Store) []store.Event {
	t.Helper()
	events, err := st.EventsAfter(t.Context(), 0, store.Scope{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	return slices.DeleteFunc(events, func(e store.Event) bool { return e.Type != "version.lod" })
}

// Levels registered at publish are the version's; a publish whose levels
// Check refuses, or that gives levels to an asset of another kind, makes
// no version.
func TestPublishWithLevels(t *testing.T) {
	svc, _ := newService(t)
	v := publishBodies(t, svc, agent, bodyLevels())
	if v.LOD == nil || v.LOD.Source != "registered" {
		t.Fatalf("the published version's lod = %+v, want registered", v.LOD)
	}
	set := levelsOf(t, svc, 1)
	if set.Source != "registered" || !slices.Equal(keys(set), []string{"model", "lod:far"}) {
		t.Fatalf("Levels = %s %v, want registered model, lod:far", set.Source, keys(set))
	}
	if far := level(t, set, "lod:far"); far.From == nil || *far.From != 14 ||
		!slices.Equal(far.Paths, []string{"body_far", "wheel_a", "wheel_b", "wheel_c", "wheel_d"}) {
		t.Errorf("lod:far = %+v, want from 14 and body_far with the wheels", far)
	}

	nothing := bodyLevels()
	nothing[1].Nodes = []string{"hull_far"}
	_, err := svc.Publish(t.Context(), agent, "", "bodies", service.PublishInput{LOD: nothing,
		Files: []service.FileInput{{Path: bodiesFile(t), Role: "model"}}})
	if !errors.Is(err, store.ErrInvalid) || err.Error() != "level lod:far: pattern hull_far matches no node of model" {
		t.Errorf("a pattern that matches nothing: %v", err)
	}
	if got := getAsset(t, svc, "bodies").Versions; len(got) != 1 {
		t.Errorf("after the refusal the asset has %d versions, want 1", len(got))
	}

	_, err = svc.Publish(t.Context(), agent, "", "poster", service.PublishInput{Kind: "image", LOD: bodyLevels(),
		Files: []service.FileInput{{Path: writeFile(t, t.TempDir(), "poster.png", "png"), Role: "image"}}})
	if !errors.Is(err, store.ErrInvalid) || err.Error() != "levels are for model versions" {
		t.Errorf("levels on an image: %v", err)
	}
}

// A version with no levels registered has the ones Spiffa detects.
func TestLevelsDetectedWhenNoneRegistered(t *testing.T) {
	svc, _ := newService(t)
	v := publishBodies(t, svc, agent, nil)
	set := levelsOf(t, svc, 1)
	if set.Source != "detected" || !slices.Equal(keys(set), []string{"model", "lod:far"}) {
		t.Fatalf("Levels = %s %v, want detected model, lod:far", set.Source, keys(set))
	}
	if v.LOD == nil || v.LOD.Source != "detected" || v.LOD.Warnings == nil {
		t.Errorf("the version's lod = %+v, want detected, with warnings []", v.LOD)
	}
	if got, err := svc.GetVersion(t.Context(), "", "bodies", 1); err != nil || got.LOD == nil || got.LOD.Source != "detected" {
		t.Errorf("GetVersion's lod = %+v, %v", got.LOD, err)
	}
}

// The version's author and the owner, locally or on a paired device,
// change its levels, each change one version.lod event on the version;
// anyone else is refused, and records none.
func TestSetLevelsWho(t *testing.T) {
	svc, st := newService(t)
	publishBodies(t, svc, agent, nil)
	ctx := t.Context()
	// onV1 tells whether an event is on v1 of bodies
	onV1 := func(e store.Event) bool { return e.AssetSlug == "bodies" && e.VersionNumber == 1 }

	if _, err := svc.SetLevels(ctx, agent, "", "bodies", 1, service.LevelsChange{Levels: bodyLevels()}); err != nil {
		t.Fatalf("the author's change: %v", err)
	}
	if got := lodEvents(t, st); len(got) != 1 || !onV1(got[0]) || got[0].ActorID != agent.Principal.ID {
		t.Fatalf("after the author's change, version.lod events = %+v", got)
	}
	var payload struct {
		Before json.RawMessage `json:"before"`
		After  struct {
			Levels []lod.Level `json:"levels"`
		} `json:"after"`
	}
	if err := json.Unmarshal(lodEvents(t, st)[0].Payload, &payload); err != nil || string(payload.Before) != "null" || len(payload.After.Levels) != 2 {
		t.Errorf("the event's payload = %s (%v), want before null and the two levels after", lodEvents(t, st)[0].Payload, err)
	}

	_, err := svc.SetLevels(ctx, codex, "", "bodies", 1, service.LevelsChange{Clear: true})
	if !errors.Is(err, service.ErrForbidden) || err.Error() != "only the owner or the version's author can change its levels" {
		t.Errorf("another agent's change: %v", err)
	}
	if got := lodEvents(t, st); len(got) != 1 {
		t.Errorf("a refused change recorded an event: %d version.lod events", len(got))
	}

	paired := service.Who{Principal: owner.Principal, DeviceID: "paired"}
	set, err := svc.SetLevels(ctx, paired, "", "bodies", 1, service.LevelsChange{Clear: true})
	if err != nil || set.Source != "detected" {
		t.Fatalf("the owner's change on a paired device: %+v, %v", set, err)
	}
	if got := lodEvents(t, st); len(got) != 2 || !onV1(got[1]) || got[1].ActorID != "owner" {
		t.Errorf("after the owner's change, version.lod events = %+v", got)
	}
}

// Keep registers the detected levels; from registers the levels shown with
// the start of a level; clear goes back to the detected ones. A change
// gives exactly one of them.
func TestKeepDetected(t *testing.T) {
	svc, _ := newService(t)
	publishBodies(t, svc, agent, nil)
	ctx := t.Context()

	set, err := svc.SetLevels(ctx, owner, "", "bodies", 1, service.LevelsChange{Keep: "detected"})
	if err != nil || set.Source != "registered" || !slices.Equal(keys(set), []string{"model", "lod:far"}) {
		t.Fatalf("Keep: %s %v, %v", set.Source, keys(set), err)
	}
	if far := level(t, set, "lod:far"); !slices.Equal(far.Nodes, []string{"body_far"}) || far.From != nil {
		t.Errorf("the kept lod:far = %+v, want body_far, with no from", far)
	}

	publishBodies(t, svc, agent, nil)
	set, err = svc.SetLevels(ctx, owner, "", "bodies", 2, service.LevelsChange{From: map[string]float64{"lod:far": 14}})
	if err != nil || set.Source != "registered" {
		t.Fatalf("From on detected levels: %+v, %v", set, err)
	}
	if far := level(t, set, "lod:far"); far.From == nil || *far.From != 14 {
		t.Errorf("lod:far after From = %+v, want from 14", far)
	}
	if _, err := svc.SetLevels(ctx, owner, "", "bodies", 2, service.LevelsChange{From: map[string]float64{"lod:mid": 7}}); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("From of a level the version lacks: %v", err)
	}

	set, err = svc.SetLevels(ctx, owner, "", "bodies", 2, service.LevelsChange{Clear: true})
	if err != nil || set.Source != "detected" {
		t.Errorf("Clear: %+v, %v", set, err)
	}

	for name, ch := range map[string]service.LevelsChange{
		"none": {},
		"two":  {Clear: true, Keep: "detected"},
	} {
		if _, err := svc.SetLevels(ctx, owner, "", "bodies", 2, ch); !errors.Is(err, store.ErrInvalid) {
			t.Errorf("a change of %s: %v", name, err)
		}
	}
}

// A pin made on a level that a change then removes keeps its level: the
// page shows it on every level of its file.
func TestPinOfRemovedLevelShowsOnItsFile(t *testing.T) {
	svc := newDeriving(t, "20971520").svc // a pin asks for the stats
	publishBodies(t, svc, agent, bodyLevels())
	ctx := t.Context()
	anchor := `{"kind": "model", "pin": ` + hit(map[string]any{"node": "body_far", "mesh": "body_far"}) + `, ` + testCamera +
		`, "view": {"role": "model", "level": "lod:far"}}`
	th, err := svc.NewThread(ctx, owner, "", "bodies", service.NewThreadInput{Version: 1, FileRole: "model", Anchor: json.RawMessage(anchor), Body: "a dent"})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := svc.SetLevels(ctx, agent, "", "bodies", 1, service.LevelsChange{Levels: bodyLevels()[:1]}); err != nil {
		t.Fatal(err)
	}
	got, err := svc.Thread(ctx, th.ID)
	if err != nil {
		t.Fatal(err)
	}
	var a struct {
		View struct {
			Level string `json:"level"`
		} `json:"view"`
	}
	if err := json.Unmarshal(got.Anchor, &a); err != nil || a.View.Level != "lod:far" {
		t.Errorf("the thread's anchor = %s, want view.level lod:far", got.Anchor)
	}
	if set := levelsOf(t, svc, 1); slices.Contains(keys(set), "lod:far") {
		t.Errorf("Levels still lists lod:far: %v", keys(set))
	}
}
