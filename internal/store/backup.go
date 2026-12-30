package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// BackupTo writes a consistent, compact copy of the database to path while everything keeps
// working. It replaces an existing file only once the copy is complete.
func (s *Store) BackupTo(ctx context.Context, path string) (err error) {
	path, err = filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("back up the database: %w", err)
	}
	if path == s.path {
		return fmt.Errorf("%w: a backup can't replace the database itself", ErrInvalid)
	}
	// CreateTemp makes a file only its owner can read, and SQLite accepts an empty target.
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return fmt.Errorf("back up the database: %w", err)
	}
	defer func() {
		if err != nil {
			err = fmt.Errorf("back up the database: %w", errors.Join(err, os.Remove(tmp.Name())))
		}
	}()
	err = s.vacuumInto(ctx, tmp.Name())
	if err == nil {
		err = tmp.Sync()
	}
	if err = errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// vacuumInto copies the database to an empty file. It uses a connection of its own: the read pool
// isn't allowed to write even to another file, and the writer would hold up every change.
func (s *Store) vacuumInto(ctx context.Context, path string) error {
	db, err := sql.Open("sqlite", dsn(s.path, "_txlock=deferred"))
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, "VACUUM INTO ?", path)
	return errors.Join(err, db.Close())
}
