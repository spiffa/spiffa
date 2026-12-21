package server

import (
	"net/http"
	"testing"

	"github.com/spiffa/spiffa/internal/api"
)

// The owner renames on the asset's rename route; an agent there is sent to
// ask, and its request goes through /api/requests.
func TestRenameRoute(t *testing.T) {
	s := newTestServer(t)
	agent := s.agent("claude-code")
	agent.publishImage("char-06")
	agent.publishImage("char-06/head")

	if msg := agent.errorOf(http.MethodPost, "/api/assets/char-06/-/rename", map[string]any{"to": "char-07"}, http.StatusForbidden); msg !=
		"agents ask: spiffa rename files a request for the owner" {
		t.Errorf("the agent's rename: %q", msg)
	}
	var asked api.Request
	agent.json(http.MethodPost, "/api/requests", map[string]any{"kind": "rename", "asset": "char-06", "to": "char-07"}, http.StatusCreated, &asked)
	if asked.Status != "pending" || asked.What != "rename char-06 to char-07" {
		t.Errorf("the agent's rename request = %+v", asked)
	}

	var renamed api.Renamed
	s.json(http.MethodPost, "/api/assets/char-06/-/rename", map[string]any{"to": "char-08"}, http.StatusOK, &renamed)
	if renamed.Slug != "char-08" || renamed.From != "char-06" || len(renamed.Parts) != 1 || renamed.Parts[0] != (api.SlugMove{From: "char-06/head", To: "char-08/head"}) {
		t.Errorf("the owner's rename = %+v", renamed)
	}
	if msg := s.errorOf(http.MethodPost, "/api/assets/char-08/-/rename", map[string]any{"to": "char-08"}, http.StatusBadRequest); msg !=
		"char-08 has that slug already" {
		t.Errorf("a rename to the slug it has: %q", msg)
	}
	var detail api.AssetDetail
	s.json(http.MethodGet, "/api/assets/char-06", nil, http.StatusOK, &detail)
	if detail.Slug != "char-08" || detail.RenamedFrom != "char-06" {
		t.Errorf("GET /api/assets/char-06 = slug %q, renamed from %q", detail.Slug, detail.RenamedFrom)
	}
}

// The page's address of an old slug of an asset in no project leads to the
// asset's slug now, its version and query kept; an unknown slug is the 404
// page.
func TestPageRedirectKeepsQuery(t *testing.T) {
	s := newTestServer(t)
	for range 3 {
		s.publishImage("char-06")
	}
	s.publishImage("char-06/head")
	var renamed api.Renamed
	s.json(http.MethodPost, "/api/assets/char-06/-/rename", map[string]any{"to": "char-07"}, http.StatusOK, &renamed)

	for path, want := range map[string]string{
		"/a/char-06/v/3?vs=2":     "/p/-/a/char-07/v/3?vs=2",
		"/a/char-06":              "/p/-/a/char-07",
		"/a/char-06/":             "/p/-/a/char-07",
		"/a/char-06/head":         "/p/-/a/char-07/head",
		"/a/char-06/head/v/1":     "/p/-/a/char-07/head/v/1",
		"/p/-/a/char-06/v/3?vs=2": "/p/-/a/char-07/v/3?vs=2",
	} {
		res, body := sendWith(t, noRedirects, s.request(http.MethodGet, path, nil))
		if res.StatusCode != http.StatusPermanentRedirect || res.Header.Get("Location") != want {
			t.Errorf("GET %s = %d to %q, want 308 to %s (%s)", path, res.StatusCode, res.Header.Get("Location"), want, body)
		}
	}
	for path, want := range map[string]string{"/a/char-07/v/3?vs=2": "/p/-/a/char-07/v/3?vs=2", "/a/char-07/head": "/p/-/a/char-07/head"} {
		res, body := sendWith(t, noRedirects, s.request(http.MethodGet, path, nil))
		if res.StatusCode != http.StatusFound || res.Header.Get("Location") != want {
			t.Errorf("GET %s = %d to %q, want 302 to %s (%s)", path, res.StatusCode, res.Header.Get("Location"), want, body)
		}
	}
	for _, path := range []string{"/p/-/a/char-07/v/3?vs=2", "/p/-/a/char-07/head"} {
		if res, body := sendWith(t, noRedirects, s.request(http.MethodGet, path, nil)); res.StatusCode != http.StatusOK {
			t.Errorf("GET %s = %d %s, want the page", path, res.StatusCode, body)
		}
	}
	for _, path := range []string{"/a/nope", "/a/nope/v/2"} {
		if res, _ := sendWith(t, noRedirects, s.request(http.MethodGet, path, nil)); res.StatusCode != http.StatusNotFound {
			t.Errorf("GET %s = %d, want the 404 page", path, res.StatusCode)
		}
	}
}
