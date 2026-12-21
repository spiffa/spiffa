package server

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/spiffa/spiffa/internal/api"
)

func TestANewThreadKeepsTheVersionOnScreen(t *testing.T) {
	s := newTestServer(t)
	r := featRepo(t)
	sum := s.openCode(r.Dir, item("main", "feat"))
	anchor := map[string]any{"kind": "code", "item": 0, "file": "a.txt", "side": "new", "line": 2, "code": "two"}
	r.Commit("b.txt", "b\n", "add b")
	// the page showed v1 when the comment was written
	on1 := s.newThread(sum.Slug, map[string]any{"version": 1, "anchor": anchor, "body": "why two?"})
	// a thread that names no version is on the head now, which becomes v2
	now := s.newThread(sum.Slug, map[string]any{"body": "and in general?"})
	if on1.Version != 1 || now.Version != 2 {
		t.Errorf("threads on v%d and v%d, want v1 and v2", on1.Version, now.Version)
	}
	if !jsonEqual(t, string(on1.Anchor), `{"kind":"code","item":0,"file":"a.txt","side":"new","line":2,"code":"two"}`) || string(now.Anchor) != "null" {
		t.Errorf("anchors %s and %s", on1.Anchor, now.Anchor)
	}
	reply := s.newReply(on1.ID, map[string]any{"body": "because"})
	if got := s.threads(sum.Slug)[0]; got.Version != 1 || len(got.Comments) != 2 || got.Comments[1].ID != reply.ID || reply.Thread != on1.ID {
		t.Errorf("a reply moved its thread: %+v", got)
	}
}

func TestACommentNeedsBodyAndAKnownVersionAndThread(t *testing.T) {
	s := newTestServer(t)
	s.publishImage("char-06")
	path := "/api/assets/char-06/-/threads"
	for _, tt := range []struct {
		body   map[string]any
		status int
		want   string
	}{
		{map[string]any{}, http.StatusBadRequest, "text required"},
		{map[string]any{"body": " \n\t"}, http.StatusBadRequest, "text required"},
		{map[string]any{"body": 5}, http.StatusBadRequest, "body field body is not a string"},
		{map[string]any{"body": "x", "version": 2}, http.StatusNotFound, "no v2 of char-06"},
		{map[string]any{"body": "x", "version": 0.5}, http.StatusBadRequest, "body field version is not a whole number"},
		{map[string]any{"body": "x", "fileRole": "Front"}, http.StatusBadRequest, `file role "Front": Spiffa does not know it`},
	} {
		if got := s.errorOf(http.MethodPost, path, tt.body, tt.status); got != tt.want {
			t.Errorf("%v: %q, want %q", tt.body, got, tt.want)
		}
	}
	if got := s.errorOf(http.MethodPost, "/api/assets/nope/-/threads", map[string]any{"body": "x"}, http.StatusNotFound); got != "no asset nope" {
		t.Errorf("unknown asset: %q", got)
	}
	if got := s.errorOf(http.MethodPost, "/api/threads/ffffffff/comments", map[string]any{"body": "x"}, http.StatusNotFound); got != "no thread ffffffff" {
		t.Errorf("unknown thread: %q", got)
	}
	if got := s.errorOf(http.MethodPatch, "/api/threads/fff", map[string]any{"resolved": true}, http.StatusBadRequest); got != `id "fff" is too short: give at least 4 characters` {
		t.Errorf("a short id: %q", got)
	}
	if got := s.errorOf(http.MethodDelete, "/api/comments/ffffffff", nil, http.StatusNotFound); got != "no comment ffffffff" {
		t.Errorf("unknown comment: %q", got)
	}
	if got := s.errorOf(http.MethodPatch, "/api/threads/"+s.newThread("char-06", map[string]any{"body": "x"}).ID, map[string]any{}, http.StatusBadRequest); got != "resolved required" {
		t.Errorf("a change of nothing: %q", got)
	}
}

func TestThreadsResolveReopenAndDelete(t *testing.T) {
	s := newTestServer(t)
	agent := s.agent("claude-code")
	s.publishImage("char-06")
	root := s.newThread("char-06", map[string]any{"fileRole": "image", "anchor": map[string]any{"kind": "image", "name": "image.png", "point": []float64{0.5, 0.5}},
		"body": "why?"})
	answer := agent.newReply(root.ID[:8], map[string]any{"body": "because", "resolve": true, "fixedIn": 1})
	if answer.Author != "Claude Code" || answer.AuthorKind != "agent" || answer.Thread != root.ID {
		t.Errorf("the agent's answer %+v", answer)
	}
	got := s.threads("char-06")[0]
	if got.Status != "resolved" || got.ResolvedIn != 1 || got.AwaitingAgent || got.FileRole != "image" {
		t.Errorf("after an answer that resolves: %+v", got)
	}
	var sum api.AssetDetail
	s.json(http.MethodGet, "/api/assets/char-06", nil, http.StatusOK, &sum)
	if sum.Open != 0 {
		t.Errorf("%d open threads, want 0", sum.Open)
	}
	// a new reply reopens it
	s.newReply(root.ID, map[string]any{"body": "not yet"})
	if got := s.threads("char-06")[0]; got.Status != "open" || got.ResolvedIn != 0 || !got.AwaitingAgent {
		t.Errorf("a reply did not reopen the thread: %+v", got)
	}
	var th api.Thread
	s.json(http.MethodPatch, "/api/threads/"+root.ID, map[string]any{"resolved": true}, http.StatusOK, &th)
	if th.Status != "resolved" || th.ResolvedIn != 0 {
		t.Errorf("PATCH resolved: %+v", th)
	}
	if got := s.errorOf(http.MethodPatch, "/api/threads/"+root.ID, map[string]any{"resolved": true, "fixedIn": 9}, http.StatusBadRequest); got != "no v9 of char-06" {
		t.Errorf("fixed in a version that does not exist: %q", got)
	}
	s.json(http.MethodPatch, "/api/threads/"+root.ID, map[string]any{"resolved": false}, http.StatusOK, &th)
	if th.Status != "open" {
		t.Errorf("PATCH reopen: %+v", th)
	}

	var edited api.Comment
	s.json(http.MethodPatch, "/api/comments/"+root.Comments[0].ID[:8], map[string]any{"body": "why, really?"}, http.StatusOK, &edited)
	if edited.Body != "why, really?" || edited.Edited == "" {
		t.Errorf("an edit: %+v", edited)
	}
	s.json(http.MethodDelete, "/api/comments/"+answer.ID, nil, http.StatusOK, nil)
	if got := s.threads("char-06")[0].Comments; len(got) != 2 || slices.ContainsFunc(got, func(c api.Comment) bool { return c.ID == answer.ID }) {
		t.Errorf("after deleting the answer: %+v", got)
	}
	s.json(http.MethodDelete, "/api/threads/"+root.ID[:8], nil, http.StatusOK, nil)
	if got := s.threads("char-06"); len(got) != 0 {
		t.Errorf("deleting a thread left %+v", got)
	}
}

func TestThreadsQuery(t *testing.T) {
	s := newTestServer(t)
	s.publishImage("char-06")
	one := s.newThread("char-06", map[string]any{"body": "one"})
	s.publishImage("char-06")
	two := s.newThread("char-06", map[string]any{"body": "two"})
	s.json(http.MethodPatch, "/api/threads/"+one.ID, map[string]any{"resolved": true}, http.StatusOK, nil)
	var events []api.Event
	s.json(http.MethodGet, "/api/events?asset=char-06", nil, http.StatusOK, &events)
	since := events[len(events)-1].ID
	s.newReply(two.ID, map[string]any{"body": "more"})
	for query, want := range map[string][]string{
		"":                      {one.ID, two.ID},
		"?version=1":            {one.ID},
		"?status=open":          {two.ID},
		"?status=resolved":      {one.ID},
		"?since=" + itoa(since): {two.ID},
		"?on=2":                 {one.ID, two.ID},
	} {
		var got []api.Thread
		s.json(http.MethodGet, "/api/assets/char-06/-/threads"+query, nil, http.StatusOK, &got)
		var ids []string
		for _, th := range got {
			ids = append(ids, th.ID)
		}
		if !slices.Equal(ids, want) {
			t.Errorf("threads%s = %v, want %v", query, ids, want)
		}
	}
	// a version on screen places each thread on it: a general comment has
	// no spot to place
	for query, want := range map[string]string{"": "", "?on=2": "none"} {
		var got []api.Thread
		s.json(http.MethodGet, "/api/assets/char-06/-/threads"+query, nil, http.StatusOK, &got)
		for _, th := range got {
			if th.Placement != want {
				t.Errorf("threads%s: %s placed %q, want %q", query, th.ID, th.Placement, want)
			}
		}
	}
	for _, query := range []string{"?version=x", "?since=-1", "?status=closed", "?on=0"} {
		if got := s.errorOf(http.MethodGet, "/api/assets/char-06/-/threads"+query, nil, http.StatusBadRequest); !strings.Contains(got, strings.SplitN(query[1:], "=", 2)[0]) {
			t.Errorf("threads%s: %q", query, got)
		}
	}
}

// A note's preview answers on its thread: a Screenshot's picture, none for
// a note without one or a camera; an unknown thread is a 404.
func TestAThreadsPreview(t *testing.T) {
	s := newTestServer(t)
	s.publishImage("char-06")
	var shot api.Blob
	s.json(http.MethodPost, "/api/blobs?name=shot.png", "png", http.StatusCreated, &shot)
	marked := s.newThread("char-06", map[string]any{"body": "here", "attachments": []map[string]any{{"hash": shot.Hash, "role": "screenshot"}}})
	general := s.newThread("char-06", map[string]any{"body": "and in general?"})
	for _, c := range []struct {
		id   string
		want api.Preview
	}{{marked.ID, api.Preview{State: "done", Hash: shot.Hash}}, {general.ID[:6], api.Preview{State: "none"}}} {
		var got api.Preview
		s.json(http.MethodGet, "/api/threads/"+c.id+"/preview", nil, http.StatusOK, &got)
		if got.State != c.want.State || got.Hash != c.want.Hash || got.Look != nil {
			t.Errorf("the preview of %s = %+v, want %+v", c.id, got, c.want)
		}
	}
	if got := s.errorOf(http.MethodGet, "/api/threads/ffffffff/preview", nil, http.StatusNotFound); got != "no thread ffffffff" {
		t.Errorf("an unknown thread's preview: %q", got)
	}
}
