package service_test

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/gittest"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
)

// reviewPlan is docs/plan.md on main; feat rewords its second paragraph.
const reviewPlan = "# Plan\n\n## 6.4 Data model\n\nEach thread keeps its anchor in the source. 🎩 SM:ssä.\n\nThe server fills the context of every note.\n"

// planReview is a code review of feat against main, where feat changes
// docs/plan.md, and the commits of main and feat.
func planReview(t *testing.T, svc *service.Service) (r *gittest.Repo, slug, base, head string) {
	t.Helper()
	r = gittest.New(t)
	base = r.Commit("docs/plan.md", reviewPlan, "plan")
	r.Git("checkout", "-q", "-b", "feat")
	head = r.Commit("docs/plan.md", strings.Replace(reviewPlan, "every note", "every passage note", 1), "reword")
	return r, openCode(t, svc, r.Dir, item("main", "feat")).Slug, base, head
}

// reviewNote starts a thread on version n of the code review slug with
// that anchor.
func reviewNote(t *testing.T, svc *service.Service, slug string, n int, anchor string) (api.Thread, error) {
	t.Helper()
	return svc.NewThread(t.Context(), owner, "", slug, service.NewThreadInput{Version: n, Body: "about it", Anchor: json.RawMessage(anchor)})
}

// A passage of a markdown file the code review shows rendered is a note on
// the review: it names the file by item, path and side, its quote must be
// that side's source at its offsets (or is placed, sent alone), and Spiffa
// fills its context and the commit it is on. The older code anchors stay as
// they were, and an anchor of no kind Spiffa knows is still refused.
func TestCodeReviewPassageAnchor(t *testing.T) {
	svc, _ := newService(t)
	_, slug, base, head := planReview(t, svc)
	newSource := strings.Replace(reviewPlan, "every note", "every passage note", 1)
	start, end := codePointsAt(t, newSource, "every passage note")

	th, err := reviewNote(t, svc, slug, 1, `{"kind": "text", "item": 0, "path": "docs/plan.md", "side": "new", "start": `+strconv.Itoa(start)+`, "end": `+strconv.Itoa(end)+`, "quote": "every passage note"}`)
	if err != nil {
		t.Fatal(err)
	}
	var stored struct {
		passage
		Item       int
		Path, Side string
		SHA        string
	}
	_ = json.Unmarshal(th.Anchor, &stored)
	if stored.SHA != head || stored.Item != 0 || stored.Path != "docs/plan.md" || stored.Side != "new" || stored.Start != start ||
		stored.Section != "6.4 Data model" || stored.Prefix == "" || len(stored.Lines) != 2 {
		t.Errorf("the new side's passage is stored as %s", th.Anchor)
	}
	if want := "docs/plan.md line 7 (new) at " + head[:7]; !strings.HasPrefix(th.Words, want) {
		t.Errorf("its words are %q, want them to start %q", th.Words, want)
	}

	th, err = reviewNote(t, svc, slug, 1, `{"kind": "text", "item": 0, "path": "docs/plan.md", "side": "new", "quote": "SM:ssä"}`)
	if err != nil {
		t.Fatal(err)
	}
	sm, _ := codePointsAt(t, newSource, "SM:ssä")
	if got := passageOf(t, th.Anchor); got.Start != sm {
		t.Errorf("a quote sent alone is placed at %d, want %d", got.Start, sm)
	}

	th, err = reviewNote(t, svc, slug, 1, `{"kind": "text", "item": 0, "path": "docs/plan.md", "side": "old", "quote": "every note"}`)
	if err != nil {
		t.Fatal(err)
	}
	var old struct{ SHA string }
	_ = json.Unmarshal(th.Anchor, &old)
	if old.SHA != base {
		t.Errorf("the old side's passage is on %s, want the base %s", old.SHA, base)
	}

	for _, c := range []struct{ why, anchor, refusal string }{
		{"a quote not at its offsets", `{"kind": "text", "item": 0, "path": "docs/plan.md", "side": "new", "start": 0, "end": 6, "quote": "SM:ssä"}`, "not at 0–6"},
		{"a quote not on its side", `{"kind": "text", "item": 0, "path": "docs/plan.md", "side": "old", "quote": "every passage note"}`, "not in docs/plan.md"},
		{"a path the side lacks", `{"kind": "text", "item": 0, "path": "docs/spec.md", "side": "new", "quote": "SM"}`, "docs/spec.md"},
		{"an item the version lacks", `{"kind": "text", "item": 3, "path": "docs/plan.md", "side": "new", "quote": "SM"}`, "item"},
		{"no side", `{"kind": "text", "item": 0, "path": "docs/plan.md", "quote": "SM"}`, "side"},
		{"a file's name", `{"kind": "text", "name": "plan.md", "quote": "SM"}`, "name"},
		{"no kind Spiffa knows", `{"kind": "passage", "item": 0}`, "anchor"},
	} {
		_, err := reviewNote(t, svc, slug, 1, c.anchor)
		if !errors.Is(err, store.ErrInvalid) || !strings.Contains(err.Error(), c.refusal) {
			t.Errorf("%s: %v; want a refusal naming %s", c.why, err, c.refusal)
		}
	}

	for _, anchor := range []string{
		`{"kind": "code", "item": 0}`,
		`{"kind": "code", "item": 0, "file": "docs/plan.md", "side": "new", "line": 7, "code": "x", "sha": "abc"}`,
	} {
		th, err := reviewNote(t, svc, slug, 1, anchor)
		if err != nil {
			t.Errorf("code anchor %s: %v", anchor, err)
			continue
		}
		if string(th.Anchor) != anchor {
			t.Errorf("code anchor %s is stored as %s", anchor, th.Anchor)
		}
	}
}

// A passage note on a code review is placed on a later version on the same
// item's file at that version's head: moved where the head reworded it,
// outdated once the file is gone.
func TestCodeReviewPassagePlacement(t *testing.T) {
	svc, st := newService(t)
	r, slug, _, _ := planReview(t, svc)
	note, err := reviewNote(t, svc, slug, 1, `{"kind": "text", "item": 0, "path": "docs/plan.md", "side": "new", "quote": "keeps its anchor in the source"}`)
	if err != nil {
		t.Fatal(err)
	}

	v2 := strings.Replace(reviewPlan, "## 6.4", "Ä new paragraph 🌲.\n\n## 6.4", 1)
	v2 = strings.Replace(v2, "keeps its anchor", "keeps the anchor", 1)
	second := r.Commit("docs/plan.md", v2, "reword again")
	noteHeads(t, svc, st, slug)
	th := threadOn(t, svc, slug, note.ID, 2)
	got := passageOf(t, th.PlacedAnchor)
	start, end := codePointsAt(t, v2, "keeps the anchor in the source")
	var sha struct{ SHA, Path string }
	_ = json.Unmarshal(th.PlacedAnchor, &sha)
	if th.Placement != "moved" || got.Start != start || got.End != end || sha.SHA != second || sha.Path != "docs/plan.md" {
		t.Errorf("the reworded note on v2: %s at %s", th.Placement, th.PlacedAnchor)
	}
	if th := threadOn(t, svc, slug, note.ID, 1); th.Placement != "current" || th.PlacedAnchor != nil {
		t.Errorf("the note on its own version: %s at %s", th.Placement, th.PlacedAnchor)
	}

	r.Git("rm", "-q", "docs/plan.md")
	r.Git("commit", "-q", "-m", "drop the plan")
	noteHeads(t, svc, st, slug)
	if th := threadOn(t, svc, slug, note.ID, 3); th.Placement != "outdated" || th.PlacedAnchor != nil {
		t.Errorf("the note on v3 without the file: %s at %s", th.Placement, th.PlacedAnchor)
	}
}

// The item file route's reading: an item's file at its head for the new
// side and at its base for the old, as markdown for a .md.
func TestCodeReviewText(t *testing.T) {
	svc, _ := newService(t)
	_, slug, base, head := planReview(t, svc)
	for side, want := range map[string]struct{ commit, has string }{"new": {head, "every passage note"}, "old": {base, "every note"}} {
		f, err := svc.Text(t.Context(), "", slug, 1, service.TextSel{Item: 0, Path: "docs/plan.md", Side: side})
		if err != nil {
			t.Fatal(err)
		}
		if f.Commit != want.commit || f.MIME != "text/markdown" || f.Name != "docs/plan.md" || !strings.Contains(f.Source, want.has) ||
			f.Key != want.commit+":docs/plan.md" {
			t.Errorf("the %s side: %+v", side, f)
		}
	}
	if _, err := svc.Text(t.Context(), "", slug, 1, service.TextSel{Item: 0, Path: "docs/gone.md", Side: "new"}); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("a path the head lacks: %v, want ErrInvalid", err)
	}
}
