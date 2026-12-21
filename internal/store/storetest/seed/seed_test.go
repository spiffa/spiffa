package main

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/store"
	"github.com/spiffa/spiffa/internal/testenv"
)

// writeSpec writes a spec and the files it names into a folder of its own and
// answers the spec's path.
func writeSpec(t *testing.T, text string, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(dir, "spec.json")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

const missingReason = "not found when it was imported"

// A spec with a missing file, a withdrawn version with a verdict and an
// unread imported thread reads back through the store as it was written.
func TestSeedReadsBack(t *testing.T) {
	t.Parallel()
	const box = "glTF box"
	path := writeSpec(t, `{"assets": [{"slug": "crate", "kind": "model", "name": "Crate", "project": "/repo/.git", "versions": [
		{"source": {"tool": "viewer-import"}, "files": [{"role": "model", "name": "crate.glb", "missing": "`+missingReason+`"}]},
		{"label": "lit", "files": [{"role": "model", "path": "models/box.glb"}, {"role": "lod:far", "name": "far.glb", "path": "models/box.glb"}],
			"threads": [{"body": "The lid is too dark.", "imported": true, "unread": true},
				{"body": "Fixed now.", "fileRole": "model", "resolved": true}]},
		{"withdrawn": true, "verdicts": ["approved"], "files": [{"role": "model", "path": "models/box.glb"}]}
	]}]}`, map[string]string{"models/box.glb": box})
	home := filepath.Join(t.TempDir(), "home")
	if err := seed(t.Context(), home, path); err != nil {
		t.Fatal(err)
	}

	s, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := t.Context()
	a, err := s.AssetBySlug(ctx, "", "crate")
	if err != nil {
		t.Fatal(err)
	}
	if a.Kind != "model" || a.Name != "Crate" || a.Project != "/repo/.git" {
		t.Errorf("the asset %+v, want the model Crate in /repo/.git", a)
	}
	versions, err := s.Versions(ctx, a.ID)
	if err != nil || len(versions) != 3 {
		t.Fatalf("the versions %+v (%v), want 3", versions, err)
	}
	v3, v2, v1 := versions[0], versions[1], versions[2]
	var source struct{ Tool string }
	if err := json.Unmarshal(v1.Source, &source); err != nil {
		t.Fatal(err)
	}
	if source.Tool != store.ImportTool || v2.Label != "lit" || v3.Withdrawn == "" || v1.Withdrawn != "" || v2.Withdrawn != "" {
		t.Errorf("v1's source %s, v2's label %q, withdrawn v1 %q v2 %q v3 %q; want the import's source, lit, and v3 alone withdrawn",
			v1.Source, v2.Label, v1.Withdrawn, v2.Withdrawn, v3.Withdrawn)
	}

	sum := sha256.Sum256([]byte(box))
	hash := hex.EncodeToString(sum[:])
	files := func(v store.Version) string {
		list, err := s.Files(ctx, v.ID)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, f := range list {
			out = append(out, f.Role+" "+f.Name+" "+cmp.Or(f.Hash, "missing: "+f.Missing))
		}
		return strings.Join(out, " | ")
	}
	for _, c := range []struct {
		v    store.Version
		want string
	}{
		{v1, "model crate.glb missing: " + missingReason},
		{v2, "model box.glb " + hash + " | lod:far far.glb " + hash},
		{v3, "model box.glb " + hash},
	} {
		if got := files(c.v); got != c.want {
			t.Errorf("v%d's files: %q, want %q", c.v.Number, got, c.want)
		}
	}

	verdicts, err := s.Verdicts(ctx, a.ID)
	if err != nil || len(verdicts) != 1 || verdicts[0].VersionID != v3.ID || verdicts[0].Value != "approved" || verdicts[0].ReviewerID != store.OwnerID {
		t.Errorf("the verdicts %+v (%v), want the owner's approval of v3", verdicts, err)
	}

	threads, err := s.Threads(ctx, store.ThreadQuery{AssetID: a.ID})
	if err != nil || len(threads) != 2 {
		t.Fatalf("the threads %+v (%v), want 2", threads, err)
	}
	byBody := map[string]store.Thread{}
	for _, th := range threads {
		if th.VersionID != v2.ID || th.CreatedBy != store.OwnerID {
			t.Errorf("thread %q is on %s by %s, want on v2 by the owner", th.Comments[0].Body, th.VersionID, th.CreatedBy)
		}
		byBody[th.Comments[0].Body] = th
	}
	imported := byBody["The lid is too dark."]
	if !imported.Imported || !imported.ImportUnread || imported.Status != "open" || !imported.AwaitingAgent {
		t.Errorf("the imported thread %+v, want imported, unread, open and awaiting an agent", imported)
	}
	written := byBody["Fixed now."]
	if written.Imported || written.Status != "resolved" || written.FileRole != "model" {
		t.Errorf("the thread written on the page %+v, want not imported, resolved, on the model", written)
	}
}

// A seeded version's JSON, JS and CSS files get their gzip twins queued, as
// a publish's do (derive QueueVersion), so the server makes them once it
// starts; no other derived file is queued, nor one of a missing file.
func TestSeedQueuesGzipTwins(t *testing.T) {
	t.Parallel()
	const list = `{"scene": "test"}`
	path := writeSpec(t, `{"assets": [{"slug": "scene-test", "kind": "scene", "name": "Test", "versions": [
		{"files": [{"role": "scene:7", "path": "scene.json"}, {"role": "kit", "path": "kit.glb"},
			{"role": "scene:8", "name": "gone.json", "missing": "`+missingReason+`"}]}
	]}]}`, map[string]string{"scene.json": list, "kit.glb": "glTF kit"})
	home := filepath.Join(t.TempDir(), "home")
	if err := seed(t.Context(), home, path); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	hashOf := func(body string) string {
		sum := sha256.Sum256([]byte(body))
		return hex.EncodeToString(sum[:])
	}
	for _, c := range []struct {
		hash, recipe string
		want         int
	}{
		{hashOf(list), "gzip", 1},
		{hashOf("glTF kit"), "gzip", 0},
		{hashOf("glTF kit"), "model-stats", 0},
	} {
		got, err := s.DerivativesOf(t.Context(), c.hash, c.recipe)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != c.want || (c.want == 1 && got[0].State != "queued") {
			t.Errorf("%s of %s…: %+v, want %d queued", c.recipe, c.hash[:8], got, c.want)
		}
	}
}

// The seeder refuses a home that has a database, as it seeds a fresh home
// only, and a spec it cannot write as it is, with nothing half written.
func TestSeedRefuses(t *testing.T) {
	t.Parallel()
	used := filepath.Join(t.TempDir(), "home")
	if err := seed(t.Context(), used, writeSpec(t, `{"assets": []}`, nil)); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, home, spec string
		files            map[string]string
		want             string
	}{
		{"a home with a database", used, `{"assets": []}`, nil, "has a database already"},
		{"an unknown field", "", `{"assets": [{"slug": "a", "kind": "model", "name": "A", "version": []}]}`, nil, `unknown field "version"`},
		{"a file outside the spec's folder", "", `{"assets": [{"slug": "a", "kind": "image", "name": "A", "versions": [{"files": [{"role": "image", "path": "` + filepath.ToSlash(testenv.SystemFile()) + `"}]}]}]}`,
			nil, "outside"},
		{"a file with neither a path nor a reason", "", `{"assets": [{"slug": "a", "kind": "image", "name": "A", "versions": [{"files": [{"role": "image", "name": "a.png"}]}]}]}`,
			nil, "give a.png a path, or the reason it is missing"},
		// after an asset that is written well
		{"an unread thread that is not imported", "", `{"assets": [{"slug": "a", "kind": "text", "name": "A", "versions": [{}]},
			{"slug": "b", "kind": "text", "name": "B", "versions": [{"threads": [{"body": "Hm.", "unread": true}]}]}]}`,
			nil, "only an imported thread is unread"},
	}
	for _, c := range cases {
		home := c.home
		if home == "" {
			home = filepath.Join(t.TempDir(), "home")
		}
		err := seed(t.Context(), home, writeSpec(t, c.spec, c.files))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want an error saying %q", c.name, err, c.want)
			continue
		}
		if c.home != "" {
			continue
		}
		// nothing of a refused spec is written
		s, err := store.Open(home)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.AssetBySlug(t.Context(), "", "a"); err == nil {
			t.Errorf("%s: the asset was written", c.name)
		}
		s.Close()
	}
}

// A spec's requests are filed by their agents and decided as their status
// says: an allowed import request keeps its job, a pending one stays
// pending.
func TestSeedRequests(t *testing.T) {
	t.Parallel()
	path := writeSpec(t, `{"assets": [], "requests": [
		{"kind": "import", "target": "import", "agent": "claude-code", "status": "allowed", "job": "job-1", "reason": "the history",
			"input": {"dryRunJob": "dry-1", "counts": [{"key": "assets", "found": 1, "new": 1}], "problems": []}},
		{"kind": "import", "target": "import", "agent": "claude-code", "reason": "one more", "input": {"dryRunJob": "dry-2"}}
	]}`, nil)
	home := filepath.Join(t.TempDir(), "home")
	if err := seed(t.Context(), home, path); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	list, err := s.Requests(t.Context(), "all")
	if err != nil || len(list) != 2 {
		t.Fatalf("the requests %+v (%v), want 2", list, err)
	}
	byReason := map[string]store.Request{}
	for _, r := range list {
		byReason[r.Reason] = r
	}
	allowed, pending := byReason["the history"], byReason["one more"]
	if allowed.Kind != "import" || allowed.Status != "allowed" || allowed.Job != "job-1" || allowed.RequestedBy != "claude-code" ||
		allowed.DecidedBy != store.OwnerID || !strings.Contains(string(allowed.Input), `"dry-1"`) {
		t.Errorf("the allowed request %+v", allowed)
	}
	if pending.Status != "pending" || pending.Job != "" || pending.DecidedBy != "" {
		t.Errorf("the pending request %+v", pending)
	}
}

// A project's settings are stored as the owner's allow stores them: its
// handle, its fingerprint and its profiles; a settings request asks for
// other settings in place of those, which it names as its before.
func TestSeedProjectSettings(t *testing.T) {
	t.Parallel()
	look := t.TempDir()
	file := `{"name": "demo", "sceneStyles": {"town": "town.json"}, "profiles": {"look": {"form": "folder", "path": "` + filepath.ToSlash(look) + `", "entry": "look.js"}}}`
	settings, err := json.Marshal(map[string]any{"file": file, "files": map[string]string{"town.json": `{"shapes": {}}`}})
	if err != nil {
		t.Fatal(err)
	}
	path := writeSpec(t, `{"projects": [{"id": "/repo/.git", "main": "/repo", "settings": `+string(settings)+`}],
		"requests": [{"kind": "settings", "project": "/repo/.git", "after": {"file": "{}"}}]}`, nil)
	home := filepath.Join(t.TempDir(), "home")
	if err := seed(t.Context(), home, path); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := t.Context()
	p, err := s.Project(ctx, "/repo/.git")
	if err != nil || p.Handle != "demo" || p.Fingerprint == "" || p.Main != "/repo" {
		t.Fatalf("the project %+v, %v, want demo with its settings' fingerprint", p, err)
	}
	if prof, err := s.Profile(ctx, p.ID, "look"); err != nil || prof.Project != p.ID || prof.Path != look {
		t.Errorf("the project's profile %+v, %v, want the project's look in %s", prof, err, look)
	}
	r, err := s.PendingRequest(ctx, "settings:"+p.ID)
	if err != nil || r.RequestedBy != store.SpiffaID || r.Project != p.ID || r.Reason != "demo: settings changed" {
		t.Fatalf("the settings request %+v, %v", r, err)
	}
	var ask struct {
		Before struct{ File string }
		Widens []any
	}
	if err := json.Unmarshal(r.Input, &ask); err != nil || ask.Before.File != file || ask.Widens == nil {
		t.Errorf("the request asks %s, %v, want the project's settings as its before", r.Input, err)
	}
}
