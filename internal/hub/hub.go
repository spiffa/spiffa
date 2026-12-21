// Package hub passes the events the store commits on to those who follow
// them: the page's WebSockets and agents waiting for feedback. A follower
// gets every event of its scope after an event ID once and in order: first
// those in the log, then each one as it commits.
package hub

import (
	"context"
	"errors"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/spiffa/spiffa/internal/store"
)

const (
	// bufferSize is how many events a follower may fall behind by; one more
	// drops it (ErrSlow). It catches up from the log when it follows again.
	bufferSize = 256
	// pageSize is how many events are read from the log at a time.
	pageSize = 500
	// retryAfter is how long the hub waits after a failed read of the log
	// before it reads again.
	retryAfter = time.Second
)

var (
	// ErrSlow ends a feed that fell more than bufferSize events behind.
	ErrSlow = errors.New("the follower fell behind the events")
	// ErrClosed ends every feed when the hub closes.
	ErrClosed = errors.New("the hub is closed")
)

// Hub reads the events the store commits and passes each on to the
// subscriptions whose scope it is in. It never holds up the store's writer.
type Hub struct {
	st *store.Store
	// first is the ID of the first event committed after New, newest that
	// of the newest committed; OnCommit sets them.
	first, newest atomic.Int64
	wake          chan struct{} // OnCommit's signal to run
	ctx           context.Context
	cancel        context.CancelFunc // ends run and its reads
	stopped       chan struct{}      // closed when run has returned
	closeOnce     sync.Once

	mu     sync.Mutex
	subs   map[*subscription]struct{}
	closed bool
}

// subscription is one follower's share of the events the hub passes on.
type subscription struct {
	scope store.Scope
	// from is the newest event committed when the subscription started; the
	// follower reads it and those before it from the log.
	from   int64
	events chan store.Event
	done   chan struct{} // closed when the hub drops the subscription
	err    error         // why: ErrSlow or ErrClosed; set before done closes
}

// New is a hub on st; it sets st.OnCommit, so it must be made before the
// first write. Close stops it.
func New(st *store.Store) *Hub {
	ctx, cancel := context.WithCancel(context.Background())
	h := &Hub{st: st, wake: make(chan struct{}, 1), ctx: ctx, cancel: cancel, stopped: make(chan struct{}),
		subs: map[*subscription]struct{}{}}
	st.OnCommit = h.committed
	go h.run()
	return h
}

// committed is the store's OnCommit: it notes the newest event and wakes
// run, without waiting for anything.
func (h *Hub) committed(ids []int64) {
	h.first.CompareAndSwap(0, ids[0])
	h.newest.Store(ids[len(ids)-1])
	select {
	case h.wake <- struct{}{}:
	default:
	}
}

// run reads the events committed since it last read, a page at a time, and
// passes them on, until the hub closes.
func (h *Hub) run() {
	defer close(h.stopped)
	var sent int64 // the newest event passed on
	var retry <-chan time.Time
	for {
		select {
		case <-h.ctx.Done():
			return
		case <-h.wake:
		case <-retry:
		}
		retry = nil
		if sent == 0 {
			sent = h.first.Load() - 1
		}
		for sent < h.newest.Load() {
			page, err := h.st.EventsAfter(h.ctx, sent, store.Scope{}, pageSize)
			if err != nil {
				if h.ctx.Err() == nil {
					log.Printf("passing events on: %v", err)
					retry = time.After(retryAfter)
				}
				break
			}
			if len(page) == 0 {
				break
			}
			h.pass(page)
			sent = page[len(page)-1].ID
		}
	}
}

// pass hands each event to the subscriptions in its scope that started
// before it committed, and drops those whose buffer is full.
func (h *Hub) pass(events []store.Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, e := range events {
		for sub := range h.subs {
			if e.ID <= sub.from || !sub.scope.Matches(e) {
				continue
			}
			select {
			case sub.events <- e:
			default:
				h.drop(sub, ErrSlow)
			}
		}
	}
}

// drop ends a subscription with err. h.mu is held.
func (h *Hub) drop(sub *subscription, err error) {
	delete(h.subs, sub)
	sub.err = err
	close(sub.done)
}

// subscribe starts a subscription to the events in scope committed from now
// on; on a closed hub it has ended already.
func (h *Hub) subscribe(scope store.Scope) *subscription {
	sub := &subscription{scope: scope, events: make(chan store.Event, bufferSize), done: make(chan struct{})}
	h.mu.Lock()
	defer h.mu.Unlock()
	sub.from = h.newest.Load()
	if h.closed {
		sub.err = ErrClosed
		close(sub.done)
		return sub
	}
	h.subs[sub] = struct{}{}
	return sub
}

func (h *Hub) unsubscribe(sub *subscription) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.subs, sub)
}

// Close stops the hub and ends every feed with ErrClosed. Writes go on
// without it.
func (h *Hub) Close() {
	h.closeOnce.Do(func() {
		h.cancel()
		<-h.stopped
		h.mu.Lock()
		defer h.mu.Unlock()
		h.closed = true
		for sub := range h.subs {
			h.drop(sub, ErrClosed)
		}
	})
}

// Feed is the events of a scope after an event ID, as Follow starts it.
type Feed struct {
	h     *Hub
	sub   *subscription
	scope store.Scope
	after int64         // the newest event Next returned
	page  []store.Event // read from the log and not returned yet
	live  bool          // the log has been read up to the subscription
}

// Follow starts a feed of the events in scope after the event ID after. It
// subscribes before it reads the log, so no event is missed in between.
// Close it when done.
func (h *Hub) Follow(scope store.Scope, after int64) *Feed {
	return &Feed{h: h, sub: h.subscribe(scope), scope: scope, after: after}
}

// Next is the feed's next event: from the log while it has some after the
// last one returned, then each new one as it commits, skipping those the log
// gave already. It ends with ctx's error, ErrSlow when the follower fell
// behind, ErrClosed when the hub closed, or the log's read error.
func (f *Feed) Next(ctx context.Context) (store.Event, error) {
	for {
		select {
		case <-f.sub.done:
			return store.Event{}, f.sub.err
		default:
		}
		if len(f.page) > 0 {
			e := f.page[0]
			f.page = f.page[1:]
			f.after = e.ID
			return e, nil
		}
		if !f.live {
			page, err := f.h.st.EventsAfter(ctx, f.after, f.scope, pageSize)
			if err != nil {
				return store.Event{}, err
			}
			f.page, f.live = page, len(page) < pageSize
			continue
		}
		select {
		case <-f.sub.done:
			return store.Event{}, f.sub.err
		case <-ctx.Done():
			return store.Event{}, ctx.Err()
		case e := <-f.sub.events:
			if e.ID > f.after {
				f.after = e.ID
				return e, nil
			}
		}
	}
}

// Close ends the feed's subscription.
func (f *Feed) Close() {
	f.h.unsubscribe(f.sub)
}

// Wait is the first event in scope after the event ID after: one in the log,
// else the next one to commit. It ends with ctx's error when none comes
// first, and with ErrClosed when the hub closes.
func (h *Hub) Wait(ctx context.Context, scope store.Scope, after int64) (store.Event, error) {
	f := h.Follow(scope, after)
	defer f.Close()
	return f.Next(ctx)
}
