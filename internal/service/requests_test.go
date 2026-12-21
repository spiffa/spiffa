package service_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
)

// imageInput publishes a new picture of an image asset.
func imageInput(t *testing.T, slug string) service.PublishInput {
	t.Helper()
	png := writeFile(t, t.TempDir(), "image.png", "png of "+slug)
	return service.PublishInput{Kind: "image", Files: []service.FileInput{{Path: png, Role: "image"}}}
}

// listed lists the slugs of the assets q picks.
func listed(t *testing.T, svc *service.Service, q service.AssetQuery) []string {
	t.Helper()
	list, err := svc.ListAssets(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, a := range list {
		out = append(out, a.Slug)
	}
	return out
}

// pendingIDs lists the ids of the pending requests, the newest first.
func pendingIDs(t *testing.T, svc *service.Service) []string {
	t.Helper()
	list, err := svc.Requests(t.Context(), "pending")
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, r := range list {
		out = append(out, r.ID)
	}
	return out
}

// ask files a request as the agent, or fails the test.
func ask(t *testing.T, svc *service.Service, in service.RequestInput) api.Request {
	t.Helper()
	r, err := svc.Ask(t.Context(), agent, "", in)
	if err != nil {
		t.Fatalf("asking %+v: %v", in, err)
	}
	return r
}

// newestEvent is the newest event of the log, or fails the test.
func newestEvent(t *testing.T, st *store.Store) store.Event {
	t.Helper()
	events, err := st.NewestEvent(t.Context(), store.Scope{})
	if err != nil || len(events) != 1 {
		t.Fatalf("the newest event: %v, %v", events, err)
	}
	return events[0]
}

func TestAgentArchivesItsOwnUntouchedAsset(t *testing.T) {
	svc, st := newService(t)
	ctx := t.Context()
	publishImage(t, svc, "scratch", "")
	got, err := svc.Archive(ctx, agent, "", "scratch", service.ArchiveInput{})
	if err != nil || !got.Archived || got.Request != nil {
		t.Fatalf("the agent's archive of its own asset = %+v, %v", got, err)
	}
	if a := assetOf(t, st, "scratch"); a.Archived == "" {
		t.Error("scratch is not archived")
	}
	archived := newestEvent(t, st)
	if archived.Type != "asset.archived" || archived.ActorID != "claude-code" {
		t.Errorf("the newest event: %+v, want asset.archived by claude-code", archived)
	}
	if got, err := svc.Archive(ctx, agent, "", "scratch", service.ArchiveInput{}); err != nil || !got.Archived || got.Request != nil {
		t.Errorf("archiving it again = %+v, %v", got, err)
	}
	if again := newestEvent(t, st); again.ID != archived.ID {
		t.Errorf("archiving it again emitted %+v", again)
	}
}

// An agent's archive of an asset it did not make, or that has anything of
// the owner's on it, files a request and leaves the asset listed (Review
// Focus 3).
func TestAgentArchiveOfTouchedAssetAsks(t *testing.T) {
	svc, st := newService(t)
	ctx := t.Context()
	// touched publishes an asset as the agent, then has touch put something
	// of the owner's on it
	touched := func(touch func(slug string, v1 api.VersionDetail) error) func(string) error {
		return func(slug string) error { return touch(slug, publishImage(t, svc, slug, "")) }
	}
	for i, c := range []struct {
		name string
		make func(slug string) error
	}{
		{"an owner thread", touched(func(slug string, _ api.VersionDetail) error {
			_, err := svc.NewThread(ctx, owner, "", slug, service.NewThreadInput{Body: "Too yellow"})
			return err
		})},
		{"an owner comment on the agent's thread", touched(func(slug string, _ api.VersionDetail) error {
			_, err := svc.Reply(ctx, owner, newThread(t, svc, agent, slug, "Is the cap right?").ID, service.ReplyInput{Body: "No"})
			return err
		})},
		{"a verdict", touched(func(slug string, _ api.VersionDetail) error {
			_, err := svc.AddVerdict(ctx, owner, "", slug, 1, service.VerdictInput{Value: "approved"})
			return err
		})},
		{"a pick", touched(func(slug string, v1 api.VersionDetail) error {
			_, err := svc.AddPick(ctx, owner, "", slug, 1, service.PickInput{File: v1.Files[0].ID})
			return err
		})},
		{"a version by the owner", touched(func(slug string, _ api.VersionDetail) error {
			_, err := svc.Publish(ctx, owner, "", slug, imageInput(t, slug))
			return err
		})},
		{"an owner draft", touched(func(slug string, _ api.VersionDetail) error {
			_, err := svc.PutDraft(ctx, owner, "", "general:"+slug, service.DraftInput{Asset: slug, Body: "Maybe"})
			return err
		})},
		// the agent's own archive, then the owner's Bring back
		{"brought back by the owner", touched(func(slug string, _ api.VersionDetail) error {
			if got, err := svc.Archive(ctx, agent, "", slug, service.ArchiveInput{}); err != nil || !got.Archived {
				return fmt.Errorf("the agent's first archive = %+v, %v", got, err)
			}
			return svc.Unarchive(ctx, owner, "", slug)
		})},
		{"the agent's thread resolved by the owner", touched(func(slug string, _ api.VersionDetail) error {
			_, err := svc.SetResolved(ctx, owner, newThread(t, svc, agent, slug, "Is the cap right?").ID, service.ResolveInput{Resolved: new(true)})
			return err
		})},
		{"the agent's thread reopened by the owner", touched(func(slug string, _ api.VersionDetail) error {
			th := newThread(t, svc, agent, slug, "Is the cap right?")
			if _, err := svc.SetResolved(ctx, agent, th.ID, service.ResolveInput{Resolved: new(true)}); err != nil {
				return err
			}
			_, err := svc.SetResolved(ctx, owner, th.ID, service.ResolveInput{Resolved: new(false)})
			return err
		})},
		{"a look the owner chose", touched(func(slug string, _ api.VersionDetail) error {
			return svc.SetAssetProfile(ctx, owner, "", slug, new("three"))
		})},
		{"an asset made by codex", func(slug string) error {
			_, err := svc.Publish(ctx, codex, "", slug, imageInput(t, slug))
			return err
		}},
		{"an asset with no creator", func(slug string) error {
			return st.Write(ctx, func(tx *store.Tx) error {
				a, err := tx.CreateAsset(store.Asset{Slug: slug, Kind: "image", Name: slug})
				if err == nil {
					_, err = tx.AddVersion(store.Version{AssetID: a.ID, AuthorID: "claude-code"})
				}
				return err
			})
		}},
	} {
		slug := fmt.Sprintf("asset-%d", i)
		if err := c.make(slug); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		got, err := svc.Archive(ctx, agent, "", slug, service.ArchiveInput{Reason: "old round"})
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if !(!got.Archived && got.Request != nil && got.Request.Kind == "archive" && got.Request.Status == "pending" &&
			got.Request.What == "archive "+slug && got.Request.Reason == "old round" &&
			got.Request.URL == testConfig.URL()+"/requests#r-"+got.Request.ID[:8]) {
			t.Errorf("%s: the agent's archive = %+v, request %+v, want a pending request", c.name, got, got.Request)
		}
		if !slices.Contains(listed(t, svc, service.AssetQuery{}), slug) {
			t.Errorf("%s: %s left the asset list", c.name, slug)
		}
	}
}

func TestOwnerArchivesAtOnce(t *testing.T) {
	svc, _ := newService(t)
	ctx := t.Context()
	publishImage(t, svc, "char-06", "")
	newThread(t, svc, owner, "char-06", "Too yellow")
	if got, err := svc.Archive(ctx, owner, "", "char-06", service.ArchiveInput{}); err != nil || !got.Archived || got.Request != nil {
		t.Errorf("the owner's archive = %+v, %v", got, err)
	}
	if all, err := svc.Requests(ctx, "all"); err != nil || len(all) != 0 {
		t.Errorf("requests after the owner's archive: %+v, %v", all, err)
	}
}

func TestAskPurgeAndAllow(t *testing.T) {
	svc, st := newService(t)
	ctx := t.Context()
	publishImage(t, svc, "char-06", "")
	r := ask(t, svc, service.RequestInput{Kind: "purge", Asset: "char-06", Version: 1, Reason: "space", Session: "s1"})
	if r.Status != "pending" || r.What != "remove the files of char-06 v1" || r.Agent != "claude-code" || r.AgentName != "Claude Code" ||
		r.Session != "s1" || r.Reason != "space" || r.Asset != "char-06" || r.Version != 1 || r.Created == "" || r.Replaced != "" {
		t.Fatalf("asked %+v", r)
	}
	got, err := svc.Allow(ctx, owner, r.ID)
	if err != nil || got.Status != "allowed" || got.DecidedBy != "You" || got.Decided == "" {
		t.Fatalf("allowed %+v, %v", got, err)
	}
	v, err := svc.GetVersion(ctx, "", "char-06", 1)
	if err != nil || len(v.Files) != 1 || v.Files[0].Purged == "" {
		t.Errorf("v1 after the allow: %+v, %v", v.Files, err)
	}
	events, err := st.EventsAfter(ctx, 0, store.Scope{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(events); n < 2 || events[n-2].Type != "version.purged" || events[n-1].Type != "request.decided" {
		t.Errorf("the events end with %+v, want version.purged, then request.decided", events[max(0, n-2):])
	}
}

func TestDenyChangesNothing(t *testing.T) {
	svc, st := newService(t)
	ctx := t.Context()
	publishImage(t, svc, "char-06", "")
	newThread(t, svc, owner, "char-06", "Too yellow")
	asked, err := svc.Archive(ctx, agent, "", "char-06", service.ArchiveInput{})
	if err != nil || asked.Request == nil {
		t.Fatalf("the agent's archive = %+v, %v", asked, err)
	}
	got, err := svc.Deny(ctx, owner, asked.Request.ID)
	if err != nil || got.Status != "denied" || got.DecidedBy != "You" {
		t.Errorf("denied %+v, %v", got, err)
	}
	if a := assetOf(t, st, "char-06"); a.Archived != "" || !slices.Contains(listed(t, svc, service.AssetQuery{}), "char-06") {
		t.Errorf("char-06 after the denial: archived %q", a.Archived)
	}
}

func TestRequestRefusals(t *testing.T) {
	svc, _ := newService(t)
	ctx := t.Context()
	publishImage(t, svc, "char-06", "")
	refused := func(what string, err, kind error, want string) {
		t.Helper()
		if !errors.Is(err, kind) || err.Error() != want {
			t.Errorf("%s: %v, want %v %q", what, err, kind, want)
		}
	}
	failure := func(_ any, err error) error { return err }

	r := ask(t, svc, service.RequestInput{Kind: "purge", Asset: "char-06", Version: 1})
	refused("an agent's allow", failure(svc.Allow(ctx, agent, r.ID)), service.ErrForbidden, "only the owner can decide requests")
	if _, err := svc.Allow(ctx, owner, r.ID); err != nil {
		t.Fatal(err)
	}
	refused("a second allow", failure(svc.Allow(ctx, owner, r.ID)), store.ErrConflict, "request "+r.ID[:8]+" is allowed already")
	refused("an unknown request", failure(svc.Allow(ctx, owner, "nope")), store.ErrNotFound, "no request nope")

	for _, c := range []struct {
		what string
		who  service.Who
		in   service.RequestInput
		kind error
		want string
	}{
		{"the owner's ask", owner, service.RequestInput{Kind: "archive", Asset: "char-06"}, store.ErrInvalid, "requests are for agents: the owner does it at once"},
		{"a long reason", agent, service.RequestInput{Kind: "archive", Asset: "char-06", Reason: strings.Repeat("x", 1001)}, store.ErrInvalid, "reason: at most 1000 characters"},
		{"a kind Spiffa does not know", agent, service.RequestInput{Kind: "x", Asset: "char-06"}, store.ErrInvalid, `kind "x": give archive, purge, assets, rename or adopt`},
		{"an import, which Spiffa no longer runs", agent, service.RequestInput{Kind: "import"}, store.ErrInvalid, `kind "import": give archive, purge, assets, rename or adopt`},
		{"a purge without its version", agent, service.RequestInput{Kind: "purge", Asset: "char-06"}, store.ErrInvalid, "a purge request gives the asset and the version"},
		{"an archive without its asset", agent, service.RequestInput{Kind: "archive"}, store.ErrInvalid, "an archive request gives the asset"},
		{"an unknown asset", agent, service.RequestInput{Kind: "archive", Asset: "nope"}, store.ErrNotFound, "no asset nope"},
		{"an unknown version", agent, service.RequestInput{Kind: "purge", Asset: "char-06", Version: 9}, store.ErrNotFound, "no v9 of char-06"},
	} {
		refused(c.what, failure(svc.Ask(ctx, c.who, "", c.in)), c.kind, c.want)
	}
	// a reason is counted in characters, not bytes
	if _, err := svc.Ask(ctx, agent, "", service.RequestInput{Kind: "archive", Asset: "char-06", Reason: strings.Repeat("ä", 1000)}); err != nil {
		t.Errorf("a reason of 1000 characters: %v", err)
	}
	refused("an unknown status", failure(svc.Requests(ctx, "x")), store.ErrInvalid, "status: give pending, decided or all")
	refused("allowing none", failure(svc.AllowAll(ctx, owner, nil)), store.ErrInvalid, "give the requests' ids")
}

// An import request, kept as history from when Spiffa imported, lists with
// what it asked for and its job; a pending one is never carried out: Allow
// refuses it and it stays pending, and Deny decides it.
func TestImportRequestsAreHistory(t *testing.T) {
	svc, st := newService(t)
	ctx := t.Context()
	file := func(status, job string) string {
		t.Helper()
		var id string
		err := st.Write(ctx, func(tx *store.Tx) error {
			if err := tx.EnsureAgent(agent.Principal.ID); err != nil {
				return err
			}
			r, err := tx.FileRequest(store.Request{Kind: "import", Target: "import", RequestedBy: agent.Principal.ID, Session: "default",
				Input: json.RawMessage(`{"dryRunJob": "dry-1", "counts": [{"key": "assets", "found": 3, "new": 1}], "problems": [{"kind": "collision", "count": 2}]}`)})
			if err != nil || status == "" {
				id = r.ID
				return err
			}
			if _, err := tx.DecideRequest(r.ID, status, store.OwnerID); err != nil {
				return err
			}
			id = r.ID
			return tx.SetRequestJob(r.ID, job)
		})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	allowed := file("allowed", "job-1")
	list, err := svc.Requests(ctx, "decided")
	if err != nil || len(list) != 1 || list[0].ID != allowed {
		t.Fatalf("the decided requests %+v, %v, want the allowed import", list, err)
	}
	r := list[0]
	if r.What != "import the review history" || r.Import == nil || r.Import.Job != "job-1" || r.Import.DryRunJob != "dry-1" ||
		len(r.Import.Counts) != 1 || r.Import.Counts[0] != (api.ImportKeyCount{Key: "assets", Found: 3, New: 1}) ||
		len(r.Import.Problems) != 1 || r.Import.Problems[0] != (api.ImportProblemCount{Kind: "collision", Count: 2}) {
		t.Errorf("the allowed import request %+v, its import %+v", r, r.Import)
	}

	pending := file("", "")
	if _, err := svc.Allow(ctx, owner, pending); !errors.Is(err, store.ErrConflict) || err.Error() != "Spiffa no longer imports: deny this request" {
		t.Errorf("allowing the pending import: %v, want a conflict", err)
	}
	if list, err := svc.Requests(ctx, "pending"); err != nil || len(list) != 1 || list[0].ID != pending {
		t.Errorf("the pending requests %+v, %v, want the import, still pending", list, err)
	}
	if got, err := svc.Deny(ctx, owner, pending); err != nil || got.Status != "denied" {
		t.Errorf("denying the pending import: %+v, %v", got, err)
	}
}

// Allow all and Deny all decide only the ids they are given: a request
// filed or replaced since is left pending (Review Focus 2).
func TestAllowAllDecidesOnlyTheGivenIDs(t *testing.T) {
	svc, _ := newService(t)
	ctx := t.Context()
	for range 3 {
		publishImage(t, svc, "char-06", "")
	}
	purge := func(n int) service.RequestInput {
		return service.RequestInput{Kind: "purge", Asset: "char-06", Version: n}
	}
	a, b, c := ask(t, svc, purge(1)), ask(t, svc, purge(2)), ask(t, svc, purge(3))
	got, err := svc.AllowAll(ctx, owner, []string{a.ID, b.ID})
	if err != nil || got.Allowed != 2 || got.Denied != 0 || len(got.Failed) != 0 {
		t.Fatalf("AllowAll(a, b) = %+v, %v", got, err)
	}
	if pending := pendingIDs(t, svc); !slices.Equal(pending, []string{c.ID}) {
		t.Errorf("pending %v, want c %s", pending, c.ID)
	}

	c2 := ask(t, svc, purge(3))
	if c2.Replaced != c.ID {
		t.Errorf("filing c's target again replaced %q, want %s", c2.Replaced, c.ID)
	}
	got, err = svc.DenyAll(ctx, owner, []string{b.ID, c.ID})
	want := []api.RequestFailure{{ID: b.ID, Error: "request " + b.ID[:8] + " is allowed already"}, {ID: c.ID, Error: "no request " + c.ID}}
	if err != nil || got.Denied != 0 || got.Allowed != 0 || !slices.Equal(got.Failed, want) {
		t.Errorf("DenyAll(b, c) = %+v, %v, want %+v failed", got, err, want)
	}
	if pending := pendingIDs(t, svc); !slices.Equal(pending, []string{c2.ID}) {
		t.Errorf("pending %v, want c2 %s", pending, c2.ID)
	}
}

func TestUnarchiveBringsAnAssetBack(t *testing.T) {
	svc, st := newService(t)
	ctx := t.Context()
	publishImage(t, svc, "char-06", "")
	archive := func() {
		t.Helper()
		if _, err := svc.Archive(ctx, owner, "", "char-06", service.ArchiveInput{}); err != nil {
			t.Fatal(err)
		}
	}
	archive()
	if err := svc.Unarchive(ctx, agent, "", "char-06"); !errors.Is(err, service.ErrForbidden) || err.Error() != "only the owner can bring an asset back" {
		t.Errorf("an agent's unarchive: %v", err)
	}
	if err := svc.Unarchive(ctx, owner, "", "char-06"); err != nil {
		t.Fatal(err)
	}
	if got := listed(t, svc, service.AssetQuery{}); !slices.Equal(got, []string{"char-06"}) {
		t.Errorf("listed after the unarchive: %v", got)
	}
	back := newestEvent(t, st)
	if back.Type != "asset.unarchived" || back.ActorID != "owner" {
		t.Errorf("the newest event: %+v, want asset.unarchived by the owner", back)
	}
	// an asset that is not archived is left as it is
	if err := svc.Unarchive(ctx, owner, "", "char-06"); err != nil || newestEvent(t, st).ID != back.ID {
		t.Errorf("unarchiving an asset that is not archived: %v, %+v", err, newestEvent(t, st))
	}

	archive()
	paired := owner
	paired.Local = false
	if err := svc.Unarchive(ctx, paired, "", "char-06"); err != nil || assetOf(t, st, "char-06").Archived != "" {
		t.Errorf("the owner's unarchive from a paired device: %v", err)
	}
}

// A code review loses its refs when its agent archives it, or an allowed
// request does, and gets them back when the owner brings it back (Review
// Focus 5).
func TestArchivedCodeReviewsLoseAndRegainTheirRefs(t *testing.T) {
	svc, st := newService(t)
	r := featRepo(t)
	ctx := t.Context()
	r.Git("checkout", "-q", "-b", "top")
	r.Commit("d.txt", "d\n", "stacked")
	mine := openCode(t, svc, r.Dir, item("main", "feat"))
	theirs, err := svc.OpenCode(ctx, owner, service.OpenCodeInput{Repo: r.Dir, Items: []store.CodeItem{item("main", "top")}})
	if err != nil {
		t.Fatal(err)
	}
	mineRefs := "refs/spiffa/" + assetOf(t, st, mine.Slug).ID + "/v1"
	theirRefs := "refs/spiffa/" + assetOf(t, st, theirs.Slug).ID + "/v1"
	both := strings.Join(slices.Sorted(slices.Values([]string{mineRefs, theirRefs})), "\n")
	if got := spiffaRefs(r); got != both {
		t.Fatalf("refs:\n%s\nwant\n%s", got, both)
	}

	if got, err := svc.Archive(ctx, agent, "", mine.Slug, service.ArchiveInput{}); err != nil || !got.Archived {
		t.Fatalf("the agent's archive of its review = %+v, %v", got, err)
	}
	if got := spiffaRefs(r); got != theirRefs {
		t.Errorf("refs after the agent's archive:\n%s\nwant %s", got, theirRefs)
	}
	if err := svc.Unarchive(ctx, owner, "", mine.Slug); err != nil {
		t.Fatal(err)
	}
	if got := spiffaRefs(r); got != both {
		t.Errorf("refs after bringing it back:\n%s\nwant\n%s", got, both)
	}

	asked, err := svc.Archive(ctx, agent, "", theirs.Slug, service.ArchiveInput{})
	if err != nil || asked.Archived || asked.Request == nil {
		t.Fatalf("the agent's archive of the owner's review = %+v, %v", asked, err)
	}
	if got := spiffaRefs(r); got != both {
		t.Errorf("refs after the request:\n%s\nwant\n%s", got, both)
	}
	if _, err := svc.Allow(ctx, owner, asked.Request.ID); err != nil {
		t.Fatal(err)
	}
	if got := spiffaRefs(r); got != mineRefs {
		t.Errorf("refs after the allow:\n%s\nwant %s", got, mineRefs)
	}
}

// A request that replaces a pending one names it and what differs from it,
// and keeps both: an archive or a purge, whose target is all it does,
// changes nothing.
func TestAReplacingRequestSaysWhatChanged(t *testing.T) {
	svc, _ := newService(t)
	publishImage(t, svc, "char-06", "")
	first := ask(t, svc, service.RequestInput{Kind: "archive", Asset: "char-06", Reason: "old round"})
	archive := ask(t, svc, service.RequestInput{Kind: "archive", Asset: "char-06", Reason: "a test run"})
	if archive.Replaced != first.ID || archive.Changed == nil || len(archive.Changed) != 0 {
		t.Errorf("the archive asked again = %+v, want it to replace %s with nothing changed", archive, first.ID)
	}
}

// A look request, kept as history from when agents asked for profiles,
// lists with what it asked for; a pending one is never carried out: Allow
// refuses it and it stays pending, and Deny decides it.
func TestLookRequestsAreHistory(t *testing.T) {
	svc, st := newService(t)
	ctx := t.Context()
	var id string
	err := st.Write(ctx, func(tx *store.Tx) error {
		if err := tx.EnsureAgent(agent.Principal.ID); err != nil {
			return err
		}
		r, err := tx.FileRequest(store.Request{Kind: "look", Target: "look:mine", RequestedBy: agent.Principal.ID, Session: "default",
			Input: json.RawMessage(`{"add": {"id": "mine", "file": "/x/mine.js"}, "files": [], "module": ""}`)})
		id = r.ID
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	list, err := svc.Requests(ctx, "pending")
	if err != nil || len(list) != 1 || list[0].ID != id || list[0].What != "register the look mine" || list[0].Look == nil ||
		list[0].Look.Profile != "mine" {
		t.Fatalf("the pending requests %+v, %v, want the look", list, err)
	}
	if _, err := svc.Allow(ctx, owner, id); !errors.Is(err, store.ErrConflict) ||
		err.Error() != "profiles come from the project's spiffa.json now: deny this request" {
		t.Errorf("allowing the pending look: %v, want a conflict", err)
	}
	if got := pendingIDs(t, svc); len(got) != 1 || got[0] != id {
		t.Errorf("the pending requests %v, want the look, still pending", got)
	}
	if got, err := svc.Deny(ctx, owner, id); err != nil || got.Status != "denied" {
		t.Errorf("denying the pending look: %+v, %v", got, err)
	}
}
