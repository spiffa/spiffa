package store

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Thread is a discussion on a version of an asset: a root comment and the
// replies to it. Spiffa's rules hold: a reply goes to the thread, never to
// another reply; any reply reopens a resolved thread; deleting the root
// deletes the thread.
type Thread struct {
	ID        string
	AssetID   string
	VersionID string // the version it was written on
	// AssetSlug, AssetHandle, the handle of the asset's project ("" for
	// none), and Version, the number of VersionID, are read with the
	// thread.
	AssetSlug   string
	AssetHandle string
	Version     int
	FileRole    string
	// Anchor is the spot, in one shape per medium; nil for a general comment.
	Anchor     json.RawMessage
	Status     string // open or resolved
	ResolvedBy string
	ResolvedAt string
	ResolvedIn int // the version number that fixed it; 0 when none was named
	CreatedBy  string
	Created    string
	Updated    string
	// Imported threads came from an earlier review tool (ImportThread).
	Imported bool
	// ImportUnread marks an imported thread no agent had read on the old
	// pages; it awaits an agent as a new one does.
	ImportUnread bool
	Comments     []Comment // oldest first; the first is the root
	// AwaitingAgent is true while the thread is open, on an asset that is
	// not archived, and its newest comment is an owner's
	// (threads_awaiting_agent); an imported thread's only while it is
	// unread, or once the owner writes in it.
	AwaitingAgent bool
}

// Comment is one message of a thread.
type Comment struct {
	ID         string
	ThreadID   string
	AuthorID   string
	AuthorKind string // owner, agent or viewer
	AuthorName string
	Body       string
	// Data is what the comment holds besides its text, such as a
	// Screenshot's pins and marks; nil when none.
	Data    json.RawMessage
	Created string
	Edited  string // when the body last changed; empty when never
	// Attachments are the files attached to the comment.
	Attachments []Attachment
}

// Attachment is a file attached to a comment or kept with a draft: a blob
// of the file store, with the blob's size and MIME type, what it is to the
// comment (its role) and what the comment notes about it (meta, a JSON
// object such as {"name": "notes.txt"}). Roles are screenshot (a picture
// with marks burned in), preview (the picture taken when a pin is placed)
// and attachment (a file the owner attached).
type Attachment struct {
	Hash string          `json:"hash"`
	MIME string          `json:"mime"`
	Size int64           `json:"size"`
	Role string          `json:"role"`
	Meta json.RawMessage `json:"meta"`
}

// attachmentRoles are the roles a file attached to a comment can have
// (CheckAttachment); the first is the one a file given without a role gets.
var attachmentRoles = []string{"screenshot", "preview", "attachment"}

// NewThread is what (*Tx).NewThread starts a thread with.
type NewThread struct {
	AssetID   string
	VersionID string
	FileRole  string
	Anchor    json.RawMessage // nil or JSON null for a general comment
	AuthorID  string
	// DeviceID is the paired device the thread was started on, "" for none.
	DeviceID string
	Body     string
	// ClientID is the page's id for the thread, so a retried POST finds the
	// thread the first one made.
	ClientID string
	// Imported marks the thread and its root comment imported, as
	// ImportThread writes them.
	Imported bool
	// Data is the root comment's (Comment.Data); nil for none.
	Data json.RawMessage
	// Attachments are the blobs (AddBlob) attached to the root comment, by
	// hash, each with its role and meta (AddAttachment).
	Attachments []Attachment
}

// NewReply is what (*Tx).Reply adds to a thread.
type NewReply struct {
	ThreadID string
	AuthorID string
	// DeviceID is the paired device the reply was written on, "" for none.
	DeviceID string
	Body     string
	// ClientID is the page's id for the comment, so a retried POST finds the
	// comment the first one added.
	ClientID string
	// Data is the comment's (Comment.Data); nil for none.
	Data json.RawMessage
	// Attachments are the blobs (AddBlob) attached to it, as NewThread's.
	Attachments []Attachment
}

// ThreadQuery picks the threads Threads returns. Empty fields match all.
type ThreadQuery struct {
	AssetID   string
	VersionID string // the version the threads were written on
	Status    string // open or resolved
	// Since keeps the threads with an event after this event ID: new,
	// answered, edited, resolved or reopened since then.
	Since         int64
	AwaitingAgent bool
	Project       string // the asset's project
}

// minPrefix is the shortest id prefix FindThread and FindComment take.
const minPrefix = 4

// errNoText is Spiffa's refusal of an empty or blank text.
var errNoText error = invalid{"text required", ErrInvalid}

// CheckText refuses a comment's text that is empty or blank, as a thread's,
// a reply's and an edit's write refuses it, so a caller can refuse it
// before it reads the comment's files.
func CheckText(text string) error {
	if blank(text) {
		return errNoText
	}
	return nil
}

// NewThread starts a thread with its root comment and returns it. A thread
// with the same ClientID is returned as it is, so a retry makes no second
// thread.
func (tx *Tx) NewThread(in NewThread) (Thread, error) {
	existing, err := tx.byClientID("threads", in.ClientID)
	if err != nil {
		return Thread{}, err
	}
	if existing != "" {
		return tx.Thread(existing)
	}
	id, rootID, err := tx.startThread(in, threadStart{created: Now()})
	if err != nil {
		return Thread{}, err
	}
	_, err = tx.Emit(Event{Type: "thread.created", ActorID: in.AuthorID, AssetID: in.AssetID, VersionID: in.VersionID, ThreadID: id, CommentID: rootID})
	if err != nil {
		return Thread{}, err
	}
	return tx.Thread(id)
}

// threadStart is when a thread starts and in what state: a new thread now
// and open; an imported one at its own time, maybe unread, maybe resolved
// by no one at resolvedAt.
type threadStart struct {
	created    string
	unread     bool
	resolvedAt string
}

// startThread checks a thread and writes it with its root comment, both
// made at start.created, and the root's attachments, and returns their
// ids. It emits nothing.
func (tx *Tx) startThread(in NewThread, start threadStart) (id, rootID string, err error) {
	if err := CheckText(in.Body); err != nil {
		return "", "", err
	}
	if len(in.Anchor) > 0 && !json.Valid(in.Anchor) {
		return "", "", invalidf("the anchor is not JSON")
	}
	if err := checkData(in.Data); err != nil {
		return "", "", err
	}
	if in.FileRole != "" && !ValidRole(in.FileRole) {
		return "", "", invalidf("file role %q: Spiffa does not know it", in.FileRole)
	}
	if err := tx.checkVersionOf(in.AssetID, in.VersionID); err != nil {
		return "", "", err
	}
	status, updated := "open", start.created
	if start.resolvedAt != "" {
		status, updated = "resolved", start.resolvedAt
	}
	id, rootID = newID(), newID()
	err = tx.exec(`INSERT INTO threads (id, asset_id, version_id, file_role, anchor, status, resolved_at, imported, import_unread, client_id,
			created_by, created, updated)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, in.AssetID, in.VersionID, orNull(in.FileRole), jsonOrNull(in.Anchor), status, orNull(start.resolvedAt), in.Imported, start.unread,
		orNull(in.ClientID), in.AuthorID, start.created, updated)
	if err == nil {
		err = tx.exec("INSERT INTO comments (id, thread_id, author_id, device_id, body, data, imported, created) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
			rootID, id, in.AuthorID, orNull(in.DeviceID), in.Body, jsonOrNull(in.Data), in.Imported, start.created)
	}
	if err != nil {
		return "", "", fmt.Errorf("starting a thread: %w", err)
	}
	if err := tx.attach(rootID, in.Attachments); err != nil {
		return "", "", err
	}
	return id, rootID, nil
}

// Reply adds a comment to a thread and reopens the thread when it was
// resolved. A comment with the same ClientID is returned as it is, so a
// retry makes no second comment.
func (tx *Tx) Reply(in NewReply) (Comment, error) {
	existing, err := tx.byClientID("comments", in.ClientID)
	if err != nil {
		return Comment{}, err
	}
	if existing != "" {
		return tx.comment(existing)
	}
	if err := CheckText(in.Body); err != nil {
		return Comment{}, err
	}
	if err := checkData(in.Data); err != nil {
		return Comment{}, err
	}
	id, now := newID(), Now()
	var assetID, versionID string
	err = tx.tx.QueryRowContext(tx.ctx, reopenThread, now, in.ThreadID).Scan(&assetID, &versionID)
	if errors.Is(err, sql.ErrNoRows) {
		return Comment{}, fmt.Errorf("thread %s: %w", in.ThreadID, ErrNotFound)
	}
	if err == nil {
		err = tx.exec("INSERT INTO comments (id, thread_id, author_id, device_id, body, data, client_id, created) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
			id, in.ThreadID, in.AuthorID, orNull(in.DeviceID), in.Body, jsonOrNull(in.Data), orNull(in.ClientID), now)
	}
	if err != nil {
		return Comment{}, fmt.Errorf("replying to thread %s: %w", in.ThreadID, err)
	}
	if err := tx.attach(id, in.Attachments); err != nil {
		return Comment{}, err
	}
	_, err = tx.Emit(Event{Type: "comment.created", ActorID: in.AuthorID, AssetID: assetID, VersionID: versionID, ThreadID: in.ThreadID, CommentID: id})
	if err != nil {
		return Comment{}, err
	}
	return tx.comment(id)
}

// checkData refuses a comment's or a draft's data that is not JSON.
func checkData(data json.RawMessage) error {
	if len(data) > 0 && !json.Valid(data) {
		return invalidf("the data is not JSON")
	}
	return nil
}

// attach attaches the blobs to a comment (AddAttachment).
func (tx *Tx) attach(commentID string, list []Attachment) error {
	for _, a := range list {
		if err := tx.AddAttachment(commentID, a); err != nil {
			return err
		}
	}
	return nil
}

// AddAttachment attaches a stored blob to a comment, with its role
// (screenshot when it names none) and meta ({} when it has none), after the
// comment's other attachments: they are read in the order they were added.
// A blob attached to the comment already keeps its first role, meta and
// place. A blob that is not stored, a role Spiffa does not know and meta that
// is not a JSON object are an ErrInvalid. It is the one writer of
// attachments.
func (tx *Tx) AddAttachment(commentID string, a Attachment) error {
	return tx.addAttachment(`INSERT INTO attachments (comment_id, blob_hash, role, meta, ord)
		SELECT ?1, hash, ?2, ?3, (SELECT coalesce(max(ord) + 1, 0) FROM attachments WHERE comment_id = ?1)
		FROM blobs WHERE hash = ?4 ON CONFLICT DO NOTHING`, a, commentID)
}

// CheckAttachment refuses an attachment's role unless Spiffa knows it, and its
// meta unless it is a JSON object, and returns them as they are stored:
// the role screenshot when none is given, the meta {} when there is none.
func CheckAttachment(a Attachment) (role, meta string, err error) {
	role = cmp.Or(a.Role, attachmentRoles[0])
	if !slices.Contains(attachmentRoles, role) {
		return "", "", invalidf("attachment role %q: give screenshot, preview or attachment", a.Role)
	}
	raw := bytes.TrimSpace(a.Meta)
	if len(raw) == 0 || string(raw) == "null" {
		return role, "{}", nil
	}
	var object map[string]json.RawMessage
	if json.Unmarshal(raw, &object) != nil || object == nil {
		return "", "", invalidf("attachment meta: give a JSON object")
	}
	return role, string(raw), nil
}

// addAttachment writes an attachment's row with insert, which takes the
// args of what it is attached to (owner), then its role, its meta and the
// blob's key, numbered in that order (?1 …), and inserts nothing for a blob
// that is not stored; insert gives the row its place (ord) after the
// others of its owner.
func (tx *Tx) addAttachment(insert string, a Attachment, owner ...any) error {
	key, err := blobKey(a.Hash)
	if err != nil {
		return err
	}
	role, meta, err := CheckAttachment(a)
	if err != nil {
		return err
	}
	res, err := tx.tx.ExecContext(tx.ctx, insert, append(owner, role, meta, key)...)
	if err != nil {
		return fmt.Errorf("attaching %s: %w", a.Hash, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("attaching %s: %w", a.Hash, err)
	}
	if n > 0 {
		return nil
	}
	recorded, err := tx.blobRecorded(key)
	if err != nil {
		return fmt.Errorf("attaching %s: %w", a.Hash, err)
	}
	if !recorded {
		return invalidf("attachment %s: no such file is stored", a.Hash)
	}
	return nil
}

// blobRecorded tells whether the blob with that key is recorded. A failed
// read is an error, not a blob that is not recorded.
func (tx *Tx) blobRecorded(key []byte) (bool, error) {
	var recorded bool
	if err := tx.tx.QueryRowContext(tx.ctx, "SELECT EXISTS (SELECT 1 FROM blobs WHERE hash = ?)", key).Scan(&recorded); err != nil {
		return false, fmt.Errorf("reading whether a file is stored: %w", err)
	}
	return recorded, nil
}

// EditComment changes a comment's body, by principal by, and keeps the old
// body in comment_edits.
func (tx *Tx) EditComment(commentID, by, body string) (Comment, error) {
	if err := CheckText(body); err != nil {
		return Comment{}, err
	}
	var old, threadID, assetID, versionID string
	err := tx.tx.QueryRowContext(tx.ctx, `SELECT c.body, c.thread_id, t.asset_id, t.version_id
		FROM comments c JOIN threads t ON t.id = c.thread_id WHERE c.id = ?`, commentID).Scan(&old, &threadID, &assetID, &versionID)
	if errors.Is(err, sql.ErrNoRows) {
		return Comment{}, fmt.Errorf("comment %s: %w", commentID, ErrNotFound)
	}
	now := Now()
	if err == nil {
		err = tx.exec("INSERT INTO comment_edits (comment_id, body, edited, editor_id) VALUES (?, ?, ?, ?)", commentID, old, now, orNull(by))
	}
	if err == nil {
		err = tx.exec("UPDATE comments SET body = ?, edited = ? WHERE id = ?", body, now, commentID)
	}
	if err == nil {
		err = tx.exec("UPDATE threads SET updated = ? WHERE id = ?", now, threadID)
	}
	if err != nil {
		return Comment{}, fmt.Errorf("editing comment %s: %w", commentID, err)
	}
	_, err = tx.Emit(Event{Type: "comment.edited", ActorID: by, AssetID: assetID, VersionID: versionID, ThreadID: threadID, CommentID: commentID})
	if err != nil {
		return Comment{}, err
	}
	return tx.comment(commentID)
}

// reopenThread opens a thread and forgets its resolution; ?1 is now, ?2 the
// thread.
const reopenThread = `UPDATE threads SET status = 'open', resolved_by = NULL, resolved_at = NULL, resolved_in = NULL, updated = ?1
	WHERE id = ?2 RETURNING asset_id, version_id`

// SetResolved resolves a thread, by a principal and fixed in version number
// resolvedIn (0 names none), or reopens it.
func (tx *Tx) SetResolved(threadID, by string, resolved bool, resolvedIn int) (Thread, error) {
	query, args, typ := reopenThread, []any{Now(), threadID}, "thread.reopened"
	if resolved {
		var fixedIn any
		if resolvedIn > 0 {
			fixedIn = resolvedIn
		}
		query = `UPDATE threads SET status = 'resolved', resolved_by = ?3, resolved_at = ?1, resolved_in = ?4, updated = ?1
			WHERE id = ?2 RETURNING asset_id, version_id`
		args, typ = append(args, orNull(by), fixedIn), "thread.resolved"
	}
	var assetID, versionID string
	err := tx.tx.QueryRowContext(tx.ctx, query, args...).Scan(&assetID, &versionID)
	if errors.Is(err, sql.ErrNoRows) {
		return Thread{}, fmt.Errorf("thread %s: %w", threadID, ErrNotFound)
	}
	if err != nil {
		return Thread{}, fmt.Errorf("changing thread %s: %w", threadID, err)
	}
	if _, err := tx.Emit(Event{Type: typ, ActorID: by, AssetID: assetID, VersionID: versionID, ThreadID: threadID}); err != nil {
		return Thread{}, err
	}
	return tx.Thread(threadID)
}

// DeleteThread deletes a thread with its comments, their edits and
// attachments, by principal by.
func (tx *Tx) DeleteThread(threadID, by string) error {
	var assetID, versionID string
	err := tx.tx.QueryRowContext(tx.ctx, "DELETE FROM threads WHERE id = ? RETURNING asset_id, version_id", threadID).Scan(&assetID, &versionID)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("thread %s: %w", threadID, ErrNotFound)
	}
	if err != nil {
		return fmt.Errorf("deleting thread %s: %w", threadID, err)
	}
	_, err = tx.Emit(Event{Type: "thread.deleted", ActorID: by, AssetID: assetID, VersionID: versionID, ThreadID: threadID})
	return err
}

// OthersInThread tells whether principals other than by wrote comments in
// thread threadID, after its comment after in the write order (rowid), or
// anywhere in it when after is "", and whether the owner wrote one of them.
func (tx *Tx) OthersInThread(threadID, after, by string) (others, owner bool, err error) {
	var n, owners int
	err = tx.tx.QueryRowContext(tx.ctx, `SELECT count(*), coalesce(sum(p.kind = 'owner'), 0)
		FROM comments c JOIN principals p ON p.id = c.author_id
		WHERE c.thread_id = ?1 AND c.author_id <> ?3
			AND (?2 = '' OR c.rowid > (SELECT a.rowid FROM comments a WHERE a.id = ?2))`, threadID, after, by).Scan(&n, &owners)
	if err != nil {
		return false, false, fmt.Errorf("reading thread %s's comments: %w", threadID, err)
	}
	return n > 0, owners > 0, nil
}

// DeleteComment deletes a reply, or the whole thread when the comment is its
// root, the first written, by principal by.
func (tx *Tx) DeleteComment(commentID, by string) error {
	var threadID, assetID, versionID string
	var root bool
	err := tx.tx.QueryRowContext(tx.ctx, `SELECT c.thread_id, t.asset_id, t.version_id,
			c.id = (SELECT r.id FROM comments r WHERE r.thread_id = c.thread_id ORDER BY r.rowid LIMIT 1)
		FROM comments c JOIN threads t ON t.id = c.thread_id WHERE c.id = ?`, commentID).Scan(&threadID, &assetID, &versionID, &root)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("comment %s: %w", commentID, ErrNotFound)
	}
	if err != nil {
		return fmt.Errorf("deleting comment %s: %w", commentID, err)
	}
	if root {
		return tx.DeleteThread(threadID, by)
	}
	err = tx.exec("DELETE FROM comments WHERE id = ?", commentID)
	if err == nil {
		err = tx.exec("UPDATE threads SET updated = ? WHERE id = ?", Now(), threadID)
	}
	if err != nil {
		return fmt.Errorf("deleting comment %s: %w", commentID, err)
	}
	_, err = tx.Emit(Event{Type: "comment.deleted", ActorID: by, AssetID: assetID, VersionID: versionID, ThreadID: threadID, CommentID: commentID})
	return err
}

// Threads returns the threads q picks, oldest first, each with its comments.
func (s *Store) Threads(ctx context.Context, q ThreadQuery) ([]Thread, error) {
	return readThreads(ctx, s.read, `(?1 = '' OR t.asset_id = ?1)
		AND (?2 = '' OR t.version_id = ?2)
		AND (?3 = '' OR t.status = ?3)
		AND (?4 = 0 OR EXISTS (SELECT 1 FROM events e WHERE e.asset_id = t.asset_id AND e.thread_id = t.id AND e.id > ?4))
		AND (?5 = 0 OR t.id IN (SELECT thread_id FROM threads_awaiting_agent))
		AND (?6 = '' OR a.project = ?6)`,
		q.AssetID, q.VersionID, q.Status, q.Since, q.AwaitingAgent, q.Project)
}

// FindThread returns the thread whose id starts with prefix, Spiffa's rule:
// at least 4 characters, and only one thread may match.
func (s *Store) FindThread(ctx context.Context, prefix string) (Thread, error) {
	if err := checkPrefix(prefix); err != nil {
		return Thread{}, err
	}
	threads, err := readThreads(ctx, s.read, "substr(t.id, 1, length(?1)) = ?1", prefix)
	if err != nil {
		return Thread{}, err
	}
	switch len(threads) {
	case 0:
		return Thread{}, notFound("no thread " + prefix)
	case 1:
		return threads[0], nil
	}
	return Thread{}, ambiguous(prefix)
}

// FindComment returns the comment whose id starts with prefix, by the rule
// FindThread follows.
func (s *Store) FindComment(ctx context.Context, prefix string) (Comment, error) {
	if err := checkPrefix(prefix); err != nil {
		return Comment{}, err
	}
	comments, err := readComments(ctx, s.read, "substr(c.id, 1, length(?1)) = ?1", prefix)
	if err != nil {
		return Comment{}, err
	}
	switch len(comments) {
	case 0:
		return Comment{}, notFound("no comment " + prefix)
	case 1:
		return comments[0], nil
	}
	return Comment{}, ambiguous(prefix)
}

func checkPrefix(prefix string) error {
	if len(prefix) < minPrefix {
		return invalidf("id %q is too short: give at least %d characters", prefix, minPrefix)
	}
	return nil
}

// ambiguous is Spiffa's error for a prefix that more than one id starts with.
func ambiguous(prefix string) error {
	return invalid{"ambiguous id: " + prefix, ErrAmbiguous}
}

// notFound is ErrNotFound with a message of its own.
type notFound string

func (e notFound) Error() string { return string(e) }
func (notFound) Unwrap() error   { return ErrNotFound }

func blank(text string) bool {
	return strings.TrimSpace(text) == ""
}

// byClientID returns the id of the row in table that has clientID, or ""
// when there is none.
func (tx *Tx) byClientID(table, clientID string) (string, error) {
	if clientID == "" {
		return "", nil
	}
	var id string
	err := tx.tx.QueryRowContext(tx.ctx, "SELECT id FROM "+table+" WHERE client_id = ?", clientID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("reading %s: %w", table, err)
	}
	return id, nil
}

// MadeThread tells whether principal authorID started the thread with
// clientID, the one a retried NewThread with it finds; false for clientID
// "".
func (tx *Tx) MadeThread(authorID, clientID string) (bool, error) {
	if clientID == "" {
		return false, nil
	}
	var made bool
	err := tx.tx.QueryRowContext(tx.ctx, "SELECT EXISTS (SELECT 1 FROM threads WHERE client_id = ? AND created_by = ?)", clientID, authorID).Scan(&made)
	if err != nil {
		return false, fmt.Errorf("reading threads: %w", err)
	}
	return made, nil
}

// Thread reads the thread with that ID inside the transaction.
func (tx *Tx) Thread(id string) (Thread, error) {
	threads, err := readThreads(tx.ctx, tx.tx, "t.id = ?1", id)
	if err != nil {
		return Thread{}, err
	}
	if len(threads) == 0 {
		return Thread{}, fmt.Errorf("thread %s: %w", id, ErrNotFound)
	}
	return threads[0], nil
}

// comment reads a comment inside the transaction.
func (tx *Tx) comment(id string) (Comment, error) {
	comments, err := readComments(tx.ctx, tx.tx, "c.id = ?1", id)
	if err != nil {
		return Comment{}, err
	}
	if len(comments) == 0 {
		return Comment{}, fmt.Errorf("comment %s: %w", id, ErrNotFound)
	}
	return comments[0], nil
}

// querier is the reader pool or a write transaction.
type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

const threadColumns = `t.id, t.asset_id, t.version_id, a.slug,
	coalesce((SELECT ph.handle FROM projects ph WHERE ph.id = a.project), ''), tv.number, coalesce(t.file_role, ''), coalesce(t.anchor, ''), t.status,
	coalesce(t.resolved_by, ''), coalesce(t.resolved_at, ''), coalesce(t.resolved_in, 0), t.created_by, t.created, t.updated,
	t.imported, t.import_unread, t.id IN (SELECT thread_id FROM threads_awaiting_agent)`

// commentColumns read c (comments) and p (its author), and allow both to be
// missing, as a thread's LEFT JOIN of its comments has them. The comment's
// attachments come as a JSON array.
var commentColumns = `coalesce(c.id, ''), coalesce(c.thread_id, ''), coalesce(c.author_id, ''), coalesce(p.kind, ''),
	coalesce(p.display_name, ''), coalesce(c.body, ''), coalesce(c.data, ''), coalesce(c.created, ''), coalesce(c.edited, ''),
	` + attachmentsOf("attachments", "at.comment_id = c.id")

// attachmentsOf is a subquery of the rows of an attachments table that
// meet where, a condition on at (the table), as a JSON array of Attachment
// (readAttachments), in their order (ord).
func attachmentsOf(table, where string) string {
	return `(SELECT json_group_array(json_object('hash', lower(hex(at.blob_hash)), 'mime', b.mime, 'size', b.size, 'role', at.role,
		'meta', json(at.meta)) ORDER BY at.ord) FROM ` + table + ` at JOIN blobs b ON b.hash = at.blob_hash WHERE ` + where + `)`
}

// readAttachments reads attachmentsOf's JSON array.
func readAttachments(array string) ([]Attachment, error) {
	var list []Attachment
	if err := json.Unmarshal([]byte(array), &list); err != nil {
		return nil, err
	}
	return list, nil
}

// commentFields are commentColumns' scan destinations; data takes c.data,
// attachments the JSON array of the attachments (scanComment).
func commentFields(c *Comment, data, attachments *string) []any {
	return []any{&c.ID, &c.ThreadID, &c.AuthorID, &c.AuthorKind, &c.AuthorName, &c.Body, data, &c.Created, &c.Edited, attachments}
}

// scanned fills in what commentFields scanned as text: the comment's data
// and attachments.
func (c *Comment) scanned(data, attachments string) error {
	c.Data = rawJSON(data)
	var err error
	if c.Attachments, err = readAttachments(attachments); err != nil {
		return fmt.Errorf("reading the attachments of comment %s: %w", c.ID, err)
	}
	return nil
}

// readThreads reads the threads that meet where, a condition on t (threads)
// and a (their asset), oldest first, each with its comments in the order
// they were written (rowid), so the first is the root.
func readThreads(ctx context.Context, db querier, where string, args ...any) ([]Thread, error) {
	rows, err := db.QueryContext(ctx, withReviewState+`SELECT `+threadColumns+`, `+commentColumns+`
		FROM threads t
		JOIN assets a ON a.id = t.asset_id
		JOIN versions tv ON tv.id = t.version_id
		LEFT JOIN comments c ON c.thread_id = t.id
		LEFT JOIN principals p ON p.id = c.author_id
		WHERE `+where+`
		ORDER BY t.created, t.rowid, c.rowid`, args...)
	if err != nil {
		return nil, fmt.Errorf("reading threads: %w", err)
	}
	defer rows.Close()
	var out []Thread
	for rows.Next() {
		var th Thread
		var c Comment
		var anchor, data, attachments string
		dest := append([]any{&th.ID, &th.AssetID, &th.VersionID, &th.AssetSlug, &th.AssetHandle, &th.Version, &th.FileRole, &anchor, &th.Status,
			&th.ResolvedBy, &th.ResolvedAt, &th.ResolvedIn, &th.CreatedBy, &th.Created, &th.Updated,
			&th.Imported, &th.ImportUnread, &th.AwaitingAgent}, commentFields(&c, &data, &attachments)...)
		if err := rows.Scan(dest...); err != nil {
			return nil, fmt.Errorf("reading threads: %w", err)
		}
		if len(out) == 0 || out[len(out)-1].ID != th.ID {
			th.Anchor = rawJSON(anchor)
			out = append(out, th)
		}
		if c.ID != "" {
			if err := c.scanned(data, attachments); err != nil {
				return nil, err
			}
			last := &out[len(out)-1]
			last.Comments = append(last.Comments, c)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading threads: %w", err)
	}
	return out, nil
}

// readComments reads the comments that meet where, a condition on c
// (comments), in the order they were written.
func readComments(ctx context.Context, db querier, where string, args ...any) ([]Comment, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+commentColumns+`
		FROM comments c JOIN principals p ON p.id = c.author_id
		WHERE `+where+`
		ORDER BY c.rowid`, args...)
	if err != nil {
		return nil, fmt.Errorf("reading comments: %w", err)
	}
	defer rows.Close()
	var out []Comment
	for rows.Next() {
		var c Comment
		var data, attachments string
		if err := rows.Scan(commentFields(&c, &data, &attachments)...); err != nil {
			return nil, fmt.Errorf("reading comments: %w", err)
		}
		if err := c.scanned(data, attachments); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading comments: %w", err)
	}
	return out, nil
}
