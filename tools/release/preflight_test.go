package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const makefile = "# x\nVERSION  ?= 0.3.0\n"

func local(version string) preflightOptions {
	return preflightOptions{Version: version, Makefile: makefile, Changelog: changelog}
}

func TestPreflightLocal(t *testing.T) {
	pre, err := preflight(context.Background(), local("0.3.0"))
	if err != nil || pre {
		t.Errorf("preflight(0.3.0) = %v, %v; want false, nil", pre, err)
	}

	rc := strings.NewReplacer("0.3.0", "0.3.0-rc.1")
	o := preflightOptions{Version: "0.3.0-rc.1", Makefile: rc.Replace(makefile), Changelog: rc.Replace(changelog)}
	if pre, err = preflight(context.Background(), o); err != nil || !pre {
		t.Errorf("preflight(0.3.0-rc.1) = %v, %v; want true, nil", pre, err)
	}

	for _, c := range []struct {
		edit func(*preflightOptions)
		want string
	}{
		{func(o *preflightOptions) { o.Version = "0.3.1" }, "the version 0.3.1 is not the Makefile's VERSION 0.3.0"},
		{func(o *preflightOptions) { o.Version = "v0.3.0" }, "without the v"},
		{func(o *preflightOptions) { o.Makefile = "" }, "no VERSION ?= line"},
		{func(o *preflightOptions) { o.Changelog = "# Changes\n\n## 0.2.4\n\n- c\n" }, "CHANGELOG.md's newest section is 0.2.4, not 0.3.0"},
		{func(o *preflightOptions) { o.Changelog = "# Changes\n" }, "CHANGELOG.md has no section for a version, so none for 0.3.0"},
		{func(o *preflightOptions) { o.Changelog = "## 0.3.0\n\n## 0.2.4\n\n- c\n" }, `the "## 0.3.0" section is empty`},
	} {
		o := local("0.3.0")
		c.edit(&o)
		_, err := preflight(context.Background(), o)
		wantError(t, err, c.want)
	}
}

// onGitHub is a preflight of 0.3.0 from main against f.
func onGitHub(f *fakeGitHub) preflightOptions {
	o := local("0.3.0")
	o.Ref, o.GitHub = "refs/heads/main", &f.github
	return o
}

func TestPreflightGitHubRefusesAnotherRef(t *testing.T) {
	for _, ref := range []string{"refs/heads/feat/x", "refs/tags/main", "main", ""} {
		f := newFakeGitHub(t)
		o := onGitHub(f)
		o.Ref = ref
		_, err := preflight(context.Background(), o)
		wantError(t, err, "releases run only from main")
		wantRequests(t, f.requests(false))
	}
}

func TestPreflightGitHubRefusesExistingTag(t *testing.T) {
	f := newFakeGitHub(t)
	f.tags = []string{"v0.3.0"}
	_, err := preflight(context.Background(), onGitHub(f))
	wantError(t, err, "the tag v0.3.0 exists already")
	wantRequests(t, f.requests(false), "GET /repos/o/r/git/ref/tags/v0.3.0")
}

func TestPreflightGitHubRefusesPublishedRelease(t *testing.T) {
	f := newFakeGitHub(t, release{ID: 7, TagName: "v0.3.0"})
	_, err := preflight(context.Background(), onGitHub(f))
	wantError(t, err, "v0.3.0 is released already")
}

func TestPreflightGitHubAcceptsDraft(t *testing.T) {
	f := newFakeGitHub(t, release{ID: 6, TagName: "v0.2.4"}, draftOf(7, "abc"))
	if _, err := preflight(context.Background(), onGitHub(f)); err != nil {
		t.Error(err)
	}
	wantRequests(t, f.requests(true))
}

// The local checks need no network, so they fail before the first request.
func TestPreflightChecksLocallyFirst(t *testing.T) {
	f := newFakeGitHub(t)
	o := onGitHub(f)
	o.Version = "0.3.1"
	_, err := preflight(context.Background(), o)
	wantError(t, err, "is not the Makefile's VERSION")
	wantRequests(t, f.requests(false))
}

func TestPreflightPublishRefusesUnreleased(t *testing.T) {
	f := newFakeGitHub(t)
	o := onGitHub(f)
	o.Changelog = "# Changes\n\n## Unreleased\n\n- x\n\n## 0.3.0\n\n- a\n"
	if _, err := preflight(context.Background(), o); err != nil {
		t.Errorf("a draft run with an Unreleased section: %v", err)
	}
	o.Publish = true
	_, err := preflight(context.Background(), o)
	wantError(t, err, "CHANGELOG.md still has an Unreleased section: rename it ## 0.3.0")
	// an empty one says nothing that the release would leave out
	o.Changelog = "# Changes\n\n## Unreleased\n\n## 0.3.0\n\n- a\n"
	if _, err := preflight(context.Background(), o); err != nil {
		t.Errorf("a release with an empty Unreleased section: %v", err)
	}
}

// inCheckout runs the tool in a folder that holds only a Makefile and a
// CHANGELOG.md of 0.3.0.
func inCheckout(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	dir := t.TempDir()
	for name, text := range map[string]string{"Makefile": makefile, "CHANGELOG.md": changelog} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(dir)
	var out, errOut bytes.Buffer
	code = run(args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestPreflightWritesOutputs(t *testing.T) {
	output := filepath.Join(t.TempDir(), "output")
	newFakeGitHub(t).environment(t)
	code, _, errOut := inCheckout(t, "preflight", "--version", "0.3.0", "--github", "--publish", "--output", output)
	if code != 0 || errOut != "" {
		t.Fatalf("preflight = %d, %q", code, errOut)
	}
	if b, err := os.ReadFile(output); err != nil || string(b) != "version=0.3.0\nprerelease=false\n" {
		t.Errorf("the outputs are %q, %v", b, err)
	}
	// GitHub's file has the outputs of the steps before
	if code, _, errOut := inCheckout(t, "preflight", "--version", "0.3.0", "--output", output); code != 0 {
		t.Fatalf("preflight = %d, %q", code, errOut)
	}
	if b, _ := os.ReadFile(output); strings.Count(string(b), "version=0.3.0\n") != 2 {
		t.Errorf("the second run did not append: %q", b)
	}
}

func TestPreflightCommandFails(t *testing.T) {
	output := filepath.Join(t.TempDir(), "output")
	f := newFakeGitHub(t)
	f.environment(t)
	for _, c := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"--version", "0.3.1", "--output", output}, 1, "release: the version 0.3.1 is not the Makefile's VERSION 0.3.0"},
		{nil, 2, "preflight needs --version"},
		{[]string{"--version", "0.3.0", "--publish"}, 2, "--publish goes with --github"},
		{[]string{"--version", "0.3.0", "now"}, 2, "preflight takes no argument"},
	} {
		code, _, errOut := inCheckout(t, append([]string{"preflight"}, c.args...)...)
		if code != c.code || !strings.Contains(errOut, c.want) {
			t.Errorf("preflight %q = %d, %q; want %d and %q", c.args, code, errOut, c.code, c.want)
		}
	}
	t.Setenv("GITHUB_REF", "refs/heads/feat/x")
	if code, _, errOut := inCheckout(t, "preflight", "--version", "0.3.0", "--github"); code != 1 || !strings.Contains(errOut, "only from main") {
		t.Errorf("preflight --github from a branch = %d, %q", code, errOut)
	}
	if _, err := os.Stat(output); err == nil {
		t.Error("a preflight that failed wrote outputs")
	}
	wantRequests(t, f.requests(false))
}
