package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/spiffa/spiffa/internal/files"
)

// DerivativeKey names a derived file: the blob it is made from (Source, its
// hash), how (Recipe at its Rev) and with what else (ParamsHash, the
// SHA-256 in hex of its canonical params, "" for none; ParamsHash).
type DerivativeKey struct {
	Source     string
	Recipe     string
	Rev        int
	ParamsHash string
}

// Derivative is a derived file and its place in the queue. State is queued,
// running, done or failed; Lane is the worker that runs it. Attempts counts
// its claims since it was queued; a transient failure queues it again,
// once, for no sooner than NotBefore. AssetID and VersionID are the first
// that asked for it, whom its events name. Output is the hash of the file
// made, once done. Times are as the store writes them, "" for none.
type Derivative struct {
	DerivativeKey
	Params      json.RawMessage // canonical JSON, {} for none
	Lane        string
	State       string
	Output      string
	Error       string
	ToolVersion string
	Attempts    int
	Priority    int
	AssetID     string
	VersionID   string
	NotBefore   string
	Created     string
	Started     string
	Finished    string
	LastUsed    string
}

// maxAttempts is how often a derivative runs before a transient failure
// fails it: once, and once more.
const maxAttempts = 2

// ParamsHash is the hash and the canonical JSON of a derived file's params,
// a JSON object: its keys sorted, with no spaces, and numbers as they were
// written. The hash is the canonical JSON's SHA-256 in hex; no params (nil,
// null or {}) hash to "" and read {}. Anything else is an ErrInvalid.
func ParamsHash(params any) (hash string, canonical json.RawMessage, err error) {
	data, err := json.Marshal(params)
	if err != nil {
		return "", nil, invalidf("params: %v", err)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return "", nil, invalidf("params: %v", err)
	}
	switch m := v.(type) {
	case nil:
		return "", json.RawMessage("{}"), nil
	case map[string]any:
		if len(m) == 0 {
			return "", json.RawMessage("{}"), nil
		}
	default:
		return "", nil, invalidf("params %s: give a JSON object", data)
	}
	// json.Marshal writes a map's keys sorted, and a json.Number as it is
	canonical, err = json.Marshal(v)
	if err != nil {
		return "", nil, invalidf("params: %v", err)
	}
	sum := sha256.Sum256(canonical)
	return hex.EncodeToString(sum[:]), canonical, nil
}

// whereKey picks a derivative by its key, the arguments keyArgs gives. The
// params hash is given in hex, and "" is no params: an empty blob.
const whereKey = "source_hash = ? AND recipe = ? AND recipe_rev = ? AND params_hash = unhex(?)"

// keyArgs are a key's arguments for whereKey.
func keyArgs(k DerivativeKey) ([]any, error) {
	source, err := blobKey(k.Source)
	if err != nil {
		return nil, err
	}
	if k.ParamsHash != "" && !files.ValidHash(k.ParamsHash) {
		return nil, invalidf("params hash %q: give a SHA-256 in 64 lowercase hex digits, or none", k.ParamsHash)
	}
	return []any{source, k.Recipe, k.Rev, k.ParamsHash}, nil
}

// derivativeColumns are what scanDerivative reads.
const derivativeColumns = `lower(hex(source_hash)), recipe, recipe_rev, lower(hex(params_hash)), params, lane, state,
	coalesce(lower(hex(output_hash)), ''), coalesce(error, ''), coalesce(tool_version, ''), attempts, priority,
	coalesce(asset_id, ''), coalesce(version_id, ''), coalesce(not_before, ''), created, coalesce(started, ''),
	coalesce(finished, ''), coalesce(last_used, '')`

// scanDerivative reads a row of derivativeColumns.
func scanDerivative(row interface{ Scan(...any) error }) (Derivative, error) {
	var d Derivative
	var params string
	err := row.Scan(&d.Source, &d.Recipe, &d.Rev, &d.ParamsHash, &params, &d.Lane, &d.State, &d.Output, &d.Error,
		&d.ToolVersion, &d.Attempts, &d.Priority, &d.AssetID, &d.VersionID, &d.NotBefore, &d.Created, &d.Started,
		&d.Finished, &d.LastUsed)
	d.Params = json.RawMessage(params)
	return d, err
}

// EnqueueDerivative queues a derived file of a recorded blob, unless one of
// its key is there: then it returns that row, whatever its state, so a
// failed one is not run again on every request. A queued or running row
// asked for at a higher priority moves up to it, as a publish's stats
// overtake a backfill's, and takes d's asset and version when it had none,
// so that they hear when it is done. d's Params must be those its
// ParamsHash was made from (ParamsHash); its Lane is required.
func (tx *Tx) EnqueueDerivative(d Derivative) (Derivative, error) {
	if blank(d.Recipe) || blank(d.Lane) {
		return Derivative{}, invalidf("a thumbnail or preview needs a recipe and a lane")
	}
	hash, params, err := ParamsHash(d.Params)
	if err != nil {
		return Derivative{}, err
	}
	if hash != d.ParamsHash {
		return Derivative{}, invalidf("the params of %s are not those of its params hash", d.Recipe)
	}
	args, err := keyArgs(d.DerivativeKey)
	if err != nil {
		return Derivative{}, err
	}
	var recorded bool
	if err := tx.tx.QueryRowContext(tx.ctx, "SELECT EXISTS (SELECT 1 FROM blobs WHERE hash = ?)", args[0]).Scan(&recorded); err != nil {
		return Derivative{}, fmt.Errorf("queueing %s of %s: %w", d.Recipe, d.Source, err)
	}
	if !recorded {
		return Derivative{}, fmt.Errorf("blob %s: %w", d.Source, ErrNotFound)
	}
	err = tx.exec(`INSERT INTO derivatives (source_hash, recipe, recipe_rev, params_hash, params, lane, state, priority, asset_id, version_id, created)
		VALUES (?, ?, ?, unhex(?), ?, ?, 'queued', ?, ?, ?, ?)
		ON CONFLICT (source_hash, recipe, recipe_rev, params_hash) DO UPDATE SET priority = excluded.priority,
			asset_id = coalesce(asset_id, excluded.asset_id), version_id = coalesce(version_id, excluded.version_id)
		WHERE state IN ('queued', 'running') AND priority < excluded.priority`,
		append(args, string(params), d.Lane, d.Priority, orNull(d.AssetID), orNull(d.VersionID), Now())...)
	if err != nil {
		return Derivative{}, fmt.Errorf("queueing %s of %s: %w", d.Recipe, d.Source, err)
	}
	return tx.derivative(d.DerivativeKey)
}

// ClaimDerivative takes the next queued derivative of a lane whose time has
// come (not_before empty or at or before now): the highest priority first,
// then the oldest. It is running from now on, one attempt more. Nil when
// none is due.
func (tx *Tx) ClaimDerivative(lane, now string) (*Derivative, error) {
	d, err := scanDerivative(tx.tx.QueryRowContext(tx.ctx, "SELECT "+derivativeColumns+` FROM derivatives
		WHERE lane = ? AND state = 'queued' AND (not_before IS NULL OR not_before <= ?)
		ORDER BY priority DESC, created LIMIT 1`, lane, now))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("claiming a thumbnail or preview of lane %s: %w", lane, err)
	}
	args, err := keyArgs(d.DerivativeKey)
	if err == nil {
		err = tx.exec("UPDATE derivatives SET state = 'running', started = ?, attempts = attempts + 1 WHERE "+whereKey,
			append([]any{now}, args...)...)
	}
	if err != nil {
		return nil, fmt.Errorf("claiming %s of %s: %w", d.Recipe, d.Source, err)
	}
	d.State, d.Started, d.Attempts = "running", now, d.Attempts+1
	return &d, nil
}

// FinishDerivative records the file a derivative made, out, and the
// version of the tools that made it. Its asset hears of it
// (emitDerivative).
func (tx *Tx) FinishDerivative(k DerivativeKey, out files.Blob, toolVersion string) error {
	d, err := tx.derivative(k)
	if err != nil {
		return err
	}
	if err := tx.AddBlob(out); err != nil {
		return err
	}
	output, _ := blobKey(out.Hash) // AddBlob checked it
	args, _ := keyArgs(k)          // derivative checked it
	err = tx.exec(`UPDATE derivatives SET state = 'done', output_hash = ?, error = NULL, tool_version = ?, not_before = NULL, finished = ?
		WHERE `+whereKey, append([]any{output, orNull(toolVersion), Now()}, args...)...)
	if err != nil {
		return fmt.Errorf("finishing %s of %s: %w", k.Recipe, k.Source, err)
	}
	return tx.emitDerivative(d, "derivative.done", out.Hash)
}

// FailDerivative records why a derivative failed. A transient failure
// (retryAfter above 0) on its first attempt queues it again for no sooner
// than retryAfter from now. Any other is failed for good, with the stamp of
// the tools it failed under (toolVersion), and its asset hears of it
// (emitDerivative); RetryDerivative or new tools (RequeueFailedOlderTools)
// queue it again.
func (tx *Tx) FailDerivative(k DerivativeKey, errText, toolVersion string, retryAfter time.Duration) error {
	d, err := tx.derivative(k)
	if err != nil {
		return err
	}
	args, _ := keyArgs(k) // derivative checked it
	now := time.Now()
	if retryAfter > 0 && d.Attempts < maxAttempts {
		err = tx.exec("UPDATE derivatives SET state = 'queued', error = ?, not_before = ? WHERE "+whereKey,
			append([]any{errText, timeText(now.Add(retryAfter))}, args...)...)
		if err != nil {
			return fmt.Errorf("queueing %s of %s again: %w", k.Recipe, k.Source, err)
		}
		return nil
	}
	err = tx.exec("UPDATE derivatives SET state = 'failed', error = ?, tool_version = ?, not_before = NULL, finished = ? WHERE "+whereKey,
		append([]any{errText, orNull(toolVersion), timeText(now)}, args...)...)
	if err != nil {
		return fmt.Errorf("failing %s of %s: %w", k.Recipe, k.Source, err)
	}
	return tx.emitDerivative(d, "derivative.failed", "")
}

// emitDerivative records an event of a derived file (derivative.done, with
// its output's hash, or derivative.failed) on the asset and version that
// first asked for it. A row no asset asked for emits none, and neither does
// a backfill row (a priority below 0), so a backfill of hundreds of files
// never floods those who follow the events.
func (tx *Tx) emitDerivative(d Derivative, eventType, output string) error {
	if d.AssetID == "" || d.Priority < 0 {
		return nil
	}
	payload, err := json.Marshal(struct {
		Recipe string `json:"recipe"`
		Source string `json:"source"`
		Output string `json:"output,omitempty"`
	}{d.Recipe, d.Source, output})
	if err != nil {
		return err
	}
	_, err = tx.Emit(Event{Type: eventType, AssetID: d.AssetID, VersionID: d.VersionID, Payload: payload})
	return err
}

// RetryDerivative queues a failed derivative again, its attempts counted
// from 0. A derivative in another state is left as it is; one that is not
// there is an ErrNotFound.
func (tx *Tx) RetryDerivative(k DerivativeKey) error {
	args, err := keyArgs(k)
	if err != nil {
		return err
	}
	res, err := tx.tx.ExecContext(tx.ctx, `UPDATE derivatives SET state = 'queued', attempts = 0, error = NULL, not_before = NULL
		WHERE state = 'failed' AND `+whereKey, args...)
	if err != nil {
		return fmt.Errorf("retrying %s of %s: %w", k.Recipe, k.Source, err)
	}
	if n, err := res.RowsAffected(); err != nil || n > 0 {
		return err
	}
	_, err = tx.derivative(k)
	return err
}

// StoppedMidJob is why a derivative left running on its last attempt
// failed (RequeueRunning).
const StoppedMidJob = "stopped mid-job on its last attempt"

// RequeueRunning queues again the derivatives of a lane ("" for every lane)
// left running, as a server killed mid-job leaves them, or a job whose
// result could not be written, their attempt counted, and returns how many.
// One left running on its last attempt fails (StoppedMidJob) under the
// tools' stamp (toolVersion), so that a job that takes the server down does
// so at most twice; it returns how many failed so.
func (tx *Tx) RequeueRunning(lane, toolVersion string) (requeued, failed int, err error) {
	last, err := tx.runningLastAttempt(lane)
	if err != nil {
		return 0, 0, err
	}
	for _, k := range last {
		if err := tx.FailDerivative(k, StoppedMidJob, toolVersion, 0); err != nil {
			return 0, 0, err
		}
	}
	requeued, err = tx.requeue("UPDATE derivatives SET state = 'queued' WHERE state = 'running' AND (? = '' OR lane = ?)", lane, lane)
	return requeued, len(last), err
}

// FailNotMade fails the queued derivatives that are not of one of made, a
// recipe at its rev in its lane, each under the tools' stamp of its lane
// (stampOf): Spiffa no longer makes them as they were asked for, and a lane
// no recipe has would never run them. It emits no events, as a release
// that bumps or drops a recipe fails many rows at once, and returns how
// many it failed.
func (tx *Tx) FailNotMade(made []Made, stampOf func(lane string) string) (int, error) {
	match, args := "", []any{}
	for _, m := range made {
		match += " OR (recipe = ? AND recipe_rev = ? AND lane = ?)"
		args = append(args, m.Recipe, m.Rev, m.Lane)
	}
	lanes, err := tx.queuedLanes()
	if err != nil {
		return 0, err
	}
	failed := 0
	for _, lane := range lanes {
		res, err := tx.tx.ExecContext(tx.ctx, `UPDATE derivatives SET state = 'failed',
			error = 'Spiffa no longer makes ' || recipe || ' rev ' || recipe_rev, tool_version = ?, not_before = NULL, finished = ?
			WHERE state = 'queued' AND lane = ? AND NOT (false`+match+")", append([]any{orNull(stampOf(lane)), Now(), lane}, args...)...)
		if err != nil {
			return 0, fmt.Errorf("failing the thumbnails and previews Spiffa no longer makes: %w", err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return 0, err
		}
		failed += int(n)
	}
	return failed, nil
}

// queuedLanes are the lanes of the queued derivatives.
func (tx *Tx) queuedLanes() ([]string, error) {
	rows, err := tx.tx.QueryContext(tx.ctx, "SELECT DISTINCT lane FROM derivatives WHERE state = 'queued' ORDER BY lane")
	if err != nil {
		return nil, fmt.Errorf("listing the lanes of queued thumbnails and previews: %w", err)
	}
	defer rows.Close()
	var lanes []string
	for rows.Next() {
		var lane string
		if err := rows.Scan(&lane); err != nil {
			return nil, fmt.Errorf("listing the lanes of queued thumbnails and previews: %w", err)
		}
		lanes = append(lanes, lane)
	}
	return lanes, rows.Err()
}

// Made is a derived file Spiffa makes: a recipe at its rev, in its lane.
type Made struct {
	Recipe string
	Rev    int
	Lane   string
}

// runningLastAttempt lists the derivatives of a lane ("" for every lane)
// running their last attempt.
func (tx *Tx) runningLastAttempt(lane string) ([]DerivativeKey, error) {
	rows, err := tx.tx.QueryContext(tx.ctx, "SELECT "+derivativeColumns+` FROM derivatives
		WHERE state = 'running' AND attempts >= ? AND (? = '' OR lane = ?)`, maxAttempts, lane, lane)
	if err != nil {
		return nil, fmt.Errorf("listing the thumbnails and previews left running: %w", err)
	}
	defer rows.Close()
	var out []DerivativeKey
	for rows.Next() {
		d, err := scanDerivative(rows)
		if err != nil {
			return nil, fmt.Errorf("listing the thumbnails and previews left running: %w", err)
		}
		out = append(out, d.DerivativeKey)
	}
	return out, rows.Err()
}

// UnclaimDerivative puts a running derivative back in the queue, the
// attempt it was on not counted: a stopping server did not finish it, and
// it is no failure. A derivative in another state is left as it is.
func (tx *Tx) UnclaimDerivative(k DerivativeKey) error {
	args, err := keyArgs(k)
	if err != nil {
		return err
	}
	err = tx.exec("UPDATE derivatives SET state = 'queued', attempts = max(attempts - 1, 0) WHERE state = 'running' AND "+whereKey, args...)
	if err != nil {
		return fmt.Errorf("queueing %s of %s again: %w", k.Recipe, k.Source, err)
	}
	return nil
}

// RequeueFailedOlderTools queues again, their attempts counted from 0, the
// failed derivatives of lane whose tools' stamp is not stamp, that lane's
// tools now: new tools may make what the old ones, or no tools at all,
// could not. Another lane's failures stay, as its tools did not change. It
// returns how many.
func (tx *Tx) RequeueFailedOlderTools(lane, stamp string) (int, error) {
	return tx.requeue(`UPDATE derivatives SET state = 'queued', attempts = 0, error = NULL, not_before = NULL
		WHERE state = 'failed' AND lane = ? AND coalesce(tool_version, '') <> ?`, lane, stamp)
}

// requeue runs an update that queues derivatives again, and returns how
// many it queued.
func (tx *Tx) requeue(query string, args ...any) (int, error) {
	res, err := tx.tx.ExecContext(tx.ctx, query, args...)
	if err != nil {
		return 0, fmt.Errorf("queueing thumbnails and previews again: %w", err)
	}
	n, err := res.RowsAffected()
	return int(n), err
}

// LaneWork is what a lane has to make: Queued of its derivatives are queued
// or run, and Unmade failed under the stamp asked for.
type LaneWork struct {
	Lane           string
	Queued, Unmade int
}

// DerivativeWork is the LaneWork of every lane that has any, where Unmade
// are the failures under the tools' stamp stamp.
func (s *Store) DerivativeWork(ctx context.Context, stamp string) ([]LaneWork, error) {
	rows, err := s.read.QueryContext(ctx, `SELECT lane, sum(state IN ('queued', 'running')), sum(state = 'failed' AND tool_version = ?)
		FROM derivatives WHERE state <> 'done' GROUP BY lane ORDER BY lane`, stamp)
	if err != nil {
		return nil, fmt.Errorf("counting the thumbnails and previews to make: %w", err)
	}
	defer rows.Close()
	var out []LaneWork
	for rows.Next() {
		var w LaneWork
		if err := rows.Scan(&w.Lane, &w.Queued, &w.Unmade); err != nil {
			return nil, fmt.Errorf("counting the thumbnails and previews to make: %w", err)
		}
		if w.Queued > 0 || w.Unmade > 0 {
			out = append(out, w)
		}
	}
	return out, rows.Err()
}

// TouchDerivative notes that a derived file was used now; one that is not
// there is left so. Callers write it at most once an hour per file.
func (tx *Tx) TouchDerivative(k DerivativeKey) error {
	args, err := keyArgs(k)
	if err != nil {
		return err
	}
	if err := tx.exec("UPDATE derivatives SET last_used = ? WHERE "+whereKey, append([]any{Now()}, args...)...); err != nil {
		return fmt.Errorf("noting the use of %s of %s: %w", k.Recipe, k.Source, err)
	}
	return nil
}

// derivative reads a derivative inside the transaction; one that is not
// there is an ErrNotFound.
func (tx *Tx) derivative(k DerivativeKey) (Derivative, error) {
	args, err := keyArgs(k)
	if err != nil {
		return Derivative{}, err
	}
	return oneDerivative(k, tx.tx.QueryRowContext(tx.ctx, "SELECT "+derivativeColumns+" FROM derivatives WHERE "+whereKey, args...))
}

// Derivative reads a derivative; one that is not there is an ErrNotFound.
func (s *Store) Derivative(ctx context.Context, k DerivativeKey) (Derivative, error) {
	args, err := keyArgs(k)
	if err != nil {
		return Derivative{}, err
	}
	return oneDerivative(k, s.read.QueryRowContext(ctx, "SELECT "+derivativeColumns+" FROM derivatives WHERE "+whereKey, args...))
}

// oneDerivative scans the derivative of key k from row.
func oneDerivative(k DerivativeKey, row *sql.Row) (Derivative, error) {
	d, err := scanDerivative(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Derivative{}, fmt.Errorf("%s of %s: %w", k.Recipe, k.Source, ErrNotFound)
	}
	if err != nil {
		return Derivative{}, fmt.Errorf("reading %s of %s: %w", k.Recipe, k.Source, err)
	}
	return d, nil
}

// NewestDone is the derivative of a recipe made last from a source,
// whatever its rev and params, or nil when none is done: a picture that may
// be stale is shown while the exact one is made.
func (s *Store) NewestDone(ctx context.Context, source, recipe string) (*Derivative, error) {
	list, err := s.derivativesOf(ctx, source, recipe, "AND state = 'done' ORDER BY finished DESC LIMIT 1")
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return &list[0], nil
}

// DerivativesOf lists the derivatives of a recipe made from a source, every
// rev and params, the newest rev first and each rev's newest first.
func (s *Store) DerivativesOf(ctx context.Context, source, recipe string) ([]Derivative, error) {
	return s.derivativesOf(ctx, source, recipe, "ORDER BY recipe_rev DESC, created DESC")
}

// derivativesOf lists the derivatives of a recipe made from a source; rest
// goes on with the query's WHERE clause and its order.
func (s *Store) derivativesOf(ctx context.Context, source, recipe, rest string) ([]Derivative, error) {
	key, err := blobKey(source)
	if err != nil {
		return nil, err
	}
	rows, err := s.read.QueryContext(ctx, "SELECT "+derivativeColumns+" FROM derivatives WHERE source_hash = ? AND recipe = ? "+rest, key, recipe)
	if err != nil {
		return nil, fmt.Errorf("listing %s of %s: %w", recipe, source, err)
	}
	defer rows.Close()
	var out []Derivative
	for rows.Next() {
		d, err := scanDerivative(rows)
		if err != nil {
			return nil, fmt.Errorf("listing %s of %s: %w", recipe, source, err)
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing %s of %s: %w", recipe, source, err)
	}
	return out, nil
}
