package store

import (
	"encoding/json"
	"errors"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/spiffa/spiffa/internal/files"
)

// queued enqueues a derivative of a recorded blob and returns the row.
func queued(t *testing.T, s *Store, d Derivative) Derivative {
	t.Helper()
	if d.Lane == "" {
		d.Lane = "gltf"
	}
	return must(t, s, func(tx *Tx) (Derivative, error) { return tx.EnqueueDerivative(d) })
}

// claimNext claims the next derivative of a lane, as a worker does.
func claimNext(t *testing.T, s *Store, lane string) *Derivative {
	t.Helper()
	return must(t, s, func(tx *Tx) (*Derivative, error) { return tx.ClaimDerivative(lane, Now()) })
}

// derivative reads a derivative back, or fails the test.
func derivative(t *testing.T, s *Store, k DerivativeKey) Derivative {
	t.Helper()
	d, err := s.Derivative(t.Context(), k)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// stats is a key of the model-stats recipe of a source, without params.
func stats(source string) DerivativeKey {
	return DerivativeKey{Source: source, Recipe: "model-stats", Rev: 1}
}

func TestEnqueueDedupesByKey(t *testing.T) {
	s := openTest(t)
	glb := testBlob("glb", "model/gltf-binary")
	addBlob(t, s, glb)

	first := queued(t, s, Derivative{DerivativeKey: stats(glb.Hash), Priority: 10, AssetID: "a1", VersionID: "v1"})
	if first.State != "queued" || first.Created == "" || first.Priority != 10 || first.AssetID != "a1" || string(first.Params) != "{}" || first.Lane != "gltf" {
		t.Fatalf("the first enqueue = %+v, want a queued row with its priority, asset and {} params", first)
	}
	// the same key again, from another requester, is the row there is
	again := queued(t, s, Derivative{DerivativeKey: stats(glb.Hash), Priority: -10, AssetID: "a2"})
	if again.Priority != 10 || again.AssetID != "a1" || again.Created != first.Created {
		t.Errorf("the same key again = %+v, want the first row %+v", again, first)
	}

	// a failed row is returned as it is, not queued again
	claimNext(t, s, "gltf")
	err := s.Write(t.Context(), func(tx *Tx) error { return tx.FailDerivative(first.DerivativeKey, "bad glb", "stamp", 0) })
	if err != nil {
		t.Fatal(err)
	}
	if failed := queued(t, s, Derivative{DerivativeKey: stats(glb.Hash)}); failed.State != "failed" || failed.Error != "bad glb" {
		t.Errorf("enqueueing a failed key = %+v, want the failed row", failed)
	}

	// other params, or another rev, are another derivative
	hash, params, err := ParamsHash(map[string]any{"size": 256})
	if err != nil {
		t.Fatal(err)
	}
	queued(t, s, Derivative{DerivativeKey: DerivativeKey{Source: glb.Hash, Recipe: "model-stats", Rev: 1, ParamsHash: hash}, Params: params})
	queued(t, s, Derivative{DerivativeKey: DerivativeKey{Source: glb.Hash, Recipe: "model-stats", Rev: 2}})
	if n := count(t, s, "derivatives"); n != 3 {
		t.Errorf("%d derivatives, want 3", n)
	}

	// params that are not the key's params hash, a source that is not
	// recorded, and a source that is not a hash are refused
	_, err = write(t, s, func(tx *Tx) (Derivative, error) {
		return tx.EnqueueDerivative(Derivative{DerivativeKey: DerivativeKey{Source: glb.Hash, Recipe: "model-stats", Rev: 1}, Params: params, Lane: "gltf"})
	})
	if !errors.Is(err, ErrInvalid) {
		t.Errorf("params of another hash: %v, want ErrInvalid", err)
	}
	other := testBlob("not recorded", "text/plain")
	if _, err := write(t, s, func(tx *Tx) (Derivative, error) {
		return tx.EnqueueDerivative(Derivative{DerivativeKey: stats(other.Hash), Lane: "gltf"})
	}); !errors.Is(err, ErrNotFound) {
		t.Errorf("a derivative of a blob that is not recorded: %v, want ErrNotFound", err)
	}
	if _, err := write(t, s, func(tx *Tx) (Derivative, error) {
		return tx.EnqueueDerivative(Derivative{DerivativeKey: stats("abc"), Lane: "gltf"})
	}); !errors.Is(err, ErrInvalid) {
		t.Errorf("a source that is not a hash: %v, want ErrInvalid", err)
	}
}

func TestParamsHashCanonical(t *testing.T) {
	a, canonA, err := ParamsHash(json.RawMessage(`{"b":1,"a":2}`))
	if err != nil {
		t.Fatal(err)
	}
	b, canonB, err := ParamsHash(map[string]any{"a": 2, "b": 1})
	if err != nil {
		t.Fatal(err)
	}
	if a != b || string(canonA) != `{"a":2,"b":1}` || string(canonB) != string(canonA) {
		t.Errorf("ParamsHash = %s %s and %s %s, want the same hash of {\"a\":2,\"b\":1}", a, canonA, b, canonB)
	}
	if len(a) != 64 || !files.ValidHash(a) {
		t.Errorf("ParamsHash = %q, want a SHA-256 in hex", a)
	}
	// nested objects are sorted too, and numbers keep their digits
	c, canonC, err := ParamsHash(json.RawMessage(`{"z":{"y":1,"x":[3,1]},"n":12345678901234567890}`))
	if err != nil || string(canonC) != `{"n":12345678901234567890,"z":{"x":[3,1],"y":1}}` || c == a {
		t.Errorf("nested params = %s %s, %v", c, canonC, err)
	}
	for _, none := range []any{nil, map[string]any{}, json.RawMessage(`{}`), json.RawMessage(` { } `), json.RawMessage(`null`)} {
		if hash, canon, err := ParamsHash(none); err != nil || hash != "" || string(canon) != "{}" {
			t.Errorf("ParamsHash(%#v) = %q %s %v, want \"\" and {}", none, hash, canon, err)
		}
	}
	for _, bad := range []any{json.RawMessage(`[1]`), json.RawMessage(`{"a":`), 3} {
		if _, _, err := ParamsHash(bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("ParamsHash(%#v): %v, want ErrInvalid", bad, err)
		}
	}
}

func TestClaimOrderAndLane(t *testing.T) {
	s := openTest(t)
	low, high, image, later := testBlob("low", "model/gltf-binary"), testBlob("high", "model/gltf-binary"),
		testBlob("image", "image/png"), testBlob("later", "model/gltf-binary")
	for _, b := range []files.Blob{low, high, image, later} {
		addBlob(t, s, b)
	}
	queued(t, s, Derivative{DerivativeKey: stats(low.Hash)})
	tick()
	queued(t, s, Derivative{DerivativeKey: stats(high.Hash), Priority: 10})
	queued(t, s, Derivative{DerivativeKey: DerivativeKey{Source: image.Hash, Recipe: "image-thumb", Rev: 1}, Lane: "image", Priority: 20})
	// a row that may not run for an hour yet, as a retry waits
	queued(t, s, Derivative{DerivativeKey: stats(later.Hash), Priority: 30})
	mustExec(t, s, "UPDATE derivatives SET not_before = ? WHERE recipe_rev = 1 AND priority = 30", timeText(time.Now().Add(time.Hour)))

	before := Now()
	first := claimNext(t, s, "gltf")
	if first == nil || first.Source != high.Hash || first.State != "running" || first.Attempts != 1 || first.Started < before {
		t.Fatalf("the first claim = %+v, want the priority 10 row running, started and on its first attempt", first)
	}
	if second := claimNext(t, s, "gltf"); second == nil || second.Source != low.Hash {
		t.Fatalf("the second claim = %+v, want the priority 0 row", second)
	}
	if none := claimNext(t, s, "gltf"); none != nil {
		t.Errorf("a third claim = %+v, want none: the row left waits an hour", none)
	}
	if d := derivative(t, s, DerivativeKey{Source: image.Hash, Recipe: "image-thumb", Rev: 1}); d.State != "queued" || d.Attempts != 0 {
		t.Errorf("the image lane's row = %+v, want it queued, untouched", d)
	}
	if d := derivative(t, s, stats(later.Hash)); d.State != "queued" {
		t.Errorf("the waiting row = %+v, want it queued", d)
	}
	// its time come, it is claimed
	claimed := must(t, s, func(tx *Tx) (*Derivative, error) {
		return tx.ClaimDerivative("gltf", timeText(time.Now().Add(2*time.Hour)))
	})
	if claimed == nil || claimed.Source != later.Hash {
		t.Errorf("a claim after its time = %+v, want the waiting row", claimed)
	}
}

func TestFinishRecordsBlobAndEmits(t *testing.T) {
	s, v := openWithVersion(t)
	glb := testBlob("glb", "model/gltf-binary")
	addBlob(t, s, glb)
	d := queued(t, s, Derivative{DerivativeKey: stats(glb.Hash), AssetID: v.AssetID, VersionID: v.ID})
	claimNext(t, s, "gltf")
	out := testBlob(`{"spiffaStats":1}`, "application/json")
	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.FinishDerivative(d.DerivativeKey, out, "node 24") }); err != nil {
		t.Fatal(err)
	}

	if recorded, err := s.HasBlob(t.Context(), out.Hash); err != nil || !recorded {
		t.Errorf("the output's blob recorded = %v, %v", recorded, err)
	}
	done := derivative(t, s, d.DerivativeKey)
	if done.State != "done" || done.Output != out.Hash || done.ToolVersion != "node 24" || done.Finished == "" || done.Error != "" {
		t.Errorf("the finished row = %+v", done)
	}
	events, err := s.EventsAfter(t.Context(), 0, Scope{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	var made []Event
	for _, e := range events {
		if strings.HasPrefix(e.Type, "derivative.") {
			made = append(made, e)
		}
	}
	if len(made) != 1 || made[0].Type != "derivative.done" || made[0].AssetID != v.AssetID || made[0].VersionID != v.ID || made[0].ActorID != "" {
		t.Fatalf("the derivative events = %+v, want one derivative.done on the asset and version, by Spiffa", made)
	}
	if !jsonSame(t, made[0].Payload, `{"recipe":"model-stats","source":"`+glb.Hash+`","output":"`+out.Hash+`"}`) {
		t.Errorf("the payload = %s", made[0].Payload)
	}
	if (Scope{Feedback: true}).Matches(made[0]) {
		t.Error("a thumbnail or preview is in the owner's feedback")
	}
	if (Scope{AssetID: v.AssetID}).Matches(made[0]) != true {
		t.Error("a thumbnail or preview is not in its asset's events")
	}
}

func TestBackfillRowsEmitNothing(t *testing.T) {
	s, v := openWithVersion(t)
	done, failed, unasked := testBlob("done", "image/png"), testBlob("failed", "image/png"), testBlob("unasked", "image/png")
	for _, b := range []files.Blob{done, failed, unasked} {
		addBlob(t, s, b)
	}
	thumb := func(source string) DerivativeKey { return DerivativeKey{Source: source, Recipe: "image-thumb", Rev: 1} }
	queued(t, s, Derivative{DerivativeKey: thumb(done.Hash), Lane: "image", Priority: -10, AssetID: v.AssetID, VersionID: v.ID})
	queued(t, s, Derivative{DerivativeKey: thumb(failed.Hash), Lane: "image", Priority: -10, AssetID: v.AssetID, VersionID: v.ID})
	// a row no asset asked for emits nothing either
	queued(t, s, Derivative{DerivativeKey: thumb(unasked.Hash), Lane: "image"})
	before := len(eventTypes(t, s))
	for range 3 {
		claimNext(t, s, "image")
	}
	err := s.Write(t.Context(), func(tx *Tx) error {
		return errors.Join(tx.FinishDerivative(thumb(done.Hash), testBlob("webp", "image/webp"), "sharp"),
			tx.FailDerivative(thumb(failed.Hash), "bad png", "stamp", 0),
			tx.FinishDerivative(thumb(unasked.Hash), testBlob("webp 2", "image/webp"), "sharp"))
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := eventTypes(t, s)[before:]; len(got) != 0 {
		t.Errorf("events %v, want none for backfill rows and rows without an asset", got)
	}
	if d := derivative(t, s, thumb(failed.Hash)); d.State != "failed" {
		t.Errorf("the failed backfill row = %+v", d)
	}
}

func TestFailTransientRetriesOnce(t *testing.T) {
	s, v := openWithVersion(t)
	glb := testBlob("glb", "model/gltf-binary")
	addBlob(t, s, glb)
	d := queued(t, s, Derivative{DerivativeKey: stats(glb.Hash), AssetID: v.AssetID, VersionID: v.ID})
	fail := func(msg string) {
		t.Helper()
		if err := s.Write(t.Context(), func(tx *Tx) error { return tx.FailDerivative(d.DerivativeKey, msg, "stamp-a", time.Minute) }); err != nil {
			t.Fatal(err)
		}
	}

	claimNext(t, s, "gltf")
	before := timeText(time.Now().Add(time.Minute))
	fail("timed out")
	again := derivative(t, s, d.DerivativeKey)
	if again.State != "queued" || again.NotBefore < before || again.Attempts != 1 || again.Error != "timed out" {
		t.Fatalf("after a first transient failure = %+v, want queued a minute on", again)
	}
	if types := eventTypes(t, s); slices.Contains(types, "derivative.failed") {
		t.Fatalf("a failure that is retried emitted derivative.failed: %v", types)
	}

	if retried := must(t, s, func(tx *Tx) (*Derivative, error) {
		return tx.ClaimDerivative("gltf", timeText(time.Now().Add(2*time.Minute)))
	}); retried == nil || retried.Attempts != 2 {
		t.Fatalf("the retry's claim = %+v, want the second attempt", retried)
	}
	fail("timed out again")
	failed := derivative(t, s, d.DerivativeKey)
	if failed.State != "failed" || failed.Error != "timed out again" || failed.ToolVersion != "stamp-a" || failed.Attempts != 2 || failed.Finished == "" {
		t.Errorf("after a second transient failure = %+v, want failed with the tools' stamp", failed)
	}
	if types := eventTypes(t, s); types[len(types)-1] != "derivative.failed" {
		t.Errorf("events %v, want derivative.failed last", types)
	}
}

// A server that died mid-job leaves its rows running: the next start
// queues them again, the attempt counted, and fails one that was running
// its last attempt, so a job that takes the server down does so at most
// twice.
func TestRequeueRunning(t *testing.T) {
	s, v := openWithVersion(t)
	a, b, c, last := testBlob("a", "model/gltf-binary"), testBlob("b", "model/gltf-binary"), testBlob("c", "model/gltf-binary"),
		testBlob("last", "model/gltf-binary")
	for _, blob := range []files.Blob{a, b, c} {
		addBlob(t, s, blob)
		queued(t, s, Derivative{DerivativeKey: stats(blob.Hash)})
		tick() // claimed oldest first
	}
	addBlob(t, s, last)
	queued(t, s, Derivative{DerivativeKey: stats(last.Hash), Priority: 10, AssetID: v.AssetID, VersionID: v.ID})
	// last runs, fails for a while, then runs its second attempt
	claimNext(t, s, "gltf")
	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.FailDerivative(stats(last.Hash), "timed out", "stamp", time.Minute) }); err != nil {
		t.Fatal(err)
	}
	claimNext(t, s, "gltf")
	claimNext(t, s, "gltf")
	if second := must(t, s, func(tx *Tx) (*Derivative, error) {
		return tx.ClaimDerivative("gltf", timeText(time.Now().Add(2*time.Minute)))
	}); second == nil || second.Source != last.Hash || second.Attempts != 2 {
		t.Fatalf("the second attempt's claim = %+v", second)
	}

	type counts struct{ requeued, failed int }
	requeue := func() counts {
		return must(t, s, func(tx *Tx) (counts, error) {
			requeued, failed, err := tx.RequeueRunning("", "stamp-b")
			return counts{requeued, failed}, err
		})
	}
	if got := requeue(); got != (counts{2, 1}) {
		t.Errorf("RequeueRunning = %+v, want 2 queued again and 1 failed", got)
	}
	for blob, attempts := range map[files.Blob]int{a: 1, b: 1, c: 0} {
		if d := derivative(t, s, stats(blob.Hash)); d.State != "queued" || d.Attempts != attempts {
			t.Errorf("%s = %+v, want queued with %d attempts", blob.Hash[:8], d, attempts)
		}
	}
	got := derivative(t, s, stats(last.Hash))
	if got.State != "failed" || got.Error != "stopped mid-job on its last attempt" || got.ToolVersion != "stamp-b" || got.Finished == "" {
		t.Errorf("the row stopped on its last attempt = %+v, want failed, stopped mid-job on its last attempt, under the tools' stamp", got)
	}
	if types := eventTypes(t, s); types[len(types)-1] != "derivative.failed" {
		t.Errorf("events %v, want derivative.failed last", types)
	}
	if got := requeue(); got != (counts{}) {
		t.Errorf("RequeueRunning again = %+v, want nothing", got)
	}
}

// A lane's rows left running are queued again before its next claim, as a
// lane runs one job at a time: the rows of other lanes stay as they are.
func TestRequeueRunningOfALane(t *testing.T) {
	s := openTest(t)
	glb, png := testBlob("glb", "model/gltf-binary"), testBlob("png", "image/png")
	addBlob(t, s, glb)
	addBlob(t, s, png)
	queued(t, s, Derivative{DerivativeKey: stats(glb.Hash)})
	thumb := queued(t, s, Derivative{DerivativeKey: DerivativeKey{Source: png.Hash, Recipe: "image-thumb", Rev: 1}, Lane: "image"})
	claimNext(t, s, "gltf")
	claimNext(t, s, "image")
	got := must(t, s, func(tx *Tx) ([2]int, error) {
		requeued, failed, err := tx.RequeueRunning("gltf", "stamp")
		return [2]int{requeued, failed}, err
	})
	if got != [2]int{1, 0} {
		t.Errorf("RequeueRunning of gltf = %v, want 1 queued again", got)
	}
	if d := derivative(t, s, stats(glb.Hash)); d.State != "queued" || d.Attempts != 1 {
		t.Errorf("the gltf row = %+v, want queued, its attempt counted", d)
	}
	if d := derivative(t, s, thumb.DerivativeKey); d.State != "running" {
		t.Errorf("the image row = %+v, want it running still", d)
	}
}

// Queued rows of a recipe, rev or lane Spiffa no longer makes fail at start,
// and quietly: a release that bumps a recipe fails many at once.
func TestFailNotMade(t *testing.T) {
	s, v := openWithVersion(t)
	old, gone, moved, current, done := testBlob("old", "model/gltf-binary"), testBlob("gone", "model/gltf-binary"),
		testBlob("moved", "model/gltf-binary"), testBlob("current", "model/gltf-binary"), testBlob("done", "model/gltf-binary")
	for _, b := range []files.Blob{old, gone, moved, current, done} {
		addBlob(t, s, b)
	}
	asked := func(k DerivativeKey, lane string) Derivative {
		return queued(t, s, Derivative{DerivativeKey: k, Lane: lane, Priority: 10, AssetID: v.AssetID, VersionID: v.ID})
	}
	// done's is made under rev 1
	asked(stats(done.Hash), "gltf")
	claimNext(t, s, "gltf")
	if err := s.Write(t.Context(), func(tx *Tx) error {
		return tx.FinishDerivative(stats(done.Hash), testBlob("stats", "application/json"), "node")
	}); err != nil {
		t.Fatal(err)
	}
	asked(stats(old.Hash), "gltf")
	asked(DerivativeKey{Source: gone.Hash, Recipe: "model-gone", Rev: 1}, "gltf")
	asked(DerivativeKey{Source: moved.Hash, Recipe: "model-stats", Rev: 2}, "heavy")
	asked(DerivativeKey{Source: current.Hash, Recipe: "model-stats", Rev: 2}, "gltf")
	before := len(eventTypes(t, s))
	// each lane's rows fail under that lane's tools
	stampOf := func(lane string) string { return "stamp of " + lane }
	n := must(t, s, func(tx *Tx) (int, error) { return tx.FailNotMade([]Made{{"model-stats", 2, "gltf"}}, stampOf) })
	if n != 3 {
		t.Errorf("FailNotMade = %d, want the old rev's, the gone recipe's and the moved lane's rows", n)
	}
	for k, want := range map[DerivativeKey]struct{ why, stamp string }{
		stats(old.Hash): {"Spiffa no longer makes model-stats rev 1", "stamp of gltf"},
		{Source: gone.Hash, Recipe: "model-gone", Rev: 1}:   {"Spiffa no longer makes model-gone rev 1", "stamp of gltf"},
		{Source: moved.Hash, Recipe: "model-stats", Rev: 2}: {"Spiffa no longer makes model-stats rev 2", "stamp of heavy"},
	} {
		if d := derivative(t, s, k); d.State != "failed" || d.Error != want.why || d.ToolVersion != want.stamp || d.Finished == "" {
			t.Errorf("%s rev %d = %+v, want failed under %s: %s", k.Recipe, k.Rev, d, want.stamp, want.why)
		}
	}
	if d := derivative(t, s, DerivativeKey{Source: current.Hash, Recipe: "model-stats", Rev: 2}); d.State != "queued" {
		t.Errorf("the current rev's row = %+v, want queued", d)
	}
	if d := derivative(t, s, stats(done.Hash)); d.State != "done" {
		t.Errorf("a done row of the old rev = %+v, want done, as a picture shown meanwhile", d)
	}
	if got := eventTypes(t, s)[before:]; len(got) != 0 {
		t.Errorf("events %v, want none", got)
	}
}

// A job a stopping server did not finish goes back to the queue, its
// attempt not counted.
func TestUnclaimDerivative(t *testing.T) {
	s := openTest(t)
	glb, other := testBlob("glb", "model/gltf-binary"), testBlob("other", "model/gltf-binary")
	addBlob(t, s, glb)
	addBlob(t, s, other)
	d := queued(t, s, Derivative{DerivativeKey: stats(glb.Hash)})
	waiting := queued(t, s, Derivative{DerivativeKey: stats(other.Hash)})
	claimNext(t, s, "gltf")
	err := s.Write(t.Context(), func(tx *Tx) error {
		return errors.Join(tx.UnclaimDerivative(d.DerivativeKey), tx.UnclaimDerivative(waiting.DerivativeKey))
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := derivative(t, s, d.DerivativeKey); got.State != "queued" || got.Attempts != 0 {
		t.Errorf("the job a stop left = %+v, want queued with no attempts", got)
	}
	if got := derivative(t, s, waiting.DerivativeKey); got.State != "queued" || got.Attempts != 0 {
		t.Errorf("a queued row unclaimed = %+v, want it as it was", got)
	}
}

// A request at a higher priority moves a queued or running row up, as a
// publish's stats overtake a backfill's, and names its asset when the row
// had none, so that the asset hears when it is done; a finished row stays
// as it is.
func TestEnqueueRaisesQueuedPriority(t *testing.T) {
	s := openTest(t)
	glb := testBlob("glb", "model/gltf-binary")
	addBlob(t, s, glb)
	queued(t, s, Derivative{DerivativeKey: stats(glb.Hash), Priority: -10})
	raised := queued(t, s, Derivative{DerivativeKey: stats(glb.Hash), Priority: 10, AssetID: "a1", VersionID: "v1"})
	if raised.Priority != 10 || raised.AssetID != "a1" || raised.VersionID != "v1" || raised.State != "queued" {
		t.Errorf("a backfill row asked for at 10 = %+v, want priority 10 for asset a1", raised)
	}
	if lower := queued(t, s, Derivative{DerivativeKey: stats(glb.Hash), Priority: 5, AssetID: "a2"}); lower.Priority != 10 || lower.AssetID != "a1" {
		t.Errorf("asked for at 5 = %+v, want it as it was", lower)
	}
	claimNext(t, s, "gltf")
	if running := queued(t, s, Derivative{DerivativeKey: stats(glb.Hash), Priority: 20}); running.Priority != 20 || running.State != "running" {
		t.Errorf("a running row asked for at 20 = %+v, want it running at 20", running)
	}

	// a backfill's row that is running when an asset asks for it tells
	// that asset when it is done
	s, v := openWithVersion(t)
	png := testBlob("png", "image/png")
	addBlob(t, s, png)
	thumb := DerivativeKey{Source: png.Hash, Recipe: "image-thumb", Rev: 1}
	queued(t, s, Derivative{DerivativeKey: thumb, Lane: "image", Priority: -10})
	claimNext(t, s, "image")
	if asked := queued(t, s, Derivative{DerivativeKey: thumb, Lane: "image", Priority: 10, AssetID: v.AssetID, VersionID: v.ID}); asked.AssetID != v.AssetID {
		t.Errorf("a running backfill row asked for by an asset = %+v, want it named", asked)
	}
	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.FinishDerivative(thumb, testBlob("webp", "image/webp"), "sharp") }); err != nil {
		t.Fatal(err)
	}
	if types := eventTypes(t, s); types[len(types)-1] != "derivative.done" {
		t.Errorf("events %v, want derivative.done last", types)
	}
}

// A lane's failures are queued again under new tools of that lane only:
// those that failed under another stamp, or none; another lane's stay.
func TestRequeueFailedOlderTools(t *testing.T) {
	s := openTest(t)
	failed := func(name, lane, stamp string) DerivativeKey {
		t.Helper()
		blob := testBlob(name, "video/mp4")
		addBlob(t, s, blob)
		k := DerivativeKey{Source: blob.Hash, Recipe: lane + "-job", Rev: 1}
		queued(t, s, Derivative{DerivativeKey: k, Lane: lane})
		claimNext(t, s, lane)
		if err := s.Write(t.Context(), func(tx *Tx) error { return tx.FailDerivative(k, "no tools", stamp, 0) }); err != nil {
			t.Fatal(err)
		}
		return k
	}
	gltfOld, gltfCurrent := failed("gltf old", "gltf", "a"), failed("gltf current", "gltf", "b")
	ffmpegOld, ffmpegNone, ffmpegCurrent := failed("ffmpeg old", "ffmpeg", "ffmpeg 7"), failed("ffmpeg none", "ffmpeg", ""),
		failed("ffmpeg current", "ffmpeg", "ffmpeg 8")
	transcode := failed("transcode", "transcode", "ffmpeg 7")

	if n := must(t, s, func(tx *Tx) (int, error) { return tx.RequeueFailedOlderTools("ffmpeg", "ffmpeg 8") }); n != 2 {
		t.Errorf("RequeueFailedOlderTools(ffmpeg) = %d, want the rows of ffmpeg 7 and of no tools", n)
	}
	if n := must(t, s, func(tx *Tx) (int, error) { return tx.RequeueFailedOlderTools("gltf", "b") }); n != 1 {
		t.Errorf("RequeueFailedOlderTools(gltf) = %d, want 1", n)
	}
	for k, want := range map[DerivativeKey]string{gltfOld: "queued", gltfCurrent: "failed", ffmpegOld: "queued", ffmpegNone: "queued",
		ffmpegCurrent: "failed", transcode: "failed"} {
		if d := derivative(t, s, k); d.State != want || want == "queued" && d.Attempts != 0 {
			t.Errorf("%s of %s = %+v, want %s", k.Recipe, k.Source, d, want)
		}
	}
}

func TestRetryDerivative(t *testing.T) {
	s := openTest(t)
	glb := testBlob("glb", "model/gltf-binary")
	addBlob(t, s, glb)
	d := queued(t, s, Derivative{DerivativeKey: stats(glb.Hash)})
	claimNext(t, s, "gltf")
	err := s.Write(t.Context(), func(tx *Tx) error {
		return errors.Join(tx.FailDerivative(d.DerivativeKey, "bad glb", "stamp", 0), tx.RetryDerivative(d.DerivativeKey))
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := derivative(t, s, d.DerivativeKey); got.State != "queued" || got.Attempts != 0 {
		t.Errorf("a retried row = %+v, want queued with no attempts", got)
	}
	missing := stats(testBlob("missing", "model/gltf-binary").Hash)
	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.RetryDerivative(missing) }); !errors.Is(err, ErrNotFound) {
		t.Errorf("retrying a row that is not there: %v, want ErrNotFound", err)
	}
}

func TestDerivativeReads(t *testing.T) {
	s := openTest(t)
	glb := testBlob("glb", "model/gltf-binary")
	addBlob(t, s, glb)
	key := func(size int) DerivativeKey {
		hash, _, err := ParamsHash(map[string]int{"size": size})
		if err != nil {
			t.Fatal(err)
		}
		return DerivativeKey{Source: glb.Hash, Recipe: "model-thumb", Rev: 1, ParamsHash: hash}
	}
	if d, err := s.NewestDone(t.Context(), glb.Hash, "model-thumb"); err != nil || d != nil {
		t.Fatalf("NewestDone before any = %+v, %v", d, err)
	}
	for i, size := range []int{128, 256, 512} {
		_, params, _ := ParamsHash(map[string]int{"size": size})
		queued(t, s, Derivative{DerivativeKey: key(size), Params: params, Lane: "browser"})
		if i < 2 {
			claimNext(t, s, "browser")
			tick()
			if err := s.Write(t.Context(), func(tx *Tx) error {
				return tx.FinishDerivative(key(size), testBlob("webp "+string(params), "image/webp"), "chrome")
			}); err != nil {
				t.Fatal(err)
			}
		}
	}
	newest, err := s.NewestDone(t.Context(), glb.Hash, "model-thumb")
	if err != nil || newest == nil || newest.ParamsHash != key(256).ParamsHash || !jsonSame(t, newest.Params, `{"size":256}`) {
		t.Errorf("NewestDone = %+v, %v, want the 256 one, whatever its params", newest, err)
	}
	all, err := s.DerivativesOf(t.Context(), glb.Hash, "model-thumb")
	if err != nil || len(all) != 3 {
		t.Fatalf("DerivativesOf = %+v, %v, want 3", all, err)
	}
	if other, err := s.DerivativesOf(t.Context(), glb.Hash, "model-stats"); err != nil || len(other) != 0 {
		t.Errorf("DerivativesOf another recipe = %+v, %v", other, err)
	}
	if _, err := s.Derivative(t.Context(), stats(glb.Hash)); !errors.Is(err, ErrNotFound) {
		t.Errorf("a derivative that is not there: %v, want ErrNotFound", err)
	}
	if _, err := s.DerivativesOf(t.Context(), "abc", "model-thumb"); !errors.Is(err, ErrInvalid) {
		t.Errorf("a source that is not a hash: %v, want ErrInvalid", err)
	}

	// a touch marks its use
	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.TouchDerivative(key(128)) }); err != nil {
		t.Fatal(err)
	}
	if d := derivative(t, s, key(128)); d.LastUsed == "" {
		t.Errorf("a touched row = %+v, want its last use", d)
	}
}

func TestAddBlobTouches(t *testing.T) {
	s := openTest(t)
	b := testBlob("glb", "model/gltf-binary")
	read := func() (created, touched string) {
		t.Helper()
		key, _ := blobKey(b.Hash)
		if err := s.Read().QueryRowContext(t.Context(), "SELECT created, touched FROM blobs WHERE hash = ?", key).Scan(&created, &touched); err != nil {
			t.Fatal(err)
		}
		return created, touched
	}
	addBlob(t, s, b)
	if created, touched := read(); touched != created {
		t.Errorf("a new blob touched %s, want its creation %s", touched, created)
	}
	tick()
	addBlob(t, s, b)
	if created, touched := read(); touched <= created {
		t.Errorf("a blob added again touched %s, want after its creation %s", touched, created)
	}
}

// Homes made before migration 00010 keep their blobs and derivatives
// through it, which snapshots them first.
func TestMigration00010KeepsRows(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	s, err := open(home, migrationsBefore(t, "00010"))
	if err != nil {
		t.Fatal(err)
	}
	// the rows as the schema before 00010 has them
	glb, out := testBlob("glb", "model/gltf-binary"), testBlob("stats", "application/json")
	glbKey, _ := blobKey(glb.Hash)
	outKey, _ := blobKey(out.Hash)
	for _, b := range []struct {
		key  []byte
		blob files.Blob
	}{{glbKey, glb}, {outKey, out}} {
		mustExec(t, s, "INSERT INTO blobs (hash, size, mime, created) VALUES (?, ?, ?, ?)", b.key, b.blob.Size, b.blob.MIME, Now())
	}
	mustExec(t, s, `INSERT INTO derivatives (source_hash, recipe, recipe_rev, output_hash, state, tool_version, created)
		VALUES (?, 'model-stats', 1, ?, 'done', 'node 24', '2026-12-01T00:00:00.000Z')`, glbKey, outKey)
	s.Close()

	s, err = Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	d := derivative(t, s, stats(glb.Hash))
	if d.State != "done" || d.Output != out.Hash || d.ToolVersion != "node 24" || string(d.Params) != "{}" || d.Lane != "" || d.Attempts != 0 || d.Created != "2026-12-01T00:00:00.000Z" {
		t.Errorf("the derivative after 00010 = %+v", d)
	}
	for _, b := range []files.Blob{glb, out} {
		if recorded, err := s.HasBlob(t.Context(), b.Hash); err != nil || !recorded {
			t.Errorf("blob %s after 00010: %v, %v", b.Hash[:8], recorded, err)
		}
	}
	var uploads int
	if err := s.Read().QueryRowContext(t.Context(), "SELECT count(*) FROM sqlite_schema WHERE name = 'pending_uploads'").Scan(&uploads); err != nil || uploads != 0 {
		t.Errorf("pending_uploads after 00010: %d, %v", uploads, err)
	}
	snapshots, err := filepath.Glob(filepath.Join(home, "snapshots", "spiffa-*.db"))
	if err != nil || len(snapshots) != 1 {
		t.Errorf("snapshots %v, %v, want one", snapshots, err)
	}
}

// migrationsBefore is the store's migrations numbered below first, such as
// "00010": the schema of a home that a later build migrates.
func migrationsBefore(t *testing.T, first string) fs.FS {
	t.Helper()
	m := fstest.MapFS{}
	entries, err := fs.ReadDir(migrations, ".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() >= first {
			continue
		}
		data, err := fs.ReadFile(migrations, e.Name())
		if err != nil {
			t.Fatal(err)
		}
		m[e.Name()] = &fstest.MapFile{Data: data}
	}
	return m
}

// jsonSame tells whether a JSON text holds the same value as want.
func jsonSame(t *testing.T, got json.RawMessage, want string) bool {
	t.Helper()
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("%s: %v", got, err)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("%s: %v", want, err)
	}
	gb, _ := json.Marshal(g)
	wb, _ := json.Marshal(w)
	return string(gb) == string(wb)
}
