package service_test

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
)

// A picture's note is current on the version it was written on. A
// passage's are placed too (TestPlaceTextGitVersions).
func TestPlacementSeams(t *testing.T) {
	svc, _ := newService(t)
	publish(t, svc, agent, "concept", service.PublishInput{Kind: "image", Files: []service.FileInput{{Path: copyFixture(t, "concept_front.png", ""), Role: "image"}}})
	for slug, c := range map[string]struct{ anchor, want string }{
		"concept": {`{"kind": "image", "name": "concept_front.png", "point": [0.5, 0.5]}`, "current"},
	} {
		if _, err := svc.NewThread(t.Context(), owner, "", slug, service.NewThreadInput{Body: "here", Anchor: json.RawMessage(c.anchor)}); err != nil {
			t.Fatal(err)
		}
		threads, err := svc.Threads(t.Context(), "", slug, service.ThreadQuery{On: 1})
		if err != nil {
			t.Fatal(err)
		}
		if len(threads) != 1 || threads[0].Placement != c.want || threads[0].PlacedOn != 1 {
			t.Errorf("%s's note on v1: %+v, want %s", slug, threads, c.want)
		}
	}
}

// The seams: a code review's passage goes through the text check, and
// NewThread stores what the code check returns; the older code anchors and
// other media on a code review are as they were; a new thread's hook runs
// once its write is done; each file of a version read gets its extras.
func TestSeams(t *testing.T) {
	svc, st := newService(t)
	var after []string
	var extras []int64
	service.SetSeamHooks(svc, func(th store.Thread) {
		// the write is done: the thread is in the store
		if _, err := st.FindThread(t.Context(), th.ID); err != nil {
			t.Errorf("the hook ran before the thread was written: %v", err)
		}
		after = append(after, th.ID)
	}, func(f store.File) { extras = append(extras, f.ID) })

	r := featRepo(t)
	review := openCode(t, svc, r.Dir, item("main", "feat"))
	note := func(anchor string) (string, error) {
		th, err := svc.NewThread(t.Context(), owner, "", review.Slug, service.NewThreadInput{Body: "this", Anchor: json.RawMessage(anchor)})
		return string(th.Anchor), err
	}
	// the passage comes back as the text check filled it (TestCodeReviewPassageAnchor)
	if got, err := note(`{"kind": "text", "item": 0, "path": "a.txt", "side": "new", "quote": "two"}`); err != nil || !strings.Contains(got, `"sha":`) {
		t.Errorf("on a code review a passage: stored %s, %v; want it filled", got, err)
	}
	for _, anchor := range []string{
		`{"kind": "code", "item": 0, "file": "a.txt", "side": "new", "line": 2, "code": "two"}`,
		`{"kind": "code", "item": 0}`,
		`{"kind": "video", "start": 1}`,
	} {
		if got, err := note(anchor); err != nil || got != anchor {
			t.Errorf("on a code review %s: stored %s, %v", anchor, got, err)
		}
	}
	for anchor, refusal := range map[string]string{
		`{"kind": "text", "item": 0, "path": "a.txt", "side": "new", "quote": "two", "prefix": "one\n"}`: "filled by Spiffa",
		`{"kind": "text", "name": "a.txt", "quote": "two"}`:                                              "name",
		`{"kind": "text", "item": 0, "path": "a.txt", "side": "left", "quote": "two"}`:                   "side",

		`{"kind": "code", "item": 3}`:   "unknown item",
		`{"kind": "sketch", "item": 0}`: "anchor",
	} {
		if _, err := note(anchor); !errors.Is(err, store.ErrInvalid) || !strings.Contains(err.Error(), refusal) {
			t.Errorf("on a code review %s: %v, want a refusal naming %s", anchor, err, refusal)
		}
	}

	after = nil
	v := publish(t, svc, agent, "concept", service.PublishInput{Kind: "image", Files: []service.FileInput{
		{Path: copyFixture(t, "concept_front.png", ""), Role: "image"},
		{Path: copyFixture(t, "concept_back.png", ""), Role: "variant:a"},
		{Path: writeFile(t, t.TempDir(), "notes.md", "# Notes\n"), Role: "text"},
	}})
	th, err := svc.NewThread(t.Context(), owner, "", "concept", service.NewThreadInput{FileRole: "image", Body: "the edge",
		Anchor: json.RawMessage(`{"kind": "image", "name": "concept_front.png", "point": [0.5, 0.5]}`)})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(after, []string{th.ID}) {
		t.Errorf("after the new thread: %v, want its id once", after)
	}

	extras = nil
	if _, err := svc.GetVersion(t.Context(), "", "concept", 1); err != nil {
		t.Fatal(err)
	}
	want := []int64{v.Files[0].ID, v.Files[1].ID, v.Files[2].ID}
	if !slices.Equal(extras, want) {
		t.Errorf("fileExtras ran for %v, want each file once: %v", extras, want)
	}
}
