package api_test

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/store"
)

// versionRoute is the page's route of a version, /a/<slug>/v/<n>, read from
// the end of the path after /a/.
var versionRoute = regexp.MustCompile(`^(.+)/v/([0-9]+)$`)

// parse reads a path after /a/ as the page does: one that ends in /v/<n> is
// version n of the slug before it; any other is a slug.
func parse(path string) (slug string, n int) {
	if m := versionRoute.FindStringSubmatch(path); m != nil {
		n, _ := strconv.Atoi(m[2])
		return m[1], n
	}
	return path, 0
}

// The page's addresses of an asset and of its versions read back as the
// slug and the version they were made from, for every slug the store takes:
// none has a part v followed by a number, which /v/<n> could be mistaken
// for.
func TestAssetURLsParseBack(t *testing.T) {
	const base = "http://127.0.0.1:7531"
	for _, slug := range []string{"char-06", "char-06/head", "tools/feat-spiffa", "v", "hero/v", "v/v", "v2/3", "hero/v/2a", "hero/v/v2", "2/v"} {
		if err := store.CheckSlug(slug); err != nil {
			t.Fatalf("CheckSlug(%q): %v", slug, err)
		}
		for handle, under := range map[string]string{"atlas": "/p/atlas/a/", "": "/p/-/a/"} {
			for _, n := range []int{0, 1, 2, 12} {
				url := api.AssetURL(base, handle, slug, n)
				path, ok := strings.CutPrefix(url, base+under)
				if !ok {
					t.Fatalf("AssetURL(%q, %q, %d) = %q, not under %s", handle, slug, n, url, under)
				}
				if gotSlug, gotN := parse(path); gotSlug != slug || gotN != n {
					t.Errorf("%s reads back as %q v%d, want %q v%d", url, gotSlug, gotN, slug, n)
				}
			}
		}
		thread := api.ThreadURL(base, "atlas", slug, 3, "0123456789abcdef")
		if want := api.AssetURL(base, "atlas", slug, 3) + "#t-01234567"; thread != want {
			t.Errorf("ThreadURL = %q, want %q", thread, want)
		}
	}
	if api.NoProject != store.InNoProject {
		t.Errorf("api.NoProject %q is not the store's %q", api.NoProject, store.InNoProject)
	}
	if got := api.OldAssetURL(base, "char-06", 2); got != base+"/a/char-06/v/2" {
		t.Errorf("OldAssetURL = %q, want the old /a/ address", got)
	}
	// a slug whose address could read back as another asset's version
	for _, slug := range []string{"hero/v/2", "v/1", "hero/v/10/head"} {
		if err := store.CheckSlug(slug); err == nil {
			t.Errorf("CheckSlug(%q) takes a slug with a part v followed by a number", slug)
		}
	}
}

// LinksFor gives both links to a page with the paths ProjectURL, AssetURL
// and ThreadURL make: the remote one on the remote address, none while
// there is none.
func TestLinksFor(t *testing.T) {
	const base, host = "http://127.0.0.1:7531", "spiffa-test.trycloudflare.com"
	for _, c := range []struct {
		handle, slug string
		n            int
		thread       string
		path         string
	}{
		{"", "", 0, "", "/projects"},
		{"atlas", "", 0, "", "/p/atlas/"},
		{"atlas", "char-06/head", 0, "", "/p/atlas/a/char-06/head"},
		{"atlas", "char-06/head", 3, "", "/p/atlas/a/char-06/head/v/3"},
		{"atlas", "char-06", 2, "0123456789abcdef", "/p/atlas/a/char-06/v/2#t-01234567"},
		{"", "char-06", 2, "", "/p/-/a/char-06/v/2"},
		{"", "char-06", 2, "0123456789abcdef", "/p/-/a/char-06/v/2#t-01234567"},
	} {
		want := api.Links{Local: base + c.path, Remote: "https://" + host + c.path}
		if got := api.LinksFor(base, host, c.handle, c.slug, c.n, c.thread); got != want {
			t.Errorf("LinksFor(%q, %q, %d, %q) = %+v, want %+v", c.handle, c.slug, c.n, c.thread, got, want)
		}
		if got := api.LinksFor(base, "", c.handle, c.slug, c.n, c.thread); got != (api.Links{Local: base + c.path}) {
			t.Errorf("LinksFor(%q, %q, %d, %q) without a remote address = %+v, want no remote link", c.handle, c.slug, c.n, c.thread, got)
		}
	}
	if got, want := api.LinksFor(base, host, "atlas", "char-06", 2, "0123456789abcdef").Local, api.ThreadURL(base, "atlas", "char-06", 2, "0123456789abcdef"); got != want {
		t.Errorf("the local link %q, want ThreadURL's %q", got, want)
	}
	if data, err := json.Marshal(api.LinksFor(base, "", "atlas", "char-06", 0, "")); err != nil || string(data) != `{"local":"`+base+`/p/atlas/a/char-06","remote":""}` {
		t.Errorf("Links as JSON: %s %v", data, err)
	}
}

// A request's row is in its project's Requests view, and a machine
// request's in /requests.
func TestRequestURL(t *testing.T) {
	const base = "http://127.0.0.1:7531"
	for handle, want := range map[string]string{"atlas": base + "/p/atlas/requests#r-01234567", "": base + "/requests#r-01234567"} {
		if got := api.RequestURL(base, handle, "0123456789abcdef"); got != want {
			t.Errorf("RequestURL(%q) = %q, want %q", handle, got, want)
		}
	}
}
