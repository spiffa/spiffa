package store

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"

	"github.com/pressly/goose/v3"
)

//go:embed migrations/*.sql
var embedded embed.FS

// migrations are the goose migration files at the root of an fs.FS, as
// goose.NewProvider reads them. fs.Sub fails only on an invalid path.
var migrations, _ = fs.Sub(embedded, "migrations")

// migrate applies the migrations in fsys that db does not have yet. A
// database that already has tables is snapshotted first (Snapshot, with no
// label), so a bad migration can be undone; migrating, when given, is asked
// before that, and its error leaves the database as it is.
func migrate(ctx context.Context, db *sql.DB, fsys fs.FS, snapshot func(ctx context.Context, label string) (string, error), migrating func() error) error {
	p, err := goose.NewProvider(goose.DialectSQLite3, db, fsys, goose.WithDisableGlobalRegistry(true))
	if err != nil {
		return fmt.Errorf("reading the migrations: %w", err)
	}
	var tables int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema").Scan(&tables); err != nil {
		return fmt.Errorf("reading the schema: %w", err)
	}
	if tables > 0 {
		pending, err := p.HasPending(ctx)
		if err != nil {
			return fmt.Errorf("checking the migrations: %w", err)
		}
		if !pending {
			return nil
		}
		if migrating != nil {
			if err := migrating(); err != nil {
				return err
			}
		}
		if _, err := snapshot(ctx, ""); err != nil {
			return err
		}
	}
	if _, err := p.Up(ctx); err != nil {
		return fmt.Errorf("migrating the database: %w", err)
	}
	return nil
}
