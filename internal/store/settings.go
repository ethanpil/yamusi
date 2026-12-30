package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

// Setting is a named value of type T, stored as JSON. Each package declares its own:
//
//	var scan = store.Setting[ScanSettings]{Key: "library.scan", Default: ScanSettings{Every: "daily"}}
//
// Fields that are missing from the saved JSON, such as ones added by an update, keep their
// default. For that to be predictable, Default must not hold pointers, maps, or non-empty slices.
type Setting[T any] struct {
	Key     string
	Default T
}

// Get returns the saved value, or the default if there is none.
func (k Setting[T]) Get(ctx context.Context, s *Store) (T, error) {
	return k.load(ctx, s.read)
}

// Set saves a value.
func (k Setting[T]) Set(ctx context.Context, s *Store, value T) error {
	return s.write(ctx, func(tx *sql.Tx) error { return k.save(ctx, tx, value) })
}

// Update changes the value with fn and returns the result. Nothing else can change it in between.
// If fn returns an error, nothing is saved.
func (k Setting[T]) Update(ctx context.Context, s *Store, fn func(value *T) error) (T, error) {
	var value T
	err := s.write(ctx, func(tx *sql.Tx) (err error) {
		value, err = k.update(ctx, tx, fn)
		return err
	})
	return value, err
}

// UpdateAndSignOut is Update, and also signs every browser out. Either both happen or neither, so
// a changed password can't leave old logins behind.
func (k Setting[T]) UpdateAndSignOut(ctx context.Context, s *Store, fn func(value *T) error) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		if _, err := k.update(ctx, tx, fn); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM login_sessions"); err != nil {
			return fmt.Errorf("sign everyone out: %w", err)
		}
		return nil
	})
}

func (k Setting[T]) update(ctx context.Context, tx *sql.Tx, fn func(value *T) error) (T, error) {
	value, err := k.load(ctx, tx)
	if err != nil {
		return value, err
	}
	if err := fn(&value); err != nil {
		return value, err
	}
	return value, k.save(ctx, tx, value)
}

func (k Setting[T]) load(ctx context.Context, q querier) (T, error) {
	value := k.Default
	var text string
	err := q.QueryRowContext(ctx, "SELECT value FROM settings WHERE key = ?", k.Key).Scan(&text)
	if errors.Is(err, sql.ErrNoRows) {
		return value, nil
	}
	if err != nil {
		return value, fmt.Errorf("read setting %s: %w", k.Key, err)
	}
	if err := json.Unmarshal([]byte(text), &value); err != nil {
		return k.Default, fmt.Errorf("read setting %s: %w", k.Key, err)
	}
	return value, nil
}

func (k Setting[T]) save(ctx context.Context, tx *sql.Tx, value T) error {
	text, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("save setting %s: %w", k.Key, err)
	}
	_, err = tx.ExecContext(ctx,
		"INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value",
		k.Key, string(text))
	if err != nil {
		return fmt.Errorf("save setting %s: %w", k.Key, err)
	}
	return nil
}
