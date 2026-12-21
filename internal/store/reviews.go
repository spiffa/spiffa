package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// withReviewState starts a query with the rules for a version's verdict and
// for what awaits an agent, as common table expressions, so that every list
// counts by the same rules. A query uses the ones it names; SQLite skips
// the rest. Nothing on an archived asset awaits an agent.
//
//   - latest_verdicts: each version's latest verdict, the one added last
//     (rowid: the one writer's order, which a clock that steps back does
//     not change, unlike created).
//   - open_threads: the threads that are open, with the kind of whoever
//     wrote their newest comment (last), the one added last. An imported
//     thread is one of them while it is unread (import_unread), or once
//     someone writes in it after the import: its newest comment is not
//     imported.
//   - threads_awaiting_agent: the open threads whose newest comment is an
//     owner's.
//   - threads_awaiting_owner: the open threads whose newest comment is an
//     agent's.
//   - versions_awaiting_owner: the latest version of each asset that is
//     not archived (the newest that is neither a draft nor withdrawn) while
//     it has no verdict. An imported one (ImportTool), which its source
//     gave no verdict, is not among them until something new happens on
//     the asset after the import (newSinceImport).
//   - versions_awaiting_agent: the versions that are neither drafts nor
//     withdrawn (a withdrawn version answers nothing and is never the live
//     one) and whose latest verdict asks for changes, until an agent
//     answers it: an agent writes on any of the asset's threads
//     after the verdict, an agent resolves any of them after it, a newer
//     version that is neither a draft nor withdrawn comes after it (one that
//     came before, as the owner still looked at the older one, answers
//     nothing; one in the same millisecond counts), or the owner gives a
//     verdict on such a newer version after it (the owner moved on).
const withReviewState = `WITH
	latest_verdicts AS (
		SELECT id, version_id, reviewer_id, verdict, body, created FROM (
			SELECT r.*, row_number() OVER (PARTITION BY r.version_id ORDER BY r.rowid DESC) AS n
			FROM reviews r)
		WHERE n = 1),
	open_threads AS (
		SELECT t.id AS thread_id, t.asset_id, newest.kind AS last FROM threads t
		JOIN assets a ON a.id = t.asset_id
		JOIN (SELECT c.thread_id, c.imported, p.kind, row_number() OVER (PARTITION BY c.thread_id ORDER BY c.rowid DESC) AS n
			FROM comments c JOIN principals p ON p.id = c.author_id) newest ON newest.thread_id = t.id AND newest.n = 1
		WHERE a.archived IS NULL AND t.status = 'open' AND (newest.imported = 0 OR t.import_unread = 1)),
	threads_awaiting_agent AS (SELECT thread_id, asset_id FROM open_threads WHERE last = 'owner'),
	threads_awaiting_owner AS (SELECT thread_id, asset_id FROM open_threads WHERE last = 'agent'),
	versions_awaiting_owner AS (
		SELECT v.id AS version_id, v.asset_id FROM assets a
		JOIN versions v ON v.id = (
			SELECT nv.id FROM versions nv WHERE nv.asset_id = a.id AND nv.draft = 0 AND nv.withdrawn IS NULL ORDER BY nv.number DESC LIMIT 1)
		WHERE a.archived IS NULL AND NOT EXISTS (SELECT 1 FROM latest_verdicts lv WHERE lv.version_id = v.id)
			AND (json_extract(v.source, '$.tool') IS NOT '` + ImportTool + `' OR EXISTS (` + newSinceImport + `))),
	versions_awaiting_agent AS (
		SELECT v.id AS version_id, v.asset_id, lv.id AS verdict_id FROM versions v
		JOIN assets a ON a.id = v.asset_id
		JOIN latest_verdicts lv ON lv.version_id = v.id
		WHERE a.archived IS NULL AND v.draft = 0 AND v.withdrawn IS NULL AND lv.verdict = 'changes_requested'
			AND NOT EXISTS (SELECT 1 FROM versions newer WHERE newer.asset_id = v.asset_id AND newer.number > v.number
				AND newer.draft = 0 AND newer.withdrawn IS NULL AND newer.created >= lv.created)
			AND NOT EXISTS (SELECT 1 FROM versions nv JOIN reviews r ON r.version_id = nv.id
				WHERE nv.asset_id = v.asset_id AND nv.number > v.number AND nv.draft = 0 AND nv.withdrawn IS NULL
					AND r.created > lv.created)
			AND NOT EXISTS (SELECT 1 FROM threads t JOIN comments c ON c.thread_id = t.id JOIN principals p ON p.id = c.author_id
				WHERE t.asset_id = v.asset_id AND p.kind = 'agent' AND c.created > lv.created)
			AND NOT EXISTS (SELECT 1 FROM threads t JOIN principals p ON p.id = t.resolved_by
				WHERE t.asset_id = v.asset_id AND p.kind = 'agent' AND t.resolved_at > lv.created))
`

// Verdict is a reviewer's judgement of a version.
type Verdict struct {
	ID         string
	VersionID  string
	ReviewerID string
	Value      string // approved, changes_requested or declined
	Body       string // the summary
	Created    string
	// ClientID is the page's id for the verdict, so a retried POST finds the
	// verdict it recorded; AddVerdict returns it, the lists do not read it.
	ClientID string
	// AssetSlug and AssetHandle, the handle of the asset's project ("" for
	// none), are read by VerdictsAwaitingAgent.
	AssetSlug, AssetHandle string
}

// VerdictQuery picks the verdicts VerdictsAwaitingAgent returns. Empty
// fields match all.
type VerdictQuery struct {
	AssetID string
	Project string // the asset's project
	// Since keeps the verdicts on versions that got a verdict after this
	// event ID.
	Since int64
}

// verdictValues are the values a verdict can have; the reviews table's CHECK
// lists the same.
var verdictValues = []string{"approved", "changes_requested", "declined"}

// AddVerdict records a verdict on a version and returns it with its ID, and
// with Created set to now unless it was given. A draft gets no verdict. A
// verdict with the same ClientID is returned as it is, so a retry records
// no second verdict and no second event.
func (tx *Tx) AddVerdict(v Verdict) (Verdict, error) {
	existing, err := tx.byClientID("reviews", v.ClientID)
	if err != nil {
		return Verdict{}, err
	}
	if existing != "" {
		found, err := scanVerdict(tx.tx.QueryRowContext(tx.ctx, "SELECT "+verdictColumns+" FROM reviews WHERE id = ?", existing))
		if err != nil {
			return Verdict{}, fmt.Errorf("reading verdict %s: %w", existing, err)
		}
		found.ClientID = v.ClientID
		return found, nil
	}
	if !slices.Contains(verdictValues, v.Value) {
		return Verdict{}, invalidf("verdict %q: give one of %s", v.Value, strings.Join(verdictValues, ", "))
	}
	ver, err := tx.version(v.VersionID)
	if err != nil {
		return Verdict{}, err
	}
	if ver.Draft {
		return Verdict{}, invalidf("v%d is a draft: a draft gets no verdict; promote it first", ver.Number)
	}
	v.ID = newID()
	if v.Created == "" {
		v.Created = Now()
	}
	err = tx.exec("INSERT INTO reviews (id, version_id, reviewer_id, verdict, body, client_id, created) VALUES (?, ?, ?, ?, ?, ?, ?)",
		v.ID, v.VersionID, v.ReviewerID, v.Value, v.Body, orNull(v.ClientID), v.Created)
	if err != nil {
		return Verdict{}, fmt.Errorf("recording a verdict: %w", err)
	}
	_, err = tx.Emit(Event{Type: "verdict.added", ActorID: v.ReviewerID, AssetID: ver.AssetID, VersionID: v.VersionID})
	if err != nil {
		return Verdict{}, err
	}
	return v, nil
}

// VerdictByClientID is the id of the verdict recorded with the page's id
// clientID, "" for none (or for no clientID).
func (tx *Tx) VerdictByClientID(clientID string) (string, error) {
	return tx.byClientID("reviews", clientID)
}

const verdictColumns = "id, version_id, reviewer_id, verdict, body, created"

// scanVerdict reads the verdictColumns, then dest.
func scanVerdict(row interface{ Scan(...any) error }, dest ...any) (Verdict, error) {
	var v Verdict
	err := row.Scan(append([]any{&v.ID, &v.VersionID, &v.ReviewerID, &v.Value, &v.Body, &v.Created}, dest...)...)
	return v, err
}

// LatestVerdict returns the version's latest verdict, or nil when it has
// none.
func (s *Store) LatestVerdict(ctx context.Context, versionID string) (*Verdict, error) {
	v, err := scanVerdict(s.read.QueryRowContext(ctx, withReviewState+"SELECT "+verdictColumns+" FROM latest_verdicts WHERE version_id = ?", versionID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading the latest verdict: %w", err)
	}
	return &v, nil
}

// VersionStatus is a version's status: in_review until a verdict, then the
// latest verdict's value; superseded when it has no verdict and newer, a
// newer version that is neither a draft nor withdrawn, exists.
func VersionStatus(latest *Verdict, newer bool) string {
	switch {
	case latest != nil:
		return latest.Value
	case newer:
		return "superseded"
	}
	return "in_review"
}

// VerdictsAwaitingAgent returns the verdicts that asked for changes and that
// no agent has answered yet (versions_awaiting_agent), oldest first.
func (s *Store) VerdictsAwaitingAgent(ctx context.Context, q VerdictQuery) ([]Verdict, error) {
	rows, err := s.read.QueryContext(ctx, withReviewState+`SELECT r.id, r.version_id, r.reviewer_id, r.verdict, r.body, r.created, a.slug,
			coalesce((SELECT ph.handle FROM projects ph WHERE ph.id = a.project), '')
		FROM versions_awaiting_agent w
		JOIN reviews r ON r.id = w.verdict_id
		JOIN assets a ON a.id = w.asset_id
		WHERE (?1 = '' OR w.asset_id = ?1) AND (?2 = '' OR a.project = ?2)
			AND (?3 = 0 OR EXISTS (SELECT 1 FROM events e WHERE e.type = 'verdict.added' AND e.version_id = w.version_id AND e.id > ?3))
		ORDER BY r.created, r.rowid`, q.AssetID, q.Project, q.Since)
	if err != nil {
		return nil, fmt.Errorf("listing verdicts: %w", err)
	}
	defer rows.Close()
	var out []Verdict
	for rows.Next() {
		var slug, handle string
		v, err := scanVerdict(rows, &slug, &handle)
		if err != nil {
			return nil, fmt.Errorf("listing verdicts: %w", err)
		}
		v.AssetSlug, v.AssetHandle = slug, handle
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing verdicts: %w", err)
	}
	return out, nil
}

// Verdicts returns the verdicts on an asset's versions, in the order they
// were added.
func (s *Store) Verdicts(ctx context.Context, assetID string) ([]Verdict, error) {
	rows, err := s.read.QueryContext(ctx, `SELECT r.id, r.version_id, r.reviewer_id, r.verdict, r.body, r.created
		FROM reviews r JOIN versions v ON v.id = r.version_id
		WHERE v.asset_id = ? ORDER BY r.rowid`, assetID)
	if err != nil {
		return nil, fmt.Errorf("listing verdicts: %w", err)
	}
	defer rows.Close()
	var out []Verdict
	for rows.Next() {
		v, err := scanVerdict(rows)
		if err != nil {
			return nil, fmt.Errorf("listing verdicts: %w", err)
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing verdicts: %w", err)
	}
	return out, nil
}

// Pick is the owner's choice of one of a version's files, such as a
// candidate, with an optional comment. A pick is not a verdict.
type Pick struct {
	ID        string
	VersionID string
	FileID    int64 // a version_files id of the version
	PickerID  string
	Body      string
	Created   string
	// ClientID is the page's id for the pick, so a retried POST finds the
	// pick it recorded; AddPick returns it, Picks does not read it.
	ClientID string
}

const pickColumns = "id, version_id, coalesce(file_id, 0), picker_id, body, created"

// scanPick reads the pickColumns.
func scanPick(row interface{ Scan(...any) error }) (Pick, error) {
	var p Pick
	err := row.Scan(&p.ID, &p.VersionID, &p.FileID, &p.PickerID, &p.Body, &p.Created)
	return p, err
}

// AddPick records a pick and returns it with its ID, and with Created set to
// now unless it was given. A pick with the same ClientID is returned as it
// is, so a retry records no second pick and no second event.
func (tx *Tx) AddPick(p Pick) (Pick, error) {
	existing, err := tx.byClientID("picks", p.ClientID)
	if err != nil {
		return Pick{}, err
	}
	if existing != "" {
		found, err := scanPick(tx.tx.QueryRowContext(tx.ctx, "SELECT "+pickColumns+" FROM picks WHERE id = ?", existing))
		if err != nil {
			return Pick{}, fmt.Errorf("reading pick %s: %w", existing, err)
		}
		found.ClientID = p.ClientID
		return found, nil
	}
	ver, err := tx.version(p.VersionID)
	if err != nil {
		return Pick{}, err
	}
	var files int
	err = tx.tx.QueryRowContext(tx.ctx, "SELECT count(*) FROM version_files WHERE id = ? AND version_id = ?", p.FileID, p.VersionID).Scan(&files)
	if err != nil {
		return Pick{}, fmt.Errorf("reading the picked file: %w", err)
	}
	if files == 0 {
		return Pick{}, invalidf("file %d is not a file of version %s", p.FileID, p.VersionID)
	}
	p.ID = newID()
	if p.Created == "" {
		p.Created = Now()
	}
	err = tx.exec("INSERT INTO picks (id, version_id, file_id, picker_id, body, client_id, created) VALUES (?, ?, ?, ?, ?, ?, ?)",
		p.ID, p.VersionID, p.FileID, p.PickerID, p.Body, orNull(p.ClientID), p.Created)
	if err != nil {
		return Pick{}, fmt.Errorf("recording a pick: %w", err)
	}
	_, err = tx.Emit(Event{Type: "pick.added", ActorID: p.PickerID, AssetID: ver.AssetID, VersionID: p.VersionID})
	if err != nil {
		return Pick{}, err
	}
	return p, nil
}

// AssetPick is a pick on one of an asset's versions, with the version's
// number and the picked file's role and name ("" for a file gone since).
type AssetPick struct {
	Pick
	VersionNumber int
	FileRole      string
	FileName      string
}

// AssetPicks returns the picks on an asset's versions in the order they
// were made.
func (s *Store) AssetPicks(ctx context.Context, assetID string) ([]AssetPick, error) {
	rows, err := s.read.QueryContext(ctx, `SELECT p.id, p.version_id, coalesce(p.file_id, 0), p.picker_id, p.body, p.created,
			v.number, coalesce(f.role, ''), coalesce(f.name, '')
		FROM picks p JOIN versions v ON v.id = p.version_id LEFT JOIN version_files f ON f.id = p.file_id
		WHERE v.asset_id = ? ORDER BY p.rowid`, assetID)
	if err != nil {
		return nil, fmt.Errorf("listing picks: %w", err)
	}
	defer rows.Close()
	var out []AssetPick
	for rows.Next() {
		var p AssetPick
		if err := rows.Scan(&p.ID, &p.VersionID, &p.FileID, &p.PickerID, &p.Body, &p.Created, &p.VersionNumber, &p.FileRole, &p.FileName); err != nil {
			return nil, fmt.Errorf("listing picks: %w", err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing picks: %w", err)
	}
	return out, nil
}

// Picks returns the picks of a version's files in the order they were
// made, so the last is the newest.
func (s *Store) Picks(ctx context.Context, versionID string) ([]Pick, error) {
	rows, err := s.read.QueryContext(ctx, "SELECT "+pickColumns+" FROM picks WHERE version_id = ? ORDER BY rowid", versionID)
	if err != nil {
		return nil, fmt.Errorf("listing picks: %w", err)
	}
	defer rows.Close()
	var out []Pick
	for rows.Next() {
		p, err := scanPick(rows)
		if err != nil {
			return nil, fmt.Errorf("listing picks: %w", err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing picks: %w", err)
	}
	return out, nil
}
