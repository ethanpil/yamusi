package library

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/library/audiotest"
	"github.com/ethanpil/yamusi/internal/library/deadline"
	"github.com/ethanpil/yamusi/internal/library/tags"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/store"
)

// failReading makes some songs fail until the returned function is called. It counts the tries.
func (b *bench) failReading(problem error, names ...string) (tries *atomic.Int32, repair func()) {
	tries = new(atomic.Int32)
	read := b.readTags
	b.readTags = func(ctx context.Context, path string) (tags.Info, error) {
		if slices.Contains(names, filepath.Base(path)) {
			tries.Add(1)
			return tags.Info{}, problem
		}
		return read(ctx, path)
	}
	return tries, func() { b.readTags = read }
}

func TestSongsThatCantBeOpenedAreTriedInEveryScan(t *testing.T) {
	b := newBench(t)
	b.add()
	b.song("Album/one.wav", "One")
	b.song("Album/two.wav", "Two")
	tries, repair := b.failReading(fs.ErrPermission, "one.wav")
	const scans = promptTries + 2
	for range scans {
		if p := b.scanNow(); p.Error != "" {
			t.Errorf("got %+v", p)
		}
		b.want("Two")
	}
	if n := tries.Load(); n != scans {
		t.Errorf("tried %d times in %d scans", n, scans)
	}
	repair()
	b.scanNow()
	b.want("One", "Two")
}

func TestSlowSongsAreTriedAgainButNotInEveryScan(t *testing.T) {
	b := newBench(t)
	b.add()
	path := b.song("Album/one.wav", "One")
	b.song("Album/two.wav", "Two")
	b.scanNow()
	later := time.Now().Add(time.Second)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}

	tries, repair := b.failReading(deadline.ErrExceeded, "one.wav")
	for range 10 {
		if p := b.scanNow(); p.Error != "" || p.Removed != 0 {
			t.Errorf("got %+v", p)
		}
		b.want("One", "Two") // It is still there, with its old tags.
	}
	if n := tries.Load(); n != promptTries {
		t.Errorf("tried %d times in 10 scans, want %d", n, promptTries)
	}
	b.setTime(b.now().Add(firstPause))
	b.scanNow()
	b.scanNow()
	if n := tries.Load(); n != promptTries+1 {
		t.Errorf("tried %d times after a pause, want %d", n, promptTries+1)
	}
	b.setTime(b.now().Add(firstPause))
	b.scanNow()
	if n := tries.Load(); n != promptTries+1 {
		t.Error("the second pause isn't longer")
	}

	// A change ends the pause.
	repair()
	audiotest.Tag(t, path, map[string]string{"TITLE": "Uno"})
	later = later.Add(time.Second)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
	b.scanNow()
	b.want("Two", "Uno")
	if got := pause(1000); got != maxPause {
		t.Errorf("the pause grows to %v", got)
	}
}

func TestShareThatReturnsAndDropsDuringTheScan(t *testing.T) {
	b := newBench(t)
	b.add()
	b.song("Album/one.wav", "One")
	b.scanNow()
	aside := b.music + "-aside"
	rename(t, b.music, aside)
	b.scanNow()
	b.want("One?")

	rename(t, aside, b.music)
	b.song("Album/two.wav", "Two")
	b.readTags = func(context.Context, string) (tags.Info, error) {
		rename(t, b.music, aside)
		return tags.Info{}, fs.ErrNotExist
	}
	b.scanNow()
	if b.problem() == "" {
		t.Error("the folder counts as available")
	}
	b.want("One?")
}

func TestLinksThatFail(t *testing.T) {
	b := newBench(t)
	b.add()
	b.song("Album/one.wav", "One")
	outside := filepath.Join(filepath.Dir(b.music), "outside")
	audiotest.Song(t, filepath.Join(outside, "Far/linked.wav"), map[string]string{"TITLE": "Linked"})
	link := filepath.Join(b.music, "link")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	b.scanNow()
	b.want("Linked", "One")
	id := b.id("Linked")

	// A link to itself fails with another error than a link to nowhere, also for an administrator,
	// whom permissions don't stop.
	relink := func(target string) {
		t.Helper()
		if err := errors.Join(os.Remove(link), os.Symlink(target, link)); err != nil {
			t.Fatal(err)
		}
	}
	relink(link)
	if _, err := os.Stat(link); err == nil || errors.Is(err, fs.ErrNotExist) {
		t.Skipf("a link to itself gives %v here", err)
	}
	if p := b.scanNow(); p.Removed != 0 {
		t.Errorf("got %+v", p)
	}
	b.want("Linked", "One")

	relink(filepath.Join(outside, "nowhere"))
	if p := b.scanNow(); p.Removed != 1 {
		t.Errorf("got %+v", p)
	}
	b.want("One")

	relink(outside)
	b.scanNow()
	b.want("Linked", "One")
	if b.id("Linked") != id {
		t.Error("the song has a new ID")
	}
}

// A folder that stays unreadable must not be scanned again and again.
func TestUnlistableFolderIsScannedOnceItWorks(t *testing.T) {
	for name, tt := range map[string]struct {
		dir string // Inside the music folder.
		err error
	}{
		"not allowed":              {"", syscall.EACCES},
		"slow directory inside it": {"Album", deadline.ErrExceeded},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBench(t)
			b.add()
			b.song("Album/one.wav", "One")
			b.scanNow()
			var broken atomic.Bool
			broken.Store(true)
			var scans, changes atomic.Int32
			list := b.listDir
			b.listDir = func(dir string) ([]item, error) {
				if broken.Load() && dir == filepath.Join(b.music, tt.dir) {
					return nil, tt.err
				}
				return list(dir)
			}
			b.onProgress = func(p model.ScanProgress) {
				if !p.Running {
					scans.Add(1)
				}
			}
			b.scanNow()
			b.want("One?")
			noWatching(b)
			b.onChanged = func() { changes.Add(1) }
			b.start()
			waitIdle(t, b, &changes) // Local folders are scanned at the start.
			before := scans.Load()
			time.Sleep(10 * b.tick)
			if n := scans.Load() - before; n != 0 {
				t.Errorf("%d more scans while nothing changed", n)
			}
			broken.Store(false)
			b.eventually("One")
		})
	}
}

// waitIdle waits until the scan at the start is over, given a count of the reported changes.
func waitIdle(t *testing.T, b *bench, changes *atomic.Int32) {
	t.Helper()
	waitFor(t, func() bool {
		b.Service.mu.Lock()
		defer b.Service.mu.Unlock()
		return changes.Load() > 0 && b.current == nil && b.pending.empty()
	}, func() any { return b.Progress() })
}

func TestPathChangeIsScannedWithoutItsCaller(t *testing.T) {
	b := newBench(t)
	var changes atomic.Int32
	b.onChanged = func() { changes.Add(1) }
	folder := b.add()
	b.song("Album/one.wav", "One")
	b.scanNow()
	moved := b.music + "-moved"
	audiotest.Song(t, filepath.Join(moved, "Album/two.wav"), map[string]string{"TITLE": "Two"})
	noWatching(b)
	changes.Store(0)
	b.start()
	waitIdle(t, b, &changes) // Or the interrupted scan would run again and hide a missing request.

	busy, release := make(chan struct{}), make(chan struct{})
	go func() {
		_ = b.between(context.Background(), func(context.Context) error {
			close(busy)
			<-release
			return nil
		})
	}()
	<-busy
	ctx, leave := context.WithCancel(t.Context())
	result := make(chan error, 1)
	go func() {
		_, err := b.UpdateFolder(ctx, folder.ID, moved, "")
		result <- err
	}()
	waitFor(t, func() bool {
		b.Service.mu.Lock()
		defer b.Service.mu.Unlock()
		return len(b.jobs) == 1
	}, func() any { return "the change doesn't wait" })
	leave()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
	before := changes.Load()
	close(release)
	b.eventually("Two")
	if changes.Load() == before {
		t.Error("clients weren't told")
	}
}

// lockedBuffer collects a log that several goroutines write.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func TestFailedRemovalIsTriedAgain(t *testing.T) {
	b := newBench(t)
	folder := b.add()
	b.song("Album/one.wav", "One")
	b.scanNow()
	db, err := sql.Open("sqlite", filepath.Join(b.data, store.FileName)+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	run := func(statement string) {
		t.Helper()
		if _, err := db.ExecContext(t.Context(), statement); err != nil {
			t.Fatal(err)
		}
	}
	run("CREATE TRIGGER broken BEFORE DELETE ON tracks BEGIN SELECT RAISE(ABORT, 'the disk is full'); END")

	var log lockedBuffer
	var changes atomic.Int32
	b.log = slog.New(slog.NewTextHandler(&log, nil))
	b.onChanged = func() { changes.Add(1) }
	noWatching(b)
	b.start()
	waitIdle(t, b, &changes)
	before := changes.Load()
	if err := b.RemoveFolder(t.Context(), folder.ID); err == nil {
		t.Fatal("the removal worked")
	}
	if n := changes.Load() - before; n != 1 {
		t.Errorf("clients were told %d times that the folder is off the list", n)
	}
	time.Sleep(10 * b.tick)
	b.want("One")
	if n := strings.Count(log.String(), "couldn't finish removing"); n != 1 {
		t.Errorf("logged %d times:\n%s", n, log.String())
	}

	run("DROP TRIGGER broken")
	b.eventually()
	waitFor(t, func() bool {
		state, err := scanSetting.Get(t.Context(), b.db)
		return err == nil && len(state.Removing) == 0
	}, func() any { return "the removal isn't complete" })
}
