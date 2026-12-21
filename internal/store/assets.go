package store

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// Asset is something under review: a code review, a text, an image, a model,
// a scene, a video or a sound. Its versions are what gets reviewed.
type Asset struct {
	ID          string
	Slug        string // human-readable and unique, such as char-06/head
	Kind        string // code, text, image, model, scene, video or audio
	Name        string
	Description string
	// Project is the repository whose agents work on the asset: its git
	// common dir, so that every worktree counts as the same project.
	Project string
	Meta    json.RawMessage
	// CodeKey names a code review by its repository, bases and heads;
	// empty for other kinds.
	CodeKey string
	Created string
	// CreatedBy is the principal who made the asset: its first publisher,
	// the caller of POST /api/assets or a code review's opener; "" for an
	// asset made before Spiffa recorded it and without a version then.
	CreatedBy string
	Archived  string
	// EntryID is the id of the project's assets.json entry the asset is
	// bound to, "" for none (BindEntry).
	EntryID string
	// Category is the asset's own category path, such as
	// environment/trees, "" for none (SetCategory). A part has none of its
	// own: the list shows its root's (AssetRow.Category).
	Category string
	// Handle is the handle of its project, read with the asset; "" for an
	// asset in no project.
	Handle string
}

var (
	slugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._/-]{0,119}$`)
	// slugPart is what each part between slashes must start with, so that
	// no part is empty, "." or "..", which URLs clean away, or "-", which
	// the API uses to end a slug.
	slugPart = regexp.MustCompile(`^[a-z0-9]`)
	// number is a part that is a number, which after a part "v" would read
	// as a version in the page's address /a/<slug>/v/<n>.
	number = regexp.MustCompile(`^[0-9]+$`)
)

// assetKinds are the kinds an asset can be; the assets table's CHECK lists
// the same.
var assetKinds = []string{"code", "text", "image", "model", "scene", "video", "audio"}

// ValidKind tells whether kind is one an asset can be. A thread's anchor
// names one too, as the medium it is on.
func ValidKind(kind string) bool {
	return slices.Contains(assetKinds, kind)
}

// CheckKind refuses, with an ErrInvalid that lists the kinds, a kind an
// asset cannot have.
func CheckKind(kind string) error {
	if !ValidKind(kind) {
		return invalidf("kind %q: give one of %s", kind, strings.Join(assetKinds, ", "))
	}
	return nil
}

// CheckSlug refuses, with an ErrInvalid that says why, a slug an asset
// cannot have: at most 120 lowercase letters, digits, '.', '_', '-' and
// '/', each part between slashes starting with a letter or a digit, and no
// part "v" followed by a part that is a number, so that the page's address
// of a version, /a/<slug>/v/<n>, always reads back from its end.
func CheckSlug(slug string) error {
	parts := strings.Split(slug, "/")
	if !slugPattern.MatchString(slug) || slices.ContainsFunc(parts, func(p string) bool { return !slugPart.MatchString(p) }) {
		return invalidf("slug %q: use at most 120 lowercase letters, digits, '.', '_', '-' and '/', each part between slashes starting with a letter or digit", slug)
	}
	for i := range len(parts) - 1 {
		if parts[i] == "v" && number.MatchString(parts[i+1]) {
			return invalidf("slug %q: a part v followed by a number, as in /v/<n>, is how the page names a version; name the parts otherwise", slug)
		}
	}
	return nil
}

// CreateAsset adds an asset and returns it with its ID, and with Created set
// to now unless it was given. A slug that another asset has, archived or
// not, or had before a rename (an alias), is an ErrConflict; a part with a
// category of its own is refused.
func (tx *Tx) CreateAsset(a Asset) (Asset, error) {
	if err := CheckSlug(a.Slug); err != nil {
		return Asset{}, err
	}
	if err := CheckKind(a.Kind); err != nil {
		return Asset{}, err
	}
	if err := CheckOwnCategory(a.Kind, a.Slug, a.Category); err != nil {
		return Asset{}, err
	}
	if err := tx.refuseAlias(a.Project, a.Slug, ""); err != nil {
		return Asset{}, err
	}
	if len(a.Meta) > 0 && !json.Valid(a.Meta) {
		return Asset{}, invalidf("the meta of %s is not JSON", a.Slug)
	}
	var taken bool
	if err := tx.tx.QueryRowContext(tx.ctx, "SELECT EXISTS (SELECT 1 FROM assets WHERE project = ? AND slug = ?)", a.Project, a.Slug).Scan(&taken); err != nil {
		return Asset{}, fmt.Errorf("creating asset %s: %w", a.Slug, err)
	}
	if taken {
		return Asset{}, conflict("that slug is taken")
	}
	a.ID = newID()
	if a.Created == "" {
		a.Created = Now()
	}
	a.Meta = json.RawMessage(jsonOr(a.Meta))
	_, err := tx.tx.ExecContext(tx.ctx, `INSERT INTO assets (id, slug, kind, name, description, project, meta, code_key, created, active,
			created_by, archived, category)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		a.ID, a.Slug, a.Kind, a.Name, a.Description, a.Project, string(a.Meta), orNull(a.CodeKey), a.Created, a.Created,
		orNull(a.CreatedBy), orNull(a.Archived), a.Category)
	if err != nil {
		return Asset{}, fmt.Errorf("creating asset %s: %w", a.Slug, err)
	}
	if err := tx.tx.QueryRowContext(tx.ctx, "SELECT coalesce((SELECT handle FROM projects WHERE id = ?), '')", a.Project).Scan(&a.Handle); err != nil {
		return Asset{}, fmt.Errorf("reading the handle of %s: %w", a.Project, err)
	}
	return a, nil
}

// RenameAsset gives an asset another name, with an asset.renamed event by
// by; the name it has already changes nothing.
func (tx *Tx) RenameAsset(assetID, name, by string) error {
	if blank(name) {
		return invalidf("an asset needs a name")
	}
	var old string
	err := tx.tx.QueryRowContext(tx.ctx, "SELECT name FROM assets WHERE id = ?", assetID).Scan(&old)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("asset %s: %w", assetID, ErrNotFound)
	}
	if err != nil {
		return fmt.Errorf("reading asset %s: %w", assetID, err)
	}
	if old == name {
		return nil
	}
	if err := tx.exec("UPDATE assets SET name = ? WHERE id = ?", name, assetID); err != nil {
		return fmt.Errorf("renaming asset %s: %w", assetID, err)
	}
	_, err = tx.Emit(Event{Type: "asset.renamed", ActorID: by, AssetID: assetID})
	return err
}

// TouchAsset marks an asset active now, as someone opening it does: the
// asset list ordered ByActivity puts it first. Emit marks the asset of an
// event with an actor the same way.
func (tx *Tx) TouchAsset(assetID string) error {
	return tx.MarkActive(assetID, Now())
}

// MarkActive moves an asset's active time on to at, never back: a time
// earlier than the one it has, such as an imported row's, leaves it as it
// is.
func (tx *Tx) MarkActive(assetID, at string) error {
	if err := tx.exec("UPDATE assets SET active = max(active, ?) WHERE id = ?", at, assetID); err != nil {
		return fmt.Errorf("marking asset %s active: %w", assetID, err)
	}
	return nil
}

const assetColumns = `a.id, a.slug, a.kind, a.name, a.description, a.project, a.meta, coalesce(a.code_key, '') AS code_key, a.created,
	coalesce(a.created_by, '') AS created_by, coalesce(a.archived, '') AS archived, coalesce(a.entry_id, '') AS entry_id, a.category,
	coalesce((SELECT ph.handle FROM projects ph WHERE ph.id = a.project), '') AS handle`

// scanAsset reads the assetColumns, then dest.
func scanAsset(row interface{ Scan(...any) error }, a *Asset, dest ...any) error {
	var meta string
	err := row.Scan(append([]any{&a.ID, &a.Slug, &a.Kind, &a.Name, &a.Description, &a.Project, &meta, &a.CodeKey, &a.Created, &a.CreatedBy, &a.Archived, &a.EntryID, &a.Category, &a.Handle},
		dest...)...)
	a.Meta = json.RawMessage(meta)
	return err
}

// AssetBySlug returns the asset of the project with that slug, archived
// or not, or else the asset of the project that had it before a rename
// (CurrentSlug). A project of "" matches every project: a slug that more
// than one has is an *AmbiguousError.
func (s *Store) AssetBySlug(ctx context.Context, project, slug string) (Asset, error) {
	return assetBySlug(ctx, s.read, project, slug)
}

// AssetBySlug is (*Store).AssetBySlug inside the transaction.
func (tx *Tx) AssetBySlug(project, slug string) (Asset, error) {
	return assetBySlug(tx.ctx, tx.tx, project, slug)
}

// AssetByID returns the asset with that ID, archived or not, as a
// version's derived files name it.
func (s *Store) AssetByID(ctx context.Context, id string) (Asset, error) {
	return oneAsset(s.read.QueryRowContext(ctx, "SELECT "+assetColumns+" FROM assets a WHERE a.id = ?", id), id)
}

// AmbiguousError is a slug looked up without a project that more than one
// project has. Projects are their handles (a project's id when it has
// none), sorted. It is an ErrConflict.
type AmbiguousError struct {
	Slug     string
	Projects []string
}

func (e *AmbiguousError) Error() string {
	return fmt.Sprintf("%s is in more than one project: %s; give the project", e.Slug, strings.Join(e.Projects, ", "))
}

func (e *AmbiguousError) Unwrap() error { return ErrConflict }

// InNoProject, as the project AssetBySlug is given, finds the assets in no
// project alone (project ""): it is the id of no project, whose assets are
// none.
const InNoProject = "-"

// NoProject is how an AmbiguousError names the assets that are in no
// project, such as a page's upload.
const NoProject = "(no project)"

// assetBySlug reads the asset with the slug ?2, else the one an alias ?2
// names, in the project ?1 or, for "", in any; no project has a slug that
// is both. A project that has none of that slug finds an asset in no
// project (project ""), as a page's upload or a publish with no folder
// makes it, so a scoped caller still reaches those. With each its
// project's handle.
func assetBySlug(ctx context.Context, q querier, project, slug string) (Asset, error) {
	rows, err := q.QueryContext(ctx, "SELECT "+assetColumns+` FROM assets a
		WHERE (?1 = '' OR a.project IN (?1, ''))
			AND (a.slug = ?2 OR a.id IN (SELECT al.asset_id FROM asset_aliases al WHERE al.slug = ?2 AND (?1 = '' OR al.project IN (?1, ''))))`,
		project, slug)
	if err != nil {
		return Asset{}, fmt.Errorf("reading asset %s: %w", slug, err)
	}
	defer rows.Close()
	var found []Asset
	var handles []string
	for rows.Next() {
		var a Asset
		if err := scanAsset(rows, &a); err != nil {
			return Asset{}, fmt.Errorf("reading asset %s: %w", slug, err)
		}
		handle := cmp.Or(a.Handle, a.Project, NoProject)
		found, handles = append(found, a), append(handles, handle)
	}
	if err := rows.Err(); err != nil {
		return Asset{}, fmt.Errorf("reading asset %s: %w", slug, err)
	}
	if own := slices.IndexFunc(found, func(a Asset) bool { return a.Project == project }); project != "" && own >= 0 {
		// the project's own asset of that slug wins over one in no project
		return found[own], nil
	}
	switch len(found) {
	case 0:
		return Asset{}, fmt.Errorf("asset %s: %w", slug, ErrNotFound)
	case 1:
		return found[0], nil
	}
	slices.Sort(handles)
	return Asset{}, &AmbiguousError{Slug: slug, Projects: slices.Compact(handles)}
}

// projectsMigration is the goose version of the migration that made slugs
// unique within a project (00054_projects.sql): before it, a slug was
// unique among all assets, as the old addresses /a/<slug> assume.
const projectsMigration = 54

// AssetsBeforeProjects are the assets, archived or not, with the slug, or
// with none of them an alias of it, that were created before the projects
// migration ran (projectsMigration, as goose's version table times it, to
// the second): those an old address /a/<slug> may name, of which there was
// one, as a slug won over an alias then. A database made with projects has
// none.
func (s *Store) AssetsBeforeProjects(ctx context.Context, slug string) ([]Asset, error) {
	rows, err := s.read.QueryContext(ctx, "SELECT "+assetColumns+` FROM assets a
		WHERE (a.slug = ?1 OR a.id IN (SELECT al.asset_id FROM asset_aliases al WHERE al.slug = ?1))
			AND a.created < (SELECT strftime('%Y-%m-%dT%H:%M:%fZ', g.tstamp) FROM goose_db_version g
				WHERE g.version_id = ?2 AND g.is_applied ORDER BY g.id DESC LIMIT 1)
		ORDER BY a.slug <> ?1, a.created`, slug, projectsMigration)
	if err != nil {
		return nil, fmt.Errorf("reading the old assets %s: %w", slug, err)
	}
	defer rows.Close()
	var out []Asset
	for rows.Next() {
		var a Asset
		if err := scanAsset(rows, &a); err != nil {
			return nil, fmt.Errorf("reading the old assets %s: %w", slug, err)
		}
		if len(out) > 0 && out[0].Slug == slug && a.Slug != slug {
			break // an alias, after the slug's assets
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading the old assets %s: %w", slug, err)
	}
	return out, nil
}

// oneAsset scans the asset named name (its slug or ID) from row.
func oneAsset(row *sql.Row, name string) (Asset, error) {
	var a Asset
	err := scanAsset(row, &a)
	if errors.Is(err, sql.ErrNoRows) {
		return Asset{}, fmt.Errorf("asset %s: %w", name, ErrNotFound)
	}
	if err != nil {
		return Asset{}, fmt.Errorf("reading asset %s: %w", name, err)
	}
	return a, nil
}

// AssetFilter picks the assets ListAssets returns. Empty fields match all.
type AssetFilter struct {
	// Slug keeps the one asset with this slug, archived or not.
	Slug string
	Kind string
	// Query keeps the assets it finds (search): in the slug or name, in
	// the words of the description, of a version's note or of a comment.
	Query   string
	Project string
	// NoProject keeps the assets in no project (Project ""), such as a
	// page's upload, which Project "", every project's, does not.
	NoProject bool
	// Repo keeps the code reviews opened in this checkout (CodeMeta.Repo).
	Repo string
	// Category keeps the assets whose shown category (AssetRow.Category)
	// is this one or under it: environment keeps environment/trees.
	Category string
	// Waiting keeps the assets with something for the owner to do
	// (AssetRow.AwaitingOwner).
	Waiting bool
	// ByActivity lists the asset someone last made, opened or acted on
	// first (TouchAsset, Emit), instead of the one with the newest version.
	ByActivity bool
	// Archived lists the archived assets in place of the others, the one
	// archived last first.
	Archived bool
	Limit    int // 0 is no limit
}

// AssetRow is an asset as the asset list shows it.
type AssetRow struct {
	Asset
	// Latest is the newest version that is neither a draft nor withdrawn;
	// nil when there is none.
	Latest           *Version
	LatestAuthor     string // the name of Latest's author
	LatestAuthorKind string // owner, agent or viewer
	// Status is Latest's: in_review until a verdict, then approved,
	// changes_requested or declined as the latest verdict says; empty
	// without a version.
	Status string
	Open   int // open threads
	// Awaiting counts what no agent has answered yet: the threads and the
	// versions awaiting an agent (withReviewState).
	Awaiting int
	// DraftsOnly marks a test asset: every version it has, if any, is a
	// draft.
	DraftsOnly bool
	// AwaitingOwner counts what the owner has to do: Latest while it has
	// no verdict, and the threads awaiting the owner (withReviewState), as
	// an agent wrote on them last. An imported Latest (ImportTool), which
	// its source gave no verdict, awaits none until something new
	// happens on the asset after the import (newSinceImport). Nothing on
	// an archived asset counts.
	AwaitingOwner int
	// Category is the category the list shows: a part's root's
	// (RootOf), else the asset's own (Asset.Category).
	Category string
}

// ListAssets returns the assets that are not archived, or with f.Archived
// those that are, the one archived last first (either way, the one the
// filter names by its slug too), the one with the newest latest version
// first, or with f.ByActivity the one someone acted on last; an asset
// without versions counts by its creation time.
func (s *Store) ListAssets(ctx context.Context, f AssetFilter) ([]AssetRow, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = -1 // SQLite's "no limit"
	}
	found, term, prefix := search(f.Query)
	rows, err := s.read.QueryContext(ctx, withReviewState+`,
		listed AS (
			SELECT `+assetColumns+`,
				coalesce(v.id, '') AS v_id, coalesce(v.number, 0) AS v_number, coalesce(v.label, '') AS v_label,
				coalesce(v.note, '') AS v_note, coalesce(v.author_id, '') AS v_author_id,
				coalesce(v.source, '{}') AS v_source, coalesce(v.profile, '{}') AS v_profile,
				coalesce(v.draft, 0) AS v_draft, coalesce(v.withdrawn, '') AS v_withdrawn, coalesce(v.created, '') AS v_created,
				coalesce(v.entry_version, 0) AS v_entry_version,
				NOT EXISTS (SELECT 1 FROM versions dv WHERE dv.asset_id = a.id AND dv.draft = 0) AS drafts_only,
				coalesce(p.display_name, '') AS author_name, coalesce(p.kind, '') AS author_kind,
				CASE WHEN v.id IS NULL THEN '' ELSE coalesce(lv.verdict, 'in_review') END AS status,
				(SELECT count(*) FROM threads t WHERE t.asset_id = a.id AND t.status = 'open') AS open,
				coalesce(wt.n, 0) + coalesce(wv.n, 0) AS awaiting,
				coalesce(vo.n, 0) + coalesce(wo.n, 0) AS awaiting_owner,
				coalesce(v.created, a.created) AS sort_time, a.active,
				CASE WHEN a.kind <> 'code' AND instr(a.slug, '/') > 0
					THEN coalesce((SELECT r.category FROM assets r WHERE r.project = a.project AND r.slug = substr(a.slug, 1, instr(a.slug, '/') - 1)), '')
					ELSE a.category END AS shown_category
			FROM assets a
			LEFT JOIN versions v ON v.id = (
				SELECT nv.id FROM versions nv WHERE nv.asset_id = a.id AND nv.draft = 0 AND nv.withdrawn IS NULL ORDER BY nv.number DESC LIMIT 1)
			LEFT JOIN principals p ON p.id = v.author_id
			LEFT JOIN latest_verdicts lv ON lv.version_id = v.id
			LEFT JOIN (SELECT asset_id, count(*) AS n FROM threads_awaiting_agent GROUP BY asset_id) wt ON wt.asset_id = a.id
			LEFT JOIN (SELECT asset_id, count(*) AS n FROM versions_awaiting_agent GROUP BY asset_id) wv ON wv.asset_id = a.id
			LEFT JOIN (SELECT asset_id, count(*) AS n FROM threads_awaiting_owner GROUP BY asset_id) wo ON wo.asset_id = a.id
			LEFT JOIN (SELECT asset_id, count(*) AS n FROM versions_awaiting_owner GROUP BY asset_id) vo ON vo.asset_id = a.id
			WHERE (CASE WHEN ?10 THEN a.archived IS NOT NULL ELSE a.archived IS NULL END) OR a.slug = ?6
		)
		SELECT id, slug, kind, name, description, project, meta, code_key, created, created_by, archived, entry_id, category, handle,
			v_id, v_number, v_label, v_note, v_author_id, v_source, v_profile, v_draft, v_withdrawn, v_created,
			v_entry_version, drafts_only, author_name, author_kind, status, open, awaiting, awaiting_owner, shown_category
		FROM listed
		WHERE (?6 = '' OR slug = ?6)
			AND (?1 = '' OR kind = ?1)
			AND (?2 = '' OR project = ?2)
			AND (?12 = 0 OR project = '')
			AND (?8 = '' OR (kind = 'code' AND json_extract(meta, '$.repo') = ?8))
			AND `+found+`
			AND (?4 = 0 OR awaiting_owner > 0)
			AND (?11 = '' OR shown_category = ?11 OR substr(shown_category, 1, length(?11) + 1) = ?11 || '/')
		ORDER BY CASE WHEN ?10 THEN archived END DESC, CASE WHEN ?9 THEN active END DESC, sort_time DESC, slug
		LIMIT ?5`,
		f.Kind, f.Project, term, f.Waiting, limit, f.Slug, prefix, f.Repo, f.ByActivity, f.Archived, f.Category, f.NoProject)
	if err != nil {
		return nil, fmt.Errorf("listing assets: %w", err)
	}
	defer rows.Close()
	var out []AssetRow
	for rows.Next() {
		var r AssetRow
		var v Version
		var source, profile string
		err := scanAsset(rows, &r.Asset,
			&v.ID, &v.Number, &v.Label, &v.Note, &v.AuthorID, &source, &profile, &v.Draft, &v.Withdrawn, &v.Created,
			&v.EntryVersion, &r.DraftsOnly, &r.LatestAuthor, &r.LatestAuthorKind, &r.Status, &r.Open, &r.Awaiting, &r.AwaitingOwner, &r.Category)
		if err != nil {
			return nil, fmt.Errorf("listing assets: %w", err)
		}
		if v.ID != "" {
			v.AssetID = r.ID
			v.Source, v.Profile = json.RawMessage(source), json.RawMessage(profile)
			r.Latest = &v
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing assets: %w", err)
	}
	return out, nil
}

// newSinceImport finds, in versions_awaiting_owner (withReviewState), what
// happened on asset a after the import that brought its latest version v:
// a thread that did not come with the import, an agent's comment that did
// not (a reply), or a newer version that did not (a draft, as a newer one
// that counts is the latest itself). Imported rows and the owner's replies
// are not news.
const newSinceImport = `SELECT 1 FROM threads t WHERE t.asset_id = a.id AND t.imported = 0
	UNION ALL SELECT 1 FROM threads t JOIN comments c ON c.thread_id = t.id JOIN principals p ON p.id = c.author_id
		WHERE t.asset_id = a.id AND c.imported = 0 AND p.kind = 'agent'
	UNION ALL SELECT 1 FROM versions nv WHERE nv.asset_id = a.id AND nv.number > v.number AND json_extract(nv.source, '$.tool') IS NOT '` + ImportTool + `'`

// minTrigram is the shortest query the search tables take: search_names
// matches by trigrams.
const minTrigram = 3

// search is ListAssets' condition on the listed assets for a query, with
// the term and the prefix term it binds to ?3 and ?7. A query of three or
// more characters is a phrase searched in search_names, where it matches
// any part of a slug or name, and in search, where it matches the start of
// words in any case and with or without diacritics. A shorter one, which no
// trigram holds, is looked for in the slug, name and description as
// written, ignoring the case of ASCII letters.
func search(query string) (cond, term, prefix string) {
	switch {
	case query == "":
		return "1", "", ""
	case utf8.RuneCountInString(query) < minTrigram:
		like := "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(query) + "%"
		return `(slug LIKE ?3 ESCAPE '\' OR name LIKE ?3 ESCAPE '\' OR description LIKE ?3 ESCAPE '\')`, like, ""
	}
	// A phrase in double quotes, with its own quotes doubled, is searched as
	// text: FTS5's operators in it mean nothing.
	phrase := `"` + strings.ReplaceAll(query, `"`, `""`) + `"`
	return `id IN (SELECT doc_id FROM search_names WHERE search_names MATCH ?3
			UNION SELECT asset_id FROM search WHERE search MATCH ?7)`, phrase, phrase + "*"
}

// SetAssetProfile sets the look an asset is drawn in when the page's
// address names none, as "profile" in its meta: a profile's id, or "three"
// for Spiffa's own; nil takes it away. The rest of the meta stays.
func (tx *Tx) SetAssetProfile(assetID string, profile *string) error {
	query, args := "UPDATE assets SET meta = json_remove(meta, '$.profile') WHERE id = ?", []any{assetID}
	if profile != nil {
		query, args = "UPDATE assets SET meta = json_set(meta, '$.profile', ?) WHERE id = ?", []any{*profile, assetID}
	}
	res, err := tx.tx.ExecContext(tx.ctx, query, args...)
	if err != nil {
		return fmt.Errorf("choosing the look of asset %s: %w", assetID, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("choosing the look of asset %s: %w", assetID, err)
	}
	if n == 0 {
		return fmt.Errorf("asset %s: %w", assetID, ErrNotFound)
	}
	return nil
}

// SetAssetSceneStyle sets the scene style an asset is drawn with, the name
// of one its project allows, as "sceneStyle" in its meta. The rest of the
// meta stays.
func (tx *Tx) SetAssetSceneStyle(assetID, name string) error {
	err := tx.exec("UPDATE assets SET meta = json_set(meta, '$.sceneStyle', ?) WHERE id = ?", name, assetID)
	if err != nil {
		return fmt.Errorf("setting the scene style of asset %s: %w", assetID, err)
	}
	return nil
}

// SetAssetView keeps v, a saved view as JSON, in the asset's meta.views
// under key, beside the meta's other keys; nil takes the view away.
func (tx *Tx) SetAssetView(assetID, key string, v json.RawMessage) error {
	path := `$.views."` + key + `"`
	query, args := "UPDATE assets SET meta = json_remove(meta, ?) WHERE id = ?", []any{path, assetID}
	if v != nil {
		query, args = `UPDATE assets SET meta = json_set(meta, ?, json(?)) WHERE id = ?`, []any{path, string(v), assetID}
	}
	res, err := tx.tx.ExecContext(tx.ctx, query, args...)
	if err != nil {
		return fmt.Errorf("saving view %s of asset %s: %w", key, assetID, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("saving view %s of asset %s: %w", key, assetID, err)
	}
	if n == 0 {
		return fmt.Errorf("asset %s: %w", assetID, ErrNotFound)
	}
	return nil
}

// ArchiveAsset archives an asset: it leaves the asset list, and nothing on it
// awaits an agent any more. An archived asset stays as it is.
func (tx *Tx) ArchiveAsset(assetID, by string) error {
	return tx.setArchived(assetID, by, true)
}

// UnarchiveAsset brings an archived asset back to the asset list, with its
// versions and threads as they were. An asset that is not archived stays as
// it is.
func (tx *Tx) UnarchiveAsset(assetID, by string) error {
	return tx.setArchived(assetID, by, false)
}

// setArchived archives an asset or brings it back, with an asset.archived or
// asset.unarchived event, unless it already is as asked.
func (tx *Tx) setArchived(assetID, by string, archive bool) error {
	var archived sql.NullString
	err := tx.tx.QueryRowContext(tx.ctx, "SELECT archived FROM assets WHERE id = ?", assetID).Scan(&archived)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("asset %s: %w", assetID, ErrNotFound)
	}
	if err != nil {
		return fmt.Errorf("reading asset %s: %w", assetID, err)
	}
	if archived.Valid == archive {
		return nil
	}
	at, event := "", "asset.unarchived"
	if archive {
		at, event = Now(), "asset.archived"
	}
	if err := tx.exec("UPDATE assets SET archived = ? WHERE id = ?", orNull(at), assetID); err != nil {
		return fmt.Errorf("recording %s of %s: %w", event, assetID, err)
	}
	_, err = tx.Emit(Event{Type: event, ActorID: by, AssetID: assetID})
	return err
}
