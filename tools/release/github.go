package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	callTimeout   = time.Minute
	uploadTimeout = 10 * time.Minute // a file of about 100 MB
	perPage       = 100              // the most GitHub gives
)

// release is what GitHub tells of one.
type release struct {
	ID              int64   `json:"id"`
	TagName         string  `json:"tag_name"`
	Name            string  `json:"name"`
	Draft           bool    `json:"draft"`
	Prerelease      bool    `json:"prerelease"`
	TargetCommitish string  `json:"target_commitish"`
	HTMLURL         string  `json:"html_url"`
	UploadURL       string  `json:"upload_url"`
	Assets          []asset `json:"assets"`
}

// asset is a file of a release.
type asset struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	State string `json:"state"` // "uploaded", or "starter" when an upload broke off
}

// releaseInput is what GitHub is told of a release.
type releaseInput struct {
	TagName         string `json:"tag_name"`
	TargetCommitish string `json:"target_commitish"`
	Name            string `json:"name"`
	Body            string `json:"body"`
	Draft           bool   `json:"draft"`
	Prerelease      bool   `json:"prerelease"`
}

// github is GitHub's REST API for the releases of one repository.
type github struct {
	api, repo, token string
	client           *http.Client
}

// githubFromEnv is the repository the environment names, as GitHub Actions
// sets it: GITHUB_REPOSITORY, at GITHUB_API_URL when that is set, with the
// token in GITHUB_TOKEN, which a step has to ask for.
func githubFromEnv() (github, error) {
	for _, name := range []string{"GITHUB_REPOSITORY", "GITHUB_TOKEN"} {
		if os.Getenv(name) == "" {
			return github{}, fmt.Errorf("%s is not set", name)
		}
	}
	repo, err := repository("")
	if err != nil {
		return github{}, err
	}
	api := cmp.Or(os.Getenv("GITHUB_API_URL"), "https://api.github.com")
	return github{api: strings.TrimRight(api, "/"), repo: repo, token: os.Getenv("GITHUB_TOKEN"), client: http.DefaultClient}, nil
}

// statusError is an answer that is not a 2xx.
type statusError struct {
	request, status, message string
	code                     int
}

func (e *statusError) Error() string {
	return fmt.Sprintf("GitHub answered %s with %s: %s", e.request, e.status, e.message)
}

// do sends req and reads the JSON of the answer into out, unless out is nil.
func (g github) do(req *http.Request, out any) error {
	req.Header.Set("Authorization", "Bearer "+g.token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	resp, err := g.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("%s %s: %w", req.Method, req.URL.Path, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		var said struct {
			Message string          `json:"message"`
			Errors  json.RawMessage `json:"errors"` // what is wrong with the request, in a 422
		}
		_ = json.Unmarshal(body, &said)
		if len(said.Errors) > 0 {
			said.Message += " " + string(said.Errors)
		}
		return &statusError{req.Method + " " + req.URL.Path, resp.Status, said.Message, resp.StatusCode}
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("%s %s: %w", req.Method, req.URL.Path, err)
	}
	return nil
}

// call sends in as JSON, unless it is nil, to a path of the repository.
func (g github) call(ctx context.Context, method, path string, in, out any) error {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, g.api+"/repos/"+g.repo+path, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return g.do(req, out)
}

func (g github) tagExists(ctx context.Context, tag string) (bool, error) {
	err := g.call(ctx, "GET", "/git/ref/tags/"+tag, nil, nil)
	if status, ok := errors.AsType[*statusError](err); ok && status.code == http.StatusNotFound {
		return false, nil
	}
	return err == nil, err
}

// releases lists the repository's releases, drafts among them when the token
// may write them: GitHub shows no one else a draft.
func (g github) releases(ctx context.Context) ([]release, error) {
	var all []release
	for page := 1; ; page++ {
		var some []release
		if err := g.call(ctx, "GET", fmt.Sprintf("/releases?per_page=%d&page=%d", perPage, page), nil, &some); err != nil {
			return nil, err
		}
		all = append(all, some...)
		if len(some) < perPage {
			return all, nil
		}
	}
}

func (g github) createRelease(ctx context.Context, in releaseInput) (release, error) {
	var r release
	err := g.call(ctx, "POST", "/releases", in, &r)
	return r, err
}

func (g github) updateRelease(ctx context.Context, id int64, in releaseInput) (release, error) {
	var r release
	err := g.call(ctx, "PATCH", fmt.Sprintf("/releases/%d", id), in, &r)
	return r, err
}

func (g github) deleteAsset(ctx context.Context, id int64) error {
	return g.call(ctx, "DELETE", fmt.Sprintf("/releases/assets/%d", id), nil, nil)
}

// uploadAsset adds the file at path to r under its own name.
func (g github) uploadAsset(ctx context.Context, r release, path string) error {
	ctx, cancel := context.WithTimeout(ctx, uploadTimeout)
	defer cancel()
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	address, _, _ := strings.Cut(r.UploadURL, "{") // it ends in {?name,label}
	address += "?" + url.Values{"name": {filepath.Base(path)}}.Encode()
	req, err := http.NewRequestWithContext(ctx, "POST", address, f)
	if err != nil {
		return err
	}
	req.ContentLength = info.Size() // which Go does not take from a file itself
	req.Header.Set("Content-Type", "application/octet-stream")
	return g.do(req, nil)
}

// draftFor returns the one draft for tag, or nil when there is none. It
// refuses a tag that is released, and more than one draft.
func (g github) draftFor(ctx context.Context, tag string) (*release, error) {
	all, err := g.releases(ctx)
	if err != nil {
		return nil, err
	}
	var drafts []release
	for _, r := range all {
		switch {
		case r.TagName != tag:
		case !r.Draft:
			return nil, fmt.Errorf("%s is released already", tag)
		default:
			drafts = append(drafts, r)
		}
	}
	switch len(drafts) {
	case 0:
		return nil, nil
	case 1:
		return &drafts[0], nil
	}
	return nil, fmt.Errorf("there are %d draft releases for %s: the maintainer deletes the extra one", len(drafts), tag)
}

// publishDraft turns the one draft for tag into a release, on which GitHub
// makes the tag at the draft's commit. It refuses a draft of another commit,
// and one that does not hold a release's files.
func (g github) publishDraft(ctx context.Context, tag, commit string, macos bool) (release, error) {
	d, err := g.draftFor(ctx, tag)
	if err != nil {
		return release{}, err
	}
	if d == nil {
		return release{}, fmt.Errorf("there is no draft release for %s", tag)
	}
	if d.TargetCommitish != commit {
		return release{}, fmt.Errorf("the draft of %s was built from %s, not %s", tag, d.TargetCommitish, commit)
	}
	var names []string
	var wrong []error
	for _, a := range d.Assets {
		names = append(names, a.Name)
		if a.State != "uploaded" {
			wrong = append(wrong, fmt.Errorf("%s is not whole: its upload broke off", a.Name))
		}
	}
	wrong = append(wrong, checkNames(strings.TrimPrefix(tag, "v"), macos, names)...)
	if err := errors.Join(wrong...); err != nil {
		return release{}, fmt.Errorf("the draft of %s: %w", tag, err)
	}
	var r release
	err = g.call(ctx, "PATCH", fmt.Sprintf("/releases/%d", d.ID), struct {
		Draft bool `json:"draft"`
	}{false}, &r)
	return r, err
}
