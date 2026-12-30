package library

import (
	"bytes"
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
