package service_test

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/derive"
	"github.com/spiffa/spiffa/internal/derive/derivetest"
	"github.com/spiffa/spiffa/internal/logtest"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
)

// events are the types of the derivative events recorded so far.
func (d *deriving) events(t *testing.T) []string {
	t.Helper()
	all, err := d.st.EventsAfter(t.Context(), 0, store.Scope{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range all {
		if strings.HasPrefix(e.Type, "derivative.") {
			out = append(out, e.Type)
		}
	}
	return out
}

// count is the number of derivatives a recipe has in a state.
func (d *deriving) count(t *testing.T, recipe, state string) int {
	t.Helper()
	var n int
	err := d.st.Read().QueryRowContext(t.Context(), "SELECT count(*) FROM derivatives WHERE recipe = ? AND state = ?", recipe, state).Scan(&n)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// A release that bumps a recipe's rev remakes its files: until a file's
// current rev is made, the newest one made of any rev is shown, and reading
// it asks for the current rev; the old rev's rows still queued fail at
// start, quietly; a retry is of the current rev only.
func TestRecipeRevBumpRemakesFiles(t *testing.T) {
	d := newDeriving(t, "1024")
	old := derive.CurrentRevs(derive.Recipes(d.cfg)) // the revs before the bump
	stop := d.run(t)
	v1 := d.publishModel(t, "hero", false, service.FileInput{Path: fixture(t, "parts-v1.glb"), Role: "model"}).Files[0]
	eventually(t, "v1's stats and light copy", func() bool {
		return d.derived(t, v1.Hash, derive.StatsRecipe)[0].State == "done" && d.derived(t, v1.Hash, derive.ViewCopyRecipe)[0].State == "done"
	})
	stop()
	// published while no queue runs: v2's files wait in the queue at the old rev
	v2 := d.publishModel(t, "hero", false, service.FileInput{Path: fixture(t, "parts-v2.glb"), Role: "model"}).Files[0]
	made := *d.version(t, "hero", 1).Files[0].View

	d.upgrade(func(r *derive.Recipe) {
		if r.Name == derive.StatsRecipe || r.Name == derive.ViewCopyRecipe {
			r.Rev++
		}
	})
	if view := d.version(t, "hero", 1).Files[0].View; view == nil || *view != made {
		t.Errorf("v1's light copy once the rev is bumped = %+v, want the one made, %+v, until the new rev's is", view, made)
	}
	if got, err := d.svc.Stats(t.Context(), "", "hero", 1, "model"); err != nil || got.State != "done" {
		t.Errorf("v1's stats once the rev is bumped = %+v, %v, want those made, until the new rev's are", got, err)
	}
	for _, recipe := range []string{derive.StatsRecipe, derive.ViewCopyRecipe} {
		if got := d.derived(t, v1.Hash, recipe); len(got) != 2 || got[0].Rev != old[recipe]+1 || got[0].State != "queued" || got[1].State != "done" {
			t.Errorf("v1's %s once read = %+v, want rev %d queued and rev %d done", recipe, got, old[recipe]+1, old[recipe])
		}
	}

	d.run(t)
	eventually(t, "v1's files at the new rev", func() bool {
		return d.derived(t, v1.Hash, derive.StatsRecipe)[0].State == "done" && d.derived(t, v1.Hash, derive.ViewCopyRecipe)[0].State == "done"
	})
	for _, recipe := range []string{derive.StatsRecipe, derive.ViewCopyRecipe} {
		if got := d.derived(t, v2.Hash, recipe); len(got) != 1 || got[0].State != "failed" || got[0].Error != fmt.Sprintf("Spiffa no longer makes %s rev %d", recipe, old[recipe]) {
			t.Errorf("v2's %s queued at the old rev = %+v, want it failed at start", recipe, got)
		}
	}
	if got := d.events(t); strings.Contains(strings.Join(got, " "), "derivative.failed") {
		t.Errorf("derivative events %v, want no failure: the old rev's rows fail quietly", got)
	}
	if err := d.svc.RetryDerived(t.Context(), owner, v2.Hash, derive.StatsRecipe); err != nil {
		t.Fatal(err)
	}
	if got := d.derived(t, v2.Hash, derive.StatsRecipe); got[0].State != "failed" {
		t.Errorf("v2's stats of the old rev once retried = %+v, want failed still: a retry is of the current rev", got)
	}

	// reading v2 asks for its files at the new rev
	var stats api.VersionStats
	eventually(t, "v2's stats since v1", func() bool {
		var err error
		if stats, err = d.svc.Stats(t.Context(), "", "hero", 2, "model"); err != nil {
			t.Fatal(err)
		}
		return stats.State == "done" && stats.Delta != nil
	})
	if len(stats.Delta.Changed) != 1 || stats.Delta.Changed[0] != "figure/hand_L" {
		t.Errorf("v2's change since v1 = %+v, want hand_L", stats.Delta)
	}
	eventually(t, "v2's light copy", func() bool { return d.version(t, "hero", 2).Files[0].View.State == "done" })
	if got := d.derived(t, v2.Hash, derive.ViewCopyRecipe); len(got) != 2 || got[0].Rev != old[derive.ViewCopyRecipe]+1 || got[0].State != "done" {
		t.Errorf("v2's light copies = %+v, want the new rev done", got)
	}
}

// A derived file that cannot be asked for, as a full disk refuses the
// write, never fails a read or a publish: the publish stands, the light
// copy is queued, the stats pending, the change since a version whose
// stats cannot be asked for is left out, and the log says why.
func TestReadsGoOnWhenDerivedWritesFail(t *testing.T) {
	logged := logtest.Capture(t)
	d := newDeriving(t, "1024")
	mend := derivetest.BreakWrites(t, d.home, "derivatives", "INSERT", "1")
	v1, err := d.svc.Publish(t.Context(), agent, "", "hero", service.PublishInput{Kind: "model",
		Files: []service.FileInput{{Path: fixture(t, "parts-v1.glb"), Role: "model"}}})
	if err != nil {
		t.Fatalf("a publish whose thumbnails and previews cannot be queued: %v, want it to stand", err)
	}
	if view := v1.Files[0].View; view == nil || view.State != "queued" {
		t.Errorf("the published model's light copy = %+v, want queued", view)
	}
	if view := d.version(t, "hero", 1).Files[0].View; view == nil || view.State != "queued" {
		t.Errorf("the model's light copy when read = %+v, want queued", view)
	}
	if got, err := d.svc.Stats(t.Context(), "", "hero", 1, "model"); err != nil || got.State != "pending" {
		t.Errorf("v1's stats = %+v, %v, want pending", got, err)
	}
	if !strings.Contains(logged.String(), "asking for model-viewcopy of "+v1.Files[0].Hash) || !strings.Contains(logged.String(), "database or disk is full") {
		t.Errorf("the log says %q, want the failed requests", logged.String())
	}

	// v2's stats are made; v1's still cannot be asked for
	mend()
	d.run(t)
	v2 := d.publishModel(t, "hero", false, service.FileInput{Path: fixture(t, "parts-v2.glb"), Role: "model"}).Files[0]
	eventually(t, "v2's stats", func() bool { return d.derived(t, v2.Hash, derive.StatsRecipe)[0].State == "done" })
	derivetest.BreakWrites(t, d.home, "derivatives", "INSERT", "1")
	got, err := d.svc.Stats(t.Context(), "", "hero", 2, "model")
	if err != nil || got.State != "done" || got.Previous != 1 || got.Delta != nil {
		t.Errorf("v2's stats while v1's cannot be asked for = %+v, %v, want them without the change since v1", got, err)
	}
}

// A version's derived files are queued in one write, all or none, and gzip
// twins are quiet: a version of 300 JSON files bursts no events.
func TestVersionFilesQueuedInOneQuietWrite(t *testing.T) {
	logtest.Capture(t)
	d := newDeriving(t, "20971520")
	dir := t.TempDir()
	in := service.PublishInput{Kind: "scene"}
	for i := range 300 {
		in.Files = append(in.Files, service.FileInput{Path: writeFile(t, dir, fmt.Sprintf("part-%03d.json", i), fmt.Sprintf(`{"part": %d}`, i)), Role: "scene"})
	}
	mend := derivetest.BreakWrites(t, d.home, "derivatives", "INSERT", "lower(hex(NEW.source_hash)) = '"+sha(`{"part": 299}`)+"'")
	publish(t, d.svc, agent, "kit", in)
	if n := d.count(t, derive.GzipRecipe, "queued"); n != 0 {
		t.Errorf("%d twins queued by a write that failed on the last file, want none", n)
	}
	mend()
	d.run(t)
	publish(t, d.svc, agent, "kit", in)
	eventually(t, "300 gzip twins", func() bool { return d.count(t, derive.GzipRecipe, "done") == 300 })
	if got := d.events(t); len(got) != 0 {
		t.Errorf("%d derivative events, want none for gzip twins", len(got))
	}
}

// A promote stands once written, and so does the queueing of its
// thumbnail, also when its caller goes away right after the write.
func TestPromoteQueuesWhenTheCallerLeaves(t *testing.T) {
	d := newDeriving(t, "20971520")
	ctx, leave := context.WithCancel(t.Context())
	defer leave()
	var promoting atomic.Bool
	d.st.OnCommit = func([]int64) {
		if promoting.Load() {
			leave()
		}
	}
	png := writeFile(t, t.TempDir(), "front.png", "\x89PNG\r\n\x1a\nfront")
	v := publish(t, d.svc, agent, "poster", service.PublishInput{Kind: "image", Draft: true, Files: []service.FileInput{{Path: png, Role: "image"}}})
	promoting.Store(true)
	_, _ = d.svc.Promote(ctx, owner, "", "poster", v.Number) // its caller is gone by the answer
	if ctx.Err() == nil {
		t.Fatal("the caller did not leave as the promote was written")
	}
	if got := d.derived(t, v.Files[0].Hash, derive.ThumbRecipe); len(got) != 1 || got[0].State != "queued" {
		t.Errorf("the thumbnails once promoted = %+v, want one queued", got)
	}
}
