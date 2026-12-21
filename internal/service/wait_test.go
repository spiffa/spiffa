package service_test

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/agents"
	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/gittest"
	"github.com/spiffa/spiffa/internal/hub"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
	"github.com/spiffa/spiffa/internal/testenv"
)

// newWaitingService is a service with the hub it waits on.
func newWaitingService(t *testing.T) *service.Service {
	t.Helper()
	svc, st := newService(t)
	h := hub.New(st)
	t.Cleanup(h.Close)
	svc.UseHub(h)
	return svc
}

// wait waits for feedback as the agent, which must come, or with found
// false must not.
func wait(t *testing.T, svc *service.Service, in service.WaitInput, found bool) api.Feedback {
	t.Helper()
	return waitAs(t, svc, agent, in, found)
}

// waitAs is wait as who.
func waitAs(t *testing.T, svc *service.Service, who service.Who, in service.WaitInput, found bool) api.Feedback {
	t.Helper()
	in.Timeout = cmp.Or(in.Timeout, 200*time.Millisecond)
	f, got, err := svc.WaitForFeedback(t.Context(), who, in)
	if err != nil || got != found {
		t.Fatalf("WaitForFeedback(%+v) = %+v, %t, %v; want found %t", in, f, got, err, found)
	}
	return f
}

// A wait returns the owner's first feedback in scope after the session's
// cursor, and moves the cursor to it; an agent's comment, or feedback on
// another asset or project, is not it.
func TestWaitForFeedbackInScope(t *testing.T) {
	svc := newWaitingService(t)
	ctx := t.Context()
	publishImage(t, svc, "char-06", testenv.Abs("/game/.git"))
	publishImage(t, svc, "plan", testenv.Abs("/tools/.git"))
	// a session's first wait starts from now, and remembers where it began
	wait(t, svc, service.WaitInput{Session: "s"}, false)

	th := newThread(t, svc, owner, "char-06", "the hat")
	f := wait(t, svc, service.WaitInput{Session: "s"}, true)
	if f.Event.Type != "thread.created" || f.Thread == nil || f.Thread.ID != th.ID || f.Event.Asset != "char-06" || f.Event.Version != 1 {
		t.Fatalf("the feedback %+v", f)
	}
	wait(t, svc, service.WaitInput{Session: "s"}, false)

	reply(t, svc, agent, th.ID, "on it")
	newThread(t, svc, owner, "plan", "a plan note")
	if _, err := svc.AddVerdict(ctx, owner, "", "char-06", 1, service.VerdictInput{Value: "changes_requested", Body: "redo the hat"}); err != nil {
		t.Fatal(err)
	}
	// the project as an agent may give it, not cleaned
	f = wait(t, svc, service.WaitInput{Project: testenv.Abs("/game") + "//.git/", Session: "s"}, true)
	if f.Event.Type != "verdict.added" || f.Verdict == nil || f.Verdict.Value != "changes_requested" || f.Verdict.Body != "redo the hat" {
		t.Fatalf("the verdict %+v", f)
	}

	v := publishImage(t, svc, "char-06", "")
	if _, err := svc.AddPick(ctx, owner, "", "char-06", 2, service.PickInput{File: v.Files[0].ID, Body: "this one"}); err != nil {
		t.Fatal(err)
	}
	f = wait(t, svc, service.WaitInput{Asset: "char-06", Session: "s"}, true)
	if f.Pick == nil || f.Pick.Body != "this one" || f.File == nil || f.File.Name != "image.png" {
		t.Errorf("the pick %+v", f)
	}
	// another session never looked: it waits for what comes from now on
	wait(t, svc, service.WaitInput{Asset: "char-06", Session: "t"}, false)
}

// publishAs publishes a new version of an image asset as the agent, in a
// session, answering threads.
func publishAs(t *testing.T, svc *service.Service, slug, session string, answers ...string) {
	t.Helper()
	publish(t, svc, agent, slug, service.PublishInput{Session: session, Answers: answers,
		Files: []service.FileInput{{Path: writeFile(t, t.TempDir(), "image.png", "a new "+slug), Role: "image"}}})
}

// Publishing moves no cursor that has started: feedback the session has not
// seen, on any asset, still comes to its next wait and counts as new in its
// inbox. The wait passes over a thread an agent has answered since, such as
// one the version answers. A session that never looked starts its cursor
// where it first publishes, so feedback before its first wait comes too.
func TestPublishHidesNoFeedback(t *testing.T) {
	svc := newWaitingService(t)
	ctx := t.Context()
	publishImage(t, svc, "char-06", "")
	publishImage(t, svc, "char-07", "")
	wait(t, svc, service.WaitInput{Session: "s"}, false)
	answered := newThread(t, svc, owner, "char-06", "the brim")
	other := newThread(t, svc, owner, "char-07", "the hat")
	publishAs(t, svc, "char-06", "s", answered.ID)
	if f := wait(t, svc, service.WaitInput{Session: "s"}, true); f.Thread == nil || f.Thread.ID != other.ID {
		t.Fatalf("the wait after publishing gave %+v, want the thread on char-07", f)
	}
	wait(t, svc, service.WaitInput{Session: "s"}, false)

	// the CLI publishes over HTTP in no session: the default one keeps its news
	if _, err := svc.Inbox(ctx, agent, "", ""); err != nil {
		t.Fatal(err)
	}
	newThread(t, svc, owner, "char-07", "the colour")
	publishAs(t, svc, "char-06", "")
	if in, err := svc.Inbox(ctx, agent, "", ""); err != nil || in.NewSince != 1 {
		t.Errorf("the inbox after a publish = %+v, %v; want the thread on char-07 new", in, err)
	}

	publishAs(t, svc, "char-06", "u")
	early := newThread(t, svc, owner, "char-06", "the ears")
	if f := wait(t, svc, service.WaitInput{Session: "u"}, true); f.Thread == nil || f.Thread.ID != early.ID {
		t.Errorf("a session's first wait after its first publish gave %+v, want the thread between them", f)
	}
}

// A look moves the session's cursor over what it shows only. The owner's
// feedback it passes without showing it is held for the session: the next
// wait gives it, oldest first, and the next look shows it as new. A wait on
// one asset holds the feedback on others it passes in the same way. What
// the session holds and an agent has answered since is news no longer.
func TestLooksHoldWhatTheyDoNotShow(t *testing.T) {
	svc := newWaitingService(t)
	ctx := t.Context()
	publishImage(t, svc, "char-06", testenv.Abs("/game/.git"))
	publishImage(t, svc, "char-07", testenv.Abs("/game/.git"))
	look := func(slug string) []string {
		t.Helper()
		threads, _, err := svc.NewThreads(ctx, agent, "", "s", slug, service.ThreadQuery{}, 0)
		if err != nil {
			t.Fatal(err)
		}
		var bodies []string
		for _, th := range threads {
			bodies = append(bodies, th.Comments[0].Body)
		}
		return bodies
	}
	look("") // the session starts
	newThread(t, svc, owner, "char-07", "the hat")
	if _, err := svc.AddVerdict(ctx, owner, "", "char-06", 1, service.VerdictInput{Value: "approved", Body: "good"}); err != nil {
		t.Fatal(err)
	}
	newThread(t, svc, owner, "char-06", "the brim")
	if got := look("char-06"); !slices.Equal(got, []string{"the brim"}) {
		t.Fatalf("the look on char-06 = %q", got)
	}
	// the inbox shows the thread on char-07 as new; char-06's brim was shown
	in, err := svc.Inbox(ctx, agent, testenv.Abs("/game/.git"), "s")
	want := api.Inbox{Awaiting: []api.InboxAsset{{Asset: "char-06", Threads: 1}, {Asset: "char-07", Threads: 1, New: 1}}, NewSince: 1}
	if err != nil || in.NewSince != want.NewSince || !slices.Equal(in.Awaiting, want.Awaiting) {
		t.Fatalf("the inbox = %+v, %v; want %+v", in, err, want)
	}
	// the wait gives the verdict, which neither look showed, and nothing else
	if f := wait(t, svc, service.WaitInput{Session: "s"}, true); f.Verdict == nil || f.Verdict.Value != "approved" {
		t.Fatalf("the wait gave %+v, want the verdict", f)
	}
	wait(t, svc, service.WaitInput{Session: "s"}, false)

	// a wait on char-06 holds the thread on char-07, which the next look lists
	newThread(t, svc, owner, "char-07", "the colour")
	newThread(t, svc, owner, "char-06", "the ears")
	if f := wait(t, svc, service.WaitInput{Asset: "char-06", Session: "s"}, true); f.Thread == nil || f.Thread.Comments[0].Body != "the ears" {
		t.Fatalf("the wait on char-06 gave %+v", f)
	}
	if got := look(""); !slices.Equal(got, []string{"the colour"}) {
		t.Fatalf("the look after the wait = %q", got)
	}
	wait(t, svc, service.WaitInput{Session: "s"}, false)

	// held, then answered: the next wait passes over it
	shape := newThread(t, svc, owner, "char-07", "the shape")
	newThread(t, svc, owner, "char-06", "the nose")
	wait(t, svc, service.WaitInput{Asset: "char-06", Session: "s"}, true)
	reply(t, svc, agent, shape.ID, "rounder now")
	wait(t, svc, service.WaitInput{Session: "s"}, false)
}

// A request for changes that an agent has answered, with a newer version
// that is not a draft or with a comment on the asset after it, is news no
// longer: a wait gives it neither from after the cursor nor from what the
// session holds. An approval is always given.
func TestWaitPassesOverAnsweredRequestsForChanges(t *testing.T) {
	svc := newWaitingService(t)
	ctx := t.Context()
	publishImage(t, svc, "char-06", "")
	publishImage(t, svc, "char-07", "")
	verdict := func(slug string, n int, value string) {
		t.Helper()
		tick()
		if _, err := svc.AddVerdict(ctx, owner, "", slug, n, service.VerdictInput{Value: value, Body: value + " on " + slug}); err != nil {
			t.Fatal(err)
		}
	}
	wait(t, svc, service.WaitInput{Session: "s"}, false) // the session starts

	// after the cursor: the agent answers with v2 before the session waits
	verdict("char-06", 1, "changes_requested")
	publishAs(t, svc, "char-06", "")
	wait(t, svc, service.WaitInput{Session: "s"}, false)

	// held: a look at the threads passes the request on char-07, which the
	// agent then answers with a question on char-07
	verdict("char-07", 1, "changes_requested")
	if _, _, err := svc.NewThreads(ctx, agent, "", "s", "", service.ThreadQuery{}, 0); err != nil {
		t.Fatal(err)
	}
	tick()
	newThread(t, svc, agent, "char-07", "how much smaller?")
	wait(t, svc, service.WaitInput{Session: "s"}, false)

	// the owner's approval of v2 is given, and a request on v2 still awaits
	verdict("char-06", 2, "approved")
	if f := wait(t, svc, service.WaitInput{Session: "s"}, true); f.Verdict == nil || f.Verdict.Value != "approved" {
		t.Fatalf("the wait gave %+v, want the approval", f)
	}
	verdict("char-07", 1, "changes_requested")
	if f := wait(t, svc, service.WaitInput{Session: "s"}, true); f.Verdict == nil || f.Verdict.Body != "changes_requested on char-07" {
		t.Fatalf("the wait gave %+v, want the new request on char-07", f)
	}
}

func TestWaitForFeedbackRefuses(t *testing.T) {
	svc := newWaitingService(t)
	for name, c := range map[string]struct {
		in   service.WaitInput
		kind error
	}{
		"an unknown asset":   {service.WaitInput{Asset: "nope"}, store.ErrNotFound},
		"a relative project": {service.WaitInput{Project: "game/.git"}, store.ErrInvalid},
		"a negative timeout": {service.WaitInput{Timeout: -time.Second}, store.ErrInvalid},
	} {
		if _, _, err := svc.WaitForFeedback(t.Context(), agent, c.in); !errors.Is(err, c.kind) {
			t.Errorf("%s: %v, want %v", name, err, c.kind)
		}
	}
	plain, _ := newService(t)
	if _, _, err := plain.WaitForFeedback(t.Context(), agent, service.WaitInput{}); err == nil {
		t.Error("a service without a hub waited")
	}
}

// An MCP wait lasts at most the agent's client's limit from the client
// table, and never longer than MaxWait, which the table mirrors. The
// default wait fits every limit, as an MCP wait left without a timeout
// waits that long whoever asks.
func TestMaxWaitOfIsTheClientsLimit(t *testing.T) {
	if agents.MaxWaitLimit != service.MaxWait {
		t.Errorf("agents.MaxWaitLimit %v, service.MaxWait %v: want them equal", agents.MaxWaitLimit, service.MaxWait)
	}
	for id, want := range map[string]time.Duration{
		"codex":       100 * time.Second,
		"codex-2":     55 * time.Second,
		"claude-code": time.Hour,
		"gemini-cli":  540 * time.Second,
		"cursor":      55 * time.Second,
		"bot-1":       55 * time.Second,
	} {
		if got := service.MaxWaitOf(id); got != want {
			t.Errorf("MaxWaitOf(%s) = %v, want %v", id, got, want)
		}
	}
	for _, c := range agents.Clients {
		if got := service.MaxWaitOf(c.ID); got < service.DefaultWait || got > service.MaxWait {
			t.Errorf("MaxWaitOf(%s) = %v, want [%v, %v]", c.ID, got, service.DefaultWait, service.MaxWait)
		}
	}
}

// A project in no checkout is a folder in any form: cleaned, with its
// symlinks resolved; a relative one is refused (a word is a handle).
func TestProjectsAreAbsoluteFolders(t *testing.T) {
	svc, _ := newService(t)
	publishImage(t, svc, "char-06", testenv.Abs("/game/.git")+"/")
	list, err := svc.ListAssets(t.Context(), service.AssetQuery{Project: testenv.Abs("/game/./.git")})
	if err != nil || len(list) != 1 || list[0].Project != testenv.Abs("/game/.git") {
		t.Fatalf("ListAssets of /game/./.git = %+v, %v", list, err)
	}
	if _, err := svc.ListAssets(t.Context(), service.AssetQuery{Project: "game/.git"}); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("a relative project: %v, want ErrInvalid", err)
	}
	if _, err := svc.Inbox(t.Context(), agent, "game", ""); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("an inbox of a relative project: %v, want ErrInvalid", err)
	}
}

// waitingInHub waits until a goroutine waits in the hub for an event, as a
// wait for feedback does once it has read its session's cursor.
func waitingInHub(t *testing.T) {
	t.Helper()
	buf := make([]byte, 1<<20)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		if stacks := string(buf[:runtime.Stack(buf, true)]); strings.Contains(stacks, "github.com/spiffa/spiffa/internal/hub.(*Feed).Next") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("no wait followed the hub within 5 seconds")
		}
	}
}

// A wait that gives feedback lets go of it, so it is given once even when a
// look of the same session held it meanwhile: the look's cursor passed it
// after the wait read its own.
func TestAWaitLetsGoOfTheFeedbackItGives(t *testing.T) {
	svc, st := newService(t)
	h := hub.New(st)
	t.Cleanup(h.Close)
	svc.UseHub(h)
	ctx := t.Context()
	publishImage(t, svc, "char-06", "")
	wait(t, svc, service.WaitInput{Session: "s"}, false) // the session starts

	type result struct {
		f     api.Feedback
		found bool
		err   error
	}
	waited := make(chan result, 1)
	go func() {
		f, found, err := svc.WaitForFeedback(ctx, agent, service.WaitInput{Session: "s", Timeout: 5 * time.Second})
		waited <- result{f, found, err}
	}()
	waitingInHub(t)

	// the owner's thread, and a look of the session that held it
	a := assetOf(t, st, "char-06")
	v, err := st.VersionByNumber(ctx, a.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	last, err := st.LastEventID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var th store.Thread
	err = st.Write(ctx, func(tx *store.Tx) error {
		var err error
		if th, err = tx.NewThread(store.NewThread{AssetID: a.ID, VersionID: v.ID, AuthorID: store.OwnerID, Body: "the hat"}); err != nil {
			return err
		}
		if err := tx.Hold(agent.Principal.ID, "s", []int64{last + 1}); err != nil {
			return err
		}
		return tx.SetCursor(agent.Principal.ID, "s", last+1)
	})
	if err != nil {
		t.Fatal(err)
	}
	if events, err := svc.Events(ctx, "", last, "char-06"); err != nil || len(events) != 1 || events[0].Thread != th.ID {
		t.Fatalf("the events after %d: %+v, %v; want the thread's", last, events, err)
	}

	got := <-waited
	if got.err != nil || !got.found || got.f.Thread == nil || got.f.Thread.ID != th.ID {
		t.Fatalf("the wait gave %+v, %t, %v; want the thread", got.f, got.found, got.err)
	}
	// not again
	wait(t, svc, service.WaitInput{Session: "s"}, false)
}

// A look that read the session's cursor before a wait of the same session
// gave the owner's feedback, and writes after it, holds none of it: the
// next wait does not give it again.
func TestALateLookHoldsNothingAWaitGave(t *testing.T) {
	svc, st := newService(t)
	h := hub.New(st)
	t.Cleanup(h.Close)
	svc.UseHub(h)
	ctx := t.Context()
	publishImage(t, svc, "char-06", testenv.Abs("/game/.git"))
	wait(t, svc, service.WaitInput{Session: "s"}, false) // the session starts
	th := newThread(t, svc, owner, "char-06", "the hat")
	last, err := st.LastEventID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// a look of s for another project read the cursor before the thread,
	// and last at the thread; the wait gives the thread first
	if f := wait(t, svc, service.WaitInput{Project: testenv.Abs("/game/.git"), Session: "s"}, true); f.Thread == nil || f.Thread.ID != th.ID {
		t.Fatalf("the wait gave %+v, want the thread", f)
	}
	// then the look writes as look's moveCursor does: it holds what it did not show
	err = st.Write(ctx, func(tx *store.Tx) error {
		if err := tx.Hold(agent.Principal.ID, "s", []int64{last}); err != nil {
			return err
		}
		if err := tx.Release(agent.Principal.ID, "s", nil); err != nil {
			return err
		}
		return tx.SetCursor(agent.Principal.ID, "s", last)
	})
	if err != nil {
		t.Fatal(err)
	}
	wait(t, svc, service.WaitInput{Session: "s"}, false)
}

// Two waits of one session on two assets: the one that gives its feedback
// later holds nothing the other gave meanwhile, so the next wait does not
// give it again.
func TestOverlappingWaitsOfASessionGiveFeedbackOnce(t *testing.T) {
	svc := newWaitingService(t)
	publishImage(t, svc, "char-06", "")
	publishImage(t, svc, "char-07", "")
	wait(t, svc, service.WaitInput{Session: "s"}, false) // the session starts

	type result struct {
		f     api.Feedback
		found bool
		err   error
	}
	waited := make(chan result, 1)
	go func() {
		f, found, err := svc.WaitForFeedback(t.Context(), agent, service.WaitInput{Asset: "char-07", Session: "s", Timeout: 5 * time.Second})
		waited <- result{f, found, err}
	}()
	waitingInHub(t)

	a := newThread(t, svc, owner, "char-06", "the hat")
	if f := wait(t, svc, service.WaitInput{Asset: "char-06", Session: "s"}, true); f.Thread == nil || f.Thread.ID != a.ID {
		t.Fatalf("the wait on char-06 gave %+v, want thread A", f)
	}
	b := newThread(t, svc, owner, "char-07", "the brim")
	got := <-waited
	if got.err != nil || !got.found || got.f.Thread == nil || got.f.Thread.ID != b.ID {
		t.Fatalf("the wait on char-07 gave %+v, %t, %v; want thread B", got.f, got.found, got.err)
	}
	wait(t, svc, service.WaitInput{Asset: "char-06", Session: "s"}, false)
	wait(t, svc, service.WaitInput{Session: "s"}, false)
}

// The server reads a project from any folder of a checkout: its root, a
// subfolder, a worktree or a worktree's .git file all give the git dir they
// share, so an agent that only names its working folder files its assets
// where the checkout's hook, inbox and waits look. A folder in no checkout
// stays as it is given, cleaned.
func TestAProjectIsAnyFolderOfTheCheckout(t *testing.T) {
	svc, _ := newService(t)
	ctx := t.Context()
	r := gittest.New(t)
	common := filepath.Join(r.Dir, ".git")
	wt := filepath.Join(filepath.Dir(r.Dir), "wt")
	r.Git("worktree", "add", "-q", wt, "-b", "wt-branch")
	sub := filepath.Join(wt, "docs", "art")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	for i, project := range []string{r.Dir, wt, sub + "/../art/", filepath.Join(wt, ".git"), common} {
		slug := fmt.Sprintf("char-%02d", i)
		if v := publishImage(t, svc, slug, project); v.Number != 1 {
			t.Fatalf("publishing %s: %+v", slug, v)
		}
		list, err := svc.ListAssets(ctx, service.AssetQuery{Project: common})
		if err != nil || len(list) != i+1 || list[0].Project != common {
			t.Fatalf("published with project %s: the assets of %s are %+v, %v", project, common, list, err)
		}
	}
	if _, err := svc.NewThread(ctx, owner, "", "char-01", service.NewThreadInput{Body: "the hat"}); err != nil {
		t.Fatal(err)
	}
	in, err := svc.Inbox(ctx, agent, common, "")
	if err != nil || len(in.Awaiting) != 1 || in.Awaiting[0].Asset != "char-01" {
		t.Errorf("the inbox of %s = %+v, %v", common, in, err)
	}
	if in2, err := svc.Inbox(ctx, codex, sub, ""); err != nil || len(in2.Awaiting) != 1 {
		t.Errorf("the inbox of a subfolder = %+v, %v", in2, err)
	}

	plain := testenv.TempDir(t)
	publishImage(t, svc, "plain", plain+"/./")
	if list, err := svc.ListAssets(ctx, service.AssetQuery{Project: plain}); err != nil || len(list) != 1 || list[0].Project != plain {
		t.Errorf("a folder in no checkout: %+v, %v", list, err)
	}
}

// A decision on a session's request comes to the session's next wait once,
// whatever the wait's asset or project, even when it came before the wait
// or a look passed over it; no other session or principal gets it.
func TestWaitGivesASessionItsDecisionOnce(t *testing.T) {
	svc := newWaitingService(t)
	ctx := t.Context()
	game := service.WaitInput{Project: testenv.Abs("/game/.git"), Session: "s1", Timeout: time.Second}
	publishImage(t, svc, "char-06", testenv.Abs("/game/.git"))
	publishImage(t, svc, "other", testenv.Abs("/tools/.git"))
	newThread(t, svc, owner, "char-06", "the hat")
	archive, err := svc.Archive(ctx, agent, "", "char-06", service.ArchiveInput{Session: "s1"})
	if err != nil || archive.Request == nil {
		t.Fatalf("the archive of char-06, which the owner touched: %+v, %v; want a request", archive, err)
	}
	purge := ask(t, svc, service.RequestInput{Kind: "purge", Asset: "other", Version: 1, Session: "s1"})
	// another session of the agent, and codex's s1, have started
	waitAs(t, svc, agent, service.WaitInput{Session: "s2"}, false)
	waitAs(t, svc, codex, service.WaitInput{Session: "s1"}, false)
	for _, id := range []string{archive.Request.ID, purge.ID} {
		if _, err := svc.Allow(ctx, owner, id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.Inbox(ctx, agent, testenv.Abs("/game/.git"), "s1"); err != nil {
		t.Fatal(err)
	}

	f := wait(t, svc, game, true)
	if f.Request == nil || f.Request.ID != archive.Request.ID || f.Request.Status != "allowed" {
		t.Fatalf("the first wait gave %+v, want the archive allowed", f)
	}
	if words := service.FeedbackWords(testConfig.URL(), f); words != "The owner allowed request "+archive.Request.ID[:8]+": archive char-06." {
		t.Errorf("the words of the decision: %q", words)
	}
	// the decision on other, in project tools, comes to a wait in game
	if f := wait(t, svc, game, true); f.Request == nil || f.Request.ID != purge.ID || f.Request.What != "remove the files of other v1" {
		t.Fatalf("the second wait gave %+v, want the purge allowed", f)
	}
	wait(t, svc, game, false)
	waitAs(t, svc, agent, service.WaitInput{Session: "s2"}, false)
	waitAs(t, svc, codex, service.WaitInput{Session: "s1"}, false)

	// a session's first wait gives a decision made before it
	denied := ask(t, svc, service.RequestInput{Kind: "archive", Asset: "other", Session: "s3"})
	if _, err := svc.Deny(ctx, owner, denied.ID); err != nil {
		t.Fatal(err)
	}
	f = wait(t, svc, service.WaitInput{Session: "s3", Timeout: time.Second}, true)
	if words := service.FeedbackWords(testConfig.URL(), f); words != "The owner denied request "+denied.ID[:8]+": archive other." {
		t.Errorf("s3's first wait: %q", words)
	}
}

// The agent published v2 while the owner still had v1 on screen, and the
// owner then asks for changes on v1: a version that came before the
// request is no answer to it, so the waiting agent hears of it and its
// inbox lists it.
func TestWaitGivesChangesOnAnOlderVersion(t *testing.T) {
	svc := newWaitingService(t)
	ctx := t.Context()
	publishImage(t, svc, "hat", testenv.Abs("/proj/.git"))
	wait(t, svc, service.WaitInput{Session: "s"}, false) // starts the session's cursor
	publishImage(t, svc, "hat", "")                      // v2, before the verdict
	time.Sleep(5 * time.Millisecond)                     // the verdict a clock tick after v2
	if _, err := svc.AddVerdict(ctx, owner, "", "hat", 1, service.VerdictInput{Value: "changes_requested", Body: "the brim is wrong"}); err != nil {
		t.Fatal(err)
	}
	f := wait(t, svc, service.WaitInput{Session: "s"}, true)
	if f.Verdict == nil || f.Verdict.Body != "the brim is wrong" {
		t.Errorf("the wait gave %+v, want the request for changes on v1", f)
	}
	in, err := svc.Inbox(ctx, agent, "", "other")
	if err != nil {
		t.Fatal(err)
	}
	if len(in.Awaiting) != 1 {
		t.Errorf("the inbox: %+v, want the request for changes on v1", in)
	}
}
