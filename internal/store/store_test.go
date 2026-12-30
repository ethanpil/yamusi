package store

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"
)

// clock is a time source that tests move by hand.
type clock struct{ t time.Time }

func (c *clock) now() time.Time          { return c.t }
func (c *clock) advance(d time.Duration) { c.t = c.t.Add(d) }

func openTest(t *testing.T) (*Store, *clock) {
	t.Helper()
	c := &clock{time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
	return openAt(t, filepath.Join(t.TempDir(), FileName), WithClock(c.now)), c
}

func openAt(t *testing.T, path string, opts ...Option) *Store {
	t.Helper()
	s, err := Open(t.Context(), path, opts...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func wantErr(t *testing.T, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Errorf("got error %v, want %v", err, want)
	}
}

func TestOpenSetsPragmasOnEveryConnection(t *testing.T) {
	s, _ := openTest(t)
	want := map[string]string{"journal_mode": "wal", "busy_timeout": "10000", "foreign_keys": "1", "synchronous": "1"}
	for name, db := range map[string]*sql.DB{"writer": s.writer, "reader": s.read} {
		for pragma, value := range want {
			var got string
			must(t, db.QueryRowContext(t.Context(), "PRAGMA "+pragma).Scan(&got))
			if got != value {
				t.Errorf("%s: %s = %s, want %s", name, pragma, got, value)
			}
		}
	}
	if _, err := s.read.ExecContext(t.Context(), "DELETE FROM settings"); err == nil {
		t.Error("the read pool must refuse to write")
	}
}

func TestOpenCreatesPrivateFileAtOddPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "new dir", "50% a?b#c.db")
	s := openAt(t, path)
	must(t, s.Ping(t.Context()))
	info, err := os.Stat(path)
	must(t, err)
	if info.Size() == 0 {
		t.Error("SQLite used another file")
	}
	for _, p := range []string{path, path + "-wal"} {
		info, err := os.Stat(p)
		must(t, err)
		if info.Mode().Perm() != 0o600 {
			t.Errorf("%s has mode %v", p, info.Mode())
		}
	}
}

func TestOpenTakesAccessAwayFromOthers(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no such permissions")
	}
	path := filepath.Join(t.TempDir(), FileName)
	// The first store stays open, so that its side files exist.
	openAt(t, path)
	files := []string{path, path + "-wal", path + "-shm"}
	for _, file := range files {
		must(t, os.Chmod(file, 0o644))
	}
	openAt(t, path)
	for _, file := range files {
		info, err := os.Stat(file)
		must(t, err)
		if info.Mode().Perm() != 0o600 {
			t.Errorf("%s has mode %v", file, info.Mode())
		}
	}
}

func TestMakePrivate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	boom := errors.New("not the owner")
	refuse := func(string, os.FileMode) error { return boom }
	must(t, makePrivate(path, refuse)) // A missing file.
	must(t, os.WriteFile(path, nil, 0o600))
	must(t, makePrivate(path, refuse)) // Nothing to change.
	if runtime.GOOS == "windows" {
		return
	}
	must(t, os.Chmod(path, 0o640))
	wantErr(t, makePrivate(path, refuse), boom)
}

func TestDataSurvivesReopening(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	k := Setting[int]{Key: "n"}
	s, err := Open(t.Context(), path)
	must(t, err)
	must(t, k.Set(t.Context(), s, 7))
	must(t, s.Close())
	got, err := k.Get(t.Context(), openAt(t, path))
	if err != nil || got != 7 {
		t.Errorf("got %d, %v", got, err)
	}
}

func TestOpenRefusesNewerDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	s, err := Open(t.Context(), path)
	must(t, err)
	_, err = s.writer.ExecContext(t.Context(), "PRAGMA user_version = 9999")
	must(t, err)
	must(t, s.Close())
	_, err = Open(t.Context(), path)
	wantErr(t, err, ErrNewerSchema)
}

func TestWriteUndoesOnErrorAndPanic(t *testing.T) {
	s, _ := openTest(t)
	insert := func(tx *sql.Tx) {
		_, err := tx.ExecContext(t.Context(), "INSERT INTO settings VALUES ('a', '1')")
		must(t, err)
	}
	boom := errors.New("boom")
	wantErr(t, s.write(t.Context(), func(tx *sql.Tx) error { insert(tx); return boom }), boom)
	func() {
		defer func() { _ = recover() }()
		_ = s.write(t.Context(), func(tx *sql.Tx) error { insert(tx); panic("boom") })
	}()
	// Also proves that the only writer connection was given back.
	must(t, s.write(t.Context(), func(tx *sql.Tx) error {
		var n int
		must(t, tx.QueryRowContext(t.Context(), "SELECT count(*) FROM settings").Scan(&n))
		if n != 0 {
			t.Errorf("%d rows survived", n)
		}
		return nil
	}))
}

func TestReadersDoNotWaitForWriter(t *testing.T) {
	s, _ := openTest(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	k := Setting[string]{Key: "k", Default: "old"}
	must(t, s.write(ctx, func(tx *sql.Tx) error {
		must(t, k.save(ctx, tx, "new"))
		got, err := k.Get(ctx, s)
		if err != nil || got != "old" {
			t.Errorf("during the write: %q, %v", got, err)
		}
		// A second writer gives up when its context ends instead of hanging.
		short, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
		defer cancel()
		wantErr(t, k.Set(short, s, "other"), context.DeadlineExceeded)
		return nil
	}))
	if got, err := k.Get(ctx, s); err != nil || got != "new" {
		t.Errorf("after the write: %q, %v", got, err)
	}
}

func TestConcurrentUpdatesLoseNothing(t *testing.T) {
	s, _ := openTest(t)
	k := Setting[int]{Key: "counter"}
	var wg sync.WaitGroup
	for range 40 {
		wg.Go(func() {
			if _, err := k.Update(t.Context(), s, func(n *int) error { *n++; return nil }); err != nil {
				t.Error(err)
			}
			if _, err := k.Get(t.Context(), s); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if got, err := k.Get(t.Context(), s); err != nil || got != 40 {
		t.Errorf("got %d, %v", got, err)
	}
}

func migrationFS(steps ...string) fstest.MapFS {
	files := fstest.MapFS{}
	for i, text := range steps {
		files[fmt.Sprintf("migrations/%04d_step.sql", i+1)] = &fstest.MapFile{Data: []byte(text)}
	}
	return files
}

func openRaw(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", dsn(filepath.Join(t.TempDir(), "m.db"), "_txlock=immediate"))
	must(t, err)
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	return db
}

func TestMigrationsApplyOnceAndInOrder(t *testing.T) {
	db := openRaw(t)
	one := "CREATE TABLE a (id INTEGER PRIMARY KEY); INSERT INTO a VALUES (1);"
	two := "INSERT INTO a VALUES (2); -- the end"
	must(t, migrate(t.Context(), db, migrationFS(one)))
	must(t, migrate(t.Context(), db, migrationFS(one, two)))
	must(t, migrate(t.Context(), db, migrationFS(one, two)))
	var n, version int
	must(t, db.QueryRowContext(t.Context(), "SELECT count(*) FROM a").Scan(&n))
	must(t, db.QueryRowContext(t.Context(), "PRAGMA user_version").Scan(&version))
	if n != 2 || version != 2 {
		t.Errorf("rows %d, version %d", n, version)
	}
	wantErr(t, migrate(t.Context(), db, migrationFS(one)), ErrNewerSchema)
}

func TestFailedMigrationLeavesNothingBehind(t *testing.T) {
	db := openRaw(t)
	good := "CREATE TABLE a (id INTEGER)"
	err := migrate(t.Context(), db, migrationFS(good, "CREATE TABLE b (id INTEGER); INSERT INTO nowhere VALUES (1)"))
	if err == nil || !strings.Contains(err.Error(), "0002_step.sql") {
		t.Fatalf("got %v, want the name of the step", err)
	}
	var tables, version int
	must(t, db.QueryRowContext(t.Context(), "SELECT count(*) FROM sqlite_schema").Scan(&tables))
	must(t, db.QueryRowContext(t.Context(), "PRAGMA user_version").Scan(&version))
	if tables != 1 || version != 1 {
		t.Errorf("tables %d, version %d, want only the first step", tables, version)
	}
}

func TestMigrationCanRebuildReferencedTable(t *testing.T) {
	db := openRaw(t)
	schema := `CREATE TABLE p (id INTEGER PRIMARY KEY);
		CREATE TABLE c (p INTEGER REFERENCES p (id) ON DELETE CASCADE);
		INSERT INTO p VALUES (1); INSERT INTO c VALUES (1);`
	rebuild := `CREATE TABLE p2 (id INTEGER PRIMARY KEY, extra TEXT); INSERT INTO p2 (id) SELECT id FROM p;
		DROP TABLE p; ALTER TABLE p2 RENAME TO p;`
	must(t, migrate(t.Context(), db, migrationFS(schema, rebuild)))
	var n, enforced int
	must(t, db.QueryRowContext(t.Context(), "SELECT count(*) FROM c").Scan(&n))
	must(t, db.QueryRowContext(t.Context(), "PRAGMA foreign_keys").Scan(&enforced))
	if n != 1 || enforced != 1 {
		t.Errorf("child rows %d, foreign_keys %d", n, enforced)
	}
	if err := migrate(t.Context(), db, migrationFS(schema, rebuild, "DELETE FROM p")); err == nil {
		t.Error("a step that leaves dangling references must fail")
	}
}

func TestMigrationNumbersMustBeContiguous(t *testing.T) {
	for _, names := range [][]string{{"0002_a.sql"}, {"0001_a.sql", "0001_b.sql"}, {"0001_a.sql", "0003_b.sql"}, {"first.sql"}} {
		files := fstest.MapFS{}
		for _, n := range names {
			files["migrations/"+n] = &fstest.MapFile{}
		}
		if _, err := loadMigrations(files); err == nil {
			t.Errorf("%v must be refused", names)
		}
	}
}

func TestBackup(t *testing.T) {
	s, _ := openTest(t)
	k := Setting[string]{Key: "k"}
	must(t, k.Set(t.Context(), s, "saved"))
	dir := t.TempDir()
	path := filepath.Join(dir, "it's a backup.db")
	must(t, os.WriteFile(path, []byte("an older backup"), 0o644))

	// An unfinished write must not get into the copy, or block it.
	must(t, s.write(t.Context(), func(tx *sql.Tx) error {
		must(t, k.save(t.Context(), tx, "unfinished"))
		return s.BackupTo(t.Context(), path)
	}))
	info, err := os.Stat(path)
	must(t, err)
	if info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", info.Mode())
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Errorf("left files behind: %v, %v", entries, err)
	}
	if got, err := k.Get(t.Context(), openAt(t, path)); err != nil || got != "saved" {
		t.Errorf("the copy holds %q, %v", got, err)
	}
}

func TestFailedBackupKeepsTheOldOne(t *testing.T) {
	s, _ := openTest(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "b.db")
	must(t, os.WriteFile(path, []byte("older"), 0o600))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	wantErr(t, s.BackupTo(ctx, path), context.Canceled)
	b, err := os.ReadFile(path)
	must(t, err)
	entries, _ := os.ReadDir(dir)
	if string(b) != "older" || len(entries) != 1 {
		t.Errorf("got %q and %v", b, entries)
	}
	wantErr(t, s.BackupTo(t.Context(), s.path), ErrInvalid)
}

// assertNotStored fails if secret appears anywhere in the database files.
func assertNotStored(t *testing.T, s *Store, secret string) {
	t.Helper()
	for _, p := range []string{s.path, s.path + "-wal"} {
		b, err := os.ReadFile(p)
		must(t, err)
		if bytes.Contains(b, []byte(secret)) {
			t.Errorf("%s holds the secret itself", filepath.Base(p))
		}
	}
}
