package server

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
)

var (
	//go:embed pwa/sw.js
	serviceWorker string
	//go:embed pwa/offline.html
	offlinePage []byte
	//go:embed pwa/manifest.webmanifest
	manifest []byte
)

// distTypes are the files a page build may serve from dist/, by extension.
var distTypes = map[string]string{
	".js":    "text/javascript; charset=utf-8",
	".css":   "text/css; charset=utf-8",
	".woff2": "font/woff2",
	".woff":  "font/woff",
	".wasm":  "application/wasm",
}

var (
	// basisDir is the one folder of dist/ that is read: the KTX2
	// transcoder of the page's three, named after three's REVISION.
	basisDir = regexp.MustCompile(`^basis-r[0-9]+$`)
	// distName is a file directly in dist/ or in its basis folder: no
	// other directories, no dot files.
	distName = regexp.MustCompile(`^/dist/(basis-r[0-9]+/)?[A-Za-z0-9_-]+(\.[A-Za-z0-9_-]+)*$`)
	// immutableName is a file whose bytes never change under its name: a
	// chunk esbuild names [name]-[hash], or the transcoder of one three. A
	// browser keeps it a year without asking again, and loads it when it
	// needs it, so the service worker leaves it out.
	immutableName = regexp.MustCompile(`^/dist/([^/]+-[A-Za-z0-9]{8}\.js|basis-r[0-9]+/.+)$`)
)

type pageFile struct {
	body        []byte
	contentType string
	// gzipped is the body gzip-compressed, for JS and CSS: made on the
	// first request that takes it, as compressing the whole build when
	// Spiffa starts would slow every start
	gzipped func() []byte
	// immutable files are kept by the browser (immutableName)
	immutable bool
}

// page is the built page and the files that make it an installable app,
// read once from the embedded build. The icons, and the service worker whose
// cache is named after them, are made when first asked for.
type page struct {
	index []byte
	files map[string]pageFile
	icons map[string]func() []byte
	sw    func() []byte
}

// newPage reads the page build in dist/: its index.html and the files it
// loads. Without a build the page is placeholder.html, which says how to make
// one.
func newPage(build fs.FS, version string) (page, error) {
	index, err := fs.ReadFile(build, "dist/index.html")
	if errors.Is(err, fs.ErrNotExist) {
		index, err = fs.ReadFile(build, "placeholder.html")
	}
	if err != nil {
		return page{}, fmt.Errorf("reading the page: %w", err)
	}
	p := page{index: withAppLinks(index), files: map[string]pageFile{}, icons: map[string]func() []byte{}}
	if err := p.readDist(build, "dist"); err != nil {
		return page{}, err
	}
	p.files["/manifest.webmanifest"] = pageFile{body: manifest, contentType: "application/manifest+json"}
	p.files["/offline.html"] = pageFile{body: offlinePage, contentType: "text/html; charset=utf-8"}
	for _, icon := range icons {
		p.icons[icon.path] = func() []byte { return iconPNG(icon.path) }
	}
	p.sw = sync.OnceValue(func() []byte { return serviceWorkerFor(p, version) })
	return p, nil
}

// readDist adds the files directly in dir, dist/ or its basis folder, that
// the page serves, each JS and CSS file with its gzip copy.
func (p page) readDist(build fs.FS, dir string) error {
	entries, err := fs.ReadDir(build, dir)
	if err != nil {
		return fmt.Errorf("reading the page's %s: %w", dir, err)
	}
	for _, e := range entries {
		if e.IsDir() {
			if dir == "dist" && basisDir.MatchString(e.Name()) {
				if err := p.readDist(build, dir+"/"+e.Name()); err != nil {
					return err
				}
			}
			continue
		}
		name := "/" + dir + "/" + e.Name()
		contentType, ok := distTypes[path.Ext(name)]
		if !ok || !distName.MatchString(name) {
			continue
		}
		body, err := fs.ReadFile(build, name[1:])
		if err != nil {
			return fmt.Errorf("reading the page: %w", err)
		}
		f := pageFile{body: body, contentType: contentType, immutable: immutableName.MatchString(name)}
		if ext := path.Ext(name); ext == ".js" || ext == ".css" {
			f.gzipped = sync.OnceValue(func() []byte { return gzipped(body) })
		}
		p.files[name] = f
	}
	return nil
}

// gzipped is body gzip-compressed.
func gzipped(body []byte) []byte {
	var buf bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression) // a valid level never fails
	_, _ = zw.Write(body)                                    // writes to a buffer never fail
	_ = zw.Close()
	return buf.Bytes()
}

func (p page) file(urlPath string) (pageFile, bool) {
	if draw, ok := p.icons[urlPath]; ok {
		return pageFile{body: draw(), contentType: "image/png"}, true
	}
	if urlPath == "/sw.js" {
		return pageFile{body: p.sw(), contentType: "text/javascript; charset=utf-8"}, true
	}
	f, ok := p.files[urlPath]
	return f, ok
}

// withAppLinks adds the manifest and the service worker to a page build that
// lacks them, so any build installs as an app.
func withAppLinks(index []byte) []byte {
	html := string(index)
	end := strings.Index(html, "</head>")
	if end < 0 {
		return index
	}
	var add strings.Builder
	if !strings.Contains(html, `rel="manifest"`) {
		add.WriteString(`<link rel="manifest" href="/manifest.webmanifest">` + "\n")
		add.WriteString(`<meta name="theme-color" content="#ffffff" media="(prefers-color-scheme: light)">` + "\n")
		add.WriteString(`<meta name="theme-color" content="#0d1117" media="(prefers-color-scheme: dark)">` + "\n")
		// Safari fills transparent corners with black; the maskable icon has none
		add.WriteString(`<link rel="apple-touch-icon" href="/icons/maskable-192.png">` + "\n")
	}
	if !strings.Contains(html, "serviceWorker") {
		add.WriteString(`<script>if ("serviceWorker" in navigator) navigator.serviceWorker.register("/sw.js").catch(() => {});</script>` + "\n")
	}
	return []byte(html[:end] + add.String() + html[end:])
}

// serviceWorkerFor fills in the files the service worker keeps, and names its
// cache after the version, the page build and the icons, so a new build
// replaces the old cache.
func serviceWorkerFor(p page, version string) []byte {
	shell := []string{"/"}
	for name, f := range p.files {
		if !f.immutable {
			shell = append(shell, name)
		}
	}
	for name := range p.icons {
		shell = append(shell, name)
	}
	slices.Sort(shell)
	h := sha256.New()
	h.Write([]byte(version))
	h.Write(p.index)
	for _, name := range shell {
		h.Write([]byte(name))
		if draw, ok := p.icons[name]; ok {
			h.Write(draw())
		} else {
			h.Write(p.files[name].body)
		}
	}
	list, _ := json.Marshal(shell) // a list of strings always encodes
	sw := strings.NewReplacer(
		"__CACHE__", "spiffa-"+hex.EncodeToString(h.Sum(nil))[:12],
		"__SHELL__", string(list),
	).Replace(serviceWorker)
	return []byte(sw)
}
