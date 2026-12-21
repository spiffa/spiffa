package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// MadeAs is the done derivative of recipe whose output is the blob
// output, the one finished last when several made it; none is an
// ErrNotFound. It tells a route that serves a recipe's outputs alone, such
// as a picture's zoom tiles, that a blob is one.
func (s *Store) MadeAs(ctx context.Context, recipe, output string) (Derivative, error) {
	key, err := blobKey(output)
	if err != nil {
		return Derivative{}, err
	}
	d, err := scanDerivative(s.read.QueryRowContext(ctx, "SELECT "+derivativeColumns+
		" FROM derivatives WHERE output_hash = ? AND recipe = ? AND state = 'done' ORDER BY finished DESC LIMIT 1", key, recipe))
	if errors.Is(err, sql.ErrNoRows) {
		return Derivative{}, fmt.Errorf("no %s made as %s: %w", recipe, output, ErrNotFound)
	}
	if err != nil {
		return Derivative{}, fmt.Errorf("reading the %s made as %s: %w", recipe, output, err)
	}
	return d, nil
}
