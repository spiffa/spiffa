package server

import (
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/store"
)

// folder writes the files, each path to its text, into a new folder.
func folder(t *testing.T, contents map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range contents {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func hashOf(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// addModule registers the unclaimed prebuilt profile id, the folder of a
// one-file module, and records its build as the owner.
func (s *testServer) addModule(id string) api.Profile {
	s.t.Helper()
	dir := folder(s.t, map[string]string{id + ".js": "export function render() {}"})
	s.putProfile(store.Profile{ID: id, Form: "folder", Path: dir, Entry: id + ".js"})
	s.json(http.MethodPost, "/api/profiles/"+id+"/builds/record", map[string]any{"dir": dir, "entry": id + ".js"}, http.StatusCreated, nil)
	var list []api.Profile
	s.json(http.MethodGet, "/api/profiles", nil, http.StatusOK, &list)
	for _, p := range list {
		if p.ID == id {
			return p
		}
	}
	s.t.Fatalf("no profile %s in %+v", id, list)
	return api.Profile{}
}

// Only the owner records builds, locally: an agent gets a 403, a
// paired device a 404. Everyone reads the profiles and their builds. The routes
// that registered and changed profiles are gone: spiffa.json gives them.
func TestRecordBuildOwnerOnlyAndLocal(t *testing.T) {
	s := newTestServer(t)
	paired := s.device("203.0.113.7")
	paired.pair("Paired")
	agent := s.agent("claude-code")
	s.putProfile(store.Profile{ID: "mine", Form: "folder", Path: t.TempDir(), Entry: "entry.js", Title: "Mine"})
	dir := folder(t, map[string]string{"entry.js": "x"})
	record := map[string]any{"dir": dir, "entry": "entry.js"}
	if msg := agent.errorOf(http.MethodPost, "/api/profiles/mine/builds/record", record, http.StatusForbidden); msg != "only the owner can record profile builds" {
		t.Errorf("an agent's record: %q", msg)
	}
	if res, body := paired.do(http.MethodPost, "/api/profiles/mine/builds/record", record); res.StatusCode != http.StatusNotFound {
		t.Errorf("a paired device's record: %d %s, want 404", res.StatusCode, body)
	}
	for _, c := range []struct{ method, path string }{{http.MethodPost, "/api/profiles"}, {http.MethodPatch, "/api/profiles/mine"}} {
		if res, body := s.do(c.method, c.path, map[string]any{"id": "mine"}); res.StatusCode != http.StatusNotFound &&
			res.StatusCode != http.StatusMethodNotAllowed {
			t.Errorf("%s %s: %d %s, want no such route", c.method, c.path, res.StatusCode, body)
		}
	}
	var b api.ProfileBuild
	s.json(http.MethodPost, "/api/profiles/mine/builds/record", record, http.StatusCreated, &b)
	for _, who := range []interface {
		json(method string, path string, body any, status int, out any)
	}{s, agent, paired} {
		var list []api.Profile
		who.json(http.MethodGet, "/api/profiles?kind=model", nil, http.StatusOK, &list)
		if len(list) != 1 || list[0].Title != "Mine" || list[0].Current == nil {
			t.Errorf("GET /api/profiles: %+v", list)
		}
		var got api.ProfileBuild
		who.json(http.MethodGet, "/api/profiles/mine/builds/"+b.Build, nil, http.StatusOK, &got)
		if got.ID != b.ID || got.EntryURL != b.EntryURL {
			t.Errorf("GET a build: %+v", got)
		}
	}
	var scenes []api.Profile
	s.json(http.MethodGet, "/api/profiles?kind=scene", nil, http.StatusOK, &scenes)
	if scenes == nil || len(scenes) != 0 {
		t.Errorf("GET /api/profiles?kind=scene = %#v, want []", scenes)
	}
}

// A recorded build's files are served under its output hash: the bytes
// with their types, gzipped to a client that takes it, each with its own
// hash as its ETag; a path it does not have is a 404.
func TestRecordBuildServesFiles(t *testing.T) {
	s := newTestServer(t)
	s.addModule("fake")
	entry := "import './chunk-ABCDEFGH.js'\n" + strings.Repeat("export const look = 'game';\n", 40)
	chunk := "export const chunk = " + strings.Repeat("1 + ", 100) + "1\n"
	wasm := "\x00asm\x01\x00\x00\x00 the transcoder"
	look := `{"mood": "` + strings.Repeat("dusk ", 50) + `"}`
	page := "<script>parent.postMessage('ran', '*')</script>"
	dir := folder(t, map[string]string{"entry.js": entry, "chunk-ABCDEFGH.js": chunk, "assets/x.wasm": wasm, "assets/look.json": look,
		"assets/page.html": page})
	var b api.ProfileBuild
	s.json(http.MethodPost, "/api/profiles/fake/builds/record", map[string]any{"dir": dir, "entry": "entry.js", "source": map[string]string{"note": "the fake"}},
		http.StatusCreated, &b)
	if b.Profile != "fake" || !b.Recorded || b.State != "done" || b.EntryURL != "/api/profiles/fake/builds/"+b.Build+"/files/entry.js" {
		t.Fatalf("the recorded build = %+v", b)
	}
	// a client that follows the redirects the server's mux answers a path
	// with . or .. with, to the same Host
	client := *s.ts.Client()
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		req.Host = via[0].Host
		return nil
	}
	get := func(path string, header map[string]string) (*http.Response, []byte) {
		t.Helper()
		req := newRequest(t, http.MethodGet, s.ts.URL+path, nil)
		req.Host = s.cfg.HostPort()
		// as it is sent, which Go's client would otherwise undo
		req.Header.Set("Accept-Encoding", "identity")
		for k, v := range header {
			req.Header.Set(k, v)
		}
		return sendWith(t, &client, req)
	}
	files := "/api/profiles/fake/builds/" + b.Build + "/files/"
	// a script, and what it loads, go without the sandbox, so that a Worker
	// the build starts runs with Spiffa's origin; a page of the build is
	// sandboxed, as the blob of a script is
	for _, f := range []struct {
		path, text, mime string
		sandboxed        bool
	}{
		{"entry.js", entry, "text/javascript", false},
		{"chunk-ABCDEFGH.js", chunk, "text/javascript", false},
		{"assets/x.wasm", wasm, "application/wasm", false},
		{"assets/look.json", look, "application/json", false},
		{"assets/page.html", page, "text/html; charset=utf-8", true},
	} {
		res, body := get(files+f.path, nil)
		h := res.Header
		if res.StatusCode != http.StatusOK || string(body) != f.text || h.Get("Content-Type") != f.mime || h.Get("ETag") != `"`+hashOf(f.text)+`"` ||
			h.Get("Content-Encoding") != "" || !strings.Contains(h.Get("Cache-Control"), "immutable") {
			t.Errorf("%s: %d %v %.30q", f.path, res.StatusCode, h, body)
		}
		if csp := h.Values("Content-Security-Policy"); slices.Contains(csp, "sandbox") != f.sandboxed || !slices.Contains(csp, "frame-ancestors 'none'") {
			t.Errorf("%s: Content-Security-Policy %q, want sandbox %v", f.path, csp, f.sandboxed)
		}
	}
	if res, _ := get("/api/blobs/"+hashOf(entry)+"?name=entry.js", nil); !slices.Contains(res.Header.Values("Content-Security-Policy"), "sandbox") {
		t.Errorf("the entry's blob: %v, want sandboxed", res.Header)
	}
	res, body := get(files+"entry.js", map[string]string{"Accept-Encoding": "gzip"})
	h := res.Header
	if res.StatusCode != http.StatusOK || h.Get("Content-Encoding") != "gzip" || h.Get("ETag") != `"`+hashOf(entry)+`.gz"` ||
		h.Get("Vary") != "Accept-Encoding" || h.Get("Content-Type") != "text/javascript" {
		t.Fatalf("entry.js gzipped: %d %v", res.StatusCode, h)
	}
	z, err := gzip.NewReader(strings.NewReader(string(body)))
	if err != nil {
		t.Fatal(err)
	}
	if plain, err := io.ReadAll(z); err != nil || string(plain) != entry {
		t.Errorf("the gzipped entry reads %.30q, %v", plain, err)
	}
	// a range is of the file's own bytes, never gzipped, JSON too
	for name, text := range map[string]string{"entry.js": entry, "assets/look.json": look} {
		res, body = get(files+name, map[string]string{"Accept-Encoding": "gzip", "Range": "bytes=0-5"})
		if res.StatusCode != http.StatusPartialContent || string(body) != text[:6] || res.Header.Get("Content-Encoding") != "" {
			t.Errorf("a range of %s: %d %v %q", name, res.StatusCode, res.Header, body)
		}
	}
	// the wasm has no twin
	if res, _ := get(files+"assets/x.wasm", map[string]string{"Accept-Encoding": "gzip"}); res.Header.Get("Content-Encoding") != "" {
		t.Errorf("the wasm went as %v", res.Header)
	}
	for _, path := range []string{
		files + "nope.js", files + "assets", files + "../entry.js", files + "assets/../../entry.js", files + "%2e%2e/entry.js",
		"/api/profiles/other/builds/" + b.Build + "/files/entry.js", "/api/profiles/fake/builds/" + b.ID + "/files/entry.js",
		"/api/profiles/fake/builds/" + strings.Repeat("0", 64) + "/files/entry.js",
	} {
		if res, body := get(path, nil); res.StatusCode != http.StatusNotFound {
			t.Errorf("GET %s: %d %.40q, want 404", path, res.StatusCode, body)
		}
	}
	// remotely too
	paired := s.device("203.0.113.7")
	paired.pair("Paired")
	if res, body := paired.do(http.MethodGet, files+"chunk-ABCDEFGH.js", nil); res.StatusCode != http.StatusOK || string(body) != chunk {
		t.Errorf("the chunk remotely: %d %.30q", res.StatusCode, body)
	}

	var list []api.ProfileBuild
	s.json(http.MethodGet, "/api/profiles/fake/builds?limit=1", nil, http.StatusOK, &list)
	if len(list) != 1 || list[0].ID != b.ID {
		t.Errorf("GET builds?limit=1 = %+v", list)
	}
	if msg := s.errorOf(http.MethodGet, "/api/profiles/fake/builds?limit=0", nil, http.StatusBadRequest); msg == "" {
		t.Errorf("limit=0: %q", msg)
	}
	s.json(http.MethodGet, "/api/profiles/fake/builds/"+b.ID, nil, http.StatusOK, nil)
	if msg := s.errorOf(http.MethodGet, "/api/profiles/fake/builds/nope", nil, http.StatusNotFound); msg != "no build nope of fake" {
		t.Errorf("an unknown build: %q", msg)
	}
}

// The owner's page reports a module's meta.source once, on either
// listener: the first report stays. An agent may not report one.
func TestBuildSourceReportedOnce(t *testing.T) {
	s := newTestServer(t)
	p := s.addModule("fake")
	paired := s.device("203.0.113.7")
	paired.pair("Paired")
	path := "/api/profiles/fake/builds/" + p.Current.Build + "/source"
	if msg := s.agent("claude-code").errorOf(http.MethodPost, path, map[string]any{"metaSource": "first"}, http.StatusForbidden); msg != "only the owner can report a build's source" {
		t.Errorf("an agent's report: %q", msg)
	}
	paired.json(http.MethodPost, path, map[string]any{"metaSource": map[string]string{"copy": "main c93bd31"}}, http.StatusOK, nil)
	s.json(http.MethodPost, "/api/profiles/fake/builds/"+p.Current.ID+"/source", map[string]any{"metaSource": "later still"}, http.StatusOK, nil)
	var b api.ProfileBuild
	s.json(http.MethodGet, "/api/profiles/fake/builds/"+p.Current.Build, nil, http.StatusOK, &b)
	var source map[string]any
	if err := json.Unmarshal(b.Source, &source); err != nil || source["metaSource"] == nil ||
		source["metaSource"].(map[string]any)["copy"] != "main c93bd31" {
		t.Errorf("the source note = %s, %v", b.Source, err)
	}
	if msg := s.errorOf(http.MethodPost, path, map[string]any{}, http.StatusBadRequest); msg == "" {
		t.Errorf("a report without metaSource: %q", msg)
	}
	if msg := s.errorOf(http.MethodPost, "/api/profiles/other/builds/"+p.Current.Build+"/source", map[string]any{"metaSource": "x"}, http.StatusNotFound); msg == "" {
		t.Errorf("a report on another profile: %q", msg)
	}
}

// The owner chooses an asset's look, on either listener, with PUT
// /profile: a registered profile's id or "three", kept in the asset's meta
// as "profile", and null takes the choice away. An agent may not choose.
func TestSetAssetProfileOwnerOnly(t *testing.T) {
	s := newTestServer(t)
	s.addModule("mine")
	s.publishImage("char-06")
	paired := s.device("203.0.113.7")
	paired.pair("Paired")
	const path = "/api/assets/char-06/-/profile"
	chosen := func() (string, bool) {
		t.Helper()
		var a api.AssetDetail
		s.json(http.MethodGet, "/api/assets/char-06", nil, http.StatusOK, &a)
		var meta map[string]any
		if err := json.Unmarshal(a.Meta, &meta); err != nil {
			t.Fatalf("the asset's meta %s: %v", a.Meta, err)
		}
		profile, has := meta["profile"].(string)
		return profile, has
	}
	if msg := s.agent("claude-code").errorOf(http.MethodPut, path, map[string]any{"profile": "mine"}, http.StatusForbidden); msg != "only the owner can choose an asset's look" {
		t.Errorf("an agent's choice: %q", msg)
	}
	if profile, has := chosen(); has {
		t.Errorf("after the agent's refusal the asset's look is %q", profile)
	}
	s.json(http.MethodPut, path, map[string]any{"profile": "mine"}, http.StatusOK, nil)
	if profile, _ := chosen(); profile != "mine" {
		t.Errorf("the look chosen locally = %q, want mine", profile)
	}
	paired.json(http.MethodPut, path, map[string]any{"profile": "three"}, http.StatusOK, nil)
	if profile, _ := chosen(); profile != "three" {
		t.Errorf("the look chosen on the paired device = %q, want three", profile)
	}
	s.json(http.MethodPut, path, map[string]any{"profile": nil}, http.StatusOK, nil)
	if profile, has := chosen(); has {
		t.Errorf("null left the asset's look at %q", profile)
	}
	if msg := s.errorOf(http.MethodPut, path, map[string]any{"profile": "gone"}, http.StatusBadRequest); msg != "profile gone: no such profile is registered" {
		t.Errorf("an unknown profile: %q", msg)
	}
	if msg := s.errorOf(http.MethodPut, "/api/assets/nope/-/profile", map[string]any{"profile": "mine"}, http.StatusNotFound); msg != "no asset nope" {
		t.Errorf("an unknown asset: %q", msg)
	}
}

// A profile of no project is retired by the owner or an agent: no longer
// listed, while its builds stay. A project's profile is refused, as its
// spiffa.json retires it, and an unknown one is a 404.
func TestRetireProfileOfNoProject(t *testing.T) {
	s := newTestServer(t)
	agent := s.agent("claude-code")
	old := s.addModule("old")
	s.addModule("older")
	if old.Current == nil {
		t.Fatalf("old has no build: %+v", old)
	}
	if res, body := agent.do(http.MethodPost, "/api/profiles/old/retire", nil); res.StatusCode != http.StatusNoContent {
		t.Fatalf("an agent's retire: %d %s, want 204", res.StatusCode, body)
	}
	if res, body := s.do(http.MethodPost, "/api/profiles/older/retire", nil); res.StatusCode != http.StatusNoContent {
		t.Fatalf("the owner's retire: %d %s, want 204", res.StatusCode, body)
	}
	var list []api.Profile
	s.json(http.MethodGet, "/api/profiles", nil, http.StatusOK, &list)
	if len(list) != 0 {
		t.Errorf("profiles after both retired = %+v, want none", list)
	}
	var b api.ProfileBuild
	s.json(http.MethodGet, "/api/profiles/old/builds/"+old.Current.Build, nil, http.StatusOK, &b)
	if b.ID != old.Current.ID {
		t.Errorf("the retired profile's build = %+v, want %s", b, old.Current.ID)
	}

	p := s.inProject("x", "/work/atlas")[0]
	s.putProfile(store.Profile{Project: p, ID: "look", Form: "folder", Path: t.TempDir(), Entry: "look.js"})
	if msg := agent.errorOf(http.MethodPost, "/api/profiles/look/retire", nil, http.StatusConflict); !strings.Contains(msg, "atlas") ||
		!strings.Contains(msg, "removing it from the project's spiffa.json") {
		t.Errorf("retiring a project's profile: %q, want a refusal naming atlas and its spiffa.json", msg)
	}
	if msg := agent.errorOf(http.MethodPost, "/api/profiles/nope/retire", nil, http.StatusNotFound); !strings.Contains(msg, "nope") {
		t.Errorf("retiring an unknown profile: %q", msg)
	}
}
