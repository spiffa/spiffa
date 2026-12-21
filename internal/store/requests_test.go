package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"testing"
)

// archiveRequest is claude-code's request, in session s1, to archive a.
func archiveRequest(a Asset) Request {
	return Request{Kind: "archive", Target: "archive:" + a.ID, AssetID: a.ID, RequestedBy: "claude-code", Session: "s1"}
}

// fileRequest files r, or fails the test, and returns it as filed, with the
// id of the pending request it replaced.
func fileRequest(t *testing.T, s *Store, r Request) (filed Request, replaced string) {
	t.Helper()
	err := s.Write(t.Context(), func(tx *Tx) error {
		var err error
		filed, err = tx.FileRequest(r)
		return err
	})
	if err != nil {
		t.Fatalf("filing %s: %v", r.Target, err)
	}
	return filed, filed.Replaces
}

// decideRequest decides request id as the owner, or fails the test.
func decideRequest(t *testing.T, s *Store, id, status string) Request {
	t.Helper()
	return must(t, s, func(tx *Tx) (Request, error) { return tx.DecideRequest(id, status, OwnerID) })
}

func requestIDs(t *testing.T, s *Store, status string) []string {
	t.Helper()
	list, err := s.Requests(t.Context(), status)
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, r := range list {
		out = append(out, r.ID)
	}
	return out
}

// A request replaces the pending one of its target, which goes, and keeps
// its id and what its filer says changed; filing starts the requester's
// session's cursor, and its event has no asset, so it makes none active.
func TestFileRequestReplacesThePendingOneOfItsTarget(t *testing.T) {
	s := openTest(t)
	ctx := t.Context()
	a := mustAsset(t, s, Asset{Slug: "char-06", Kind: "image", Name: "Hero 06"})
	changed := archiveRequest(a)
	changed.Changed = []string{"module"}
	first, replaced := fileRequest(t, s, changed)
	if replaced != "" || first.Changed != nil || first.ID == "" || first.Kind != "archive" || first.Status != "pending" ||
		first.AssetSlug != "char-06" || first.RequestedBy != "claude-code" || first.Session != "s1" || string(first.Input) != "{}" ||
		first.Created == "" {
		t.Fatalf("the first filing = %+v, replaced %q, want what changed only with a request replaced", first, replaced)
	}
	if pending := must(t, s, func(tx *Tx) (Request, error) { return tx.PendingRequest(first.Target) }); pending.ID != first.ID {
		t.Errorf("the pending request of %s = %+v, want %s", first.Target, pending, first.ID)
	}
	second, replaced := fileRequest(t, s, changed)
	if replaced != first.ID || second.ID == first.ID || !slices.Equal(second.Changed, []string{"module"}) {
		t.Errorf("the second filing = %+v, replaced %q, want %s, with module changed", second, replaced, first.ID)
	}
	if got, err := s.Request(ctx, second.ID); err != nil || got.Replaces != first.ID || !slices.Equal(got.Changed, []string{"module"}) {
		t.Errorf("the second request as read = %+v, %v", got, err)
	}
	if got := requestIDs(t, s, "pending"); !slices.Equal(got, []string{second.ID}) {
		t.Errorf("pending %v, want only %s", got, second.ID)
	}
	if _, err := s.Request(ctx, first.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("the replaced request: %v, want ErrNotFound", err)
	}

	events, err := s.EventsAfter(ctx, 0, Scope{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	filed := slices.DeleteFunc(events, func(e Event) bool { return e.Type != "request.filed" })
	if len(filed) != 2 || !jsonSame(t, filed[0].Payload, `{"request":"`+first.ID+`","kind":"archive"}`) {
		t.Fatalf("request.filed events: %+v", filed)
	}
	for _, e := range filed {
		if e.ActorID != "claude-code" || e.AssetID != "" {
			t.Errorf("a request.filed by %q on asset %q, want claude-code on none", e.ActorID, e.AssetID)
		}
	}
	if cursor, err := s.Cursor(ctx, "claude-code", "s1"); err != nil || cursor != filed[0].ID {
		t.Errorf("the session's cursor: %d, %v, want the first filing's event %d", cursor, err, filed[0].ID)
	}

	// a decided request of the target is never replaced, nor pending
	decideRequest(t, s, second.ID, "denied")
	if err := s.Write(ctx, func(tx *Tx) error {
		_, err := tx.PendingRequest(second.Target)
		return err
	}); !errors.Is(err, ErrNotFound) {
		t.Errorf("the pending request of %s once decided: %v, want ErrNotFound", second.Target, err)
	}
	if _, replaced := fileRequest(t, s, archiveRequest(a)); replaced != "" {
		t.Errorf("a filing after the decision replaced %s", replaced)
	}
	if got, err := s.Request(ctx, second.ID); err != nil || got.Status != "denied" {
		t.Errorf("the decided request: %+v, %v", got, err)
	}

	for name, r := range map[string]Request{
		"a kind Spiffa does not know": {Kind: "x", Target: "x:1", RequestedBy: "claude-code"},
		"no target":                   {Kind: "archive", RequestedBy: "claude-code"},
		"input that is not JSON":      {Kind: "look", Target: "look:mine", Input: json.RawMessage("{"), RequestedBy: "claude-code"},
	} {
		err := s.Write(t.Context(), func(tx *Tx) error {
			_, err := tx.FileRequest(r)
			return err
		})
		if !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v, want ErrInvalid", name, err)
		}
	}
}

// A request is decided once; deciding it lets go of a look's stored module
// and tells the requester's session (request.decided).
func TestDecideRequestOnce(t *testing.T) {
	s := openTest(t)
	ctx := t.Context()
	module := testBlob("export function render() {}", "text/javascript")
	addBlob(t, s, module)
	r, _ := fileRequest(t, s, Request{Kind: "look", Target: "look:mine", Input: json.RawMessage(`{"add":{"id":"mine"}}`),
		Manifest: module.Hash, Reason: "a new look", RequestedBy: "claude-code", Session: "s1"})
	if r.Manifest != module.Hash || string(r.Input) != `{"add":{"id":"mine"}}` || r.Reason != "a new look" {
		t.Fatalf("filed %+v", r)
	}

	got := decideRequest(t, s, r.ID, "allowed")
	if got.Status != "allowed" || got.DecidedBy != "owner" || got.DeciderName != "You" || got.Decided == "" || got.Manifest != "" {
		t.Errorf("decided %+v", got)
	}
	if _, err := write(t, s, func(tx *Tx) (Request, error) { return tx.DecideRequest(r.ID, "denied", OwnerID) }); !errors.Is(err, ErrConflict) ||
		err.Error() != "request "+r.ID[:8]+" is allowed already" {
		t.Errorf("a second decision: %v", err)
	}
	if _, err := write(t, s, func(tx *Tx) (Request, error) { return tx.DecideRequest("nope", "denied", OwnerID) }); !errors.Is(err, ErrNotFound) {
		t.Errorf("deciding an unknown request: %v", err)
	}
	if _, err := write(t, s, func(tx *Tx) (Request, error) { return tx.DecideRequest(r.ID, "maybe", OwnerID) }); !errors.Is(err, ErrInvalid) {
		t.Errorf("a decision of maybe: %v", err)
	}
	newest, err := s.NewestEvent(ctx, Scope{})
	if err != nil || len(newest) != 1 {
		t.Fatal(newest, err)
	}
	if e := newest[0]; e.Type != "request.decided" || e.ActorID != "owner" ||
		!jsonSame(t, e.Payload, `{"request":"`+r.ID+`","kind":"look","status":"allowed","principal":"claude-code","session":"s1"}`) {
		t.Errorf("the newest event: %+v %s", e, e.Payload)
	}
}

// Pending requests come newest first, decided ones by their decision,
// newest first, and all of them pending first.
func TestRequestsListsNewestFirst(t *testing.T) {
	s := openTest(t)
	a := mustAsset(t, s, Asset{Slug: "char-06", Kind: "image", Name: "Hero 06"})
	v := mustVersion(t, s, Version{AssetID: a.ID, AuthorID: "claude-code"})
	b := mustAsset(t, s, Asset{Slug: "char-07", Kind: "image", Name: "Hero 07"})
	archive, _ := fileRequest(t, s, archiveRequest(a))
	tick()
	purge, _ := fileRequest(t, s, Request{Kind: "purge", Target: "purge:" + v.ID, AssetID: a.ID, VersionID: v.ID, RequestedBy: "claude-code", Session: "s1"})
	tick()
	other, _ := fileRequest(t, s, archiveRequest(b))
	tick()
	look, _ := fileRequest(t, s, Request{Kind: "look", Target: "look:mine", RequestedBy: "codex", Session: "s2"})
	tick()
	decideRequest(t, s, purge.ID, "allowed")
	tick()
	decideRequest(t, s, archive.ID, "denied")

	for status, want := range map[string][]string{
		"pending": {look.ID, other.ID},
		"decided": {archive.ID, purge.ID},
		"all":     {look.ID, other.ID, archive.ID, purge.ID},
	} {
		if got := requestIDs(t, s, status); !slices.Equal(got, want) {
			t.Errorf("Requests(%s) = %v, want %v", status, got, want)
		}
	}
	got, err := s.Request(t.Context(), purge.ID)
	if err != nil || got.AssetSlug != "char-06" || got.VersionNumber != 1 || got.RequesterName != "Claude Code" || got.DeciderName != "You" {
		t.Errorf("the purge request = %+v, %v", got, err)
	}
	if got, err := s.Request(t.Context(), look.ID); err != nil || got.AssetSlug != "" || got.RequesterName != "Codex" || got.DeciderName != "" {
		t.Errorf("the look request = %+v, %v", got, err)
	}
	if _, err := s.Requests(t.Context(), "x"); !errors.Is(err, ErrInvalid) || err.Error() != "status: give pending, decided or all" {
		t.Errorf("Requests(x): %v", err)
	}
}

// The owner has touched an asset with a thread or comment of the owner's,
// any verdict or pick, a version the owner made, a draft the owner keeps
// on it, anything else the owner did on it, such as Bring back or a
// resolve, or a look chosen for it; an agent's threads, comments and
// archive are no touch.
func TestOwnerTouched(t *testing.T) {
	s := openTest(t)
	png := testBlob("png", "image/png")
	addBlob(t, s, png)
	for i, c := range []struct {
		name  string
		touch func(tx *Tx, a Asset, v Version, f File) error
		want  bool
	}{
		{"nothing", func(*Tx, Asset, Version, File) error { return nil }, false},
		{"an owner thread", func(tx *Tx, a Asset, v Version, _ File) error {
			_, err := tx.NewThread(NewThread{AssetID: a.ID, VersionID: v.ID, AuthorID: OwnerID, Body: "Too yellow"})
			return err
		}, true},
		{"an owner comment on the agent's thread", func(tx *Tx, a Asset, v Version, _ File) error {
			th, err := tx.NewThread(NewThread{AssetID: a.ID, VersionID: v.ID, AuthorID: "claude-code", Body: "Is the cap right?"})
			if err == nil {
				_, err = tx.Reply(NewReply{ThreadID: th.ID, AuthorID: OwnerID, Body: "No"})
			}
			return err
		}, true},
		{"a verdict", func(tx *Tx, _ Asset, v Version, _ File) error {
			_, err := tx.AddVerdict(Verdict{VersionID: v.ID, ReviewerID: OwnerID, Value: "approved"})
			return err
		}, true},
		{"a pick", func(tx *Tx, _ Asset, v Version, f File) error {
			_, err := tx.AddPick(Pick{VersionID: v.ID, FileID: f.ID, PickerID: OwnerID})
			return err
		}, true},
		{"a version by the owner", func(tx *Tx, a Asset, _ Version, _ File) error {
			_, err := tx.AddVersion(Version{AssetID: a.ID, AuthorID: OwnerID})
			return err
		}, true},
		{"an owner draft", func(tx *Tx, a Asset, _ Version, _ File) error {
			return tx.PutDraft(OwnerID, Draft{Key: "general:" + a.Slug, AssetID: a.ID, Body: "Maybe"})
		}, true},
		{"brought back by the owner", func(tx *Tx, a Asset, _ Version, _ File) error {
			if err := tx.ArchiveAsset(a.ID, "claude-code"); err != nil {
				return err
			}
			return tx.UnarchiveAsset(a.ID, OwnerID)
		}, true},
		{"the agent's thread resolved by the owner", func(tx *Tx, a Asset, v Version, _ File) error {
			th, err := tx.NewThread(NewThread{AssetID: a.ID, VersionID: v.ID, AuthorID: "claude-code", Body: "Is the cap right?"})
			if err == nil {
				_, err = tx.SetResolved(th.ID, OwnerID, true, 0)
			}
			return err
		}, true},
		{"a look chosen for it", func(tx *Tx, a Asset, _ Version, _ File) error {
			three := "three"
			return tx.SetAssetProfile(a.ID, &three)
		}, true},
		{"archived by the agent", func(tx *Tx, a Asset, _ Version, _ File) error {
			return tx.ArchiveAsset(a.ID, "claude-code")
		}, false},
		{"an agent's thread and comment", func(tx *Tx, a Asset, v Version, _ File) error {
			th, err := tx.NewThread(NewThread{AssetID: a.ID, VersionID: v.ID, AuthorID: "claude-code", Body: "Is the cap right?"})
			if err == nil {
				_, err = tx.Reply(NewReply{ThreadID: th.ID, AuthorID: "codex", Body: "Yes"})
			}
			return err
		}, false},
	} {
		a := mustAsset(t, s, Asset{Slug: fmt.Sprintf("case-%d", i), Kind: "image", Name: c.name, CreatedBy: "claude-code"})
		v := mustVersion(t, s, Version{AssetID: a.ID, AuthorID: "claude-code"})
		f := must(t, s, func(tx *Tx) (File, error) {
			return tx.AddFile(File{VersionID: v.ID, Role: "image", Name: "image.png", Hash: png.Hash})
		})
		touched := must(t, s, func(tx *Tx) (bool, error) {
			if err := c.touch(tx, a, v, f); err != nil {
				return false, err
			}
			return tx.OwnerTouched(a.ID)
		})
		if touched != c.want {
			t.Errorf("%s: OwnerTouched = %t, want %t", c.name, touched, c.want)
		}
	}
}

// The import wrote the owner's notes quietly,
// without an event, and still each is the owner's touch: an imported
// thread, verdict or pick. What the import writes by no one is not: its
// versions, withdrawn or not, their missing files and its import.batch.
// Withdrawn versions and missing files change nothing either way: an
// agent's are no touch, and a withdrawn version the owner made, or the
// owner's verdict on one, is.
func TestOwnerTouchedByImport(t *testing.T) {
	s := openTest(t)
	png := testBlob("png", "image/png")
	addBlob(t, s, png)
	imported := json.RawMessage(`{"tool":"` + ImportTool + `"}`)
	for i, c := range []struct {
		name  string
		touch func(tx *Tx, a Asset, v Version, f File) error
		want  bool
	}{
		{"an imported thread", func(tx *Tx, a Asset, v Version, _ File) error {
			_, err := tx.ImportThread(ImportedThread{AssetID: a.ID, VersionID: v.ID, Body: "Too yellow", Created: importedAt})
			return err
		}, true},
		{"an imported verdict", func(tx *Tx, _ Asset, v Version, _ File) error {
			tx.Quiet(true)
			_, err := tx.AddVerdict(Verdict{VersionID: v.ID, ReviewerID: OwnerID, Value: "approved", Created: importedAt})
			tx.Quiet(false)
			return err
		}, true},
		{"an imported pick", func(tx *Tx, _ Asset, v Version, f File) error {
			tx.Quiet(true)
			_, err := tx.AddPick(Pick{VersionID: v.ID, FileID: f.ID, PickerID: OwnerID, Created: importedAt})
			tx.Quiet(false)
			return err
		}, true},
		{"an imported verdict on a withdrawn version", func(tx *Tx, a Asset, _ Version, _ File) error {
			w, err := tx.AddVersion(Version{AssetID: a.ID, Source: imported, Withdrawn: importedAt, Created: importedAt})
			if err != nil {
				return err
			}
			tx.Quiet(true)
			_, err = tx.AddVerdict(Verdict{VersionID: w.ID, ReviewerID: OwnerID, Value: "approved", Created: importedAt})
			tx.Quiet(false)
			return err
		}, true},
		{"imported versions by no one, withdrawn and with a missing file, and the import's batch", func(tx *Tx, a Asset, _ Version, _ File) error {
			tx.Quiet(true)
			if _, err := tx.AddVersion(Version{AssetID: a.ID, Source: imported, Withdrawn: importedAt, Created: importedAt}); err != nil {
				return err
			}
			gone, err := tx.AddVersion(Version{AssetID: a.ID, Source: imported, Created: importedAt})
			if err != nil {
				return err
			}
			if _, err := tx.AddMissingFile(File{VersionID: gone.ID, Role: "model", Name: "near.glb"}, "not found when it was imported"); err != nil {
				return err
			}
			tx.Quiet(false)
			_, err = tx.Emit(Event{Type: "import.batch", AssetID: a.ID, Payload: json.RawMessage(`{"versions":2}`)})
			return err
		}, false},
		{"an agent's withdrawn version with a missing file", func(tx *Tx, a Asset, _ Version, _ File) error {
			w, err := tx.AddVersion(Version{AssetID: a.ID, AuthorID: "claude-code", Withdrawn: Now()})
			if err == nil {
				_, err = tx.AddMissingFile(File{VersionID: w.ID, Role: "model", Name: "near.glb"}, "not found when it was imported")
			}
			return err
		}, false},
		{"a withdrawn version the owner made", func(tx *Tx, a Asset, _ Version, _ File) error {
			tx.Quiet(true)
			_, err := tx.AddVersion(Version{AssetID: a.ID, AuthorID: OwnerID, Withdrawn: Now()})
			tx.Quiet(false)
			return err
		}, true},
	} {
		a := mustAsset(t, s, Asset{Slug: fmt.Sprintf("imported-%d", i), Kind: "image", Name: c.name, CreatedBy: "claude-code"})
		v := mustVersion(t, s, Version{AssetID: a.ID, AuthorID: "claude-code"})
		f := must(t, s, func(tx *Tx) (File, error) {
			return tx.AddFile(File{VersionID: v.ID, Role: "image", Name: "image.png", Hash: png.Hash})
		})
		touched := must(t, s, func(tx *Tx) (bool, error) {
			if err := c.touch(tx, a, v, f); err != nil {
				return false, err
			}
			return tx.OwnerTouched(a.ID)
		})
		if touched != c.want {
			t.Errorf("%s: OwnerTouched = %t, want %t", c.name, touched, c.want)
		}
	}
}

func TestAssetsRecordWhoMadeThem(t *testing.T) {
	s := openTest(t)
	mustAsset(t, s, Asset{Slug: "char-06", Kind: "model", Name: "Hero 06", CreatedBy: "codex"})
	if got, err := s.AssetBySlug(t.Context(), "", "char-06"); err != nil || got.CreatedBy != "codex" {
		t.Errorf("AssetBySlug = %+v, %v, want made by codex", got, err)
	}
	if rows, err := s.ListAssets(t.Context(), AssetFilter{}); err != nil || len(rows) != 1 || rows[0].CreatedBy != "codex" {
		t.Errorf("ListAssets = %+v, %v, want char-06 made by codex", rows, err)
	}
}

// Migration 00015 records who made an asset as the author of its first
// version.
func TestMigration15FillsWhoMadeAnAsset(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	s, err := open(home, migrationsBefore(t, "00015"))
	if err != nil {
		t.Fatal(err)
	}
	a := oldAsset(t, s, Asset{Slug: "char-06", Kind: "model", Name: "Hero 06"})
	oldVersion(t, s, Version{AssetID: a.ID, AuthorID: "codex"})
	oldVersion(t, s, Version{AssetID: a.ID, AuthorID: "claude-code"})
	oldAsset(t, s, Asset{Slug: "char-07", Kind: "model", Name: "Hero 07"})
	s.Close()

	s, err = Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for slug, want := range map[string]string{"char-06": "codex", "char-07": ""} {
		if got, err := s.AssetBySlug(t.Context(), "", slug); err != nil || got.CreatedBy != want {
			t.Errorf("%s after 00015: made by %q, %v, want %q", slug, got.CreatedBy, err, want)
		}
	}
}

// The archived assets are listed apart, the one archived last first.
func TestListAssetsArchived(t *testing.T) {
	s := openTest(t)
	for _, slug := range []string{"char-06", "char-07", "char-08"} {
		a := mustAsset(t, s, Asset{Slug: slug, Kind: "image", Name: slug})
		if slug != "char-08" {
			tick()
			must(t, s, func(tx *Tx) (struct{}, error) { return struct{}{}, tx.ArchiveAsset(a.ID, OwnerID) })
		}
	}
	for _, c := range []struct {
		f    AssetFilter
		want []string
	}{
		{AssetFilter{Archived: true}, []string{"char-07", "char-06"}},
		{AssetFilter{}, []string{"char-08"}},
		{AssetFilter{Archived: true, Slug: "char-08"}, []string{"char-08"}},
		{AssetFilter{Slug: "char-06"}, []string{"char-06"}},
	} {
		rows, err := s.ListAssets(t.Context(), c.f)
		if err != nil {
			t.Fatal(err)
		}
		if got := slugs(rows); !slices.Equal(got, c.want) {
			t.Errorf("ListAssets(%+v) = %v, want %v", c.f, got, c.want)
		}
		for _, r := range rows {
			if (r.Archived != "") != (r.Slug != "char-08") {
				t.Errorf("%s archived at %q", r.Slug, r.Archived)
			}
		}
	}
}

// A scope with a requester also keeps the decisions on that principal's
// session's requests, whatever their asset or project; the owner's other
// feedback stays in the scope's project, and the feedback alone keeps no
// decision.
func TestEventsAfterKeepsASessionsDecisions(t *testing.T) {
	s := openTest(t)
	ctx := t.Context()
	p := mustAsset(t, s, Asset{Slug: "char-06", Kind: "image", Name: "Hero 06", Project: "/game/.git"})
	q := mustAsset(t, s, Asset{Slug: "plan", Kind: "text", Name: "Plan", Project: "/tools/.git"})
	archive := func(a Asset, principal, session string) Request {
		return Request{Kind: "archive", Target: "archive:" + a.ID, AssetID: a.ID, RequestedBy: principal, Session: session}
	}
	for _, r := range []Request{archive(p, "claude-code", "s1"), archive(p, "claude-code", "s2"), archive(q, "claude-code", "s1"),
		archive(p, "codex", "s1")} {
		filed, _ := fileRequest(t, s, r)
		decideRequest(t, s, filed.ID, "allowed")
	}
	must(t, s, func(tx *Tx) (int64, error) {
		return tx.Emit(Event{Type: "thread.created", ActorID: OwnerID, AssetID: q.ID})
	})

	all, err := s.EventsAfter(ctx, 0, Scope{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	var decided []int64
	for _, e := range all {
		if e.Type == "request.decided" {
			decided = append(decided, e.ID)
		}
	}
	if len(decided) != 4 {
		t.Fatalf("request.decided events %v, want 4", decided)
	}
	scope := Scope{Project: "/game/.git", Feedback: true, Requests: Requester{"claude-code", "s1"}}
	want := []int64{decided[0], decided[2]}
	got, err := s.EventsAfter(ctx, 0, scope, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(eventIDs(got), want) {
		t.Errorf("EventsAfter(%+v) = %v, want claude-code s1's decisions %v", scope, eventIDs(got), want)
	}
	for _, e := range all {
		if scope.Matches(e) != slices.Contains(want, e.ID) {
			t.Errorf("Matches(%d %s %s) = %t, EventsAfter disagrees", e.ID, e.Type, e.Payload, scope.Matches(e))
		}
	}
	feedback, err := s.EventsAfter(ctx, 0, Scope{Feedback: true}, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range feedback {
		if e.Type == "request.decided" {
			t.Errorf("the feedback alone keeps decision %d", e.ID)
		}
	}
}

// An import request is filed as any other, and the job allowing it started
// is kept with it once, after it is allowed: never on a pending or denied
// request, and never a second time.
func TestImportRequestKeepsItsJob(t *testing.T) {
	s := openTest(t)
	ctx := t.Context()
	asked := Request{Kind: "import", Target: "import", Input: json.RawMessage(`{"dryRunJob":"j0"}`), RequestedBy: "claude-code", Session: "s1"}
	r, _ := fileRequest(t, s, asked)
	if r.Kind != "import" || r.Job != "" {
		t.Fatalf("filed %+v", r)
	}
	setJob := func(id, job string) error {
		return s.Write(ctx, func(tx *Tx) error { return tx.SetRequestJob(id, job) })
	}
	if err := setJob(r.ID, "j1"); !errors.Is(err, ErrConflict) {
		t.Errorf("a job on a pending request: %v, want ErrConflict", err)
	}
	decideRequest(t, s, r.ID, "allowed")
	if err := setJob(r.ID, "j1"); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Request(ctx, r.ID); err != nil || got.Job != "j1" || got.Status != "allowed" {
		t.Errorf("the allowed request as read = %+v, %v, want its job j1", got, err)
	}
	if err := setJob(r.ID, "j2"); !errors.Is(err, ErrConflict) {
		t.Errorf("a second job: %v, want ErrConflict", err)
	}
	denied, _ := fileRequest(t, s, asked)
	decideRequest(t, s, denied.ID, "denied")
	if err := setJob(denied.ID, "j3"); !errors.Is(err, ErrConflict) {
		t.Errorf("a job on a denied request: %v, want ErrConflict", err)
	}
	if err := setJob("none", "j4"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a job on no request: %v, want ErrNotFound", err)
	}
}

// 00028 keeps every request as it was, with no job, and lets import
// requests be filed.
func TestMigration00028KeepsRequests(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	s, err := open(home, migrationsBefore(t, "00028"))
	if err != nil {
		t.Fatal(err)
	}
	a := oldAsset(t, s, Asset{Slug: "char-06", Kind: "image", Name: "Hero 06"})
	// a request as the code before 00028 wrote it
	mustExec(t, s, `INSERT INTO requests (id, kind, target, asset_id, reason, status, requested_by, session, created, decided_by, decided, replaces, changed)
		VALUES ('r1', 'archive', ?, ?, 'old round', 'allowed', 'claude-code', 's1', '2026-12-10T10:00:00.000Z', 'owner', '2026-12-10T11:00:00.000Z', 'r0', '[]')`,
		"archive:"+a.ID, a.ID)
	s.Close()

	s, err = Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := s.Request(t.Context(), "r1")
	if err != nil || got.Kind != "archive" || got.AssetSlug != "char-06" || got.Reason != "old round" || got.Status != "allowed" ||
		got.DecidedBy != "owner" || got.Replaces != "r0" || got.Changed == nil || got.Job != "" {
		t.Errorf("the request after 00028 = %+v, %v", got, err)
	}
	if r, _ := fileRequest(t, s, Request{Kind: "import", Target: "import", RequestedBy: "claude-code"}); r.Kind != "import" {
		t.Errorf("an import request after 00028 = %+v", r)
	}
}

// Withdrawing deletes the pending request of a target, with a
// request.withdrawn event; deciding it after is an ErrNotFound; with none
// pending it does nothing, and a decided request stays.
func TestWithdrawRequestDeletesThePending(t *testing.T) {
	s := openTest(t)
	ctx := t.Context()
	a := mustAsset(t, s, Asset{Slug: "char-06", Kind: "image", Name: "Hero 06"})
	r, _ := fileRequest(t, s, archiveRequest(a))
	withdraw := func() string {
		t.Helper()
		var id string
		if err := s.Write(ctx, func(tx *Tx) error {
			var err error
			id, err = tx.WithdrawRequest(r.Target, SpiffaID)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	if got := withdraw(); got != r.ID {
		t.Fatalf("withdrew %q, want %s", got, r.ID)
	}
	if _, err := s.Request(ctx, r.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("the withdrawn request: %v, want ErrNotFound", err)
	}
	if _, err := write(t, s, func(tx *Tx) (Request, error) { return tx.DecideRequest(r.ID, "allowed", OwnerID) }); !errors.Is(err, ErrNotFound) {
		t.Errorf("allowing the withdrawn request: %v, want ErrNotFound", err)
	}
	events, err := s.EventsAfter(ctx, 0, Scope{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	withdrawn := slices.DeleteFunc(events, func(e Event) bool { return e.Type != "request.withdrawn" })
	if len(withdrawn) != 1 || withdrawn[0].ActorID != SpiffaID || !jsonSame(t, withdrawn[0].Payload, `{"request":"`+r.ID+`","kind":"archive"}`) {
		t.Errorf("request.withdrawn events: %+v", withdrawn)
	}
	if got := withdraw(); got != "" {
		t.Errorf("withdrew %q with none pending", got)
	}
	decided, _ := fileRequest(t, s, archiveRequest(a))
	decideRequest(t, s, decided.ID, "denied")
	if got := withdraw(); got != "" {
		t.Errorf("withdrew the decided %q", got)
	}
	if got, err := s.Request(ctx, decided.ID); err != nil || got.Status != "denied" {
		t.Errorf("the decided request = %+v, %v", got, err)
	}
}
