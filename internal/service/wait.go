package service

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/spiffa/spiffa/internal/agents"
	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/store"
)

const (
	// DefaultWait is how long a wait for feedback lasts unless the caller
	// says: within the wait limit of every client (agents.DefaultWaitLimit
	// is the shortest).
	DefaultWait = 55 * time.Second
	// MaxWait is the longest a wait for feedback lasts; a longer one is cut
	// to it.
	MaxWait = time.Hour
)

// MaxWaitOf is the longest an MCP wait for feedback lasts for the agent
// principalID: its client's wait limit from the client table
// (agents.WaitLimit), so that the client is answered before it gives up on
// the call, and never longer than MaxWait.
func MaxWaitOf(principalID string) time.Duration {
	return min(agents.WaitLimit(principalID), MaxWait)
}

// WaitInput is the feedback WaitForFeedback waits for.
type WaitInput struct {
	// Asset is the slug of the asset the feedback is on, "" for any.
	Asset string
	// Project keeps the feedback on the assets of a project (projectOf),
	// "" for any.
	Project string
	// Session is the caller's session, "default" when "".
	Session string
	// Timeout is how long to wait: DefaultWait for 0, at most MaxWait.
	Timeout time.Duration
}

// WaitForFeedback waits for the owner's first feedback in scope that is new
// to the caller's session: a thread or a comment the owner wrote, a verdict
// or a pick, or the owner's decision on one of the session's requests,
// whatever its asset or project (store.Scope.Requests). That is first the
// feedback the session holds (Held: its cursor passed it before the session
// saw it, see look), oldest first, then what comes after the session's
// cursor; a session that never looked waits for what comes from now on.
// Feedback that is news no longer is passed over (store.Answered): a thread
// or a comment on a thread that no longer awaits an agent, such as one an
// agent answered, and a request for changes an agent answered, with a newer
// version or a comment or a resolve on the asset; an approval, a pick or a
// decision is always given. Feedback, once given, is let go, even when a
// look of the session held it while the wait went on.
// Feedback from after the cursor moves the cursor to it, and the
// feedback out of scope the cursor passes is held, so the next wait waits
// for what comes after it and loses nothing; another session still gets
// it. It returns false when none came before the timeout, and then a
// session that never looked starts its cursor where the wait began, so that
// what came in between is new to it.
func (s *Service) WaitForFeedback(ctx context.Context, who Who, in WaitInput) (api.Feedback, bool, error) {
	if s.hub == nil {
		return api.Feedback{}, false, errors.New("waiting for feedback needs the hub (UseHub)")
	}
	if in.Timeout < 0 {
		return api.Feedback{}, false, invalidf("timeout: give the seconds to wait, at most %d", int(MaxWait.Seconds()))
	}
	timeout := min(cmp.Or(in.Timeout, DefaultWait), MaxWait)
	scope, err := s.EventScope(ctx, in.Project, in.Asset)
	if err != nil {
		return api.Feedback{}, false, err
	}
	session := cmp.Or(in.Session, defaultSession)
	scope.Feedback, scope.Requests = true, store.Requester{Principal: who.Principal.ID, Session: session}
	if f, found, err := s.heldFeedback(ctx, who, session, scope); found || err != nil {
		return f, found, err
	}
	after, err := s.st.Cursor(ctx, who.Principal.ID, session)
	if err != nil {
		return api.Feedback{}, false, err
	}
	fresh := after == 0
	if fresh {
		if after, err = s.st.LastEventID(ctx); err != nil {
			return api.Feedback{}, false, err
		}
	}
	waiting, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for from := after; ; {
		e, err := s.hub.Wait(waiting, scope, from)
		if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
			if fresh && after != 0 {
				err = s.st.Write(ctx, func(tx *store.Tx) error { return tx.SetCursor(who.Principal.ID, session, after) })
			} else {
				err = nil
			}
			return api.Feedback{}, false, err
		}
		if err != nil {
			return api.Feedback{}, false, err
		}
		answered, err := s.st.Answered(ctx, e.ID)
		if err != nil {
			return api.Feedback{}, false, err
		}
		if answered {
			from = e.ID
			continue
		}
		f, err := s.feedbackOf(ctx, e)
		if err != nil {
			return api.Feedback{}, false, err
		}
		// the session has seen what is in scope up to e; it holds the rest
		hold, err := s.unshown(ctx, after, e.ID, scope.Requests, scope.Matches)
		if err != nil {
			return api.Feedback{}, false, err
		}
		// with the caller's own context: a caller gone before the answer gets
		// the feedback again next time. e is given now, so the session lets
		// go of it, held by a look that passed it after the cursor was read.
		if err := s.moveCursor(ctx, who, session, e.ID, hold, []int64{e.ID}); err != nil {
			return api.Feedback{}, false, err
		}
		return f, true, nil
	}
}

// heldFeedback is the oldest feedback in scope that the session holds and
// that is still news, let go of as it is given; false when there is none.
func (s *Service) heldFeedback(ctx context.Context, who Who, session string, scope store.Scope) (api.Feedback, bool, error) {
	held, err := s.st.Held(ctx, who.Principal.ID, session)
	if err != nil {
		return api.Feedback{}, false, err
	}
	for _, e := range held {
		if !scope.Matches(e) {
			continue
		}
		answered, err := s.st.Answered(ctx, e.ID)
		if err != nil {
			return api.Feedback{}, false, err
		}
		var f api.Feedback
		if !answered {
			if f, err = s.feedbackOf(ctx, e); err != nil {
				return api.Feedback{}, false, err
			}
		}
		// given now, or answered since Held read it: held no longer
		if err := s.st.Write(ctx, func(tx *store.Tx) error { return tx.Release(who.Principal.ID, session, []int64{e.ID}) }); err != nil {
			return api.Feedback{}, false, err
		}
		if !answered {
			return f, true, nil
		}
	}
	return api.Feedback{}, false, nil
}

// feedbackOf is a feedback event with what it is about: the thread of a
// thread or a comment, as it is now, placed on its asset's latest version
// as get_thread places it; the verdict or the pick, the newest on its
// version when the event was recorded; the request a decision decided;
// the write of assets.json an approval or an assets.written carries.
func (s *Service) feedbackOf(ctx context.Context, e store.Event) (api.Feedback, error) {
	f := api.Feedback{Event: EventOf(e)}
	switch e.Type {
	case "request.decided":
		var decision struct {
			Request string `json:"request"`
		}
		if err := json.Unmarshal(e.Payload, &decision); err != nil {
			return api.Feedback{}, fmt.Errorf("reading decision %d: %w", e.ID, err)
		}
		r, err := s.st.Request(ctx, decision.Request)
		if err != nil {
			return api.Feedback{}, err
		}
		decided := s.apiRequest(r)
		f.Request = &decided
	case "thread.created", "comment.created":
		th, err := s.st.FindThread(ctx, e.ThreadID)
		if errors.Is(err, store.ErrNotFound) {
			return f, nil // deleted since
		}
		if err != nil {
			return api.Feedback{}, err
		}
		t, err := s.placed(ctx, th, 0)
		if err != nil {
			return api.Feedback{}, err
		}
		f.Thread = &t
	case "assets.written":
		if err := assetsFileOf(e, &f); err != nil {
			return api.Feedback{}, err
		}
	case "verdict.added", "pick.added":
		if err := assetsFileOf(e, &f); err != nil {
			return api.Feedback{}, err
		}
		asset, err := s.assetByID(ctx, e.AssetID)
		if err != nil {
			return api.Feedback{}, err
		}
		d, err := s.versionDetail(ctx, asset, e.VersionNumber)
		if err != nil {
			return api.Feedback{}, err
		}
		if e.Type == "verdict.added" {
			f.Verdict = newestAt(d.Verdicts, e.At, func(v api.Verdict) string { return v.Created })
			break
		}
		if f.Pick = newestAt(d.Picks, e.At, func(p api.Pick) string { return p.Created }); f.Pick != nil {
			for i := range d.Files {
				if d.Files[i].ID == f.Pick.File {
					f.File = &d.Files[i]
				}
			}
		}
	}
	return f, nil
}

// assetsFileOf sets f.AssetsFile to the write of assets.json the event e
// carries ({"assetsFile"}), if any.
func assetsFileOf(e store.Event, f *api.Feedback) error {
	var p struct {
		AssetsFile *api.AssetsWrite `json:"assetsFile"`
	}
	if len(e.Payload) > 0 {
		if err := json.Unmarshal(e.Payload, &p); err != nil {
			return fmt.Errorf("reading the payload of event %d: %w", e.ID, err)
		}
	}
	f.AssetsFile = p.AssetsFile
	return nil
}

// newestAt is the last of list, oldest first, made (a store.Now time) at
// or before at: what an event recorded at at is about, as each is recorded
// just before its event. It is nil when there is none.
func newestAt[T any](list []T, at string, made func(T) string) *T {
	var newest *T
	for i := range list {
		if made(list[i]) <= at {
			newest = &list[i]
		}
	}
	return newest
}
