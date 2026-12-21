package server

import (
	"net/http"
	"testing"

	"github.com/spiffa/spiffa/internal/api"
)

// An agent sets an asset's category, and the list filters by it; a part's
// own is refused with the part words.
func TestCategoryRoute(t *testing.T) {
	s := newTestServer(t)
	s.publishImage("char-06")
	s.publishImage("char-06/head")
	s.publishImage("lamp")
	agent := s.agent("claude-code")

	var set api.CategorySet
	agent.json(http.MethodPut, "/api/assets/char-06/-/category", map[string]any{"category": "characters/heroes"}, http.StatusOK, &set)
	if set.Slug != "char-06" || set.Category != "characters/heroes" || set.AssetsFile != nil {
		t.Errorf("the set = %+v", set)
	}
	var list []api.AssetSummary
	s.json(http.MethodGet, "/api/assets?category=characters", nil, http.StatusOK, &list)
	got := map[string]string{}
	for _, a := range list {
		got[a.Slug] = a.Category
	}
	if len(got) != 2 || got["char-06"] != "characters/heroes" || got["char-06/head"] != "characters/heroes" {
		t.Errorf("the list in characters = %v", got)
	}
	const words = "char-06/head is a part: it shows char-06's category; set it on char-06"
	if msg := agent.errorOf(http.MethodPut, "/api/assets/char-06/head/-/category", map[string]any{"category": "characters/heads"}, http.StatusBadRequest); msg != words {
		t.Errorf("a part's set: %q, want %q", msg, words)
	}
}
