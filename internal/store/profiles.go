package store

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"

	"github.com/spiffa/spiffa/internal/files"
)

// Profile is a render profile the owner registered: a prebuilt module
// (Form "file", or a "folder" without a BuildCommand), or a folder that
// Spiffa builds with its own command. Path is the file or the folder, Out the
// folder in it the build writes, Entry the module in the output.
// BuildCommand is the argument list, whose {name} placeholders take
// ArgDefaults unless a build asks for other values. Names is the export
// map and UI the presentation config, both JSON objects; Kinds are the
// asset kinds it draws, DefaultFor the slugs (globs) it is the default
// look of. Project is the project whose profile it is, "" for an unclaimed
// one, which every project sees until one claims it; Retired is when it was
// retired, "" while it is in use.
type Profile struct {
	Project, ID, Title, Form, Path, Entry, Out string
	BuildCommand                               []string
	ArgDefaults                                map[string]string
	TimeoutSec                                 int
	Names, UI                                  json.RawMessage
	Kinds, DefaultFor                          []string
	Created, Updated, CreatedBy, Retired       string
}

// ProfileSettings are a profile's settings that the owner changes after
// registering it; a nil field is left as it is.
type ProfileSettings struct {
	Title       *string
	Names, UI   json.RawMessage
	ArgDefaults map[string]string
	DefaultFor  []string
	TimeoutSec  *int
}

// DefaultTimeoutSec is the build timeout of a profile that gives none.
const DefaultTimeoutSec = 900

// DefaultKinds are the asset kinds a profile that gives none draws.
func DefaultKinds() []string { return []string{"model"} }

// profileIDPattern is the id a profile can have, as the table's CHECK has
// it; three is Spiffa's own look.
var profileIDPattern = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

// CheckProfileID refuses, with an ErrInvalid that says why, an id a profile
// cannot have.
func CheckProfileID(id string) error {
	if id == "three" {
		return invalidf("profile id %q: Spiffa's own Three.js look has it", id)
	}
	if !profileIDPattern.MatchString(id) {
		return invalidf("profile id %q: give a lowercase letter, then lowercase letters, digits and '-'", id)
	}
	return nil
}

// ProfileBuild is a build of a profile. ID is a surrogate, as a running
// build has no output yet; Output is the build's identity once it is done,
// the hash of its profile, entry and files (profile.OutputHash), which
// leaves out its manifest's gzip twins and format. A build that finished
// with an output another had already is the same as that one (SameAs), and
// its Output is that one's. State is queued, running, done or failed, and
// Error says why a failed build failed, or why a queued one waits
// (WaitBuild); Manifest and Log are blobs, Entry the module in the output.
// Source is a note for people, Meta Spiffa's own record of the build, such as
// an import's legacy mark. Recorded is a build Spiffa stored as it was given
// rather than built. Times are as the store writes them, "" for none.
// Project is its profile's project, "" for an unclaimed one.
type ProfileBuild struct {
	ID, Project, ProfileID                      string
	Args                                        map[string]string
	Output, SameAs, State, Manifest, Log, Entry string
	Source, Meta                                json.RawMessage
	Recorded                                    bool
	Error, Created, Started, Finished, LastUsed string
}

// profileColumns are what scanProfile reads.
const profileColumns = `project, id, title, form, path, entry, out, build_command, arg_defaults, timeout_sec, names, ui, kinds, default_for,
	created, updated, coalesce(created_by, ''), coalesce(retired, '')`

// scanProfile reads a row of profileColumns.
func scanProfile(row interface{ Scan(...any) error }) (Profile, error) {
	var p Profile
	var command, defaults, names, ui, kinds, defaultFor string
	err := row.Scan(&p.Project, &p.ID, &p.Title, &p.Form, &p.Path, &p.Entry, &p.Out, &command, &defaults, &p.TimeoutSec, &names, &ui, &kinds,
		&defaultFor, &p.Created, &p.Updated, &p.CreatedBy, &p.Retired)
	if err != nil {
		return Profile{}, err
	}
	p.Names, p.UI = json.RawMessage(names), json.RawMessage(ui)
	for _, f := range []struct {
		text string
		into any
	}{{command, &p.BuildCommand}, {defaults, &p.ArgDefaults}, {kinds, &p.Kinds}, {defaultFor, &p.DefaultFor}} {
		if err := json.Unmarshal([]byte(f.text), f.into); err != nil {
			return Profile{}, fmt.Errorf("reading profile %s: %w", p.ID, err)
		}
	}
	return p, nil
}

// PutProfile registers a profile, or registers it again: the owner moves a
// profile's folder that way, and its builds and export map and
// presentation config stay, and a retired one is in use again. A title,
// timeout, kinds or default-for left out (zero) keep what is stored, or
// for a new profile its id, 900 seconds, model, and none. p.Project is the
// project whose profile it is, "" for an unclaimed one. It returns the
// profile as stored.
func (tx *Tx) PutProfile(p Profile) (Profile, error) {
	if err := CheckProfileID(p.ID); err != nil {
		return Profile{}, err
	}
	old, err := tx.profile(p.Project, p.ID)
	switch {
	case errors.Is(err, ErrNotFound):
		old = Profile{Title: p.ID, TimeoutSec: DefaultTimeoutSec, Kinds: DefaultKinds(), DefaultFor: []string{},
			Names: json.RawMessage("{}"), UI: json.RawMessage("{}")}
	case err != nil:
		return Profile{}, err
	}
	p = p.Over(old)
	command, defaults, kinds, defaultFor, err := profileJSON(p.BuildCommand, p.ArgDefaults, p.Kinds, p.DefaultFor)
	if err != nil {
		return Profile{}, err
	}
	now := Now()
	err = tx.exec(`INSERT INTO profiles (project, id, title, form, path, entry, out, build_command, arg_defaults, timeout_sec, names, ui, kinds,
			default_for, created, updated, created_by)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (project, id) DO UPDATE SET title = excluded.title, form = excluded.form, path = excluded.path, entry = excluded.entry,
			out = excluded.out, build_command = excluded.build_command, arg_defaults = excluded.arg_defaults,
			timeout_sec = excluded.timeout_sec, kinds = excluded.kinds, default_for = excluded.default_for, updated = excluded.updated,
			retired = NULL`,
		p.Project, p.ID, p.Title, p.Form, p.Path, p.Entry, p.Out, command, defaults, p.TimeoutSec, string(old.Names), string(old.UI), kinds,
		defaultFor, now, now, orNull(p.CreatedBy))
	if err != nil {
		return Profile{}, fmt.Errorf("registering profile %s: %w", p.ID, err)
	}
	return tx.profile(p.Project, p.ID)
}

// Over is p registered again over old, the profile registered before: the
// title, timeout, kinds and default-for p leaves out (zero) are old's.
func (p Profile) Over(old Profile) Profile {
	p.Title = cmp.Or(p.Title, old.Title)
	p.TimeoutSec = cmp.Or(p.TimeoutSec, old.TimeoutSec)
	if p.Kinds == nil {
		p.Kinds = old.Kinds
	}
	if p.DefaultFor == nil {
		p.DefaultFor = old.DefaultFor
	}
	return p
}

// profileJSON is a profile's lists and map as the table stores them, none
// as an empty one.
func profileJSON(command []string, defaults map[string]string, kinds, defaultFor []string) (string, string, string, string, error) {
	var out [4]string
	for i, v := range []any{orEmpty(command), orEmptyMap(defaults), orEmpty(kinds), orEmpty(defaultFor)} {
		data, err := json.Marshal(v)
		if err != nil {
			return "", "", "", "", err
		}
		out[i] = string(data)
	}
	return out[0], out[1], out[2], out[3], nil
}

func orEmpty(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}

func orEmptyMap(m map[string]string) map[string]string {
	if m == nil {
		return map[string]string{}
	}
	return m
}

// SetProfile changes the settings s gives of the project's profile id ("" for
// an unclaimed one); one that is not there is an ErrNotFound.
func (tx *Tx) SetProfile(project, id string, s ProfileSettings) error {
	p, err := tx.profile(project, id)
	if err != nil {
		return err
	}
	if s.Title != nil {
		p.Title = *s.Title
	}
	if s.TimeoutSec != nil {
		p.TimeoutSec = *s.TimeoutSec
	}
	for _, j := range []struct {
		name  string
		value json.RawMessage
		into  *json.RawMessage
	}{{"names", s.Names, &p.Names}, {"ui", s.UI, &p.UI}} {
		if j.value == nil {
			continue
		}
		if !json.Valid(j.value) {
			return invalidf("%s: give JSON", j.name)
		}
		*j.into = j.value
	}
	if s.ArgDefaults != nil {
		p.ArgDefaults = s.ArgDefaults
	}
	if s.DefaultFor != nil {
		p.DefaultFor = s.DefaultFor
	}
	_, defaults, _, defaultFor, err := profileJSON(nil, p.ArgDefaults, nil, p.DefaultFor)
	if err != nil {
		return err
	}
	err = tx.exec(`UPDATE profiles SET title = ?, timeout_sec = ?, names = ?, ui = ?, arg_defaults = ?, default_for = ?, updated = ?
		WHERE project = ? AND id = ?`,
		p.Title, p.TimeoutSec, string(p.Names), string(p.UI), defaults, defaultFor, Now(), project, id)
	if err != nil {
		return fmt.Errorf("changing profile %s: %w", id, err)
	}
	return nil
}

// ClaimProfile makes the unclaimed profile id the project's, with its
// builds (ON UPDATE CASCADE), so that the versions pinned to them keep
// them, unless the project has a profile id of its own or there is no
// unclaimed one; it tells whether it claimed one.
func (tx *Tx) ClaimProfile(project, id string) (bool, error) {
	res, err := tx.tx.ExecContext(tx.ctx, `UPDATE profiles SET project = ?1, updated = ?3 WHERE project = '' AND id = ?2
		AND NOT EXISTS (SELECT 1 FROM profiles WHERE project = ?1 AND id = ?2)`, project, id, Now())
	if err != nil {
		return false, fmt.Errorf("claiming profile %s: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("claiming profile %s: %w", id, err)
	}
	return n > 0, nil
}

// RetireProfile retires the project's profile id: it is no longer listed
// (Profiles), while it and its builds stay, so that the versions pinned
// to them keep them. One retired already stays as it was.
func (tx *Tx) RetireProfile(project, id string) error {
	err := tx.exec("UPDATE profiles SET retired = ?1, updated = ?1 WHERE project = ?2 AND id = ?3 AND retired IS NULL", Now(), project, id)
	if err != nil {
		return fmt.Errorf("retiring profile %s: %w", id, err)
	}
	return nil
}

// ProfileClaims are the handles (a project's id when it has none) of the
// projects whose own profile id is in use, not retired, sorted.
func (tx *Tx) ProfileClaims(id string) ([]string, error) {
	rows, err := tx.tx.QueryContext(tx.ctx, `SELECT coalesce((SELECT p.handle FROM projects p WHERE p.id = f.project), f.project) AS h
		FROM profiles f WHERE f.id = ? AND f.project != '' AND f.retired IS NULL ORDER BY h`, id)
	if err != nil {
		return nil, fmt.Errorf("reading the projects of profile %s: %w", id, err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err != nil {
			return nil, fmt.Errorf("reading the projects of profile %s: %w", id, err)
		}
		out = append(out, h)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading the projects of profile %s: %w", id, err)
	}
	return out, nil
}

// HasDoneBuild tells whether the project's profile id has a done build.
func (tx *Tx) HasDoneBuild(project, id string) (bool, error) {
	var done bool
	err := tx.tx.QueryRowContext(tx.ctx, `SELECT EXISTS (SELECT 1 FROM profile_builds WHERE project = ? AND profile_id = ? AND state = 'done')`,
		project, id).Scan(&done)
	if err != nil {
		return false, fmt.Errorf("reading the builds of profile %s: %w", id, err)
	}
	return done, nil
}

// Profile is the project's profile id ("" for an unclaimed one), retired
// or not, inside the transaction; one that is not there is an ErrNotFound.
func (tx *Tx) Profile(project, id string) (Profile, error) {
	return tx.profile(project, id)
}

// profile reads the project's profile id ("" for an unclaimed one) inside
// the transaction.
func (tx *Tx) profile(project, id string) (Profile, error) {
	return oneProfile(id, tx.tx.QueryRowContext(tx.ctx, "SELECT "+profileColumns+" FROM profiles WHERE project = ? AND id = ?", project, id))
}

// Profile is the project's profile id, else the unclaimed one (project
// "") of that id, retired or not; one that is not there is an ErrNotFound.
func (s *Store) Profile(ctx context.Context, project, id string) (Profile, error) {
	return oneProfile(id, s.read.QueryRowContext(ctx, "SELECT "+profileColumns+` FROM profiles
		WHERE project IN (?1, '') AND id = ?2 ORDER BY project = '' LIMIT 1`, project, id))
}

func oneProfile(id string, row *sql.Row) (Profile, error) {
	p, err := scanProfile(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Profile{}, fmt.Errorf("profile %s: %w", id, ErrNotFound)
	}
	if err != nil {
		return Profile{}, fmt.Errorf("reading profile %s: %w", id, err)
	}
	return p, nil
}

// Profiles lists, in the order they were first registered, the project's
// profiles and the unclaimed ones whose ids it has none of, leaving out
// retired ones, each whose kinds hold kind; for "" all. The page takes the
// first that is the default for an asset's slug.
func (s *Store) Profiles(ctx context.Context, project, kind string) ([]Profile, error) {
	rows, err := s.read.QueryContext(ctx, "SELECT "+profileColumns+` FROM profiles p
		WHERE retired IS NULL
			AND (project = ?1 OR project = '' AND NOT EXISTS (SELECT 1 FROM profiles o WHERE o.project = ?1 AND o.id = p.id))
			AND (?2 = '' OR EXISTS (SELECT 1 FROM json_each(kinds) WHERE value = ?2))
		ORDER BY created, rowid`, project, kind)
	if err != nil {
		return nil, fmt.Errorf("listing profiles: %w", err)
	}
	defer rows.Close()
	var out []Profile
	for rows.Next() {
		p, err := scanProfile(rows)
		if err != nil {
			return nil, fmt.Errorf("listing profiles: %w", err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing profiles: %w", err)
	}
	return out, nil
}

// buildColumns are what scanBuild reads, of a build b and the one it is
// the same as, t: a build that is the same as another has that one's
// output.
const buildColumns = `b.id, b.project, b.profile_id, b.args, coalesce(b.output_hash, t.output_hash, ''), coalesce(b.same_as, ''), b.state,
	coalesce(lower(hex(b.manifest_hash)), ''), coalesce(lower(hex(b.log_hash)), ''), b.entry, b.source, b.meta, b.recorded,
	coalesce(b.error, ''), b.created, coalesce(b.started, ''), coalesce(b.finished, ''), coalesce(b.last_used, '')`

// buildsFrom selects buildColumns; a query goes on with its WHERE clause.
const buildsFrom = "SELECT " + buildColumns + " FROM profile_builds b LEFT JOIN profile_builds t ON t.id = b.same_as"

// scanBuild reads a row of buildColumns.
func scanBuild(row interface{ Scan(...any) error }) (ProfileBuild, error) {
	var b ProfileBuild
	var args, source, meta string
	err := row.Scan(&b.ID, &b.Project, &b.ProfileID, &args, &b.Output, &b.SameAs, &b.State, &b.Manifest, &b.Log, &b.Entry, &source, &meta, &b.Recorded,
		&b.Error, &b.Created, &b.Started, &b.Finished, &b.LastUsed)
	if err != nil {
		return ProfileBuild{}, err
	}
	b.Source, b.Meta = json.RawMessage(source), json.RawMessage(meta)
	if err := json.Unmarshal([]byte(args), &b.Args); err != nil {
		return ProfileBuild{}, fmt.Errorf("reading build %s: %w", b.ID, err)
	}
	return b, nil
}

// argsJSON is a build's arguments as the table stores and compares them:
// a JSON object with its keys sorted, {} for none.
func argsJSON(args map[string]string) (string, error) {
	data, err := json.Marshal(orEmptyMap(args))
	return string(data), err
}

// FilledArgs are args over a profile's argument defaults: the arguments a
// build of them runs with.
func FilledArgs(defaults, args map[string]string) map[string]string {
	filled := maps.Clone(orEmptyMap(defaults))
	maps.Copy(filled, args)
	return filled
}

// QueueBuild queues a build of b's profile with b's arguments, the
// profile's defaults filled in, and b's source note, with b's id when it
// has one (the build lane names the build's snapshot by it). A build of
// the same profile and arguments that is queued, the newest, is joined
// instead: QueueBuild returns it as it is, and false. Its note goes with
// its snapshot: the build lane gives it b's note (NoteBuild) when it gives
// it b's snapshot, which it does only when that is the newer. One that is
// running is not joined: it has its snapshot already. b.Project is the
// project whose profile it is, "" for an unclaimed one. A profile that is
// not there is an ErrNotFound.
func (tx *Tx) QueueBuild(b ProfileBuild) (ProfileBuild, bool, error) {
	p, err := tx.profile(b.Project, b.ProfileID)
	if err != nil {
		return ProfileBuild{}, false, err
	}
	args, err := argsJSON(FilledArgs(p.ArgDefaults, b.Args))
	if err != nil {
		return ProfileBuild{}, false, err
	}
	if len(b.Source) > 0 && !json.Valid(b.Source) {
		return ProfileBuild{}, false, invalidf("the build's source is not JSON")
	}
	var joined string
	err = tx.tx.QueryRowContext(tx.ctx, `SELECT id FROM profile_builds WHERE project = ? AND profile_id = ? AND args = ? AND state = 'queued'
		ORDER BY created DESC, rowid DESC LIMIT 1`, p.Project, p.ID, args).Scan(&joined)
	switch {
	case err == nil:
		build, err := tx.build(joined)
		return build, false, err
	case !errors.Is(err, sql.ErrNoRows):
		return ProfileBuild{}, false, fmt.Errorf("queueing a build of %s: %w", p.ID, err)
	}
	id := cmp.Or(b.ID, newID())
	err = tx.exec(`INSERT INTO profile_builds (id, project, profile_id, args, state, source, created) VALUES (?, ?, ?, ?, 'queued', ?, ?)`,
		id, p.Project, p.ID, args, jsonOr(b.Source), Now())
	if err != nil {
		return ProfileBuild{}, false, fmt.Errorf("queueing a build of %s: %w", p.ID, err)
	}
	build, err := tx.build(id)
	return build, true, err
}

// NoteBuild gives the queued build id the source note source in place of
// its own, as the build lane does when it gives a build it joined a newer
// snapshot (QueueBuild), and returns the build. A build that is not queued
// is an ErrConflict.
func (tx *Tx) NoteBuild(id string, source json.RawMessage) (ProfileBuild, error) {
	if len(source) > 0 && !json.Valid(source) {
		return ProfileBuild{}, invalidf("the build's source is not JSON")
	}
	b, err := tx.build(id)
	if err == nil && b.State != "queued" {
		err = conflict(fmt.Sprintf("build %s is %s, not queued", id, b.State))
	}
	if err != nil {
		return ProfileBuild{}, err
	}
	if err := tx.exec("UPDATE profile_builds SET source = ? WHERE id = ?", jsonOr(source), id); err != nil {
		return ProfileBuild{}, fmt.Errorf("noting the source of build %s: %w", id, err)
	}
	return tx.build(id)
}

// ClaimBuild takes the oldest queued build, which is running from now on,
// and no longer waiting (WaitBuild); nil when none is queued.
func (tx *Tx) ClaimBuild() (*ProfileBuild, error) {
	var id string
	err := tx.tx.QueryRowContext(tx.ctx, "SELECT id FROM profile_builds WHERE state = 'queued' ORDER BY created, rowid LIMIT 1").Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err == nil {
		err = tx.exec("UPDATE profile_builds SET state = 'running', started = ?, error = NULL WHERE id = ?", Now(), id)
	}
	if err != nil {
		return nil, fmt.Errorf("claiming a build: %w", err)
	}
	b, err := tx.build(id)
	return &b, err
}

// maxBuildAttempts is how many of a build's runs may end with the server
// going away mid-build before the build fails (StoppedMidBuild): a build
// that takes the server down does so at most twice, as a derived file does
// (maxAttempts).
const maxBuildAttempts = 2

// StoppedMidBuild is why a build failed that the server went away in the
// middle of on maxBuildAttempts runs.
const StoppedMidBuild = "stopped mid-build twice: the build may take the server down; look at its log, then build again"

// RequeueRunningBuilds queues again the builds left running, as a stopping
// server or a result that could not be written leaves them, and returns
// their ids, requeued. At a server's start (restart) each of them counts
// an attempt: the server before went away in the middle of it. A build
// that has counted maxBuildAttempts is never queued again: it stays
// running, returned in last, for the build lane to fail (StoppedMidBuild)
// with its log.
func (tx *Tx) RequeueRunningBuilds(restart bool) (requeued, last []string, err error) {
	if restart {
		if err := tx.exec("UPDATE profile_builds SET attempts = attempts + 1 WHERE state = 'running'"); err != nil {
			return nil, nil, fmt.Errorf("counting the attempts of the builds left running: %w", err)
		}
	}
	requeued, err = tx.buildIDs("UPDATE profile_builds SET state = 'queued', started = NULL WHERE state = 'running' AND attempts < ? RETURNING id",
		maxBuildAttempts)
	if err != nil {
		return nil, nil, fmt.Errorf("queueing the builds left running again: %w", err)
	}
	if last, err = tx.buildIDs("SELECT id FROM profile_builds WHERE state = 'running' ORDER BY created, rowid"); err != nil {
		return nil, nil, fmt.Errorf("listing the builds left running on their last attempt: %w", err)
	}
	return requeued, last, nil
}

// buildIDs runs a query of the ids of builds, and returns them.
func (tx *Tx) buildIDs(query string, args ...any) ([]string, error) {
	rows, err := tx.tx.QueryContext(tx.ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// WaitBuild queues again a running build that found no room on the disk,
// with why in its error: a queued build with an error is waiting, and the
// build lane runs it again later, when ClaimBuild clears the error. When it
// starts waiting (first), each asset with a version that names the profile
// hears of it once (profile.waiting).
func (tx *Tx) WaitBuild(id, why string, first bool) error {
	b, err := tx.runningBuild(id)
	if err != nil {
		return err
	}
	if err := tx.exec("UPDATE profile_builds SET state = 'queued', started = NULL, error = ? WHERE id = ?", why, id); err != nil {
		return fmt.Errorf("putting build %s back in the queue: %w", id, err)
	}
	if !first {
		return nil
	}
	return tx.emitProfile(b.Project, b.ProfileID, "profile.waiting", map[string]string{"profile": b.ProfileID, "id": id, "error": why})
}

// FinishBuild records what a running build made: its manifest, its output
// hash (profile.OutputHash), its log (none for a zero Blob), the entry
// module and Spiffa's meta of it. A build whose output a done build has
// already is the same as that one. Each asset with a version that names
// the profile hears of it once (profile.built); no version is changed. It
// returns the build as readers see it, the one it is the same as included.
func (tx *Tx) FinishBuild(id string, manifest, log files.Blob, output, entry string, meta json.RawMessage) (ProfileBuild, error) {
	b, err := tx.runningBuild(id)
	if err != nil {
		return ProfileBuild{}, err
	}
	if err := checkOutput(output); err != nil {
		return ProfileBuild{}, err
	}
	if len(meta) > 0 && !json.Valid(meta) {
		return ProfileBuild{}, invalidf("the build's meta is not JSON")
	}
	manifestKey, logKey, err := tx.addBuildBlobs(manifest, log)
	if err != nil {
		return ProfileBuild{}, err
	}
	sameAs, err := tx.buildWithOutput(b.ProfileID, output)
	if err != nil {
		return ProfileBuild{}, err
	}
	now := Now()
	err = tx.exec(`UPDATE profile_builds SET state = 'done', output_hash = ?, same_as = ?, manifest_hash = ?, log_hash = ?, entry = ?, meta = ?,
			error = NULL, finished = ? WHERE id = ?`,
		outputUnlessSame(output, sameAs), orNull(sameAs), manifestKey, logKey, entry, jsonOr(meta), now, id)
	if err != nil {
		return ProfileBuild{}, fmt.Errorf("finishing build %s: %w", id, err)
	}
	return tx.built(id, b.Project, b.ProfileID, output)
}

// FailBuild records why a running build failed, with its log (none for a
// zero Blob). Each asset with a version that names the profile hears of it
// once (profile.failed).
func (tx *Tx) FailBuild(id string, log files.Blob, errText string) error {
	b, err := tx.runningBuild(id)
	if err != nil {
		return err
	}
	_, logKey, err := tx.addBuildBlobs(files.Blob{}, log)
	if err != nil {
		return err
	}
	if err := tx.exec("UPDATE profile_builds SET state = 'failed', log_hash = ?, error = ?, finished = ? WHERE id = ?", logKey, errText, Now(), id); err != nil {
		return fmt.Errorf("failing build %s: %w", id, err)
	}
	return tx.emitProfile(b.Project, b.ProfileID, "profile.failed", map[string]string{"profile": b.ProfileID, "id": id, "error": errText})
}

// RecordBuild stores a build that Spiffa did not make, as it was given: done
// and recorded, with b's manifest (a recorded blob), output hash
// (profile.OutputHash), entry, arguments, source note and meta. As for
// FinishBuild, a build whose output a done build has already is the same
// as that one, and the profile's assets hear of it; but one whose output
// the profile's newest done build with its arguments has (CurrentBuild), as
// when a prebuilt module is added again or a folder recorded again
// unchanged, is that build: nothing is written, and no one hears of it
// again. b.Project is the project whose profile it is, "" for an unclaimed
// one. It returns the build as readers see it.
func (tx *Tx) RecordBuild(b ProfileBuild) (ProfileBuild, error) {
	if _, err := tx.profile(b.Project, b.ProfileID); err != nil {
		return ProfileBuild{}, err
	}
	if err := checkOutput(b.Output); err != nil {
		return ProfileBuild{}, err
	}
	manifestKey, err := blobKey(b.Manifest)
	if err != nil {
		return ProfileBuild{}, err
	}
	for _, j := range []json.RawMessage{b.Source, b.Meta} {
		if len(j) > 0 && !json.Valid(j) {
			return ProfileBuild{}, invalidf("the build's source and meta are JSON")
		}
	}
	args, err := argsJSON(b.Args)
	if err != nil {
		return ProfileBuild{}, err
	}
	var current string
	err = tx.tx.QueryRowContext(tx.ctx, `SELECT id FROM profile_builds WHERE output_hash = ?3 AND id =
		(SELECT coalesce(same_as, id) FROM profile_builds WHERE project = ?4 AND profile_id = ?1 AND args = ?2 AND state = 'done'
			ORDER BY finished DESC, rowid DESC LIMIT 1)`, b.ProfileID, args, b.Output, b.Project).Scan(&current)
	switch {
	case err == nil:
		return tx.followedBuild(current)
	case !errors.Is(err, sql.ErrNoRows):
		return ProfileBuild{}, fmt.Errorf("looking for the current build of %s: %w", b.ProfileID, err)
	}
	sameAs, err := tx.buildWithOutput(b.ProfileID, b.Output)
	if err != nil {
		return ProfileBuild{}, err
	}
	id, now := newID(), Now()
	err = tx.exec(`INSERT INTO profile_builds (id, project, profile_id, args, output_hash, same_as, state, manifest_hash, entry, source, meta,
			recorded, created, started, finished)
		VALUES (?, ?, ?, ?, ?, ?, 'done', ?, ?, ?, ?, 1, ?, ?, ?)`,
		id, b.Project, b.ProfileID, args, outputUnlessSame(b.Output, sameAs), orNull(sameAs), manifestKey, b.Entry, jsonOr(b.Source), jsonOr(b.Meta),
		now, now, now)
	if err != nil {
		return ProfileBuild{}, fmt.Errorf("recording a build of %s: %w", b.ProfileID, err)
	}
	return tx.built(id, b.Project, b.ProfileID, b.Output)
}

// checkOutput refuses a build's output that is not a hash, as
// profile.OutputHash makes one.
func checkOutput(output string) error {
	if !files.ValidHash(output) {
		return invalidf("a build's output %q: give a SHA-256 in 64 lowercase hex digits", output)
	}
	return nil
}

// followedBuild reads the build with that id inside the transaction, as
// readers see it: the one it is the same as, if any.
func (tx *Tx) followedBuild(id string) (ProfileBuild, error) {
	return oneBuild(id, tx.tx.QueryRowContext(tx.ctx, buildsFrom+followed, id))
}

// outputUnlessSame is the output hash a done build's row holds: none when
// it is the same as another, which holds it.
func outputUnlessSame(output, sameAs string) any {
	if sameAs != "" {
		return nil
	}
	return output
}

// built tells the profile's assets that build id is done with output, and
// returns it as readers see it: the one it is the same as, if any.
func (tx *Tx) built(id, project, profileID, output string) (ProfileBuild, error) {
	if err := tx.emitProfile(project, profileID, "profile.built", map[string]string{"profile": profileID, "id": id, "build": output}); err != nil {
		return ProfileBuild{}, err
	}
	return tx.followedBuild(id)
}

// runningBuild reads a build that must be running.
func (tx *Tx) runningBuild(id string) (ProfileBuild, error) {
	b, err := oneBuild(id, tx.tx.QueryRowContext(tx.ctx, buildsFrom+" WHERE b.id = ?", id))
	if err == nil && b.State != "running" {
		err = conflict(fmt.Sprintf("build %s is %s, not running", id, b.State))
	}
	return b, err
}

// addBuildBlobs records a build's manifest and log, and returns their keys;
// a zero Blob is none, a NULL key.
func (tx *Tx) addBuildBlobs(manifest, log files.Blob) (manifestKey, logKey any, err error) {
	keys := [2]any{}
	for i, b := range []files.Blob{manifest, log} {
		if b == (files.Blob{}) {
			continue
		}
		if err := tx.AddBlob(b); err != nil {
			return nil, nil, err
		}
		keys[i], _ = blobKey(b.Hash) // AddBlob checked it
	}
	return keys[0], keys[1], nil
}

// buildWithOutput is the id of the done build of a profile with that
// output, "" for none. Another profile's is a conflict: an output hash
// covers its profile, so no two profiles make the same output.
func (tx *Tx) buildWithOutput(profileID, output string) (string, error) {
	var id, of string
	err := tx.tx.QueryRowContext(tx.ctx, "SELECT id, profile_id FROM profile_builds WHERE output_hash = ?", output).Scan(&id, &of)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "", nil
	case err != nil:
		return "", fmt.Errorf("looking for the build of %s: %w", output, err)
	case of != profileID:
		return "", conflict(fmt.Sprintf("the output %s is a build of %s, not %s", output, of, profileID))
	}
	return id, nil
}

// emitProfile records an event of a build of the profile of project ("" for
// an unclaimed one) once on each asset with a version that names the
// profile and that sees that profile: an asset of the project, or for an
// unclaimed profile, one of a project that claims no profile of that id.
// Its payload names the profile, the build's row as id, and the build's
// output hash, once it has one, as build.
func (tx *Tx) emitProfile(project, profileID, eventType string, payload map[string]string) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	rows, err := tx.tx.QueryContext(tx.ctx, `SELECT DISTINCT v.asset_id FROM versions v JOIN assets a ON a.id = v.asset_id
		WHERE json_extract(v.profile, '$.id') = ?1 AND (a.project = ?2
			OR ?2 = '' AND NOT EXISTS (SELECT 1 FROM profiles p WHERE p.project = a.project AND p.id = ?1))
		ORDER BY v.asset_id`, profileID, project)
	if err != nil {
		return fmt.Errorf("listing the assets of profile %s: %w", profileID, err)
	}
	var assets []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return fmt.Errorf("listing the assets of profile %s: %w", profileID, err)
		}
		assets = append(assets, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("listing the assets of profile %s: %w", profileID, err)
	}
	for _, id := range assets {
		if _, err := tx.Emit(Event{Type: eventType, AssetID: id, Payload: data}); err != nil {
			return err
		}
	}
	return nil
}

// SetBuildSource adds the module's meta.source, as the page reported it, to
// a build's source note, unless a report did before: the first stays.
func (tx *Tx) SetBuildSource(id string, metaSource json.RawMessage) error {
	if len(metaSource) == 0 || string(metaSource) == "null" || !json.Valid(metaSource) {
		return invalidf("meta.source: give the module's meta.source, as JSON")
	}
	if _, err := tx.build(id); err != nil {
		return err
	}
	err := tx.exec(`UPDATE profile_builds SET source = json_set(source, '$.metaSource', json(?))
		WHERE id = ? AND json_type(source, '$.metaSource') IS NULL`, string(metaSource), id)
	if err != nil {
		return fmt.Errorf("noting the source of build %s: %w", id, err)
	}
	return nil
}

// build reads a build inside the transaction, as it is.
func (tx *Tx) build(id string) (ProfileBuild, error) {
	return oneBuild(id, tx.tx.QueryRowContext(tx.ctx, buildsFrom+" WHERE b.id = ?", id))
}

// followed picks, after buildsFrom, the build with the id or output hash
// ?1, or the one it is the same as.
const followed = " WHERE b.id = (SELECT coalesce(same_as, id) FROM profile_builds WHERE id = ?1 OR output_hash = ?1)"

// Build is the build with that id or output hash, or the one it is the
// same as; one that is not there is an ErrNotFound.
func (s *Store) Build(ctx context.Context, idOrOutput string) (ProfileBuild, error) {
	return oneBuild(idOrOutput, s.read.QueryRowContext(ctx, buildsFrom+followed, idOrOutput))
}

func oneBuild(key string, row *sql.Row) (ProfileBuild, error) {
	b, err := scanBuild(row)
	if errors.Is(err, sql.ErrNoRows) {
		return ProfileBuild{}, fmt.Errorf("build %s: %w", key, ErrNotFound)
	}
	if err != nil {
		return ProfileBuild{}, fmt.Errorf("reading build %s: %w", key, err)
	}
	return b, nil
}

// CurrentBuild is the newest done build of the profile profileID the
// project sees (Profile) with args, its defaults filled in, or the one it
// is the same as; nil for none.
func (s *Store) CurrentBuild(ctx context.Context, project, profileID string, args map[string]string) (*ProfileBuild, error) {
	p, err := s.Profile(ctx, project, profileID)
	if err != nil {
		return nil, err
	}
	filled, err := argsJSON(FilledArgs(p.ArgDefaults, args))
	if err != nil {
		return nil, err
	}
	b, err := scanBuild(s.read.QueryRowContext(ctx, buildsFrom+` WHERE b.id =
		(SELECT coalesce(same_as, id) FROM profile_builds WHERE project = ? AND profile_id = ? AND args = ? AND state = 'done'
			ORDER BY finished DESC, rowid DESC LIMIT 1)`, p.Project, p.ID, filled))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading the current build of %s: %w", profileID, err)
	}
	return &b, nil
}

// BuildQueue lists the ids of the builds the build lane has yet to end, in
// the order it runs them: the one running, then those queued, the oldest
// first (ClaimBuild).
func (s *Store) BuildQueue(ctx context.Context) ([]string, error) {
	rows, err := s.read.QueryContext(ctx, `SELECT id FROM profile_builds WHERE state IN ('running', 'queued')
		ORDER BY state = 'queued', created, rowid`)
	if err != nil {
		return nil, fmt.Errorf("reading the build queue: %w", err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("reading the build queue: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading the build queue: %w", err)
	}
	return ids, nil
}

// BuildsWithOutput lists the done builds of a profile profileID of any
// project (or an unclaimed one) whose output hash begins with prefix, the
// newest first: a version's pin names its build so, whatever project asks
// for it. Each holds its own output; one that is the same as another is
// that one.
func (s *Store) BuildsWithOutput(ctx context.Context, profileID, prefix string) ([]ProfileBuild, error) {
	rows, err := s.read.QueryContext(ctx, buildsFrom+` WHERE b.profile_id = ?1 AND b.state = 'done' AND b.same_as IS NULL
			AND substr(b.output_hash, 1, length(?2)) = ?2
		ORDER BY b.finished DESC, b.rowid DESC`, profileID, prefix)
	if err != nil {
		return nil, fmt.Errorf("listing the builds of %s: %w", profileID, err)
	}
	defer rows.Close()
	var out []ProfileBuild
	for rows.Next() {
		b, err := scanBuild(rows)
		if err != nil {
			return nil, fmt.Errorf("listing the builds of %s: %w", profileID, err)
		}
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing the builds of %s: %w", profileID, err)
	}
	return out, nil
}

// Builds lists the builds of the project's profile profileID ("" for an
// unclaimed one), the newest first, at most limit of them (0 is no limit);
// each as it is, with the output of the one it is the same as.
func (s *Store) Builds(ctx context.Context, project, profileID string, limit int) ([]ProfileBuild, error) {
	if limit <= 0 {
		limit = -1 // SQLite's "no limit"
	}
	rows, err := s.read.QueryContext(ctx, buildsFrom+" WHERE b.project = ? AND b.profile_id = ? ORDER BY b.created DESC, b.rowid DESC LIMIT ?",
		project, profileID, limit)
	if err != nil {
		return nil, fmt.Errorf("listing the builds of %s: %w", profileID, err)
	}
	defer rows.Close()
	var out []ProfileBuild
	for rows.Next() {
		b, err := scanBuild(rows)
		if err != nil {
			return nil, fmt.Errorf("listing the builds of %s: %w", profileID, err)
		}
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing the builds of %s: %w", profileID, err)
	}
	return out, nil
}
