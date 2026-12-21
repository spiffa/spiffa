package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
)

// Event is one entry of the event log, such as version.published or
// comment.created. IDs grow with each event, so a reader resumes after the
// last ID it saw.
type Event struct {
	ID        int64
	At        string
	ActorID   string
	Type      string
	AssetID   string
	VersionID string
	ThreadID  string
	CommentID string
	Payload   json.RawMessage
	// AssetSlug, AssetProject, the handle of that project (AssetHandle),
	// VersionNumber and ActorKind (owner, agent or viewer) are read with
	// the event; Emit ignores them.
	AssetSlug     string
	AssetProject  string
	AssetHandle   string
	VersionNumber int
	ActorKind     string
}

// Scope picks events; the zero Scope is every event.
type Scope struct {
	AssetID string
	// Project keeps the events on the assets of a project.
	Project string
	// Feedback keeps the owner's feedback only: the threads, comments,
	// verdicts and picks the owner wrote, and the owner's writes of
	// assets.json.
	Feedback bool
	// Requests also keeps the request.decided events whose payload names
	// this principal and session, whatever their asset or project: the
	// decisions on that session's requests. The zero Requester adds none.
	Requests Requester
}

// Requester is an agent's principal and session, which its requests name
// and whose waits hear of the decisions on them.
type Requester struct{ Principal, Session string }

// decided tells whether e is a decision on one of r's requests: a
// request.decided event whose payload names r's principal and session.
func (r Requester) decided(e Event) bool {
	if r.Principal == "" || e.Type != "request.decided" {
		return false
	}
	var p struct {
		Principal string `json:"principal"`
		Session   string `json:"session"`
	}
	return json.Unmarshal(e.Payload, &p) == nil && p.Principal == r.Principal && p.Session == r.Session
}

// feedbackTypes are the events that are feedback when the owner writes
// them; assets.written is a write of assets.json on the owner's act.
var feedbackTypes = []string{"thread.created", "comment.created", "verdict.added", "pick.added", "assets.written"}

// feedbackTypesJSON is feedbackTypes as a JSON array, for EventsAfter's SQL.
var feedbackTypesJSON = func() string {
	b, _ := json.Marshal(feedbackTypes) // a list of strings always marshals
	return string(b)
}()

// Matches tells whether an event read from the log is in the scope: the
// filter EventsAfter applies, for an event read without it.
func (s Scope) Matches(e Event) bool {
	inScope := (s.AssetID == "" || e.AssetID == s.AssetID) &&
		(s.Project == "" || e.AssetProject == s.Project) &&
		(!s.Feedback || e.ActorKind == "owner" && slices.Contains(feedbackTypes, e.Type))
	return inScope || s.Requests.decided(e)
}

// Emit appends e to the event log inside the transaction and returns its ID.
// At is now unless it was given, and an empty Payload is {}. An event with an
// actor on an asset marks the asset active at At (TouchAsset); one without,
// such as a code version Spiffa records on a read, or an import's
// import.batch and import.done, does not. When the transaction rolls back,
// the event goes with it. In a quiet transaction (Quiet) it records nothing
// and returns 0.
func (tx *Tx) Emit(e Event) (int64, error) {
	if tx.quiet {
		return 0, nil
	}
	if e.Type == "" {
		return 0, errors.New("an event needs a type")
	}
	if len(e.Payload) > 0 && !json.Valid(e.Payload) {
		return 0, fmt.Errorf("recording %s: the payload is not JSON", e.Type)
	}
	if e.At == "" {
		e.At = Now()
	}
	res, err := tx.tx.ExecContext(tx.ctx, `INSERT INTO events (at, actor_id, type, asset_id, version_id, thread_id, comment_id, payload)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		e.At, orNull(e.ActorID), e.Type, orNull(e.AssetID), orNull(e.VersionID), orNull(e.ThreadID), orNull(e.CommentID), jsonOr(e.Payload))
	if err != nil {
		return 0, fmt.Errorf("recording %s: %w", e.Type, err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("recording %s: %w", e.Type, err)
	}
	if e.ActorID != "" && e.AssetID != "" {
		if err := tx.MarkActive(e.AssetID, e.At); err != nil {
			return 0, err
		}
	}
	tx.events = append(tx.events, id)
	return id, nil
}

// eventsFrom selects events as EventsAfter and Held read them, with their
// asset's slug, project and its handle, their version's number and their actor's kind;
// a query goes on with its joins and its WHERE clause.
const eventsFrom = `SELECT e.id, e.at, coalesce(e.actor_id, ''), e.type, coalesce(e.asset_id, ''),
		coalesce(e.version_id, ''), coalesce(e.thread_id, ''), coalesce(e.comment_id, ''), e.payload,
		coalesce(a.slug, ''), coalesce(a.project, ''), coalesce((SELECT ph.handle FROM projects ph WHERE ph.id = a.project), ''),
		coalesce(v.number, 0), coalesce(p.kind, '')
	FROM events e LEFT JOIN assets a ON a.id = e.asset_id LEFT JOIN versions v ON v.id = e.version_id
		LEFT JOIN principals p ON p.id = e.actor_id`

// EventsAfter returns the events in scope with an ID above after, oldest
// first, at most limit of them (0 is no limit).
func (s *Store) EventsAfter(ctx context.Context, after int64, scope Scope, limit int) ([]Event, error) {
	if limit <= 0 {
		limit = -1 // SQLite's "no limit"
	}
	return s.eventsIn(ctx, after, scope, "e.id", limit)
}

// NewestEvent returns the newest event in scope, alone, or none when the
// scope has none.
func (s *Store) NewestEvent(ctx context.Context, scope Scope) ([]Event, error) {
	return s.eventsIn(ctx, 0, scope, "e.id DESC", 1)
}

// eventsIn reads the events in scope with an ID above after, in order, at
// most limit of them (-1 is no limit).
func (s *Store) eventsIn(ctx context.Context, after int64, scope Scope, order string, limit int) ([]Event, error) {
	// Scope.Matches is the same filter in Go
	rows, err := s.read.QueryContext(ctx, eventsFrom+`
		WHERE e.id > ?1 AND (((?2 = '' OR e.asset_id = ?2) AND (?3 = '' OR a.project = ?3)
				AND (NOT ?4 OR p.kind = 'owner' AND e.type IN (SELECT value FROM json_each(?5))))
			OR (?7 <> '' AND e.type = 'request.decided'
				AND json_extract(e.payload, '$.principal') = ?7 AND json_extract(e.payload, '$.session') = ?8))
		ORDER BY `+order+` LIMIT ?6`,
		after, scope.AssetID, scope.Project, scope.Feedback, feedbackTypesJSON, limit, scope.Requests.Principal, scope.Requests.Session)
	if err != nil {
		return nil, fmt.Errorf("reading events: %w", err)
	}
	return scanEvents(rows)
}

// scanEvents reads the events an eventsFrom query selects, and closes rows.
func scanEvents(rows *sql.Rows) ([]Event, error) {
	defer rows.Close()
	var out []Event
	for rows.Next() {
		var e Event
		var payload string
		if err := rows.Scan(&e.ID, &e.At, &e.ActorID, &e.Type, &e.AssetID, &e.VersionID, &e.ThreadID, &e.CommentID, &payload,
			&e.AssetSlug, &e.AssetProject, &e.AssetHandle, &e.VersionNumber, &e.ActorKind); err != nil {
			return nil, fmt.Errorf("reading events: %w", err)
		}
		e.Payload = json.RawMessage(payload)
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading events: %w", err)
	}
	return out, nil
}

// LastEventID is the ID of the newest event, 0 before the first.
func (s *Store) LastEventID(ctx context.Context) (int64, error) {
	var id int64
	if err := s.read.QueryRowContext(ctx, "SELECT coalesce(max(id), 0) FROM events").Scan(&id); err != nil {
		return 0, fmt.Errorf("reading the newest event: %w", err)
	}
	return id, nil
}

// Cursor is the last event a principal's session has seen, 0 for a session
// that has seen none. A cursor only decides what counts as new for that
// session; it hides nothing from another.
func (s *Store) Cursor(ctx context.Context, principalID, session string) (int64, error) {
	var id int64
	err := s.read.QueryRowContext(ctx, "SELECT last_event_id FROM cursors WHERE principal_id = ? AND session = ?", principalID, session).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("reading the cursor of %s: %w", session, err)
	}
	return id, nil
}

// SetCursor records the last event a principal's session has seen. A
// cursor only moves on: a write behind it, from a wait or a look that read
// the cursor before another moved it further, keeps it where it is, so the
// session is never given again what it was given.
func (tx *Tx) SetCursor(principalID, session string, lastEventID int64) error {
	err := tx.exec(`INSERT INTO cursors (principal_id, session, last_event_id, updated) VALUES (?, ?, ?, ?)
		ON CONFLICT (principal_id, session) DO UPDATE SET last_event_id = max(last_event_id, excluded.last_event_id), updated = excluded.updated`,
		principalID, session, lastEventID, Now())
	if err != nil {
		return fmt.Errorf("moving the cursor of %s: %w", session, err)
	}
	return nil
}

// StartCursor starts a principal's session's cursor at an event, unless
// the session's cursor has started.
func (tx *Tx) StartCursor(principalID, session string, lastEventID int64) error {
	err := tx.exec("INSERT OR IGNORE INTO cursors (principal_id, session, last_event_id, updated) VALUES (?, ?, ?, ?)",
		principalID, session, lastEventID, Now())
	if err != nil {
		return fmt.Errorf("starting the cursor of %s: %w", session, err)
	}
	return nil
}

// answeredFeedback picks, from events e, the owner's feedback that is news
// no longer: a thread or a comment on a thread that no longer awaits an
// agent (answered, resolved or deleted), and a request for changes on a
// version that no longer awaits one (versions_awaiting_agent: a newer
// version that is neither a draft nor withdrawn, or an agent's comment or
// resolve after it) or never did (a withdrawn version).
// A verdict event's verdict is the newest on its version made at or before
// the event, as the service reads it; an approval, a decline and a pick
// are always news. A query that uses it starts withReviewState.
const answeredFeedback = `(e.type IN ('thread.created', 'comment.created')
		AND coalesce(e.thread_id, '') NOT IN (SELECT thread_id FROM threads_awaiting_agent)
	OR e.type = 'verdict.added'
		AND coalesce(e.version_id, '') NOT IN (SELECT version_id FROM versions_awaiting_agent)
		AND coalesce((SELECT r.verdict FROM reviews r WHERE r.version_id = e.version_id AND r.created <= e.at
			ORDER BY r.created DESC, r.rowid DESC LIMIT 1), '') = 'changes_requested')`

// Answered tells whether the event id, the owner's feedback, is news no
// longer (answeredFeedback).
func (s *Store) Answered(ctx context.Context, id int64) (bool, error) {
	var answered bool
	err := s.read.QueryRowContext(ctx, withReviewState+`SELECT EXISTS (SELECT 1 FROM events e WHERE e.id = ? AND `+answeredFeedback+`)`, id).
		Scan(&answered)
	if err != nil {
		return false, fmt.Errorf("reading whether feedback %d is answered: %w", id, err)
	}
	return answered, nil
}

// Hold keeps the events ids, the owner's feedback that a principal's
// session's cursor passed before the session saw it, for the session. It
// keeps only those beyond the session's cursor as this write finds it: one
// at or below it was given, shown or held by the wait or the look that
// moved the cursor there after the caller read it. So the caller holds
// before it moves the cursor (SetCursor), in the same write.
func (tx *Tx) Hold(principalID, session string, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	list, err := json.Marshal(ids)
	if err == nil {
		err = tx.exec(`INSERT OR IGNORE INTO held (principal_id, session, event_id) SELECT ?1, ?2, value FROM json_each(?3)
			WHERE value > coalesce((SELECT last_event_id FROM cursors WHERE principal_id = ?1 AND session = ?2), 0)`,
			principalID, session, string(list))
	}
	if err != nil {
		return fmt.Errorf("holding feedback for %s: %w", session, err)
	}
	return nil
}

// Release lets go of the events ids a principal's session holds, as the
// session has seen them, and of those that are news no longer
// (answeredFeedback).
func (tx *Tx) Release(principalID, session string, ids []int64) error {
	list, err := json.Marshal(append([]int64{}, ids...)) // [] rather than null
	if err == nil {
		err = tx.exec(withReviewState+`DELETE FROM held WHERE principal_id = ?1 AND session = ?2
			AND (event_id IN (SELECT value FROM json_each(?3))
				OR EXISTS (SELECT 1 FROM events e WHERE e.id = held.event_id AND `+answeredFeedback+`))`,
			principalID, session, string(list))
	}
	if err != nil {
		return fmt.Errorf("letting go of feedback for %s: %w", session, err)
	}
	return nil
}

// Held returns the events a principal's session holds (Hold), oldest
// first, read as EventsAfter reads them, but for those that are news no
// longer (answeredFeedback).
func (s *Store) Held(ctx context.Context, principalID, session string) ([]Event, error) {
	rows, err := s.read.QueryContext(ctx, withReviewState+eventsFrom+`
		JOIN held h ON h.event_id = e.id
		WHERE h.principal_id = ? AND h.session = ? AND NOT (`+answeredFeedback+`)
		ORDER BY e.id`, principalID, session)
	if err != nil {
		return nil, fmt.Errorf("reading the feedback %s holds: %w", session, err)
	}
	return scanEvents(rows)
}
