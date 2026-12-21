package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Request is what an agent asks the owner to allow, for what only the
// owner may do: a look to register or change, an asset to archive, a
// version's files to remove, a project's first assets.json, or an asset's
// new slug; or what Spiffa asks, a project's changed spiffa.json; import
// requests, from when Spiffa imported, are kept as history.
// A request is decided once, allowed or denied; a new one for its target
// replaces it while it is pending.
type Request struct {
	ID, Kind, Target string // kind: look, archive, purge, import, assets, rename, adopt, settings; target: look:<profile>, archive:<asset id>, purge:<version id>, import, rename:<asset id>, assets:<project>, adopt:<project>, settings:<project>
	// Project is the project the request is about, "" for a machine
	// request.
	Project            string
	AssetID, VersionID string
	Input              json.RawMessage // {} but for a look, an import or a rename ({to, entryOf})
	Manifest           string          // a look's stored module, hex; "" for none or once decided
	Reason, Status     string          // pending, allowed, denied
	// RequestedBy is the agent's principal and Session its session, whose
	// waits hear of the decision; DecidedBy and Decided are "" while it is
	// pending.
	RequestedBy, Session, Created, DecidedBy, Decided string
	// Replaces is the pending request of its target it replaced, "" for
	// none, and Changed the names of what differs from that one, which its
	// filer gives (nil for none).
	Replaces string
	Changed  []string
	// Job is the import job an allowed import request started
	// (SetRequestJob), "" for none.
	Job string
	// AssetSlug, ProjectHandle (the handle of Project, "" for none),
	// RequesterName, DeciderName and VersionNumber are read with the
	// request; FileRequest ignores them.
	AssetSlug, ProjectHandle, RequesterName, DeciderName string
	VersionNumber                                        int
}

// requestKinds are the kinds a request can be; the requests table's CHECK
// lists the same.
var requestKinds = []string{"look", "archive", "purge", "import", "assets", "rename", "adopt", "settings"}

// FileRequest files a request, pending, with its ID and Created now, in
// place of the pending one of its target, which it deletes and names
// (Replaces), with r.Changed, what differs from that one; with none to
// replace, it keeps neither. Its request.filed event, by the requester, has
// no asset, so filing makes none active; it starts the requester's
// session's cursor, as a publish does. A request that names no project
// gets its asset's or its target's (requestProject). It returns the
// request as Request reads it.
func (tx *Tx) FileRequest(r Request) (Request, error) {
	if !slices.Contains(requestKinds, r.Kind) {
		return Request{}, invalidf("kind %q: give look, archive, purge, import, assets, rename, adopt or settings", r.Kind)
	}
	if r.Target == "" {
		return Request{}, invalidf("a request needs a target")
	}
	if len(r.Input) > 0 && !json.Valid(r.Input) {
		return Request{}, invalidf("the request's input is not JSON")
	}
	var manifest []byte
	if r.Manifest != "" {
		var err error
		if manifest, err = blobKey(r.Manifest); err != nil {
			return Request{}, err
		}
	}
	var replaced, changed sql.NullString
	err := tx.tx.QueryRowContext(tx.ctx, "DELETE FROM requests WHERE target = ? AND status = 'pending' RETURNING id", r.Target).Scan(&replaced)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return Request{}, fmt.Errorf("replacing the request for %s: %w", r.Target, err)
	}
	if replaced.Valid {
		data, err := json.Marshal(orEmpty(r.Changed))
		if err != nil {
			return Request{}, err
		}
		changed = sql.NullString{String: string(data), Valid: true}
	}
	if r.Project == "" {
		if r.Project, err = tx.requestProject(r); err != nil {
			return Request{}, err
		}
	}
	id := newID()
	err = tx.exec(`INSERT INTO requests (id, kind, target, project, asset_id, version_id, input, manifest_hash, reason, requested_by, session, created,
			replaces, changed)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, r.Kind, r.Target, orNull(r.Project), orNull(r.AssetID), orNull(r.VersionID), jsonOr(r.Input), manifest, r.Reason, r.RequestedBy, r.Session, Now(),
		replaced, changed)
	if err != nil {
		return Request{}, fmt.Errorf("filing a request for %s: %w", r.Target, err)
	}
	payload, err := json.Marshal(map[string]string{"request": id, "kind": r.Kind})
	if err != nil {
		return Request{}, err
	}
	event, err := tx.Emit(Event{Type: "request.filed", ActorID: r.RequestedBy, Payload: payload})
	if err != nil {
		return Request{}, err
	}
	if err := tx.StartCursor(r.RequestedBy, r.Session, event); err != nil {
		return Request{}, err
	}
	return tx.Request(id)
}

// requestProject is the project of the request r that names none, as
// migration 00054 gave the requests before it: its asset's, else the one
// an assets or adopt request names in its target; "" for a machine
// request.
func (tx *Tx) requestProject(r Request) (string, error) {
	if r.AssetID != "" {
		var project string
		err := tx.tx.QueryRowContext(tx.ctx, "SELECT project FROM assets WHERE id = ?", r.AssetID).Scan(&project)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return "", fmt.Errorf("reading the project of asset %s: %w", r.AssetID, err)
		}
		if project != "" {
			return project, nil
		}
	}
	if r.Kind == "assets" || r.Kind == "adopt" {
		_, project, _ := strings.Cut(r.Target, ":")
		return project, nil
	}
	return "", nil
}

// PendingRequest returns the pending request of target; with none, an
// ErrNotFound.
func (tx *Tx) PendingRequest(target string) (Request, error) {
	return pendingRequest(tx.ctx, tx.tx, target)
}

// PendingRequest is (*Tx).PendingRequest outside a transaction.
func (s *Store) PendingRequest(ctx context.Context, target string) (Request, error) {
	return pendingRequest(ctx, s.read, target)
}

func pendingRequest(ctx context.Context, db querier, target string) (Request, error) {
	list, err := readRequests(ctx, db, "r.target = ? AND r.status = 'pending'", target)
	if err != nil {
		return Request{}, err
	}
	if len(list) == 0 {
		return Request{}, fmt.Errorf("a pending request for %s: %w", target, ErrNotFound)
	}
	return list[0], nil
}

// WithdrawRequest deletes the pending request of target, which asks for
// what is no longer wanted, with a request.withdrawn event by by whose
// payload names the request and its kind, and returns its id; with none
// pending, it does nothing and returns "". A withdrawn request is gone as
// a replaced one is: deciding it is an ErrNotFound.
func (tx *Tx) WithdrawRequest(target, by string) (string, error) {
	var id, kind string
	err := tx.tx.QueryRowContext(tx.ctx, "DELETE FROM requests WHERE target = ? AND status = 'pending' RETURNING id, kind", target).Scan(&id, &kind)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("withdrawing the request for %s: %w", target, err)
	}
	payload, err := json.Marshal(map[string]string{"request": id, "kind": kind})
	if err != nil {
		return "", err
	}
	if _, err := tx.Emit(Event{Type: "request.withdrawn", ActorID: by, Payload: payload}); err != nil {
		return "", err
	}
	return id, nil
}

// SettingsDenied tells whether a settings request of the project with
// that fingerprint (its input's) was denied.
func (tx *Tx) SettingsDenied(project, fingerprint string) (bool, error) {
	var denied bool
	err := tx.tx.QueryRowContext(tx.ctx, `SELECT EXISTS (SELECT 1 FROM requests WHERE kind = 'settings' AND project = ? AND status = 'denied'
		AND json_extract(input, '$.fingerprint') = ?)`, project, fingerprint).Scan(&denied)
	if err != nil {
		return false, fmt.Errorf("reading the denied settings of %s: %w", project, err)
	}
	return denied, nil
}

// DecideRequest decides a pending request, allowed or denied, by by now,
// and lets go of its stored module, with a request.decided event by by
// whose payload names the request, its kind, the decision, and the
// requester's principal and session. A request decided already is an
// ErrConflict that says how; one that is not there (or was replaced) an
// ErrNotFound. It returns the request as Request reads it.
func (tx *Tx) DecideRequest(id, status, by string) (Request, error) {
	if status != "allowed" && status != "denied" {
		return Request{}, invalidf("status %q: a request is allowed or denied", status)
	}
	var kind, requester, session string
	err := tx.tx.QueryRowContext(tx.ctx, `UPDATE requests SET status = ?, decided_by = ?, decided = ?, manifest_hash = NULL
		WHERE id = ? AND status = 'pending' RETURNING kind, requested_by, session`, status, by, Now(), id).Scan(&kind, &requester, &session)
	if errors.Is(err, sql.ErrNoRows) {
		r, err := tx.Request(id)
		if err != nil {
			return Request{}, err
		}
		return Request{}, conflict(fmt.Sprintf("request %s is %s already", id[:min(8, len(id))], r.Status))
	}
	if err != nil {
		return Request{}, fmt.Errorf("deciding request %s: %w", id, err)
	}
	payload, err := json.Marshal(map[string]string{"request": id, "kind": kind, "status": status, "principal": requester, "session": session})
	if err != nil {
		return Request{}, err
	}
	if _, err := tx.Emit(Event{Type: "request.decided", ActorID: by, Payload: payload}); err != nil {
		return Request{}, err
	}
	return tx.Request(id)
}

// SetRequestJob keeps job, the import job that allowing the import
// request id started, with it: once, on an allowed import request, in the
// write that decided it. Any other is an ErrConflict; one that is not
// there an ErrNotFound.
func (tx *Tx) SetRequestJob(id, job string) error {
	res, err := tx.tx.ExecContext(tx.ctx, "UPDATE requests SET job = ? WHERE id = ? AND kind = 'import' AND status = 'allowed' AND job IS NULL", job, id)
	if err != nil {
		return fmt.Errorf("keeping the job of request %s: %w", id, err)
	}
	if n, err := res.RowsAffected(); err != nil || n == 1 {
		return err
	}
	r, err := tx.Request(id)
	if err != nil {
		return err
	}
	return conflict(fmt.Sprintf("request %s keeps no job: it is a %s request, %s, with job %q", id[:min(8, len(id))], r.Kind, r.Status, r.Job))
}

// OwnerTouched tells whether anything of the owner's is on an asset:
// anything the owner did on it, which its events keep (a thread, a
// comment, a verdict, a pick, a version, a resolve or a reopen, an edit, a
// purge, an archive or Bring back); a version the owner made, which a code
// review's publish event leaves without its actor; a comment, a verdict or
// a pick of the owner's, which the import wrote without an event
// (ImportThread, and its quiet verdicts and picks); a
// draft the owner keeps on it, which has no event; or the look the owner
// chose for it. Whether a version is withdrawn, or a file missing, changes
// none of it.
func (tx *Tx) OwnerTouched(assetID string) (bool, error) {
	var touched bool
	err := tx.tx.QueryRowContext(tx.ctx, `SELECT
		EXISTS (SELECT 1 FROM events e JOIN principals p ON p.id = e.actor_id WHERE e.asset_id = ?1 AND p.kind = 'owner')
		OR EXISTS (SELECT 1 FROM versions v JOIN principals p ON p.id = v.author_id WHERE v.asset_id = ?1 AND p.kind = 'owner')
		OR EXISTS (SELECT 1 FROM threads t JOIN comments c ON c.thread_id = t.id JOIN principals p ON p.id = c.author_id
			WHERE t.asset_id = ?1 AND p.kind = 'owner')
		OR EXISTS (SELECT 1 FROM versions v JOIN reviews r ON r.version_id = v.id JOIN principals p ON p.id = r.reviewer_id
			WHERE v.asset_id = ?1 AND p.kind = 'owner')
		OR EXISTS (SELECT 1 FROM versions v JOIN picks k ON k.version_id = v.id JOIN principals p ON p.id = k.picker_id
			WHERE v.asset_id = ?1 AND p.kind = 'owner')
		OR EXISTS (SELECT 1 FROM drafts d JOIN principals p ON p.id = d.principal_id WHERE d.asset_id = ?1 AND p.kind = 'owner')
		OR EXISTS (SELECT 1 FROM assets a WHERE a.id = ?1 AND json_extract(a.meta, '$.profile') IS NOT NULL)`,
		assetID).Scan(&touched)
	if err != nil {
		return false, fmt.Errorf("reading what the owner did on asset %s: %w", assetID, err)
	}
	return touched, nil
}

// Request returns the request with that ID.
func (s *Store) Request(ctx context.Context, id string) (Request, error) {
	return oneRequest(ctx, s.read, id)
}

// Request is (*Store).Request inside the transaction.
func (tx *Tx) Request(id string) (Request, error) {
	return oneRequest(tx.ctx, tx.tx, id)
}

func oneRequest(ctx context.Context, db querier, id string) (Request, error) {
	list, err := readRequests(ctx, db, "r.id = ?", id)
	if err != nil {
		return Request{}, err
	}
	if len(list) == 0 {
		return Request{}, fmt.Errorf("request %s: %w", id, ErrNotFound)
	}
	return list[0], nil
}

// Requests returns the pending requests, the newest first; the decided
// ones, the one decided last first; or all of them, the pending first.
// status is pending, decided or all.
func (s *Store) Requests(ctx context.Context, status string) ([]Request, error) {
	if status != "pending" && status != "decided" && status != "all" {
		return nil, invalidf("status: give pending, decided or all")
	}
	return readRequests(ctx, s.read, "?1 = 'all' OR (r.status = 'pending') = (?1 = 'pending')", status)
}

// readRequests reads the requests that meet where, a condition on r
// (requests): the pending ones first, the newest first, then the decided
// ones, the one decided last first.
func readRequests(ctx context.Context, db querier, where string, args ...any) ([]Request, error) {
	rows, err := db.QueryContext(ctx, `SELECT r.id, r.kind, r.target, coalesce(r.project, ''), coalesce(r.asset_id, ''), coalesce(r.version_id, ''), r.input,
			coalesce(lower(hex(r.manifest_hash)), ''), r.reason, r.status, r.requested_by, r.session, r.created,
			coalesce(r.decided_by, ''), coalesce(r.decided, ''), coalesce(r.replaces, ''), r.changed, coalesce(r.job, ''), coalesce(a.slug, ''),
			coalesce(v.number, 0), coalesce(p.handle, ''), rp.display_name, coalesce(dp.display_name, '')
		FROM requests r
		LEFT JOIN projects p ON p.id = r.project
		LEFT JOIN assets a ON a.id = r.asset_id
		LEFT JOIN versions v ON v.id = r.version_id
		JOIN principals rp ON rp.id = r.requested_by
		LEFT JOIN principals dp ON dp.id = r.decided_by
		WHERE `+where+`
		ORDER BY r.status <> 'pending', coalesce(r.decided, r.created) DESC, r.rowid DESC`, args...)
	if err != nil {
		return nil, fmt.Errorf("reading requests: %w", err)
	}
	defer rows.Close()
	var out []Request
	for rows.Next() {
		var r Request
		var input string
		var changed sql.NullString
		if err := rows.Scan(&r.ID, &r.Kind, &r.Target, &r.Project, &r.AssetID, &r.VersionID, &input, &r.Manifest, &r.Reason, &r.Status,
			&r.RequestedBy, &r.Session, &r.Created, &r.DecidedBy, &r.Decided, &r.Replaces, &changed, &r.Job, &r.AssetSlug, &r.VersionNumber,
			&r.ProjectHandle, &r.RequesterName, &r.DeciderName); err != nil {
			return nil, fmt.Errorf("reading requests: %w", err)
		}
		r.Input = json.RawMessage(input)
		if changed.Valid {
			if err := json.Unmarshal([]byte(changed.String), &r.Changed); err != nil {
				return nil, fmt.Errorf("reading what request %s changed: %w", r.ID, err)
			}
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading requests: %w", err)
	}
	return out, nil
}
