package library

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/library/audiotest"
	"github.com/ethanpil/yamusi/internal/library/tags"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/store"
)

// bench is a service with its own store, data directory, and music.
type bench struct {
	*Service
	t     *testing.T
	db    *store.Store
	data  string
	music string

	mu       sync.Mutex
	time     time.Time
	progress []model.ScanProgress
}

func newBench(t *testing.T) *bench {
	t.Helper()
	// Real paths, because macOS keeps temporary files behind a link.
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b := &bench{t: t, data: filepath.Join(base, "data"), music: filepath.Join(base, "music")}
	b.time = time.Now()
	if err := os.Mkdir(b.music, 0o755); err != nil {
		t.Fatal(err)
	}
	b.db, err = store.Open(t.Context(), filepath.Join(b.data, store.FileName), store.WithLog(slog.New(slog.DiscardHandler)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.db.Close() })
	b.restart()
	return b
}

// restart replaces the service with a new one on the same store.
func (b *bench) restart(dirs ...string) {
	b.t.Helper()
	log := slog.New(slog.DiscardHandler)
	s, err := New(b.t.Context(), Options{
		Store: b.db, DataDir: b.data, Reader: tags.NewReader("ffprobe", log), Log: log, MusicDirs: dirs,
		OnProgress: func(p model.ScanProgress) {
			b.mu.Lock()
			defer b.mu.Unlock()
			b.progress = append(b.progress, p)
		},
		Now: func() time.Time {
			b.mu.Lock()
			defer b.mu.Unlock()
			return b.time
		},
	})
	if err != nil {
		b.t.Fatal(err)
	}
	s.tick, s.quiet, s.maxQuiet = 20*time.Millisecond, 50*time.Millisecond, 500*time.Millisecond
	b.Service = s
}

func (b *bench) setTime(now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.time = now
}

func (b *bench) reports() []model.ScanProgress {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.progress)
}

// start runs the service until the test ends, or the returned function is called.
func (b *bench) start() (stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	s := b.Service
	go func() { defer close(done); s.Run(ctx) }()
	stop = func() { cancel(); <-done }
	b.t.Cleanup(stop)
	return stop
}

func (b *bench) song(rel, title string) string {
	b.t.Helper()
	path := filepath.Join(b.music, rel)
	audiotest.Song(b.t, path, map[string]string{
		"TITLE": title, "ARTIST": "Someone", "ALBUM": filepath.Base(filepath.Dir(path)),
	})
	return path
}

// add adds the music directory without scanning it.
func (b *bench) add() model.MusicFolder {
	b.t.Helper()
	f, err := b.db.AddMusicFolder(b.t.Context(), b.music, "")
	if err != nil {
		b.t.Fatal(err)
	}
	return f
}

// scanNow scans everything, without Run.
func (b *bench) scanNow() model.ScanProgress {
	b.t.Helper()
	if err := b.scan(b.t.Context(), request{everything: true}); err != nil {
		b.t.Fatal(err)
	}
	return b.Progress()
}

// titles returns the songs that lists show, by title. Those that can't be played now end with "?".
func (b *bench) titles() []string {
	b.t.Helper()
	page, err := b.db.Tracks(b.t.Context(), store.SortTitle, store.Range{Limit: -1})
	if err != nil {
		b.t.Fatal(err)
	}
	titles := []string{}
	for _, track := range page.Items {
		title := track.Title
		if track.Missing {
			title += "?"
		}
		titles = append(titles, title)
	}
	return titles
}

func (b *bench) id(title string) string {
	b.t.Helper()
	page, err := b.db.Tracks(b.t.Context(), store.SortTitle, store.Range{Limit: -1})
	if err != nil {
		b.t.Fatal(err)
	}
	for _, track := range page.Items {
		if track.Title == title {
			return track.ID
		}
	}
	b.t.Fatalf("no song %q", title)
	return ""
}

func (b *bench) want(titles ...string) {
	b.t.Helper()
	if got := b.titles(); !slices.Equal(got, titles) {
		b.t.Errorf("the library has %q, want %q", got, titles)
	}
}

func (b *bench) eventually(titles ...string) {
	b.t.Helper()
	waitFor(b.t, func() bool { return slices.Equal(b.titles(), titles) }, func() any { return b.titles() })
}

func waitFor(t *testing.T, ok func() bool, state func() any) {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("waited too long. Now: %v", state())
		}
	}
}

func (b *bench) problem() string {
	b.t.Helper()
	folders, err := b.Folders(b.t.Context())
	if err != nil || len(folders) != 1 {
		b.t.Fatalf("folders: %v, %v", folders, err)
	}
	if folders[0].Available != (folders[0].Problem == "") {
		b.t.Errorf("available and problem disagree: %+v", folders[0])
	}
	return folders[0].Problem
}

func rename(t *testing.T, from, to string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(from, to); err != nil {
		t.Fatal(err)
	}
}

func TestScanFindsChanges(t *testing.T) {
	b := newBench(t)
	b.add()
	one := b.song("Album/one.wav", "One")
	two := b.song("Album/two.wav", "Two")
	old := time.Now().Add(-90 * 24 * time.Hour).Truncate(time.Second)
	if err := os.Chtimes(one, old, old); err != nil {
		t.Fatal(err)
	}

	p := b.scanNow()
	b.want("One", "Two")
	if p.Added != 2 || p.Checked != 2 || p.Total != 2 || p.Running || p.FinishedAt == nil || p.Error != "" {
		t.Errorf("first scan: %+v", p)
	}
	id := b.id("One")
	if track, err := b.db.Track(t.Context(), id); err != nil || !track.AddedAt.Equal(old) {
		t.Errorf("an old file counts as added at %v, want %v (%v)", track.AddedAt, old, err)
	}

	if p := b.scanNow(); p.Added+p.Updated+p.Removed != 0 || p.Checked != 2 {
		t.Errorf("scan without changes: %+v", p)
	}

	audiotest.Tag(t, one, map[string]string{"TITLE": "Uno"})
	later := time.Now().Add(time.Second)
	if err := os.Chtimes(one, later, later); err != nil {
		t.Fatal(err)
	}
	if p := b.scanNow(); p.Updated != 1 || p.Added+p.Removed != 0 {
		t.Errorf("scan after a tag edit: %+v", p)
	}
	b.want("Two", "Uno")
	if b.id("Uno") != id {
		t.Error("the song has a new ID after a tag edit")
	}

	rename(t, one, filepath.Join(b.music, "Other", "renamed.wav"))
	if p := b.scanNow(); p.Updated != 1 || p.Added+p.Removed != 0 {
		t.Errorf("scan after a rename: %+v", p)
	}
	if b.id("Uno") != id {
		t.Error("the song has a new ID after a rename")
	}

	hidden := filepath.Join(filepath.Dir(b.music), "two.wav")
	rename(t, two, hidden)
	if p := b.scanNow(); p.Removed != 1 {
		t.Errorf("scan after a deletion: %+v", p)
	}
	b.want("Uno")
	rename(t, hidden, two)
	if p := b.scanNow(); p.Added != 1 {
		t.Errorf("scan after the file came back: %+v", p)
	}
	b.want("Two", "Uno")
}

func TestScanOpensOnlyChangedFiles(t *testing.T) {
	b := newBench(t)
	folder := b.add()
	b.song("Album/one.wav", "One")
	audiotest.File(t, filepath.Join(b.music, "Album/damaged.flac"), []byte("not music"))
	b.scanNow()
	b.want("One")
	for range 2 {
		plan, err := b.look(t.Context(), folder, folderRequest{whole: true}, nil, nil)
		if err != nil || len(plan.files) != 0 {
			t.Errorf("would open %v again, %v", plan.files, err)
		}
	}
	// A damaged file gets another chance when it changes.
	b.song("Album/damaged.flac.wav", "Unrelated")
	rename(t, filepath.Join(b.music, "Album/damaged.flac.wav"), filepath.Join(b.music, "Album/damaged.flac"))
	b.scanNow()
	b.want("One", "Unrelated")
}

// Clients load every picture again after this, so new songs alone must not cause it.
func TestPicturesAreNewOnlyAfterSongsChanged(t *testing.T) {
	b := newBench(t)
	reports := 0
	b.onPictures = func() { reports++ }
	b.add()
	path := b.song("Album/1.wav", "One")
	b.scanNow()
	b.song("Album/2.wav", "Two")
	b.scanNow()
	if reports != 0 {
		t.Fatalf("new songs caused %d reports", reports)
	}
	audiotest.Tag(t, path, map[string]string{"TITLE": "One, again"})
	b.scanNow()
	b.scanNow()
	if reports != 1 {
		t.Errorf("a changed song caused %d reports, want 1", reports)
	}
}

func TestLostShareKeepsTheLibrary(t *testing.T) {
	b := newBench(t)
	b.add()
	b.song("Album/one.wav", "One")
	b.scanNow()
	id := b.id("One")
	aside := b.music + "-aside"

	rename(t, b.music, aside)
	p := b.scanNow()
	b.want("One?")
	if p.Removed != 0 || !strings.Contains(p.Error, "Can't find "+b.music) || b.problem() != p.Error {
		t.Errorf("missing folder: %+v, problem %q", p, b.problem())
	}

	// The empty directory under a share that isn't mounted, with what a NAS may leave there.
	if err := os.MkdirAll(filepath.Join(b.music, "@eaDir", "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	p = b.scanNow()
	b.want("One?")
	if p.Removed != 0 || !strings.Contains(p.Error, "is empty") {
		t.Errorf("empty folder: %+v", p)
	}

	if err := os.RemoveAll(b.music); err != nil {
		t.Fatal(err)
	}
	rename(t, aside, b.music)
	if p := b.scanNow(); p.Error != "" || b.problem() != "" || p.Added+p.Updated+p.Removed != 0 {
		t.Errorf("folder that came back: %+v, problem %q", p, b.problem())
	}
	b.want("One")
	if b.id("One") != id {
		t.Error("the song has a new ID")
	}
}

func TestShareLostDuringTheScan(t *testing.T) {
	b := newBench(t)
	b.add()
	for _, name := range []string{"a", "b", "c"} {
		b.song(name+"/song.wav", strings.ToUpper(name))
	}
	b.scanNow()

	t.Run("unmounted", func(t *testing.T) {
		list := b.listDir
		defer func() { b.listDir = list }()
		b.listDir = func(dir string) ([]item, error) {
			if filepath.Base(dir) == "b" { // Now an empty directory is there instead.
				rename(t, b.music, b.music+"-aside")
				if err := os.Mkdir(b.music, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			return list(dir)
		}
		if p := b.scanNow(); p.Removed != 0 || !strings.Contains(p.Error, "disconnected") {
			t.Errorf("got %+v", p)
		}
		b.want("A?", "B?", "C?")
		if err := os.Remove(b.music); err != nil {
			t.Fatal(err)
		}
		rename(t, b.music+"-aside", b.music)
	})

	t.Run("one directory fails", func(t *testing.T) {
		list := b.listDir
		defer func() { b.listDir = list }()
		b.listDir = func(dir string) ([]item, error) {
			if filepath.Base(dir) == "b" {
				return nil, syscall.EACCES
			}
			return list(dir)
		}
		if err := os.RemoveAll(filepath.Join(b.music, "c")); err != nil {
			t.Fatal(err)
		}
		if p := b.scanNow(); p.Removed != 1 || p.Error != "" {
			t.Errorf("got %+v", p)
		}
		b.want("A", "B")
	})

	t.Run("no answer at all", func(t *testing.T) {
		b.listDir = func(string) ([]item, error) { return nil, syscall.EIO }
		if p := b.scanNow(); p.Removed != 0 || !strings.Contains(p.Error, "Can't read") {
			t.Errorf("got %+v", p)
		}
		b.want("A?", "B?")
	})
}

func TestProgressCountsUp(t *testing.T) {
	b := newBench(t)
	b.add()
	for _, name := range []string{"a", "b", "c"} {
		b.song("Album/"+name+".wav", name)
	}
	b.scanNow()
	if first := b.progress[0]; !first.Running || first.Total != 0 || first.StartedAt == nil {
		t.Errorf("begins with %+v", first)
	}
	checked := 0
	for i, p := range b.progress {
		if p.Checked < checked || p.Total != 0 && p.Checked > p.Total {
			t.Errorf("progress went from %d to %+v", checked, p)
		}
		if last := i == len(b.progress)-1; p.Running == last {
			t.Errorf("report %d of %d has running %v", i+1, len(b.progress), p.Running)
		}
		checked = p.Checked
	}
}

func TestOddNamesAndLinks(t *testing.T) {
	b := newBench(t)
	b.add()
	outside := filepath.Join(filepath.Dir(b.music), "outside")
	audiotest.Song(t, filepath.Join(outside, "Far/linked.wav"), map[string]string{"TITLE": "Linked"})
	audiotest.Song(t, filepath.Join(outside, "single.wav"), map[string]string{"TITLE": "Single"})
	b.song("...And Dots/dots.WAV", "Dots")
	b.song("Album/plain.wav", "Plain")
	for _, skipped := range []string{".hidden/x.wav", "@eaDir/x.wav", "#recycle/x.wav", "Album/._plain.wav", ".AppleDouble/x.wav"} {
		b.song(skipped, "Junk")
	}
	for link, target := range map[string]string{
		"link":            outside,
		"single.wav":      filepath.Join(outside, "single.wav"),
		"loop":            b.music,
		"Album/up":        filepath.Dir(b.music),
		"twice":           filepath.Join(b.music, "Album"),
		"twice.wav":       filepath.Join(b.music, "Album/plain.wav"),
		"nowhere":         "/no/such/place",
		"Album/plain.mp3": "/no/such/file.mp3",
	} {
		if err := os.Symlink(target, filepath.Join(b.music, link)); err != nil {
			t.Skipf("no symbolic links here: %v", err)
		}
	}
	// Two directories outside that lead to each other, and back into the music.
	for link, target := range map[string]string{"Far/back": outside, "Far/music": b.music} {
		if err := os.Symlink(target, filepath.Join(outside, link)); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"Dots", "Linked", "Plain", "Single", "Single"} // Through link, and by itself.
	// TagLib can't open names that aren't UTF-8, so this one is up to FFprobe.
	if _, err := exec.LookPath("ffprobe"); err == nil && runtime.GOOS == "linux" {
		rename(t, b.song("latin.wav", "Latin"), filepath.Join(b.music, "latin-\xe9/caf\xe9.wav"))
		want = slices.Insert(want, 1, "Latin")
	}
	b.scanNow()
	b.want(want...)
	if p := b.scanNow(); p.Added+p.Updated+p.Removed != 0 {
		t.Errorf("a second scan changed something: %+v", p)
	}
	b.want(want...)
}

// The watcher asks for a directory and the one above it at once when an album moves up. The order
// in which they are checked is random.
func TestMoveSeenInADirectoryAndItsParent(t *testing.T) {
	b := newBench(t)
	folder := b.add()
	b.song("Artist/Album/one.wav", "One")
	b.scanNow()
	id := b.id("One")
	at := []string{"Artist/Album", "Album"}
	for range 20 { // Enough to meet both orders.
		rename(t, filepath.Join(b.music, at[0]), filepath.Join(b.music, at[1]))
		at[0], at[1] = at[1], at[0]
		err := b.scan(t.Context(), request{folders: map[string]folderRequest{folder.ID: {
			directories: map[string]map[string]bool{"Artist": {"Album": true}, "": {"Album": true}},
		}}})
		if err != nil {
			t.Fatal(err)
		}
		b.want("One")
		if b.id("One") != id {
			t.Fatal("the song has a new ID after moving")
		}
	}
}

// Broken clocks give files dates that don't fit into nanoseconds.
func TestFilesFromTheFarFutureAreReadOnce(t *testing.T) {
	b := newBench(t)
	b.add()
	path := b.song("Album/one.wav", "One")
	// os.Chtimes can't set such dates either.
	if err := exec.Command("touch", "-t", "240001010000", path).Run(); err != nil {
		t.Skipf("can't set such a date: %v", err)
	}
	if info, err := os.Stat(path); err != nil || info.ModTime().UTC().Year() < 2399 {
		t.Skipf("the file system can't keep such a date: %v", err)
	}
	b.scanNow()
	if p := b.scanNow(); p.Checked != 1 || p.Updated != 0 {
		t.Errorf("a second scan gave %+v", p)
	}
}

func TestStopKeepsWhatWasFound(t *testing.T) {
	b := newBench(t)
	folder := b.add()
	for _, album := range []string{"a", "b", "c"} {
		for i := range batchFiles / 2 {
			// Copies of nothing much: a WAV without tags is quick to write.
			audiotest.File(t, filepath.Join(b.music, album, string(rune('a'+i%26))+strings.Repeat("x", i/26)+".wav"), audiotest.WAV(80))
		}
	}
	b.onProgress = func(p model.ScanProgress) {
		if p.Added > 0 {
			b.StopScan()
		}
	}
	b.start()
	b.request(wholeFolder(folder.ID))
	waitFor(t, func() bool { return b.Progress().FinishedAt != nil }, func() any { return b.Progress() })
	p := b.Progress()
	if p.Running || p.Error != "" || p.Added == 0 {
		t.Errorf("got %+v", p)
	}
	if n := len(b.titles()); n != p.Added || n != batchFiles {
		t.Errorf("%d songs, but %d were reported", n, p.Added)
	}
	state, err := scanSetting.Get(t.Context(), b.db)
	if err != nil || state.LastScan.IsZero() || len(state.Imported) != 0 {
		t.Errorf("state %+v, %v", state, err)
	}
}

func TestRequestsMerge(t *testing.T) {
	var r request
	if !r.empty() {
		t.Error("the zero request isn't empty")
	}
	dir := func(id, dir string, children ...string) request {
		names := map[string]bool{}
		for _, c := range children {
			names[c] = true
		}
		return request{folders: map[string]folderRequest{id: {directories: map[string]map[string]bool{dir: names}}}}
	}
	first := dir("1", "a", "x")
	r.add(first)
	r.add(dir("1", "a", "y"))
	r.add(dir("1", "b"))
	r.add(dir("2", ""))
	f, ok := r.folder("1")
	if !ok || f.whole || len(f.directories) != 2 || !maps.Equal(f.directories["a"], map[string]bool{"x": true, "y": true}) {
		t.Errorf("got %+v", r)
	}
	if len(first.folders["1"].directories["a"]) != 1 {
		t.Error("merging changed the request that was added")
	}
	if r.visible() {
		t.Error("a small update is shown as a scan")
	}
	r.add(wholeFolder("1"))
	r.add(dir("1", "c"))
	if f, _ := r.folder("1"); !f.whole || f.directories != nil {
		t.Errorf("got %+v", f)
	}
	r.add(request{everything: true})
	r.add(dir("3", ""))
	if f, ok := r.folder("9"); !ok || !f.whole || r.folders != nil {
		t.Errorf("got %+v", r)
	}
}

func TestScanDuringAScanJoinsIt(t *testing.T) {
	b := newBench(t)
	b.add()
	b.song("Album/one.wav", "One")
	entered, release := make(chan struct{}), make(chan struct{})
	list, scans := b.listDir, 0
	b.listDir = func(dir string) ([]item, error) {
		if dir == b.music {
			if scans++; scans == 1 {
				close(entered)
				<-release
			}
		}
		return list(dir)
	}
	b.start() // The first start is due for a scan.
	<-entered
	for range 5 {
		b.Scan()
	}
	b.mu.Lock()
	b.Service.mu.Lock()
	waiting := !b.pending.empty()
	b.Service.mu.Unlock()
	b.mu.Unlock()
	close(release)
	b.eventually("One")
	if waiting {
		t.Error("the same scan would run again")
	}
}

func TestFolders(t *testing.T) {
	b := newBench(t)
	b.start()
	b.song("Album/one.wav", "One")
	ctx := t.Context()

	file := filepath.Join(b.music, "Album/one.wav")
	inside := filepath.Join(b.data, "cache")
	link := filepath.Join(filepath.Dir(b.music), "link")
	if err := errors.Join(os.Mkdir(inside, 0o755), os.Symlink(b.data, link)); err != nil {
		t.Fatal(err)
	}
	for path, reason := range map[string]string{
		"music":              "full path",
		b.music + "-none":    "doesn't exist",
		file:                 "is a file",
		b.data:               "own data",
		inside:               "own data",
		filepath.Dir(b.data): "own data",
		link:                 "own data",
		"/dev":               "can't hold music",
		filepath.VolumeName(b.data) + string(filepath.Separator): "own data",
	} {
		if _, err := b.AddFolder(ctx, path, ""); !errors.Is(err, store.ErrInvalid) || !strings.Contains(err.Error(), reason) {
			t.Errorf("adding %s gave %v, want %q", path, err, reason)
		}
	}

	added, err := b.AddFolder(ctx, b.music, "")
	if err != nil || added.Name != "music" || !added.Available || added.Problem != "" {
		t.Fatalf("got %+v, %v", added, err)
	}
	b.eventually("One")
	alias := filepath.Join(filepath.Dir(b.music), "alias")
	if err := os.Symlink(filepath.Join(b.music, "Album"), alias); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{b.music, filepath.Dir(file), alias} {
		if _, err := b.AddFolder(ctx, path, ""); !errors.Is(err, store.ErrInvalid) || !strings.Contains(err.Error(), "overlaps") {
			t.Errorf("adding %s gave %v", path, err)
		}
	}

	id := b.id("One")
	moved := b.music + "-moved"
	rename(t, b.music, moved)
	if _, err := b.UpdateFolder(ctx, added.ID, moved, "Songs"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return b.problem() == "" }, func() any { return b.problem() })
	b.eventually("One")
	if folders, err := b.Folders(ctx); err != nil || folders[0].Name != "Songs" || folders[0].TrackCount != 1 || b.id("One") != id {
		t.Errorf("after moving: %+v, %v", folders, err)
	}

	if err := b.RemoveFolder(ctx, added.ID); err != nil {
		t.Fatal(err)
	}
	b.want()
	if err := b.RemoveFolder(ctx, added.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("removing it again gave %v", err)
	}
	if _, err := os.Stat(filepath.Join(moved, "Album/one.wav")); err != nil {
		t.Errorf("the file is gone: %v", err)
	}
	if state, err := scanSetting.Get(ctx, b.db); err != nil || len(state.Removing)+len(state.Imported) != 0 {
		t.Errorf("leftover state %+v, %v", state, err)
	}
}

func TestRemovalFinishesAfterARestart(t *testing.T) {
	b := newBench(t)
	folder := b.add()
	b.song("Album/one.wav", "One")
	b.scanNow()
	if err := b.updateState(t.Context(), func(s *scanState) { s.Removing = []string{folder.ID} }); err != nil {
		t.Fatal(err)
	}
	if folders, err := b.Folders(t.Context()); err != nil || len(folders) != 0 {
		t.Errorf("a folder that is being removed is listed: %+v, %v", folders, err)
	}
	b.restart()
	b.start()
	b.eventually()
}

func TestRemoveInterruptsAScan(t *testing.T) {
	b := newBench(t)
	folder := b.add()
	b.song("Album/one.wav", "One")
	entered := make(chan struct{})
	var once sync.Once
	list := b.listDir
	b.listDir = func(dir string) ([]item, error) {
		once.Do(func() { close(entered); time.Sleep(100 * time.Millisecond) })
		return list(dir)
	}
	b.start()
	<-entered
	if err := b.RemoveFolder(t.Context(), folder.ID); err != nil {
		t.Fatal(err)
	}
	b.want()
}

func TestSeeding(t *testing.T) {
	b := newBench(t)
	later := filepath.Join(filepath.Dir(b.music), "later") // A share that isn't mounted yet.
	paths := func() []string {
		folders, err := b.Folders(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, f := range folders {
			out = append(out, f.Path)
		}
		return out
	}
	b.restart(b.music, later, filepath.Join(b.music, "Album"), b.data)
	if got := paths(); !slices.Equal(got, []string{b.music, later}) {
		t.Errorf("first start added %q", got)
	}
	stop := b.start()
	folders, err := b.Folders(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range folders {
		if err := b.RemoveFolder(t.Context(), f.ID); err != nil {
			t.Fatal(err)
		}
	}
	stop()
	b.restart(b.music)
	if got := paths(); len(got) != 0 {
		t.Errorf("a later start added %q again", got)
	}
}

func TestRunEndsWaitingCalls(t *testing.T) {
	b := newBench(t)
	folder := b.add()
	b.start()()
	if err := b.RemoveFolder(t.Context(), folder.ID); !errors.Is(err, errClosed) {
		t.Errorf("got %v", err)
	}
}

func TestBrowse(t *testing.T) {
	b := newBench(t)
	base := filepath.Dir(b.music)
	for _, dir := range []string{"music/Zed", "music/alpha", "music/.hidden", "music/@eaDir"} {
		if err := os.MkdirAll(filepath.Join(base, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	b.song("song.wav", "Song")
	names := func(path string) []string {
		list, err := b.Browse(t.Context(), path)
		if err != nil {
			t.Fatalf("browse %s: %v", path, err)
		}
		if path != "" && path != "/" && (list.Parent == nil || *list.Parent != filepath.Dir(path)) {
			t.Errorf("wrong parent of %s: %v", path, list.Parent)
		}
		out := []string{}
		for _, d := range list.Directories {
			out = append(out, d.Name)
		}
		return out
	}
	if got := names(b.music); !slices.Equal(got, []string{"alpha", "Zed"}) {
		t.Errorf("got %q", got)
	}
	if got := names(base); !slices.Equal(got, []string{"music"}) {
		t.Errorf("got %q, which should leave out yamusi's data", got)
	}
	if got := names(""); slices.Contains(got, "proc") || len(got) == 0 {
		t.Errorf("the top has %q", got)
	}
	for _, path := range []string{"relative", b.data, "/proc/1", filepath.Join(b.music, "song.wav"), filepath.Join(b.music, "none")} {
		if _, err := b.Browse(t.Context(), path); !errors.Is(err, store.ErrInvalid) {
			t.Errorf("browsing %s gave %v", path, err)
		}
	}
	for link, target := range map[string]string{"data": b.data, "system": "/dev", "zed": filepath.Join(b.music, "Zed")} {
		link = filepath.Join(b.music, link)
		if err := os.Symlink(target, link); err != nil {
			t.Skipf("no symbolic links here: %v", err)
		}
		if _, err := b.Browse(t.Context(), link); (err != nil) != (target == b.data || target == "/dev") {
			t.Errorf("browsing a link to %s gave %v", target, err)
		}
	}
	if got := names(b.music); !slices.Equal(got, []string{"alpha", "Zed", "zed"}) {
		t.Errorf("got %q, which should leave out links to what is off limits", got)
	}
}
