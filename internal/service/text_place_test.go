package service_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/gittest"
	"github.com/spiffa/spiffa/internal/service"
)

// threadOn is the thread with that id as listed with the asset's threads,
// placed on version on.
func threadOn(t *testing.T, svc *service.Service, slug, id string, on int) api.Thread {
	t.Helper()
	list, err := svc.Threads(t.Context(), "", slug, service.ThreadQuery{On: on})
	if err != nil {
		t.Fatal(err)
	}
	for _, th := range list {
		if th.ID == id {
			return th
		}
	}
	t.Fatalf("thread %s is not listed on v%d", id, on)
	return api.Thread{}
}

// noteOn starts a thread on a passage of plan.md, the quote sent alone.
func noteOn(t *testing.T, svc *service.Service, slug string, version int, quote string) api.Thread {
	t.Helper()
	anchor, _ := json.Marshal(map[string]string{"kind": "text", "name": "plan.md", "quote": quote})
	th, err := svc.NewThread(t.Context(), owner, "", slug, service.NewThreadInput{Version: version, Body: "about " + quote, Anchor: anchor})
	if err != nil {
		t.Fatal(err)
	}
	return th
}

// A note on a text in git is carried over to the versions its commits
// make: current where its passage is as it was, moved where it was
// reworded, outdated once it is gone, with its words as written.
func TestPlaceTextGitVersions(t *testing.T) {
	svc, _ := newService(t)
	r := gittest.New(t)
	const v1 = "# Plan\n\n## 6.4 Data model\n\nEach thread keeps its anchor in the source. 🎩 SM:ssä.\n\nThe server fills the context of every note.\n"
	r.Commit("docs/plan.md", v1, "v1")
	registerText(t, svc, "plan", filepath.Join(r.Dir, "docs", "plan.md"), "")
	reworded := noteOn(t, svc, "plan", 1, "keeps its anchor in the source")
	kept := noteOn(t, svc, "plan", 1, "fills the context of every note")

	v2 := strings.Replace(v1, "## 6.4", "Ä new paragraph 🌲.\n\n## 6.4", 1)
	v2 = strings.Replace(v2, "keeps its anchor", "keeps the anchor", 1)
	second := r.Commit("docs/plan.md", v2, "v2")
	if _, err := svc.GetAsset(t.Context(), "", "plan"); err != nil {
		t.Fatal(err)
	}

	th := threadOn(t, svc, "plan", reworded.ID, 2)
	got := passageOf(t, th.PlacedAnchor)
	start, end := codePointsAt(t, v2, "keeps the anchor in the source")
	var sha struct{ SHA string }
	_ = json.Unmarshal(th.PlacedAnchor, &sha)
	if th.Placement != "moved" || got.Quote != "keeps the anchor in the source" || got.Start != start || got.End != end || sha.SHA != second ||
		got.Section != "6.4 Data model" {
		t.Errorf("the reworded note on v2: %s at %s", th.Placement, th.PlacedAnchor)
	}
	th = threadOn(t, svc, "plan", kept.ID, 2)
	got = passageOf(t, th.PlacedAnchor)
	start, end = codePointsAt(t, v2, "fills the context of every note")
	if th.Placement != "current" || got.Quote != "fills the context of every note" || got.Start != start || got.End != end {
		t.Errorf("the kept note on v2: %s at %s", th.Placement, th.PlacedAnchor)
	}
	if th := threadOn(t, svc, "plan", kept.ID, 1); th.Placement != "current" || th.PlacedAnchor != nil {
		t.Errorf("the kept note on its own version: %s at %s", th.Placement, th.PlacedAnchor)
	}

	r.Commit("docs/plan.md", strings.Replace(v2, "Each thread keeps the anchor in the source. 🎩 SM:ssä.\n\n", "", 1), "v3")
	if _, err := svc.GetAsset(t.Context(), "", "plan"); err != nil {
		t.Fatal(err)
	}
	th = threadOn(t, svc, "plan", reworded.ID, 3)
	if th.Placement != "outdated" || th.PlacedAnchor != nil || !strings.Contains(th.Words, `"keeps its anchor in the source"`) {
		t.Errorf("the deleted passage's note on v3: %s at %s, words %q", th.Placement, th.PlacedAnchor, th.Words)
	}
}

// A note whose passage is gone is still listed, outdated; on a version
// with the same text it is current where it was.
func TestPlaceTextNeverDrops(t *testing.T) {
	svc, _ := newService(t)
	const text = "# Plan\n\nThe colours stay as they are.\n\nA passage to drop, about the hat.\n"
	for _, source := range []string{text, text, strings.Replace(text, "A passage to drop, about the hat.\n", "", 1)} {
		publish(t, svc, agent, "plan", service.PublishInput{Kind: "text", Files: []service.FileInput{
			{Path: writeFile(t, t.TempDir(), "plan.md", source), Role: "text"},
		}})
	}
	dropped := noteOn(t, svc, "plan", 1, "A passage to drop, about the hat.")
	if th := threadOn(t, svc, "plan", dropped.ID, 2); th.Placement != "current" || th.PlacedAnchor != nil {
		t.Errorf("on the same text: %s at %s", th.Placement, th.PlacedAnchor)
	}
	if th := threadOn(t, svc, "plan", dropped.ID, 3); th.Placement != "outdated" || th.PlacedOn != 3 {
		t.Errorf("on v3: %s on v%d", th.Placement, th.PlacedOn)
	}
}

// A note whose version's text cannot be read (here its repository was
// moved away) is still listed, unknown, and so are the asset's other notes.
func TestPlaceTextUnreadable(t *testing.T) {
	svc, _ := newService(t)
	r := gittest.New(t)
	const v1 = "# Plan\n\nThe colours stay as they are.\n\nA passage about the hat.\n"
	r.Commit("docs/plan.md", v1, "v1")
	registerText(t, svc, "plan", filepath.Join(r.Dir, "docs", "plan.md"), "")
	note := noteOn(t, svc, "plan", 1, "A passage about the hat.")
	r.Commit("docs/plan.md", strings.Replace(v1, "stay", "stay, mostly,", 1), "v2")
	if _, err := svc.GetAsset(t.Context(), "", "plan"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(r.Dir, r.Dir+"-moved"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Rename(r.Dir+"-moved", r.Dir) })
	if th := threadOn(t, svc, "plan", note.ID, 2); th.Placement != "unknown" || th.PlacedOn != 2 || th.PlacedAnchor != nil {
		t.Errorf("on v2 with its repository gone: %s on v%d at %s", th.Placement, th.PlacedOn, th.PlacedAnchor)
	}
}
