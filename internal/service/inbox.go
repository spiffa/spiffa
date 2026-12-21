package service

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spiffa/spiffa/internal/api"
	"github.com/spiffa/spiffa/internal/store"
)

// maxEvents is the most events one Events call returns; a reader goes on
// after the last ID it got.
const maxEvents = 500

// Events lists the events after the event ID after, on the asset with that
// slug in the project ref names or on any for "", oldest first, at most
// maxEvents of them.
func (s *Service) Events(ctx context.Context, project string, after int64, slug string) ([]api.Event, error) {
	return s.events(ctx, project, slug, func(scope store.Scope) ([]store.Event, error) {
		return s.st.EventsAfter(ctx, after, scope, maxEvents)
	})
}

// NewestEvent lists the newest event on the asset with that slug in the
// project ref names, or on any for "", alone, or none: where a reader that
// has seen none starts.
func (s *Service) NewestEvent(ctx context.Context, project, slug string) ([]api.Event, error) {
	return s.events(ctx, project, slug, func(scope store.Scope) ([]store.Event, error) {
		return s.st.NewestEvent(ctx, scope)
	})
}

// events are the events read in the scope of the asset with that slug in
// the project ref names.
func (s *Service) events(ctx context.Context, project, slug string, read func(store.Scope) ([]store.Event, error)) ([]api.Event, error) {
	scope, err := s.EventScope(ctx, project, slug)
	if err != nil {
		return nil, err
	}
	events, err := read(scope)
	if err != nil {
		return nil, err
	}
	out := make([]api.Event, len(events))
	for i, e := range events {
		out[i] = EventOf(e)
	}
	return out, nil
}

// EventScope is the scope of the events on the asset with that slug (any
// for "") in the project ref names (any for ""): a handle (ScopeOf), or a
// folder read as the inbox reads it (projectOf); an unknown asset is a
// store.ErrNotFound.
func (s *Service) EventScope(ctx context.Context, project, slug string) (store.Scope, error) {
	project, slug = qualified(project, slug)
	var id, lookup string
	var err error
	if filepath.IsAbs(project) {
		id, err = s.projectNamed(ctx, project)
		lookup = id
	} else {
		var sc Scope
		sc, err = s.ScopeOf(ctx, project)
		id, lookup = sc.ID, sc.lookup()
	}
	if err != nil {
		return store.Scope{}, err
	}
	scope := store.Scope{Project: id}
	if slug != "" {
		asset, err := s.assetIn(ctx, lookup, slug)
		if err != nil {
			return store.Scope{}, err
		}
		// the asset may be in no project, which a project's lookup finds too
		scope.AssetID, scope.Project = asset.ID, asset.Project
	}
	return scope, nil
}

// LastEventID is the ID of the newest event, 0 before the first.
func (s *Service) LastEventID(ctx context.Context) (int64, error) {
	return s.st.LastEventID(ctx)
}

// EventOf is an event of the log as the API answers it.
func EventOf(e store.Event) api.Event {
	return api.Event{ID: e.ID, At: e.At, Actor: e.ActorID, Type: e.Type, Asset: e.AssetSlug, Handle: e.AssetHandle, Version: e.VersionNumber,
		Thread: e.ThreadID, Comment: e.CommentID}
}

// defaultSession is the session of a caller that names none.
const defaultSession = "default"

// Inbox is what awaits an agent's answer in a project (all projects for
// ""): per asset, by slug, the threads whose newest comment is the owner's
// and the verdicts that asked for changes, and how many of them are new to
// the caller's session: with an event since it last looked, or with
// feedback it holds. Looking moves the session's cursor, so the next look
// counts only what is new since (look); it hides nothing from another
// session, nor from this session's waits.
func (s *Service) Inbox(ctx context.Context, who Who, project, session string) (api.Inbox, error) {
	project, err := s.projectNamed(ctx, project)
	if err != nil {
		return api.Inbox{}, err
	}
	var in api.Inbox
	err = s.look(ctx, who, session, func(cursor int64, held []store.Event) (func(store.Event) bool, func(store.Event) bool, error) {
		threads, verdicts, err := s.awaiting(ctx, project, 0)
		if err != nil {
			return nil, nil, err
		}
		newThreads, newVerdicts := threads, verdicts
		if cursor != 0 {
			if newThreads, newVerdicts, err = s.awaiting(ctx, project, cursor); err != nil {
				return nil, nil, err
			}
			for _, e := range held {
				if slug, ok := threads[e.ThreadID]; ok && onThread(e) {
					newThreads[e.ThreadID] = slug
				}
				if slug, ok := verdicts[e.VersionID]; ok && e.Type == "verdict.added" {
					newVerdicts[e.VersionID] = slug
				}
			}
		}
		in = inbox(threads, verdicts, newThreads, newVerdicts)
		return func(e store.Event) bool {
			_, thread := newThreads[e.ThreadID]
			_, verdict := newVerdicts[e.VersionID]
			return onThread(e) && thread || e.Type == "verdict.added" && verdict
		}, nil, nil
	})
	return in, err
}

// inbox counts, per asset, the threads and verdicts that await an agent,
// and those of them that are new: each by its id (a verdict by its
// version's), with its asset's qualifiedName. An asset is named by its
// slug, or, when another asset in the inbox has that slug too (in another
// project), by its qualifiedName.
func inbox(threads, verdicts, newThreads, newVerdicts map[string]string) api.Inbox {
	assets := map[string]*api.InboxAsset{}
	at := func(slug string) *api.InboxAsset {
		if assets[slug] == nil {
			assets[slug] = &api.InboxAsset{Asset: slug}
		}
		return assets[slug]
	}
	for _, slug := range threads {
		at(slug).Threads++
	}
	for _, slug := range verdicts {
		at(slug).Verdicts++
	}
	for _, news := range []map[string]string{newThreads, newVerdicts} {
		for _, slug := range news {
			at(slug).New++
		}
	}
	bySlug := map[string]int{}
	for name := range assets {
		_, slug, _ := strings.Cut(name, ":")
		bySlug[slug]++
	}
	for name, a := range assets {
		if _, slug, _ := strings.Cut(name, ":"); bySlug[slug] == 1 {
			a.Asset = slug
		}
	}
	in := api.Inbox{Awaiting: []api.InboxAsset{}, NewSince: len(newThreads) + len(newVerdicts)}
	for _, a := range assets {
		in.Awaiting = append(in.Awaiting, *a)
	}
	slices.SortFunc(in.Awaiting, func(a, b api.InboxAsset) int { return cmp.Compare(a.Asset, b.Asset) })
	return in
}

// look runs read with the last event the caller's session (default
// "default") has seen, 0 for a session that never looked, and the owner's
// feedback the session holds (Held). read answers which feedback it showed
// the session (shown), and which of what was new to it, it left out (left,
// nil for none), as a list cut short does. Then look moves the session's
// cursor to the newest event, read before read runs, so that an event
// during the read counts as new again next time rather than never. The
// feedback the cursor passes that read did not show, with the decisions on
// the session's requests, is held for the session, so that its next wait
// gives it and its next look counts it as new, rather than never; the held
// feedback read showed is let go. A session that never looked holds none of
// what came before, as it was all new to it, but for the feedback read left
// out.
func (s *Service) look(ctx context.Context, who Who, session string, read func(cursor int64, held []store.Event) (shown, left func(store.Event) bool, err error)) error {
	session = cmp.Or(session, defaultSession)
	requester := store.Requester{Principal: who.Principal.ID, Session: session}
	last, err := s.st.LastEventID(ctx)
	if err != nil {
		return err
	}
	cursor, err := s.st.Cursor(ctx, who.Principal.ID, session)
	if err != nil {
		return err
	}
	held, err := s.st.Held(ctx, who.Principal.ID, session)
	if err != nil {
		return err
	}
	shown, left, err := read(cursor, held)
	if err != nil {
		return err
	}
	var hold, release []int64
	for _, e := range held {
		if shown(e) {
			release = append(release, e.ID)
		}
	}
	switch {
	case cursor != 0:
		hold, err = s.unshown(ctx, cursor, last, requester, shown)
	case left != nil:
		hold, err = s.unshown(ctx, 0, last, requester, func(e store.Event) bool { return !left(e) })
	}
	if err != nil {
		return err
	}
	if last == cursor && len(release) == 0 {
		return nil
	}
	return s.moveCursor(ctx, who, session, last, hold, release)
}

// unshown is the owner's feedback after the event from, up to the event
// to, with the decisions on requester's requests, that shown leaves out:
// what a session whose cursor moves over it passes without seeing it.
func (s *Service) unshown(ctx context.Context, from, to int64, requester store.Requester, shown func(store.Event) bool) ([]int64, error) {
	events, err := s.st.EventsAfter(ctx, from, store.Scope{Feedback: true, Requests: requester}, 0)
	if err != nil {
		return nil, err
	}
	var out []int64
	for _, e := range events {
		if e.ID > to {
			break
		}
		if !shown(e) {
			out = append(out, e.ID)
		}
	}
	return out, nil
}

// moveCursor moves a session's cursor to the event to, and in the same
// write holds the feedback hold for the session and lets go of the held
// feedback release (and of what is news no longer).
func (s *Service) moveCursor(ctx context.Context, who Who, session string, to int64, hold, release []int64) error {
	return s.st.Write(ctx, func(tx *store.Tx) error {
		if err := tx.Hold(who.Principal.ID, session, hold); err != nil {
			return err
		}
		if err := tx.Release(who.Principal.ID, session, release); err != nil {
			return err
		}
		return tx.SetCursor(who.Principal.ID, session, to)
	})
}

// onThread tells whether an event of the owner's feedback is a thread or a
// comment, on the thread e.ThreadID.
func onThread(e store.Event) bool {
	return e.Type == "thread.created" || e.Type == "comment.created"
}

// awaiting is each thread and each verdict in a project that awaits an
// agent's answer and had an event after since (0: any): the asset's slug
// by the thread's id, and by the verdict's version's id.
func (s *Service) awaiting(ctx context.Context, project string, since int64) (threads, verdicts map[string]string, err error) {
	ths, err := s.st.Threads(ctx, store.ThreadQuery{AwaitingAgent: true, Project: project, Since: since})
	if err != nil {
		return nil, nil, err
	}
	vs, err := s.st.VerdictsAwaitingAgent(ctx, store.VerdictQuery{Project: project, Since: since})
	if err != nil {
		return nil, nil, err
	}
	threads, verdicts = map[string]string{}, map[string]string{}
	for _, th := range ths {
		threads[th.ID] = qualifiedName(th.AssetHandle, th.AssetSlug)
	}
	for _, v := range vs {
		verdicts[v.VersionID] = qualifiedName(v.AssetHandle, v.AssetSlug)
	}
	return threads, verdicts, nil
}

// qualifiedName is an asset's slug named with its project's handle,
// <handle>:<slug>, or NoProjectRef:<slug> for an asset in no project
// (qualified).
func qualifiedName(handle, slug string) string {
	return cmp.Or(handle, NoProjectRef) + ":" + slug
}

// maxBriefLines is the most lines Brief writes.
const maxBriefLines = 10

// Brief is an inbox as at most maxBriefLines lines of text (InboxText).
func Brief(in api.Inbox) string {
	return InboxText(in, maxBriefLines)
}

// ProjectBrief is the Inbox of the project as Brief puts it, with the
// project's handle and the text of its approved guide, so that the
// SessionStart hook gets both in one request: none for a call in no
// project, or in one Spiffa has no row of yet. The guide is the approved
// one, which only the owner's allow changes, so its settings are not read
// again.
func (s *Service) ProjectBrief(ctx context.Context, who Who, project, session string) (api.Brief, error) {
	in, err := s.Inbox(ctx, who, project, session)
	if err != nil {
		return api.Brief{}, err
	}
	out := api.Brief{Brief: Brief(in)}
	id, err := s.projectNamed(ctx, project)
	if err != nil || id == "" {
		return out, err
	}
	p, err := s.st.Project(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return out, nil
	}
	if err != nil {
		return api.Brief{}, err
	}
	settings, _ := projectSettings(p, s.baseOf(ctx, p), s.cfg.Home) // the guide, which settings Spiffa cannot read have none of
	out.Handle = p.Handle
	if settings != nil {
		out.Guide = settings.Guide
	}
	return out, nil
}

// InboxText is an inbox as text: how much awaits an agent's answer and how
// much of it is new, then a line per asset; when there are more than
// maxLines lines in all, the last says how many assets are left out (0:
// none is). It is "" when nothing awaits.
func InboxText(in api.Inbox, maxLines int) string {
	if len(in.Awaiting) == 0 {
		return ""
	}
	var threads, verdicts int
	for _, a := range in.Awaiting {
		threads, verdicts = threads+a.Threads, verdicts+a.Verdicts
	}
	verb := "await"
	if threads+verdicts == 1 {
		verb = "awaits"
	}
	head := fmt.Sprintf("Spiffa: %s %s an agent's answer", strings.Join(awaitingWords(threads, verdicts), " and "), verb)
	if in.NewSince > 0 {
		head += fmt.Sprintf(" (%d new for this session)", in.NewSince)
	}
	lines := []string{head + "."}
	shown := in.Awaiting
	if maxLines > 0 && len(shown) > maxLines-1 {
		shown = shown[:maxLines-2]
	}
	for _, a := range shown {
		line := "- " + a.Asset + ": " + strings.Join(awaitingWords(a.Threads, a.Verdicts), ", ")
		if a.New > 0 {
			line += fmt.Sprintf(" (%d new)", a.New)
		}
		lines = append(lines, line)
	}
	if more := len(in.Awaiting) - len(shown); more > 0 {
		lines = append(lines, fmt.Sprintf("- and %d more assets", more))
	}
	return strings.Join(lines, "\n")
}

// awaitingWords are "n threads" and "m verdicts", each left out when 0.
func awaitingWords(threads, verdicts int) []string {
	var out []string
	for _, c := range []struct {
		n    int
		word string
	}{{threads, "thread"}, {verdicts, "verdict"}} {
		switch {
		case c.n == 1:
			out = append(out, "1 "+c.word)
		case c.n > 1:
			out = append(out, fmt.Sprintf("%d %ss", c.n, c.word))
		}
	}
	return out
}
