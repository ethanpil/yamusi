package store

import (
	"context"
	"database/sql"
)

// Tx is a transaction in which several features replace their data together. Methods that take one belong to this
// package, like all SQL.
type Tx struct{ tx *sql.Tx }

// Replace runs fn in a transaction. If fn returns an error, nothing has changed. As with write, fn must not call methods
// that write by themselves, and must not do slow work.
func (s *Store) Replace(ctx context.Context, fn func(tx *Tx) error) error {
	return s.write(ctx, func(tx *sql.Tx) error { return fn(&Tx{tx}) })
}
