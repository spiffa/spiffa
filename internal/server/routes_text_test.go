package server

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/gittest"
)

// A text's source is answered from its blob or from git, as text with its
// key as ETag, kept by the browser; one over 2 MB is refused.
func TestTextRouteFromBlobAndGit(t *testing.T) {
	s := newTestServer(t)
	dir := t.TempDir()
	for name, data := range map[string]string{"notes.md": "# Notes\n", "run.log": "line\n", "big.txt": strings.Repeat("x", 2<<20+1)} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	body := map[string]any{"kind": "text", "files": []map[string]string{
		{"path": filepath.Join(dir, "notes.md"), "role": "text"}, {"path": filepath.Join(dir, "run.log"), "role": "attachment"},
		{"path": filepath.Join(dir, "big.txt"), "role": "text"}}}
	s.json(http.MethodPost, "/api/assets/notes/-/versions", body, http.StatusCreated, &api.VersionDetail{})

	r := gittest.New(t)
	commit := r.Commit("docs/plan.md", "# Plan\n", "plan")
	var v api.VersionDetail
	s.json(http.MethodPost, "/api/assets/plan/-/versions", map[string]any{"git": map[string]string{"path": filepath.Join(r.Dir, "docs", "plan.md")}},
		http.StatusCreated, &v)
	if v.Number != 1 || v.Note != "plan" {
		t.Fatalf("registering the plan = v%d %q", v.Number, v.Note)
	}

	sum := sha256.Sum256([]byte("# Notes\n"))
	for path, want := range map[string]struct{ mime, etag, body string }{
		"/api/assets/notes/-/versions/1/text?name=notes.md":                {"text/markdown; charset=utf-8", hex.EncodeToString(sum[:]), "# Notes\n"},
		"/api/assets/notes/-/versions/1/text?role=attachment&name=run.log": {"text/plain; charset=utf-8", "", "line\n"},
		"/api/assets/plan/-/versions/1/text?role=text&name=plan.md":        {"text/markdown; charset=utf-8", commit + ":docs/plan.md", "# Plan\n"},
	} {
		res, data := s.do(http.MethodGet, path, nil)
		h := res.Header
		if res.StatusCode != http.StatusOK || h.Get("Content-Type") != want.mime || string(data) != want.body ||
			h.Get("Cache-Control") != "private, max-age=31536000, immutable" || h.Get("X-Content-Type-Options") != "nosniff" ||
			want.etag != "" && h.Get("ETag") != `"`+want.etag+`"` {
			t.Errorf("GET %s = %d %q, %v", path, res.StatusCode, data, h)
		}
		req := newRequest(t, http.MethodGet, s.ts.URL+path, nil)
		req.Host = s.cfg.HostPort()
		req.Header.Set("If-None-Match", h.Get("ETag"))
		if again, _ := s.send(req); again.StatusCode != http.StatusNotModified {
			t.Errorf("GET %s with its ETag = %d, want 304", path, again.StatusCode)
		}
	}
	if got := s.errorOf(http.MethodGet, "/api/assets/notes/-/versions/1/text?name=big.txt", nil, http.StatusRequestEntityTooLarge); got != "over 2 MB: download it" {
		t.Errorf("a text over 2 MB: %q", got)
	}
	if got := s.errorOf(http.MethodGet, "/api/assets/notes/-/versions/1/text?name=nope.md", nil, http.StatusBadRequest); !strings.Contains(got, "nope.md") {
		t.Errorf("no such file: %q", got)
	}
}

// A code review's markdown file is answered by its item, path and side: at
// the item's head for new, where it left its base for old, keyed by commit
// and path.
func TestItemFileRoute(t *testing.T) {
	s := newTestServer(t)
	r := gittest.New(t)
	base := r.Commit("docs/plan.md", "# Plan\n\nOld words.\n", "plan")
	r.Git("checkout", "-q", "-b", "feat")
	head := r.Commit("docs/plan.md", "# Plan\n\nNew words.\n", "reword")
	slug := s.openCode(r.Dir, item("main", "feat")).Slug

	for side, want := range map[string]struct{ etag, body string }{
		"new": {head + ":docs/plan.md", "# Plan\n\nNew words.\n"},
		"old": {base + ":docs/plan.md", "# Plan\n\nOld words.\n"},
	} {
		path := "/api/assets/" + slug + "/-/versions/1/items/0/file?path=docs/plan.md&side=" + side
		res, data := s.do(http.MethodGet, path, nil)
		h := res.Header
		if res.StatusCode != http.StatusOK || h.Get("Content-Type") != "text/markdown; charset=utf-8" || string(data) != want.body ||
			h.Get("ETag") != `"`+want.etag+`"` || h.Get("Cache-Control") != "private, max-age=31536000, immutable" {
			t.Errorf("GET %s = %d %q, %v", path, res.StatusCode, data, h)
		}
	}
	for path, want := range map[string]string{
		"/api/assets/" + slug + "/-/versions/1/items/0/file?path=docs/gone.md&side=new":  "docs/gone.md",
		"/api/assets/" + slug + "/-/versions/1/items/2/file?path=docs/plan.md&side=new":  "item 2",
		"/api/assets/" + slug + "/-/versions/1/items/0/file?path=docs/plan.md&side=left": "side",
		"/api/assets/" + slug + "/-/versions/1/items/x/file?path=docs/plan.md&side=new":  "item",
	} {
		if got := s.errorOf(http.MethodGet, path, nil, http.StatusBadRequest); !strings.Contains(got, want) {
			t.Errorf("GET %s: %q, want it to name %s", path, got, want)
		}
	}
}
