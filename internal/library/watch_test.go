package library

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/color"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"golang.org/x/text/unicode/norm"

	"github.com/ethanpil/yamusi/internal/library/audiotest"
)

// watched returns a running service that has finished its first scan.
func watched(t *testing.T) *bench {
	t.Helper()
	b := newBench(t)
	if remote, err := isRemote(b.music); err != nil || remote {
		t.Skip("temporary files are on a share here, which can't be watched")
	}
	b.add()
	b.song("Album/one.wav", "One")
	b.start()
	b.eventually("One")
	waitFor(t, func() bool { return !b.Progress().Running }, func() any { return b.Progress() })
	return b
}

func TestWatcher(t *testing.T) {
	b := watched(t)
	id := b.id("One")

	b.song("Album/two.wav", "Two")
	b.eventually("One", "Two")
	b.song("Deep/new/directory/three.wav", "Three")
	b.eventually("One", "Three", "Two")
	b.song("top.wav", "Top")
	b.eventually("One", "Three", "Top", "Two")

	audiotest.Tag(t, filepath.Join(b.music, "Album/one.wav"), map[string]string{"TITLE": "Changed"})
	b.eventually("Changed", "Three", "Top", "Two")

	if err := os.Remove(filepath.Join(b.music, "Album/two.wav")); err != nil {
		t.Fatal(err)
	}
	b.eventually("Changed", "Three", "Top")

	// A renamed directory must be watched under its new name, and so must those inside it.
	rename(t, filepath.Join(b.music, "Deep"), filepath.Join(b.music, "Moved"))
	waitFor(t, func() bool {
		_, err := b.db.TrackIDByPath(t.Context(), filepath.Join(b.music, "Moved/new/directory/three.wav"))
		return err == nil
	}, func() any { return b.titles() })
	b.song("Moved/new/directory/four.wav", "Four")
	b.eventually("Changed", "Four", "Three", "Top")

	rename(t, filepath.Join(b.music, "Album"), filepath.Join(filepath.Dir(b.music), "elsewhere"))
	b.eventually("Four", "Three", "Top")
	rename(t, filepath.Join(filepath.Dir(b.music), "elsewhere"), filepath.Join(b.music, "Back"))
	b.eventually("Changed", "Four", "Three", "Top")
	if b.id("Changed") != id {
		t.Error("the song has a new ID after moving away and back")
	}
}

func TestWatcherSeesPicturesAndIgnoresNoise(t *testing.T) {
	b := newBench(t)
	var changes atomic.Int32
	b.onChanged = func() { changes.Add(1) }
	b.add()
	b.song("Album/one.wav", "One")
	b.start()
	b.eventually("One")
	time.Sleep(4 * b.quiet)
	before := changes.Load()
	audiotest.File(t, filepath.Join(b.music, "Album/notes.txt"), []byte("notes"))
	audiotest.File(t, filepath.Join(b.music, "Album/.hidden.wav"), []byte("x"))
	time.Sleep(4 * b.quiet)
	if got := changes.Load(); got != before {
		t.Errorf("%d changes were reported for files that don't matter", got-before)
	}
	audiotest.File(t, filepath.Join(b.music, "Album/cover.jpg"), audiotest.JPEG(t, 10, 10, color.White))
	waitFor(t, func() bool { return changes.Load() > before }, func() any { return changes.Load() })
}

func TestRemovedFolderIsntWatched(t *testing.T) {
	b := watched(t)
	folders, err := b.Folders(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := b.RemoveFolder(t.Context(), folders[0].ID); err != nil {
		t.Fatal(err)
	}
	if left := b.watch.notify.WatchList(); len(left) != 0 {
		t.Errorf("still watching %q", left)
	}
}

// loseWatches does what the system does when a disk is unmounted: the watches end without an event.
func (b *bench) loseWatches() {
	b.t.Helper()
	for _, dir := range b.watch.notify.WatchList() {
		if err := b.watch.notify.Remove(dir); err != nil {
			b.t.Fatal(err)
		}
	}
}

func TestLostWatchesAreNoticed(t *testing.T) {
	t.Run("unmounted and mounted again", func(t *testing.T) {
		b := watched(t)
		b.loseWatches()
		b.song("Album/two.wav", "Two") // Nobody sees this one.
		b.eventually("One", "Two")
		waitFor(t, func() bool { return b.watch.watches(b.music) }, func() any { return "not watching" })
		b.song("Album/three.wav", "Three")
		b.eventually("One", "Three", "Two")
	})
	t.Run("unmounted", func(t *testing.T) {
		b := watched(t)
		b.loseWatches()
		aside := b.music + "-aside"
		rename(t, b.music, aside)
		if err := os.Mkdir(b.music, 0o755); err != nil {
			t.Fatal(err)
		}
		b.eventually("One?")
		if err := os.Remove(b.music); err != nil {
			t.Fatal(err)
		}
		rename(t, aside, b.music)
		b.eventually("One")
		b.song("Album/two.wav", "Two")
		b.eventually("One", "Two")
	})
}

// A folder that can't be watched must not be scanned every minute for that.
func TestFoldersWithoutWatchesAreLeftAlone(t *testing.T) {
	b := watched(t)
	b.watch.mu.Lock()
	delete(b.watch.watched, b.music)
	b.watch.mu.Unlock()
	b.loseWatches()
	before := len(b.reports())
	time.Sleep(10 * b.tick)
	if n := len(b.reports()) - before; n != 0 {
		t.Errorf("%d reports of scans", n)
	}
}

func TestWatchLimitIsLoggedOnceWithAHint(t *testing.T) {
	if hint := limitHint(fmt.Errorf("add: %w", syscall.ENOSPC)); !strings.Contains(hint, "max_user_watches") {
		t.Errorf("got %q", hint)
	}
	if hint := limitHint(errors.New("other")); hint != "" {
		t.Errorf("got %q", hint)
	}
	var log bytes.Buffer
	w := newWatcher(slog.New(slog.NewTextHandler(&log, nil)), time.Second, time.Second, nil, nil)
	if w.notify == nil {
		t.Skip("watching doesn't work here")
	}
	// A closed watcher refuses like one at its limit.
	if err := w.notify.Close(); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		w.add(t.TempDir())
	}
	if n := strings.Count(log.String(), "only scans will find changes"); n != 1 {
		t.Errorf("logged %d times: %s", n, log.String())
	}
}

// Someone can raise the limit while yamusi runs.
func TestWatchLimitIsTriedAgain(t *testing.T) {
	b := watched(t)
	b.watch.mu.Lock()
	b.watch.full = true
	b.watch.mu.Unlock()
	b.song("New/two.wav", "Two")
	b.eventually("One", "Two")
	dir := filepath.Join(b.music, "New")
	if b.watch.watches(dir) {
		t.Fatal("watched a directory beyond the limit")
	}
	b.Scan()
	waitFor(t, func() bool { return b.watch.watches(dir) }, func() any { return b.watch.notify.WatchList() })
}

func TestRenamedDirectoryThatLooksLikeASong(t *testing.T) {
	b := newBench(t)
	b.add()
	b.song("Album.flac/CD1/one.wav", "One")
	b.start()
	b.eventually("One")
	rename(t, filepath.Join(b.music, "Album.flac"), filepath.Join(b.music, "Album"))
	waitFor(t, func() bool { return b.watch.watches(filepath.Join(b.music, "Album/CD1")) }, func() any { return b.watch.notify.WatchList() })
	b.song("Album/CD1/two.wav", "Two")
	b.eventually("One", "Two")
}

// The system can take forever to answer about a share whose server is gone.
func TestScanStopsWhileWatchingHangs(t *testing.T) {
	b := newBench(t)
	ctx, stop := context.WithCancel(t.Context())
	release := make(chan struct{})
	defer close(release)
	w := &walk{
		root: b.music, listDir: listDir, unknown: map[string]error{}, dirs: map[string]dirState{},
		before: func(string) { stop(); <-release },
	}
	done := make(chan error, 1)
	go func() { done <- w.all(ctx) }()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("got %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the scan can't be stopped")
	}
}

// Any scan notices the new spelling of a music folder, also one of another folder. The watches must follow.
func TestWatchesFollowTheSpelling(t *testing.T) {
	b := newBench(t)
	b.tick = time.Hour // Only changes may request a scan.
	first, disk := b.music, filepath.Join(filepath.Dir(b.music), "citt\u00e0")
	root, apart := filepath.Join(disk, "Music"), filepath.Join(norm.NFD.String(disk), "Music")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(apart); err == nil {
		t.Skip("this file system doesn't tell them apart")
	}
	b.add()
	b.music = root
	b.add()
	b.song("Album/one.wav", "One")
	b.start()
	b.eventually("One")
	waitFor(t, func() bool { return !b.Progress().Running }, func() any { return b.Progress() })
	rename(t, disk, norm.NFD.String(disk)) // Nothing tells that the folder inside has moved.
	b.music = first
	b.song("Album/two.wav", "Two")
	b.eventually("One", "Two")
	waitFor(t, func() bool { return b.watch.watches(apart) }, func() any { return b.watch.notify.WatchList() })
	b.music = apart
	b.song("Album/three.wav", "Three")
	b.eventually("One", "Three", "Two")
}
