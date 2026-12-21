package server

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/store"
	"github.com/spiffa/spiffa/internal/testenv"
)

const immutableCache = "public, max-age=31536000, immutable"

// getPage asks for a file of the page as a browser does; with gzipped, the
// Accept-Encoding is set by hand, so the client leaves the answer as it came.
func getPage(s *testServer, path string, gzipped bool) (*http.Response, []byte) {
	s.t.Helper()
	req := newRequest(s.t, http.MethodGet, s.ts.URL+path, nil)
	req.Host = s.cfg.HostPort()
	if gzipped {
		req.Header.Set("Accept-Encoding", "gzip")
	} else {
		req.Header.Set("Accept-Encoding", "identity")
	}
	return s.send(req)
}

// A chunk named after its content (esbuild's [name]-[hash]) never changes,
// so the browser keeps it for a year without asking again.
func TestHashedChunkImmutable(t *testing.T) {
	s := newTestServer(t)
	res, body := getPage(s, "/dist/Model-4QX7KD2M.js", false)
	if res.StatusCode != http.StatusOK || res.Header.Get("Cache-Control") != immutableCache ||
		res.Header.Get("Content-Type") != "text/javascript; charset=utf-8" || !bytes.Equal(body, testPage["dist/Model-4QX7KD2M.js"].Data) {
		t.Errorf("the hashed chunk: %d %v %q", res.StatusCode, res.Header, body)
	}
	// the security headers stay
	if res.Header.Get("X-Content-Type-Options") != "nosniff" || res.Header.Get("X-Frame-Options") != "DENY" {
		t.Errorf("the hashed chunk lacks the security headers: %v", res.Header)
	}
}

// The transcoder's folder is named after three's REVISION, so a new three
// is a new folder, and what is in it never changes.
func TestBasisFolderImmutable(t *testing.T) {
	s := newTestServer(t)
	for _, name := range []string{"basis_transcoder.js", "basis_transcoder.wasm"} {
		res, body := getPage(s, "/dist/basis-r187/"+name, false)
		if res.StatusCode != http.StatusOK || res.Header.Get("Cache-Control") != immutableCache || !bytes.Equal(body, testPage["dist/basis-r187/"+name].Data) {
			t.Errorf("%s: %d %v %q", name, res.StatusCode, res.Header, body)
		}
	}
	// only that one folder, and only the files directly in it
	for _, path := range []string{"/dist/basis-r187/old/basis_transcoder.js", "/dist/fonts/Inter.woff2", "/dist/basis-r187", "/dist/notes.txt"} {
		if res, _ := getPage(s, path, false); res.StatusCode != http.StatusNotFound {
			t.Errorf("%s answers %d", path, res.StatusCode)
		}
	}
}

// The props pages' bundles, recorded as legacy builds, load the KTX2
// transcoder from three's examples folder: they get the page's own, on both
// listeners, and nothing else there.
func TestLegacyTranscoderPath(t *testing.T) {
	s := newTestServer(t)
	paired := s.device("203.0.113.7")
	paired.pair("paired")
	for _, name := range []string{"basis_transcoder.js", "basis_transcoder.wasm"} {
		path := "/three/examples/jsm/libs/basis/" + name
		for listener, res := range map[string]func() (*http.Response, []byte){
			"the local listener":  func() (*http.Response, []byte) { return getPage(s, path, false) },
			"the remote listener": func() (*http.Response, []byte) { return paired.do(http.MethodGet, path, nil) },
		} {
			if res, body := res(); res.StatusCode != http.StatusOK || !bytes.Equal(body, testPage["dist/basis-r187/"+name].Data) {
				t.Errorf("%s on %s: %d %q", path, listener, res.StatusCode, body)
			}
		}
	}
	for _, path := range []string{"/three/examples/jsm/libs/basis/app.js", "/three/examples/jsm/libs/basis/old/basis_transcoder.js", "/three/build/three.module.js"} {
		if res, _ := getPage(s, path, false); res.StatusCode != http.StatusNotFound {
			t.Errorf("%s answers %d", path, res.StatusCode)
		}
	}
}

// The files the page names without a hash, and the fonts, are asked for
// again on every load, so a new build shows at once.
func TestAppJSNoStore(t *testing.T) {
	s := newTestServer(t)
	for _, path := range []string{"/dist/app.js", "/dist/app.css", "/dist/tailwind.css", "/dist/Inter-Regular-6HYMGWZS.woff2", "/sw.js", "/"} {
		res, _ := getPage(s, path, true)
		if res.StatusCode != http.StatusOK || res.Header.Get("Cache-Control") != "no-store" {
			t.Errorf("%s: %d, Cache-Control %q", path, res.StatusCode, res.Header.Get("Cache-Control"))
		}
	}
}

// The page's JS and CSS go gzipped to a browser that takes it, from a copy
// made once; other files, and a browser that does not take gzip, get the
// bytes as built.
func TestPageGzip(t *testing.T) {
	s := newTestServer(t)
	for _, name := range []string{"dist/app.js", "dist/app.css", "dist/tailwind.css", "dist/Model-4QX7KD2M.js", "dist/basis-r187/basis_transcoder.js"} {
		res, body := getPage(s, "/"+name, true)
		if res.StatusCode != http.StatusOK || res.Header.Get("Content-Encoding") != "gzip" || !slices.Contains(res.Header.Values("Vary"), "Accept-Encoding") {
			t.Errorf("/%s accepting gzip: %d %v", name, res.StatusCode, res.Header)
			continue
		}
		zr, err := gzip.NewReader(bytes.NewReader(body))
		if err != nil {
			t.Errorf("/%s: %v", name, err)
			continue
		}
		if plain, err := io.ReadAll(zr); err != nil || !bytes.Equal(plain, testPage[name].Data) {
			t.Errorf("/%s gunzips to %q, %v", name, plain, err)
		}
		res, body = getPage(s, "/"+name, false)
		if res.Header.Get("Content-Encoding") != "" || !slices.Contains(res.Header.Values("Vary"), "Accept-Encoding") || !bytes.Equal(body, testPage[name].Data) {
			t.Errorf("/%s not accepting gzip: %v %q", name, res.Header, body)
		}
	}
	for _, path := range []string{"/dist/basis-r187/basis_transcoder.wasm", "/dist/Inter-Regular-6HYMGWZS.woff2"} {
		if res, _ := getPage(s, path, true); res.Header.Get("Content-Encoding") != "" || res.Header.Get("Vary") != "" {
			t.Errorf("%s accepting gzip: %v", path, res.Header)
		}
	}
}

// The browser compiles a WebAssembly file as it streams in only when its
// type says so.
func TestWasmType(t *testing.T) {
	s := newTestServer(t)
	if res, _ := getPage(s, "/dist/basis-r187/basis_transcoder.wasm", false); res.Header.Get("Content-Type") != "application/wasm" {
		t.Errorf("the transcoder's wasm: %d %q", res.StatusCode, res.Header.Get("Content-Type"))
	}
}

// The service worker keeps the app's own files; the 3D chunk and the
// transcoder are loaded when a model is opened, and the browser keeps them.
func TestShellLeavesOutLazyChunks(t *testing.T) {
	s := newTestServer(t)
	_, body := s.do(http.MethodGet, "/sw.js", nil)
	shell := regexp.MustCompile(`const SHELL = (\[.*\]);`).FindSubmatch(body)
	if shell == nil {
		t.Fatalf("no shell in the service worker:\n%s", body)
	}
	var files []string
	if err := json.Unmarshal(shell[1], &files); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"/dist/app.js", "/dist/app.css", "/dist/tailwind.css", "/dist/Inter-Regular-6HYMGWZS.woff2"} {
		if !slices.Contains(files, want) {
			t.Errorf("the shell lacks %s: %v", want, files)
		}
	}
	for _, lazy := range []string{"/dist/Model-4QX7KD2M.js", "/dist/basis-r187/basis_transcoder.js", "/dist/basis-r187/basis_transcoder.wasm"} {
		if slices.Contains(files, lazy) {
			t.Errorf("the shell keeps %s: %v", lazy, files)
		}
	}
}

// inProject makes the projects of the main folders mains known, each with
// the handle its folder's name gives, and an image asset of slug in each;
// it returns their ids.
func (s *testServer) inProject(slug string, mains ...string) []string {
	s.t.Helper()
	ids := make([]string, len(mains))
	err := s.st.Write(s.t.Context(), func(tx *store.Tx) error {
		for i, main := range mains {
			p, err := tx.EnsureProject(store.Project{ID: main + "/.git", Main: main})
			if err != nil {
				return err
			}
			ids[i] = p.ID
			if _, err := tx.CreateAsset(store.Asset{Slug: slug, Kind: "image", Name: slug, Project: p.ID}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		s.t.Fatal(err)
	}
	return ids
}

// pageAnswer asks for a page's address as a browser does, and follows no
// redirect.
func (s *testServer) pageAnswer(path string) (status int, location string) {
	s.t.Helper()
	res, _ := sendWith(s.t, noRedirects, s.request(http.MethodGet, path, nil))
	return res.StatusCode, res.Header.Get("Location")
}

// An old address of an asset, /a/<slug>, leads to the one project that
// has the slug, its version and query kept; to the project list of that
// slug when several have it; and to a 404 when none has.
func TestOldAssetLinkRedirects(t *testing.T) {
	s := newTestServer(t)
	s.inProject("a", "/work/atlas")
	for path, want := range map[string]string{
		"/a/a/v/2?x=1": "/p/atlas/a/a/v/2?x=1",
		"/a/a":         "/p/atlas/a/a",
	} {
		if status, to := s.pageAnswer(path); status != http.StatusFound || to != want {
			t.Errorf("GET %s = %d to %q, want 302 to %s", path, status, to, want)
		}
	}
	if status, _ := s.pageAnswer("/p/atlas/a/a/v/2?x=1"); status != http.StatusOK {
		t.Errorf("GET the new address = %d, want the page", status)
	}

	s.inProject("a", "/work/borealis")
	if status, to := s.pageAnswer("/a/a/v/2"); status != http.StatusFound || to != "/projects?slug=a" {
		t.Errorf("GET /a/a/v/2 of two projects = %d to %q, want 302 to the project list of a", status, to)
	}
	for _, path := range []string{"/a/none", "/a/none/v/2", "/p/nope/", "/p/nope/a/a"} {
		if status, to := s.pageAnswer(path); status != http.StatusNotFound {
			t.Errorf("GET %s = %d to %q, want 404", path, status, to)
		}
	}
	for _, path := range []string{"/projects", "/projects?slug=a", "/assets", "/p/borealis/", "/p/borealis/requests", "/requests", "/pair", "/"} {
		if status, to := s.pageAnswer(path); status != http.StatusOK {
			t.Errorf("GET %s = %d to %q, want the page", path, status, to)
		}
	}

	// the project list of the slug, which the paired device reaches too
	paired := s.device("203.0.113.7")
	paired.pair("paired")
	res, body := paired.do(http.MethodGet, "/api/projects?listed=1&slug=a", nil)
	var list []api.Project
	if err := json.Unmarshal(body, &list); res.StatusCode != http.StatusOK || err != nil || len(list) != 2 {
		t.Errorf("the paired device's GET /api/projects?slug=a = %d %s, want both projects", res.StatusCode, body)
	}
}

// noProjectAsset makes an image asset of slug in no project, created at
// created ("" for now).
func (s *testServer) noProjectAsset(slug, created string) {
	s.t.Helper()
	err := s.st.Write(s.t.Context(), func(tx *store.Tx) error {
		_, err := tx.CreateAsset(store.Asset{Slug: slug, Kind: "image", Name: slug, Created: created})
		return err
	})
	if err != nil {
		s.t.Fatal(err)
	}
}

// An old address names the one asset of its slug created before the
// projects migration, when there is one: it leads there, in a project or
// in none (/p/-/a/<slug>). Otherwise the project list of the slug is where
// it leads, and the asset in no project is at /p/-/a/<slug>, whose
// versions, compare and other subpages are its own.
func TestOldAssetLinkBeforeProjects(t *testing.T) {
	s := newTestServer(t)
	s.inProject("a", "/work/atlas", "/work/borealis")
	s.noProjectAsset("a", "")
	if status, to := s.pageAnswer("/a/a/v/2"); status != http.StatusFound || to != "/projects?slug=a" {
		t.Errorf("GET /a/a/v/2 with no old asset = %d to %q, want 302 to the project list of a", status, to)
	}
	for _, path := range []string{"/p/-/a/a", "/p/-/a/a/v/1", "/p/-/a/a/v/1?from=v1", "/p/-/a/a/v/1?vs=1#t-12345678"} {
		if status, to := s.pageAnswer(path); status != http.StatusOK {
			t.Errorf("GET %s = %d to %q, want the page", path, status, to)
		}
	}
	res, body := s.do(http.MethodGet, "/api/assets/a?project=-", nil)
	var a api.AssetDetail
	if err := json.Unmarshal(body, &a); res.StatusCode != http.StatusOK || err != nil || a.Project != "" {
		t.Errorf("GET /api/assets/a?project=- = %d %s, want the asset in no project", res.StatusCode, body)
	}
	for path, want := range map[string]string{"/p/-/": "/assets", "/p/-/requests": "/requests"} {
		if status, to := s.pageAnswer(path); status != http.StatusFound || to != want {
			t.Errorf("GET %s = %d to %q, want 302 to %s", path, status, to, want)
		}
	}
	if status, _ := s.pageAnswer("/p/-/settings"); status != http.StatusNotFound {
		t.Errorf("GET /p/-/settings = %d, want 404", status)
	}

	s.noProjectAsset("old", "2020-01-01T00:00:00.000Z")
	s.inProject("old", "/work/atlas")
	if status, to := s.pageAnswer("/a/old/v/2?x=1"); status != http.StatusFound || to != "/p/-/a/old/v/2?x=1" {
		t.Errorf("GET /a/old/v/2?x=1 = %d to %q, want 302 to the old asset in no project", status, to)
	}

	err := s.st.Write(t.Context(), func(tx *store.Tx) error {
		p, err := tx.EnsureProject(store.Project{ID: "/work/cobalt/.git", Main: "/work/cobalt"})
		if err != nil {
			return err
		}
		_, err = tx.CreateAsset(store.Asset{Slug: "kit", Kind: "image", Name: "kit", Project: p.ID, Created: "2020-01-01T00:00:00.000Z"})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	s.inProject("kit", "/work/atlas")
	s.noProjectAsset("kit", "")
	if status, to := s.pageAnswer("/a/kit"); status != http.StatusFound || to != "/p/cobalt/a/kit" {
		t.Errorf("GET /a/kit = %d to %q, want 302 to the old asset in cobalt", status, to)
	}

	// a link from the asset in no project, as its page makes one
	var link api.Link
	s.json(http.MethodPost, "/api/links?project=-", map[string]any{"from": "a", "to": "old", "type": "related"}, http.StatusCreated, &link)
}

// An address on a handle the project had before leads to its handle now,
// and one of a slug its asset had before a rename to its slug now.
func TestOldHandleRedirects(t *testing.T) {
	s := newTestServer(t)
	id := s.inProject("a", "/work/game")[0]
	err := s.st.Write(t.Context(), func(tx *store.Tx) error {
		_, err := tx.EnsureHandle(id, "runner")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		"/p/game/a/a":       "/p/runner/a/a",
		"/p/game/a/a/v/1?x": "/p/runner/a/a/v/1?x",
		"/p/game/":          "/p/runner/",
		"/a/a":              "/p/runner/a/a",
	} {
		if status, to := s.pageAnswer(path); status != http.StatusFound || to != want {
			t.Errorf("GET %s = %d to %q, want 302 to %s", path, status, to, want)
		}
	}

	// an asset's slug before a rename leads to its slug now, in its project
	err = s.st.Write(t.Context(), func(tx *store.Tx) error {
		a, err := tx.AssetBySlug(id, "a")
		if err != nil {
			return err
		}
		_, err = tx.RenameSlug(a.ID, "b", "owner")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if status, to := s.pageAnswer("/p/runner/a/a/v/1?x"); status != http.StatusPermanentRedirect || to != "/p/runner/a/b/v/1?x" {
		t.Errorf("GET the renamed slug = %d to %q, want 308 to /p/runner/a/b/v/1?x", status, to)
	}
	if status, to := s.pageAnswer("/a/a/v/1"); status != http.StatusFound || to != "/p/runner/a/b/v/1" {
		t.Errorf("GET the renamed slug's old address = %d to %q, want 302 to /p/runner/a/b/v/1", status, to)
	}
}

// A project's address names it by its handle only: a folder in its place,
// escaped into the path, is the 404 page, and never runs git on the folder
// or learns a project from it.
func TestProjectPageTakesOnlyAHandle(t *testing.T) {
	s := newTestServer(t)
	repo := filepath.Join(t.TempDir(), "repo")
	if out, err := exec.Command(testenv.Tool(t, "git"), "init", "-q", "-b", "main", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	before, err := s.st.Projects(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/p/" + url.PathEscape(repo) + "/", "/p/" + url.PathEscape(repo) + "/a/a", "/p/Atlas/"} {
		if status, to := s.pageAnswer(path); status != http.StatusNotFound {
			t.Errorf("GET %s = %d to %q, want 404", path, status, to)
		}
	}
	after, err := s.st.Projects(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != len(before) {
		t.Errorf("projects after the GETs = %v, want none learnt (had %v)", after, before)
	}
}

// On the page of an asset in no project, its links name each other asset
// with its own project's handle. project=- is the asset in no project
// alone, for reads and writes: a slug only a project has is a 404 there,
// while its page at /p/-/a/ leads (302) to the project's asset, or to the
// project list of the slug when several projects have it.
func TestNoProjectAssetLinksToAProjectsAsset(t *testing.T) {
	s := newTestServer(t)
	s.noProjectAsset("ref-photo", "")
	s.inProject("hull", "/work/harbor")
	err := s.st.Write(t.Context(), func(tx *store.Tx) error {
		ref, err := tx.AssetBySlug(store.InNoProject, "ref-photo")
		if err != nil {
			return err
		}
		hull, err := tx.AssetBySlug("/work/harbor/.git", "hull")
		if err != nil {
			return err
		}
		_, err = tx.AddLink(store.Link{FromAsset: hull.ID, ToAsset: ref.ID, Type: "reference"})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	var ref api.AssetDetail
	s.json(http.MethodGet, "/api/assets/ref-photo?project=-", nil, http.StatusOK, &ref)
	if len(ref.Links) != 1 || ref.Links[0].From != "hull" || ref.Links[0].FromHandle != "harbor" || ref.Links[0].ToHandle != "" {
		t.Errorf("ref-photo's links = %+v, want hull's in harbor", ref.Links)
	}
	if msg := s.errorOf(http.MethodGet, "/api/assets/hull?project=-", nil, http.StatusNotFound); !strings.Contains(msg, "hull") {
		t.Errorf("hull read at -: %q, want no asset hull", msg)
	}
	if msg := s.errorOf(http.MethodPost, "/api/assets/hull/-/threads?project=-", map[string]any{"version": 1, "body": "x"},
		http.StatusNotFound); !strings.Contains(msg, "hull") {
		t.Errorf("a thread on hull at -: %q, want no asset hull", msg)
	}
	if status, to := s.pageAnswer("/p/-/a/hull/v/1?vs=1"); status != http.StatusFound || to != "/p/harbor/a/hull/v/1?vs=1" {
		t.Errorf("GET /p/-/a/hull/v/1?vs=1 = %d to %q, want 302 to harbor's", status, to)
	}
	s.inProject("duo", "/work/harbor", "/work/cobalt")
	if status, to := s.pageAnswer("/p/-/a/duo/v/1"); status != http.StatusFound || to != "/projects?slug=duo" {
		t.Errorf("GET /p/-/a/duo/v/1 of two projects = %d to %q, want 302 to the project list of duo", status, to)
	}
	// the asset in no project of a slug a project has too wins at -
	s.inProject("ref-photo", "/work/cobalt")
	var again api.AssetDetail
	s.json(http.MethodGet, "/api/assets/ref-photo?project=-", nil, http.StatusOK, &again)
	if again.Handle != "" {
		t.Errorf("ref-photo at - = %+v, want the one in no project", again.AssetSummary)
	}
	if status, _ := s.pageAnswer("/p/-/a/ref-photo"); status != http.StatusOK {
		t.Errorf("GET /p/-/a/ref-photo = %d, want the page", status)
	}
}
