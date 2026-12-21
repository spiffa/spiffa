package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// call is a request the fake GitHub got.
type call struct {
	Method, URI string
	Header      http.Header
	Length      int64
	Body        string
}

// fakeGitHub answers GitHub's releases API for the repository o/r from
// memory, on loopback, and records every request. It knows only the routes
// the tool uses: any other is a 404, as a missing tag is.
type fakeGitHub struct {
	github github // a client of it

	mu       sync.Mutex
	url      string
	tags     []string
	releases []release
	calls    []call
	fail     map[string]int // a status to answer "METHOD path" with, message "boom"
	nextID   int64
}

func newFakeGitHub(t *testing.T, releases ...release) *fakeGitHub {
	t.Helper()
	f := &fakeGitHub{releases: releases, fail: map[string]int{}, nextID: 100}
	s := httptest.NewServer(f)
	t.Cleanup(s.Close)
	f.url = s.URL
	for i := range f.releases {
		f.address(&f.releases[i])
	}
	f.github = github{api: s.URL, repo: "o/r", token: "tok", client: s.Client()}
	return f
}

// address gives r the addresses GitHub gives a release.
func (f *fakeGitHub) address(r *release) {
	r.HTMLURL = fmt.Sprintf("%s/o/r/releases/tag/%s", f.url, r.TagName)
	r.UploadURL = fmt.Sprintf("%s/uploads/repos/o/r/releases/%d/assets{?name,label}", f.url, r.ID)
}

func (f *fakeGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call{r.Method, r.URL.RequestURI(), r.Header, r.ContentLength, string(body)})
	answer := func(status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	if status, ok := f.fail[r.Method+" "+r.URL.Path]; ok {
		answer(status, map[string]string{"message": "boom"})
		return
	}
	at := func(id string) int {
		return slices.IndexFunc(f.releases, func(rel release) bool { return strconv.FormatInt(rel.ID, 10) == id })
	}
	path, upload := strings.CutPrefix(r.URL.Path, "/uploads")
	path = strings.TrimPrefix(path, "/repos/o/r")
	parts := strings.Split(strings.Trim(path, "/"), "/")
	switch {
	case upload && r.Method == "POST" && len(parts) == 3 && parts[2] == "assets" && at(parts[1]) >= 0:
		rel := &f.releases[at(parts[1])]
		f.nextID++
		a := asset{ID: f.nextID, Name: r.URL.Query().Get("name"), State: "uploaded"}
		rel.Assets = append(rel.Assets, a)
		answer(201, a)
	case r.Method == "GET" && strings.HasPrefix(path, "/git/ref/tags/"):
		if !slices.Contains(f.tags, strings.TrimPrefix(path, "/git/ref/tags/")) {
			answer(404, map[string]string{"message": "Not Found"})
			return
		}
		answer(200, map[string]string{"ref": strings.TrimPrefix(path, "/git/ref/")})
	case r.Method == "GET" && path == "/releases":
		per, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		from := min((page-1)*per, len(f.releases))
		answer(200, f.releases[from:min(from+per, len(f.releases))])
	case r.Method == "POST" && path == "/releases":
		f.nextID++
		rel := release{ID: f.nextID}
		_ = json.Unmarshal(body, &rel)
		f.address(&rel)
		f.releases = append(f.releases, rel)
		answer(201, rel)
	case r.Method == "PATCH" && len(parts) == 2 && at(parts[1]) >= 0:
		rel := &f.releases[at(parts[1])]
		_ = json.Unmarshal(body, rel)
		f.address(rel)
		answer(200, *rel)
	case r.Method == "DELETE" && len(parts) == 3 && parts[1] == "assets":
		for i := range f.releases {
			f.releases[i].Assets = slices.DeleteFunc(f.releases[i].Assets, func(a asset) bool {
				return strconv.FormatInt(a.ID, 10) == parts[2]
			})
		}
		w.WriteHeader(204)
	default:
		answer(404, map[string]string{"message": "Not Found"})
	}
}

// requests lists the requests so far as "METHOD URI", without the GETs when
// writes is set.
func (f *fakeGitHub) requests(writes bool) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, c := range f.calls {
		if !writes || c.Method != "GET" {
			out = append(out, c.Method+" "+c.URI)
		}
	}
	return out
}

// last is the newest request with that method.
func (f *fakeGitHub) last(t *testing.T, method string) call {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range slices.Backward(f.calls) {
		if c.Method == method {
			return c
		}
	}
	t.Fatalf("no %s among the %d requests", method, len(f.calls))
	return call{}
}

// environment points the tool's commands at f, as the workflow's env does at
// GitHub.
func (f *fakeGitHub) environment(t *testing.T) {
	t.Helper()
	t.Setenv("GITHUB_API_URL", f.url)
	t.Setenv("GITHUB_REPOSITORY", "o/r")
	t.Setenv("GITHUB_TOKEN", "tok")
	t.Setenv("GITHUB_REF", "refs/heads/main")
}

func wantError(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("error %v, want one containing %q", err, want)
	}
}

func wantRequests(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("requests\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

func TestGitHubFromEnv(t *testing.T) {
	t.Setenv("GITHUB_API_URL", "")
	t.Setenv("GITHUB_REPOSITORY", "o/r")
	t.Setenv("GITHUB_TOKEN", "tok")
	g, err := githubFromEnv()
	if err != nil || g.api != "https://api.github.com" || g.repo != "o/r" || g.token != "tok" {
		t.Errorf("githubFromEnv() = %s, %s, %v; want GitHub's own API, o/r, no error", g.api, g.repo, err)
	}
	t.Setenv("GITHUB_API_URL", "http://127.0.0.1:1/api/")
	if g, _ := githubFromEnv(); g.api != "http://127.0.0.1:1/api" {
		t.Errorf("the API address is %s, want GITHUB_API_URL's without its last slash", g.api)
	}
	for _, name := range []string{"GITHUB_REPOSITORY", "GITHUB_TOKEN"} {
		old := os.Getenv(name)
		t.Setenv(name, "")
		_, err := githubFromEnv()
		wantError(t, err, name)
		t.Setenv(name, old)
	}
	t.Setenv("GITHUB_REPOSITORY", "o")
	_, err = githubFromEnv()
	wantError(t, err, `the repository "o" is not OWNER/NAME`)
}

func TestRequestsCarryTheHeadersGitHubAsksFor(t *testing.T) {
	f := newFakeGitHub(t)
	if _, err := f.github.releases(context.Background()); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"Authorization":        "Bearer tok",
		"Accept":               "application/vnd.github+json",
		"X-GitHub-Api-Version": "2022-11-28",
	} {
		if got := f.last(t, "GET").Header.Get(name); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
}

func TestTagExists(t *testing.T) {
	f := newFakeGitHub(t)
	f.tags = []string{"v0.3.0"}
	for tag, want := range map[string]bool{"v0.3.0": true, "v0.3.1": false} {
		if got, err := f.github.tagExists(context.Background(), tag); got != want || err != nil {
			t.Errorf("tagExists(%s) = %v, %v; want %v", tag, got, err, want)
		}
	}
	// a server that cannot tell is no "there is no such tag"
	f.fail["GET /repos/o/r/git/ref/tags/v0.3.1"] = 503
	_, err := f.github.tagExists(context.Background(), "v0.3.1")
	wantError(t, err, "503")
}

func TestReleasesFollowsPages(t *testing.T) {
	var all []release
	for i := range 101 {
		all = append(all, release{ID: int64(i + 1), TagName: fmt.Sprintf("v0.0.%d", i)})
	}
	f := newFakeGitHub(t, all...)
	got, err := f.github.releases(context.Background())
	if err != nil || len(got) != 101 || got[100].TagName != "v0.0.100" {
		t.Fatalf("releases() = %d of them, %v; want all 101", len(got), err)
	}
	wantRequests(t, f.requests(false), "GET /repos/o/r/releases?per_page=100&page=1", "GET /repos/o/r/releases?per_page=100&page=2")
}

func TestGitHubErrorCarriesStatus(t *testing.T) {
	f := newFakeGitHub(t)
	f.fail["GET /repos/o/r/releases"] = 500
	_, err := f.github.releases(context.Background())
	wantError(t, err, "500")
	wantError(t, err, "boom")
	if strings.Contains(err.Error(), "tok") {
		t.Errorf("the error shows the token: %v", err)
	}
}

// GitHub says what is wrong with a request beside its message.
func TestGitHubErrorCarriesWhatIsInvalid(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(422)
		fmt.Fprint(w, `{"message":"Validation Failed","errors":[{"resource":"ReleaseAsset","code":"already_exists","field":"name"}]}`)
	}))
	defer s.Close()
	g := github{api: s.URL, repo: "o/r", token: "tok", client: s.Client()}
	_, err := g.createRelease(context.Background(), releaseInput{})
	wantError(t, err, "Validation Failed")
	wantError(t, err, "already_exists")
}

func TestUploadSendsTheFile(t *testing.T) {
	f := newFakeGitHub(t, release{ID: 7, TagName: "v0.3.0", Draft: true})
	path := filepath.Join(t.TempDir(), "a b+c.dmg")
	if err := os.WriteFile(path, []byte("the file's\x00bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := f.github.uploadAsset(context.Background(), f.releases[0], path); err != nil {
		t.Fatal(err)
	}
	c := f.last(t, "POST")
	if want := "/uploads/repos/o/r/releases/7/assets?" + (url.Values{"name": {"a b+c.dmg"}}).Encode(); c.URI != want {
		t.Errorf("uploaded to %s, want %s", c.URI, want)
	}
	if got := f.releases[0].Assets[0].Name; got != "a b+c.dmg" {
		t.Errorf("the file arrived as %q", got)
	}
	if c.Body != "the file's\x00bytes" || c.Header.Get("Content-Type") != "application/octet-stream" {
		t.Errorf("sent %q as %s, want the file's bytes as application/octet-stream", c.Body, c.Header.Get("Content-Type"))
	}
	// GitHub takes no upload whose length it is not told
	if c.Length != int64(len(c.Body)) {
		t.Errorf("Content-Length %d, want %d", c.Length, len(c.Body))
	}
	if got := c.Header.Get("Authorization"); got != "Bearer tok" {
		t.Errorf("Authorization %q", got)
	}
}

// draftOf is a draft of 0.3.0 that holds a release's files.
func draftOf(id int64, commit string) release {
	r := release{ID: id, TagName: "v0.3.0", Name: "Spiffa 0.3.0", Draft: true, TargetCommitish: commit}
	for i, name := range releaseFiles("0.3.0", true) {
		r.Assets = append(r.Assets, asset{ID: id*10 + int64(i), Name: name, State: "uploaded"})
	}
	return r
}

func TestPublishDraft(t *testing.T) {
	f := newFakeGitHub(t, release{ID: 6, TagName: "v0.2.4"}, draftOf(7, "abc"))
	r, err := f.github.publishDraft(context.Background(), "v0.3.0", "abc", true)
	if err != nil {
		t.Fatal(err)
	}
	if r.HTMLURL != f.url+"/o/r/releases/tag/v0.3.0" || r.Draft {
		t.Errorf("publishDraft = %+v, want the release's address and no draft", r)
	}
	wantRequests(t, f.requests(true), "PATCH /repos/o/r/releases/7")
	if c := f.last(t, "PATCH"); c.Body != `{"draft":false}` || c.Header.Get("Authorization") != "Bearer tok" ||
		c.Header.Get("X-GitHub-Api-Version") != "2022-11-28" {
		t.Errorf("sent %s with %v", c.Body, c.Header)
	}
}

func TestPublishDraftRefusesStale(t *testing.T) {
	f := newFakeGitHub(t, draftOf(7, "def"))
	_, err := f.github.publishDraft(context.Background(), "v0.3.0", "abc", true)
	wantError(t, err, "the draft of v0.3.0 was built from def, not abc")
	wantRequests(t, f.requests(true))
}

func TestPublishDraftNeedsExactlyOne(t *testing.T) {
	for _, c := range []struct {
		releases []release
		want     string
	}{
		{[]release{{ID: 6, TagName: "v0.2.4", Draft: true}}, "no draft release for v0.3.0"},
		{[]release{draftOf(7, "abc"), draftOf(8, "abc")}, "2 draft releases for v0.3.0"},
		{[]release{{ID: 7, TagName: "v0.3.0"}}, "v0.3.0 is released already"},
		{[]release{draftOf(8, "abc"), {ID: 7, TagName: "v0.3.0"}}, "v0.3.0 is released already"},
	} {
		f := newFakeGitHub(t, c.releases...)
		_, err := f.github.publishDraft(context.Background(), "v0.3.0", "abc", true)
		wantError(t, err, c.want)
		wantRequests(t, f.requests(true))
	}
}

// A draft whose upload broke off, or that someone added a file to, is not
// what a release holds.
func TestPublishDraftRefusesOtherFiles(t *testing.T) {
	missing, half, extra := draftOf(7, "abc"), draftOf(7, "abc"), draftOf(7, "abc")
	missing.Assets = missing.Assets[1:]
	half.Assets[0].State = "starter"
	extra.Assets = append(extra.Assets, asset{ID: 9, Name: "spiffa_0.3.0_linux_amd64.tar.gz", State: "uploaded"})
	for want, r := range map[string]release{
		"SHA256SUMS is missing":                           missing,
		"SHA256SUMS is not whole":                         half,
		"unexpected file spiffa_0.3.0_linux_amd64.tar.gz": extra,
	} {
		f := newFakeGitHub(t, r)
		_, err := f.github.publishDraft(context.Background(), "v0.3.0", "abc", true)
		wantError(t, err, want)
		wantRequests(t, f.requests(true))
	}
}
