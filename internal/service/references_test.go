package service_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/gittest"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
	"github.com/spiffa/spiffa/internal/testenv"
)

// refPath is where char-06's first reference picture goes.
const refPath = "assets/reference/char-06-ref-1.png"

// pictureThread is the owner's thread on char-06, published from a branch's
// checkout of a project whose assets.json is committed, with a picture of
// data named name attached; it gives that checkout and the picture's hash.
func pictureThread(t *testing.T, svc *service.Service, name, data string) (*gittest.Repo, api.Thread, string) {
	t.Helper()
	main, project := committedAssets(t, svc, entry(idFig06, "char-06", "wip", 0))
	r := main.Checkout(worktree(t, main, "-b", "feat/hero"))
	publishModel(t, svc, "char-06", r.Dir, "glTF hero")
	syncProject(t, svc, project)
	pic := writeFile(t, t.TempDir(), name, data)
	th, err := svc.NewThread(t.Context(), owner, "", "char-06", service.NewThreadInput{Body: "like this",
		Attachments: []service.AttachmentInput{service.PathAttachment(pic, "", "")}})
	if err != nil {
		t.Fatal(err)
	}
	return r, th, th.Comments[0].Attachments[0].Hash
}

func mark(t *testing.T, svc *service.Service, threadID, hash string) api.ReferenceMark {
	t.Helper()
	m, err := svc.MarkReference(t.Context(), owner, threadID, hash)
	if err != nil {
		t.Fatalf("marking %s: %v", hash, err)
	}
	return m
}

// A marked picture is saved under the reference folder, gets an entry of
// its own and a link from the conversation's asset, and the thread lists
// it.
func TestMarkReferenceSavesPictureEntryAndLink(t *testing.T) {
	svc, st := newService(t)
	r, th, hash := pictureThread(t, svc, "hat.png", "png of the hat")
	if err := os.MkdirAll(filepath.Join(r.Dir, "assets", "reference"), 0o755); err != nil {
		t.Fatal(err)
	}

	m := mark(t, svc, th.ID, hash)
	if m.Asset != "char-06-ref-1" || m.Path != refPath || m.Folder != r.Dir || m.Hash != hash {
		t.Errorf("the mark = %+v", m)
	}
	if want := "assets.json and " + refPath + " updated in " + r.Dir + ": commit them with your work"; m.Write.Message != want {
		t.Errorf("the write's message = %q, want %q", m.Write.Message, want)
	}
	if got := readFile(t, filepath.Join(r.Dir, refPath)); got != "png of the hat" {
		t.Errorf("the saved picture = %q", got)
	}
	e, ok := parsed(t, r.Dir).ByName("char-06-ref-1")
	if !ok || e.Kind != "image" || e.Use != "reference" || e.Status != "accepted" || e.Version != 1 || !slices.Equal(e.Files, []string{refPath}) {
		t.Errorf("the entry = %+v (%t), want an accepted reference image v1 of %s", e, ok, refPath)
	}
	ref := assetOf(t, st, "char-06-ref-1")
	if ref.EntryID != e.ID || ref.Kind != "image" {
		t.Errorf("the reference asset = %+v, want an image carrying %s", ref, e.ID)
	}
	d := getAsset(t, svc, "char-06-ref-1")
	if len(d.Versions) != 1 || d.Versions[0].Author != owner.Principal.Name || d.Versions[0].EntryVersion != 1 {
		t.Errorf("the reference's versions = %+v, want v1 by the owner at entry version 1", d.Versions)
	}
	links := getAsset(t, svc, "char-06").Links
	if !slices.ContainsFunc(links, func(l api.Link) bool { return l.From == "char-06" && l.To == "char-06-ref-1" && l.Type == "reference" }) {
		t.Errorf("char-06's links = %+v, want a reference to char-06-ref-1", links)
	}
	got, err := svc.ThreadOn(t.Context(), th.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.References) != 1 || got.References[0].Path != refPath || got.References[0].Asset != "char-06-ref-1" {
		t.Errorf("the thread's references = %+v", got.References)
	}
}

// With no reference folder in the checkout, the mark makes it; a file in
// its place is refused, and nothing is written.
func TestMarkMakesTheReferenceFolder(t *testing.T) {
	svc, _ := newService(t)
	r, th, hash := pictureThread(t, svc, "hat.png", "png of the hat")
	mark(t, svc, th.ID, hash)
	if got := readFile(t, filepath.Join(r.Dir, refPath)); got != "png of the hat" {
		t.Errorf("the saved picture = %q", got)
	}

	svc, st := newService(t)
	r, th, hash = pictureThread(t, svc, "hat.png", "png of the hat")
	writeFile(t, r.Dir, "assets", "not a folder")
	before := readFile(t, filepath.Join(r.Dir, "assets.json"))
	_, err := svc.MarkReference(t.Context(), owner, th.ID, hash)
	if want := "assets/reference is not a folder in " + r.Dir; err == nil || err.Error() != want {
		t.Errorf("marking with a file in the folder's place: %v, want %q", err, want)
	}
	if got := readFile(t, filepath.Join(r.Dir, "assets.json")); got != before {
		t.Errorf("the file changed:\n%s", got)
	}
	if a, err := st.AssetBySlug(t.Context(), "", "char-06-ref-1"); err == nil {
		t.Errorf("the refused mark made %+v", a)
	}
}

// Only a picture of the thread is marked: another thread's is refused.
func TestMarkRefusesAHashNotOnTheThread(t *testing.T) {
	svc, _ := newService(t)
	r, th, _ := pictureThread(t, svc, "hat.png", "png of the hat")
	pic := writeFile(t, t.TempDir(), "coat.png", "png of the coat")
	other, err := svc.NewThread(t.Context(), owner, "", "char-06", service.NewThreadInput{Body: "or this",
		Attachments: []service.AttachmentInput{service.PathAttachment(pic, "", "")}})
	if err != nil {
		t.Fatal(err)
	}
	before := readFile(t, filepath.Join(r.Dir, "assets.json"))

	_, err = svc.MarkReference(t.Context(), owner, th.ID, other.Comments[0].Attachments[0].Hash)
	if !errors.Is(err, store.ErrInvalid) {
		t.Errorf("marking another thread's picture: %v, want invalid", err)
	}
	if _, err := svc.MarkReference(t.Context(), agent, th.ID, th.Comments[0].Attachments[0].Hash); !errors.Is(err, service.ErrForbidden) {
		t.Errorf("an agent marking: %v, want forbidden", err)
	}
	if got := readFile(t, filepath.Join(r.Dir, "assets.json")); got != before {
		t.Errorf("the file changed:\n%s", got)
	}
}

// Unmarking removes the entry, and the picture unless it was committed or
// edited since the mark.
func TestUnmarkKeepsCommittedOrEditedFile(t *testing.T) {
	kept := "; kept " + refPath + ": committed or edited since"
	cases := []struct {
		name   string
		change func(r *gittest.Repo)
		kept   bool
	}{
		{"untouched", func(*gittest.Repo) {}, false},
		{"committed", func(r *gittest.Repo) {
			r.Git("add", "--", refPath)
			r.Git("commit", "-q", "-m", "the reference")
		}, true},
		{"edited", func(r *gittest.Repo) {
			writeFile(t, filepath.Join(r.Dir, "assets", "reference"), "char-06-ref-1.png", "painted over")
		}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			svc, st := newService(t)
			r, th, hash := pictureThread(t, svc, "hat.png", "png of the hat")
			mark(t, svc, th.ID, hash)
			c.change(r)

			w, err := svc.UnmarkReference(t.Context(), owner, th.ID, hash)
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.HasSuffix(w.Message, kept); got != c.kept || !strings.HasPrefix(w.Message, updated(r.Dir)) {
				t.Errorf("the message = %q, want kept %t", w.Message, c.kept)
			}
			_, statErr := os.Stat(filepath.Join(r.Dir, refPath))
			if there := statErr == nil; there != c.kept {
				t.Errorf("the picture is there: %t, want %t", there, c.kept)
			}
			if e, ok := parsed(t, r.Dir).ByName("char-06-ref-1"); ok {
				t.Errorf("the entry stays: %+v", e)
			}
			assetOf(t, st, "char-06-ref-1") // the Spiffa image stays
			if got, err := svc.ThreadOn(t.Context(), th.ID, 0); err != nil || len(got.References) != 0 {
				t.Errorf("the thread's references = %+v, %v, want none", got.References, err)
			}
		})
	}
}

// With no assets.json left, unmarking says the file has no entry and
// still removes the picture and the mark.
func TestUnmarkMissingFile(t *testing.T) {
	svc, _ := newService(t)
	r, th, hash := pictureThread(t, svc, "hat.png", "png of the hat")
	mark(t, svc, th.ID, hash)
	if err := os.Remove(filepath.Join(r.Dir, "assets.json")); err != nil {
		t.Fatal(err)
	}

	w, err := svc.UnmarkReference(t.Context(), owner, th.ID, hash)
	if err != nil {
		t.Fatal(err)
	}
	if want := "assets.json in " + r.Dir + " has no entry char-06-ref-1"; w.Message != want || w.Error != "" {
		t.Errorf("the write = %+v, want the message %q", w, want)
	}
	if _, err := os.Stat(filepath.Join(r.Dir, refPath)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the picture stays: %v", err)
	}
	if got, err := svc.ThreadOn(t.Context(), th.ID, 0); err != nil || len(got.References) != 0 {
		t.Errorf("the thread's references = %+v, %v, want none", got.References, err)
	}
}

// An assets.json that cannot be read or parsed fails the unmark before
// anything is removed: the picture, the entry and the mark stay.
func TestUnmarkUnreadableFileKeepsAll(t *testing.T) {
	cases := []struct {
		name   string
		change func(t *testing.T, file string)
	}{
		{"conflict markers", func(t *testing.T, file string) {
			data := readFile(t, file)
			if err := os.WriteFile(file, []byte("<<<<<<< HEAD\n"+data+"=======\n>>>>>>> theirs\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}},
		{"unreadable", func(t *testing.T, file string) {
			if err := os.Chmod(file, 0); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.Chmod(file, 0o644) })
			if _, err := os.ReadFile(file); err == nil {
				t.Skip("no mode keeps root, or a Windows user, from reading a file")
			}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			svc, _ := newService(t)
			r, th, hash := pictureThread(t, svc, "hat.png", "png of the hat")
			mark(t, svc, th.ID, hash)
			file := filepath.Join(r.Dir, "assets.json")
			c.change(t, file)

			w, err := svc.UnmarkReference(t.Context(), owner, th.ID, hash)
			if !errors.Is(err, store.ErrConflict) {
				t.Fatalf("unmarking: %v, want a conflict", err)
			}
			if w.Error == "" || strings.Contains(w.Message, "has no entry") {
				t.Errorf("the write = %+v, want its error", w)
			}
			if _, err := os.Stat(filepath.Join(r.Dir, refPath)); err != nil {
				t.Errorf("the picture is gone: %v", err)
			}
			if got, err := svc.ThreadOn(t.Context(), th.ID, 0); err != nil || len(got.References) != 1 {
				t.Errorf("the thread's references = %+v, %v, want the mark", got.References, err)
			}
		})
	}
}

// A mark whose write of assets.json fails leaves no reference asset in the
// asset list: the one it published is archived, and its picture removed.
func TestFailedMarkArchivesItsAsset(t *testing.T) {
	testenv.SkipOnWindows(t, "a read-only folder takes new files there")
	svc, st := newService(t)
	r, th, hash := pictureThread(t, svc, "hat.png", "png of the hat")
	if err := os.MkdirAll(filepath.Join(r.Dir, "assets", "reference"), 0o755); err != nil {
		t.Fatal(err)
	}
	// the checkout's own folder takes no new file, so the write's temporary file fails
	if err := os.Chmod(r.Dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(r.Dir, 0o755) })

	if _, err := svc.MarkReference(t.Context(), owner, th.ID, hash); err == nil {
		t.Fatal("the mark wrote into a folder that takes no file")
	}
	if a, err := st.AssetBySlug(t.Context(), "", "char-06-ref-1"); err == nil && a.Archived == "" {
		t.Errorf("the failed mark left the asset %+v in the list", a)
	}
	if hasFile(filepath.Join(r.Dir, refPath)) {
		t.Error("the failed mark left its picture")
	}
}

// Unmarking a reference drops its id from the refs of the file's
// decisions, which keep the rest.
func TestUnmarkDropsTheRefFromDecisions(t *testing.T) {
	svc, _ := newService(t)
	r, th, hash := pictureThread(t, svc, "hat.png", "png of the hat")
	mark(t, svc, th.ID, hash)
	ref, _ := parsed(t, r.Dir).ByName("char-06-ref-1")
	ask := askDecision(t, svc, "char-06", "the hat")
	writeDecision(t, svc, service.DecisionInput{Asset: "char-06", Text: "This hat", From: []string{ask.ID}, Refs: []string{ref.ID}})

	if _, err := svc.UnmarkReference(t.Context(), owner, th.ID, hash); err != nil {
		t.Fatal(err)
	}
	hero, _ := parsed(t, r.Dir).ByID(idFig06)
	if len(hero.Decisions) != 1 || hero.Decisions[0].Text != "This hat" || len(hero.Decisions[0].Refs) != 0 {
		t.Errorf("char-06's decisions = %+v, want This hat with no refs", hero.Decisions)
	}
}
