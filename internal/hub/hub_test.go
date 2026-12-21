package hub

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/store"
)

// openHub opens a store in a fresh home with a hub on it; both close when
// the test ends, the hub first.
func openHub(t *testing.T) (*store.Store, *Hub) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "home"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	h := New(st)
	t.Cleanup(h.Close)
	return st, h
}

// write runs fn in a write and returns what it returns, or fails the test.
func write[T any](t *testing.T, st *store.Store, fn func(tx *store.Tx) (T, error)) T {
	t.Helper()
	var out T
	err := st.Write(t.Context(), func(tx *store.Tx) error {
		var err error
		out, err = fn(tx)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// emit appends n events of a type on an asset ("" for none) in one write,
// and returns the last one's ID.
func emit(t *testing.T, st *store.Store, n int, assetID string) int64 {
	t.Helper()
	return write(t, st, func(tx *store.Tx) (int64, error) {
		var id int64
		for range n {
			var err error
			if id, err = tx.Emit(store.Event{Type: "test.event", AssetID: assetID}); err != nil {
				return 0, err
			}
		}
		return id, nil
	})
}

// asset makes an asset with a version 1.
func asset(t *testing.T, st *store.Store, slug string) (store.Asset, store.Version) {
	t.Helper()
	a := write(t, st, func(tx *store.Tx) (store.Asset, error) {
		return tx.CreateAsset(store.Asset{Slug: slug, Kind: "image", Name: slug})
	})
	v := write(t, st, func(tx *store.Tx) (store.Version, error) {
		return tx.AddVersion(store.Version{AssetID: a.ID, AuthorID: "claude-code"})
	})
	return a, v
}

func reply(t *testing.T, st *store.Store, threadID, author, body string) store.Comment {
	t.Helper()
	return write(t, st, func(tx *store.Tx) (store.Comment, error) {
		return tx.Reply(store.NewReply{ThreadID: threadID, AuthorID: author, Body: body})
	})
}

// subscribers is how many subscriptions the hub feeds.
func (h *Hub) subscribers() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subs)
}

// next is f's next event, failing the test when there is none in a while.
func next(t *testing.T, f *Feed) store.Event {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	e, err := f.Next(ctx)
	if err != nil {
		t.Fatalf("the next event: %v", err)
	}
	return e
}

// An agent waiting for feedback gets the owner's comment, and neither its
// own answers nor another agent's end the wait, from the log or live.
func TestHubWaitReturnsOnOwnerComment(t *testing.T) {
	st, h := openHub(t)
	a, v := asset(t, st, "char-06")
	th := write(t, st, func(tx *store.Tx) (store.Thread, error) {
		return tx.NewThread(store.NewThread{AssetID: a.ID, VersionID: v.ID, AuthorID: store.OwnerID, Body: "too yellow"})
	})
	after, err := st.LastEventID(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	feedback := store.Scope{AssetID: a.ID, Feedback: true}

	reply(t, st, th.ID, "claude-code", "less yellow now")
	short, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if e, err := h.Wait(short, feedback, after); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("with only an agent's answer in the log, Wait = %+v, %v; want the deadline", e, err)
	}

	type result struct {
		e   store.Event
		err error
	}
	waited := make(chan result, 1)
	long, cancelLong := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancelLong()
	go func() {
		e, err := h.Wait(long, feedback, after)
		waited <- result{e, err}
	}()
	for deadline := time.Now().Add(5 * time.Second); h.subscribers() == 0; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("Wait did not subscribe within 5 seconds")
		}
	}
	reply(t, st, th.ID, "codex", "and smaller")
	owners := reply(t, st, th.ID, store.OwnerID, "better, but the hat")
	r := <-waited
	if r.err != nil {
		t.Fatal(r.err)
	}
	if r.e.Type != "comment.created" || r.e.CommentID != owners.ID || r.e.ActorID != store.OwnerID {
		t.Errorf("Wait = %+v, want the owner's comment %s", r.e, owners.ID)
	}
	if h.subscribers() != 0 {
		t.Errorf("Wait left %d subscriptions behind", h.subscribers())
	}
}

// A feed reads the log a page at a time, then the events committed while it
// reads, each once and in order, also those committed between its start and
// its first read of the log.
func TestFeedReadsTheLogThenLiveEventsOnce(t *testing.T) {
	st, h := openHub(t)
	emit(t, st, 2*pageSize+200, "")
	f := h.Follow(store.Scope{}, 0)
	defer f.Close()
	emit(t, st, 10, "")

	var last int64
	for range 2*pageSize + 210 {
		e := next(t, f)
		if e.ID != last+1 {
			t.Fatalf("event %d after %d", e.ID, last)
		}
		last = e.ID
	}
	written := make(chan error, 1)
	go func() {
		for range 100 {
			err := st.Write(t.Context(), func(tx *store.Tx) error {
				_, err := tx.Emit(store.Event{Type: "test.event"})
				return err
			})
			if err != nil {
				written <- err
				return
			}
		}
		written <- nil
	}()
	for range 100 {
		e := next(t, f)
		if e.ID != last+1 {
			t.Fatalf("live event %d after %d", e.ID, last)
		}
		last = e.ID
	}
	if err := <-written; err != nil {
		t.Fatal(err)
	}
	short, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if e, err := f.Next(short); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("after every event, Next = %+v, %v; want the deadline", e, err)
	}
}

// A follower in a scope gets only the events in it.
func TestFeedKeepsToItsScope(t *testing.T) {
	st, h := openHub(t)
	a, _ := asset(t, st, "char-06")
	b, _ := asset(t, st, "char-07")
	last, err := st.LastEventID(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	f := h.Follow(store.Scope{AssetID: a.ID}, last)
	defer f.Close()
	emit(t, st, 3, b.ID)
	want := emit(t, st, 1, a.ID)
	if e := next(t, f); e.ID != want {
		t.Fatalf("event %d on %s, want %d on char-06", e.ID, e.AssetSlug, want)
	}
}

// A follower that falls more than bufferSize events behind is dropped with
// ErrSlow; others go on.
func TestSlowFeedIsDropped(t *testing.T) {
	st, h := openHub(t)
	a, _ := asset(t, st, "char-06")
	b, _ := asset(t, st, "char-07")
	last, err := st.LastEventID(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	slow := h.Follow(store.Scope{AssetID: a.ID}, last)
	defer slow.Close()
	// a subscription of the hub's own, which gets only what the hub passes on
	probe := h.subscribe(store.Scope{AssetID: b.ID})
	defer h.unsubscribe(probe)

	emit(t, st, bufferSize+1, a.ID)
	marker := emit(t, st, 1, b.ID)
	select {
	case e := <-probe.events:
		if e.ID != marker {
			t.Fatalf("the probe got %d, want %d", e.ID, marker)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the hub passed nothing on")
	}
	if e, err := slow.Next(t.Context()); !errors.Is(err, ErrSlow) {
		t.Fatalf("the slow feed's Next = %+v, %v; want ErrSlow", e, err)
	}
}

// Closing the hub ends every feed and wait with ErrClosed, and one that
// starts after it at once; a write after it still commits.
func TestHubCloseEndsFeeds(t *testing.T) {
	st, h := openHub(t)
	last := emit(t, st, 1, "")
	f := h.Follow(store.Scope{}, last)
	defer f.Close()
	ended := make(chan error, 1)
	go func() {
		_, err := f.Next(t.Context())
		ended <- err
	}()
	h.Close()
	if err := <-ended; !errors.Is(err, ErrClosed) {
		t.Fatalf("a feed when the hub closes: %v, want ErrClosed", err)
	}
	if _, err := h.Wait(t.Context(), store.Scope{}, 0); !errors.Is(err, ErrClosed) {
		t.Fatalf("a wait on a closed hub: %v, want ErrClosed", err)
	}
	emit(t, st, 1, "")
	h.Close()
}
