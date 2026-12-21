package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/web"
)

func TestThePageGetsTheAppLinksItLacks(t *testing.T) {
	s := newTestServer(t)
	_, body := s.do(http.MethodGet, "/a/char-06", nil)
	html := string(body)
	for _, want := range []string{
		`<link rel="manifest" href="/manifest.webmanifest">`,
		`navigator.serviceWorker.register("/sw.js").catch(`,
		`<link rel="apple-touch-icon" href="/icons/maskable-192.png">`,
		`content="#ffffff" media="(prefers-color-scheme: light)"`,
		`content="#0d1117" media="(prefers-color-scheme: dark)"`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("the page lacks %s:\n%s", want, html)
		}
	}
	if strings.Index(html, "serviceWorker") > strings.Index(html, "</head>") {
		t.Errorf("the links are not in the head")
	}

	own := `<html><head><link rel="manifest" href="/m.json"><script>navigator.serviceWorker.register("/own.js")</script></head></html>`
	if got := string(withAppLinks([]byte(own))); got != own {
		t.Errorf("a page with its own links was changed:\n%s", got)
	}
}

func TestManifestMakesTheAppInstallable(t *testing.T) {
	s := newTestServer(t)
	res, body := s.do(http.MethodGet, "/manifest.webmanifest", nil)
	if res.Header.Get("Content-Type") != "application/manifest+json" {
		t.Errorf("content type %s", res.Header.Get("Content-Type"))
	}
	var m struct {
		Name            string `json:"name"`
		ShortName       string `json:"short_name"`
		Description     string `json:"description"`
		StartURL        string `json:"start_url"`
		Display         string `json:"display"`
		BackgroundColor string `json:"background_color"`
		ThemeColor      string `json:"theme_color"`
		Icons           []struct {
			Src     string `json:"src"`
			Sizes   string `json:"sizes"`
			Purpose string `json:"purpose"`
		} `json:"icons"`
	}
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatal(err)
	}
	if m.Name != "Spiffa" || m.ShortName != "Spiffa" || m.StartURL != "/" || m.Display != "standalone" || m.BackgroundColor == "" || m.ThemeColor == "" {
		t.Errorf("manifest %+v", m)
	}
	if want := "Review what your AI agents make: 3D models, pictures, text, video, sound, scenes and code"; m.Description != want {
		t.Errorf("description %q, want %q", m.Description, want)
	}
	purposes := map[string]bool{}
	for _, icon := range m.Icons {
		purposes[icon.Sizes+" "+icon.Purpose] = true
		res, data := s.do(http.MethodGet, icon.Src, nil)
		if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "image/png" {
			t.Errorf("%s: %d %s", icon.Src, res.StatusCode, res.Header.Get("Content-Type"))
			continue
		}
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Errorf("%s: %v", icon.Src, err)
			continue
		}
		if size := img.Bounds().Dx(); icon.Sizes != fmt.Sprintf("%dx%d", size, size) {
			t.Errorf("%s is %dpx, the manifest says %s", icon.Src, size, icon.Sizes)
		}
	}
	for _, want := range []string{"192x192 any", "512x512 any", "192x192 maskable", "512x512 maskable"} {
		if !purposes[want] {
			t.Errorf("no %s icon", want)
		}
	}
}

func TestServiceWorkerKeepsTheShellAndShowsHowToStartSpiffa(t *testing.T) {
	s := newTestServer(t)
	res, body := s.do(http.MethodGet, "/sw.js", nil)
	sw := string(body)
	if res.Header.Get("Content-Type") != "text/javascript; charset=utf-8" {
		t.Errorf("content type %s", res.Header.Get("Content-Type"))
	}
	shell := regexp.MustCompile(`const SHELL = (\[.*\]);`).FindStringSubmatch(sw)
	if shell == nil || strings.Contains(sw, "__") {
		t.Fatalf("the shell is not filled in:\n%s", sw)
	}
	var files []string
	if err := json.Unmarshal([]byte(shell[1]), &files); err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if res, _ := s.do(http.MethodGet, f, nil); res.StatusCode != http.StatusOK {
			t.Errorf("the shell lists %s, which answers %d", f, res.StatusCode)
		}
	}
	for _, want := range []string{"/", "/offline.html", "/dist/app.js", "/manifest.webmanifest"} {
		if !strings.Contains(shell[1], `"`+want+`"`) {
			t.Errorf("the shell lacks %s: %s", want, shell[1])
		}
	}
	_, offline := s.do(http.MethodGet, "/offline.html", nil)
	for _, want := range []string{"Spiffa isn't running", "spiffa serve", "spiffa install", "start it at login"} {
		if !strings.Contains(string(offline), want) {
			t.Errorf("the offline page lacks %q", want)
		}
	}

	cache := regexp.MustCompile(`const CACHE = "(spiffa-[0-9a-f]{12})"`)
	other := fstest.MapFS{"dist/index.html": testPage["dist/index.html"], "dist/app.js": {Data: []byte("console.log(2)")}}
	p, err := newPage(other, "1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	if a, b := cache.FindStringSubmatch(sw), cache.FindStringSubmatch(string(p.sw())); a == nil || b == nil || a[1] == b[1] {
		t.Errorf("another build keeps the cache name: %v %v", a, b)
	}
	// so do other icons
	redrawn := page{index: p.index, files: p.files, icons: map[string]func() []byte{}}
	for name := range p.icons {
		redrawn.icons[name] = func() []byte { return []byte("another icon") }
	}
	if a, b := cache.FindStringSubmatch(string(p.sw())), cache.FindStringSubmatch(string(serviceWorkerFor(redrawn, "1.2.3"))); a[1] == b[1] {
		t.Errorf("other icons keep the cache name %s", a[1])
	}
}

// web.Page is the build make page writes into web/dist, or the placeholder
// before there is one.
func TestTheEmbeddedPageIsServed(t *testing.T) {
	cfg := config.Config{Version: "1", Home: t.TempDir(), Host: "127.0.0.1", Port: 7720}
	srv, err := New(cfg, service.New(cfg, nil, nil), nil, web.Page) // the page needs no store
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fs.Stat(web.Page, "dist/index.html"); errors.Is(err, fs.ErrNotExist) {
		if !bytes.Contains(srv.page.index, []byte("make page")) {
			t.Errorf("with no build embedded the page is not the placeholder:\n%s", srv.page.index)
		}
		return
	}
	for _, path := range []string{"/dist/app.js", "/dist/app.css"} {
		if _, ok := srv.page.file(path); !ok {
			t.Errorf("the embedded build lacks %s", path)
		}
	}
	if !bytes.Contains(srv.page.index, []byte("/manifest.webmanifest")) {
		t.Errorf("the embedded page has no manifest link")
	}
}

// make check sets SPIFFA_REQUIRE_BUILD=1: then the binary must embed the page,
// as npm run build just made it in page/public, so that a release never
// serves the placeholder or an older page.
func TestTheEmbeddedPageIsTheLatestBuild(t *testing.T) {
	if os.Getenv("SPIFFA_REQUIRE_BUILD") != "1" {
		t.Skip("only make check (SPIFFA_REQUIRE_BUILD=1) requires the page build")
	}
	public := filepath.Join("..", "..", "page", "public")
	built := map[string]string{"dist/index.html": filepath.Join(public, "index.html")}
	// the files in dist/ and in its folders, as the transcoder's
	err := filepath.WalkDir(filepath.Join(public, "dist"), func(file string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		rel, err := filepath.Rel(public, file)
		built[filepath.ToSlash(rel)] = file
		return err
	})
	if err != nil {
		t.Fatalf("no page build in page/public: %v", err)
	}
	for embedded, file := range built {
		want, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		got, err := fs.ReadFile(web.Page, embedded)
		switch {
		case err != nil:
			t.Errorf("the binary embeds no %s: run make page", embedded)
		case !bytes.Equal(got, want):
			t.Errorf("the embedded %s is not the page's latest build: run make page", embedded)
		}
	}
}

func TestThePlaceholderIsServedUntilThereIsABuild(t *testing.T) {
	unbuilt := fstest.MapFS{"placeholder.html": testPage["placeholder.html"], "dist/.gitkeep": testPage["dist/.gitkeep"]}
	p, err := newPage(unbuilt, "1")
	if err != nil {
		t.Fatal(err)
	}
	if want := withAppLinks(unbuilt["placeholder.html"].Data); !bytes.Equal(p.index, want) {
		t.Errorf("without a build the page is\n%s\nwant the placeholder\n%s", p.index, want)
	}
	if _, ok := p.file("/dist/.gitkeep"); ok {
		t.Errorf("dist/.gitkeep is served")
	}
	built, err := newPage(testPage, "1")
	if err != nil {
		t.Fatal(err)
	}
	if want := withAppLinks(testPage["dist/index.html"].Data); !bytes.Equal(built.index, want) {
		t.Errorf("with a build the page is\n%s\nwant the build's index.html\n%s", built.index, want)
	}
}
