package backup

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/playlist"
	"github.com/ethanpil/yamusi/internal/store"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// home is an installation of yamusi.
type home struct {
	*Service
	t       *testing.T
	refused error // of music folders
	reloads int
	notes   *notes
}

func newHome(t *testing.T) *home {
	t.Helper()
	dir := t.TempDir()
	log := slog.New(slog.NewTextHandler(t.Output(), nil))
	db, err := store.Open(t.Context(), filepath.Join(dir, "yamusi.db"), store.WithLog(log))
	must(t, err)
	t.Cleanup(func() { _ = db.Close() })
	h := &home{t: t, notes: &notes{files: map[string]string{}}}
	reload := func() { h.reloads++ }
	h.Service = New(Options{
		Store: db, Dir: filepath.Join(dir, "backups"), Version: "test", Log: log,
		FindSongs: playlist.New(playlist.Options{Store: db}).FindSongs,
		Parts: []Part{
			Settings(db, reload),
			Folders(db, func(ctx context.Context, path, name string) error {
				if h.refused != nil {
					return h.refused
				}
				_, err := db.AddMusicFolder(ctx, path, name)
				return err
			}),
			Receivers(db, reload), Groups(db, reload), Library(db, reload), h.notes,
		},
	})
	return h
}

// song is a file. Its size and tags are always the same.
func song(path, title string) store.AudioFile {
	return store.AudioFile{
		Path: path, Size: int64(1000 + len(title)), ModTime: time.Unix(1, 0), Title: title, Artist: "Paper Moons", Album: "Numbers",
		Genres: []string{"Jazz"}, Duration: 200, Format: "flac",
	}
}

// add adds a music folder, or more songs to one that is there.
func (h *home) add(folder string, files ...store.AudioFile) {
	h.t.Helper()
	folders, err := h.Store.MusicFolders(h.t.Context())
	must(h.t, err)
	i := slices.IndexFunc(folders, func(f model.MusicFolder) bool { return f.Path == folder })
	if i < 0 {
		added, err := h.Store.AddMusicFolder(h.t.Context(), folder, "Music")
		must(h.t, err)
		folders, i = append(folders, added), len(folders)
	}
	_, err = h.Store.SaveTracks(h.t.Context(), folders[i].ID, files)
	must(h.t, err)
}

func (h *home) id(path string) string {
	h.t.Helper()
	id, err := h.Store.TrackIDByPath(h.t.Context(), path)
	must(h.t, err)
	return id
}

// titles are the songs of a playlist. Missing ones have a "?".
func (h *home) titles(playlistID string) string {
	h.t.Helper()
	page, err := h.Store.PlaylistPage(h.t.Context(), playlistID, store.Range{Limit: 100})
	must(h.t, err)
	var titles []string
	for _, e := range page.Items {
		title := e.Track.Title
		if e.Track.Missing {
			title += "?"
		}
		titles = append(titles, title)
	}
	return strings.Join(titles, " ")
}

func (h *home) backup() *File {
	h.t.Helper()
	file, err := h.Create(h.t.Context())
	must(h.t, err)
	h.t.Cleanup(func() { _ = file.Close() })
	return file
}

func (h *home) restore(file *os.File) model.RestoreResult {
	h.t.Helper()
	result, err := h.Restore(h.t.Context(), file)
	must(h.t, err)
	return result
}

// notes is a part with items and files, like schedules and announcements.
type notes struct {
	items    []model.PlayItem
	files    map[string]string
	found    []bool
	fail     error
	finished []bool
}

func (*notes) Name() string { return "notes" }

func (n *notes) Export(ctx context.Context, out Out) error {
	items := []Item{}
	for _, item := range n.items {
		saved, err := out.Item(ctx, item)
		if err != nil {
			return err
		}
		items = append(items, saved)
	}
	for name, content := range n.files {
		if err := out.File(name, strings.NewReader(content)); err != nil {
			return err
		}
	}
	return out.JSON(items)
}

func (n *notes) Prepare(_ context.Context, in In) (Restore, error) {
	var saved []Item
	if err := in.JSON(&saved); err != nil {
		return Restore{}, err
	}
	var items []model.PlayItem
	n.found = nil
	for _, item := range saved {
		local, found := in.Item(item)
		items, n.found = append(items, local), append(n.found, found)
	}
	files := map[string]string{}
	for _, name := range in.Files() {
		content, size, err := in.File(name)
		if err != nil {
			return Restore{}, err
		}
		data, err := io.ReadAll(content)
		if err != nil {
			return Restore{}, err
		}
		if files[name] = string(data); int64(len(data)) != size {
			return Restore{}, errors.New("wrong size")
		}
	}
	return Restore{
		Apply: func(context.Context, *store.Tx) error {
			if n.fail == nil {
				n.items, n.files = items, files
			}
			return n.fail
		},
		Finish: func(ok bool) { n.finished = append(n.finished, ok) },
	}, nil
}

func (h *home) receiver(id string) {
	h.t.Helper()
	must(h.t, h.Store.SaveReport(h.t.Context(), store.ReceiverReport{
		ID: id, Model: "RX-A6A", Host: "192.0.2.5", Firmware: "1.0", Features: `{"zone":[]}`, Zones: []store.ZoneReport{{Key: "main", Name: "Main"}, {Key: "zone2", Name: "Zone2"}},
	}))
}

// Everything survives a move to another computer with other IDs, paths, and file names.
func TestRestoreElsewhere(t *testing.T) {
	ctx := t.Context()
	old := newHome(t)
	old.add("/music", song("a/One.flac", "One"), song("a/Two.flac", "Two"), song("a/Three.flac", "Three"), song("a/Four.flac", "Four"))
	one, two, three, four := old.id("/music/a/One.flac"), old.id("/music/a/Two.flac"), old.id("/music/a/Three.flac"), old.id("/music/a/Four.flac")
	first, err := old.Store.CreatePlaylist(ctx, "Gone", nil)
	must(t, err)
	evening, err := old.Store.CreatePlaylist(ctx, "Evening", []string{three, one, two, one, four})
	must(t, err)
	must(t, old.Store.DeletePlaylist(ctx, first))
	must(t, old.Store.SetFavorite(ctx, two, true))
	must(t, old.Store.SetFavorite(ctx, four, true))
	must(t, old.Store.RecordPlay(ctx, one))
	must(t, old.Store.RecordPlay(ctx, one))
	must(t, old.Store.RecordPlay(ctx, four))
	must(t, store.GeneralSettings.Set(ctx, old.Store, model.Settings{ScanEvery: "weekly", RadioSearch: false}))
	old.receiver("00a0de0000aa")
	must(t, old.Store.UpdateReceiver(ctx, "00a0de0000aa", "Den", "TV room"))
	must(t, old.Store.UpdateZone(ctx, "00a0de0000aa.main", store.ZoneSettings{Name: "Sofa", MaxVolume: 60, AnnounceVolume: 25, DoNotDisturb: true}))
	group, err := old.Store.CreateGroup(ctx, model.Group{Name: "All", Icon: "Party", ZoneIDs: []string{"00a0de0000aa.zone2", "00a0de0000aa.main"}})
	must(t, err)
	track, err := old.Store.Track(ctx, one)
	must(t, err)
	old.notes.items = []model.PlayItem{
		{Kind: "track", ID: two}, {Kind: "album", ID: track.AlbumID, StartTrackID: three, Shuffle: true}, {Kind: "artist", ID: track.ArtistID},
		{Kind: "folder", ID: track.FolderID}, {Kind: "playlist", ID: evening}, {Kind: "input", ID: "hdmi1"}, {Kind: "track", ID: four}, {Kind: "album", ID: "999"},
	}
	old.notes.files["hello.mp3"] = "ding dong"
	file := old.backup()

	// Here, other songs came first, one has another name, one was converted, and one isn't there yet.
	here := newHome(t)
	here.refused = store.ErrInvalid
	other := song("b/Two (live).flac", "Something else")
	converted := song("a/Two.mp3", "Two")
	converted.Size, converted.Format, converted.Duration = 77, "mp3", 201
	here.add("/nas/songs", other, song("a/Three.flac", "Three"), converted, song("z/1.flac", "One"))
	_, err = here.Store.CreatePlaylist(ctx, "Will go", nil)
	must(t, err)
	here.receiver("00a0de0000bb")
	result := here.restore(file.File)

	want := []string{
		"Yamusi can't use the music folder /music. Add its new place in the settings.",
		"1 song isn't in the library. It comes back when a scan finds it.",
	}
	slices.Sort(want)
	slices.Sort(result.Warnings)
	if !slices.Equal(result.Warnings, want) {
		t.Errorf("warnings %q", result.Warnings)
	}
	lists, err := here.Store.PlaylistNames(ctx)
	must(t, err)
	if got := here.titles(evening); got != "Three One Two One Four?" || !slices.Equal(lists, []string{"Evening"}) {
		t.Errorf("playlists %q with %q", lists, got)
	}
	settings, err := store.GeneralSettings.Get(ctx, here.Store)
	if err != nil || settings.ScanEvery != "weekly" || settings.RadioSearch {
		t.Errorf("settings %+v, %v", settings, err)
	}
	receivers, err := here.Store.Receivers(ctx)
	must(t, err)
	if len(receivers) != 2 || receivers[0].ID != "00a0de0000aa" || receivers[0].Name != "Den" || receivers[0].Icon != "TV room" ||
		receivers[0].Zones[0].Name != "Sofa" || receivers[0].Zones[0].MaxVolume != 60 || !receivers[0].Zones[0].DoNotDisturb {
		t.Errorf("receivers %+v", receivers)
	}
	groups, err := here.Store.Groups(ctx)
	if err != nil || len(groups) != 1 || !reflect.DeepEqual(groups[0], group) {
		t.Errorf("groups %+v, %v", groups, err)
	}
	local, err := here.Store.Track(ctx, here.id("/nas/songs/a/Two.mp3"))
	must(t, err)
	three = here.id("/nas/songs/a/Three.flac")
	inA, err := here.Store.Track(ctx, three)
	must(t, err)
	if want := []model.PlayItem{
		{Kind: "track", ID: local.ID}, {Kind: "album", ID: inA.AlbumID, StartTrackID: three, Shuffle: true}, {Kind: "artist", ID: local.ArtistID},
		{Kind: "folder", ID: inA.FolderID}, {Kind: "playlist", ID: evening}, {Kind: "input", ID: "hdmi1"}, {Kind: "track", ID: missingID}, {Kind: "album", ID: missingID},
	}; !reflect.DeepEqual(here.notes.items, want) {
		t.Errorf("items\n%+v, want\n%+v", here.notes.items, want)
	}
	if !reflect.DeepEqual(here.notes.files, old.notes.files) || !slices.Equal(here.notes.finished, []bool{true}) {
		t.Errorf("files %v, finished %v", here.notes.files, here.notes.finished)
	}

	// Another backup before the scan still knows the missing song.
	again := here.backup()
	third := newHome(t)
	third.restore(again.File)
	if got := third.titles(evening); got != "Three? One? Two? One? Four?" {
		t.Errorf("without any music: %q", got)
	}

	// Songs that appear later get their places, favorites, and plays.
	for _, h := range []*home{here, third} {
		h.add("/late", song("Four.flac", "Four"))
		four := h.id("/late/Four.flac")
		if got := h.titles(evening); !strings.HasSuffix(got, " Four") {
			t.Errorf("after a scan: %q", got)
		}
		favorites, err := h.Store.Favorites(ctx, store.Range{Limit: 9})
		must(t, err)
		if !slices.ContainsFunc(favorites.Items, func(t model.Track) bool { return t.ID == four }) {
			t.Errorf("favorites %+v", favorites.Items)
		}
		played, err := h.Store.RecentlyPlayed(ctx, store.Range{Limit: 9})
		must(t, err)
		if len(played.Items) == 0 || played.Items[0].ID != four {
			t.Errorf("played %+v", played.Items)
		}
	}
	played, err := here.Store.MostPlayed(ctx, store.Range{Limit: 1})
	must(t, err)
	if played.Items[0].Title != "One" {
		t.Errorf("most played: %+v", played.Items)
	}
}

// The copy from before a restore leads back.
func TestCopies(t *testing.T) {
	ctx := t.Context()
	h := newHome(t)
	h.add("/music", song("One.flac", "One"))
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.Local)
	h.now = func() time.Time { return now }
	empty := h.backup()
	list, err := h.Store.CreatePlaylist(ctx, "Evening", []string{h.id("/music/One.flac")})
	must(t, err)
	must(t, h.Store.SetFavorite(ctx, h.id("/music/One.flac"), true))
	result := h.restore(empty.File)
	if names, _ := h.Store.PlaylistNames(ctx); len(names) != 0 || result.Copy != "before-restore-20260501-120000.zip" || len(result.Warnings) != 0 {
		t.Errorf("left %q, result %+v", names, result)
	}
	before, err := h.Copy(result.Copy)
	must(t, err)
	h.restore(before)
	must(t, before.Close())
	track, err := h.Store.Track(ctx, h.id("/music/One.flac"))
	if got := h.titles(list); got != "One" || err != nil || !track.Favorite {
		t.Errorf("back again: %q, %+v, %v", got, track, err)
	}

	for range maxCopies + 2 {
		h.restore(empty.File)
	}
	copies, err := h.Copies()
	must(t, err)
	if len(copies) != maxCopies || copies[0].Size == 0 {
		t.Errorf("copies %+v", copies)
	}
	for _, name := range []string{"../yamusi.db", "before-restore-1.zip", "..", "before-restore-../../yamusi.db.zip"} {
		if _, err := h.Copy(name); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("%s: %v", name, err)
		}
	}
	must(t, os.WriteFile(filepath.Join(h.Dir, ".new-crash"), nil, 0o600))
	h.Tidy()
	if left, _ := filepath.Glob(filepath.Join(h.Dir, ".new-crash")); len(left) > 0 {
		t.Errorf("left %q", left)
	}
}

// If one part fails, all others stay as they are.
func TestRestoreIsAllOrNothing(t *testing.T) {
	h := newHome(t)
	file := h.backup()
	list, err := h.Store.CreatePlaylist(t.Context(), "Evening", nil)
	must(t, err)
	h.notes.fail = errors.New("no")
	if _, err := h.Restore(t.Context(), file.File); !errors.Is(err, h.notes.fail) {
		t.Fatal(err)
	}
	if _, err := h.Store.Playlist(t.Context(), list); err != nil || h.reloads != 0 || !slices.Equal(h.notes.finished, []bool{false}) {
		t.Errorf("playlist: %v, %d reloads, finished %v", err, h.reloads, h.notes.finished)
	}
	h.restoring.Lock()
	if _, err := h.Restore(t.Context(), file.File); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("two restores at once: %v", err)
	}
}

type entry struct{ name, content string }

const goodManifest = `{"format":"yamusi-backup","version":1,"createdAt":"2026-01-02T03:04:05Z","parts":["library"]}`

func (h *home) zip(entries ...entry) *os.File {
	h.t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, e := range entries {
		out, err := w.Create(e.name)
		must(h.t, err)
		_, err = io.WriteString(out, e.content)
		must(h.t, err)
	}
	must(h.t, w.Close())
	return h.file(b.Bytes())
}

func (h *home) file(content []byte) *os.File {
	h.t.Helper()
	file, err := os.CreateTemp(h.t.TempDir(), "*.zip")
	must(h.t, err)
	h.t.Cleanup(func() { _ = file.Close() })
	_, err = file.Write(content)
	must(h.t, err)
	return file
}

func TestHostileBackups(t *testing.T) {
	const (
		damaged = "this backup is damaged. Choose another file"
		other   = "this isn't a yamusi backup. Choose another file"
		newer   = "this backup is from a newer yamusi. Update yamusi first"
		large   = "this backup is too large. Choose another file"
	)
	const (
		at   = "2026-01-02T03:04:05Z"
		late = "9999-12-31T23:59:59-23:00" // The year 10000 in UTC, which JSON doesn't have.
	)
	h := newHome(t)
	h.add("/music", song("One.flac", "One"))
	list, err := h.Store.CreatePlaylist(t.Context(), "Evening", nil)
	must(t, err)
	must(t, h.Store.SetFavorite(t.Context(), h.id("/music/One.flac"), true))
	good, err := io.ReadAll(h.backup())
	must(t, err)
	manifest, library := entry{"manifest.json", goodManifest}, entry{"library.json", `{}`}
	with := func(part, content string) *os.File {
		return h.zip(entry{"manifest.json", strings.ReplaceAll(goodManifest, "library", part)}, entry{part + ".json", content})
	}
	song := `{"musicFolder":"/m","path":"a","title":"a","artist":"","album":"","duration":1,"content":"AAAAAAAAAAAAAAAAAAAAAA=="}`
	flipped := bytes.Clone(good)
	i := bytes.Index(flipped, []byte("library.json")) + len("library.json") + 20
	flipped[i] ^= 0xff
	withSong := func(library string) *os.File {
		return h.zip(manifest, entry{"library.json", library}, entry{"songs.json", "[" + song + "]"})
	}
	receiver := func(host, zone string) *os.File {
		return with("receivers", `[{"id":"00a0de0000aa","host":"`+host+`","addedAt":"`+at+`","zones":[{"key":"`+zone+`","maxVolume":50,"announceVolume":50}]}]`)
	}
	for name, tt := range map[string]struct {
		file *os.File
		want string
	}{
		"empty":            {h.file(nil), other},
		"text":             {h.file([]byte(strings.Repeat("hello", 100))), other},
		"another zip":      {h.zip(entry{"index.html", "hi"}), damaged},
		"another manifest": {h.zip(entry{"manifest.json", `{"name":"app"}`}), other},
		"no manifest":      {h.zip(library), other},
		"newer":            {h.zip(entry{"manifest.json", strings.Replace(goodManifest, "1", "2", 1)}, library), newer},
		"without version":  {h.zip(entry{"manifest.json", strings.Replace(goodManifest, "1", "0", 1)}, library), damaged},
		"half":             {h.file(good[:len(good)/2]), other},
		"cut start":        {h.file(good[10:]), damaged},
		"flipped":          {h.file(flipped), damaged},
		"way out":          {h.zip(manifest, library, entry{"notes/../../yamusi.db", ""}), damaged},
		"full path":        {h.zip(manifest, library, entry{"/etc/passwd", ""}), damaged},
		"backslashes":      {h.zip(manifest, library, entry{`notes\..\x`, ""}), damaged},
		"twice":            {h.zip(manifest, library, library), damaged},
		"part is missing":  {h.zip(manifest), damaged},
		"bomb":             {h.zip(manifest, entry{"library.json", strings.Repeat(" ", maxJSON+1)}), large},
		"not JSON":         {with("library", "{"), damaged},
		"more JSON":        {with("library", "{} {}"), damaged},
		"unknown song":     {with("library", `{"favorites":[{"song":0}]}`), damaged},
		"negative song":    {withSong(`{"favorites":[{"song":-1}]}`), damaged},
		"incomplete song":  {h.zip(manifest, library, entry{"songs.json", "[{}]"}), damaged},
		"ID of a playlist": {with("library", `{"playlists":[{"id":"favorites","name":"x"}]}`), damaged},
		"same playlists":   {with("library", `{"playlists":[{"id":"5","name":"x","createdAt":"`+at+`","updatedAt":"`+at+`"},{"id":"5","name":"y"}]}`), damaged},
		"scan interval":    {with("settings", `{"scanEvery":"always"}`), damaged},
		"group ID":         {with("groups", `[{"id":"../x","name":"x"}]`), damaged},
		"icon":             {with("groups", `[{"id":"x","name":"x","icon":"<svg>"}]`), damaged},
		"host with a path": {receiver("192.0.2.1/x?", "main"), damaged},
		"host name":        {receiver("router.example", "main"), damaged},
		"zone":             {receiver("192.0.2.1", "attic"), damaged},
		"late backup":      {h.zip(entry{"manifest.json", strings.Replace(goodManifest, at, late, 1)}, library), damaged},
		"late playlist":    {with("library", `{"playlists":[{"id":"5","name":"x","createdAt":"`+at+`","updatedAt":"`+late+`"}]}`), damaged},
		"late favorite":    {withSong(`{"favorites":[{"song":0,"addedAt":"` + late + `"}]}`), damaged},
		"late play":        {withSong(`{"plays":[{"song":0,"count":1,"lastPlayedAt":"` + late + `"}]}`), damaged},
		"late receiver":    {with("receivers", `[{"id":"00a0de0000aa","host":"192.0.2.1","addedAt":"`+late+`"}]`), damaged},
		"no time":          {withSong(`{"favorites":[{"song":0}]}`), damaged},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := h.Restore(t.Context(), tt.file)
			if !errors.Is(err, store.ErrInvalid) || !strings.HasSuffix(err.Error(), ": "+tt.want) {
				t.Errorf("got %v, want %q", err, tt.want)
			}
		})
	}
	if _, err := h.Store.Playlist(t.Context(), list); err != nil {
		t.Errorf("a bad backup changed something: %v", err)
	}
	if copies, _ := h.Copies(); len(copies) > 0 {
		t.Errorf("copies %+v", copies)
	}

	// Parts that yamusi doesn't know, and those that are missing, change nothing.
	result := h.restore(h.zip(entry{"manifest.json", strings.Replace(goodManifest, "library", "lamps", 1)}, entry{"lamps.json", "[]"}))
	if len(result.Warnings) != 1 {
		t.Errorf("warnings %q", result.Warnings)
	}
	if _, err := h.Store.Playlist(t.Context(), list); err != nil {
		t.Error(err)
	}
}

func TestLinkInABackup(t *testing.T) {
	h := newHome(t)
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for name, content := range map[string]string{"manifest.json": goodManifest, "library.json": "{}", "notes/a.mp3": "/etc/passwd"} {
		header := &zip.FileHeader{Name: name}
		if name == "notes/a.mp3" {
			header.SetMode(os.ModeSymlink | 0o777)
		}
		out, err := w.CreateHeader(header)
		must(t, err)
		_, err = io.WriteString(out, content)
		must(t, err)
	}
	must(t, w.Close())
	if _, err := h.Restore(t.Context(), h.file(b.Bytes())); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("got %v", err)
	}
}

// A few kilobytes can unpack to millions of values, and each needs a lot of memory.
func TestBombsOfValues(t *testing.T) {
	h := newHome(t)
	for part, content := range map[string]string{
		"library": `{"playlists":[` + strings.Repeat("0,", 4_000_000) + `0]}`,
		"groups":  "[" + strings.Repeat("{},", 4_000_000) + "{}]",
	} {
		file := h.zip(entry{"manifest.json", strings.ReplaceAll(goodManifest, "library", part)}, entry{part + ".json", content})
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, err := h.Restore(t.Context(), file)
		runtime.ReadMemStats(&after)
		if used := (after.TotalAlloc - before.TotalAlloc) >> 20; !errors.Is(err, store.ErrInvalid) || used > 200 {
			t.Errorf("%s: %v, and it needed %d MB", part, err, used)
		}
	}
	var list longList[int]
	if err := json.Unmarshal([]byte("["+strings.Repeat("1,", maxSongs)+"1]"), &list); err == nil {
		t.Errorf("a list with %d entries", len(list))
	}
}

// A file can claim any size. Nothing may give more bytes than that, or fewer.
func TestLyingSizes(t *testing.T) {
	h := newHome(t)
	h.notes.files["a.mp3"] = strings.Repeat("x", 5000)
	content, err := io.ReadAll(h.backup())
	must(t, err)
	// The size in the list of files is 24 bytes after its signature.
	name := bytes.LastIndex(content, []byte("notes/a.mp3"))
	size := name - 46 + 24
	for _, claim := range []byte{0x01, 0xff} {
		lie := bytes.Clone(content)
		copy(lie[size:], []byte{0x00, claim, 0, 0})
		if _, err := h.Restore(t.Context(), h.file(lie)); !errors.Is(err, store.ErrInvalid) {
			t.Errorf("claim %x: %v", claim, err)
		}
	}
}

// Secrets must never get into a backup, whatever part has them.
func TestNoSecrets(t *testing.T) {
	ctx := t.Context()
	h := newHome(t)
	must(t, store.Setting[string]{Key: "auth.password"}.Set(ctx, h.Store, "SECRET-1"))
	must(t, store.Setting[string]{Key: "media.secret"}.Set(ctx, h.Store, "SECRET-2"))
	login, _, err := h.Store.CreateLogin(ctx, time.Hour)
	must(t, err)
	file := h.backup()
	info, err := file.Stat()
	must(t, err)
	content, err := zip.NewReader(file, info.Size())
	must(t, err)
	for _, f := range content.File {
		r, err := f.Open()
		must(t, err)
		data, err := io.ReadAll(r)
		must(t, err)
		if strings.Contains(string(data), "SECRET") || strings.Contains(string(data), login) {
			t.Errorf("%s has a secret", f.Name)
		}
		if strings.HasSuffix(f.Name, ".json") && !json.Valid(data) {
			t.Errorf("%s isn't JSON", f.Name)
		}
	}
	if mode := info.Mode().Perm(); mode&0o077 != 0 {
		t.Errorf("others can read it: %v", mode)
	}
}

// A receiver test and a restore can't happen at the same time.
func TestHold(t *testing.T) {
	h := newHome(t)
	file := h.backup()
	held, busy := 0, errors.New("a receiver test is running")
	h.Hold = func() (func(), error) { return nil, busy }
	if _, err := h.Restore(t.Context(), file.File); !errors.Is(err, busy) {
		t.Errorf("got %v", err)
	}
	if copies, err := h.Copies(); err != nil || len(copies) > 0 {
		t.Errorf("copies %+v, %v", copies, err)
	}
	h.Hold = func() (func(), error) {
		held++
		return func() { held-- }, nil
	}
	h.restore(file.File)
	if held != 0 {
		t.Error("it wasn't released")
	}
}

// The path of the data directory can have characters that mean something in patterns.
func TestTidy(t *testing.T) {
	h := newHome(t)
	h.Dir = filepath.Join(t.TempDir(), "[music]")
	h.Tidy() // There is no directory yet.
	must(t, os.Mkdir(h.Dir, 0o700))
	for _, name := range []string{draftPrefix + "123", copyPrefix + "20260102-030405.zip"} {
		must(t, os.WriteFile(filepath.Join(h.Dir, name), nil, 0o600))
	}
	h.Tidy()
	entries, err := os.ReadDir(h.Dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != copyPrefix+"20260102-030405.zip" {
		t.Errorf("left %v, %v", entries, err)
	}
}

func TestWarningsKeepHebrewNamesTogether(t *testing.T) {
	const name = "\u05e1\u05dc\u05d5\u05df 2" // Salon 2.
	i := &in{}
	var got []string
	i.warn = func(text string) { got = append(got, text) }
	WarnZones(i, []string{name})
	WarnMusic(i, name)
	for _, text := range got {
		if !strings.Contains(text, "\u2068"+name+"\u2069") {
			t.Errorf("got %q", text)
		}
	}
}
