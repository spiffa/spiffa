package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/spiffa/spiffa/internal/files"
)

// A garbage collection (the service's CollectGarbage) drops from the
// database, in one write, what it no longer keeps, in this order: profile
// builds (DropBuilds), derived files (DropDerivatives), pairing codes
// (DropPairingCodes) and the feedback held for idle sessions
// (DropIdleHeld); beside the codes it revokes the devices unseen for long
// (RevokeUnseenDevices). Then it sweeps the blobs nothing references any more
// (SweepBlobs), whose files it removes once the write commits. Every age is
// measured from the collection's now.
const (
	// BlobGrace is how long a blob nothing references is kept since it was
	// last stored (touched, else created), so that a sweep leaves one that
	// is about to be used, such as an upload a comment attaches next.
	BlobGrace = 24 * time.Hour
	// failedFor is how long a derived file or a build that failed is kept.
	failedFor = 7 * 24 * time.Hour
	// unusedFor is how long a cheap derived file (Collection.Cheap) is kept
	// unused.
	unusedFor = 30 * 24 * time.Hour
	// buildsKept is how many done builds of each profile and arguments are
	// kept, the newest, and buildFor how long any done build is kept.
	buildsKept, buildFor = 3, 14 * 24 * time.Hour
	// pairingCodesFor is how long a pairing code is kept once it was used,
	// or expired.
	pairingCodesFor = 7 * 24 * time.Hour
	// idleFor is how long the feedback held for a session (Hold) is kept
	// since the session's cursor last moved.
	idleFor = 30 * 24 * time.Hour
)

// Collection is what a garbage collection at Now keeps of derived files and
// blobs.
type Collection struct {
	Now time.Time
	// Revs are each recipe's current rev: a derived file of a lower rev is
	// dropped, a done one once the current rev of the same source, recipe
	// and params is done too (it is shown meanwhile, Queue.Shown). A
	// recipe Revs does not name keeps its files.
	Revs map[string]int
	// Cheap are the recipes whose done files are dropped once unused (last
	// used, else made) for 30 days: they are made again when asked for.
	Cheap []string
	// Listed are the blobs the manifests of the builds kept list
	// (BuildManifests): their files and their gzip twins.
	Listed []string
}

// unreferenced is the condition that the blob key col is referenced by no
// version's file (a draft's and a withdrawn version's too), no comment's
// or draft's attachment, no build's manifest or log, no pending look
// request's manifest (a request lets go of it once decided), no reference
// mark (its blob_hash is a foreign key: the mark stays when its reply is
// deleted, until it is unmarked or its thread goes), and none of
// the hashes of the JSON array parameter listed (Collection.Listed): every
// reference that marks a blob but a derived file's. Each lookup goes by an
// index (00001, 00013, 00015), but the reference marks', which are few. The
// list is looked up with NOT IN, which SQLite makes one index of, so it
// leaves out what is not a hash: a NULL in it would keep every blob.
func unreferenced(col, listed string) string {
	return `NOT EXISTS (SELECT 1 FROM version_files WHERE blob_hash = ` + col + `)
		AND NOT EXISTS (SELECT 1 FROM attachments WHERE blob_hash = ` + col + `)
		AND NOT EXISTS (SELECT 1 FROM draft_attachments WHERE blob_hash = ` + col + `)
		AND NOT EXISTS (SELECT 1 FROM profile_builds WHERE manifest_hash = ` + col + `)
		AND NOT EXISTS (SELECT 1 FROM profile_builds WHERE log_hash = ` + col + `)
		AND NOT EXISTS (SELECT 1 FROM requests WHERE manifest_hash = ` + col + `)
		AND NOT EXISTS (SELECT 1 FROM reference_marks WHERE blob_hash = ` + col + `)
		AND ` + col + ` NOT IN (SELECT unhex(value) FROM json_each(` + listed + `) WHERE unhex(value) IS NOT NULL)`
}

// listedJSON is Collection.Listed as the JSON array unreferenced takes.
func (c Collection) listedJSON() (string, error) {
	data, err := json.Marshal(orEmpty(c.Listed))
	return string(data), err
}

// affected is how many rows a statement changed.
func (tx *Tx) affected(what, query string, args ...any) (int, error) {
	res, err := tx.tx.ExecContext(tx.ctx, query, args...)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", what, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("%s: %w", what, err)
	}
	return int(n), nil
}

// DropBuilds drops the profile builds a collection at now no longer keeps,
// and returns how many: a done build that is not recorded, whose output no
// version names, that is not among the newest 3 done builds of its
// project's profile and arguments and that finished over 14 days ago; a
// build the same as another once it is not among those newest 3 and not
// recorded (it holds no files of its own: the one it is the same as stays
// while it does); and a build that failed over 7 days ago. A queued or
// running build stays. The newest done builds stay, so the build
// CurrentBuild answers stays too.
func (tx *Tx) DropBuilds(now time.Time) (int, error) {
	type build struct {
		id, args, sameAs, state, finished string
		recorded, named                   bool
		newest                            int // its place among the done builds of its project's profile and args, from 1
	}
	rows, err := tx.tx.QueryContext(tx.ctx, `SELECT id, json_array(project, profile_id, args), coalesce(same_as, ''), state, coalesce(finished, ''),
			recorded, coalesce(output_hash IN (SELECT json_extract(profile, '$.build') FROM versions WHERE json_type(profile, '$.build') = 'text'), 0)
		FROM profile_builds ORDER BY finished DESC, rowid DESC`)
	if err != nil {
		return 0, fmt.Errorf("listing the profile builds: %w", err)
	}
	var builds []build
	done := map[string]int{}
	for rows.Next() {
		var b build
		if err := rows.Scan(&b.id, &b.args, &b.sameAs, &b.state, &b.finished, &b.recorded, &b.named); err != nil {
			rows.Close()
			return 0, fmt.Errorf("listing the profile builds: %w", err)
		}
		if b.state == "done" {
			done[b.args]++
			b.newest = done[b.args]
		}
		builds = append(builds, b)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("listing the profile builds: %w", err)
	}

	oldDone, oldFailed := timeText(now.Add(-buildFor)), timeText(now.Add(-failedFor))
	sameKept := map[string]bool{}
	var drop []string
	for _, b := range builds {
		if b.state == "done" && b.sameAs != "" {
			if b.recorded || b.newest <= buildsKept {
				sameKept[b.sameAs] = true
			} else {
				drop = append(drop, b.id)
			}
		}
	}
	for _, b := range builds {
		switch {
		case b.state == "done" && b.sameAs == "":
			if !b.recorded && !b.named && b.newest > buildsKept && b.finished < oldDone && !sameKept[b.id] {
				drop = append(drop, b.id)
			}
		case b.state == "failed" && b.finished < oldFailed:
			drop = append(drop, b.id)
		}
	}
	ids, err := json.Marshal(orEmpty(drop))
	if err != nil {
		return 0, err
	}
	// one statement: a build and those the same as it go at once
	return tx.affected("dropping profile builds", "DELETE FROM profile_builds WHERE id IN (SELECT value FROM json_each(?))", string(ids))
}

// BuildManifests are the manifests of the builds there are and of the
// modules pending look requests stored, each once (profile_builds UNION
// requests): a collection reads them for the files they list
// (Collection.Listed).
func (tx *Tx) BuildManifests() ([]string, error) {
	rows, err := tx.tx.QueryContext(tx.ctx, `SELECT lower(hex(manifest_hash)) FROM profile_builds WHERE manifest_hash IS NOT NULL
		UNION SELECT lower(hex(manifest_hash)) FROM requests WHERE manifest_hash IS NOT NULL ORDER BY 1`)
	if err != nil {
		return nil, fmt.Errorf("listing the builds' manifests: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var hash string
		if err := rows.Scan(&hash); err != nil {
			return nil, fmt.Errorf("listing the builds' manifests: %w", err)
		}
		out = append(out, hash)
	}
	return out, rows.Err()
}

// DropDerivatives drops the derived files a collection no longer keeps,
// before their blobs are swept (SweepBlobs), and returns how many: those of
// a source nothing but derived files references (unreferenced), unless
// the source is what a derived file that stays made, as a video's
// filmstrip is cut from its proxy; those of a rev below their recipe's
// current one (c.Revs) that are not done, and the done ones once the
// current rev of the same source, recipe and params is done too; those
// failed over 7 days ago; and done files of a cheap recipe (c.Cheap)
// unused for 30 days, their last use or else their end. What was made
// from a file dropped goes with it, in rounds until none goes. The rest
// stay: a done file of a lower rev while Spiffa shows it as the current one
// is made (Queue.Shown, NewestDone), and a model's stats while its source
// lives.
func (tx *Tx) DropDerivatives(c Collection) (int, error) {
	listed, err := c.listedJSON()
	if err != nil {
		return 0, err
	}
	revs, err := json.Marshal(c.Revs)
	if err != nil {
		return 0, err
	}
	cheap, err := json.Marshal(orEmpty(c.Cheap))
	if err != nil {
		return 0, err
	}
	dropped := 0
	for {
		n, err := tx.affected("dropping thumbnails and previews", `DELETE FROM derivatives
			WHERE `+unreferenced("derivatives.source_hash", "?1")+`
					AND NOT EXISTS (SELECT 1 FROM derivatives made WHERE made.output_hash = derivatives.source_hash)
				OR recipe_rev < (SELECT value FROM json_each(?2) WHERE key = derivatives.recipe)
					AND (state <> 'done' OR EXISTS (SELECT 1 FROM derivatives cur
						WHERE cur.source_hash = derivatives.source_hash AND cur.recipe = derivatives.recipe
							AND cur.recipe_rev = (SELECT value FROM json_each(?2) WHERE key = derivatives.recipe)
							AND cur.params_hash = derivatives.params_hash AND cur.state = 'done'))
				OR state = 'failed' AND finished < ?3
				OR state = 'done' AND recipe IN (SELECT value FROM json_each(?4)) AND coalesce(last_used, finished) < ?5`,
			listed, string(revs), timeText(c.Now.Add(-failedFor)), string(cheap), timeText(c.Now.Add(-unusedFor)))
		if err != nil || n == 0 {
			return dropped, err
		}
		dropped += n
	}
}

// DropPairingCodes deletes the pairing codes used, or else expired, over 7
// days before now, and returns how many.
func (tx *Tx) DropPairingCodes(now time.Time) (int, error) {
	return tx.affected("deleting old pairing codes", "DELETE FROM pairing_codes WHERE coalesce(used, expires) < ?",
		timeText(now.Add(-pairingCodesFor)))
}

// DropIdleHeld lets go of the feedback held for the sessions (Hold) whose
// cursor last moved over 30 days before now, or that have no cursor, and
// returns how many events it let go of: such a session is most often an
// agent's run that never comes back. The events stay, and so do the
// cursors and what awaits an agent.
func (tx *Tx) DropIdleHeld(now time.Time) (int, error) {
	return tx.affected("letting go of the feedback idle sessions hold", `DELETE FROM held WHERE NOT EXISTS (SELECT 1 FROM cursors c
		WHERE c.principal_id = held.principal_id AND c.session = held.session AND c.updated >= ?)`, timeText(now.Add(-idleFor)))
}

// SweepBlobs deletes the rows of the blobs nothing references (unreferenced,
// nor a derived file as its source or its output) that were last stored
// over BlobGrace before c.Now, and returns them: the caller removes their
// files once the write commits, holding the file store alone
// (files.Files.Exclusive). DropDerivatives drops the derived files a
// collection no longer keeps first, in the same write.
func (tx *Tx) SweepBlobs(c Collection) ([]files.Blob, error) {
	listed, err := c.listedJSON()
	if err != nil {
		return nil, err
	}
	rows, err := tx.tx.QueryContext(tx.ctx, `DELETE FROM blobs
		WHERE coalesce(touched, created) < ?2 AND `+unreferenced("blobs.hash", "?1")+`
			AND NOT EXISTS (SELECT 1 FROM derivatives WHERE source_hash = blobs.hash)
			AND NOT EXISTS (SELECT 1 FROM derivatives WHERE output_hash = blobs.hash)
		RETURNING lower(hex(hash)), size, mime`, listed, timeText(c.Now.Add(-BlobGrace)))
	if err != nil {
		return nil, fmt.Errorf("sweeping blobs: %w", err)
	}
	defer rows.Close()
	var out []files.Blob
	for rows.Next() {
		var b files.Blob
		if err := rows.Scan(&b.Hash, &b.Size, &b.MIME); err != nil {
			return nil, fmt.Errorf("sweeping blobs: %w", err)
		}
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sweeping blobs: %w", err)
	}
	return out, nil
}

// BlobHashes are the hashes of every recorded blob, for the disk walk,
// which removes the files that have no row.
func (s *Store) BlobHashes(ctx context.Context) (map[string]bool, error) {
	rows, err := s.read.QueryContext(ctx, "SELECT lower(hex(hash)) FROM blobs")
	if err != nil {
		return nil, fmt.Errorf("listing blobs: %w", err)
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var hash string
		if err := rows.Scan(&hash); err != nil {
			return nil, fmt.Errorf("listing blobs: %w", err)
		}
		out[hash] = true
	}
	return out, rows.Err()
}

// PurgeVersion purges a version's files: each loses its blob and is marked
// purged now, so that the next collection removes the blobs nothing else
// references. A missing file, which has no blob, is marked purged too and
// keeps why it is missing. The version, its files' rows, its threads and
// its verdicts stay. It returns how many files it purged, none for a
// version purged already; a version that is not there is an ErrNotFound.
func (tx *Tx) PurgeVersion(versionID string) (int, error) {
	if _, err := tx.version(versionID); err != nil {
		return 0, err
	}
	return tx.affected("purging a version's files", `UPDATE version_files SET blob_hash = NULL, purged = ?
		WHERE version_id = ? AND purged IS NULL AND (blob_hash IS NOT NULL OR missing IS NOT NULL)`,
		Now(), versionID)
}

// BlobsToScrub are the blobs a scrub hashes next, up to budget bytes: those
// never checked first, then the one checked longest ago, each in the order
// it was stored, and always one at least, however big. A blob found
// corrupt is not hashed again.
func (s *Store) BlobsToScrub(ctx context.Context, budget int64) ([]files.Blob, error) {
	rows, err := s.read.QueryContext(ctx, "SELECT lower(hex(hash)), size, mime FROM blobs WHERE corrupt IS NULL ORDER BY verified, created, hash")
	if err != nil {
		return nil, fmt.Errorf("listing the blobs to scrub: %w", err)
	}
	defer rows.Close()
	var out []files.Blob
	var total int64
	for rows.Next() {
		var b files.Blob
		if err := rows.Scan(&b.Hash, &b.Size, &b.MIME); err != nil {
			return nil, fmt.Errorf("listing the blobs to scrub: %w", err)
		}
		if len(out) > 0 && total+b.Size > budget {
			break
		}
		out, total = append(out, b), total+b.Size
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing the blobs to scrub: %w", err)
	}
	return out, nil
}

// Verified notes that a scrub found the blob hash sound now.
func (tx *Tx) Verified(hash string) error {
	key, err := blobKey(hash)
	if err != nil {
		return err
	}
	if err := tx.exec("UPDATE blobs SET verified = ? WHERE hash = ?", Now(), key); err != nil {
		return fmt.Errorf("noting blob %s sound: %w", hash, err)
	}
	return nil
}

// MarkCorrupt notes that a scrub found the blob hash corrupt, for why (its
// bytes no longer have its hash, or its file is gone), and tells of it once
// (blob.corrupt, with the hash and why). It tells whether it marked it: a
// blob marked already, or no longer recorded, is left as it is. Nothing is
// deleted.
func (tx *Tx) MarkCorrupt(hash, why string) (bool, error) {
	key, err := blobKey(hash)
	if err != nil {
		return false, err
	}
	n, err := tx.affected("marking blob "+hash+" corrupt", "UPDATE blobs SET corrupt = ? WHERE hash = ? AND corrupt IS NULL", Now(), key)
	if err != nil || n == 0 {
		return false, err
	}
	payload, err := json.Marshal(map[string]string{"hash": hash, "why": why})
	if err != nil {
		return false, err
	}
	_, err = tx.Emit(Event{Type: "blob.corrupt", Payload: payload})
	return err == nil, err
}
