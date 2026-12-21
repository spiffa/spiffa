// Package store keeps Spiffa's data in SQLite: who is who, assets and their
// versions, threads, verdicts, picks, links, drafts and the event log. Every
// write goes through Write, one at a time on a single writer connection;
// reads use a pool.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"time"
	"uuid"

	_ "modernc.org/sqlite" // the pure-Go driver "sqlite"
)

// The connection settings. The writer is the only connection that writes,
// and BEGIN IMMEDIATE takes the write lock at the start of each transaction,
// so a transaction that reads before it writes is never refused as busy.
// Readers run alongside it under WAL. busy_timeout covers other processes,
// such as a backup tool, that hold the lock for a moment.
const (
	writerParams = "?_txlock=immediate&_pragma=journal_mode(WAL)&_pragma=synchronous(FULL)" +
		"&_pragma=busy_timeout(10000)&_pragma=foreign_keys(1)"
	readerParams = "?_pragma=busy_timeout(10000)&_pragma=foreign_keys(1)&_pragma=query_only(1)"
	maxReaders   = 8
)

// The errors a caller can tell apart with errors.Is. The API answers
// ErrNotFound with 404, ErrInvalid with 400 and ErrConflict with 409.
var (
	// ErrNotFound is the error for a row that does not exist.
	ErrNotFound = errors.New("not found")
	// ErrInvalid is the error for a write or lookup the store refuses as it
	// is given: an empty text, a value Spiffa does not know, JSON that is not
	// JSON, a version of another asset.
	ErrInvalid = errors.New("invalid")
	// ErrAmbiguous is the error for an id prefix that more than one row
	// starts with. It is an ErrInvalid too.
	ErrAmbiguous = fmt.Errorf("ambiguous id, %w", ErrInvalid)
	// ErrConflict is the error for a write that clashes with what is stored,
	// such as a new asset with a slug that is taken.
	ErrConflict = errors.New("conflict")
)

// invalid is an ErrInvalid, or a kind of it such as ErrAmbiguous, with a
// message of its own.
type invalid struct {
	msg  string
	kind error
}

func (e invalid) Error() string { return e.msg }
func (e invalid) Unwrap() error { return e.kind }

// conflict is an ErrConflict with a message of its own.
type conflict string

func (e conflict) Error() string { return string(e) }
func (conflict) Unwrap() error   { return ErrConflict }

// invalidf is an ErrInvalid with a formatted message.
func invalidf(format string, args ...any) error {
	return invalid{fmt.Sprintf(format, args...), ErrInvalid}
}

// Store is the database in SPIFFA_HOME/spiffa.db.
type Store struct {
	home  string
	write *sql.DB
	read  *sql.DB
	// writing holds one token while a Write runs, so writes and their
	// OnCommit calls happen in commit order.
	writing chan struct{}

	// OnCommit, when set, is called after each Write that emitted events,
	// with their ids in order. It runs before the next Write starts, so it
	// must return quickly. Set it before the first Write.
	OnCommit func(ids []int64)
}

// Tx is a write transaction. Its methods are the only way to change data.
type Tx struct {
	ctx    context.Context
	tx     *sql.Tx
	events []int64
	// quiet makes Emit record nothing (Quiet).
	quiet bool
}

// Quiet turns the transaction's events off, or on again. While they are
// off, Emit records nothing and marks no asset active, so the rows written
// meanwhile, such as an import's, wake no one; a caller marks their asset
// active itself (MarkActive).
func (tx *Tx) Quiet(on bool) {
	tx.quiet = on
}

// Open creates home when it is missing, opens spiffa.db in it and migrates it.
// A database that already has tables is snapshotted into home/snapshots
// before any migration runs.
func Open(home string) (*Store, error) {
	return open(home, migrations)
}

// OpenAs is Open for the server of a Spiffa of version, which the database
// notes as one that had it: it refuses one that a newer Spiffa changed
// (Newer). It calls migrating before it migrates a database that has tables,
// which takes a big one minutes and is not cut short once it began: an error
// of migrating's ends it there, and nothing is changed.
func OpenAs(version, home string, migrating func() error) (*Store, error) {
	return openAs(version, home, migrations, migrating)
}

func open(home string, fsys fs.FS) (*Store, error) {
	return openAs("", home, fsys, nil)
}

func openAs(version, home string, fsys fs.FS, migrating func() error) (*Store, error) {
	ctx := context.Background()
	if err := os.MkdirAll(home, 0o700); err != nil {
		return nil, fmt.Errorf("creating %s: %w", home, err)
	}
	path := filepath.Join(home, "spiffa.db")
	// A file: URI keeps a '?' or '#' in the path from being read as the
	// start of the parameters.
	dsn := "file:" + (&url.URL{Path: path}).EscapedPath()

	s := &Store{home: home, writing: make(chan struct{}, 1)}
	var err error
	if s.write, err = sql.Open("sqlite", dsn+writerParams); err != nil {
		return nil, fmt.Errorf("opening %s: %w", path, err)
	}
	s.write.SetMaxOpenConns(1)
	err = known(ctx, s.write, fsys, home, version)
	if err == nil {
		err = migrate(ctx, s.write, fsys, s.Snapshot, migrating)
	}
	if err == nil {
		err = noteVersion(ctx, s.write, version)
	}
	if err != nil {
		s.write.Close()
		return nil, fmt.Errorf("opening %s: %w", path, err)
	}
	if s.read, err = sql.Open("sqlite", dsn+readerParams); err != nil {
		s.write.Close()
		return nil, fmt.Errorf("opening %s: %w", path, err)
	}
	s.read.SetMaxOpenConns(maxReaders)
	return s, nil
}

// Check tells why a Spiffa of version cannot use the database in home,
// without a write: it is not this user's to read and write, is no database, or
// is a newer Spiffa's (Newer). A home without one has nothing to check.
func Check(ctx context.Context, home, version string) error {
	path := filepath.Join(home, "spiffa.db")
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("the database cannot be opened: %w", err)
	}
	if err := f.Close(); err != nil {
		return err
	}
	db, err := sql.Open("sqlite", "file:"+(&url.URL{Path: path}).EscapedPath()+"?mode=ro&_pragma=busy_timeout(10000)&_pragma=query_only(1)")
	if err != nil {
		return fmt.Errorf("the database %s cannot be opened: %w", path, err)
	}
	defer db.Close()
	var tables int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema").Scan(&tables); err != nil {
		return fmt.Errorf("the database %s cannot be read: %w", path, err)
	}
	return known(ctx, db, migrations, home, version)
}

// Unused tells whether the database in home holds nothing that anybody put
// there: no asset, project or thread, and no paired device. It changes nothing
// in home: where no write-ahead log is, nobody has the database open, and it is
// read as a file that does not change, as SQLite would make a log otherwise.
func Unused(ctx context.Context, home string) (bool, error) {
	path := filepath.Join(home, "spiffa.db")
	how := readerParams + "&mode=ro"
	if _, err := os.Lstat(path + "-wal"); errors.Is(err, fs.ErrNotExist) {
		how = "?immutable=1&mode=ro"
	}
	db, err := sql.Open("sqlite", "file:"+(&url.URL{Path: path}).EscapedPath()+how)
	if err != nil {
		return false, fmt.Errorf("opening %s: %w", path, err)
	}
	defer db.Close()
	var unused bool
	err = db.QueryRowContext(ctx, `SELECT NOT EXISTS (SELECT 1 FROM assets) AND NOT EXISTS (SELECT 1 FROM projects)
		AND NOT EXISTS (SELECT 1 FROM threads) AND NOT EXISTS (SELECT 1 FROM devices)`).Scan(&unused)
	if err != nil {
		return false, fmt.Errorf("looking into %s: %w", path, err)
	}
	return unused, nil
}

// Close closes the database.
func (s *Store) Close() error {
	return errors.Join(s.read.Close(), s.write.Close())
}

// Read is the reader pool. Its connections refuse writes.
func (s *Store) Read() *sql.DB {
	return s.read
}

// Write runs fn in a transaction on the writer connection, one Write at a
// time, and commits it when fn returns nil. Any error rolls back everything
// fn did, the events it emitted included. After a commit that emitted
// events, Write passes their ids to OnCommit.
func (s *Store) Write(ctx context.Context, fn func(tx *Tx) error) error {
	select {
	case s.writing <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-s.writing }()

	sqlTx, err := s.write.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("starting a write: %w", err)
	}
	// Rolls back when fn fails or panics; after a commit it does nothing.
	defer sqlTx.Rollback()
	tx := &Tx{ctx: ctx, tx: sqlTx}
	if err := fn(tx); err != nil {
		return err
	}
	if err := sqlTx.Commit(); err != nil {
		return fmt.Errorf("committing a write: %w", err)
	}
	if s.OnCommit != nil && len(tx.events) > 0 {
		s.OnCommit(tx.events)
	}
	return nil
}

// snapshotLabel is what a snapshot's label may be: it is part of a file
// name.
var snapshotLabel = regexp.MustCompile(`^[a-z0-9-]*$`)

// Snapshot copies the database into home/snapshots/spiffa-<UTC time>.db, or
// spiffa-<UTC time>-<label>.db when label is not empty, and returns the
// copy's path. A label is lowercase letters, digits and '-'. The copy waits
// for a write that runs, as it runs on the writer connection.
func (s *Store) Snapshot(ctx context.Context, label string) (string, error) {
	if !snapshotLabel.MatchString(label) {
		return "", invalidf("snapshot label %q: use lowercase letters, digits and '-'", label)
	}
	dir := filepath.Join(s.home, "snapshots")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("creating %s: %w", dir, err)
	}
	name := "spiffa-" + time.Now().UTC().Format("2006-01-02T15-04-05.000Z")
	if label != "" {
		name += "-" + label
	}
	path := filepath.Join(dir, name+".db")
	// VACUUM INTO refuses a file that exists and is not empty.
	if _, err := s.write.ExecContext(ctx, "VACUUM INTO ?", path); err != nil {
		return "", fmt.Errorf("snapshotting the database into %s: %w", path, err)
	}
	return path, nil
}

// TimeFormat is how the store writes a time: UTC with milliseconds, which
// sorts as text.
const TimeFormat = "2006-01-02T15:04:05.000Z"

// Now is the time as the store writes it.
func Now() string {
	return timeText(time.Now())
}

func timeText(t time.Time) string {
	return t.UTC().Format(TimeFormat)
}

// newID is a random version 4 UUID.
func newID() string {
	return uuid.NewV4().String()
}

// orNull stores an empty string as NULL, for optional columns and references.
func orNull(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// jsonOr is the JSON text to store, "{}" when there is none.
func jsonOr(m []byte) string {
	if len(m) == 0 {
		return "{}"
	}
	return string(m)
}

// jsonOrNull is optional JSON to store: none and JSON null are both NULL.
func jsonOrNull(m []byte) any {
	if len(m) == 0 || string(m) == "null" {
		return nil
	}
	return string(m)
}

// rawJSON is optional JSON as read back, with NULL read as "": nil when none.
func rawJSON(s string) json.RawMessage {
	if s == "" {
		return nil
	}
	return json.RawMessage(s)
}

// exec runs a statement inside the transaction.
func (tx *Tx) exec(query string, args ...any) error {
	_, err := tx.tx.ExecContext(tx.ctx, query, args...)
	return err
}
