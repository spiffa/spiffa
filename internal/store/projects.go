package store

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// UseRule gives the assets.json entries of the assets whose names match
// the glob Match the use Use, such as game or reference.
type UseRule struct {
	Match string `json:"match"`
	Use   string `json:"use"`
}

// Project is a project Spiffa knows, learnt from a publish or added by hand.
type Project struct {
	// ID is the git directory the project's worktrees share, as assets
	// record their project, else its one folder.
	ID string
	// Main is the main worktree's folder, else the one folder.
	Main string
	// AssetsPath is where assets.json is in a checkout, relative to its
	// root.
	AssetsPath string
	// UseRules give a new entry its use, the first that matches.
	UseRules []UseRule
	Created  string
	// Handle is the project's short name in addresses, "" until it has
	// one; Name the name its spiffa.json gives, "" for none.
	Handle, Name string
	// Settings is the approved snapshot of its spiffa.json as JSON, nil
	// for none, and Fingerprint that snapshot's fingerprint; Approved and
	// ApprovedBy are when and by whom it was approved.
	Settings                          json.RawMessage
	Fingerprint, Approved, ApprovedBy string
	// Heads maps each repository top folder to the HEAD sha last read.
	Heads map[string]string
	// SettingsError is why the spiffa.json at HEAD could not be read, ""
	// for none.
	SettingsError string
}

const projectColumns = `id, main, assets_path, use_rules, created, coalesce(handle, ''), name, settings, coalesce(fingerprint, ''),
	coalesce(approved, ''), coalesce(approved_by, ''), heads, coalesce(settings_error, '')`

func scanProject(row interface{ Scan(...any) error }) (Project, error) {
	var p Project
	var rules, heads string
	var settings sql.NullString
	if err := row.Scan(&p.ID, &p.Main, &p.AssetsPath, &rules, &p.Created, &p.Handle, &p.Name, &settings, &p.Fingerprint,
		&p.Approved, &p.ApprovedBy, &heads, &p.SettingsError); err != nil {
		return Project{}, err
	}
	if err := json.Unmarshal([]byte(rules), &p.UseRules); err != nil {
		return Project{}, fmt.Errorf("reading the use rules of project %s: %w", p.ID, err)
	}
	if settings.Valid {
		p.Settings = json.RawMessage(settings.String)
	}
	if err := json.Unmarshal([]byte(heads), &p.Heads); err != nil {
		return Project{}, fmt.Errorf("reading the heads of project %s: %w", p.ID, err)
	}
	return p, nil
}

// EnsureProject makes the project p unless it is there, with the
// assets.json path assets.json unless p gives one, and the handle its main
// folder gives (HandleFor, EnsureHandle), and returns it as it is then. One
// that is there keeps its settings and handle, but takes p's Main when p
// gives one.
func (tx *Tx) EnsureProject(p Project) (Project, error) {
	if p.ID == "" {
		return Project{}, invalidf("a project needs an id")
	}
	if p.AssetsPath == "" {
		p.AssetsPath = "assets.json"
	}
	rules, err := rulesText(p.UseRules)
	if err != nil {
		return Project{}, err
	}
	err = tx.exec(`INSERT INTO projects (id, main, assets_path, use_rules, created) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET main = excluded.main WHERE excluded.main <> ''`,
		p.ID, p.Main, p.AssetsPath, rules, Now())
	if err != nil {
		return Project{}, fmt.Errorf("keeping project %s: %w", p.ID, err)
	}
	kept, err := tx.Project(p.ID)
	if err != nil || kept.Handle != "" {
		return kept, err
	}
	if kept.Handle, err = tx.EnsureHandle(kept.ID, HandleFor("", cmp.Or(kept.Main, kept.ID))); err != nil {
		return Project{}, err
	}
	return kept, nil
}

// maxHandle is the most runes HandleFor gives.
const maxHandle = 40

// notHandle is a run of what a handle has none of.
var notHandle = regexp.MustCompile(`[^a-z0-9]+`)

// HandleFor is the handle a project's name gives, else its main folder's
// name, the parent's for a main that is a git directory ending in .git (a
// project known only by its git directory): lowercase, each run of anything but a-z and 0-9 one '-', trimmed of
// '-', at most 40 runes; "project" when nothing is left.
func HandleFor(name, main string) string {
	if name == "" {
		if filepath.Base(main) == ".git" {
			main = filepath.Dir(main)
		}
		name = filepath.Base(main)
	}
	h := strings.Trim(notHandle.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if len(h) > maxHandle { // a-z, 0-9 and '-' are a byte each
		h = strings.TrimRight(h[:maxHandle], "-")
	}
	return cmp.Or(h, "project")
}

// checkHandle refuses a handle HandleFor would not give, such as "-", the
// address of the assets in no project (/p/-/a/<slug>).
func checkHandle(h string) error {
	if h == "" || HandleFor(h, "") != h {
		return invalidf("%q is no handle: give lowercase letters, digits and '-' inside", h)
	}
	return nil
}

// numberedHandle is want-n, want cut so that it is a handle of at most
// maxHandle bytes too (checkHandle).
func numberedHandle(want string, n int) string {
	suffix := "-" + strconv.Itoa(n)
	if len(want)+len(suffix) > maxHandle {
		want = strings.TrimRight(want[:maxHandle-len(suffix)], "-")
	}
	return want + suffix
}

// EnsureHandle gives the project the handle want, else the first of
// want-2, want-3… (numberedHandle) that no other project has or had
// (project_handles), and returns it. A project's handle that it had before goes to
// project_handles, so that it still leads to the project.
func (tx *Tx) EnsureHandle(projectID, want string) (string, error) {
	if err := checkHandle(want); err != nil {
		return "", err
	}
	var current string
	err := tx.tx.QueryRowContext(tx.ctx, "SELECT coalesce(handle, '') FROM projects WHERE id = ?", projectID).Scan(&current)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("project %s: %w", projectID, ErrNotFound)
	}
	if err != nil {
		return "", fmt.Errorf("reading the handle of %s: %w", projectID, err)
	}
	handle := want
	for n := 2; handle != current; n++ {
		var taken bool
		err := tx.tx.QueryRowContext(tx.ctx, `SELECT EXISTS (SELECT 1 FROM projects WHERE handle = ?1 AND id <> ?2)
			OR EXISTS (SELECT 1 FROM project_handles WHERE handle = ?1 AND project <> ?2)`, handle, projectID).Scan(&taken)
		if err != nil {
			return "", fmt.Errorf("finding a handle for %s: %w", projectID, err)
		}
		if !taken {
			break
		}
		handle = numberedHandle(want, n)
	}
	if handle == current {
		return current, nil
	}
	if err := tx.exec("DELETE FROM project_handles WHERE handle = ?", handle); err != nil {
		return "", fmt.Errorf("giving %s the handle %s: %w", projectID, handle, err)
	}
	if current != "" {
		if err := tx.exec("INSERT INTO project_handles (handle, project, created) VALUES (?, ?, ?)", current, projectID, Now()); err != nil {
			return "", fmt.Errorf("keeping the old handle %s of %s: %w", current, projectID, err)
		}
	}
	if err := tx.exec("UPDATE projects SET handle = ? WHERE id = ?", handle, projectID); err != nil {
		return "", fmt.Errorf("giving %s the handle %s: %w", projectID, handle, err)
	}
	return handle, nil
}

// ClaimHandle is EnsureHandle, but a project that holds want and was never
// listed (it has no asset that is not archived, no request and no approved
// settings), as a throwaway folder an agent once named, first gives want
// up: it takes the first of want-2, want-3… (numberedHandle) that no other
// project has or had, and want no longer leads to it.
func (tx *Tx) ClaimHandle(projectID, want string) (string, error) {
	if err := checkHandle(want); err != nil {
		return "", err
	}
	var squatter string
	err := tx.tx.QueryRowContext(tx.ctx, `SELECT id FROM projects p WHERE handle = ?1 AND id <> ?2 AND settings IS NULL
		AND NOT EXISTS (SELECT 1 FROM assets a WHERE a.project = p.id AND a.archived IS NULL)
		AND NOT EXISTS (SELECT 1 FROM requests r WHERE r.project = p.id)`, want, projectID).Scan(&squatter)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return tx.EnsureHandle(projectID, want)
	case err != nil:
		return "", fmt.Errorf("finding who holds the handle %s: %w", want, err)
	}
	for n := 2; ; n++ {
		handle := numberedHandle(want, n)
		var taken bool
		err := tx.tx.QueryRowContext(tx.ctx, `SELECT EXISTS (SELECT 1 FROM projects WHERE handle = ?1)
			OR EXISTS (SELECT 1 FROM project_handles WHERE handle = ?1 AND project <> ?2)`, handle, squatter).Scan(&taken)
		if err != nil {
			return "", fmt.Errorf("finding a handle for %s: %w", squatter, err)
		}
		if taken {
			continue
		}
		if err := tx.exec("DELETE FROM project_handles WHERE handle = ?", handle); err != nil {
			return "", fmt.Errorf("giving %s the handle %s: %w", squatter, handle, err)
		}
		if err := tx.exec("UPDATE projects SET handle = ? WHERE id = ?", handle, squatter); err != nil {
			return "", fmt.Errorf("giving %s the handle %s: %w", squatter, handle, err)
		}
		return tx.EnsureHandle(projectID, want)
	}
}

// GiveHandles gives each project that has no handle the one its main
// folder gives (EnsureHandle), the oldest first.
func (tx *Tx) GiveHandles() error {
	rows, err := tx.tx.QueryContext(tx.ctx, "SELECT id, main FROM projects WHERE handle IS NULL ORDER BY created, rowid")
	if err != nil {
		return fmt.Errorf("reading the projects without a handle: %w", err)
	}
	var without [][2]string
	for rows.Next() {
		var id, main string
		if err := rows.Scan(&id, &main); err != nil {
			rows.Close()
			return fmt.Errorf("reading the projects without a handle: %w", err)
		}
		without = append(without, [2]string{id, main})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("reading the projects without a handle: %w", err)
	}
	for _, p := range without {
		if _, err := tx.EnsureHandle(p[0], HandleFor("", cmp.Or(p[1], p[0]))); err != nil {
			return err
		}
	}
	return nil
}

// UnknownProjects lists, sorted, the projects assets name that have no
// projects row.
func (s *Store) UnknownProjects(ctx context.Context) ([]string, error) {
	rows, err := s.read.QueryContext(ctx, `SELECT DISTINCT project FROM assets
		WHERE project <> '' AND project NOT IN (SELECT id FROM projects) ORDER BY project`)
	if err != nil {
		return nil, fmt.Errorf("listing the unknown projects: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("listing the unknown projects: %w", err)
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// ProjectByHandle returns the project with that handle, or that had it
// before (project_handles).
func (s *Store) ProjectByHandle(ctx context.Context, handle string) (Project, error) {
	return oneProject(s.read.QueryRowContext(ctx, "SELECT "+projectColumns+` FROM projects
		WHERE handle = ?1 OR id = (SELECT project FROM project_handles WHERE handle = ?1)`, handle), handle)
}

// Approval is what allowing a project's settings makes them: Settings, the
// approved snapshot as JSON (nil for none), with its Fingerprint, approved
// now by the principal By; Heads, each repository top folder mapped to the
// HEAD it was read at; and the settings it gives, Name, AssetsPath and
// UseRules.
type Approval struct {
	Settings         json.RawMessage
	Fingerprint, By  string
	Heads            map[string]string
	Name, AssetsPath string
	UseRules         []UseRule
}

// SetSettings makes a the project's approved settings; a project that is
// not there is an ErrNotFound.
func (tx *Tx) SetSettings(id string, a Approval) error {
	rules, err := rulesText(a.UseRules)
	if err != nil {
		return err
	}
	heads, err := headsText(a.Heads)
	if err != nil {
		return err
	}
	res, err := tx.tx.ExecContext(tx.ctx, `UPDATE projects SET settings = ?, fingerprint = ?, approved = ?, approved_by = ?, heads = ?, name = ?,
		assets_path = ?, use_rules = ? WHERE id = ?`,
		jsonOrNull(a.Settings), orNull(a.Fingerprint), Now(), orNull(a.By), heads, a.Name, a.AssetsPath, rules, id)
	if err != nil {
		return fmt.Errorf("approving the settings of project %s: %w", id, err)
	}
	return oneRow(res, "project "+id)
}

// SetHeads keeps heads, each repository top folder mapped to the HEAD last
// read, with the project.
func (tx *Tx) SetHeads(id string, heads map[string]string) error {
	text, err := headsText(heads)
	if err != nil {
		return err
	}
	res, err := tx.tx.ExecContext(tx.ctx, "UPDATE projects SET heads = ? WHERE id = ?", text, id)
	if err != nil {
		return fmt.Errorf("keeping the heads of project %s: %w", id, err)
	}
	return oneRow(res, "project "+id)
}

// SetSettingsError keeps why the project's spiffa.json at HEAD cannot be
// read; "" clears it.
func (tx *Tx) SetSettingsError(id, msg string) error {
	res, err := tx.tx.ExecContext(tx.ctx, "UPDATE projects SET settings_error = ? WHERE id = ?", orNull(msg), id)
	if err != nil {
		return fmt.Errorf("keeping the settings error of project %s: %w", id, err)
	}
	return oneRow(res, "project "+id)
}

// headsText is heads as the projects table keeps them, {} for none.
func headsText(heads map[string]string) (string, error) {
	data, err := json.Marshal(orEmptyMap(heads))
	return string(data), err
}

// rulesText is the use rules as the projects table keeps them, [] for
// none.
func rulesText(rules []UseRule) (string, error) {
	if rules == nil {
		rules = []UseRule{}
	}
	data, err := json.Marshal(rules)
	return string(data), err
}

// Project returns the project with that id.
func (s *Store) Project(ctx context.Context, id string) (Project, error) {
	return oneProject(s.read.QueryRowContext(ctx, "SELECT "+projectColumns+" FROM projects WHERE id = ?", id), id)
}

// Project is (*Store).Project inside the transaction.
func (tx *Tx) Project(id string) (Project, error) {
	return oneProject(tx.tx.QueryRowContext(tx.ctx, "SELECT "+projectColumns+" FROM projects WHERE id = ?", id), id)
}

func oneProject(row *sql.Row, id string) (Project, error) {
	p, err := scanProject(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Project{}, fmt.Errorf("project %s: %w", id, ErrNotFound)
	}
	if err != nil {
		return Project{}, fmt.Errorf("reading project %s: %w", id, err)
	}
	return p, nil
}

// Projects lists the projects Spiffa knows, by id.
func (s *Store) Projects(ctx context.Context) ([]Project, error) {
	rows, err := s.read.QueryContext(ctx, "SELECT "+projectColumns+" FROM projects ORDER BY id")
	if err != nil {
		return nil, fmt.Errorf("listing projects: %w", err)
	}
	defer rows.Close()
	var out []Project
	for rows.Next() {
		p, err := scanProject(rows)
		if err != nil {
			return nil, fmt.Errorf("listing projects: %w", err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing projects: %w", err)
	}
	return out, nil
}

// BindEntry binds an asset to the assets.json entry entryID.
func (tx *Tx) BindEntry(assetID, entryID string) error {
	return tx.setOne("assets", "entry_id", entryID, assetID)
}

// UnbindProject clears the entry id of every asset of the project,
// archived ones too, and the entry version of each of their versions.
func (tx *Tx) UnbindProject(project string) error {
	if _, err := tx.tx.ExecContext(tx.ctx,
		"UPDATE versions SET entry_version = NULL WHERE asset_id IN (SELECT id FROM assets WHERE project = ?)", project); err != nil {
		return fmt.Errorf("clearing the entry versions of %s: %w", project, err)
	}
	if _, err := tx.tx.ExecContext(tx.ctx, "UPDATE assets SET entry_id = NULL WHERE project = ?", project); err != nil {
		return fmt.Errorf("clearing the entry ids of %s: %w", project, err)
	}
	return nil
}

// AssetsByEntry lists the assets of the project bound to the entry
// entryID, by slug; several may carry one entry.
func (s *Store) AssetsByEntry(ctx context.Context, project, entryID string) ([]Asset, error) {
	rows, err := s.read.QueryContext(ctx, "SELECT "+assetColumns+" FROM assets a WHERE a.project = ? AND a.entry_id = ? ORDER BY a.slug",
		project, entryID)
	if err != nil {
		return nil, fmt.Errorf("listing the assets of entry %s: %w", entryID, err)
	}
	defer rows.Close()
	var out []Asset
	for rows.Next() {
		var a Asset
		if err := scanAsset(rows, &a); err != nil {
			return nil, fmt.Errorf("listing the assets of entry %s: %w", entryID, err)
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing the assets of entry %s: %w", entryID, err)
	}
	return out, nil
}

// SetEntryVersion records n, the version number the assets.json entry
// gives the version.
func (tx *Tx) SetEntryVersion(versionID string, n int) error {
	return tx.setOne("versions", "entry_version", n, versionID)
}

// setOne sets column of the row id of table, one of the tables whose rows
// have ids; no such row is an ErrNotFound.
func (tx *Tx) setOne(table, column string, value any, id string) error {
	res, err := tx.tx.ExecContext(tx.ctx, "UPDATE "+table+" SET "+column+" = ? WHERE id = ?", value, id)
	if err != nil {
		return fmt.Errorf("setting %s of %s: %w", column, id, err)
	}
	return oneRow(res, table+" "+id)
}

// oneRow is an ErrNotFound naming what when res changed no row.
func oneRow(res sql.Result, what string) error {
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("changing %s: %w", what, err)
	}
	if n == 0 {
		return fmt.Errorf("%s: %w", what, ErrNotFound)
	}
	return nil
}

// AssetsByEntry lists the assets of the project bound to the entry
// entryID inside the transaction, as Store.AssetsByEntry does.
func (tx *Tx) AssetsByEntry(project, entryID string) ([]Asset, error) {
	rows, err := tx.tx.QueryContext(tx.ctx, "SELECT "+assetColumns+" FROM assets a WHERE a.project = ? AND a.entry_id = ? ORDER BY a.slug",
		project, entryID)
	if err != nil {
		return nil, fmt.Errorf("listing the assets of entry %s: %w", entryID, err)
	}
	defer rows.Close()
	var out []Asset
	for rows.Next() {
		var a Asset
		if err := scanAsset(rows, &a); err != nil {
			return nil, fmt.Errorf("listing the assets of entry %s: %w", entryID, err)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ProjectCount is what waits in a project and when it last changed.
// AwaitingOwner counts what awaits the owner on its assets, as the asset
// list does (AssetRow.AwaitingOwner): the latest versions with no verdict
// (versions_awaiting_owner) and the threads an agent wrote on last
// (threads_awaiting_owner), none on an archived asset; PendingRequests its
// pending requests, and Changed is its assets' newest active time, "" for
// none. Listed tells whether the project list shows it: it has an asset
// that is not archived, a pending request, or approved settings.
type ProjectCount struct {
	AwaitingOwner, PendingRequests int
	Changed                        string
	Listed                         bool
}

// ProjectCounts maps the id of each project to its ProjectCount: of every
// project, or for a slug other than "" of those that have an asset of that
// slug or an alias of it, archived or not.
func (s *Store) ProjectCounts(ctx context.Context, slug string) (map[string]ProjectCount, error) {
	rows, err := s.read.QueryContext(ctx, withReviewState+`,
		counted AS (
			SELECT p.id, p.settings IS NOT NULL AS approved,
				(SELECT count(*) FROM threads_awaiting_owner w JOIN assets a ON a.id = w.asset_id WHERE a.project = p.id)
					+ (SELECT count(*) FROM versions_awaiting_owner w JOIN assets a ON a.id = w.asset_id WHERE a.project = p.id) AS awaiting_owner,
				(SELECT count(*) FROM requests r WHERE r.project = p.id AND r.status = 'pending') AS pending,
				coalesce((SELECT max(a.active) FROM assets a WHERE a.project = p.id), '') AS changed,
				EXISTS (SELECT 1 FROM assets a WHERE a.project = p.id AND a.archived IS NULL) AS live
			FROM projects p
			WHERE ?1 = '' OR EXISTS (SELECT 1 FROM assets a WHERE a.project = p.id AND a.slug = ?1)
				OR EXISTS (SELECT 1 FROM asset_aliases al WHERE al.project = p.id AND al.slug = ?1))
		SELECT id, awaiting_owner, pending, changed, live OR pending > 0 OR approved FROM counted`, slug)
	if err != nil {
		return nil, fmt.Errorf("counting the projects' waits: %w", err)
	}
	defer rows.Close()
	out := map[string]ProjectCount{}
	for rows.Next() {
		var id string
		var c ProjectCount
		if err := rows.Scan(&id, &c.AwaitingOwner, &c.PendingRequests, &c.Changed, &c.Listed); err != nil {
			return nil, fmt.Errorf("counting the projects' waits: %w", err)
		}
		out[id] = c
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("counting the projects' waits: %w", err)
	}
	return out, nil
}
