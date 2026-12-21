package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// filesFor writes a release's files for version into a folder of their own.
func filesFor(t *testing.T, version string) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range releaseFiles(version, true) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("the bytes of "+name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func draftOptionsFor(t *testing.T, f *fakeGitHub, version string) draftOptions {
	return draftOptions{Version: version, Commit: "abc", Dir: filesFor(t, version), MacOS: true, GitHub: &f.github,
		Changelog: strings.ReplaceAll("## 0.3.0\n\n- a, see [it](docs/a.md)\n", "0.3.0", version)}
}

func sentRelease(t *testing.T, c call) releaseInput {
	t.Helper()
	var in releaseInput
	if err := json.Unmarshal([]byte(c.Body), &in); err != nil {
		t.Fatalf("%s: %v", c.Body, err)
	}
	return in
}

var newDraft = releaseInput{TagName: "v0.3.0", TargetCommitish: "abc", Name: "Spiffa 0.3.0",
	Body: "- a, see [it](https://github.com/o/r/blob/v0.3.0/docs/a.md)", Draft: true}

func TestReleaseFiles(t *testing.T) {
	want := []string{"SHA256SUMS", "Spiffa_0.3.0_universal.dmg", "Spiffa_0.3.0_x64-setup.exe"}
	if got := releaseFiles("0.3.0", true); !reflect.DeepEqual(got, want) {
		t.Errorf("releaseFiles(0.3.0, true) = %v, want %v", got, want)
	}
}

func TestDraftCreatesOne(t *testing.T) {
	f := newFakeGitHub(t, release{ID: 6, TagName: "v0.2.4"})
	r, err := draft(context.Background(), draftOptionsFor(t, f, "0.3.0"))
	if err != nil {
		t.Fatal(err)
	}
	if r.HTMLURL != f.url+"/o/r/releases/tag/v0.3.0" {
		t.Errorf("draft() gave the address %s", r.HTMLURL)
	}
	wantRequests(t, f.requests(true),
		"POST /repos/o/r/releases",
		"POST /uploads/repos/o/r/releases/101/assets?name=SHA256SUMS",
		"POST /uploads/repos/o/r/releases/101/assets?name=Spiffa_0.3.0_universal.dmg",
		"POST /uploads/repos/o/r/releases/101/assets?name=Spiffa_0.3.0_x64-setup.exe")
	if got := sentRelease(t, f.calls[1]); got != newDraft {
		t.Errorf("created %+v, want %+v", got, newDraft)
	}
	if got := f.last(t, "POST").Body; got != "the bytes of Spiffa_0.3.0_x64-setup.exe" {
		t.Errorf("uploaded %q", got)
	}
}

// The draft's old files go before it names the new commit, so a run that
// breaks off never leaves a draft of this commit that holds another's files.
func TestDraftUpdatesTheOneDraft(t *testing.T) {
	old := draftOf(7, "old")
	old.Assets = old.Assets[:2]
	f := newFakeGitHub(t, old)
	if _, err := draft(context.Background(), draftOptionsFor(t, f, "0.3.0")); err != nil {
		t.Fatal(err)
	}
	wantRequests(t, f.requests(true),
		"DELETE /repos/o/r/releases/assets/70",
		"DELETE /repos/o/r/releases/assets/71",
		"PATCH /repos/o/r/releases/7",
		"POST /uploads/repos/o/r/releases/7/assets?name=SHA256SUMS",
		"POST /uploads/repos/o/r/releases/7/assets?name=Spiffa_0.3.0_universal.dmg",
		"POST /uploads/repos/o/r/releases/7/assets?name=Spiffa_0.3.0_x64-setup.exe")
	if got := sentRelease(t, f.last(t, "PATCH")); got != newDraft {
		t.Errorf("updated to %+v, want %+v", got, newDraft)
	}
}

func TestDraftRefusesTwoDrafts(t *testing.T) {
	f := newFakeGitHub(t, draftOf(7, "abc"), draftOf(8, "abc"))
	_, err := draft(context.Background(), draftOptionsFor(t, f, "0.3.0"))
	wantError(t, err, "2 draft releases for v0.3.0: the maintainer deletes the extra one")
	wantRequests(t, f.requests(true))
}

func TestDraftRefusesAPublishedVersion(t *testing.T) {
	f := newFakeGitHub(t, release{ID: 7, TagName: "v0.3.0"})
	_, err := draft(context.Background(), draftOptionsFor(t, f, "0.3.0"))
	wantError(t, err, "v0.3.0 is released already")
	wantRequests(t, f.requests(true))
}

func TestDraftMarksAPrerelease(t *testing.T) {
	f := newFakeGitHub(t)
	if _, err := draft(context.Background(), draftOptionsFor(t, f, "0.3.0-rc.1")); err != nil {
		t.Fatal(err)
	}
	if in := sentRelease(t, f.calls[1]); !in.Prerelease || in.TagName != "v0.3.0-rc.1" {
		t.Errorf("created %+v, want a prerelease", in)
	}
}

func TestDraftUploadsOnlyAReleasesFiles(t *testing.T) {
	for want, edit := range map[string]func(dir string) error{
		"Spiffa_0.3.0_universal.dmg is missing": func(dir string) error { return os.Remove(filepath.Join(dir, "Spiffa_0.3.0_universal.dmg")) },
		"unexpected file spiffa.deb":            func(dir string) error { return os.WriteFile(filepath.Join(dir, "spiffa.deb"), nil, 0o644) },
		"unexpected file more":                  func(dir string) error { return os.Mkdir(filepath.Join(dir, "more"), 0o755) },
	} {
		f := newFakeGitHub(t)
		o := draftOptionsFor(t, f, "0.3.0")
		if err := edit(o.Dir); err != nil {
			t.Fatal(err)
		}
		_, err := draft(context.Background(), o)
		wantError(t, err, want)
		wantRequests(t, f.requests(false))
	}
}

// What the workflow's release job runs, twice over: a draft run, then the
// run of another commit that publishes.
func TestDraftThenPublishCommands(t *testing.T) {
	f := newFakeGitHub(t)
	f.environment(t)
	dir := filesFor(t, "0.3.0")
	first, second := strings.Repeat("1", 40), strings.Repeat("2", 40)
	address := f.url + "/o/r/releases/tag/v0.3.0\n"
	for _, commit := range []string{first, second} {
		code, out, errOut := inCheckout(t, "draft", "--version", "0.3.0", "--macos", "--commit", commit, "--dir", dir)
		if code != 0 || out != address {
			t.Fatalf("draft of %s = %d, %q, %q; want its address", commit, code, out, errOut)
		}
	}
	if code, _, errOut := inCheckout(t, "publish", "--version", "0.3.0", "--macos", "--commit", first); code != 1 || !strings.Contains(errOut, "was built from "+second) {
		t.Errorf("publish of the first commit = %d, %q", code, errOut)
	}
	code, out, errOut := inCheckout(t, "publish", "--version", "0.3.0", "--macos", "--commit", second)
	if code != 0 || out != address {
		t.Fatalf("publish = %d, %q, %q; want the release's address", code, out, errOut)
	}
	if len(f.releases) != 1 || f.releases[0].Draft || f.releases[0].TargetCommitish != second || len(f.releases[0].Assets) != 3 {
		t.Errorf("GitHub has %+v, want one release of the second commit with three files", f.releases)
	}
	if code, _, errOut := inCheckout(t, "publish", "--version", "0.3.0", "--macos", "--commit", second); code != 1 || !strings.Contains(errOut, "v0.3.0 is released already") {
		t.Errorf("publish again = %d, %q", code, errOut)
	}
}

func TestDraftAndPublishCommandsFail(t *testing.T) {
	f := newFakeGitHub(t)
	f.environment(t)
	dir, commit := t.TempDir(), strings.Repeat("1", 40)
	for _, c := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"draft", "--version", "0.3.0", "--commit", commit}, 2, "draft needs --dir"},
		{[]string{"draft", "--version", "0.3.0", "--dir", dir}, 2, "draft needs --commit"},
		{[]string{"publish", "--commit", commit}, 2, "publish needs --version"},
		{[]string{"publish", "--version", "v0.3.0", "--commit", commit}, 1, "without the v"},
		// a branch moves, and the tag would be made where it is then
		{[]string{"publish", "--version", "0.3.0", "--commit", "main"}, 1, `"main" is not a full commit id`},
		{[]string{"draft", "--version", "0.2.5", "--commit", commit, "--dir", dir}, 1, `no "## 0.2.5" section`},
	} {
		code, _, errOut := inCheckout(t, c.args...)
		if code != c.code || !strings.Contains(errOut, c.want) {
			t.Errorf("%q = %d, %q; want %d and %q", c.args, code, errOut, c.code, c.want)
		}
	}
	wantRequests(t, f.requests(false))
}

// Without macOS a release holds the installer and SHA256SUMS alone, and a
// .dmg beside them is as unexpected as any other file.
func TestWindowsOnlyRelease(t *testing.T) {
	if got, want := releaseFiles("0.3.0", false), []string{"SHA256SUMS", "Spiffa_0.3.0_x64-setup.exe"}; !reflect.DeepEqual(got, want) {
		t.Errorf("releaseFiles(0.3.0, no macOS) = %v, want %v", got, want)
	}

	f := newFakeGitHub(t)
	o := draftOptionsFor(t, f, "0.3.0")
	o.MacOS = false
	_, err := draft(context.Background(), o)
	wantError(t, err, "unexpected file Spiffa_0.3.0_universal.dmg")
	wantRequests(t, f.requests(false))
	if err := os.Remove(filepath.Join(o.Dir, "Spiffa_0.3.0_universal.dmg")); err != nil {
		t.Fatal(err)
	}
	if _, err := draft(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	wantRequests(t, f.requests(true),
		"POST /repos/o/r/releases",
		"POST /uploads/repos/o/r/releases/101/assets?name=SHA256SUMS",
		"POST /uploads/repos/o/r/releases/101/assets?name=Spiffa_0.3.0_x64-setup.exe")

	// publish holds the draft to the set it is told
	if _, err := f.github.publishDraft(context.Background(), "v0.3.0", "abc", true); err == nil || !strings.Contains(err.Error(), "Spiffa_0.3.0_universal.dmg is missing") {
		t.Errorf("publish of a Windows-only draft as one with macOS: %v", err)
	}
	if _, err := f.github.publishDraft(context.Background(), "v0.3.0", "abc", false); err != nil {
		t.Errorf("publish of the Windows-only draft: %v", err)
	}

	// and verify
	v := writeDist(t, "0.3.0", func(d *fakeDist) {
		delete(d.release, theDMG)
		d.release["SHA256SUMS"] = sumLine(d.release[theSetup], theSetup)
	})
	v.CLIDir = ""
	if wrong := verify(v); len(wrong) != 1 || !strings.Contains(wrong[0].Error(), theDMG+" is missing") {
		t.Errorf("verify of a Windows-only folder as one with macOS found %v", wrong)
	}
	v.MacOS = false
	if wrong := verify(v); len(wrong) != 0 {
		t.Errorf("verify of a Windows-only folder found %v", wrong)
	}
	v = writeDist(t, "0.3.0", nil)
	v.CLIDir, v.MacOS = "", false
	if got := errors.Join(verify(v)...); got == nil || !strings.Contains(got.Error(), "unexpected file "+theDMG) {
		t.Errorf("verify without macOS of a folder with the .dmg found %v", got)
	}
}
