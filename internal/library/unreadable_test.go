package library

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/library/audiotest"
	"github.com/ethanpil/yamusi/internal/library/deadline"
	"github.com/ethanpil/yamusi/internal/library/tags"
	"github.com/ethanpil/yamusi/internal/store"
)

// noise writes a file that is no audio, whatever its name says.
func (b *bench) noise(rel string) string {
	b.t.Helper()
	path := filepath.Join(b.music, rel)
	audiotest.File(b.t, path, []byte("this is not music"))
	return path
}

// unread returns the songs on the list, such as "Album/one.wav: damaged".
func (b *bench) unread() []string {
	b.t.Helper()
	page, err := b.Unreadable(b.t.Context(), store.Range{Limit: 1000})
	if err != nil {
		b.t.Fatal(err)
	}
	if page.Total != len(page.Items) {
		b.t.Errorf("%d songs, but the total is %d", len(page.Items), page.Total)
	}
	list := []string{}
	for _, song := range page.Items {
		list = append(list, song.Path+": "+song.Reason)
	}
	return list
}

func (b *bench) wantUnread(want ...string) {
	b.t.Helper()
	if got := b.unread(); !slices.Equal(got, want) {
		b.t.Errorf("the list has %q, want %q", got, want)
	}
}

func (b *bench) retryNow() {
	b.t.Helper()
	if err := b.scan(b.t.Context(), request{retry: true}); err != nil {
		b.t.Fatal(err)
	}
}

func TestUnreadableSongsAreListed(t *testing.T) {
	b := newBench(t)
	var log strings.Builder
	b.log = slog.New(slog.NewTextHandler(&log, nil))
	folder := b.add()
	b.song("Album/one.wav", "One")
	b.noise("Album 10/a.mp3")
	b.noise("Album 2/b.mp3")
	audiotest.File(t, filepath.Join(b.music, "top.mp3"), nil)
	b.song("Album/locked.wav", "Locked")
	b.song("Album/slow.wav", "Slow")
	b.song("Album/later.wav", "Later")
	b.song("Album/gone.wav", "Gone")
	b.song("Album/broken.wav", "Broken")
	problems := map[string]error{
		"locked.wav": fs.ErrPermission, "slow.wav": deadline.ErrExceeded, "gone.wav": fs.ErrNotExist, "broken.wav": errors.New("input/output error"),
		// FFprobe is missing, which says nothing about the file.
		"later.wav": errors.Join(tags.ErrStuck, fs.ErrNotExist),
	}
	read := b.readTags
	b.readTags = func(ctx context.Context, path string) (tags.Info, error) {
		if err := problems[filepath.Base(path)]; err != nil {
			return tags.Info{}, err
		}
		return read(ctx, path)
	}
	want := []string{
		"Album/broken.wav: failed", "Album/later.wav: waiting", "Album/locked.wav: permission", "Album/slow.wav: slow",
		"Album 2/b.mp3: damaged", "Album 10/a.mp3: damaged", "top.mp3: empty",
	}
	b.scanNow()
	b.want("One")
	b.wantUnread(want...)
	if text := log.String(); !strings.Contains(text, "files=7") || !strings.Contains(text, `first="Album 10/a.mp3, Album 2/b.mp3, Album/broken.wav"`) {
		t.Errorf("logged %s", text)
	}
	b.scanNow()
	b.wantUnread(want...) // Also those that this scan skipped.
	if folders, err := b.Folders(t.Context()); err != nil || folders[0].UnreadableCount != len(want) {
		t.Errorf("got %+v, %v", folders, err)
	}
	b.restart()
	b.wantUnread(want...)

	page, err := b.Unreadable(t.Context(), store.Range{Offset: 4, Limit: 1})
	if err != nil || page.Total != len(want) || len(page.Items) != 1 {
		t.Fatalf("got %+v, %v", page, err)
	}
	if song := page.Items[0]; song.Name != "b.mp3" || song.Folder != "Album 2" || song.SourceID != folder.ID || song.SourceName != folder.Name ||
		song.TriedAt.UnixMilli() != b.now().UnixMilli() {
		t.Errorf("got %+v", song)
	}
}

func TestUnreadableSongsLeaveTheList(t *testing.T) {
	b := newBench(t)
	folder := b.add()
	good := b.song("Album/one.wav", "One")
	content, err := os.ReadFile(good)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(good)
	if err != nil {
		t.Fatal(err)
	}
	b.scanNow()
	b.noise("Album/one.wav")
	fixed := b.noise("Album/two.wav")
	moved := b.noise("Album/three.wav")
	b.noise("Deep/er/four.wav")
	b.noise("Album/five.wav")
	b.scanNow()
	b.wantUnread("Album/five.wav: damaged", "Album/one.wav: damaged", "Album/three.wav: damaged", "Album/two.wav: damaged", "Deep/er/four.wav: damaged")
	b.want("One") // With its old tags.

	audiotest.Song(t, fixed, map[string]string{"TITLE": "Two"})
	rename(t, moved, filepath.Join(b.music, "Other/three.wav"))
	audiotest.File(t, good, content) // As it was, so nothing has to be read.
	if err := errors.Join(os.Chtimes(good, info.ModTime(), info.ModTime()), os.RemoveAll(filepath.Join(b.music, "Deep"))); err != nil {
		t.Fatal(err)
	}
	// This is what a watch asks for.
	if err := b.scan(t.Context(), request{folders: map[string]folderRequest{folder.ID: {directories: map[string]map[string]bool{"": nil}}}}); err != nil {
		t.Fatal(err)
	}
	b.wantUnread("Album/five.wav: damaged", "Album/one.wav: damaged", "Album/three.wav: damaged", "Album/two.wav: damaged")
	b.scanNow()
	b.wantUnread("Album/five.wav: damaged", "Other/three.wav: damaged")
	b.want("One", "Two")
}

func TestRetryReadsUnreadableSongsOnly(t *testing.T) {
	b := newBench(t)
	b.add()
	b.song("Album/one.wav", "One")
	b.song("Album/two.wav", "Two")
	old := "citt\xe0/tr\xe8.wav"
	if err := audiotest.TryFile(filepath.Join(b.music, old), audiotest.WAV(400)); err != nil {
		t.Logf("this file system has only names in UTF-8: %v", err)
		old = "citta/tre.wav"
		audiotest.File(t, filepath.Join(b.music, old), audiotest.WAV(400))
	}
	damaged, repair := b.failReading(tags.ErrUnreadable, "one.wav", filepath.Base(old))
	b.scanNow()
	b.song("Elsewhere/new.wav", "New")
	b.scanNow()
	if n := damaged.Load(); n != 2 {
		t.Errorf("tried %d times, want once for each file", n)
	}
	b.wantUnread("Album/one.wav: damaged", old+": damaged")

	b.song("Elsewhere/newer.wav", "Newer")
	b.setTime(b.now().Add(time.Hour))
	b.retryNow()
	if n := damaged.Load(); n != 4 {
		t.Errorf("tried %d times, want once more for each file", n)
	}
	page, err := b.Unreadable(t.Context(), store.Range{})
	if err != nil || len(page.Items) != 2 || page.Items[1].TriedAt.UnixMilli() != b.now().UnixMilli() {
		t.Errorf("got %+v, %v", page, err)
	}
	repair()
	b.retryNow()
	if p := b.Progress(); p.Added != 2 || p.FinishedAt == nil || p.Running {
		t.Errorf("got %+v", p)
	}
	b.wantUnread()
	b.want("New", "One", b.readable(old), "Two") // Newer waits for a scan of everything.

	// Nothing may remember that it was damaged, or it wouldn't come back.
	path, aside := filepath.Join(b.music, "Album/one.wav"), filepath.Join(b.data, "one.wav")
	rename(t, path, aside)
	b.scanNow()
	rename(t, aside, path)
	b.scanNow()
	b.want("New", "Newer", "One", b.readable(old), "Two")
}

// readable returns the title that a file without tags gets.
func (b *bench) readable(path string) string {
	return strings.TrimSuffix(store.ReadableName(filepath.Base(path)), ".wav")
}

func TestRetryLeavesFilesAloneThatAreStillRead(t *testing.T) {
	b := newBench(t)
	b.add()
	stuck := b.song("Album/one.wav", "One")
	b.song("Album/two.wav", "Two")
	tries, _ := b.failReading(deadline.ErrExceeded, "one.wav", "two.wav")
	b.scanNow()
	b.busy = func(path string, size int64, _ time.Time) bool { return path == stuck && size > 0 }
	b.retryNow()
	if n := tries.Load(); n != 3 {
		t.Errorf("tried %d times, want 3", n)
	}
	b.wantUnread("Album/one.wav: slow", "Album/two.wav: slow")
}

func TestUnreadableSongsOfAShareThatIsAway(t *testing.T) {
	b := newBench(t)
	b.add()
	b.noise("Album/one.wav")
	b.scanNow()
	aside := b.music + "-aside"
	rename(t, b.music, aside)
	b.retryNow()
	b.scanNow()
	b.wantUnread("Album/one.wav: damaged")
	if b.problem() == "" {
		t.Error("the folder counts as available")
	}
	rename(t, aside, b.music)

	// It drops while songs are read, which says nothing about them.
	b.song("Album/two.wav", "Two")
	b.readTags = func(context.Context, string) (tags.Info, error) {
		if _, err := os.Stat(b.music); err == nil {
			rename(t, b.music, aside)
		}
		return tags.Info{}, errors.New("input/output error")
	}
	b.scanNow()
	b.wantUnread("Album/one.wav: damaged")
}

// A folder with nothing but damaged songs can be emptied. If it was a share that is away, they are listed again later.
func TestLastUnreadableSongsCanBeDeleted(t *testing.T) {
	b := newBench(t)
	b.add()
	b.noise("Album/one.wav")
	b.scanNow()
	aside := b.music + "-aside"
	rename(t, b.music, aside)
	if err := os.Mkdir(b.music, 0o755); err != nil {
		t.Fatal(err)
	}
	b.retryNow()
	b.wantUnread()
	if problem := b.problem(); problem != "" {
		t.Errorf("the folder has a problem: %s", problem)
	}
	if err := os.Remove(b.music); err != nil {
		t.Fatal(err)
	}
	rename(t, aside, b.music)
	b.scanNow()
	b.wantUnread("Album/one.wav: damaged")
}

// The retry reads only some directories, but must not take the songs in them for deleted.
func TestRetryNoticesAnEmptyShare(t *testing.T) {
	b := newBench(t)
	b.add()
	b.song("Album/one.wav", "One")
	b.noise("Album/two.wav")
	b.scanNow()
	rename(t, b.music, b.music+"-aside")
	if err := os.Mkdir(b.music, 0o755); err != nil {
		t.Fatal(err)
	}
	b.retryNow()
	b.want("One?")
	b.wantUnread("Album/two.wav: damaged")
}

// The retry sees only a part of the music folder, so it can't tell a song that moved from a new one, or from a
// deleted one. Only a scan can.
func TestRetryLeavesOtherSongsAlone(t *testing.T) {
	b := newBench(t)
	b.add()
	b.song("Album/one.wav", "One")
	b.song("Elsewhere/two.wav", "Two")
	b.song("Old name/three.wav", "Three")
	b.noise("Album/noise.wav")
	b.scanNow()
	two, three := b.id("Two"), b.id("Three")
	rename(t, filepath.Join(b.music, "Elsewhere/two.wav"), filepath.Join(b.music, "Album/two.wav"))
	rename(t, filepath.Join(b.music, "Old name"), filepath.Join(b.music, "New name"))
	b.retryNow()
	b.want("One", "Three", "Two")
	b.scanNow()
	b.want("One", "Three", "Two")
	if b.id("Two") != two || b.id("Three") != three {
		t.Error("a moved song got a new ID, so it lost its favorites")
	}
}

// If the next try fails for another reason, the earlier one says nothing anymore.
func TestRetryForgetsWhyItFailedBefore(t *testing.T) {
	for name, before := range map[string]error{"damaged": tags.ErrUnreadable, "slow": deadline.ErrExceeded} {
		t.Run(name, func(t *testing.T) {
			b := newBench(t)
			b.add()
			b.song("Album/one.wav", "One")
			_, repair := b.failReading(before, "one.wav")
			for range promptTries {
				b.scanNow()
			}
			repair()
			_, repair = b.failReading(fs.ErrPermission, "one.wav")
			b.retryNow()
			b.wantUnread("Album/one.wav: permission")
			repair()
			b.scanNow()
			b.wantUnread()
			b.want("One")
		})
	}
}

func TestUnreadableSongThatComesBackIsListedAgain(t *testing.T) {
	b := newBench(t)
	folder := b.add()
	b.song("Album/one.wav", "One")
	path, aside := b.noise("Album/two.wav"), filepath.Join(b.data, "two.wav")
	b.scanNow()
	// This is what a watch asks for.
	changed := request{folders: map[string]folderRequest{folder.ID: {directories: map[string]map[string]bool{"Album": nil}}}}
	rename(t, path, aside)
	if err := b.scan(t.Context(), changed); err != nil {
		t.Fatal(err)
	}
	b.wantUnread()
	rename(t, aside, path)
	if err := b.scan(t.Context(), changed); err != nil {
		t.Fatal(err)
	}
	b.wantUnread("Album/two.wav: damaged")
	b.scanNow()
	b.wantUnread("Album/two.wav: damaged")
}

func TestStoppedScanLeavesTheListAlone(t *testing.T) {
	b := newBench(t)
	b.add()
	b.noise("Album/one.wav")
	b.scanNow()
	b.song("Album/two.wav", "Two")
	ctx, stop := context.WithCancelCause(t.Context())
	b.readTags = func(ctx context.Context, _ string) (tags.Info, error) {
		stop(errStopped)
		return tags.Info{}, context.Cause(ctx)
	}
	if err := b.scan(ctx, request{retry: true}); !errors.Is(err, errStopped) {
		t.Errorf("got %v", err)
	}
	b.wantUnread("Album/one.wav: damaged")
}

func TestSongsThatCantBeExaminedAreListed(t *testing.T) {
	b := newBench(t)
	b.add()
	b.song("Album/one.wav", "One")
	loop := filepath.Join(b.music, "Album/loop.wav")
	if err := os.Symlink(loop, loop); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	if _, err := os.Stat(loop); err == nil || errors.Is(err, fs.ErrNotExist) {
		t.Skipf("a link to itself gives %v here", err)
	}
	b.scanNow()
	b.wantUnread("Album/loop.wav: failed")
	if err := os.Remove(loop); err != nil {
		t.Fatal(err)
	}
	b.retryNow()
	b.wantUnread()
	b.want("One")
}

func TestRemovedFolderTakesItsUnreadableSongs(t *testing.T) {
	b := newBench(t)
	folder := b.add()
	b.noise("Album/one.wav")
	b.scanNow()
	if err := b.updateState(t.Context(), func(state *scanState) { state.Removing = []string{folder.ID} }); err != nil {
		t.Fatal(err)
	}
	b.wantUnread() // Although its songs are still being removed.
	if err := b.finishRemoval(t.Context(), folder); err != nil {
		t.Fatal(err)
	}
	b.add()
	b.wantUnread()
}

func TestRetryJoinsOtherRequests(t *testing.T) {
	one := func(dir string) request {
		return request{folders: map[string]folderRequest{"1": {directories: map[string]map[string]bool{dir: {"new": true}}}}}
	}
	r := one("a")
	r.add(request{retry: true})
	r.add(one("b"))
	if !r.retry || r.empty() || !r.visible() {
		t.Errorf("got %+v", r)
	}
	want := r.folders["1"].again([]string{"a/x.mp3", "c/x.mp3", "x.mp3"})
	if got := fmt.Sprint(want.directories); got != "map[:map[] a:map[new:true] b:map[new:true] c:map[]]" || !want.retry {
		t.Errorf("got %s", got)
	}
	for song, covered := range map[string]bool{"a/y.mp3": true, "a/new/deep/y.mp3": true, "a/old/y.mp3": false, "c/y.mp3": false, "y.mp3": false} {
		if want.covers(song) != covered {
			t.Errorf("covers %s: %v", song, !covered)
		}
	}
	if len(r.folders["1"].directories) != 2 {
		t.Error("the request itself changed")
	}
	r.add(request{everything: true})
	if want, _ := r.folder("1"); !r.retry || !want.whole {
		t.Errorf("got %+v", r)
	}
}
