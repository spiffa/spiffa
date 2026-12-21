package server

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/coder/websocket"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/gittest"
	"github.com/spiffa/spiffa/internal/hub"
	"github.com/spiffa/spiffa/internal/links"
	"github.com/spiffa/spiffa/internal/service"
	"github.com/spiffa/spiffa/internal/store"
	"github.com/spiffa/spiffa/internal/testenv"
)

func TestAgentTokenIdentifiesAgent(t *testing.T) {
	s := newTestServer(t)
	claude, codex := s.agent("claude-code"), s.agent("codex")
	claude.publishImage("char-06")
	th := claude.newThread("char-06", map[string]any{"body": "Is the cap right?"})
	codex.newReply(th.ID, map[string]any{"body": "I think so"})
	s.newReply(th.ID, map[string]any{"body": "It is"})
	got := s.threads("char-06")[0].Comments
	var who []string
	for _, c := range got {
		who = append(who, c.Author+"/"+c.AuthorKind)
	}
	if want := []string{"Claude Code/agent", "Codex/agent", "You/owner"}; !slices.Equal(who, want) {
		t.Errorf("authors %v, want %v", who, want)
	}
	var a api.AssetDetail
	s.json(http.MethodGet, "/api/assets/char-06", nil, http.StatusOK, &a)
	if a.Latest == nil || a.Latest.Author != "Claude Code" || a.Latest.AuthorKind != "agent" {
		t.Errorf("the version's author: %+v", a.Latest)
	}
}

func TestUnknownTokenIs401(t *testing.T) {
	s := newTestServer(t)
	s.agent("claude-code") // a token exists, but not the one sent
	for _, header := range []string{"Bearer nope", "Bearer ", "Basic b3duZXI6", "nope"} {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			req, _ := http.NewRequest(method, s.ts.URL+"/api/assets", strings.NewReader(`{"slug":"char-06","kind":"image"}`))
			req.Host = s.cfg.HostPort()
			req.Header.Set("X-Spiffa", "1")
			req.Header.Set("Authorization", header)
			res, body := s.send(req)
			if res.StatusCode != http.StatusUnauthorized || !strings.Contains(string(body), "token") {
				t.Errorf("%s with Authorization %q: %d %s, want 401", method, header, res.StatusCode, body)
			}
		}
	}
	var list []api.AssetSummary
	s.json(http.MethodGet, "/api/assets", nil, http.StatusOK, &list)
	if len(list) != 0 {
		t.Errorf("a refused write made %+v", list)
	}
}

func TestOwnerOnlyVerdict(t *testing.T) {
	s := newTestServer(t)
	agent := s.agent("claude-code")
	v := agent.publishImage("char-06")
	path := "/api/assets/char-06/-/versions/1/"
	for _, c := range []struct {
		method, path string
		body         any
		want         string
	}{
		{http.MethodPost, path + "verdict", map[string]any{"value": "approved"}, "only the owner can give a verdict"},
		{http.MethodPost, path + "pick", map[string]any{"file": v.Files[0].ID}, "only the owner can pick"},
		{http.MethodGet, "/api/drafts?asset=char-06", nil, "only the owner can keep drafts"},
		{http.MethodPut, "/api/drafts/general:char-06", map[string]any{"asset": "char-06", "body": "x"}, "only the owner can keep drafts"},
		{http.MethodDelete, "/api/drafts/general:char-06", nil, "only the owner can keep drafts"},
		{http.MethodPost, "/api/blobs?name=x.png", "png", "only the owner can upload files"},
	} {
		if got := agent.errorOf(c.method, c.path, c.body, http.StatusForbidden); got != c.want {
			t.Errorf("an agent's %s %s: %q, want %q", c.method, c.path, got, c.want)
		}
	}

	var waiting []api.AssetSummary
	s.json(http.MethodGet, "/api/assets?waiting=1", nil, http.StatusOK, &waiting)
	if len(waiting) != 1 || waiting[0].Slug != "char-06" || waiting[0].AwaitingOwner != 1 {
		t.Errorf("waiting for the owner before a verdict: %+v", waiting)
	}
	var verdict api.Verdict
	s.json(http.MethodPost, path+"verdict", map[string]any{"value": "changes_requested", "body": "The cap"}, http.StatusCreated, &verdict)
	if verdict.Value != "changes_requested" || verdict.Reviewer != "You" || verdict.Body != "The cap" {
		t.Errorf("verdict %+v", verdict)
	}
	var pick api.Pick
	s.json(http.MethodPost, path+"pick", map[string]any{"file": v.Files[0].ID, "body": "this one"}, http.StatusCreated, &pick)
	var got api.VersionDetail
	s.json(http.MethodGet, "/api/assets/char-06/-/versions/1", nil, http.StatusOK, &got)
	if got.Status != "changes_requested" || len(got.Verdicts) != 1 || got.Verdicts[0].ID != verdict.ID || len(got.Picks) != 1 || got.Picks[0].File != v.Files[0].ID {
		t.Errorf("v1 after a verdict and a pick: %+v", got)
	}
	var a api.AssetSummary
	s.json(http.MethodGet, "/api/assets/char-06", nil, http.StatusOK, &a)
	if a.Status != "changes_requested" || a.Awaiting != 1 || a.AwaitingOwner != 0 {
		t.Errorf("the asset after the verdict: %+v", a)
	}
	s.json(http.MethodGet, "/api/assets?waiting=1", nil, http.StatusOK, &waiting)
	if len(waiting) != 0 {
		t.Errorf("waiting for the owner after a verdict: %+v", waiting)
	}
	if got := s.errorOf(http.MethodPost, path+"verdict", map[string]any{"value": "maybe"}, http.StatusBadRequest); !strings.HasPrefix(got, `verdict "maybe"`) {
		t.Errorf("a verdict of maybe: %q", got)
	}

	// a decline replaces the request for changes, with its reason, and awaits no one
	var declined api.Verdict
	s.json(http.MethodPost, path+"verdict", map[string]any{"value": "declined", "body": "Not this way"}, http.StatusCreated, &declined)
	if declined.Value != "declined" || declined.Body != "Not this way" || declined.AssetsFile != nil {
		t.Errorf("the decline %+v", declined)
	}
	s.json(http.MethodGet, "/api/assets/char-06/-/versions/1", nil, http.StatusOK, &got)
	if got.Status != "declined" || len(got.Verdicts) != 2 || got.Verdicts[1].Value != "declined" || got.Verdicts[1].Body != "Not this way" {
		t.Errorf("v1 after a decline: %+v", got)
	}
	s.json(http.MethodGet, "/api/assets/char-06", nil, http.StatusOK, &a)
	if a.Status != "declined" || a.Awaiting != 0 || a.AwaitingOwner != 0 {
		t.Errorf("the asset after the decline: %+v", a)
	}
	if got := agent.errorOf(http.MethodPost, path+"verdict", map[string]any{"value": "declined"}, http.StatusForbidden); got != "only the owner can give a verdict" {
		t.Errorf("an agent's decline: %q", got)
	}
}

// An asset with an open imported note lists like any other, by its own
// state: the note counts among its open threads, and the list neither
// filters nor counts imported threads apart.
func TestImportedThreadsListNormally(t *testing.T) {
	s := newTestServer(t)
	agent := s.agent("claude-code")
	v := agent.publishImage("char-06")
	agent.publishImage("char-07")
	a, err := s.st.AssetBySlug(t.Context(), "", "char-06")
	if err != nil {
		t.Fatal(err)
	}
	ver, err := s.st.VersionByNumber(t.Context(), a.ID, v.Number)
	if err != nil {
		t.Fatal(err)
	}
	err = s.st.Write(t.Context(), func(tx *store.Tx) error {
		_, err := tx.ImportThread(store.ImportedThread{AssetID: a.ID, VersionID: ver.ID, Body: "old note", Created: "2026-11-11T22:09:40.449Z"})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	var list []map[string]any
	s.json(http.MethodGet, "/api/assets?imported=1", nil, http.StatusOK, &list)
	i := slices.IndexFunc(list, func(a map[string]any) bool { return a["slug"] == "char-06" })
	if len(list) != 2 || i < 0 || list[i]["open"] != 1.0 {
		t.Fatalf("the assets: %+v, want char-07 and char-06 with its open note", list)
	}
	if _, ok := list[i]["importedOpen"]; ok {
		t.Errorf("char-06's summary counts its imported threads apart: %+v", list[i])
	}
}

func TestOwnerArchivesAnAsset(t *testing.T) {
	s := newTestServer(t)
	agent := s.agent("claude-code")
	// char-06/head is a part of char-06, archived so that the list holds the part alone
	agent.publishImage("char-06")
	s.json(http.MethodPost, "/api/assets/char-06/-/archive", nil, http.StatusOK, nil)
	agent.publishImage("char-06/head")
	s.newThread("char-06/head", map[string]any{"body": "the cap"})
	var inbox api.Inbox
	agent.json(http.MethodGet, "/api/inbox", nil, http.StatusOK, &inbox)
	if len(inbox.Awaiting) != 1 {
		t.Errorf("the owner's thread does not await an agent: %+v", inbox)
	}
	path := "/api/assets/char-06/head/-/archive"
	// the owner's thread is on it: the agent's archive asks the owner
	var asked api.Archived
	agent.json(http.MethodPost, path, nil, http.StatusOK, &asked)
	if asked.Archived || asked.Request == nil || asked.Request.What != "archive char-06/head" {
		t.Errorf("an agent's archive = %+v, want a request", asked)
	}
	if got := s.errorOf(http.MethodPost, "/api/assets/nope/-/archive", nil, http.StatusNotFound); got != "no asset nope" {
		t.Errorf("archiving an unknown asset: %q", got)
	}

	var archived api.Archived
	s.json(http.MethodPost, path, nil, http.StatusOK, &archived)
	if !archived.Archived || archived.Request != nil {
		t.Errorf("archive answered %+v", archived)
	}
	var list []api.AssetSummary
	s.json(http.MethodGet, "/api/assets", nil, http.StatusOK, &list)
	if len(list) != 0 {
		t.Errorf("the asset list after the archive: %+v", list)
	}
	agent.json(http.MethodGet, "/api/inbox", nil, http.StatusOK, &inbox)
	if len(inbox.Awaiting) != 0 {
		t.Errorf("an archived asset's thread still awaits an agent: %+v", inbox)
	}
	var events []api.Event
	s.json(http.MethodGet, "/api/events?asset=char-06/head", nil, http.StatusOK, &events)
	if last := events[len(events)-1]; last.Type != "asset.archived" || last.Actor != "owner" {
		t.Errorf("the last event: %+v", last)
	}
	// archiving it again changes nothing
	s.json(http.MethodPost, path, nil, http.StatusOK, &archived)
	s.json(http.MethodGet, "/api/events?asset=char-06/head", nil, http.StatusOK, &events)
	if events[len(events)-1].Type != "asset.archived" || events[len(events)-2].Type == "asset.archived" {
		t.Errorf("archiving twice: %+v", events)
	}

	// a new version brings it back, as the agent that published it
	agent.publishImage("char-06/head")
	s.json(http.MethodGet, "/api/assets", nil, http.StatusOK, &list)
	if len(list) != 1 || list[0].Slug != "char-06/head" {
		t.Errorf("the asset list after a new version of the archived asset: %+v", list)
	}
	s.json(http.MethodGet, "/api/events?asset=char-06/head", nil, http.StatusOK, &events)
	if !slices.ContainsFunc(events, func(e api.Event) bool { return e.Type == "asset.unarchived" && e.Actor == "claude-code" }) {
		t.Errorf("no asset.unarchived by claude-code after the new version: %+v", events)
	}
}

func Test60ConcurrentRepliesAllKept(t *testing.T) {
	s := newTestServer(t)
	agents := []*testServer{s.agent("claude-code"), s.agent("codex")}
	s.publishImage("char-06")
	root := s.newThread("char-06", map[string]any{"body": "root"})
	// the goroutines report what went wrong, and leave stopping the test to it
	var wg sync.WaitGroup
	for i := range 60 {
		wg.Go(func() {
			if err := agents[i%2].tryJSON(http.MethodPost, "/api/threads/"+root.ID+"/comments", map[string]any{"body": fmt.Sprint("reply ", i)}, http.StatusCreated, nil); err != nil {
				t.Error(err)
			}
		})
	}
	// the owner edits and resolves meanwhile
	for i := range 10 {
		wg.Go(func() {
			if err := s.tryJSON(http.MethodPatch, "/api/comments/"+root.Comments[0].ID, map[string]any{"body": fmt.Sprint("root, edit ", i)}, http.StatusOK, nil); err != nil {
				t.Error(err)
				return
			}
			if err := s.tryJSON(http.MethodPatch, "/api/threads/"+root.ID, map[string]any{"resolved": true}, http.StatusOK, nil); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if t.Failed() {
		t.FailNow()
	}
	comments := s.threads("char-06")[0].Comments
	var bodies []string
	for _, c := range comments[1:] {
		bodies = append(bodies, c.Body)
	}
	slices.Sort(bodies)
	var want []string
	for i := range 60 {
		want = append(want, fmt.Sprint("reply ", i))
	}
	slices.Sort(want)
	if !slices.Equal(bodies, want) || !strings.HasPrefix(comments[0].Body, "root, edit ") {
		t.Errorf("%d replies kept, want all 60; the root is %q", len(bodies), comments[0].Body)
	}
}

func TestRetriedCommentWithSameClientIDIsOne(t *testing.T) {
	s := newTestServer(t)
	s.publishImage("char-06")
	first := s.newThread("char-06", map[string]any{"body": "too yellow", "clientId": "page-1"})
	again := s.newThread("char-06", map[string]any{"body": "too yellow", "clientId": "page-1"})
	if again.ID != first.ID {
		t.Errorf("a retried thread is %s, want %s", again.ID, first.ID)
	}
	c1 := s.newReply(first.ID, map[string]any{"body": "and the cap", "clientId": "page-2"})
	c2 := s.newReply(first.ID, map[string]any{"body": "and the cap", "clientId": "page-2"})
	if c2.ID != c1.ID {
		t.Errorf("a retried reply is %s, want %s", c2.ID, c1.ID)
	}
	if threads := s.threads("char-06"); len(threads) != 1 || len(threads[0].Comments) != 2 {
		t.Errorf("after the retries: %+v", threads)
	}
}

// A verdict or a pick retried with the same clientId, after the first
// landed and its answer was lost, is the one recorded, with one event.
func TestRetriedVerdictAndPickWithSameClientIDAreOne(t *testing.T) {
	s := newTestServer(t)
	v := s.publishImage("char-06")
	path := "/api/assets/char-06/-/versions/1/"
	var last []api.Event
	s.json(http.MethodGet, "/api/events?asset=char-06", nil, http.StatusOK, &last)
	var first, again api.Verdict
	changes := map[string]any{"value": "changes_requested", "body": "ochre hat", "clientId": "page-v1"}
	s.json(http.MethodPost, path+"verdict", changes, http.StatusCreated, &first)
	s.json(http.MethodPost, path+"verdict", changes, http.StatusCreated, &again)
	if again != first {
		t.Errorf("a retried verdict is %+v, want %+v", again, first)
	}
	var p1, p2 api.Pick
	pick := map[string]any{"file": v.Files[0].ID, "body": "this one", "clientId": "page-p1"}
	s.json(http.MethodPost, path+"pick", pick, http.StatusCreated, &p1)
	s.json(http.MethodPost, path+"pick", pick, http.StatusCreated, &p2)
	if p2 != p1 {
		t.Errorf("a retried pick is %+v, want %+v", p2, p1)
	}
	// another clientId is another verdict
	var other api.Verdict
	s.json(http.MethodPost, path+"verdict", map[string]any{"value": "approved", "clientId": "page-v2"}, http.StatusCreated, &other)
	var got api.VersionDetail
	s.json(http.MethodGet, "/api/assets/char-06/-/versions/1", nil, http.StatusOK, &got)
	if len(got.Verdicts) != 2 || got.Verdicts[0].ID != first.ID || got.Verdicts[1].ID != other.ID || len(got.Picks) != 1 {
		t.Errorf("v1 after the retries: verdicts %+v, picks %+v", got.Verdicts, got.Picks)
	}
	var events []api.Event
	s.json(http.MethodGet, fmt.Sprintf("/api/events?asset=char-06&after=%d", last[len(last)-1].ID), nil, http.StatusOK, &events)
	var types []string
	for _, e := range events {
		types = append(types, e.Type)
	}
	if want := []string{"verdict.added", "pick.added", "verdict.added"}; !slices.Equal(types, want) {
		t.Errorf("the events after the retries: %v, want %v", types, want)
	}
}

func TestSlugWithSlashesRoutes(t *testing.T) {
	s := newTestServer(t)
	s.publishImage("char-06")
	s.publishImage("char-06/head")
	s.publishImage("char-06/head")
	s.newThread("char-06/head", map[string]any{"body": "on the head"})
	var head, hero api.AssetDetail
	s.json(http.MethodGet, "/api/assets/char-06/head", nil, http.StatusOK, &head)
	s.json(http.MethodGet, "/api/assets/char-06", nil, http.StatusOK, &hero)
	if head.Slug != "char-06/head" || len(head.Versions) != 2 || head.Open != 1 || hero.Slug != "char-06" || len(hero.Versions) != 1 || hero.Open != 0 {
		t.Errorf("char-06/head = %+v\nchar-06 = %+v", head, hero)
	}
	var v api.VersionDetail
	s.json(http.MethodGet, "/api/assets/char-06/head/-/versions/2", nil, http.StatusOK, &v)
	if v.Number != 2 {
		t.Errorf("v2 of char-06/head = %+v", v)
	}
	if got := s.threads("char-06/head"); len(got) != 1 || got[0].Version != 2 {
		t.Errorf("threads of char-06/head: %+v", got)
	}
	for path, want := range map[string]int{
		"/api/assets/char-06/head/-/nope":        http.StatusNotFound,
		"/api/assets/char-06/head/-/versions/x":  http.StatusBadRequest,
		"/api/assets/char-06/head/-/versions/3":  http.StatusNotFound,
		"/api/assets/char-06/nope":               http.StatusNotFound,
		"/api/assets/char-06/head/-/versions/02": http.StatusBadRequest,
	} {
		if res, body := s.do(http.MethodGet, path, nil); res.StatusCode != want {
			t.Errorf("GET %s: %d %s, want %d", path, res.StatusCode, body, want)
		}
	}
	var promoted api.VersionBrief
	draft := map[string]any{"draft": true, "files": []map[string]string{{"hash": v.Files[0].Hash, "role": "image", "name": "image.png"}}}
	s.json(http.MethodPost, "/api/assets/char-06/head/-/versions", draft, http.StatusCreated, nil)
	s.json(http.MethodPost, "/api/assets/char-06/head/-/versions/3/promote", nil, http.StatusOK, &promoted)
	if promoted.Number != 3 || promoted.Draft {
		t.Errorf("promoted %+v", promoted)
	}
}

func TestErrorsAreAnsweredByKind(t *testing.T) {
	s := newTestServer(t)
	s.publishImage("char-06")
	if got := s.errorOf(http.MethodPost, "/api/assets", map[string]any{"slug": "char-06", "kind": "model"}, http.StatusConflict); got != "that slug is taken by an image asset" {
		t.Errorf("a slug of another kind: %q", got)
	}
	var a api.AssetSummary
	s.json(http.MethodPost, "/api/assets", map[string]any{"slug": "char-06", "kind": "image"}, http.StatusOK, &a)
	s.json(http.MethodPost, "/api/assets", map[string]any{"slug": "plan", "kind": "text", "name": "Plan", "description": "the plan", "project": testenv.Abs("/r/.git")}, http.StatusOK, &a)
	if a.Slug != "plan" || a.Name != "Plan" || a.Project != testenv.Abs("/r/.git") || a.Repo != "" || a.Latest != nil {
		t.Errorf("a new asset: %+v", a)
	}
	if got := s.errorOf(http.MethodPost, "/api/assets", map[string]any{"slug": "Plan 2", "kind": "text"}, http.StatusBadRequest); !strings.HasPrefix(got, `slug "Plan 2"`) {
		t.Errorf("a bad slug: %q", got)
	}

	// a failure of the server says nothing of its files or database
	s.st.Close()
	res, body := s.do(http.MethodGet, "/api/assets", nil)
	if res.StatusCode != http.StatusInternalServerError || string(body) != `{"error":"the Spiffa server failed; its log says why (spiffa status shows where)"}` {
		t.Errorf("a closed database: %d %s", res.StatusCode, body)
	}
	if logged := s.log.String(); !strings.Contains(logged, `GET "/api/assets": `) || !strings.Contains(logged, "closed") {
		t.Errorf("the log says %q", logged)
	}
}

// The API answers each kind of failure (service.Failure) with its status
// and the message MCP answers the same error with. A socket asked for while
// the server stops is a 503 that says so, and is not logged as a failure.
func TestFailuresAnswerWithTheirKindsStatus(t *testing.T) {
	for name, c := range map[string]struct {
		err    error
		status int
	}{
		"a refusal":             {fmt.Errorf("x: %w", store.ErrInvalid), http.StatusBadRequest},
		"nothing there":         {fmt.Errorf("x: %w", store.ErrNotFound), http.StatusNotFound},
		"a clash":               {fmt.Errorf("x: %w", store.ErrConflict), http.StatusConflict},
		"not the owner":         {fmt.Errorf("x: %w", service.ErrForbidden), http.StatusForbidden},
		"no one Spiffa knows":   {fmt.Errorf("x: %w", service.ErrUnauthorized), http.StatusUnauthorized},
		"a body over 2 MB":      {service.OverLimit("body too large", &http.MaxBytesError{Limit: 2 << 20}), http.StatusRequestEntityTooLarge},
		"the server stops":      {fmt.Errorf("waiting for feedback: %w", hub.ErrClosed), http.StatusServiceUnavailable},
		"a read over its bound": {fmt.Errorf("x: %w", service.ErrTimedOut), http.StatusGatewayTimeout},
		"the database fails":    {fmt.Errorf("reading /home/u/.spiffa/spiffa.db: %w", errors.New("disk I/O error")), http.StatusInternalServerError},
	} {
		_, want := service.Failure(c.err)
		if status, msg := statusOf(c.err); status != c.status || msg != want {
			t.Errorf("%s: %d %q, want %d %q", name, status, msg, c.status, want)
		}
	}
	if status, msg := statusOf(badRequest("a route's own refusal")); status != http.StatusBadRequest || msg != "a route's own refusal" {
		t.Errorf("a route's own refusal: %d %q", status, msg)
	}

	s := newTestServer(t)
	s.srv.closeSockets(t.Context())
	if got := s.errorOf(http.MethodGet, "/api/ws", nil, http.StatusServiceUnavailable); got != "the Spiffa server is stopping: try again in a moment" {
		t.Errorf("a socket as the server stops: %q", got)
	}
	if logged := s.log.String(); strings.Contains(logged, "/api/ws") {
		t.Errorf("a stopping server logged %q", logged)
	}
}

func TestBlobsUploadAndServe(t *testing.T) {
	s := newTestServer(t)
	png := "\x89PNG\r\n\x1a\nsome png"
	var b api.Blob
	s.json(http.MethodPost, "/api/blobs?name=front.png", png, http.StatusCreated, &b)
	if b.MIME != "image/png" || b.Size != int64(len(png)) || len(b.Hash) != 64 {
		t.Fatalf("upload %+v", b)
	}
	res, body := s.do(http.MethodGet, "/api/blobs/"+b.Hash+"?name=Front%20view.png", nil)
	h := res.Header
	if res.StatusCode != http.StatusOK || string(body) != png || h.Get("Content-Type") != "image/png" ||
		h.Get("Cache-Control") != "private, max-age=31536000, immutable" || h.Get("X-Content-Type-Options") != "nosniff" ||
		!slices.Contains(h.Values("Content-Security-Policy"), "sandbox") || !slices.Contains(h.Values("Content-Security-Policy"), "frame-ancestors 'none'") ||
		h.Get("Content-Disposition") != "inline; filename*=UTF-8''Front%20view.png" {
		t.Errorf("GET the blob: %d %q %v", res.StatusCode, body, h)
	}
	if got := s.errorOf(http.MethodGet, "/api/blobs/"+strings.Repeat("0", 64), nil, http.StatusNotFound); !strings.HasPrefix(got, "no blob ") {
		t.Errorf("an unknown blob: %q", got)
	}
	// more than 50 MB is refused, and nothing is stored
	big := io.MultiReader(strings.NewReader(png), bytes.NewReader(make([]byte, 50<<20)))
	if got := s.errorOf(http.MethodPost, "/api/blobs?name=big.png", big, http.StatusRequestEntityTooLarge); got != "the file is over 50 MB" {
		t.Errorf("a file over 50 MB: %q", got)
	}
}

func TestCodeReviewRoutes(t *testing.T) {
	s := newTestServer(t)
	r := featRepo(t)
	r.Git("checkout", "-q", "-b", "feat-2")
	r.Commit("b.txt", "b\n", "b")
	first := s.openCode(r.Dir, item("main", "feat"), item("feat", "feat-2"))
	if first.Slug != "repo/feat" || first.Name != "feat → feat-2" || first.URL != "http://127.0.0.1:7720/p/repo/a/repo/feat" || first.Latest.Number != 1 ||
		first.Repo != r.Dir || first.Project != filepath.Join(r.Dir, ".git") {
		t.Errorf("open: %+v", first)
	}
	// opened again with a title, the review takes it as its name
	var again api.AssetSummary
	s.json(http.MethodPost, "/api/code", map[string]any{"repo": r.Dir + "/.", "title": "Stack", "items": []map[string]string{item("main", "feat"), item("feat", "feat-2")}}, http.StatusOK, &again)
	if again.Slug != first.Slug || again.Name != "Stack" {
		t.Errorf("opened again as %+v, want %s named Stack", again, first.Slug)
	}
	s.json(http.MethodPost, "/api/code", map[string]any{"repo": r.Dir, "items": []map[string]string{item("main", "feat"), item("feat", "feat-2")}}, http.StatusOK, &again)
	if again.Name != "Stack" {
		t.Errorf("opened again without a title as %+v, want the name Stack", again)
	}
	var renamed []api.Event
	s.json(http.MethodGet, "/api/events?asset="+first.Slug, nil, http.StatusOK, &renamed)
	if n := slices.IndexFunc(renamed, func(e api.Event) bool { return e.Type == "asset.renamed" }); n < 0 {
		t.Errorf("no asset.renamed in %+v", renamed)
	}
	for _, tt := range []struct {
		body any
		want string
	}{
		{map[string]any{"repo": r.Dir}, "repo and items required"},
		{map[string]any{"repo": r.Dir, "items": []any{map[string]any{"base": "main"}}}, "each item needs base and head"},
		{map[string]any{"repo": r.Dir, "items": []any{item("main", "-x")}}, "not a ref: -x"},
		{map[string]any{"repo": r.Dir, "items": []any{item("main", "nope")}}, "unknown ref in " + r.Dir + ": nope"},
	} {
		if got := s.errorOf(http.MethodPost, "/api/code", tt.body, http.StatusBadRequest); got != tt.want {
			t.Errorf("%v: %q, want %q", tt.body, got, tt.want)
		}
	}

	diff := "/api/assets/" + first.Slug + "/-/versions/1/diff"
	_, body := s.do(http.MethodGet, diff+"?item=1", nil)
	var plain map[string]json.RawMessage
	if err := json.Unmarshal(body, &plain); err != nil || len(plain) != 4 || string(plain["tooBig"]) != "[]" || !strings.Contains(string(plain["diff"]), "+b") ||
		!jsonEqual(t, string(plain["commits"]), `[{"sha":"`+r.Git("rev-parse", "--short", "feat-2")+`","subject":"b"}]`) {
		t.Errorf("the diff of item 1 = %s", body)
	}
	var d api.Diff
	s.json(http.MethodGet, diff, nil, http.StatusOK, &d)
	if d.SHA != r.Git("rev-parse", "--short", "feat") || !strings.Contains(d.Diff, "+two") || len(d.Commits) != 1 || d.Commits[0].Subject != "two" {
		t.Errorf("the diff of item 0 = %+v", d)
	}
	var c api.Comparison
	s.json(http.MethodGet, diff+"?item=0&from=main", nil, http.StatusOK, &c)
	if c.From != r.Git("rev-parse", "main") || len(c.Commits) != 1 || !c.Ancestor {
		t.Errorf("compare from main: %+v", c)
	}
	for q, want := range map[string]string{
		"?item=2":                "no such item",
		"?from=feat~1":           "no commit feat~1 in this repository",
		"?from=main&to=feat@{1}": "no commit feat@{1} in this repository",
		"?from=v2":               "no version v2 of repo/feat",
		"?item=x":                "item must be a whole number of at least 0",
		"?item=-1":               "item must be a whole number of at least 0",
		"?item=+1":               "item must be a whole number of at least 0",
		"?item=01":               "item must be a whole number of at least 0",
		"?from=main&to=--all":    "no commit --all in this repository",
		"?from=nope":             "no commit nope in this repository",
	} {
		status := http.StatusBadRequest
		if strings.HasPrefix(want, "no such item") {
			status = http.StatusNotFound
		}
		if got := s.errorOf(http.MethodGet, diff+q, nil, status); got != want {
			t.Errorf("%s: %q, want %q", q, got, want)
		}
	}
	if got := s.errorOf(http.MethodGet, "/api/assets/"+first.Slug+"/-/versions/2/diff", nil, http.StatusNotFound); got != "no v2 of repo/feat" {
		t.Errorf("an unknown version: %q", got)
	}

	// a commit on the branch is the next version once the review is read
	r.Commit("c.txt", "c\n", "add c")
	var a api.AssetDetail
	s.json(http.MethodGet, "/api/assets/"+first.Slug, nil, http.StatusOK, &a)
	if a.Latest.Number != 2 || a.Latest.Note != "add c" {
		t.Errorf("after a commit: %+v", a.Latest)
	}
	var list []api.AssetSummary
	s.json(http.MethodGet, "/api/assets?kind=code&project="+r.Dir+"/.git", nil, http.StatusOK, &list)
	if len(list) != 1 || list[0].Slug != first.Slug {
		t.Errorf("the code assets of the repository: %+v", list)
	}
	list = nil
	s.json(http.MethodGet, "/api/assets?sort=active&repo="+url.QueryEscape(r.Dir), nil, http.StatusOK, &list)
	if len(list) != 1 || list[0].Slug != first.Slug {
		t.Errorf("the code reviews of the checkout: %+v", list)
	}
	// the checkout's folder in any form: through a symlink, unclean
	link := filepath.Join(t.TempDir(), "link")
	if err := links.Dir(r.Dir, link); err != nil {
		t.Fatal(err)
	}
	for _, repo := range []string{link, link + "/", r.Dir + "/", r.Dir + "/.", r.Dir + "/sub/..", filepath.Dir(r.Dir) + "//" + filepath.Base(r.Dir)} {
		list = nil
		s.json(http.MethodGet, "/api/assets?sort=active&repo="+url.QueryEscape(repo), nil, http.StatusOK, &list)
		if len(list) != 1 || list[0].Slug != first.Slug {
			t.Errorf("the code reviews of %s: %+v", repo, list)
		}
	}
	if got := s.errorOf(http.MethodGet, "/api/assets?repo=repo", nil, http.StatusBadRequest); got != `repo "repo": give the checkout's absolute folder` {
		t.Errorf("a relative repo: %q", got)
	}

	// every version's commits in one answer, newest first
	var versions []api.CodeVersion
	s.json(http.MethodGet, "/api/assets/"+first.Slug+"/-/commits", nil, http.StatusOK, &versions)
	if len(versions) != 2 || versions[0].Version != 2 || versions[1].Version != 1 || len(versions[0].Commits) != 2 ||
		versions[0].Commits[1].HeadSHA != r.Git("rev-parse", "feat-2") || versions[1].Commits[1].HeadSHA == versions[0].Commits[1].HeadSHA {
		t.Errorf("the commits of the versions: %+v", versions)
	}
	// a code thread is on an item of the review
	if got := s.errorOf(http.MethodPost, "/api/assets/"+first.Slug+"/-/threads", map[string]any{"anchor": map[string]any{"kind": "code", "item": 5}, "body": "where?"}, http.StatusBadRequest); got != "unknown item" {
		t.Errorf("a thread on item 5 of 2: %q", got)
	}
	if got := s.errorOf(http.MethodGet, "/api/assets?sort=name", nil, http.StatusBadRequest); got != "sort: give active, or leave it out" {
		t.Errorf("an unknown sort: %q", got)
	}
}

func TestLinksDraftsEventsAndInbox(t *testing.T) {
	s := newTestServer(t)
	agent := s.agent("claude-code")
	agent.publishImage("char-06")
	agent.publishImage("plan")

	var l api.Link
	s.json(http.MethodPost, "/api/links", map[string]any{"from": "char-06", "fromVersion": 1, "to": "plan", "type": "implements", "note": "the plan"}, http.StatusCreated, &l)
	if l.From != "char-06" || l.FromVersion != 1 || l.To != "plan" || l.Type != "implements" {
		t.Errorf("link %+v", l)
	}
	var a api.AssetDetail
	s.json(http.MethodGet, "/api/assets/plan", nil, http.StatusOK, &a)
	if len(a.Links) != 1 || a.Links[0].ID != l.ID {
		t.Errorf("plan's links %+v", a.Links)
	}
	s.json(http.MethodDelete, "/api/links/"+itoa(l.ID), nil, http.StatusOK, nil)
	s.errorOf(http.MethodDelete, "/api/links/"+itoa(l.ID), nil, http.StatusNotFound)

	var saved struct{ Updated string }
	s.json(http.MethodPut, "/api/drafts/new:char-06/1:image", map[string]any{"asset": "char-06", "version": 1, "anchor": map[string]any{"kind": "image", "x": 0.1, "y": 0.2}, "body": "the c"}, http.StatusOK, &saved)
	var drafts []api.Draft
	s.json(http.MethodGet, "/api/drafts?asset=char-06", nil, http.StatusOK, &drafts)
	if len(drafts) != 1 || drafts[0].Key != "new:char-06/1:image" || drafts[0].Version != 1 || drafts[0].Asset != "char-06" || drafts[0].Body != "the c" ||
		saved.Updated == "" || drafts[0].Updated != saved.Updated {
		t.Errorf("drafts %+v, saved at %q", drafts, saved.Updated)
	}
	// the delete of the draft as it was at another time leaves it
	s.json(http.MethodDelete, "/api/drafts/new:char-06/1:image?updated=2026-01-01T00:00:00.000Z", nil, http.StatusOK, nil)
	s.json(http.MethodGet, "/api/drafts", nil, http.StatusOK, &drafts)
	if len(drafts) != 1 {
		t.Errorf("drafts after the delete of an older one: %+v", drafts)
	}
	s.json(http.MethodDelete, "/api/drafts/new:char-06/1:image?updated="+saved.Updated, nil, http.StatusOK, nil)
	s.json(http.MethodGet, "/api/drafts", nil, http.StatusOK, &drafts)
	if len(drafts) != 0 {
		t.Errorf("drafts after the delete: %+v", drafts)
	}

	var brief api.Brief
	agent.json(http.MethodGet, "/api/inbox?brief=1&session=s1", nil, http.StatusOK, &brief)
	if brief.Brief != "" {
		t.Errorf("an inbox with nothing: %q", brief.Brief)
	}
	th := s.newThread("char-06", map[string]any{"body": "too yellow"})
	var inbox api.Inbox
	agent.json(http.MethodGet, "/api/inbox?session=s1&project=", nil, http.StatusOK, &inbox)
	if len(inbox.Awaiting) != 1 || inbox.Awaiting[0] != (api.InboxAsset{Asset: "char-06", Threads: 1, New: 1}) || inbox.NewSince != 1 {
		t.Errorf("inbox %+v", inbox)
	}
	agent.json(http.MethodGet, "/api/inbox?brief=1&session=s2", nil, http.StatusOK, &brief)
	if !strings.HasPrefix(brief.Brief, "Spiffa: 1 thread awaits") {
		t.Errorf("brief %q", brief.Brief)
	}

	var events []api.Event
	s.json(http.MethodGet, "/api/events?after=0&asset=char-06", nil, http.StatusOK, &events)
	if last := events[len(events)-1]; last.Type != "thread.created" || last.Asset != "char-06" || last.Version != 1 || last.Thread != th.ID || last.Comment != th.Comments[0].ID {
		t.Errorf("the last event %+v", last)
	}
	for _, q := range []string{"?after=x", "?after=-1", "?newest=2", "?newest=1&after=3"} {
		s.errorOf(http.MethodGet, "/api/events"+q, nil, http.StatusBadRequest)
	}

	// where a client that has seen no event starts: the newest in scope
	var all, newest []api.Event
	s.json(http.MethodGet, "/api/events?after=0", nil, http.StatusOK, &all)
	s.json(http.MethodGet, "/api/events?newest=1", nil, http.StatusOK, &newest)
	if len(newest) != 1 || newest[0] != all[len(all)-1] {
		t.Errorf("the newest event %+v, want %+v", newest, all[len(all)-1])
	}
	var plan []api.Event
	s.json(http.MethodGet, "/api/events?after=0&asset=plan", nil, http.StatusOK, &plan)
	s.json(http.MethodGet, "/api/events?newest=1&asset=plan", nil, http.StatusOK, &newest)
	if len(newest) != 1 || newest[0] != plan[len(plan)-1] || newest[0] == all[len(all)-1] {
		t.Errorf("plan's newest event %+v, want %+v", newest, plan[len(plan)-1])
	}
	if res, body := newTestServer(t).do(http.MethodGet, "/api/events?newest=1", nil); res.StatusCode != http.StatusOK || string(body) != "[]" {
		t.Errorf("the newest event of an empty log: %d %q", res.StatusCode, body)
	}
}

// The API's JSON answers are gzip-compressed for a client that accepts it,
// as the page on a remote device does; blobs go as they are stored, whatever
// their type, and a socket still opens.
func TestAPIAnswersAreCompressedButBlobsAreNot(t *testing.T) {
	s := newTestServer(t)
	s.publishImage("char-06")
	get := func(path string, gzipped bool) (*http.Response, []byte) {
		t.Helper()
		req := newRequest(t, http.MethodGet, s.ts.URL+path, nil)
		req.Host = s.cfg.HostPort()
		if gzipped {
			// set by hand, so the client leaves the answer as it came
			req.Header.Set("Accept-Encoding", "gzip")
		}
		return s.send(req)
	}

	res, body := get("/api/assets", true)
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Encoding") != "gzip" || !slices.Contains(res.Header.Values("Vary"), "Accept-Encoding") {
		t.Fatalf("GET /api/assets accepting gzip: %d %v", res.StatusCode, res.Header)
	}
	zr, err := gzip.NewReader(bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	plain, err := io.ReadAll(zr)
	var list []api.AssetSummary
	if err != nil || json.Unmarshal(plain, &list) != nil || len(list) != 1 || list[0].Slug != "char-06" {
		t.Errorf("the gzipped answer reads %q, %v", plain, err)
	}
	if res, body := get("/api/assets", false); res.Header.Get("Content-Encoding") != "" || !json.Valid(body) {
		t.Errorf("GET /api/assets not accepting gzip: %v %q", res.Header, body)
	}
	if res, body := get("/api/assets/nope", true); res.StatusCode != http.StatusNotFound || res.Header.Get("Content-Encoding") != "gzip" || len(body) == 0 {
		t.Errorf("a refusal accepting gzip: %d %v", res.StatusCode, res.Header)
	}

	notes := `{"notes": "` + strings.Repeat("the cap is ochre. ", 200) + `"}`
	var b api.Blob
	s.json(http.MethodPost, "/api/blobs?name=notes.json", notes, http.StatusCreated, &b)
	res, body = get("/api/blobs/"+b.Hash+"?name=notes.json", true)
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Encoding") != "" || string(body) != notes ||
		res.Header.Get("Content-Type") != "application/json" {
		t.Errorf("a JSON blob accepting gzip: %d %v, %d bytes", res.StatusCode, res.Header, len(body))
	}

	c := s.dialWS("", &websocket.DialOptions{HTTPHeader: http.Header{"Accept-Encoding": {"gzip"}}})
	c.Close(websocket.StatusNormalClosure, "")
}

// A route under an asset reads its slug in the project the query project
// names; with none, a slug two projects have is a conflict that names both.
func TestAssetRoutesTakeTheProject(t *testing.T) {
	s := newTestServer(t)
	one, two := gittest.New(t), gittest.New(t)
	for _, r := range []*gittest.Repo{one, two} {
		path := filepath.Join(t.TempDir(), "image.png")
		if err := os.WriteFile(path, []byte("png of "+r.Dir), 0o644); err != nil {
			t.Fatal(err)
		}
		body := map[string]any{"kind": "image", "note": "from " + r.Dir, "files": []map[string]string{{"path": path, "role": "image"}}}
		s.json(http.MethodPost, "/api/assets/a/-/versions?project="+url.QueryEscape(r.Dir), body, http.StatusCreated, nil)
	}
	p1, err := s.st.Project(t.Context(), filepath.Join(one.Dir, ".git"))
	if err != nil {
		t.Fatal(err)
	}
	p2, err := s.st.Project(t.Context(), filepath.Join(two.Dir, ".git"))
	if err != nil {
		t.Fatal(err)
	}
	var v api.VersionDetail
	s.json(http.MethodGet, "/api/assets/a/-/versions/1?project="+p1.Handle, nil, http.StatusOK, &v)
	if v.Note != "from "+one.Dir {
		t.Errorf("v1 of a in %s: %q, want the first project's", p1.Handle, v.Note)
	}
	got := s.errorOf(http.MethodGet, "/api/assets/a/-/versions/1", nil, http.StatusConflict)
	if !strings.Contains(got, p1.Handle+", "+p2.Handle) {
		t.Errorf("v1 of a with no project: %q, want a conflict naming %s and %s", got, p1.Handle, p2.Handle)
	}
}
