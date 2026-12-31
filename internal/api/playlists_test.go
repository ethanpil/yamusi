package api

import (
	"encoding/json"
	"fmt"
	"mime"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ethanpil/yamusi/internal/library/artwork"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/player"
	"github.com/ethanpil/yamusi/internal/playlist"
	"github.com/ethanpil/yamusi/internal/store"
)

const playlistsPath = "/api/v1/playlists"

// playlistHarness is the API with four songs on two albums, by ID.
type playlistHarness struct {
	*harness
	service *playlist.Service
	queue   []string
	songs   []string
}

func newPlaylistHarness(t *testing.T) *playlistHarness {
	t.Helper()
	h := &playlistHarness{}
	h.harness = newHarnessWith(t, func(base *harness) []Feature {
		pictures := artwork.New(artwork.Options{Store: base.store, Dir: t.TempDir()})
		h.service = playlist.New(playlist.Options{
			Store: base.store, Pictures: pictures,
			Queue: func(streamID string) ([]string, error) {
				if streamID != "stream" {
					return nil, fmt.Errorf("find a stream: %w", store.ErrNotFound)
				}
				return h.queue, nil
			},
			OnChange: func() { base.hub.Changed(model.TopicPlaylists) },
		})
		return []Feature{
			Playlists(h.service),
			Search(SearchServices{Store: base.store, Artwork: pictures, Playlists: h.service.Search}),
		}
	})
	folder, err := h.store.AddMusicFolder(t.Context(), "/music", "")
	if err != nil {
		t.Fatal(err)
	}
	var files []store.AudioFile
	for i, song := range [][2]string{{"Embers", "Ember"}, {"Embers", "Glow"}, {"Bark", "Twig"}, {"Bark", "Söhne"}} {
		files = append(files, store.AudioFile{
			Path: fmt.Sprintf("Ash/%s/%d %s.flac", song[0], i%2+1, song[1]), Size: int64(i + 1), ModTime: time.Unix(1, 0),
			Title: song[1], Artist: "Ash", Album: song[0], Number: i%2 + 1, Duration: float64(100 * (i + 1)), Format: "flac",
		})
	}
	if _, err := h.store.SaveTracks(t.Context(), folder.ID, files); err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		id, err := h.store.TrackIDByPath(t.Context(), "/music/"+f.Path)
		if err != nil {
			t.Fatal(err)
		}
		h.songs = append(h.songs, id)
	}
	return h
}

func (h *playlistHarness) send(status int, method, path string, body any) model.Playlist {
	h.t.Helper()
	encoded := ""
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			h.t.Fatal(err)
		}
		encoded = string(data)
	}
	w := h.want(status, h.do(method, playlistsPath+path, encoded))
	if status == 204 {
		return model.Playlist{}
	}
	return decode[model.Playlist](h.t, w)
}

func (h *playlistHarness) entries(id string) []model.PlaylistEntry {
	h.t.Helper()
	page := decode[model.Page[model.PlaylistEntry]](h.t, h.want(200, h.do("GET", playlistsPath+"/"+id+"/tracks", "")))
	if page.Total != len(page.Items) {
		h.t.Errorf("total = %d for %d songs", page.Total, len(page.Items))
	}
	return page.Items
}

func (h *playlistHarness) titles(id string) string {
	h.t.Helper()
	return names(h.entries(id), func(e model.PlaylistEntry) string { return e.Track.Title })
}

func TestPlaylists(t *testing.T) {
	h := newPlaylistHarness(t)
	embers, err := h.store.Track(t.Context(), h.songs[0])
	if err != nil {
		t.Fatal(err)
	}
	made := h.send(201, "POST", "", map[string]any{"name": "Evening", "items": []model.PlayItem{
		{Kind: "album", ID: embers.AlbumID}, {Kind: "track", ID: h.songs[2]}, {Kind: "track", ID: h.songs[0]},
	}})
	if made.Name != "Evening" || made.TrackCount != 4 || made.Duration != 700 || len(made.ArtURLs) != 2 || made.UpdatedAt == nil {
		t.Errorf("made %+v", made)
	}
	if !slices.Contains(h.topics(), model.TopicPlaylists) {
		t.Error("other clients weren't told")
	}
	at := "/" + made.ID
	entries := h.entries(made.ID)
	if got := h.titles(made.ID); got != "Ember, Glow, Twig, Ember" || entries[0].Track.ArtURL == "" {
		t.Fatalf("songs = %s", got)
	}
	h.send(204, "POST", at+"/move", map[string]any{"entryIds": []string{entries[3].ID, entries[2].ID}, "before": entries[1].ID})
	if got := h.titles(made.ID); got != "Ember, Ember, Twig, Glow" {
		t.Errorf("songs = %s", got)
	}
	h.send(204, "POST", at+"/remove", map[string]any{"entryIds": []string{entries[0].ID}})
	renamed := h.send(200, "PATCH", at, map[string]any{"name": "Night"})
	if renamed.ID != made.ID || renamed.Name != "Night" || renamed.TrackCount != 3 {
		t.Errorf("renamed = %+v", renamed)
	}

	h.queue = []string{h.songs[3], h.songs[1]}
	added := h.send(200, "POST", at+"/tracks", map[string]any{"streamId": "stream", "items": []model.PlayItem{{Kind: "playlist", ID: made.ID}}})
	if got := h.titles(made.ID); added.TrackCount != 8 || got != "Ember, Twig, Glow, Ember, Twig, Glow, Söhne, Glow" {
		t.Errorf("songs = %s", got)
	}
	saved := h.send(201, "POST", "", map[string]any{"name": "Queue", "streamId": "stream"})
	if got := h.titles(saved.ID); got != "Söhne, Glow" {
		t.Errorf("queue = %s", got)
	}

	for _, want := range []string{"Night 2", "Night 3"} {
		if copied := h.send(201, "POST", at+"/duplicate", map[string]any{}); copied.Name != want || copied.TrackCount != 8 {
			t.Errorf("copy = %+v, want %s", copied, want)
		}
	}
	copied := h.send(201, "POST", "/recently-added/duplicate", map[string]any{"name": "New"})
	if copied.Automatic || copied.TrackCount != 4 {
		t.Errorf("copy = %+v", copied)
	}

	found := decode[model.SearchResult](t, h.want(200, h.do("GET", "/api/v1/search?q=night", "")))
	if found.Genres == nil || found.Folders == nil {
		t.Error("lists must be [] and not null")
	}
	if len(found.Playlists) != 3 || found.Playlists[0].ID != made.ID || len(found.Playlists[0].ArtURLs) != 2 || found.Stations == nil {
		t.Errorf("found = %+v", found)
	}
	h.send(204, "DELETE", at, nil)
	h.want(404, h.do("GET", playlistsPath+at, ""))
	list := decode[playlistList](t, h.want(200, h.do("GET", playlistsPath, "")))
	if got := names(list.Items, func(p model.Playlist) string { return p.Name }); got !=
		"Favorites, Recently added, Recently played, Most played, New, Night 2, Night 3, Queue" {
		t.Errorf("playlists = %s", got)
	}
}

func TestAddRepeatedSongs(t *testing.T) {
	h := newPlaylistHarness(t)
	embers, err := h.store.Track(t.Context(), h.songs[0])
	if err != nil {
		t.Fatal(err)
	}
	const name = "\u05e2\u05e8\u05d1" // ערב
	made := h.send(201, "POST", "", map[string]any{"name": name, "items": []model.PlayItem{{Kind: "track", ID: h.songs[0]}}})
	path := playlistsPath + "/" + made.ID + "/tracks"
	add := func(status int, repeats string, items ...model.PlayItem) *httptest.ResponseRecorder {
		t.Helper()
		body, err := json.Marshal(map[string]any{"items": items, "repeats": repeats})
		if err != nil {
			t.Fatal(err)
		}
		return h.want(status, h.do("POST", path, string(body)))
	}
	album := model.PlayItem{Kind: "album", ID: embers.AlbumID}
	song := func(i int) model.PlayItem { return model.PlayItem{Kind: "track", ID: h.songs[i]} }
	ask := func(want string, items ...model.PlayItem) {
		t.Helper()
		question := decode[model.Conflict](t, add(409, "ask", items...))
		got := question.Title
		for _, o := range question.Options {
			got += " | " + o.ID + ": " + o.Label
		}
		if got != want || question.Kind != model.ConflictRepeated || question.Body != "" {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	const shown = "\u2068" + name + "\u2069"
	ask("Already in "+shown+" | add: Add again", song(0))
	ask("1 of 2 songs is already in "+shown+" | skip: Add new songs | add: Add all", album)
	ask("1 of 3 songs is already in "+shown+" | skip: Add new songs | add: Add all", album, song(2), song(0))
	if got := h.titles(made.ID); got != "Ember" {
		t.Errorf("a question added songs: %s", got)
	}

	added := decode[model.PlaylistAddition](t, add(200, "skip", album))
	if added.AddedCount != 1 || added.TrackCount != 2 || added.ID != made.ID || h.titles(made.ID) != "Ember, Glow" {
		t.Errorf("added %+v", added)
	}
	ask("2 of 3 songs are already in "+shown+" | skip: Add new songs | add: Add all", album, song(2))
	ask("All 2 songs are already in "+shown+" | add: Add all", album)
	if added := decode[model.PlaylistAddition](t, add(200, "skip", album)); added.AddedCount != 0 || added.TrackCount != 2 {
		t.Errorf("added %+v", added)
	}
	if added := decode[model.PlaylistAddition](t, add(200, "add", album)); added.AddedCount != 2 || added.TrackCount != 4 {
		t.Errorf("added %+v", added)
	}
	if added := decode[model.PlaylistAddition](t, add(200, "ask", song(2))); added.AddedCount != 1 {
		t.Errorf("added %+v", added)
	}
	// Clients from before the question add everything, also a queue.
	h.queue = h.songs[:2]
	if p := h.send(200, "POST", "/"+made.ID+"/tracks", map[string]any{"streamId": "stream"}); p.TrackCount != 7 {
		t.Errorf("playlist = %+v", p)
	}
	w := h.want(409, h.do("POST", path, `{"streamId":"stream","repeats":"ask"}`))
	if got := decode[model.Conflict](t, w).Title; got != "All 2 songs are already in "+shown {
		t.Errorf("got %q for a queue", got)
	}
}

func TestPlaylistMissingSongs(t *testing.T) {
	h := newPlaylistHarness(t)
	made := h.send(201, "POST", "", map[string]any{"name": "Mix", "items": []model.PlayItem{{Kind: "track", ID: h.songs[0]}, {Kind: "track", ID: h.songs[1]}}})
	if err := h.store.SetTracksMissing(t.Context(), h.songs[:1], true); err != nil {
		t.Fatal(err)
	}
	if entries := h.entries(made.ID); len(entries) != 2 || !entries[0].Track.Missing {
		t.Errorf("entries = %+v", entries)
	}
	if left := h.send(200, "POST", "/"+made.ID+"/remove-missing", nil); left.TrackCount != 1 || left.MissingCount != 0 {
		t.Errorf("left = %+v", left)
	}
}

func TestPlaylistTexts(t *testing.T) {
	h := newPlaylistHarness(t)
	made := h.send(201, "POST", "", map[string]any{"name": "Mix"})
	at := "/" + made.ID
	for _, tt := range []struct {
		method, path, body string
		status             int
		want               string
	}{
		{"POST", "", `{"name":" "}`, 422, "Enter a playlist name."},
		{"POST", "", `{"name":"x","streamId":"gone"}`, 404, "This was deleted. Reload the page."},
		{"POST", at + "/tracks", `{}`, 422, "There are no songs here."},
		{"POST", at + "/tracks", `{"items":[{"kind":"station","id":"x"}]}`, 422, "Playlists can only have songs from the library."},
		{"POST", at + "/move", `{"entryIds":["99"]}`, 422, "This song isn't in the playlist anymore. Reload the page."},
		{"PATCH", "/favorites", `{"name":"x"}`, 422, "This playlist fills itself. Choose another one."},
		{"POST", "/import", "\x00\x01", 422, "This file has no songs. Choose an M3U file."},
		{"POST", "/import", strings.Repeat("a.mp3\n", store.MaxPlaylistSongs+1), 422, "This file has more than 50,000 songs. Split it first."},
		{"POST", "/import", "", 400, "This is empty. Choose something else."},
		{"POST", "/import", strings.Repeat("#\n", playlist.MaxFileSize), 413, "This is too big. Choose a smaller file."},
		{"GET", "/99/export", "", 404, "This was deleted. Reload the page."},
	} {
		w := h.want(tt.status, h.do(tt.method, playlistsPath+tt.path, tt.body))
		if got := decode[huma.ErrorModel](t, w).Detail; got != tt.want {
			t.Errorf("%s %s: got %q, want %q", tt.method, tt.path, got, tt.want)
		}
	}
}

func TestImportAndExportPlaylist(t *testing.T) {
	h := newPlaylistHarness(t)
	upload := func(query, content string) model.PlaylistImport {
		t.Helper()
		w := h.want(200, h.do("POST", playlistsPath+"/import"+query, content, withHeader("Content-Type", "audio/x-mpegurl")))
		return decode[model.PlaylistImport](t, w)
	}
	got := upload("?fileName=C%3A%5CLists%5COld+mix.M3U", "#EXTM3U\r\n"+
		"M:\\Music\\Ash\\Bark\\2 S\xf6hne.mp3\r\n#EXTINF:9,Ash - Lost\r\nAsh\\Lost.mp3\r\n#EXTINF:-1,Harbor FM\r\nhttp://radio.example/live\r\nAsh/Embers/1 Ember.flac\r\n")
	if got.Playlist == nil || got.Playlist.Name != "Old mix" || got.Found != 2 || h.titles(got.Playlist.ID) != "Söhne, Ember" {
		t.Fatalf("import = %+v", got)
	}
	if want := (model.ImportEntry{Line: 4, Location: `Ash\Lost.mp3`, Title: "Ash - Lost"}); got.NotFoundTotal != 1 || got.NotFound[0] != want {
		t.Errorf("not found = %+v", got.NotFound)
	}
	if want := (model.ImportEntry{Line: 6, Location: "http://radio.example/live", Title: "Harbor FM"}); got.StationsTotal != 1 || got.Stations[0] != want {
		t.Errorf("stations = %+v", got.Stations)
	}
	if none := upload("", strings.Repeat("Nobody/Nothing.mp3\n", 600)); none.Playlist != nil || none.NotFoundTotal != 600 || len(none.NotFound) != 500 || none.Stations == nil {
		t.Errorf("import without songs = %+v", none)
	}

	h.send(200, "PATCH", "/"+got.Playlist.ID, map[string]any{"name": `Möwe: 1/2`})
	for paths, want := range map[string]string{
		"relative": "Ash/Bark/2 Söhne.flac", "full": "/music/Ash/Bark/2 Söhne.flac",
	} {
		w := h.want(200, h.do("GET", playlistsPath+"/"+got.Playlist.ID+"/export?paths="+paths, ""))
		if !strings.HasPrefix(w.Body.String(), "#EXTM3U\n#PLAYLIST:Möwe: 1/2\n#EXTINF:400,Ash - Söhne\n"+want+"\n") {
			t.Errorf("%s paths: %s", paths, w.Body)
		}
		_, params, err := mime.ParseMediaType(w.Header().Get("Content-Disposition"))
		if err != nil || params["filename"] != "Möwe_ 1_2.m3u8" || w.Header().Get("Content-Type") != "audio/x-mpegurl; charset=utf-8" {
			t.Errorf("headers = %v, %v", w.Header(), err)
		}
		if again := upload("", w.Body.String()); again.Found != 2 || again.Playlist.Name != `Möwe: 1/2` {
			t.Errorf("import of the export = %+v", again)
		}
	}
}

func TestResolvePlaylist(t *testing.T) {
	h := newPlaylistHarness(t)
	a, b, c := h.songs[0], h.songs[1], h.songs[2]
	made, err := h.service.Create(t.Context(), "Mix", playlist.Songs{Items: []model.PlayItem{
		{Kind: "track", ID: b}, {Kind: "track", ID: a}, {Kind: "track", ID: c}, {Kind: "track", ID: a},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.store.SetTracksMissing(t.Context(), []string{b}, true); err != nil {
		t.Fatal(err)
	}
	entries := h.entries(made.ID)
	resolve := func(entryID string) (*player.Program, error) {
		return h.service.Resolve(t.Context(), model.PlayItem{Kind: "playlist", ID: made.ID, StartEntryID: entryID})
	}
	program, err := resolve(entries[3].ID)
	if err != nil || program.From != "Mix" || !slices.Equal(program.TrackIDs, []string{a, c, a}) || program.Start != 2 {
		t.Errorf("program = %+v, %v", program, err)
	}
	for entry, want := range map[string]string{
		entries[0].ID: "This song's file is missing. Choose another song.",
		"99":          "This song isn't here anymore. Reload the page.",
	} {
		if _, err := resolve(entry); err == nil || invalidReason(err) != want {
			t.Errorf("entry %s: %v, want %q", entry, err, want)
		}
	}
	if err := h.store.SetTracksMissing(t.Context(), []string{a, c}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := resolve(""); err == nil || invalidReason(err) != "These songs' files are missing. Check your music folders." {
		t.Errorf("without any file: %v", err)
	}
	// The songs page plays every song.
	if program, err := h.service.Resolve(t.Context(), model.PlayItem{Kind: "playlist", ID: store.PlaylistSongs}); err != nil || program.From != "All songs" || len(program.TrackIDs) == 0 {
		t.Errorf("got %+v, %v", program, err)
	}
	if program, err := h.service.Resolve(t.Context(), model.PlayItem{Kind: "playlist", ID: model.PlaylistRecentlyAdded}); err != nil || len(program.TrackIDs) != 1 {
		t.Errorf("recently added = %+v, %v", program, err)
	}
}
