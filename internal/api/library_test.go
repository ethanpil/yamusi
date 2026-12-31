package api

import (
	"encoding/json"
	"fmt"
	"image/color"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ethanpil/yamusi/internal/library"
	"github.com/ethanpil/yamusi/internal/library/artwork"
	"github.com/ethanpil/yamusi/internal/library/audiotest"
	"github.com/ethanpil/yamusi/internal/library/tags"
	"github.com/ethanpil/yamusi/internal/model"
)

// libraryHarness is the API with a scanner that runs, and a directory for music.
type libraryHarness struct {
	*harness
	music string
}

func newLibraryHarness(t *testing.T) *libraryHarness {
	t.Helper()
	var scanner *library.Service
	base := newHarnessWith(t, func(h *harness) []Feature {
		reader := tags.NewReader("ffprobe", slog.New(slog.DiscardHandler))
		pictures := artwork.New(artwork.Options{Store: h.store, Reader: reader, Dir: t.TempDir()})
		var err error
		scanner, err = library.New(t.Context(), library.Options{
			Store: h.store, Reader: reader, DataDir: filepath.Dir(h.path),
			OnProgress: h.hub.Scan, OnPictures: pictures.Renew, OnChanged: pictures.Invalidate,
		})
		if err != nil {
			t.Fatal(err)
		}
		return []Feature{
			Library(LibraryServices{Store: h.store, Library: scanner, Artwork: pictures, Hub: h.hub}),
			Search(SearchServices{Store: h.store, Artwork: pictures}),
		}
	})
	h := &libraryHarness{base, t.TempDir()}
	done := make(chan struct{})
	go func() {
		defer close(done)
		scanner.Run(t.Context())
	}()
	t.Cleanup(func() { <-done }) // The context of a test ends before its cleanups run.
	return h
}

// path returns the address of a library route.
func path(format string, args ...any) string {
	return "/api/v1/library/" + fmt.Sprintf(format, args...)
}

func fetch[T any](h *libraryHarness, address string) T {
	h.t.Helper()
	return decode[T](h.t, h.want(200, h.do("GET", address, "")))
}

func (h *libraryHarness) song(rel, artist, album, title, genre string) string {
	h.t.Helper()
	file := filepath.Join(h.music, rel)
	audiotest.Song(h.t, file, map[string]string{
		"TITLE": title, "ARTIST": artist, "ALBUM": album, "GENRE": genre, "TRACKNUMBER": title[len(title)-1:],
	})
	return file
}

// addMusic adds the music directory as a source and waits until its songs are there.
func (h *libraryHarness) addMusic(songs int) Source {
	h.t.Helper()
	input, err := json.Marshal(SourceInput{Path: h.music, Name: "Shelf"})
	if err != nil {
		h.t.Fatal(err)
	}
	source := decode[Source](h.t, h.want(201, h.do("POST", path("sources"), string(input))))
	h.wait("the songs", func() bool { return fetch[model.Page[model.Track]](h, path("tracks")).Total == songs })
	return source
}

func (h *libraryHarness) wait(what string, ready func() bool) {
	h.t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !ready(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			h.t.Fatalf("waited too long for %s", what)
		}
	}
}

func names[T any](items []T, name func(T) string) string {
	var all []string
	for _, item := range items {
		all = append(all, name(item))
	}
	return strings.Join(all, ", ")
}

func titles(tracks []model.Track) string {
	return names(tracks, func(t model.Track) string { return t.Title })
}
func albums(list []model.Album) string {
	return names(list, func(a model.Album) string { return a.Title })
}

func TestBrowseLibrary(t *testing.T) {
	h := newLibraryHarness(t)
	h.song("Ash/Embers/1.wav", "Ash", "Embers", "Ember 1", "Folk")
	h.song("Ash/Embers/2.wav", "Ash", "Embers", "Ember 2", "Folk")
	h.song("Birch/Bark/1.wav", "Birch", "Bark", "Bark 1", "Jazz")
	h.addMusic(3)

	artists := fetch[model.Page[model.Artist]](h, path("artists"))
	if got := names(artists.Items, func(a model.Artist) string { return a.Name }); got != "Ash, Birch" || artists.Total != 2 {
		t.Fatalf("artists = %s of %d", got, artists.Total)
	}
	ash := fetch[model.ArtistDetail](h, path("artists/%s", artists.Items[0].ID))
	if albums(ash.Albums) != "Embers" || ash.Artist.ArtURL == "" || ash.Albums[0].ArtURL == "" {
		t.Errorf("artist = %+v", ash)
	}
	if got := fetch[model.Page[model.Track]](h, path("artists/%s/tracks?limit=1&offset=1", ash.Artist.ID)); titles(got.Items) != "Ember 2" || got.Total != 2 {
		t.Errorf("second song of the artist = %+v", got)
	}

	if got := fetch[model.Page[model.Album]](h, path("albums?sort=artist")); albums(got.Items) != "Embers, Bark" {
		t.Errorf("albums by artist = %s", albums(got.Items))
	}
	if got := fetch[model.Page[model.Album]](h, path("albums")); albums(got.Items) != "Bark, Embers" {
		t.Errorf("albums by title = %s", albums(got.Items))
	}
	if got := fetch[model.Page[model.Album]](h, path("recent?limit=1")); len(got.Items) != 1 || got.Total != 2 {
		t.Errorf("recent = %+v", got)
	}
	if got := fetch[letterList](h, path("letters?list=albums&sort=artist")); !slices.Equal(got.Items, []model.Letter{{Letter: "A"}, {Letter: "B", Offset: 1}}) {
		t.Errorf("letters = %+v", got)
	}
	h.want(422, h.do("GET", path("letters?list=artists&sort=album"), ""))
	album := fetch[model.AlbumDetail](h, path("albums/%s", ash.Albums[0].ID))
	if titles(album.Tracks) != "Ember 1, Ember 2" || album.Tracks[0].ArtURL != album.Album.ArtURL {
		t.Errorf("album = %+v", album)
	}
	if got := fetch[model.Track](h, path("tracks/%s", album.Tracks[1].ID)); got.Title != "Ember 2" || got.ArtURL == "" {
		t.Errorf("track = %+v", got)
	}

	genres := fetch[model.Page[model.Genre]](h, path("genres"))
	if len(genres.Items) != 2 || genres.Items[0].Name != "Folk" {
		t.Fatalf("genres = %+v", genres)
	}
	folk := genres.Items[0].ID
	if got := fetch[model.Genre](h, path("genres/%s", folk)); got.TrackCount != 2 {
		t.Errorf("genre = %+v", got)
	}
	if got := fetch[model.Page[model.Album]](h, path("genres/%s/albums?sort=year", folk)); albums(got.Items) != "Embers" {
		t.Errorf("genre albums = %+v", got)
	}
	if got := fetch[model.Page[model.Track]](h, path("genres/%s/tracks", folk)); titles(got.Items) != "Ember 1, Ember 2" {
		t.Errorf("genre songs = %+v", got)
	}

	found := fetch[model.SearchResult](h, "/api/v1/search?q=ember")
	if len(found.Artists) != 0 || albums(found.Albums) != "Embers" || len(found.Tracks) != 2 || found.Tracks[0].ArtURL == "" {
		t.Errorf("search = %+v", found)
	}
	h.want(422, h.do("GET", "/api/v1/search", ""))
	h.want(422, h.do("GET", path("albums?sort=loudness"), ""))
	h.want(422, h.do("GET", path("albums?limit=5000"), ""))
	h.want(404, h.do("GET", path("albums/999"), ""))
	h.want(404, h.do("GET", path("artists/nobody"), ""))
}

func TestBrowseFolders(t *testing.T) {
	h := newLibraryHarness(t)
	h.song("Ash/1.wav", "Ash", "Embers", "Ember 1", "Folk")
	h.song("Ash/Live/2.wav", "Ash", "Live", "Live 2", "Folk")
	h.addMusic(2)

	roots := fetch[model.Page[model.Folder]](h, path("folders"))
	if len(roots.Items) != 1 || roots.Items[0].Name != "Shelf" || roots.Items[0].ArtURL == "" {
		t.Fatalf("top folders = %+v", roots)
	}
	inside := fetch[model.Page[model.Folder]](h, path("folders/%s/folders", roots.Items[0].ID))
	if len(inside.Items) != 1 || inside.Items[0].Name != "Ash" {
		t.Fatalf("folders = %+v", inside)
	}
	ash := inside.Items[0].ID
	if got := fetch[model.FolderDetail](h, path("folders/%s", ash)); len(got.Parents) != 1 || got.Parents[0].Name != "Shelf" {
		t.Errorf("folder = %+v", got)
	}
	if got := fetch[model.Page[model.Track]](h, path("folders/%s/tracks", ash)); titles(got.Items) != "Ember 1" {
		t.Errorf("songs = %s", titles(got.Items))
	}
	if got := fetch[model.Page[model.Track]](h, path("folders/%s/tracks?recursive=true", ash)); titles(got.Items) != "Ember 1, Live 2" {
		t.Errorf("songs with subfolders = %s", titles(got.Items))
	}
}

func TestFavorites(t *testing.T) {
	h := newLibraryHarness(t)
	h.song("1.wav", "Ash", "Embers", "Ember 1", "")
	h.addMusic(1)
	id := fetch[model.Page[model.Track]](h, path("tracks")).Items[0].ID

	h.want(204, h.do("PUT", path("tracks/%s/favorite", id), ""))
	if got := fetch[model.Page[model.Track]](h, path("favorites")); len(got.Items) != 1 || !got.Items[0].Favorite {
		t.Errorf("favorites = %+v", got)
	}
	if !slices.Contains(h.topics(), model.TopicFavorites) {
		t.Error("other clients weren't told")
	}
	h.want(204, h.do("DELETE", path("tracks/%s/favorite", id), ""))
	if got := fetch[model.Page[model.Track]](h, path("favorites")); len(got.Items) != 0 {
		t.Errorf("favorites = %+v", got)
	}
	h.want(404, h.do("PUT", path("tracks/999/favorite"), ""))
}

// topics returns what the hub would tell clients to fetch again.
func (h *harness) topics() []string {
	h.hub.mu.Lock()
	defer h.hub.mu.Unlock()
	return slices.Clone(h.hub.pending.topics)
}

func TestSources(t *testing.T) {
	h := newLibraryHarness(t)
	h.song("Ash/1.wav", "Ash", "Embers", "Ember 1", "")
	source := h.addMusic(1)
	if source.Name != "Shelf" || source.Path != h.music || !source.Available {
		t.Errorf("source = %+v", source)
	}
	if !slices.Contains(h.topics(), model.TopicLibrary) {
		t.Error("other clients weren't told")
	}
	list := fetch[sourceList](h, path("sources"))
	if len(list.Items) != 1 || list.Items[0].TrackCount != 1 {
		t.Errorf("sources = %+v", list)
	}

	renamed, err := json.Marshal(SourceInput{Path: h.music, Name: "Attic"})
	if err != nil {
		t.Fatal(err)
	}
	if got := decode[Source](t, h.want(200, h.do("PUT", path("sources/%s", source.ID), string(renamed)))); got.Name != "Attic" {
		t.Errorf("changed source = %+v", got)
	}

	for name, body := range map[string]string{
		"overlap": string(renamed),
		"missing": `{"path":"/no/such/folder"}`,
		"empty":   `{"path":""}`,
	} {
		if problem := decode[huma.ErrorModel](t, h.want(422, h.do("POST", path("sources"), body))); problem.Detail == "" {
			t.Errorf("%s: no reason given", name)
		}
	}
	if got := decode[huma.ErrorModel](t, h.do("POST", path("sources"), `{"path":"/no/such/folder"}`)).Detail; got != "/no/such/folder doesn't exist on the server. Check the path." {
		t.Errorf("detail = %q", got)
	}

	h.want(204, h.do("DELETE", path("sources/%s", source.ID), ""))
	h.want(404, h.do("DELETE", path("sources/%s", source.ID), ""))
	if got := fetch[model.Page[model.Track]](h, path("tracks")); got.Total != 0 {
		t.Errorf("%d songs are left", got.Total)
	}
}

// Two names of the same length in an old encoding are different folders.
func TestPickFoldersWithOldNames(t *testing.T) {
	h := newLibraryHarness(t)
	dirs := map[string]string{"\u05e9\u05dc\u05d5\u05dd": "\xf9\xec\xe5\xed", "\u05d7\u05dc\u05d5\u05dd": "\xe7\xec\xe5\xed"} // שלום and חלום
	for _, name := range dirs {
		if err := audiotest.TryFile(filepath.Join(h.music, name, "in "+name, "1.wav"), audiotest.WAV(400)); err != nil {
			t.Skip("this file system only has UTF-8:", err)
		}
	}
	browse := func(at string) library.DirectoryList {
		return fetch[library.DirectoryList](h, path("directories?path=%s", url.QueryEscape(at)))
	}
	list := browse(h.music)
	if len(list.Directories) != 2 || list.Directories[0].Path == list.Directories[1].Path {
		t.Fatalf("got %+v", list)
	}
	for _, dir := range list.Directories {
		raw := dirs[dir.Name]
		inside := browse(dir.Path)
		if len(inside.Directories) != 1 || inside.Path != dir.Path || inside.Name != dir.Name || inside.Directories[0].Name != "in "+dir.Name {
			t.Fatalf("%+v holds %+v", dir, inside)
		}
		if back := browse(*browse(inside.Directories[0].Path).Parent); back.Path != dir.Path {
			t.Errorf("the folder above is %+v, want %+v", back, dir)
		}
		body, err := json.Marshal(SourceInput{Path: dir.Path})
		if err != nil {
			t.Fatal(err)
		}
		source := decode[Source](t, h.want(201, h.do("POST", path("sources"), string(body))))
		if source.Path != dir.Path || source.ReadablePath != filepath.Join(h.music, dir.Name) || source.Name != dir.Name {
			t.Errorf("got %+v, want %+v", source, dir)
		}
		body, err = json.Marshal(SourceInput{Path: source.Path, Name: "New " + dir.Name})
		if err != nil {
			t.Fatal(err)
		}
		h.want(200, h.do("PUT", path("sources/%s", source.ID), string(body)))
		folders, err := h.store.MusicFolders(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if got := folders[len(folders)-1]; got.Path != filepath.Join(h.music, raw) || got.Name != "New "+dir.Name {
			t.Errorf("saved %+v, want %q", got, raw)
		}
	}
}

func TestBrowseDirectories(t *testing.T) {
	h := newLibraryHarness(t)
	if err := os.MkdirAll(filepath.Join(h.music, "Jazz & Blues"), 0o750); err != nil {
		t.Fatal(err)
	}
	got := fetch[library.DirectoryList](h, path("directories?path=%s", url.QueryEscape(h.music)))
	if len(got.Directories) != 1 || got.Directories[0].Name != "Jazz & Blues" || got.Parent == nil {
		t.Errorf("directories = %+v", got)
	}
	if got := fetch[library.DirectoryList](h, path("directories")); len(got.Directories) == 0 {
		t.Error("the top is empty")
	}
	h.want(422, h.do("GET", path("directories?path=music"), ""))
}

func TestScan(t *testing.T) {
	h := newLibraryHarness(t)
	h.want(204, h.do("POST", path("scan"), ""))
	h.wait("the scan", func() bool {
		p := fetch[model.ScanProgress](h, path("scan"))
		return p.FinishedAt != nil && !p.Running
	})
	h.want(204, h.do("DELETE", path("scan"), ""))
}

func TestUnreadableSongs(t *testing.T) {
	h := newLibraryHarness(t)
	h.song("Ash/1.wav", "Ash", "Embers", "Ember 1", "Folk")
	old := "citt\xe0"
	if err := audiotest.TryFile(filepath.Join(h.music, old, "a.mp3"), []byte("noise")); err != nil {
		t.Skipf("this file system has only names in UTF-8: %v", err)
	}
	h.addMusic(1)
	unreadable := func() model.Page[model.UnreadableSong] {
		return fetch[model.Page[model.UnreadableSong]](h, path("unreadable"))
	}
	h.wait("the list", func() bool { return unreadable().Total == 1 })
	song := unreadable().Items[0]
	if song.Name != "a.mp3" || song.Folder != "citt\u00e0" || library.PathOf(song.Path) != old+"/a.mp3" || song.SourceName != "Shelf" || song.Reason != model.UnreadableDamaged {
		t.Errorf("got %+v", song)
	}
	if sources := fetch[sourceList](h, path("sources")); sources.Items[0].UnreadableCount != 1 {
		t.Errorf("sources = %+v", sources)
	}
	h.want(204, h.do("POST", path("unreadable/retry"), ""))
	h.wait("another try", func() bool {
		list := unreadable()
		return list.Total == 1 && list.Items[0].TriedAt.After(song.TriedAt)
	})
}

func TestArt(t *testing.T) {
	h := newLibraryHarness(t)
	h.song("Ash/Embers/1.wav", "Ash", "Embers", "Ember 1", "")
	cover := filepath.Join(h.music, "Ash", "Embers", "cover.jpg")
	audiotest.File(t, cover, audiotest.JPEG(t, 600, 600, color.RGBA{200, 0, 0, 255}))
	h.song("Plain/1.wav", "Birch", "Plain", "Plain 1", "")
	loose := h.song("loose.wav", "Birch", "", "Loose 1", "")
	audiotest.Embed(t, loose, audiotest.JPEG(t, 300, 300, color.RGBA{0, 200, 0, 255}))
	h.addMusic(3)

	artOf := map[string]string{}
	for _, track := range fetch[model.Page[model.Track]](h, path("tracks")).Items {
		artOf[track.Title] = track.ArtURL
	}
	for _, title := range []string{"Ember 1", "Loose 1"} {
		w := h.want(200, h.do("GET", artOf[title]+"&size=160", ""))
		if w.Header().Get("Content-Type") != "image/jpeg" || w.Header().Get("Cache-Control") != artCaching || w.Body.Len() == 0 {
			t.Errorf("%s: headers = %v", title, w.Header())
		}
		same := h.want(304, h.do("GET", artOf[title]+"&size=160", "", withHeader("If-None-Match", w.Header().Get("ETag"))))
		if same.Body.Len() != 0 {
			t.Errorf("%s: a picture that is known was sent again", title)
		}
		h.want(200, h.do("GET", artOf[title]+"&size=320", "", withHeader("If-None-Match", w.Header().Get("ETag"))))
	}
	none := h.want(404, h.do("GET", artOf["Plain 1"], ""))
	if none.Header().Get("Cache-Control") != "no-store" {
		t.Error("clients may remember that there is no picture, and miss it when it is found")
	}
	h.want(404, h.do("GET", "/api/v1/art/album/999", ""))
	h.want(422, h.do("GET", "/api/v1/art/zone/1", ""))

	// A new cover must reach pages that already show the old one.
	audiotest.File(t, cover, audiotest.JPEG(t, 600, 600, color.RGBA{0, 0, 200, 255}))
	h.wait("a new address", func() bool {
		for _, track := range fetch[model.Page[model.Track]](h, path("tracks")).Items {
			if track.Title == "Ember 1" {
				return track.ArtURL != artOf["Ember 1"]
			}
		}
		return false
	})
}

func TestLibraryNeedsALogin(t *testing.T) {
	h := newLibraryHarness(t)
	h.want(204, h.do("PUT", "/api/v1/password", `{"new":"`+testPassword+`"}`))
	for _, address := range []string{path("albums"), path("directories"), "/api/v1/art/album/1"} {
		h.want(401, h.do("GET", address, ""))
	}
	secret, _, err := h.store.CreateAPIToken(t.Context(), "Widget")
	if err != nil {
		t.Fatal(err)
	}
	h.want(200, h.do("GET", path("albums"), "", withBearer(secret)))
}

// Huma says nothing about parameters that it overlooks.
func TestPathParametersAreDocumented(t *testing.T) {
	document, err := Document(Library(LibraryServices{}))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Paths map[string]map[string]struct {
			Parameters []struct{ Name string }
		}
	}
	if err := json.Unmarshal(document, &doc); err != nil {
		t.Fatal(err)
	}
	for address, operations := range doc.Paths {
		for _, match := range regexp.MustCompile(`\{(\w+)\}`).FindAllStringSubmatch(address, -1) {
			for method, operation := range operations {
				if !slices.ContainsFunc(operation.Parameters, func(p struct{ Name string }) bool { return p.Name == match[1] }) {
					t.Errorf("%s %s lacks the parameter %s", method, address, match[1])
				}
			}
		}
	}
	if _, ok := doc.Paths[artwork.Path+"{kind}/{id}"]; !ok {
		t.Errorf("no route at %s, where the addresses of pictures point", artwork.Path)
	}
}
