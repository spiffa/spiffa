package service_test

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
)

// The owner saves views 1 to 9 of an asset, kept in its meta's views beside
// its other keys, each with the time it was saved; the asset answer carries
// them there and nowhere else. An agent may not save or delete one.
func TestSavedViewsOwnerOnly(t *testing.T) {
	svc, _ := newService(t)
	ctx := t.Context()
	publishImage(t, svc, "char-06", "")
	if err := svc.SetAssetProfile(ctx, owner, "", "char-06", new("three")); err != nil {
		t.Fatal(err)
	}
	view := api.SavedView{
		Camera: json.RawMessage(`{"position":[0,1.5,3],"target":[0,1,0],"fov":28,"projection":"perspective"}`),
		View:   json.RawMessage(`{"preset":"throat","xray":true,"role":"model","pose":{"clip":"wave","time":0.5,"shapes":"rules"}}`),
	}
	meta := func() map[string]json.RawMessage {
		t.Helper()
		raw, err := json.Marshal(getAsset(t, svc, "char-06"))
		if err != nil {
			t.Fatal(err)
		}
		var answer map[string]json.RawMessage
		if err := json.Unmarshal(raw, &answer); err != nil {
			t.Fatal(err)
		}
		if _, has := answer["views"]; has {
			t.Errorf("the asset answer has its own views field: %s", raw)
		}
		var m map[string]json.RawMessage
		if err := json.Unmarshal(answer["meta"], &m); err != nil {
			t.Fatalf("the asset's meta %s: %v", answer["meta"], err)
		}
		return m
	}
	saved := func() map[string]api.SavedView {
		t.Helper()
		var views map[string]api.SavedView
		if raw, has := meta()["views"]; has {
			if err := json.Unmarshal(raw, &views); err != nil {
				t.Fatalf("the asset's views %s: %v", raw, err)
			}
		}
		return views
	}

	if err := svc.SaveView(ctx, agent, "", "char-06", "3", view); !errors.Is(err, service.ErrForbidden) || err.Error() != "only the owner can save views" {
		t.Errorf("an agent's save: %v", err)
	}
	if err := svc.DeleteView(ctx, agent, "", "char-06", "3"); !errors.Is(err, service.ErrForbidden) || err.Error() != "only the owner can save views" {
		t.Errorf("an agent's delete: %v", err)
	}
	for _, key := range []string{"0", "10", "a", ""} {
		if err := svc.SaveView(ctx, owner, "", "char-06", key, view); !errors.Is(err, store.ErrInvalid) || err.Error() != "views are numbered 1 to 9" {
			t.Errorf("saving view %q: %v", key, err)
		}
	}
	if err := svc.SaveView(ctx, owner, "", "char-06", "3", api.SavedView{View: view.View}); !errors.Is(err, store.ErrInvalid) || err.Error() != "a saved view needs its camera" {
		t.Errorf("a view without a camera: %v", err)
	}
	if err := svc.SaveView(ctx, owner, "", "char-06", "3", api.SavedView{Camera: json.RawMessage(`[1,2]`)}); !errors.Is(err, store.ErrInvalid) || err.Error() != "a saved view needs its camera" {
		t.Errorf("a camera that is not an object: %v", err)
	}
	if err := svc.SaveView(ctx, owner, "", "char-06", "3", api.SavedView{Camera: view.Camera, View: json.RawMessage(`"throat"`)}); !errors.Is(err, store.ErrInvalid) || err.Error() != "a saved view's view is an object" {
		t.Errorf("a view that is not an object: %v", err)
	}
	if err := svc.SaveView(ctx, owner, "", "nope", "3", view); !errors.Is(err, store.ErrNotFound) || err.Error() != "no asset nope" {
		t.Errorf("an unknown asset: %v", err)
	}
	if views := saved(); len(views) != 0 {
		t.Fatalf("after the refusals the asset has views %v", views)
	}

	if err := svc.SaveView(ctx, owner, "", "char-06", "3", view); err != nil {
		t.Fatal(err)
	}
	if err := svc.SaveView(ctx, owner, "", "char-06", "5", api.SavedView{Camera: view.Camera, View: json.RawMessage(`null`), Updated: "2000-01-01T00:00:00.000Z"}); err != nil {
		t.Fatal(err)
	}
	views := saved()
	three, five := views["3"], views["5"]
	if len(views) != 2 || string(three.Camera) != string(view.Camera) || string(three.View) != string(view.View) {
		t.Errorf("the saved views = %v, want 3 as saved and 5", views)
	}
	if len(three.Updated) != len("2006-01-02T15:04:05.000Z") || five.Updated == "2000-01-01T00:00:00.000Z" || five.View != nil {
		t.Errorf("view 3 updated %q, view 5 %+v: want the time each was saved, and 5 without a view", three.Updated, five)
	}
	if profile := string(meta()["profile"]); profile != `"three"` {
		t.Errorf("the saves left the profile at %s", profile)
	}

	if err := svc.DeleteView(ctx, owner, "", "char-06", "3"); err != nil {
		t.Fatal(err)
	}
	if err := svc.DeleteView(ctx, owner, "", "char-06", "8"); err != nil {
		t.Errorf("deleting a view that is not set: %v", err)
	}
	if err := svc.DeleteView(ctx, owner, "", "char-06", "10"); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("deleting view 10: %v", err)
	}
	if views := saved(); len(views) != 1 || views["5"].Camera == nil {
		t.Errorf("after deleting 3 the views = %v, want 5 alone", views)
	}
	if profile := string(meta()["profile"]); profile != `"three"` {
		t.Errorf("the delete left the profile at %s", profile)
	}
}
