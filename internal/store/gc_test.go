package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/files"
)

// gcNow is the time of a test's collection, a day and an hour after its
// rows were made, so that every blob it made is past the grace (BlobGrace);
// at sets a row's times relative to it.
func gcNow() time.Time {
	return time.Now().Add(25 * time.Hour)
}

// at runs an update of a row's times, each given as its age at now.
func at(t *testing.T, s *Store, query string, args ...any) {
	t.Helper()
	for i, a := range args {
		if age, ok := a.(time.Duration); ok {
			args[i] = timeText(gcNow().Add(-age))
		}
	}
	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.exec(query, args...) }); err != nil {
		t.Fatal(err)
	}
}

const day = 24 * time.Hour

// fileOf gives version v a file of blob b, recorded first.
func fileOf(t *testing.T, s *Store, v Version, b files.Blob, role, name string) {
	t.Helper()
	err := s.Write(t.Context(), func(tx *Tx) error {
		if err := tx.AddBlob(b); err != nil {
			return err
		}
		_, err := tx.AddFile(File{VersionID: v.ID, Role: role, Name: name, Hash: b.Hash})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// made is a derivative of a recipe done with output out, finished at its
// age and, when used is above 0, last used at that age.
func made(t *testing.T, s *Store, source files.Blob, recipe string, rev int, out files.Blob, finished, used time.Duration) DerivativeKey {
	t.Helper()
	return madeOf(t, s, Derivative{DerivativeKey: DerivativeKey{Source: source.Hash, Recipe: recipe, Rev: rev}}, out, finished, used)
}

// madeOf is made of a derivative given by its key and params, made in a
// lane of its recipe's name.
func madeOf(t *testing.T, s *Store, d Derivative, out files.Blob, finished, used time.Duration) DerivativeKey {
	t.Helper()
	k := d.DerivativeKey
	d.Lane = k.Recipe
	queued(t, s, d)
	claimNext(t, s, k.Recipe)
	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.FinishDerivative(k, out, "stamp") }); err != nil {
		t.Fatal(err)
	}
	aged(t, s, k, "finished", finished)
	if used > 0 {
		aged(t, s, k, "last_used", used)
	}
	return k
}

// aged sets a time column of the derivative k to its age.
func aged(t *testing.T, s *Store, k DerivativeKey, column string, age time.Duration) {
	t.Helper()
	at(t, s, "UPDATE derivatives SET "+column+" = ? WHERE source_hash = unhex(?) AND recipe = ? AND recipe_rev = ? AND params_hash = unhex(?)",
		age, k.Source, k.Recipe, k.Rev, k.ParamsHash)
}

// failedDerivative is a derivative of a recipe that failed for good at its
// age.
func failedDerivative(t *testing.T, s *Store, source files.Blob, recipe string, finished time.Duration) DerivativeKey {
	t.Helper()
	return failedOf(t, s, Derivative{DerivativeKey: DerivativeKey{Source: source.Hash, Recipe: recipe, Rev: 1}}, finished)
}

// failedOf is failedDerivative of a derivative given by its key and
// params, made in a lane of its recipe's name.
func failedOf(t *testing.T, s *Store, d Derivative, finished time.Duration) DerivativeKey {
	t.Helper()
	k := d.DerivativeKey
	d.Lane = k.Recipe
	queued(t, s, d)
	claimNext(t, s, k.Recipe)
	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.FailDerivative(k, "bad", "stamp", 0) }); err != nil {
		t.Fatal(err)
	}
	aged(t, s, k, "finished", finished)
	return k
}

// collected runs the collection's drops and its sweep of blobs in one
// write, as the service does, and returns what each dropped.
func collected(t *testing.T, s *Store, c Collection) (derivatives int, swept []files.Blob) {
	t.Helper()
	err := s.Write(t.Context(), func(tx *Tx) error {
		var err error
		if derivatives, err = tx.DropDerivatives(c); err != nil {
			return err
		}
		swept, err = tx.SweepBlobs(c)
		return err
	})
	if err != nil {
		t.Fatalf("collecting: %v", err)
	}
	return derivatives, swept
}

// hashes are the hashes of blobs, sorted.
func hashes(list []files.Blob) []string {
	out := make([]string, len(list))
	for i, b := range list {
		out[i] = b.Hash
	}
	slices.Sort(out)
	return out
}

func sortedOf(list ...files.Blob) []string {
	return hashes(list)
}

// A collection drops the derived files it no longer keeps before it sweeps
// the blobs, in the same write, so no foreign key holds a blob back: those
// of a source nothing else marks, of a rev below the recipe's current one,
// failed over 7 days ago, and of a cheap recipe unused for 30 days, its
// last use or else its end. Stats stay while their source does, and so does
// a recipe Spiffa does not name. The blobs only dropped rows held go.
func TestGCDropsDerivativeRowsBeforeBlobs(t *testing.T) {
	s, v := openWithVersion(t)
	model, front, lone := testBlob("model", "model/gltf-binary"), testBlob("front", "image/png"), testBlob("lone", "model/gltf-binary")
	fileOf(t, s, v, model, "model", "hero.glb")
	fileOf(t, s, v, front, "render:front", "front.png")
	addBlob(t, s, lone)
	out := func(name string) files.Blob { return testBlob("made "+name, "image/webp") }

	dropped := map[string]files.Blob{
		"of a source nothing else marks":            out("of lone"),
		"of an old rev, the current one made":       out("rev 1"),
		"a thumbnail used 31 days ago":              out("thumb"),
		"a light copy never used, made 31 days ago": out("copy"),
	}
	kept := map[string]files.Blob{
		"stats made 40 days ago":        out("stats"),
		"of the current rev":            out("rev 2"),
		"a thumbnail used 29 days ago":  out("model thumb"),
		"a recipe Spiffa does not name": out("other"),
	}
	made(t, s, lone, "model-stats", 1, dropped["of a source nothing else marks"], day, 0)
	made(t, s, model, "model-shot", 1, dropped["of an old rev, the current one made"], day, 0)
	made(t, s, model, "model-shot", 2, kept["of the current rev"], day, 0)
	failedDerivative(t, s, model, "gzip", 8*day)
	failedDerivative(t, s, front, "gzip", 6*day)
	made(t, s, front, "image-thumb", 1, dropped["a thumbnail used 31 days ago"], 40*day, 31*day)
	made(t, s, model, "model-viewcopy", 1, dropped["a light copy never used, made 31 days ago"], 31*day, 0)
	made(t, s, model, "model-stats", 1, kept["stats made 40 days ago"], 40*day, 0)
	made(t, s, model, "model-thumb", 1, kept["a thumbnail used 29 days ago"], 40*day, 29*day)
	made(t, s, model, "notes-index", 1, kept["a recipe Spiffa does not name"], 40*day, 0)
	if n := count(t, s, "derivatives"); n != 10 {
		t.Fatalf("%d derivatives made, want 10", n)
	}

	c := Collection{Now: gcNow(), Revs: map[string]int{"model-stats": 1, "model-shot": 2, "image-thumb": 1, "model-thumb": 1, "model-viewcopy": 1, "gzip": 1},
		Cheap: []string{"image-thumb", "model-thumb", "model-shot", "model-viewcopy", "gzip"}}
	n, swept := collected(t, s, c)
	if n != 5 {
		t.Errorf("dropped %d derivatives, want 5", n)
	}
	var left []string
	rows, err := s.Read().QueryContext(t.Context(), "SELECT recipe || ' ' || recipe_rev || ' ' || state FROM derivatives ORDER BY 1")
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var r string
		if err := rows.Scan(&r); err != nil {
			t.Fatal(err)
		}
		left = append(left, r)
	}
	rows.Close()
	if want := []string{"gzip 1 failed", "model-shot 2 done", "model-stats 1 done", "model-thumb 1 done", "notes-index 1 done"}; !slices.Equal(left, want) {
		t.Errorf("the derivatives left: %q, want %q", left, want)
	}
	want := sortedOf(lone, dropped["of a source nothing else marks"], dropped["of an old rev, the current one made"], dropped["a thumbnail used 31 days ago"],
		dropped["a light copy never used, made 31 days ago"])
	if got := hashes(swept); !slices.Equal(got, want) {
		t.Errorf("swept %q, want the lone source and the dropped rows' outputs %q", got, want)
	}
	for what, b := range kept {
		if b.Hash == "" {
			continue
		}
		if ok, err := s.HasBlob(t.Context(), b.Hash); err != nil || !ok {
			t.Errorf("the output of %s was swept (%v)", what, err)
		}
	}
	if ok, err := s.HasBlob(t.Context(), model.Hash); err != nil || !ok {
		t.Errorf("the version's model was swept (%v)", err)
	}
}

// A missing file has no blob, so its row's blob_hash is NULL, which must
// mark no blob: a collection still drops the derived file of a source
// nothing else marks and sweeps the blobs nothing references, beside a
// version with a missing file, and keeps the version's stored file.
func TestGCSweepsBesideAMissingFile(t *testing.T) {
	s, v := openWithVersion(t)
	model, lone, stats := testBlob("model", "model/gltf-binary"), testBlob("lone", "model/gltf-binary"), testBlob("lone's stats", "application/json")
	fileOf(t, s, v, model, "model", "hero.glb")
	must(t, s, func(tx *Tx) (File, error) {
		return tx.AddMissingFile(File{VersionID: v.ID, Role: "render:front", Name: "front.png"}, "not found when it was imported")
	})
	addBlob(t, s, lone)
	made(t, s, lone, "model-stats", 1, stats, day, 0)

	n, swept := collected(t, s, Collection{Now: gcNow(), Revs: map[string]int{"model-stats": 1}})
	if n != 1 {
		t.Errorf("dropped %d derivatives, want the stats of the lone blob", n)
	}
	if got, want := hashes(swept), sortedOf(lone, stats); !slices.Equal(got, want) {
		t.Errorf("swept %q, want the lone blob and its stats %q", got, want)
	}
	if ok, err := s.HasBlob(t.Context(), model.Hash); err != nil || !ok {
		t.Errorf("the version's model was swept (%v)", err)
	}
}

// A derived file of a rev below its recipe's current one is what Spiffa shows
// while the current one is made (Queue.Shown, NewestDone): a collection
// keeps a done one until the current rev of the same source, recipe and
// params is done, and its output with it. One of a lower rev that is not
// done goes at once.
func TestGCKeepsAnOldRevUntilTheCurrentIsMade(t *testing.T) {
	s, v := openWithVersion(t)
	model, far, front := testBlob("model", "model/gltf-binary"), testBlob("far", "model/gltf-binary"), testBlob("front", "image/png")
	fileOf(t, s, v, model, "model", "hero.glb")
	fileOf(t, s, v, far, "lod:far", "far.glb")
	fileOf(t, s, v, front, "render:front", "front.png")
	of := func(source files.Blob, recipe string, rev int, params any) Derivative {
		t.Helper()
		hash, canonical, err := ParamsHash(params)
		if err != nil {
			t.Fatal(err)
		}
		return Derivative{DerivativeKey: DerivativeKey{Source: source.Hash, Recipe: recipe, Rev: rev, ParamsHash: hash}, Params: canonical}
	}
	out := func(d Derivative) files.Blob {
		return testBlob(fmt.Sprintf("%s %d of %s %s", d.Recipe, d.Rev, d.Source, d.Params), "image/webp")
	}
	size := func(n int) map[string]int { return map[string]int{"size": n} }

	madeKept := map[string]Derivative{
		"a shot of rev 1 while rev 2 waits":                    of(model, "model-shot", 1, nil),
		"a shot of rev 1 while rev 2 failed":                   of(far, "model-shot", 1, nil),
		"stats of rev 1 before rev 2 is asked for":             of(model, "model-stats", 1, nil),
		"a thumbnail of rev 1 whose params rev 2 has not made": of(front, "image-thumb", 1, size(256)),
		"a thumbnail of rev 2":                                 of(front, "image-thumb", 2, size(512)),
		"a shot of rev 2":                                      of(front, "model-shot", 2, nil),
	}
	replaced := of(front, "model-shot", 1, nil)
	for _, d := range append(slices.Collect(maps.Values(madeKept)), replaced) {
		madeOf(t, s, d, out(d), 2*day, 0)
	}
	failedOf(t, s, of(far, "model-shot", 2, nil), day)
	queued(t, s, of(model, "model-shot", 2, nil))
	dropped := map[string]Derivative{"a queued one of rev 1": of(far, "model-stats", 1, nil), "a failed one of rev 1": of(front, "gzip", 1, nil)}
	queued(t, s, dropped["a queued one of rev 1"])
	failedOf(t, s, dropped["a failed one of rev 1"], day)
	if n := count(t, s, "derivatives"); n != 11 {
		t.Fatalf("%d derivatives made, want 11", n)
	}

	c := Collection{Now: gcNow(), Revs: map[string]int{"model-shot": 2, "model-stats": 2, "image-thumb": 2, "gzip": 2},
		Cheap: []string{"image-thumb", "model-thumb", "model-shot", "model-viewcopy", "gzip"}}
	n, swept := collected(t, s, c)
	if n != 3 {
		t.Errorf("dropped %d derivatives, want 3", n)
	}
	if got, want := hashes(swept), sortedOf(out(replaced)); !slices.Equal(got, want) {
		t.Errorf("swept %q, want the output of the shot of rev 1 that rev 2 replaced %q", got, want)
	}
	for what, d := range madeKept {
		if _, err := s.Derivative(t.Context(), d.DerivativeKey); err != nil {
			t.Errorf("%s was dropped (%v)", what, err)
		}
		if ok, err := s.HasBlob(t.Context(), out(d).Hash); err != nil || !ok {
			t.Errorf("the output of %s was swept (%v)", what, err)
		}
	}
	for what, k := range map[string]DerivativeKey{"rev 2 of a shot, waiting": of(model, "model-shot", 2, nil).DerivativeKey,
		"rev 2 of a shot, failed 1 day ago": of(far, "model-shot", 2, nil).DerivativeKey} {
		if _, err := s.Derivative(t.Context(), k); err != nil {
			t.Errorf("%s was dropped (%v)", what, err)
		}
	}
	dropped["a shot of rev 1 once rev 2 is made"] = replaced
	for what, d := range dropped {
		if _, err := s.Derivative(t.Context(), d.DerivativeKey); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s was kept (%v)", what, err)
		}
	}
}

// builtAt finishes a build of game with args, as the build lane does,
// with a manifest of the text manifest, at its age, and returns its row as
// it is: one the same as another has its own id.
func builtAt(t *testing.T, s *Store, args map[string]string, manifest string, finished time.Duration) ProfileBuild {
	t.Helper()
	b, isNew := queueBuild(t, s, "game", args)
	if !isNew {
		t.Fatalf("a build of %v joined %s, want a new one", args, b.ID)
	}
	must(t, s, func(tx *Tx) (*ProfileBuild, error) { return tx.ClaimBuild() })
	m := testBlob(manifest, "application/json")
	if _, err := write(t, s, func(tx *Tx) (ProfileBuild, error) {
		return tx.FinishBuild(b.ID, m, testBlob("log of "+b.ID, "text/plain"), outputOf(manifest), "look-render.js", nil)
	}); err != nil {
		t.Fatal(err)
	}
	at(t, s, "UPDATE profile_builds SET finished = ? WHERE id = ?", finished, b.ID)
	return must(t, s, func(tx *Tx) (ProfileBuild, error) { return tx.build(b.ID) })
}

// failedBuild is a build of game that failed at its age.
func failedBuild(t *testing.T, s *Store, finished time.Duration) ProfileBuild {
	t.Helper()
	b, _ := queueBuild(t, s, "game", nil)
	must(t, s, func(tx *Tx) (*ProfileBuild, error) { return tx.ClaimBuild() })
	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.FailBuild(b.ID, testBlob("log of "+b.ID, "text/plain"), "boom") }); err != nil {
		t.Fatal(err)
	}
	at(t, s, "UPDATE profile_builds SET finished = ? WHERE id = ?", finished, b.ID)
	return b
}

// A collection keeps the builds a version names, recorded ones, the newest
// 3 done builds of each profile and arguments however old, and those done
// in the last 14 days; it drops older done builds, builds that failed over
// 7 days ago, and a build the same as another once it is not among the
// newest 3: it holds no files of its own. The build a publish takes as the
// current one stays so, for each arguments.
func TestGCKeepsRecordedAndReferencedBuilds(t *testing.T) {
	s := openTest(t)
	game(t, s)
	a := mustAsset(t, s, Asset{Slug: "char-06", Kind: "model", Name: "Hero 06"})
	main := map[string]string{"copy": "main"}

	n2 := builtAt(t, s, main, "n2", 2*day)
	n3 := builtAt(t, s, main, "n3", 3*day)
	n4 := builtAt(t, s, main, "n4", 4*day)
	recent := builtAt(t, s, main, "recent", 10*day)
	old := builtAt(t, s, main, "old", 25*day)
	named := builtAt(t, s, main, "named", 30*day)
	sameAsN2 := builtAt(t, s, main, "n2", 26*day)
	sameAsNamed := builtAt(t, s, main, "named", day)
	if sameAsN2.SameAs != n2.ID || sameAsNamed.SameAs != named.ID {
		t.Fatalf("the builds again of n2 and named: %+v, %+v", sameAsN2, sameAsNamed)
	}
	// builds of other arguments, each over 14 days old: the newest 3 of
	// one, and the only one of another, stay
	props, sky := map[string]string{"copy": "art-props"}, map[string]string{"copy": "try-sky"}
	props1 := builtAt(t, s, props, "props 1", 20*day)
	props2 := builtAt(t, s, props, "props 2", 21*day)
	props3 := builtAt(t, s, props, "props 3", 22*day)
	props4 := builtAt(t, s, props, "props 4", 23*day)
	onlySky := builtAt(t, s, sky, "sky", 40*day)
	failedOld, failedNew := failedBuild(t, s, 8*day), failedBuild(t, s, 6*day)
	recorded := must(t, s, func(tx *Tx) (ProfileBuild, error) {
		m := testBlob("recorded", "application/json")
		if err := tx.AddBlob(m); err != nil {
			return ProfileBuild{}, err
		}
		return tx.RecordBuild(ProfileBuild{ProfileID: "game", Manifest: m.Hash, Output: outputOf("recorded"), Entry: "look-render.js"})
	})
	at(t, s, "UPDATE profile_builds SET finished = ? WHERE id = ?", 60*day, recorded.ID)
	queuedBuild, _ := queueBuild(t, s, "game", main)
	mustVersion(t, s, Version{AssetID: a.ID, Profile: json.RawMessage(`{"id": "game", "build": "` + named.Output + `"}`)})
	current := func(args map[string]string) string {
		t.Helper()
		b, err := s.CurrentBuild(t.Context(), "", "game", args)
		if err != nil || b == nil {
			t.Fatalf("the current build of %v: %+v, %v", args, b, err)
		}
		return b.Output
	}
	wantCurrent := map[string]string{"main": named.Output, "art-props": props1.Output, "try-sky": onlySky.Output}
	for name, want := range wantCurrent {
		if got := current(map[string]string{"copy": name}); got != want {
			t.Fatalf("the current build of %s is %s, want %s", name, got, want)
		}
	}

	if n := must(t, s, func(tx *Tx) (int, error) { return tx.DropBuilds(gcNow()) }); n != 4 {
		t.Errorf("dropped %d builds, want 4", n)
	}
	all, err := s.Builds(t.Context(), "", "game", 0)
	if err != nil {
		t.Fatal(err)
	}
	var left []string
	for _, b := range all {
		left = append(left, b.ID)
	}
	for what, b := range map[string]ProfileBuild{"the newest of main, the same as the named one": sameAsNamed,
		"the second newest of main": n2, "the third newest of main": n3, "the fourth newest of main, done 4 days ago": n4,
		"one done 10 days ago": recent, "one a version names": named, "one failed 6 days ago": failedNew,
		"a recorded one": recorded, "a queued one": queuedBuild,
		"the newest of art-props, done 20 days ago": props1, "the second newest of art-props, done 21 days ago": props2,
		"the third newest of art-props, done 22 days ago": props3, "the only one of try-sky, done 40 days ago": onlySky} {
		if !slices.Contains(left, b.ID) {
			t.Errorf("%s was dropped", what)
		}
	}
	for what, b := range map[string]ProfileBuild{"one done 25 days ago": old, "an old one the same as another": sameAsN2,
		"one failed 8 days ago": failedOld, "the fourth newest of art-props, done 23 days ago": props4} {
		if slices.Contains(left, b.ID) {
			t.Errorf("%s was kept", what)
		}
	}
	for name, want := range wantCurrent {
		if got := current(map[string]string{"copy": name}); got != want {
			t.Errorf("the current build of %s after the collection is %s, want %s still", name, got, want)
		}
	}
	manifests := must(t, s, func(tx *Tx) ([]string, error) { return tx.BuildManifests() })
	if len(manifests) != 10 {
		t.Errorf("the manifests of the builds left: %d, want 10 (n2-n4, the recent, the named and the recorded one, "+
			"art-props' newest 3 and try-sky's)", len(manifests))
	}
}

// A collection deletes the pairing codes used or expired over 7 days ago.
func TestGCSweepsPairingCodes(t *testing.T) {
	s := openTest(t)
	code := func(ttl time.Duration) string {
		return must(t, s, func(tx *Tx) (string, error) { return tx.NewPairingCode(OwnerID, ttl) })
	}
	code(-8 * day)
	used := code(time.Hour)
	must(t, s, func(tx *Tx) (claim, error) { return claimCode(tx, used, "Paired") })
	if err := s.Write(t.Context(), func(tx *Tx) error {
		return tx.exec("UPDATE pairing_codes SET used = ? WHERE used IS NOT NULL", timeText(time.Now().Add(-8*day)))
	}); err != nil {
		t.Fatal(err)
	}
	code(-day)

	if n := must(t, s, func(tx *Tx) (int, error) { return tx.DropPairingCodes(time.Now()) }); n != 2 {
		t.Errorf("deleted %d pairing codes, want 2", n)
	}
	if n := count(t, s, "pairing_codes"); n != 1 {
		t.Errorf("%d pairing codes left, want the one that expired yesterday", n)
	}
	if n := count(t, s, "devices"); n != 1 {
		t.Errorf("%d devices, want the one paired still", n)
	}
}

// A collection lets go of the feedback held for a session whose cursor
// last moved over 30 days ago, or that has no cursor: the events, the
// cursors and what awaits an agent stay.
func TestGCDropsHeldOfIdleSessions(t *testing.T) {
	s, v := openWithVersion(t)
	th := newThread(t, s, v, OwnerID, "the cap is too yellow")
	events := count(t, s, "events")
	feedback, err := s.EventsAfter(t.Context(), 0, Scope{Feedback: true}, 0)
	if err != nil || len(feedback) != 1 {
		t.Fatalf("the owner's feedback %+v, %v", feedback, err)
	}
	id := feedback[0].ID
	for _, session := range []string{"idle", "active"} {
		if err := s.Write(t.Context(), func(tx *Tx) error {
			if err := tx.Hold("claude-code", session, []int64{id}); err != nil {
				return err
			}
			return tx.SetCursor("claude-code", session, id-1)
		}); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	for session, moved := range map[string]time.Duration{"idle": 31 * day, "active": day} {
		if err := s.Write(t.Context(), func(tx *Tx) error {
			return tx.exec("UPDATE cursors SET updated = ? WHERE session = ?", timeText(now.Add(-moved)), session)
		}); err != nil {
			t.Fatal(err)
		}
	}

	if n := must(t, s, func(tx *Tx) (int, error) { return tx.DropIdleHeld(now) }); n != 1 {
		t.Errorf("let go of %d held events, want 1", n)
	}
	for session, want := range map[string]int{"idle": 0, "active": 1} {
		if held, err := s.Held(t.Context(), "claude-code", session); err != nil || len(held) != want {
			t.Errorf("session %s holds %d, %v; want %d", session, len(held), err, want)
		}
	}
	if n := count(t, s, "events"); n != events {
		t.Errorf("%d events, want %d", n, events)
	}
	if n := count(t, s, "cursors"); n != 2 {
		t.Errorf("%d cursors, want both", n)
	}
	if !findThread(t, s, th.ID).AwaitingAgent {
		t.Error("the thread no longer awaits an agent")
	}

	// a session that holds feedback and has no cursor lets go of it too
	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.Hold("codex", "lost", []int64{id}) }); err != nil {
		t.Fatal(err)
	}
	if n := must(t, s, func(tx *Tx) (int, error) { return tx.DropIdleHeld(now) }); n != 1 {
		t.Errorf("let go of %d held events of a session without a cursor, want 1", n)
	}
}

// A home made before 00013 keeps its rows and gets the indexes a
// collection looks blobs up by: the attachments', the drafts' and the
// builds'.
func TestMigration00013(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	s, err := open(home, migrationsBefore(t, "00013"))
	if err != nil {
		t.Fatal(err)
	}
	a := oldAsset(t, s, Asset{Slug: "char-06", Kind: "model", Name: "Hero 06"})
	v := oldVersion(t, s, Version{AssetID: a.ID})
	shot := testBlob("shot", "image/png")
	addBlob(t, s, shot)
	// a thread with a picture as the code before 00013 wrote it: today's
	// NewThread writes columns of later migrations
	now := Now()
	mustExec(t, s, "INSERT INTO threads (id, asset_id, version_id, created_by, created, updated) VALUES ('thread-1', ?, ?, ?, ?, ?)",
		a.ID, v.ID, OwnerID, now, now)
	mustExec(t, s, "INSERT INTO comments (id, thread_id, author_id, body, created) VALUES ('comment-1', 'thread-1', ?, 'here', ?)", OwnerID, now)
	mustExec(t, s, "INSERT INTO attachments (comment_id, blob_hash) VALUES ('comment-1', unhex(?))", shot.Hash)
	s.Close()

	s, err = Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got := findThread(t, s, "thread-1"); len(got.Comments) != 1 || len(got.Comments[0].Attachments) != 1 {
		t.Errorf("the thread after 00013: %+v", got)
	}
	for _, index := range []string{"attachments_blob", "draft_attachments_blob", "profile_builds_manifest", "profile_builds_log"} {
		var n int
		if err := s.Read().QueryRowContext(t.Context(), "SELECT count(*) FROM sqlite_master WHERE type = 'index' AND name = ?", index).Scan(&n); err != nil || n != 1 {
			t.Errorf("index %s: %d, %v", index, n, err)
		}
	}
}

// A missing file of a purged version is purged too and keeps why it is
// missing (00020: purged and missing may both be set), and Files reads
// both; the stored file beside it is purged as ever.
func TestPurgeKeepsWhyAFileIsMissing(t *testing.T) {
	s, v := openWithVersion(t)
	fileOf(t, s, v, testBlob("model", "model/gltf-binary"), "model", "hero.glb")
	const reason = "not found when it was imported"
	must(t, s, func(tx *Tx) (File, error) {
		return tx.AddMissingFile(File{VersionID: v.ID, Role: "render:front", Name: "front.png"}, reason)
	})
	if n := must(t, s, func(tx *Tx) (int, error) { return tx.PurgeVersion(v.ID) }); n != 2 {
		t.Errorf("purged %d files, want 2", n)
	}
	list, err := s.Files(t.Context(), v.ID)
	if err != nil || len(list) != 2 {
		t.Fatalf("the files after the purge: %+v, %v", list, err)
	}
	for _, f := range list {
		want := map[string]string{"model": "", "render:front": reason}[f.Role]
		if f.Hash != "" || f.Size != 0 || f.Purged == "" || f.Missing != want {
			t.Errorf("a purged file %+v, want no hash, no size, when it was purged and missing %q", f, want)
		}
	}
	if n := must(t, s, func(tx *Tx) (int, error) { return tx.PurgeVersion(v.ID) }); n != 0 {
		t.Errorf("purging again purged %d files, want 0", n)
	}
}

// Purging a version's files clears their blobs and marks them purged: the
// version, its files' rows and their roles and names stay. Purging again
// changes nothing.
func TestPurgeVersionKeepsItsFileRows(t *testing.T) {
	s, v := openWithVersion(t)
	model, front := testBlob("model", "model/gltf-binary"), testBlob("front", "image/png")
	fileOf(t, s, v, model, "model", "hero.glb")
	fileOf(t, s, v, front, "render:front", "front.png")
	if n := must(t, s, func(tx *Tx) (int, error) { return tx.PurgeVersion(v.ID) }); n != 2 {
		t.Errorf("purged %d files, want 2", n)
	}
	list, err := s.Files(t.Context(), v.ID)
	if err != nil || len(list) != 2 {
		t.Fatalf("the files after the purge: %+v, %v", list, err)
	}
	for _, f := range list {
		if f.Hash != "" || f.Size != 0 || f.Purged == "" || f.Role == "" || f.Name == "" {
			t.Errorf("a purged file %+v, want no hash, no size and when it was purged", f)
		}
	}
	if n := must(t, s, func(tx *Tx) (int, error) { return tx.PurgeVersion(v.ID) }); n != 0 {
		t.Errorf("purging again purged %d files, want 0", n)
	}
	if _, err := write(t, s, func(tx *Tx) (int, error) { return tx.PurgeVersion("nope") }); !errors.Is(err, ErrNotFound) {
		t.Errorf("purging a version that is not there: %v, want ErrNotFound", err)
	}
}

// A reply's picture marked as a reference, the reference asset's version
// purged and the reply deleted: the mark still names the blob, so a
// collection keeps it (deleting it would fail on the mark's foreign key and
// fail the whole collection).
func TestGCKeepsAReferenceMarksBlob(t *testing.T) {
	s, v := openWithVersion(t)
	shot := testBlob("png bytes for a mark", "image/png")
	addBlob(t, s, shot)
	th := newThread(t, s, v, "owner", "root")
	c := must(t, s, func(tx *Tx) (Comment, error) {
		return tx.Reply(NewReply{ThreadID: th.ID, AuthorID: "owner", Body: "this one", Attachments: []Attachment{{Hash: shot.Hash}}})
	})
	ref := mustAsset(t, s, Asset{Slug: "hat-ref-1", Kind: "image", Name: "ref", Project: "/r/.git"})
	rv := mustVersion(t, s, Version{AssetID: ref.ID, AuthorID: "owner"})
	fileOf(t, s, rv, shot, "image", "hat-ref-1.png")
	if err := s.Write(t.Context(), func(tx *Tx) error {
		_, err := tx.AddReferenceMark(ReferenceMark{ID: "m1", ThreadID: th.ID, BlobHash: shot.Hash, AssetID: ref.ID, Folder: "/r", Path: "refs/x.png", Hash: shot.Hash, CreatedBy: "owner"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Write(t.Context(), func(tx *Tx) error {
		if _, err := tx.PurgeVersion(rv.ID); err != nil {
			return err
		}
		return tx.DeleteComment(c.ID, "owner")
	}); err != nil {
		t.Fatal(err)
	}
	var swept []files.Blob
	if err := s.Write(t.Context(), func(tx *Tx) error {
		var err error
		swept, err = tx.SweepBlobs(Collection{Now: gcNow()})
		return err
	}); err != nil {
		t.Fatalf("the collection fails: %v", err)
	}
	if slices.Contains(hashes(swept), shot.Hash) {
		t.Errorf("swept %v, want the marked blob kept", hashes(swept))
	}
}

// Two projects each with a profile "game" and the default args: the newest
// 3 done builds count per project, so B's newer builds do not drop A's only
// (current) build.
func TestGCKeepsTheNewestBuildsPerProject(t *testing.T) {
	s := openTest(t)
	for _, p := range []string{"/a/.git", "/b/.git"} {
		putProfile(t, s, Profile{Project: p, ID: "game", Title: "Game look", Form: "folder", Path: "/srv/tools/look-render",
			Entry: "look-render.js", Out: "dist", BuildCommand: []string{"npm", "run", "build"}})
	}
	finish := func(project, manifest string, age time.Duration) {
		var b ProfileBuild
		if err := s.Write(t.Context(), func(tx *Tx) error {
			var err error
			b, _, err = tx.QueueBuild(ProfileBuild{Project: project, ProfileID: "game"})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		must(t, s, func(tx *Tx) (*ProfileBuild, error) { return tx.ClaimBuild() })
		m := testBlob(manifest, "application/json")
		if _, err := write(t, s, func(tx *Tx) (ProfileBuild, error) {
			return tx.FinishBuild(b.ID, m, testBlob("log of "+b.ID, "text/plain"), outputOf(manifest), "look-render.js", nil)
		}); err != nil {
			t.Fatal(err)
		}
		at(t, s, "UPDATE profile_builds SET finished = ? WHERE id = ?", age, b.ID)
	}
	finish("/a/.git", "a only", 20*day)
	finish("/b/.git", "b1", 1*day)
	finish("/b/.git", "b2", 2*day)
	finish("/b/.git", "b3", 3*day)
	n := must(t, s, func(tx *Tx) (int, error) { return tx.DropBuilds(gcNow()) })
	cur, err := s.CurrentBuild(t.Context(), "/a/.git", "game", nil)
	if err != nil || cur == nil {
		t.Fatalf("dropped %d builds; A's current build after the collection: %v %v", n, cur, err)
	}
}
