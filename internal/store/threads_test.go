package store

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/files"
)

// openWithVersion opens a store with one asset, char-06, and its v1.
func openWithVersion(t *testing.T) (*Store, Version) {
	t.Helper()
	s := openTest(t)
	a := mustAsset(t, s, Asset{Slug: "char-06", Kind: "model", Name: "Hero 06", Project: "/r/.git"})
	return s, mustVersion(t, s, Version{AssetID: a.ID, AuthorID: "claude-code"})
}

func newThread(t *testing.T, s *Store, v Version, author, body string) Thread {
	t.Helper()
	return must(t, s, func(tx *Tx) (Thread, error) {
		return tx.NewThread(NewThread{AssetID: v.AssetID, VersionID: v.ID, AuthorID: author, Body: body})
	})
}

func reply(t *testing.T, s *Store, threadID, author, body string) Comment {
	t.Helper()
	return must(t, s, func(tx *Tx) (Comment, error) {
		return tx.Reply(NewReply{ThreadID: threadID, AuthorID: author, Body: body})
	})
}

func findThread(t *testing.T, s *Store, id string) Thread {
	t.Helper()
	th, err := s.FindThread(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return th
}

func bodies(cs []Comment) []string {
	var out []string
	for _, c := range cs {
		out = append(out, c.Body)
	}
	return out
}

func TestNewThreadKeepsWhatItIsGiven(t *testing.T) {
	s, v := openWithVersion(t)
	th := must(t, s, func(tx *Tx) (Thread, error) {
		return tx.NewThread(NewThread{AssetID: v.AssetID, VersionID: v.ID, FileRole: "render:front",
			Anchor: []byte(`{"kind":"image","x":0.5,"y":0.25}`), AuthorID: "owner", Body: "The cap is too yellow"})
	})
	if th.ID == "" || th.AssetID != v.AssetID || th.VersionID != v.ID || th.FileRole != "render:front" ||
		string(th.Anchor) != `{"kind":"image","x":0.5,"y":0.25}` || th.Status != "open" || th.CreatedBy != "owner" ||
		th.Created == "" || th.Updated != th.Created || th.Imported || !th.AwaitingAgent || th.AssetSlug != "char-06" || th.Version != 1 {
		t.Fatalf("NewThread = %+v", th)
	}
	if len(th.Comments) != 1 {
		t.Fatalf("comments = %+v, want the root", th.Comments)
	}
	if c := th.Comments[0]; c.ID == "" || c.ID == th.ID || c.ThreadID != th.ID || c.AuthorID != "owner" ||
		c.AuthorKind != "owner" || c.AuthorName != "You" || c.Body != "The cap is too yellow" || c.Created != th.Created ||
		c.Edited != "" || c.Data != nil {
		t.Fatalf("root = %+v", c)
	}
	if got := findThread(t, s, th.ID); got.ID != th.ID || string(got.Anchor) != string(th.Anchor) || len(got.Comments) != 1 {
		t.Fatalf("FindThread = %+v, want %+v", got, th)
	}

	general := must(t, s, func(tx *Tx) (Thread, error) {
		return tx.NewThread(NewThread{AssetID: v.AssetID, VersionID: v.ID, Anchor: []byte("null"), AuthorID: "owner", Body: "Overall good"})
	})
	if general.Anchor != nil || general.FileRole != "" {
		t.Fatalf("a general thread has anchor %s and file role %q, want none", general.Anchor, general.FileRole)
	}
	_, err := write(t, s, func(tx *Tx) (Thread, error) {
		return tx.NewThread(NewThread{AssetID: v.AssetID, VersionID: v.ID, AuthorID: "owner", Body: " \n"})
	})
	if err == nil || err.Error() != "text required" {
		t.Fatalf("a blank thread: %v, want text required", err)
	}

	events, err := s.EventsAfter(t.Context(), 0, Scope{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if e := events[0]; e.Type != "thread.created" || e.ActorID != "owner" || e.AssetID != v.AssetID || e.VersionID != v.ID ||
		e.ThreadID != th.ID || e.CommentID != th.Comments[0].ID {
		t.Fatalf("event = %+v", e)
	}
}

func TestReplyReopensResolvedThread(t *testing.T) {
	s, v := openWithVersion(t)
	th := newThread(t, s, v, "owner", "The cap is too yellow")
	resolved := must(t, s, func(tx *Tx) (Thread, error) { return tx.SetResolved(th.ID, "claude-code", true, 2) })
	if resolved.Status != "resolved" || resolved.ResolvedBy != "claude-code" || resolved.ResolvedAt == "" || resolved.ResolvedIn != 2 {
		t.Fatalf("resolved = %+v", resolved)
	}

	c := reply(t, s, th.ID, "owner", "Still yellow on v2")
	if c.ThreadID != th.ID || c.AuthorKind != "owner" || c.Body != "Still yellow on v2" {
		t.Fatalf("reply = %+v", c)
	}
	got := findThread(t, s, th.ID)
	if got.Status != "open" || got.ResolvedBy != "" || got.ResolvedAt != "" || got.ResolvedIn != 0 || got.Updated != c.Created {
		t.Fatalf("after the reply = %+v, want open with no resolution", got)
	}
	if b := bodies(got.Comments); !slices.Equal(b, []string{"The cap is too yellow", "Still yellow on v2"}) {
		t.Fatalf("comments = %v", b)
	}

	must(t, s, func(tx *Tx) (Thread, error) { return tx.SetResolved(th.ID, "owner", true, 0) })
	reopened := must(t, s, func(tx *Tx) (Thread, error) { return tx.SetResolved(th.ID, "owner", false, 0) })
	if reopened.Status != "open" || reopened.ResolvedBy != "" || reopened.ResolvedAt != "" {
		t.Fatalf("reopened = %+v", reopened)
	}
	want := []string{"thread.created", "thread.resolved", "comment.created", "thread.resolved", "thread.reopened"}
	if got := eventTypes(t, s); !slices.Equal(got, want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
	if _, err := write(t, s, func(tx *Tx) (Thread, error) { return tx.SetResolved("no-such-thread", "owner", true, 0) }); !errors.Is(err, ErrNotFound) {
		t.Fatalf("resolving an unknown thread: %v, want ErrNotFound", err)
	}
}

func TestReplyToReplyIsNotPossible(t *testing.T) {
	s, v := openWithVersion(t)
	th := newThread(t, s, v, "owner", "The cap is too yellow")
	r := reply(t, s, th.ID, "claude-code", "On it")
	for _, id := range []string{r.ID, th.Comments[0].ID, "no-such-thread"} {
		_, err := write(t, s, func(tx *Tx) (Comment, error) { return tx.Reply(NewReply{ThreadID: id, AuthorID: "owner", Body: "x"}) })
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("a reply to %s: %v, want ErrNotFound", id, err)
		}
	}
	if _, err := write(t, s, func(tx *Tx) (Comment, error) {
		return tx.Reply(NewReply{ThreadID: th.ID, AuthorID: "owner", Body: "\t"})
	}); err == nil || err.Error() != "text required" {
		t.Fatalf("a blank reply: %v, want text required", err)
	}
	if n := count(t, s, "comments"); n != 2 {
		t.Fatalf("%d comments, want 2", n)
	}
}

func TestDeleteRootCommentDeletesThread(t *testing.T) {
	s, v := openWithVersion(t)
	th := newThread(t, s, v, "owner", "root")
	r := reply(t, s, th.ID, "claude-code", "reply")
	must(t, s, func(tx *Tx) (Comment, error) { return tx.EditComment(th.Comments[0].ID, "owner", "root, edited") })

	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.DeleteComment(r.ID, "owner") }); err != nil {
		t.Fatal(err)
	}
	if b := bodies(findThread(t, s, th.ID).Comments); !slices.Equal(b, []string{"root, edited"}) {
		t.Fatalf("after deleting the reply: %v, want the root only", b)
	}
	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.DeleteComment(th.Comments[0].ID, "owner") }); err != nil {
		t.Fatal(err)
	}
	if _, err := s.FindThread(t.Context(), th.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("the thread after deleting its root: %v, want ErrNotFound", err)
	}
	for _, table := range []string{"threads", "comments", "comment_edits"} {
		if n := count(t, s, table); n != 0 {
			t.Errorf("%d rows in %s, want 0", n, table)
		}
	}

	other := newThread(t, s, v, "owner", "another")
	reply(t, s, other.ID, "codex", "answer")
	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.DeleteThread(other.ID, "owner") }); err != nil {
		t.Fatal(err)
	}
	if n := count(t, s, "comments"); n != 0 {
		t.Fatalf("%d comments after deleting their thread, want 0", n)
	}
	for name, del := range map[string]func(tx *Tx) error{
		"thread":  func(tx *Tx) error { return tx.DeleteThread(other.ID, "owner") },
		"comment": func(tx *Tx) error { return tx.DeleteComment(r.ID, "owner") },
	} {
		if err := s.Write(t.Context(), del); !errors.Is(err, ErrNotFound) {
			t.Errorf("deleting a deleted %s: %v, want ErrNotFound", name, err)
		}
	}

	want := []string{"thread.created", "comment.created", "comment.edited", "comment.deleted", "thread.deleted",
		"thread.created", "comment.created", "thread.deleted"}
	if got := eventTypes(t, s); !slices.Equal(got, want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
}

func TestEditAndDeleteEventsNameTheActor(t *testing.T) {
	s, v := openWithVersion(t)
	th := newThread(t, s, v, "owner", "root")
	r := reply(t, s, th.ID, "claude-code", "reply")
	must(t, s, func(tx *Tx) (Comment, error) { return tx.EditComment(r.ID, "claude-code", "reply, edited") })
	do := func(fn func(tx *Tx) error) {
		t.Helper()
		if err := s.Write(t.Context(), fn); err != nil {
			t.Fatal(err)
		}
	}
	do(func(tx *Tx) error { return tx.DeleteComment(r.ID, "codex") })
	do(func(tx *Tx) error { return tx.DeleteComment(th.Comments[0].ID, "owner") }) // the root takes the thread
	other := newThread(t, s, v, "owner", "another")
	do(func(tx *Tx) error { return tx.DeleteThread(other.ID, "claude-code") })

	events, err := s.EventsAfter(t.Context(), 0, Scope{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range events {
		got = append(got, e.Type+" by "+e.ActorID)
	}
	want := []string{"thread.created by owner", "comment.created by claude-code", "comment.edited by claude-code",
		"comment.deleted by codex", "thread.deleted by owner", "thread.created by owner", "thread.deleted by claude-code"}
	if !slices.Equal(got, want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
}

func TestPrefixLookupAmbiguous(t *testing.T) {
	s, v := openWithVersion(t)
	for _, id := range []string{"abcd1111-0000-4000-8000-000000000001", "abcd2222-0000-4000-8000-000000000002"} {
		mustExec(t, s, "INSERT INTO threads (id, asset_id, version_id, created_by, created, updated) VALUES (?, ?, ?, 'owner', ?, ?)",
			id, v.AssetID, v.ID, Now(), Now())
	}
	mustExec(t, s, `INSERT INTO comments (id, thread_id, author_id, body, created) VALUES
		('beef1111-0000-4000-8000-000000000001', 'abcd1111-0000-4000-8000-000000000001', 'owner', 'one', ?),
		('beef2222-0000-4000-8000-000000000002', 'abcd2222-0000-4000-8000-000000000002', 'owner', 'two', ?)`, Now(), Now())

	// An ambiguous prefix is an ErrAmbiguous, which is an ErrInvalid too.
	if _, err := s.FindThread(t.Context(), "abcd"); err == nil || err.Error() != "ambiguous id: abcd" || !errors.Is(err, ErrAmbiguous) || !errors.Is(err, ErrInvalid) {
		t.Errorf("FindThread(abcd): %v, want ambiguous id: abcd, an ErrAmbiguous and ErrInvalid", err)
	}
	if _, err := s.FindComment(t.Context(), "beef"); err == nil || err.Error() != "ambiguous id: beef" || !errors.Is(err, ErrAmbiguous) || !errors.Is(err, ErrInvalid) {
		t.Errorf("FindComment(beef): %v, want ambiguous id: beef, an ErrAmbiguous and ErrInvalid", err)
	}
	if th, err := s.FindThread(t.Context(), "abcd2"); err != nil || th.ID != "abcd2222-0000-4000-8000-000000000002" || !slices.Equal(bodies(th.Comments), []string{"two"}) {
		t.Errorf("FindThread(abcd2) = %+v, %v", th, err)
	}
	if c, err := s.FindComment(t.Context(), "beef1111"); err != nil || c.ID != "beef1111-0000-4000-8000-000000000001" || c.Body != "one" || c.AuthorName != "You" {
		t.Errorf("FindComment(beef1111) = %+v, %v", c, err)
	}

	_, err := s.FindThread(t.Context(), "ffff")
	if err == nil || err.Error() != "no thread ffff" || !errors.Is(err, ErrNotFound) {
		t.Errorf("FindThread(ffff): %v, want no thread ffff, an ErrNotFound", err)
	}
	_, err = s.FindComment(t.Context(), "dead")
	if err == nil || err.Error() != "no comment dead" || !errors.Is(err, ErrNotFound) {
		t.Errorf("FindComment(dead): %v, want no comment dead, an ErrNotFound", err)
	}
	for _, short := range []string{"", "a", "abc"} {
		if _, err := s.FindThread(t.Context(), short); err == nil || !strings.Contains(err.Error(), "at least 4 characters") || !errors.Is(err, ErrInvalid) {
			t.Errorf("FindThread(%q): %v, want a too-short ErrInvalid", short, err)
		}
		if _, err := s.FindComment(t.Context(), short); err == nil || !strings.Contains(err.Error(), "at least 4 characters") || !errors.Is(err, ErrInvalid) {
			t.Errorf("FindComment(%q): %v, want a too-short ErrInvalid", short, err)
		}
	}
	if _, err := s.FindComment(t.Context(), "beef%"); !errors.Is(err, ErrNotFound) {
		t.Errorf("FindComment(beef%%): %v, want ErrNotFound: a prefix is not a pattern", err)
	}
}

func TestClientIDMakesNewThreadAndReplyIdempotent(t *testing.T) {
	s, v := openWithVersion(t)
	in := NewThread{AssetID: v.AssetID, VersionID: v.ID, AuthorID: "owner", Body: "The cap is too yellow", ClientID: "page-1"}
	first := must(t, s, func(tx *Tx) (Thread, error) { return tx.NewThread(in) })
	again := must(t, s, func(tx *Tx) (Thread, error) { return tx.NewThread(in) })
	if again.ID != first.ID || len(again.Comments) != 1 || again.Comments[0].ID != first.Comments[0].ID {
		t.Fatalf("the retried thread = %+v, want %+v", again, first)
	}

	c1 := must(t, s, func(tx *Tx) (Comment, error) {
		return tx.Reply(NewReply{ThreadID: first.ID, AuthorID: "owner", Body: "Also the brim", ClientID: "page-2"})
	})
	c2 := must(t, s, func(tx *Tx) (Comment, error) {
		return tx.Reply(NewReply{ThreadID: first.ID, AuthorID: "owner", Body: "Also the brim", ClientID: "page-2"})
	})
	if c2.ID != c1.ID || c2.Body != c1.Body {
		t.Fatalf("the retried reply = %+v, want %+v", c2, c1)
	}
	if n := count(t, s, "threads"); n != 1 {
		t.Fatalf("%d threads, want 1", n)
	}
	if n := count(t, s, "comments"); n != 2 {
		t.Fatalf("%d comments, want 2", n)
	}
	if got := eventTypes(t, s); !slices.Equal(got, []string{"thread.created", "comment.created"}) {
		t.Fatalf("events = %v, want one per row", got)
	}
}

func TestAwaitingAgent(t *testing.T) {
	s, v := openWithVersion(t)
	awaiting := func(id string) bool {
		t.Helper()
		return findThread(t, s, id).AwaitingAgent
	}
	listed := func() int {
		t.Helper()
		rows, err := s.ListAssets(t.Context(), AssetFilter{})
		if err != nil {
			t.Fatal(err)
		}
		return rows[0].Awaiting
	}

	th := newThread(t, s, v, "owner", "The cap is too yellow")
	if !th.AwaitingAgent || !awaiting(th.ID) || listed() != 1 {
		t.Fatal("the owner's new thread does not await an agent")
	}
	reply(t, s, th.ID, "claude-code", "Toned it down")
	if awaiting(th.ID) || listed() != 0 {
		t.Fatal("a thread an agent answered still awaits an agent")
	}
	reply(t, s, th.ID, "owner", "Still yellow")
	if !awaiting(th.ID) || listed() != 1 {
		t.Fatal("the owner wrote again, and the thread does not await an agent")
	}
	must(t, s, func(tx *Tx) (Thread, error) { return tx.SetResolved(th.ID, "claude-code", true, 0) })
	if awaiting(th.ID) || listed() != 0 {
		t.Fatal("a resolved thread awaits an agent")
	}

	imported := must(t, s, func(tx *Tx) (Thread, error) {
		return tx.NewThread(NewThread{AssetID: v.AssetID, VersionID: v.ID, AuthorID: "owner", Body: "old note", Imported: true})
	})
	if !imported.Imported || imported.AwaitingAgent || listed() != 0 {
		t.Fatal("an imported thread awaits an agent")
	}
	byAgent := newThread(t, s, v, "codex", "Which hat?")
	if byAgent.AwaitingAgent {
		t.Fatal("an agent's own thread awaits an agent")
	}

	reply(t, s, th.ID, "owner", "Reopening: still yellow")
	got, err := s.Threads(t.Context(), ThreadQuery{AssetID: v.AssetID, AwaitingAgent: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != th.ID || !got[0].AwaitingAgent {
		t.Fatalf("the awaiting threads = %+v, want only %s", got, th.ID)
	}
}

func TestThreadsQuery(t *testing.T) {
	s, v1 := openWithVersion(t)
	v2 := mustVersion(t, s, Version{AssetID: v1.AssetID})
	other := mustAsset(t, s, Asset{Slug: "plan", Kind: "text", Name: "Plan", Project: "/g/.git"})
	p1 := mustVersion(t, s, Version{AssetID: other.ID})

	a := newThread(t, s, v1, "owner", "a")
	b := newThread(t, s, v2, "owner", "b")
	c := newThread(t, s, p1, "owner", "c")
	must(t, s, func(tx *Tx) (Thread, error) { return tx.SetResolved(a.ID, "owner", true, 0) })
	events, err := s.EventsAfter(t.Context(), 0, Scope{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	last := events[len(events)-1].ID
	reply(t, s, b.ID, "claude-code", "answer")

	for _, q := range []struct {
		q    ThreadQuery
		want []string
	}{
		{ThreadQuery{}, []string{a.ID, b.ID, c.ID}},
		{ThreadQuery{AssetID: v1.AssetID}, []string{a.ID, b.ID}},
		{ThreadQuery{VersionID: v2.ID}, []string{b.ID}},
		{ThreadQuery{Status: "open"}, []string{b.ID, c.ID}},
		{ThreadQuery{Status: "resolved"}, []string{a.ID}},
		{ThreadQuery{Project: "/g/.git"}, []string{c.ID}},
		{ThreadQuery{AwaitingAgent: true}, []string{c.ID}},
		{ThreadQuery{Since: last}, []string{b.ID}},
		{ThreadQuery{Since: last - 1}, []string{a.ID, b.ID}},
	} {
		got, err := s.Threads(t.Context(), q.q)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, th := range got {
			ids = append(ids, th.ID)
		}
		if !slices.Equal(ids, q.want) {
			t.Errorf("Threads(%+v) = %v, want %v", q.q, ids, q.want)
		}
	}
	got, err := s.Threads(t.Context(), ThreadQuery{VersionID: v2.ID})
	if err != nil {
		t.Fatal(err)
	}
	if b := bodies(got[0].Comments); !slices.Equal(b, []string{"b", "answer"}) {
		t.Fatalf("the thread's comments = %v, oldest first", b)
	}
}

func TestEditKeepsHistory(t *testing.T) {
	s, v := openWithVersion(t)
	th := newThread(t, s, v, "owner", "first")
	root := th.Comments[0]
	must(t, s, func(tx *Tx) (Comment, error) { return tx.EditComment(root.ID, "owner", "second") })
	edited := must(t, s, func(tx *Tx) (Comment, error) { return tx.EditComment(root.ID, "owner", "third") })
	if edited.ID != root.ID || edited.Body != "third" || edited.Edited == "" || edited.Created != root.Created {
		t.Fatalf("edited = %+v", edited)
	}
	if got := findThread(t, s, th.ID); got.Comments[0].Body != "third" || got.Updated != edited.Edited {
		t.Fatalf("the thread after the edits = %+v", got)
	}

	rows, err := s.Read().QueryContext(t.Context(), "SELECT body, edited, coalesce(editor_id, '') FROM comment_edits WHERE comment_id = ? ORDER BY rowid", root.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var old []string
	for rows.Next() {
		var body, at, editor string
		if err := rows.Scan(&body, &at, &editor); err != nil {
			t.Fatal(err)
		}
		if at == "" || editor != "owner" {
			t.Errorf("the edit of %q has time %q and editor %q, want a time and owner", body, at, editor)
		}
		old = append(old, body)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(old, []string{"first", "second"}) {
		t.Fatalf("the kept bodies = %v, want [first second]", old)
	}

	if _, err := write(t, s, func(tx *Tx) (Comment, error) { return tx.EditComment(root.ID, "owner", "") }); err == nil || err.Error() != "text required" {
		t.Fatalf("a blank edit: %v, want text required", err)
	}
	if _, err := write(t, s, func(tx *Tx) (Comment, error) { return tx.EditComment("no-such-comment", "owner", "x") }); !errors.Is(err, ErrNotFound) {
		t.Fatalf("editing an unknown comment: %v, want ErrNotFound", err)
	}
	if got := eventTypes(t, s); !slices.Equal(got, []string{"thread.created", "comment.edited", "comment.edited"}) {
		t.Fatalf("events = %v", got)
	}
}

// A thread's root and its replies keep their data and the files attached
// to them, read back with each file's role and meta and the blob's type and
// size; a file given twice is attached once.
func TestThreadWithDataAndAttachments(t *testing.T) {
	s, v := openWithVersion(t)
	shot, preview, notes := testBlob("png bytes", "image/png"), testBlob("jpeg bytes", "image/jpeg"), testBlob("see the hat", "text/plain")
	for _, b := range []files.Blob{shot, preview, notes} {
		addBlob(t, s, b)
	}
	marks := `{"pins": [{"n": 1, "screen": [10, 20], "text": "the ear", "panel": 0, "pin": null}], "shapes": []}`
	th := must(t, s, func(tx *Tx) (Thread, error) {
		return tx.NewThread(NewThread{AssetID: v.AssetID, VersionID: v.ID, AuthorID: "owner", Body: "this", Data: json.RawMessage(marks),
			Attachments: []Attachment{{Hash: shot.Hash}, {Hash: preview.Hash, Role: "preview", Meta: json.RawMessage(`{"size": [800, 450]}`)},
				{Hash: shot.Hash, Role: "attachment"}}})
	})
	c := must(t, s, func(tx *Tx) (Comment, error) {
		return tx.Reply(NewReply{ThreadID: th.ID, AuthorID: "owner", Body: "and this", Data: json.RawMessage(`{"shapes": [{"type": "arrow", "points": [[0.1, 0.2], [0.3, 0.4]]}]}`),
			Attachments: []Attachment{{Hash: notes.Hash, Role: "attachment", Meta: json.RawMessage(`{"name": "notes.txt"}`)}}})
	})
	root := th.Comments[0]
	if !jsonSame(t, root.Data, marks) {
		t.Errorf("the root's data = %s, want %s", root.Data, marks)
	}
	wantRoot := []Attachment{
		{Hash: preview.Hash, MIME: "image/jpeg", Size: preview.Size, Role: "preview", Meta: json.RawMessage(`{"size":[800,450]}`)},
		{Hash: shot.Hash, MIME: "image/png", Size: shot.Size, Role: "screenshot", Meta: json.RawMessage(`{}`)},
	}
	wantReply := []Attachment{{Hash: notes.Hash, MIME: "text/plain", Size: notes.Size, Role: "attachment", Meta: json.RawMessage(`{"name":"notes.txt"}`)}}
	if got := byHash(root.Attachments); !reflect.DeepEqual(got, byHash(wantRoot)) {
		t.Errorf("the root's attachments %s, want %s", got, byHash(wantRoot))
	}
	if !reflect.DeepEqual(c.Attachments, wantReply) || !jsonSame(t, c.Data, `{"shapes": [{"type": "arrow", "points": [[0.1, 0.2], [0.3, 0.4]]}]}`) {
		t.Errorf("the reply = %+v, want its data and attachments %+v", c, wantReply)
	}
	again := findThread(t, s, th.ID).Comments
	if !reflect.DeepEqual(byHash(again[0].Attachments), byHash(wantRoot)) || !reflect.DeepEqual(again[1].Attachments, wantReply) || !jsonSame(t, again[0].Data, marks) {
		t.Errorf("read again: %+v", again)
	}
	plain := reply(t, s, th.ID, "claude-code", "noted")
	if plain.Attachments == nil || len(plain.Attachments) != 0 || plain.Data != nil {
		t.Errorf("a reply without attachments or data has %#v and %s, want none", plain.Attachments, plain.Data)
	}
	if _, err := write(t, s, func(tx *Tx) (Comment, error) {
		return tx.Reply(NewReply{ThreadID: th.ID, AuthorID: "owner", Body: "x", Data: json.RawMessage(`{"shapes":`)})
	}); !errors.Is(err, ErrInvalid) {
		t.Errorf("data that is not JSON: %v, want ErrInvalid", err)
	}
}

// byHash is attachments in the order of their hashes, as text.
func byHash(list []Attachment) string {
	sorted := slices.SortedFunc(slices.Values(list), func(a, b Attachment) int { return strings.Compare(a.Hash, b.Hash) })
	out, _ := json.Marshal(sorted)
	return string(out)
}

// A file attached to a comment or kept with a draft must be stored: one
// that is not, or a hash that is no SHA-256, is refused, and nothing is
// written.
func TestAttachmentNeedsBlob(t *testing.T) {
	s, v := openWithVersion(t)
	th := newThread(t, s, v, "owner", "the hat")
	missing := testBlob("never stored", "image/png").Hash
	for _, c := range []struct {
		name, want string
		write      func(tx *Tx) error
	}{
		{"thread", "no such file is stored", func(tx *Tx) error {
			_, err := tx.NewThread(NewThread{AssetID: v.AssetID, VersionID: v.ID, AuthorID: "owner", Body: "x", Attachments: []Attachment{{Hash: missing}}})
			return err
		}},
		{"reply", "give a SHA-256", func(tx *Tx) error {
			_, err := tx.Reply(NewReply{ThreadID: th.ID, AuthorID: "owner", Body: "x", Attachments: []Attachment{{Hash: "not a hash"}}})
			return err
		}},
		{"comment", "no such file is stored", func(tx *Tx) error { return tx.AddAttachment(th.Comments[0].ID, Attachment{Hash: missing}) }},
		{"draft", "no such file is stored", func(tx *Tx) error {
			return tx.PutDraft("owner", Draft{Key: "new:char-06/1:pin:c1", AssetID: v.AssetID, Body: "x", Attachments: []Attachment{{Hash: missing, Role: "preview"}}})
		}},
	} {
		if err := s.Write(t.Context(), c.write); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("a %s with an attachment that is not stored: %v, want ErrInvalid saying %q", c.name, err, c.want)
		}
	}
	for table, want := range map[string]int{"comments": 1, "attachments": 0, "drafts": 0, "draft_attachments": 0} {
		if n := count(t, s, table); n != want {
			t.Errorf("%d rows in %s, want %d", n, table, want)
		}
	}
}

// AddAttachment, the one writer of attachments, gives a file the role
// screenshot when it names none and the meta {} when it has none; it
// refuses a role Spiffa does not know and meta that is not an object, and a
// file attached to the comment already keeps its first role and meta.
func TestAddAttachmentRoleAndMeta(t *testing.T) {
	s, v := openWithVersion(t)
	th := newThread(t, s, v, "owner", "the hat")
	root := th.Comments[0].ID
	shot, clean := testBlob("marked", "image/png"), testBlob("clean", "image/png")
	addBlob(t, s, shot)
	addBlob(t, s, clean)
	add := func(a Attachment) error {
		return s.Write(t.Context(), func(tx *Tx) error { return tx.AddAttachment(root, a) })
	}
	if err := add(Attachment{Hash: shot.Hash}); err != nil {
		t.Fatal(err)
	}
	if err := add(Attachment{Hash: clean.Hash, Role: "preview", Meta: json.RawMessage(`{"clean": true}`)}); err != nil {
		t.Fatal(err)
	}
	if err := add(Attachment{Hash: shot.Hash, Role: "attachment", Meta: json.RawMessage(`{"name": "again.png"}`)}); err != nil {
		t.Fatalf("attaching a file again: %v", err)
	}
	for _, bad := range []Attachment{
		{Hash: clean.Hash, Role: "thumbnail"},
		{Hash: clean.Hash, Role: "preview", Meta: json.RawMessage(`["clean"]`)},
		{Hash: clean.Hash, Role: "preview", Meta: json.RawMessage(`{"clean":`)},
	} {
		if err := add(bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("AddAttachment(%s, %s): %v, want ErrInvalid", bad.Role, bad.Meta, err)
		}
	}
	want := []Attachment{
		{Hash: shot.Hash, MIME: "image/png", Size: shot.Size, Role: "screenshot", Meta: json.RawMessage(`{}`)},
		{Hash: clean.Hash, MIME: "image/png", Size: clean.Size, Role: "preview", Meta: json.RawMessage(`{"clean":true}`)},
	}
	if got := findThread(t, s, th.ID).Comments[0].Attachments; byHash(got) != byHash(want) {
		t.Errorf("the attachments %s, want %s", byHash(got), byHash(want))
	}
}

// Attachments come back in the order they were given, not by their hashes:
// a comment's, also one attached later, and a draft's, also once it is
// saved again with them in another order (00012's ord).
func TestAttachmentsKeepTheirOrder(t *testing.T) {
	s, v := openWithVersion(t)
	var given []Attachment
	for _, data := range []string{"before", "after", "notes", "detail"} {
		b := testBlob(data, "image/png")
		addBlob(t, s, b)
		given = append(given, Attachment{Hash: b.Hash, Role: "attachment"})
	}
	hashes := func(list []Attachment) []string {
		var out []string
		for _, a := range list {
			out = append(out, a.Hash)
		}
		return out
	}
	if slices.IsSorted(hashes(given)) {
		t.Fatal("the files' hashes are in order: the test cannot tell their order from the hashes'")
	}
	th := must(t, s, func(tx *Tx) (Thread, error) {
		return tx.NewThread(NewThread{AssetID: v.AssetID, VersionID: v.ID, AuthorID: "owner", Body: "four pictures", Attachments: given[:3]})
	})
	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.AddAttachment(th.Comments[0].ID, given[3]) }); err != nil {
		t.Fatal(err)
	}
	if got := hashes(findThread(t, s, th.ID).Comments[0].Attachments); !slices.Equal(got, hashes(given)) {
		t.Errorf("the root's files %q, want them as given %q", got, hashes(given))
	}
	key := "reply:" + th.ID
	putDraft(t, s, Draft{Key: key, Body: "x", Attachments: given})
	if got := hashes(draftOf(t, s, key).Attachments); !slices.Equal(got, hashes(given)) {
		t.Errorf("the draft's files %q, want them as given %q", got, hashes(given))
	}
	again := []Attachment{given[2], given[0], given[3]}
	putDraft(t, s, Draft{Key: key, Body: "x", Attachments: again})
	putDraft(t, s, Draft{Key: key, Body: "y"})
	if got := hashes(draftOf(t, s, key).Attachments); !slices.Equal(got, hashes(again)) {
		t.Errorf("the draft's files saved again %q, want them as given %q", got, hashes(again))
	}
}

// putDraft saves a draft of the owner's, or fails the test.
func putDraft(t *testing.T, s *Store, d Draft) {
	t.Helper()
	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.PutDraft("owner", d) }); err != nil {
		t.Fatal(err)
	}
}

// draftOf is the owner's draft under key, or fails the test.
func draftOf(t *testing.T, s *Store, key string) Draft {
	t.Helper()
	drafts, err := s.Drafts(t.Context(), "owner", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range drafts {
		if d.Key == key {
			return d
		}
	}
	t.Fatalf("no draft %s in %+v", key, drafts)
	return Draft{}
}

// A draft keeps its data and its pictures, so a reload restores a pin or a
// Screenshot with its marks.
func TestDraftKeepsPictureAndData(t *testing.T) {
	s, v := openWithVersion(t)
	clean := testBlob("clean capture", "image/png")
	addBlob(t, s, clean)
	data := `{"pins": [{"n": 1, "screen": [0.5, 0.5], "text": "", "panel": 0, "pin": null}], "shapes": [{"type": "freehand", "points": [[0.1, 0.1], [0.2, 0.3]]}]}`
	putDraft(t, s, Draft{Key: "new:char-06/1:screenshot:c1", AssetID: v.AssetID, VersionID: v.ID, Anchor: json.RawMessage(`{"kind": "model"}`),
		Data: json.RawMessage(data), Body: "", Attachments: []Attachment{{Hash: clean.Hash, Role: "screenshot", Meta: json.RawMessage(`{"clean": true}`)}}})
	d := draftOf(t, s, "new:char-06/1:screenshot:c1")
	want := []Attachment{{Hash: clean.Hash, MIME: "image/png", Size: clean.Size, Role: "screenshot", Meta: json.RawMessage(`{"clean":true}`)}}
	if !jsonSame(t, d.Data, data) || !reflect.DeepEqual(d.Attachments, want) || d.VersionNumber != 1 || string(d.Anchor) != `{"kind": "model"}` {
		t.Errorf("the draft = %+v, want its data and %+v", d, want)
	}
	putDraft(t, s, Draft{Key: "general:char-06", AssetID: v.AssetID, Body: "overall"})
	if plain := draftOf(t, s, "general:char-06"); plain.Data != nil || plain.Attachments == nil || len(plain.Attachments) != 0 {
		t.Errorf("a draft without data or pictures = %#v", plain)
	}
	if err := s.Write(t.Context(), func(tx *Tx) error {
		return tx.PutDraft("owner", Draft{Key: "general:char-06", Data: json.RawMessage(`{"shapes":`), Body: "x"})
	}); !errors.Is(err, ErrInvalid) {
		t.Errorf("a draft's data that is not JSON: %v, want ErrInvalid", err)
	}
}

// Saving a draft again keeps its pictures until it is given a set of its
// own: a typed word must not drop the preview the pin was placed with.
func TestDraftUpdateKeepsAttachmentsUntilReplaced(t *testing.T) {
	s, v := openWithVersion(t)
	preview, shot := testBlob("preview", "image/png"), testBlob("shot", "image/png")
	addBlob(t, s, preview)
	addBlob(t, s, shot)
	key := "new:char-06/1:pin:c1"
	putDraft(t, s, Draft{Key: key, AssetID: v.AssetID, Body: "", Attachments: []Attachment{{Hash: preview.Hash, Role: "preview"}}})
	putDraft(t, s, Draft{Key: key, AssetID: v.AssetID, Body: "the ear", Data: json.RawMessage(`{"shapes": []}`)})
	if d := draftOf(t, s, key); d.Body != "the ear" || len(d.Attachments) != 1 || d.Attachments[0].Hash != preview.Hash || !jsonSame(t, d.Data, `{"shapes": []}`) {
		t.Errorf("after saving the text = %+v, want the preview kept", d)
	}
	putDraft(t, s, Draft{Key: key, AssetID: v.AssetID, Body: "the ear", Attachments: []Attachment{{Hash: shot.Hash}}})
	if d := draftOf(t, s, key); len(d.Attachments) != 1 || d.Attachments[0].Hash != shot.Hash || d.Attachments[0].Role != "screenshot" || d.Data != nil {
		t.Errorf("after a new set = %+v, want only the shot, and no data", d)
	}
	putDraft(t, s, Draft{Key: key, AssetID: v.AssetID, Body: "the ear", Attachments: []Attachment{}})
	if d := draftOf(t, s, key); len(d.Attachments) != 0 {
		t.Errorf("after an empty set = %+v, want no pictures", d)
	}
}

// Deleting a draft, as Send does, drops its pictures with it.
func TestDeleteDraftDropsAttachments(t *testing.T) {
	s, v := openWithVersion(t)
	preview := testBlob("preview", "image/png")
	addBlob(t, s, preview)
	putDraft(t, s, Draft{Key: "new:char-06/1:pin:c1", AssetID: v.AssetID, Body: "x", Attachments: []Attachment{{Hash: preview.Hash, Role: "preview"}}})
	if n := count(t, s, "draft_attachments"); n != 1 {
		t.Fatalf("%d draft pictures, want 1", n)
	}
	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.DeleteDraft("owner", "new:char-06/1:pin:c1", "") }); err != nil {
		t.Fatal(err)
	}
	if n := count(t, s, "draft_attachments"); n != 0 {
		t.Errorf("%d draft pictures after the delete, want 0", n)
	}
	if recorded, err := s.HasBlob(t.Context(), preview.Hash); err != nil || !recorded {
		t.Errorf("the blob after the delete: %t, %v, want it kept", recorded, err)
	}
}

// A home made before 00012 keeps its drafts and comments, and its drafts
// can keep data and pictures from then on.
func TestMigration00012(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	s, err := open(home, migrationsBefore(t, "00012"))
	if err != nil {
		t.Fatal(err)
	}
	a := oldAsset(t, s, Asset{Slug: "char-06", Kind: "model", Name: "Hero 06"})
	v := oldVersion(t, s, Version{AssetID: a.ID})
	// a thread whose root has two files, and the draft, as 00011's schema has
	// them: attachments without their place, drafts without data
	shots := []files.Blob{testBlob("before", "image/png"), testBlob("after", "image/png")}
	mustExec(t, s, `INSERT INTO threads (id, asset_id, version_id, created_by, created, updated) VALUES ('thread-1', ?, ?, 'owner', ?, ?)`, a.ID, v.ID, Now(), Now())
	mustExec(t, s, `INSERT INTO comments (id, thread_id, author_id, body, created) VALUES ('comment-1', 'thread-1', 'owner', 'the hat', ?)`, Now())
	for _, b := range shots {
		addBlob(t, s, b)
		key, err := blobKey(b.Hash)
		if err != nil {
			t.Fatal(err)
		}
		mustExec(t, s, `INSERT INTO attachments (comment_id, blob_hash) VALUES ('comment-1', ?)`, key)
	}
	mustExec(t, s, `INSERT INTO drafts (principal_id, key, asset_id, version_id, anchor, body, updated) VALUES ('owner', 'general:char-06', ?, ?, NULL, 'overall', ?)`,
		a.ID, v.ID, Now())
	s.Close()

	s, err = Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if d := draftOf(t, s, "general:char-06"); d.Body != "overall" || d.Data != nil || len(d.Attachments) != 0 || d.VersionNumber != 1 {
		t.Errorf("the draft after 00012 = %+v", d)
	}
	if got := findThread(t, s, "thread-1"); len(got.Comments) != 1 || got.Comments[0].Body != "the hat" || len(got.Comments[0].Attachments) != 2 {
		t.Errorf("the thread after 00012 = %+v, want its root with both files", got)
	}
	preview := testBlob("preview", "image/png")
	addBlob(t, s, preview)
	putDraft(t, s, Draft{Key: "general:char-06", AssetID: a.ID, Body: "overall", Data: json.RawMessage(`{"shapes": []}`),
		Attachments: []Attachment{{Hash: preview.Hash, Role: "preview"}}})
	if d := draftOf(t, s, "general:char-06"); len(d.Attachments) != 1 || !jsonSame(t, d.Data, `{"shapes": []}`) {
		t.Errorf("a draft saved after 00012 = %+v", d)
	}
	key, err := blobKey(preview.Hash)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		`UPDATE drafts SET data = '{"shapes":'`,
		`UPDATE draft_attachments SET meta = 'nope'`,
		`INSERT INTO draft_attachments (principal_id, key, blob_hash) VALUES ('owner', 'general:none', X'` + hex.EncodeToString(key) + `')`,
	} {
		if err := s.Write(t.Context(), func(tx *Tx) error { return tx.exec(bad) }); err == nil {
			t.Errorf("the tables took %s", bad)
		}
	}
	snapshots, err := filepath.Glob(filepath.Join(home, "snapshots", "spiffa-*.db"))
	if err != nil || len(snapshots) != 1 {
		t.Errorf("snapshots %v, %v, want one", snapshots, err)
	}
}

// A failed read of whether a blob is recorded is an error of its own, not
// a file that is not stored, so it is never answered as ErrInvalid.
func TestAFailedBlobReadIsAnError(t *testing.T) {
	s, _ := openWithVersion(t)
	shot := testBlob("png bytes", "image/png")
	addBlob(t, s, shot)
	key, err := blobKey(shot.Hash)
	if err != nil {
		t.Fatal(err)
	}
	err = s.Write(t.Context(), func(tx *Tx) error {
		if recorded, err := tx.blobRecorded(key); err != nil || !recorded {
			t.Errorf("blobRecorded of a stored blob = %t, %v", recorded, err)
		}
		cancelled, cancel := context.WithCancel(tx.ctx)
		cancel()
		gone := &Tx{ctx: cancelled, tx: tx.tx}
		recorded, err := gone.blobRecorded(key)
		if err == nil || errors.Is(err, ErrInvalid) || !errors.Is(err, context.Canceled) || recorded {
			t.Errorf("blobRecorded with a failed read = %t, %v; want context.Canceled, not ErrInvalid", recorded, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// A thread's root and its newest comment, and a version's latest verdict,
// are the first and the last written (rowid), not the earliest and the
// latest by their created time, which steps back when the clock does.
func TestFirstAndNewestFollowTheWriteOrder(t *testing.T) {
	s, v := openWithVersion(t)
	backdate := func(table, id string, by time.Duration) {
		t.Helper()
		err := s.Write(t.Context(), func(tx *Tx) error {
			var created string
			if err := tx.tx.QueryRowContext(tx.ctx, "SELECT created FROM "+table+" WHERE id = ?", id).Scan(&created); err != nil {
				return err
			}
			at, err := time.Parse(TimeFormat, created)
			if err != nil {
				return err
			}
			return tx.exec("UPDATE "+table+" SET created = ? WHERE id = ?", at.Add(-by).Format(TimeFormat), id)
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	// the clock steps back 2 s between the owner's root and the agent's reply
	th := newThread(t, s, v, OwnerID, "the hat")
	answer := reply(t, s, th.ID, "claude-code", "ochre now")
	backdate("comments", answer.ID, 2*time.Second)
	got := findThread(t, s, th.ID)
	if got.AwaitingAgent || got.Comments[0].ID != th.Comments[0].ID {
		t.Fatalf("after the agent's reply: awaiting an agent %t, root %s; want not awaiting, root %s",
			got.AwaitingAgent, got.Comments[0].ID, th.Comments[0].ID)
	}
	// the owner's follow-up, written before the clock caught up, is newest
	follow := reply(t, s, th.ID, OwnerID, "a bit darker")
	backdate("comments", follow.ID, 4*time.Second)
	if got := findThread(t, s, th.ID); !got.AwaitingAgent {
		t.Error("the owner's newest comment left the thread not awaiting an agent")
	}
	// deleting the reply deletes the reply, not the thread
	if err := s.Write(t.Context(), func(tx *Tx) error { return tx.DeleteComment(answer.ID, OwnerID) }); err != nil {
		t.Fatal(err)
	}
	if got := findThread(t, s, th.ID); len(got.Comments) != 2 {
		t.Errorf("after deleting the reply the thread has %d comments, want 2", len(got.Comments))
	}

	// a verdict given after another is the latest
	verdict(t, s, v, "changes_requested", "")
	approval := verdict(t, s, v, "approved", "")
	backdate("reviews", approval.ID, 2*time.Second)
	if latest, err := s.LatestVerdict(t.Context(), v.ID); err != nil || latest == nil || latest.ID != approval.ID {
		t.Errorf("the latest verdict = %+v, %v; want the approval", latest, err)
	}
}
