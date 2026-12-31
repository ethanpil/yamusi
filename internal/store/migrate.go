package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strconv"
	"strings"

	"modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

// Migrations can use these functions to fill columns and indexes that Go fills otherwise.
func init() {
	for name, fn := range map[string]func(string) string{"sort_key": sortKey, "search_text": searchText} {
		sqlite.MustRegisterDeterministicScalarFunction(name, 1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
			text, ok := args[0].(string)
			if !ok {
				return nil, fmt.Errorf("%s needs a text", name)
			}
			return fn(text), nil
		})
	}
}

// ErrNewerSchema means the database was written by a newer yamusi. Using it could lose data.
var ErrNewerSchema = errors.New("the database was created by a newer version of yamusi: update yamusi, or restore a backup")

// migration is one numbered step of the schema.
type migration struct {
	version int
	name    string
	sql     string
}

// migrate applies the steps the database doesn't have yet. SQLite's user_version holds the number
// of the last one. Each step and its number are committed together, so a crash can't leave a step
// half done.
func migrate(ctx context.Context, db *sql.DB, files fs.FS) error {
	steps, err := loadMigrations(files)
	if err != nil {
		return err
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()

	current, err := schemaVersion(ctx, conn)
	if err != nil {
		return err
	}
	if current > len(steps) {
		return fmt.Errorf("%w (it has schema %d, this version knows %d)", ErrNewerSchema, current, len(steps))
	}
	if current == len(steps) {
		return nil
	}
	// Rebuilding a table means dropping it, which would delete rows that refer to it. The setting
	// can't change inside a transaction. If a step fails, the caller closes the connection.
	if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys = OFF"); err != nil {
		return err
	}
	for _, m := range steps[current:] {
		if err := m.apply(ctx, conn); err != nil {
			return fmt.Errorf("apply migration %s: %w", m.name, err)
		}
	}
	_, err = conn.ExecContext(ctx, "PRAGMA foreign_keys = ON")
	return err
}

func (m migration) apply(ctx context.Context, conn *sql.Conn) error {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, m.sql); err != nil {
		return err
	}
	if err := checkForeignKeys(ctx, tx); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "PRAGMA user_version = "+strconv.Itoa(m.version)); err != nil {
		return err
	}
	return tx.Commit()
}

// checkForeignKeys finds rows that refer to missing ones, since SQLite doesn't check while a
// migration runs.
func checkForeignKeys(ctx context.Context, tx *sql.Tx) error {
	var table string
	err := tx.QueryRowContext(ctx, `SELECT "table" FROM pragma_foreign_key_check LIMIT 1`).Scan(&table)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("table %s refers to rows that don't exist", table)
}

func schemaVersion(ctx context.Context, conn *sql.Conn) (int, error) {
	var v int
	err := conn.QueryRowContext(ctx, "PRAGMA user_version").Scan(&v)
	return v, err
}

// loadMigrations reads files named like 0001_init.sql. The numbers must run from 1 without gaps
// or repeats, which catches two features that claimed the same number.
func loadMigrations(files fs.FS) ([]migration, error) {
	names, err := fs.Glob(files, "migrations/*.sql") // Sorted by name.
	if err != nil {
		return nil, err
	}
	var steps []migration
	for i, name := range names {
		base := path.Base(name)
		number, _, _ := strings.Cut(base, "_")
		version, err := strconv.Atoi(number)
		if err != nil || version != i+1 {
			return nil, fmt.Errorf("migration %s should have number %04d", base, i+1)
		}
		text, err := fs.ReadFile(files, name)
		if err != nil {
			return nil, err
		}
		steps = append(steps, migration{version: version, name: base, sql: string(text)})
	}
	return steps, nil
}
