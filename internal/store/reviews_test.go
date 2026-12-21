package store

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/pressly/goose/v3"
)

func verdict(t *testing.T, s *Store, v Version, value, created string) Verdict {
	t.Helper()
	return must(t, s, func(tx *Tx) (Verdict, error) {
		return tx.AddVerdict(Verdict{VersionID: v.ID, ReviewerID: "owner", Value: value, Created: created})
	})
}

func TestVersionStatus(t *testing.T) {
	approved := &Verdict{Value: "approved"}
	changes := &Verdict{Value: "changes_requested"}
	for _, c := range []struct {
		latest *Verdict
		newer  bool
		want   string
	}{
		{nil, false, "in_review"},
		{nil, true, "superseded"},
		{approved, false, "approved"},
		{approved, true, "approved"},
		{changes, false, "changes_requested"},
		{changes, true, "changes_requested"},
	} {
		if got := VersionStatus(c.latest, c.newer); got != c.want {
			t.Errorf("VersionStatus(%v, %v) = %s, want %s", c.latest, c.newer, got, c.want)
		}
	}
}

func TestAddVerdictAndLatestVerdict(t *testing.T) {
	s, v := openWithVersion(t)
	if latest, err := s.LatestVerdict(t.Context(), v.ID); err != nil || latest != nil {
		t.Fatalf("LatestVerdict before any = %+v, %v; want nil", latest, err)
	}
	first := must(t, s, func(tx *Tx) (Verdict, error) {
		return tx.AddVerdict(Verdict{VersionID: v.ID, ReviewerID: "owner", Value: "changes_requested", Body: "Cap too yellow"})
	})
	if first.ID == "" || first.Created == "" || first.Body != "Cap too yellow" {
		t.Fatalf("AddVerdict = %+v", first)
	}
	second := verdict(t, s, v, "approved", first.Created) // the same millisecond
	latest, err := s.LatestVerdict(t.Context(), v.ID)
	if err != nil || latest == nil || *latest != second {
		t.Fatalf("LatestVerdict = %+v, %v; want %+v", latest, err, second)
	}

	events, err := s.EventsAfter(t.Context(), 0, Scope{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || events[0].Type != "verdict.added" || events[0].ActorID != "owner" ||
		events[0].AssetID != v.AssetID || events[0].VersionID != v.ID {
		t.Fatalf("events = %+v", events)
	}
	if _, err := write(t, s, func(tx *Tx) (Verdict, error) {
		return tx.AddVerdict(Verdict{VersionID: v.ID, ReviewerID: "owner", Value: "maybe"})
	}); err == nil {
		t.Fatal("a verdict of maybe was kept")
	}
	if _, err := write(t, s, func(tx *Tx) (Verdict, error) {
		return tx.AddVerdict(Verdict{VersionID: "no-such-version", ReviewerID: "owner", Value: "approved"})
	}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a verdict on an unknown version: %v, want ErrNotFound", err)
	}
}

// versionsAwaiting lists the versions of an asset awaiting an agent.
func versionsAwaiting(t *testing.T, s *Store, assetID string) []string {
	t.Helper()
	verdicts, err := s.VerdictsAwaitingAgent(t.Context(), VerdictQuery{AssetID: assetID})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, v := range verdicts {
		out = append(out, v.VersionID)
	}
	return out
}

func TestVersionAwaitingAgentAfterChangesRequested(t *testing.T) {
	s, v1 := openWithVersion(t)
	listed := func() int {
		t.Helper()
		rows, err := s.ListAssets(t.Context(), AssetFilter{})
		if err != nil {
			t.Fatal(err)
		}
		return rows[0].Awaiting
	}
	check := func(step string, wantVersions []string, wantListed int) {
		t.Helper()
		if got := versionsAwaiting(t, s, v1.AssetID); !slices.Equal(got, wantVersions) {
			t.Errorf("%s: versions awaiting an agent = %v, want %v", step, got, wantVersions)
		}
		if got := listed(); got != wantListed {
			t.Errorf("%s: the asset list's awaiting = %d, want %d", step, got, wantListed)
		}
	}

	check("no verdict", nil, 0)
	changes := verdict(t, s, v1, "changes_requested", "")
	check("changes requested", []string{v1.ID}, 1)
	read := changes
	read.AssetSlug = "char-06"
	if got, err := s.VerdictsAwaitingAgent(t.Context(), VerdictQuery{}); err != nil || len(got) != 1 || got[0] != read {
		t.Fatalf("every awaiting verdict = %+v, %v; want %+v, with its asset's slug", got, err, read)
	}
	// Since keeps the verdicts given after an event
	last, err := s.LastEventID(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for since, want := range map[int64]int{last - 1: 1, last: 0} {
		if got, err := s.VerdictsAwaitingAgent(t.Context(), VerdictQuery{Since: since}); err != nil || len(got) != want {
			t.Errorf("verdicts after event %d = %+v, %v; want %d", since, got, err, want)
		}
	}

	th := newThread(t, s, v1, "owner", "The cap is too yellow")
	check("an owner's thread", []string{v1.ID}, 2)

	// A newer draft is a test build, not an answer; neither are the owner's
	// own words.
	draft := mustVersion(t, s, Version{AssetID: v1.AssetID, Draft: true})
	reply(t, s, th.ID, "owner", "and the brim")
	check("a draft and the owner's reply", []string{v1.ID}, 2)

	tick()
	reply(t, s, th.ID, "claude-code", "Toned it down")
	check("an agent's reply on the version", nil, 0)

	tick()
	verdict(t, s, v1, "changes_requested", "")
	check("changes requested again", []string{v1.ID}, 1)
	tick()
	verdict(t, s, v1, "approved", "")
	check("approved", nil, 0)
	tick()
	verdict(t, s, v1, "changes_requested", "")
	check("changes requested a third time", []string{v1.ID}, 1)

	mustPromote(t, s, draft.ID)
	check("a newer version", nil, 0)

	if got, err := s.VerdictsAwaitingAgent(t.Context(), VerdictQuery{Project: "/elsewhere/.git"}); err != nil || len(got) != 0 {
		t.Fatalf("another project's awaiting verdicts = %+v, %v", got, err)
	}
}

// TestVersionAwaitingAgentIsAnsweredAnywhereOnTheAsset: a verdict asking
// for changes is answered by an agent's reply on any of the asset's threads
// after it, an agent resolving any of them after it, or a newer version,
// neither a draft nor withdrawn, published after it.
// A withdrawn version answers no request for changes, and is never the
// asset's latest: the version before it still awaits an agent, and stays
// the latest, in review.
func TestWithdrawnAnswersNothing(t *testing.T) {
	s, v1 := openWithVersion(t)
	verdict(t, s, v1, "changes_requested", "")
	mustVersion(t, s, Version{AssetID: v1.AssetID, AuthorID: "claude-code", Withdrawn: Now()})
	if got := versionsAwaiting(t, s, v1.AssetID); !slices.Equal(got, []string{v1.ID}) {
		t.Errorf("versions awaiting an agent after a withdrawn v2 = %v, want v1 %s", got, v1.ID)
	}
	rows, err := s.ListAssets(t.Context(), AssetFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if r := rows[0]; r.Awaiting != 1 || r.Latest == nil || r.Latest.ID != v1.ID || r.Status != "changes_requested" {
		t.Errorf("the asset list after a withdrawn v2 = %+v, want v1 latest, awaiting an agent", r)
	}
}

// A request for changes on a withdrawn version awaits no agent: the
// version answers nothing and is never the live one.
func TestWithdrawnVersionAwaitsNoAgent(t *testing.T) {
	s, v1 := openWithVersion(t)
	v2 := mustVersion(t, s, Version{AssetID: v1.AssetID, Withdrawn: Now()})
	verdict(t, s, v2, "changes_requested", "")
	if got := versionsAwaiting(t, s, v1.AssetID); got != nil {
		t.Errorf("versions awaiting an agent after changes requested on the withdrawn v2 = %v, want none", got)
	}
	if r := assetRow(t, s, "char-06"); r.Awaiting != 0 || r.Latest == nil || r.Latest.ID != v1.ID {
		t.Errorf("the asset list = %+v, want v1 latest and nothing awaiting an agent", r)
	}
}

// A request for changes on an older version is answered once the owner
// gives a verdict on a newer version after it: the owner moved on. A verdict
// on the newer version from before the request, or on a withdrawn one,
// answers nothing.
func TestVerdictOnANewerVersionAnswersAnOlderRequest(t *testing.T) {
	s, v1 := openWithVersion(t)
	v2 := mustVersion(t, s, Version{AssetID: v1.AssetID, AuthorID: "claude-code"})
	tick()
	verdict(t, s, v2, "approved", "")
	tick()
	verdict(t, s, v1, "changes_requested", "")
	if got := versionsAwaiting(t, s, v1.AssetID); !slices.Equal(got, []string{v1.ID}) {
		t.Fatalf("changes requested on v1 after v2's approval: versions awaiting an agent = %v, want v1 %s", got, v1.ID)
	}
	v3 := mustVersion(t, s, Version{AssetID: v1.AssetID, AuthorID: "claude-code", Withdrawn: Now()})
	tick()
	verdict(t, s, v3, "approved", "")
	if got := versionsAwaiting(t, s, v1.AssetID); !slices.Equal(got, []string{v1.ID}) {
		t.Fatalf("an approval of the withdrawn v3: versions awaiting an agent = %v, want v1 %s still", got, v1.ID)
	}
	tick()
	verdict(t, s, v2, "approved", "")
	if got := versionsAwaiting(t, s, v1.AssetID); got != nil {
		t.Fatalf("the owner approved v2 after the request on v1: versions awaiting an agent = %v, want none", got)
	}
	if r := assetRow(t, s, "char-06"); r.Awaiting != 0 {
		t.Errorf("the asset list = %+v, want nothing awaiting an agent", r)
	}
}

func TestVersionAwaitingAgentIsAnsweredAnywhereOnTheAsset(t *testing.T) {
	s, v1 := openWithVersion(t)
	carried := newThread(t, s, v1, "owner", "The cap is too yellow") // written on v1, carried over to v2
	v2 := mustVersion(t, s, Version{AssetID: v1.AssetID})
	brim := newThread(t, s, v2, "owner", "The brim is too wide")
	requestChanges := func(step string) {
		t.Helper()
		tick()
		verdict(t, s, v2, "changes_requested", "")
		if got := versionsAwaiting(t, s, v1.AssetID); !slices.Equal(got, []string{v2.ID}) {
			t.Fatalf("%s: versions awaiting an agent = %v, want v2 only", step, got)
		}
		tick()
	}
	answered := func(step string) {
		t.Helper()
		if got := versionsAwaiting(t, s, v1.AssetID); got != nil {
			t.Fatalf("%s: versions awaiting an agent = %v, want none", step, got)
		}
	}

	requestChanges("v2's first verdict")
	reply(t, s, carried.ID, "codex", "Fixed in the shader")
	answered("an agent's reply on a thread carried over from v1")

	requestChanges("a verdict after the agent's reply") // an answer before the verdict is no answer
	must(t, s, func(tx *Tx) (Thread, error) { return tx.SetResolved(brim.ID, "owner", true, 0) })
	if got := versionsAwaiting(t, s, v1.AssetID); !slices.Equal(got, []string{v2.ID}) {
		t.Fatalf("the owner resolved a thread: versions awaiting an agent = %v, want v2 still", got)
	}
	must(t, s, func(tx *Tx) (Thread, error) { return tx.SetResolved(brim.ID, "owner", false, 0) })
	tick()
	must(t, s, func(tx *Tx) (Thread, error) { return tx.SetResolved(brim.ID, "claude-code", true, 3) })
	answered("an agent resolved a thread")

	requestChanges("a verdict after the agent's resolve") // a resolve before the verdict is no answer
	mustVersion(t, s, Version{AssetID: v1.AssetID, Draft: true})
	if got := versionsAwaiting(t, s, v1.AssetID); !slices.Equal(got, []string{v2.ID}) {
		t.Fatalf("a newer draft: versions awaiting an agent = %v, want v2 still", got)
	}
	mustVersion(t, s, Version{AssetID: v1.AssetID})
	answered("a newer version")
}

func TestDraftsGetNoVerdictAndAwaitNoAgent(t *testing.T) {
	s, v1 := openWithVersion(t)
	draft := mustVersion(t, s, Version{AssetID: v1.AssetID, Draft: true})
	_, err := write(t, s, func(tx *Tx) (Verdict, error) {
		return tx.AddVerdict(Verdict{VersionID: draft.ID, ReviewerID: "owner", Value: "changes_requested"})
	})
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "a draft gets no verdict; promote it first") {
		t.Fatalf("a verdict on a draft: %v, want ErrInvalid: a draft gets no verdict; promote it first", err)
	}
	if n := count(t, s, "reviews"); n != 0 {
		t.Fatalf("%d verdicts kept, want 0", n)
	}

	// A draft's verdict from before this rule (or written by hand) asks no
	// agent for anything.
	mustExec(t, s, "INSERT INTO reviews (id, version_id, reviewer_id, verdict, created) VALUES ('r1', ?, 'owner', 'changes_requested', ?)", draft.ID, Now())
	if got := versionsAwaiting(t, s, v1.AssetID); got != nil {
		t.Fatalf("versions awaiting an agent = %v, want none: the verdict is on a draft", got)
	}
	rows, err := s.ListAssets(t.Context(), AssetFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if rows[0].Awaiting != 0 {
		t.Fatalf("the asset list's awaiting = %d, want 0", rows[0].Awaiting)
	}
	mustPromote(t, s, draft.ID)
	if got := versionsAwaiting(t, s, v1.AssetID); !slices.Equal(got, []string{draft.ID}) {
		t.Fatalf("after the promote: versions awaiting an agent = %v, want the promoted one", got)
	}
}

func TestArchivedAssetsAwaitNoAgent(t *testing.T) {
	s, v := openWithVersion(t)
	other := mustAsset(t, s, Asset{Slug: "plan", Kind: "text", Name: "Plan"})
	p1 := mustVersion(t, s, Version{AssetID: other.ID})
	for _, ver := range []Version{v, p1} {
		newThread(t, s, ver, "owner", "The cap is too yellow")
		verdict(t, s, ver, "changes_requested", "")
	}
	awaitingThreads := func() []string {
		t.Helper()
		threads, err := s.Threads(t.Context(), ThreadQuery{AwaitingAgent: true})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, th := range threads {
			out = append(out, th.AssetID)
		}
		return out
	}
	awaitingVersions := func() []string {
		t.Helper()
		return versionsAwaiting(t, s, "")
	}
	listed := func() map[string]int {
		t.Helper()
		rows, err := s.ListAssets(t.Context(), AssetFilter{})
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]int{}
		for _, r := range rows {
			out[r.Slug] = r.Awaiting
		}
		return out
	}
	if got := awaitingThreads(); !slices.Equal(got, []string{v.AssetID, other.ID}) {
		t.Fatalf("threads awaiting an agent are on %v, want both assets", got)
	}
	if got := awaitingVersions(); !slices.Equal(got, []string{v.ID, p1.ID}) {
		t.Fatalf("versions awaiting an agent = %v, want both", got)
	}
	if got := listed(); got["char-06"] != 2 || got["plan"] != 2 {
		t.Fatalf("the asset list's awaiting = %v, want 2 each", got)
	}

	mustExec(t, s, "UPDATE assets SET archived = ? WHERE id = ?", Now(), v.AssetID)
	if got := awaitingThreads(); !slices.Equal(got, []string{other.ID}) {
		t.Errorf("threads awaiting an agent are on %v, want plan's only", got)
	}
	if got := awaitingVersions(); !slices.Equal(got, []string{p1.ID}) {
		t.Errorf("versions awaiting an agent = %v, want plan's only", got)
	}
	threads, err := s.Threads(t.Context(), ThreadQuery{AssetID: v.AssetID})
	if err != nil {
		t.Fatal(err)
	}
	if len(threads) != 1 || threads[0].AwaitingAgent {
		t.Errorf("the archived asset's threads = %+v, want one that awaits no agent", threads)
	}
	if got := listed(); len(got) != 1 || got["plan"] != 2 {
		t.Errorf("the asset list's awaiting = %v, want plan's 2 only", got)
	}
}

func TestThreadsAndLinksKeepVersionsToTheirAssets(t *testing.T) {
	s, v1 := openWithVersion(t)
	plan := mustAsset(t, s, Asset{Slug: "plan", Kind: "text", Name: "Plan"})
	p1 := mustVersion(t, s, Version{AssetID: plan.ID})

	_, err := write(t, s, func(tx *Tx) (Thread, error) {
		return tx.NewThread(NewThread{AssetID: v1.AssetID, VersionID: p1.ID, AuthorID: "owner", Body: "x"})
	})
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("a thread on char-06 written on plan's v1: %v, want ErrInvalid", err)
	}
	if n := count(t, s, "threads"); n != 0 {
		t.Fatalf("%d threads kept, want 0", n)
	}
	if th := newThread(t, s, p1, "owner", "x"); th.AssetID != plan.ID || th.VersionID != p1.ID {
		t.Fatalf("a thread on plan's own v1 = %+v", th)
	}

	for _, l := range []Link{
		{FromAsset: v1.AssetID, FromVersion: p1.ID, ToAsset: plan.ID, Type: "made_from"},
		{FromAsset: v1.AssetID, ToAsset: plan.ID, ToVersion: v1.ID, Type: "made_from"},
		{FromAsset: v1.AssetID, FromVersion: p1.ID, ToAsset: plan.ID, ToVersion: v1.ID, Type: "made_from"},
	} {
		if _, err := write(t, s, func(tx *Tx) (Link, error) { return tx.AddLink(l) }); !errors.Is(err, ErrInvalid) {
			t.Errorf("AddLink(%+v): %v, want ErrInvalid", l, err)
		}
	}
	if n := count(t, s, "links"); n != 0 {
		t.Fatalf("%d links kept, want 0", n)
	}
	l := must(t, s, func(tx *Tx) (Link, error) {
		return tx.AddLink(Link{FromAsset: v1.AssetID, FromVersion: v1.ID, ToAsset: plan.ID, ToVersion: p1.ID, Type: "made_from"})
	})
	if l.ID == 0 || l.FromVersion != v1.ID || l.ToVersion != p1.ID {
		t.Fatalf("a link between the assets' own versions = %+v", l)
	}
}

func TestAddPick(t *testing.T) {
	s, v1 := openWithVersion(t)
	v2 := mustVersion(t, s, Version{AssetID: v1.AssetID})
	mustExec(t, s, "INSERT INTO version_files (id, version_id, role, name, git_ref) VALUES (7, ?, 'variant:a', 'a.glb', 'HEAD'), (8, ?, 'variant:a', 'a.glb', 'HEAD')", v1.ID, v2.ID)

	p := must(t, s, func(tx *Tx) (Pick, error) {
		return tx.AddPick(Pick{VersionID: v1.ID, FileID: 7, PickerID: "owner", Body: "A, with B's hat"})
	})
	if p.ID == "" || p.Created == "" || p.FileID != 7 {
		t.Fatalf("AddPick = %+v", p)
	}
	var file int64
	var body string
	if err := s.Read().QueryRowContext(t.Context(), "SELECT file_id, body FROM picks WHERE id = ?", p.ID).Scan(&file, &body); err != nil || file != 7 || body != "A, with B's hat" {
		t.Fatalf("the stored pick: file %d, body %q, %v", file, body, err)
	}
	events, err := s.EventsAfter(t.Context(), 0, Scope{AssetID: v1.AssetID}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].Type != "pick.added" || events[0].ActorID != "owner" || events[0].VersionID != v1.ID {
		t.Fatalf("events = %+v", events)
	}

	if _, err := write(t, s, func(tx *Tx) (Pick, error) {
		return tx.AddPick(Pick{VersionID: v1.ID, FileID: 8, PickerID: "owner"})
	}); err == nil {
		t.Fatal("a pick of another version's file was kept")
	}
	if _, err := write(t, s, func(tx *Tx) (Pick, error) {
		return tx.AddPick(Pick{VersionID: "no-such-version", FileID: 7, PickerID: "owner"})
	}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a pick on an unknown version: %v, want ErrNotFound", err)
	}
}

// A verdict or a pick with a ClientID already recorded is the one recorded:
// no second row and no second event.
func TestRetriedVerdictsAndPicksAreOne(t *testing.T) {
	s, v1 := openWithVersion(t)
	mustExec(t, s, "INSERT INTO version_files (id, version_id, role, name, git_ref) VALUES (7, ?, 'variant:a', 'a.glb', 'HEAD')", v1.ID)
	add := func() (Verdict, Pick) {
		t.Helper()
		v := must(t, s, func(tx *Tx) (Verdict, error) {
			return tx.AddVerdict(Verdict{VersionID: v1.ID, ReviewerID: "owner", Value: "changes_requested", Body: "ochre", ClientID: "page-v"})
		})
		p := must(t, s, func(tx *Tx) (Pick, error) {
			return tx.AddPick(Pick{VersionID: v1.ID, FileID: 7, PickerID: "owner", Body: "this one", ClientID: "page-p"})
		})
		return v, p
	}
	v, p := add()
	tick()
	again, pickAgain := add()
	if again != v || pickAgain != p {
		t.Errorf("the retries gave %+v and %+v, want %+v and %+v", again, pickAgain, v, p)
	}
	if n, m := count(t, s, "reviews"), count(t, s, "picks"); n != 1 || m != 1 {
		t.Errorf("%d verdicts and %d picks, want one each", n, m)
	}
	events, err := s.EventsAfter(t.Context(), 0, Scope{AssetID: v1.AssetID}, 0)
	if err != nil || len(events) != 2 {
		t.Errorf("events = %+v, %v; want one verdict.added and one pick.added", events, err)
	}
}

func TestLinksBothDirectionsAndUnique(t *testing.T) {
	s := openTest(t)
	head := mustAsset(t, s, Asset{Slug: "char-06/head", Kind: "model", Name: "Head"})
	hero := mustAsset(t, s, Asset{Slug: "char-06", Kind: "model", Name: "Hero 06"})
	concept := mustAsset(t, s, Asset{Slug: "char-06/concept", Kind: "image", Name: "Concept"})
	v1 := mustVersion(t, s, Version{AssetID: head.ID})
	link := func(l Link) Link {
		t.Helper()
		return must(t, s, func(tx *Tx) (Link, error) { return tx.AddLink(l) })
	}

	partOf := link(Link{FromAsset: head.ID, ToAsset: hero.ID, Type: "part_of", Note: "the head", CreatedBy: "claude-code"})
	if partOf.ID == 0 || partOf.Created == "" {
		t.Fatalf("AddLink = %+v", partOf)
	}
	madeFrom := link(Link{FromAsset: head.ID, FromVersion: v1.ID, ToAsset: concept.ID, Type: "made_from"})
	related := link(Link{FromAsset: concept.ID, ToAsset: head.ID, Type: "related"})
	// The same link again is the same link; another type or version is another.
	if again := link(Link{FromAsset: head.ID, ToAsset: hero.ID, Type: "part_of", Note: "other"}); again != partOf {
		t.Fatalf("the same link again = %+v, want %+v", again, partOf)
	}
	other := link(Link{FromAsset: head.ID, ToAsset: concept.ID, Type: "made_from"})
	if other.ID == madeFrom.ID {
		t.Fatal("an asset link took the version link's place")
	}
	if n := count(t, s, "links"); n != 4 {
		t.Fatalf("%d links, want 4", n)
	}

	ids := func(asset Asset) []int64 {
		t.Helper()
		links, err := s.Links(t.Context(), asset.ID)
		if err != nil {
			t.Fatal(err)
		}
		var out []int64
		for _, l := range links {
			out = append(out, l.ID)
		}
		return out
	}
	if got, want := ids(head), []int64{partOf.ID, madeFrom.ID, related.ID, other.ID}; !slices.Equal(got, want) {
		t.Fatalf("head's links = %v, want %v (both directions)", got, want)
	}
	if got, want := ids(hero), []int64{partOf.ID}; !slices.Equal(got, want) {
		t.Fatalf("hero's links = %v, want %v", got, want)
	}
	links, err := s.Links(t.Context(), concept.ID)
	if err != nil {
		t.Fatal(err)
	}
	read := madeFrom
	read.FromSlug, read.ToSlug, read.FromNumber = "char-06/head", "char-06/concept", 1
	if len(links) != 3 || links[0] != read {
		t.Fatalf("concept's links = %+v, want %+v first, with its slugs and v1", links, read)
	}

	if _, err := write(t, s, func(tx *Tx) (Link, error) {
		return tx.AddLink(Link{FromAsset: head.ID, ToAsset: hero.ID, Type: "likes"})
	}); err == nil {
		t.Fatal("a link of an unknown type was kept")
	}
	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.DeleteLink(related.ID) }); err != nil {
		t.Fatal(err)
	}
	if got, want := ids(head), []int64{partOf.ID, madeFrom.ID, other.ID}; !slices.Equal(got, want) {
		t.Fatalf("head's links after the delete = %v, want %v", got, want)
	}
	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.DeleteLink(related.ID) }); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleting a deleted link: %v, want ErrNotFound", err)
	}
}

func TestDraftsPerPrincipalAndAsset(t *testing.T) {
	s, v := openWithVersion(t)
	plan := mustAsset(t, s, Asset{Slug: "plan", Kind: "text", Name: "Plan"})
	put := func(principal string, d Draft) {
		t.Helper()
		if err := s.Write(t.Context(), func(tx *Tx) error { return tx.PutDraft(principal, d) }); err != nil {
			t.Fatal(err)
		}
	}
	keys := func(principal, asset string) []string {
		t.Helper()
		drafts, err := s.Drafts(t.Context(), principal, asset)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, d := range drafts {
			out = append(out, d.Key+"="+d.Body)
		}
		return out
	}

	put("owner", Draft{Key: "new:render:front", AssetID: v.AssetID, VersionID: v.ID, Anchor: []byte(`{"kind":"image","x":0.5,"y":0.5}`), Body: "the cap"})
	put("owner", Draft{Key: "general:char-06", AssetID: v.AssetID, Body: "overall"})
	put("owner", Draft{Key: "general:plan", AssetID: plan.ID, Body: "plan note"})
	put("codex", Draft{Key: "general:char-06", AssetID: v.AssetID, Body: "codex's own"})

	if got := keys("owner", v.AssetID); !slices.Equal(got, []string{"general:char-06=overall", "new:render:front=the cap"}) {
		t.Fatalf("the owner's drafts on char-06 = %v", got)
	}
	if got := keys("codex", v.AssetID); !slices.Equal(got, []string{"general:char-06=codex's own"}) {
		t.Fatalf("codex's drafts on char-06 = %v", got)
	}
	if got := keys("owner", ""); len(got) != 3 {
		t.Fatalf("all the owner's drafts = %v, want 3", got)
	}

	put("owner", Draft{Key: "general:char-06", AssetID: v.AssetID, Body: "overall, longer"})
	drafts, err := s.Drafts(t.Context(), "owner", v.AssetID)
	if err != nil {
		t.Fatal(err)
	}
	if len(drafts) != 2 || drafts[0].Body != "overall, longer" || drafts[0].Updated == "" || drafts[0].Anchor != nil {
		t.Fatalf("after saving again = %+v", drafts)
	}
	if d := drafts[1]; d.VersionID != v.ID || string(d.Anchor) != `{"kind":"image","x":0.5,"y":0.5}` {
		t.Fatalf("the anchored draft = %+v", d)
	}

	// the delete of one saved at another time, as a device that has not seen
	// the newest names it, leaves the draft
	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.DeleteDraft("owner", "general:char-06", "2026-01-01T00:00:00.000Z") }); err != nil {
		t.Fatal(err)
	}
	if got := keys("owner", v.AssetID); len(got) != 2 {
		t.Fatalf("after the delete of an older draft = %v", got)
	}
	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.DeleteDraft("owner", "general:char-06", drafts[0].Updated) }); err != nil {
		t.Fatal(err)
	}
	if got := keys("owner", v.AssetID); !slices.Equal(got, []string{"new:render:front=the cap"}) {
		t.Fatalf("after the delete = %v", got)
	}
	if got := keys("codex", v.AssetID); len(got) != 1 {
		t.Fatalf("deleting the owner's draft touched codex's: %v", got)
	}
	// A draft sent twice is deleted twice: the second does nothing.
	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.DeleteDraft("owner", "general:char-06", "") }); err != nil {
		t.Fatalf("deleting a deleted draft: %v", err)
	}
	for _, bad := range []Draft{{Key: "", Body: "x"}, {Key: "new:x", Anchor: []byte(`{"kind":`), Body: "x"}} {
		if err := s.Write(t.Context(), func(tx *Tx) error { return tx.PutDraft("owner", bad) }); err == nil {
			t.Errorf("PutDraft(%+v) was kept", bad)
		}
	}
	if n := count(t, s, "events"); n != 0 {
		t.Fatalf("drafts emitted %d events; they are the owner's own", n)
	}
}

// A declined version is the owner's "no, and don't iterate on it": its
// status is declined, it awaits neither an agent nor the owner, its event
// is news until a session sees it, and a later verdict replaces it.
func TestDeclinedVerdict(t *testing.T) {
	s, v1 := openWithVersion(t)
	declined := must(t, s, func(tx *Tx) (Verdict, error) {
		return tx.AddVerdict(Verdict{VersionID: v1.ID, ReviewerID: "owner", Value: "declined", Body: "Wrong direction"})
	})
	if declined.Value != "declined" || declined.Body != "Wrong direction" {
		t.Fatalf("AddVerdict(declined) = %+v", declined)
	}
	if got := VersionStatus(&declined, true); got != "declined" {
		t.Errorf("VersionStatus(declined) = %s, want declined", got)
	}
	if got := versionsAwaiting(t, s, v1.AssetID); got != nil {
		t.Errorf("versions awaiting an agent after a decline = %v, want none", got)
	}
	if r := assetRow(t, s, "char-06"); r.Status != "declined" || r.Awaiting != 0 || r.AwaitingOwner != 0 {
		t.Errorf("the asset list after a decline = %+v, want declined, awaiting no one", r)
	}
	if rows, err := s.ListAssets(t.Context(), AssetFilter{Waiting: true}); err != nil || len(rows) != 0 {
		t.Errorf("Waiting after a decline = %+v, %v; want none", rows, err)
	}
	last, err := s.LastEventID(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if answered, err := s.Answered(t.Context(), last); err != nil || answered {
		t.Errorf("the decline's event answered = %v, %v; want news", answered, err)
	}

	tick()
	approved := verdict(t, s, v1, "approved", "")
	if latest, err := s.LatestVerdict(t.Context(), v1.ID); err != nil || latest == nil || *latest != approved {
		t.Errorf("LatestVerdict after approving the declined version = %+v, %v; want the approval", latest, err)
	}
	tick()
	verdict(t, s, v1, "declined", "")
	tick()
	verdict(t, s, v1, "changes_requested", "")
	if r := assetRow(t, s, "char-06"); r.Status != "changes_requested" || r.Awaiting != 1 {
		t.Errorf("the asset list after a request for changes replaced a decline = %+v", r)
	}
}

// 00052 keeps every verdict, with its client id, and lets a version be
// declined.
func TestMigration00052KeepsVerdicts(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	s, err := open(home, migrationsBefore(t, "00052"))
	if err != nil {
		t.Fatal(err)
	}
	a := oldAsset(t, s, Asset{Slug: "char-06", Kind: "image", Name: "Hero 06"})
	v := oldVersion(t, s, Version{AssetID: a.ID})
	mustExec(t, s, `INSERT INTO reviews (id, version_id, reviewer_id, verdict, body, client_id, created)
		VALUES ('r1', ?, 'owner', 'changes_requested', 'ochre', 'page-1', '2026-12-10T10:00:00.000Z'),
			('r2', ?, 'owner', 'approved', '', NULL, '2026-12-10T11:00:00.000Z')`, v.ID, v.ID)
	if _, err := write(t, s, func(tx *Tx) (Verdict, error) {
		return tx.AddVerdict(Verdict{VersionID: v.ID, ReviewerID: "owner", Value: "declined"})
	}); err == nil {
		t.Fatal("a decline was kept before 00052")
	}
	s.Close()

	s, err = Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := s.Verdicts(t.Context(), a.ID)
	if err != nil || len(got) != 2 || got[0].ID != "r1" || got[0].Value != "changes_requested" || got[0].Body != "ochre" || got[1].ID != "r2" {
		t.Fatalf("the verdicts after 00052 = %+v, %v", got, err)
	}
	found := must(t, s, func(tx *Tx) (string, error) { return tx.VerdictByClientID("page-1") })
	if found != "r1" {
		t.Errorf("the verdict of client id page-1 after 00052 = %q, want r1", found)
	}
	declined := must(t, s, func(tx *Tx) (Verdict, error) {
		return tx.AddVerdict(Verdict{VersionID: v.ID, ReviewerID: "owner", Value: "declined", Body: "no"})
	})
	if latest, err := s.LatestVerdict(t.Context(), v.ID); err != nil || latest == nil || latest.ID != declined.ID {
		t.Errorf("the latest verdict after a decline = %+v, %v", latest, err)
	}
	err = s.Write(t.Context(), func(tx *Tx) error {
		return tx.exec("INSERT INTO reviews (id, version_id, reviewer_id, verdict, created) VALUES ('r9', ?, 'owner', 'maybe', ?)", v.ID, Now())
	})
	if err == nil {
		t.Error("the reviews table took a verdict of maybe after 00052")
	}

	// Down drops the declines and keeps the rest
	p, err := goose.NewProvider(goose.DialectSQLite3, s.write, migrations, goose.WithDisableGlobalRegistry(true))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.DownTo(t.Context(), 51); err != nil {
		t.Fatal(err)
	}
	var kept, indexes int
	if err := s.write.QueryRowContext(t.Context(), "SELECT count(*) FROM reviews WHERE verdict != 'declined'").Scan(&kept); err != nil {
		t.Fatal(err)
	}
	if err := s.write.QueryRowContext(t.Context(), "SELECT count(*) FROM sqlite_schema WHERE name IN ('reviews_by_version', 'reviews_client_id')").Scan(&indexes); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Verdicts(t.Context(), a.ID); len(got) != 2 || kept != 2 || indexes != 2 {
		t.Errorf("after Down: %d verdicts (%d not declined), %d indexes; want the 2 older ones and both indexes", len(got), kept, indexes)
	}
}
