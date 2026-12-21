package server

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/spiffa/spiffa/internal/api"
)

// The owner saves and deletes an asset's views with PUT and DELETE
// /api/assets/<slug>/-/views/<key>, on either listener; the asset answer's
// meta carries them. An agent may not, and keys are 1 to 9.
func TestSavedViewsRoutes(t *testing.T) {
	s := newTestServer(t)
	s.publishImage("char-06")
	paired := s.device("203.0.113.7")
	paired.pair("Paired")
	view := map[string]any{"camera": map[string]any{"position": []float64{0, 1, 3}, "target": []float64{0, 1, 0}, "fov": 28, "projection": "perspective"},
		"view": map[string]any{"preset": "front"}}
	views := func() map[string]api.SavedView {
		t.Helper()
		var a api.AssetDetail
		s.json(http.MethodGet, "/api/assets/char-06", nil, http.StatusOK, &a)
		var meta struct {
			Views map[string]api.SavedView `json:"views"`
		}
		if err := json.Unmarshal(a.Meta, &meta); err != nil {
			t.Fatalf("the asset's meta %s: %v", a.Meta, err)
		}
		return meta.Views
	}
	if msg := s.agent("claude-code").errorOf(http.MethodPut, "/api/assets/char-06/-/views/3", view, http.StatusForbidden); msg != "only the owner can save views" {
		t.Errorf("an agent's save: %q", msg)
	}
	for _, key := range []string{"0", "10"} {
		if msg := s.errorOf(http.MethodPut, "/api/assets/char-06/-/views/"+key, view, http.StatusBadRequest); msg != "views are numbered 1 to 9" {
			t.Errorf("saving view %s: %q", key, msg)
		}
	}
	s.json(http.MethodPut, "/api/assets/char-06/-/views/3", view, http.StatusOK, nil)
	paired.json(http.MethodPut, "/api/assets/char-06/-/views/4", view, http.StatusOK, nil)
	if got := views(); len(got) != 2 || got["3"].Updated == "" || got["4"].Updated == "" {
		t.Errorf("after saves locally and remotely the views = %v", got)
	}
	if msg := s.agent("claude-code").errorOf(http.MethodDelete, "/api/assets/char-06/-/views/3", nil, http.StatusForbidden); msg != "only the owner can save views" {
		t.Errorf("an agent's delete: %q", msg)
	}
	s.json(http.MethodDelete, "/api/assets/char-06/-/views/3", nil, http.StatusOK, nil)
	if got := views(); len(got) != 1 || got["4"].Camera == nil {
		t.Errorf("after deleting 3 the views = %v, want 4 alone", got)
	}
}
