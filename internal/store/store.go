// Package store keeps yamusi's data in SQLite. Every SQL statement of the program lives here, in
// one file per feature.
//
// To add a feature, add a migration with the next number to the migrations directory, and a Go
// file whose methods use s.read for single queries, s.readTx for several that must agree with
// each other, and s.write for changes.
package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	_ "modernc.org/sqlite" // Registers the "sqlite" driver. It is pure Go, so no CGO is needed.
)

// FileName is the database's name inside the data directory.
const FileName = "yamusi.db"

// maxReaders bounds the read pool. A household never needs more, and each connection has a page
// cache of its own.
const maxReaders = 8

// Errors callers can test for.
var (
	ErrNotFound = errors.New("not found")
	// ErrInvalid marks input that can't be stored. The message says why, in words fit for people.
	ErrInvalid = errors.New("invalid")
)

// Store is the open database. It is safe for concurrent use.
type Store struct {
	path string
	now  func() time.Time
	log  *slog.Logger
	// writer has exactly one connection. SQLite allows one writer at a time, and waiting in Go is
	// fair and respects contexts, unlike waiting for SQLite's lock.
	writer *sql.DB
	// read is a pool of connections that can't change anything.
	read *sql.DB
}

// Option changes how Open works.
type Option func(*Store)

// WithClock replaces time.Now, so that tests don't have to wait.
func WithClock(now func() time.Time) Option {
	return func(s *Store) { s.now = now }
}

// WithLog sets where problems that don't stop the program are reported. The default is
// slog.Default().
func WithLog(log *slog.Logger) Option {
	return func(s *Store) { s.log = log }
}

// Open opens the database file, creates it and its directory if needed, and brings its schema up
// to date. It returns ErrNewerSchema if a newer yamusi has used the file.
//
// The file must be on a local disk: SQLite's write-ahead log doesn't work on network shares.
func Open(ctx context.Context, path string, opts ...Option) (*Store, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("find the full path of the database: %w", err)
	}
	s := &Store{path: abs, now: time.Now, log: slog.Default()}
	for _, opt := range opts {
		opt(s)
	}
	if err := createPrivate(abs); err != nil {
		return nil, fmt.Errorf("create the database: %w", err)
	}
	// Windows has no such permissions. There, the directory's access list decides.
	if runtime.GOOS != "windows" {
		for _, file := range []string{abs, abs + "-wal", abs + "-shm"} {
			if err := makePrivate(file, os.Chmod); err != nil {
				s.log.Warn("other users of this machine may be able to read the database", "file", file, "error", err)
			}
		}
	}

	if s.writer, err = sql.Open("sqlite", dsn(abs, "_txlock=immediate")); err != nil {
		return nil, fmt.Errorf("open the database: %w", err)
	}
	s.writer.SetMaxOpenConns(1)
	if err := migrate(ctx, s.writer, migrationFiles); err != nil {
		return nil, errors.Join(fmt.Errorf("prepare the database %s: %w", abs, err), s.writer.Close())
	}
	// Opened after migrating, so that no reader ever prepares against an old schema.
	if s.read, err = sql.Open("sqlite", dsn(abs, "_query_only=1")); err != nil {
		return nil, errors.Join(fmt.Errorf("open the database: %w", err), s.writer.Close())
	}
	s.read.SetMaxOpenConns(maxReaders)
	s.read.SetMaxIdleConns(maxReaders)
	return s, nil
}

// Close closes the database. Calls that are still running finish first.
func (s *Store) Close() error {
	return errors.Join(s.read.Close(), s.writer.Close())
}

// Ping reports whether the database can be read.
func (s *Store) Ping(ctx context.Context) error {
	var version int
	return s.read.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version)
}

// write runs fn in a transaction, which is committed if fn returns nil and undone otherwise. Only
// one write runs at a time, so fn must use tx alone (calling write again inside it would wait
// forever) and must not do slow work such as network calls.
func (s *Store) write(ctx context.Context, fn func(tx *sql.Tx) error) error {
	return inTx(ctx, s.writer, fn)
}

// readTx runs fn on one unchanging picture of the database, for queries that must agree with each
// other.
func (s *Store) readTx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	return inTx(ctx, s.read, fn)
}

func inTx(ctx context.Context, db *sql.DB, fn func(tx *sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("start a database transaction: %w", err)
	}
	defer tx.Rollback() // Does nothing after a commit. Covers errors and panics.
	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("save to the database: %w", err)
	}
	return nil
}

// querier is what *sql.DB and *sql.Tx have in common for reading.
type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// scanner is what *sql.Row and *sql.Rows have in common, so one function can read both.
type scanner interface {
	Scan(dest ...any) error
}

// queryAll runs a query and reads every row with scan. It returns an empty slice, not nil, if
// there are none, because the API must send [] and not null.
func queryAll[T any](ctx context.Context, q querier, scan func(scanner) (T, error), query string, args ...any) ([]T, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// execOne runs a statement that must change a row, and returns ErrNotFound if it changed none.
func execOne(ctx context.Context, tx *sql.Tx, query string, args ...any) error {
	res, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// notFound turns the driver's "no rows" into ErrNotFound, and passes other errors on.
func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// dsn builds a connection string. Every pragma is set here because the pool opens connections
// when it likes, and pragmas belong to one connection.
func dsn(path, extra string) string {
	p := filepath.ToSlash(path)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p // Windows paths start with a drive letter.
	}
	// In WAL mode, NORMAL can lose the last moments after a power cut but can't corrupt anything.
	// _dqs=0 turns misspelled column names into errors instead of strings.
	return "file://" + (&url.URL{Path: p}).EscapedPath() +
		"?_busy_timeout=10000&_journal_mode=WAL&_synchronous=NORMAL&_foreign_keys=1&_dqs=0&" + extra
}

// privateMode lets only the owner in, because the database holds password hashes and signing keys.
const privateMode = 0o600

// createPrivate makes sure the file exists. SQLite copies its permissions to new side files.
func createPrivate(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, privateMode)
	if err != nil {
		return err
	}
	return f.Close()
}

// makePrivate takes away other users' access to a file, such as one that a restore or an old side
// file left open to them. A missing file is fine.
func makePrivate(path string, chmod func(string, os.FileMode) error) error {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode().Perm()&^privateMode == 0 {
		return nil
	}
	return chmod(path, privateMode)
}

// newID returns a random ID for something people create.
func newID() string { return strings.ToLower(rand.Text()[:16]) }

// hashToken returns what is stored in place of a token. A plain hash is enough, because tokens
// are long and random, unlike passwords.
func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

func fromMillis(ms int64) time.Time { return time.UnixMilli(ms).UTC() }
