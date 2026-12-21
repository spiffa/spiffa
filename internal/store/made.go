package store

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"path/filepath"
	"strconv"

	"github.com/pressly/goose/v3"
)

// Newer is the error for a database that a newer Spiffa changed in a way that
// this one does not know: it is left as it is. To write into it as it was
// would break what the newer one made of it.
type Newer struct {
	Home string
	// Made is the newest version that had the database, "" where that is not
	// known, and This the one that opens it.
	Made, This string
}

// Error says what to do: use the newer one again. To go back is to lose what
// was done since, and Spiffa keeps what it needs for that (migrate).
func (e Newer) Error() string {
	made, before := "A newer Spiffa", "the newer one"
	if e.Made != "" {
		made, before = "Spiffa "+e.Made, e.Made
	}
	return fmt.Sprintf("%s used the reviews in %s, and this older one, %s, cannot open them. Install %s again. "+
		"Only to go back to %s: Spiffa keeps a copy of the database from before each migration in %s; "+
		"stop Spiffa and copy the one from before %s first ran over spiffa.db, and what was done since is lost",
		made, e.Home, e.This, e.Again(), e.This, filepath.Join(e.Home, "snapshots"), before)
}

// Again is what to install again, in words.
func (e Newer) Again() string {
	if e.Made == "" {
		return "the newer Spiffa"
	}
	return "Spiffa " + e.Made + " or a later one"
}

// known is an error (Newer) when the database has migrations that are not in
// fsys. Only a newer Spiffa adds one.
func known(ctx context.Context, db *sql.DB, fsys fs.FS, home, version string) error {
	var last sql.NullInt64
	var there bool
	err := db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM sqlite_schema WHERE name = 'goose_db_version')").Scan(&there)
	if err == nil && there {
		err = db.QueryRowContext(ctx, "SELECT max(version_id) FROM goose_db_version").Scan(&last)
	}
	if err != nil {
		return fmt.Errorf("checking the migrations: %w", err)
	}
	files, err := fs.Glob(fsys, "*.sql")
	if err != nil {
		return err
	}
	for _, name := range files {
		if n, err := goose.NumericComponent(name); err == nil && n >= last.Int64 {
			return nil
		}
	}
	var code int
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&code); err != nil {
		return fmt.Errorf("checking the migrations: %w", err)
	}
	return Newer{Home: home, Made: coded(code), This: version}
}

// noteVersion has the database say that version had it, unless a newer one
// did: SQLite's user_version holds it as a number, 2.10.3 as 2010003, which
// any later Spiffa reads before it looks at anything else. A build that has no
// such version leaves it.
func noteVersion(ctx context.Context, db *sql.DB, version string) error {
	code := codeOf(version)
	var now int
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&now); err != nil {
		return fmt.Errorf("reading which version had the database: %w", err)
	}
	if code <= now {
		return nil
	}
	if _, err := db.ExecContext(ctx, "PRAGMA user_version = "+strconv.Itoa(code)); err != nil {
		return fmt.Errorf("noting which version has the database: %w", err)
	}
	return nil
}

// codeOf is version as noteVersion writes it, 0 for one that is none.
func codeOf(version string) int {
	var major, minor, patch int
	if n, _ := fmt.Sscanf(version, "%d.%d.%d", &major, &minor, &patch); n != 3 || min(major, minor, patch) < 0 || max(minor, patch) > 999 || major > 2000 {
		return 0
	}
	return major*1_000_000 + minor*1_000 + patch
}

// coded is the version that codeOf wrote, "" for 0.
func coded(code int) string {
	if code <= 0 {
		return ""
	}
	return fmt.Sprintf("%d.%d.%d", code/1_000_000, code/1_000%1_000, code%1_000)
}
