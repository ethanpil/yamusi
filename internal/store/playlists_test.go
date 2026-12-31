package store

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/model"
)

func (l *library) playlist(name string, trackIDs ...string) string {
	l.t.Helper()
	id, err := l.CreatePlaylist(l.t.Context(), name, trackIDs)
	must(l.t, err)
	return id
}

func (l *library) entries(id string) []model.PlaylistEntry {
	l.t.Helper()
	page, err := l.PlaylistPage(l.t.Context(), id, everything)
	must(l.t, err)
	if page.Total != len(page.Items) {
		l.t.Errorf("total is %d for %d songs", page.Total, len(page.Items))
	}
	return page.Items
}

func entryTitles(entries []model.PlaylistEntry) string {
	tracks := make([]model.Track, len(entries))
	for i, e := range entries {
		tracks[i] = e.Track
	}
	return titles(tracks)
}

// threeSongs saves Aa, Bb, and Cc on two albums and returns their IDs.
func (l *library) threeSongs() (a, b, c string) {
	l.t.Helper()
	l.save(file("X/a.flac", "X", "One", "Aa", 1), file("X/b.flac", "X", "One", "Bbb", 2), file("Y/c.flac", "Y", "Two", "Cccc", 1))
	return l.track("X/a.flac").ID, l.track("X/b.flac").ID, l.track("Y/c.flac").ID
}

func TestPlaylistOfPeople(t *testing.T) {
	l := openLibrary(t)
	ctx := t.Context()
	a, b, c := l.threeSongs()
	id := l.playlist("  The Party ", a, b, a, c)
	l.playlist("Morning")

	p, err := l.Playlist(ctx, id)
	must(t, err)
	if p.Name != "The Party" || p.TrackCount != 4 || p.Duration != 240 || p.MissingCount != 0 || p.Automatic || len(p.Covers) != 2 {
		t.Errorf("playlist = %+v", p)
	}
	entries := l.entries(id)
	if entryTitles(entries) != "Aa, Bbb, Aa, Cccc" || entries[0].ID == entries[2].ID {
		t.Fatalf("entries = %+v", entries)
	}

	l.clock.t = l.clock.t.Add(time.Hour)
	must(t, l.RenamePlaylist(ctx, id, "Zebra"))
	must(t, second(l.AddToPlaylist(ctx, id, []string{b, "9999"}, nil)))
	must(t, l.RemoveFromPlaylist(ctx, id, []string{entries[0].ID, "9999"}))
	if got := entryTitles(l.entries(id)); got != "Bbb, Aa, Cccc, Bbb" {
		t.Errorf("songs = %s", got)
	}
	list, err := l.Playlists(ctx)
	must(t, err)
	var names []string
	for _, p := range list {
		names = append(names, p.Name)
	}
	if got := strings.Join(names, ", "); got != "Favorites, Recently added, Recently played, Most played, Morning, Zebra" {
		t.Errorf("playlists = %s", got)
	}
	if !list[5].UpdatedAt.Equal(l.clock.t) {
		t.Errorf("changed at %v, want %v", list[5].UpdatedAt, l.clock.t)
	}

	must(t, l.DeletePlaylist(ctx, id))
	_, err = l.Playlist(ctx, id)
	wantErr(t, err, ErrNotFound)
	if next := l.playlist("Next"); next == id {
		t.Error("an ID was used twice")
	}
}

func TestRepeatedSongs(t *testing.T) {
	l := openLibrary(t)
	ctx := t.Context()
	a, b, c := l.threeSongs()
	id := l.playlist("Evening", a, a, b)
	l.setMissing(true, b)
	stop := errors.New("stop")
	for _, tt := range []struct {
		what  string
		songs []string
		want  Repeated // Without a count, nobody is asked.
		added int      // if only new ones are wanted
	}{
		{"new ones", []string{c, c}, Repeated{}, 2},
		{"one that is there twice", []string{a}, Repeated{"Evening", 1, 1}, 0},
		{"one twice", []string{a, a, c, c}, Repeated{"Evening", 1, 2}, 1},
		{"a missing one", []string{b, c}, Repeated{"Evening", 1, 2}, 1},
		{"with unknown ones", []string{"9999", "x", a, b}, Repeated{"Evening", 2, 2}, 0},
	} {
		var asked Repeated
		answer := func(onlyNew bool, err error) func(Repeated) (bool, error) {
			return func(found Repeated) (bool, error) { asked = found; return onlyNew, err }
		}
		before := len(l.entries(id))
		if tt.want.Count > 0 {
			_, err := l.AddToPlaylist(ctx, id, tt.songs, answer(false, stop))
			wantErr(t, err, stop)
			equal(t, tt.what, asked, tt.want)
			equal(t, tt.what+": songs after the question", len(l.entries(id)), before)
		}
		added, err := l.AddToPlaylist(ctx, id, tt.songs, answer(true, nil))
		must(t, err)
		entries := l.entries(id)
		equal(t, tt.what, asked, tt.want)
		equal(t, tt.what+": added", [2]int{added, len(entries) - before}, [2]int{tt.added, tt.added})
		var ids []string
		for _, e := range entries[before:] {
			ids = append(ids, e.ID)
		}
		must(t, l.RemoveFromPlaylist(ctx, id, ids))
	}
	added, err := l.AddToPlaylist(ctx, id, []string{a, c, a}, func(Repeated) (bool, error) { return false, nil })
	must(t, err)
	equal(t, "all of them", added, 3)
	equal(t, "songs", entryTitles(l.entries(id)), "Aa, Aa, Bbb, Aa, Cccc, Aa")

	// A song whose music folder was removed is still the same song.
	other := l.playlist("Other", a)
	must(t, l.RemoveMusicFolder(ctx, l.folder))
	_, err = l.AddToPlaylist(ctx, other, []string{a, c}, func(found Repeated) (bool, error) {
		equal(t, "lost ones", found, Repeated{"Other", 1, 2})
		return true, nil
	})
	must(t, err)
	equal(t, "songs of the other", entryTitles(l.entries(other)), "Aa, Cccc")
}

func TestPlaylistRefusals(t *testing.T) {
	l := openLibrary(t)
	ctx := t.Context()
	a, _, _ := l.threeSongs()
	id, other := l.playlist("One", a), l.playlist("Other", a)
	_, noName := l.CreatePlaylist(ctx, " \n", nil)
	_, longName := l.CreatePlaylist(ctx, strings.Repeat("é", MaxPlaylistName+1), nil)
	_, noSong := l.CreatePlaylist(ctx, "Nothing", []string{"99"})
	for name, tt := range map[string]struct{ got, want error }{
		"no name":              {noName, ErrInvalid},
		"long name":            {longName, ErrInvalid},
		"unknown songs only":   {noSong, ErrNotFound},
		"rename unknown":       {l.RenamePlaylist(ctx, "99", "x"), ErrNotFound},
		"rename favorites":     {l.RenamePlaylist(ctx, model.PlaylistFavorites, "x"), ErrInvalid},
		"delete favorites":     {l.DeletePlaylist(ctx, model.PlaylistFavorites), ErrInvalid},
		"add to unknown":       {second(l.AddToPlaylist(ctx, "x", []string{a}, nil)), ErrNotFound},
		"add to most played":   {second(l.AddToPlaylist(ctx, model.PlaylistMostPlayed, []string{a}, nil)), ErrInvalid},
		"move of another list": {l.MoveInPlaylist(ctx, id, []string{l.entries(other)[0].ID}, ""), ErrInvalid},
		"before another list":  {l.MoveInPlaylist(ctx, id, []string{l.entries(id)[0].ID}, l.entries(other)[0].ID), ErrInvalid},
	} {
		if tt.got == nil {
			t.Errorf("%s: no error", name)
		}
		wantErr(t, tt.got, tt.want)
	}
	must(t, l.RemoveFromPlaylist(ctx, id, []string{l.entries(other)[0].ID}))
	if len(l.entries(other)) != 1 {
		t.Error("removing from one playlist changed another one")
	}
	list, err := l.PlaylistNames(ctx)
	must(t, err)
	if len(list) != 2 {
		t.Errorf("a refused playlist was saved: %v", list)
	}
}

func TestPlaylistLimit(t *testing.T) {
	l := openLibrary(t)
	a, _, _ := l.threeSongs()
	id := l.playlist("Full", slices.Repeat([]string{a}, MaxPlaylistSongs)...)
	wantErr(t, second(l.AddToPlaylist(t.Context(), id, []string{a}, nil)), ErrInvalid)
	if p, err := l.Playlist(t.Context(), id); err != nil || p.TrackCount != MaxPlaylistSongs {
		t.Errorf("playlist = %+v, %v", p, err)
	}
}

// Random moves must have the same result as in a slice, also when the room between entries runs out.
func TestMoveInPlaylist(t *testing.T) {
	l := openLibrary(t)
	ctx := t.Context()
	a, b, c := l.threeSongs()
	id := l.playlist("Moving", slices.Repeat([]string{a, b, c}, 4)...)
	order := func() []string {
		var ids []string
		for _, e := range l.entries(id) {
			ids = append(ids, e.ID)
		}
		return ids
	}
	want := order()
	r := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // Test data must be the same every time.
	for i := range 400 {
		var moved []string
		for _, at := range r.Perm(len(want))[:1+r.IntN(4)] {
			moved = append(moved, want[at])
		}
		before := ""
		if at := r.IntN(len(want) + 1); at < len(want) {
			before = want[at]
		}
		if i%2 == 0 { // The same place again and again.
			moved, before = want[len(want)-1:], want[1]
		}
		rest := slices.Clone(want)
		to := len(rest)
		if before != "" {
			to = slices.Index(rest, before)
			for to < len(rest) && slices.Contains(moved, rest[to]) {
				to++
			}
		}
		var next []string
		for j := range len(rest) + 1 {
			if j == to {
				next = append(next, moved...)
			}
			if j < len(rest) && !slices.Contains(moved, rest[j]) {
				next = append(next, rest[j])
			}
		}
		must(t, l.MoveInPlaylist(ctx, id, moved, before))
		if want = next; !slices.Equal(order(), want) {
			t.Fatalf("move %d of %v before %q: got %v, want %v", i, moved, before, order(), want)
		}
	}
}

func TestMissingSongsStayInPlaylists(t *testing.T) {
	l := openLibrary(t)
	ctx := t.Context()
	a, b, c := l.threeSongs()
	id := l.playlist("Mixed", a, b, c)

	l.setMissing(true, b)
	must(t, l.SetMusicFolderAvailable(ctx, l.folder, false))
	p, err := l.Playlist(ctx, id)
	must(t, err)
	if p.TrackCount != 3 || p.MissingCount != 1 || p.Duration != 120 {
		t.Errorf("playlist = %+v", p)
	}
	for _, e := range l.entries(id) {
		if !e.Track.Missing {
			t.Errorf("%s isn't marked", e.Track.Title)
		}
	}
	must(t, l.RemoveMissingFromPlaylist(ctx, id))
	if got := entryTitles(l.entries(id)); got != "Aa, Cccc" {
		t.Errorf("songs = %s", got)
	}
}

// Taking a music folder off and adding it again, also at another place, leaves playlists as they were.
func TestPlaylistsOutliveMusicFolder(t *testing.T) {
	l := openLibrary(t)
	ctx := t.Context()
	a, b, c := l.threeSongs()
	id := l.playlist("Kept", c, a, c)
	must(t, l.RemoveMusicFolder(ctx, l.folder))

	entries := l.entries(id)
	if got := entryTitles(entries); got != "Cccc, Aa, Cccc" || !entries[0].Track.Missing || entries[0].Track.Album != "Two" {
		t.Fatalf("entries = %+v", entries)
	}
	if _, err := l.Track(ctx, b); err == nil {
		t.Error("a song that is in no playlist was kept")
	}
	_, songs, err := l.PlaylistSongs(ctx, id)
	must(t, err)
	if len(songs) != 3 || !songs[0].Missing {
		t.Errorf("songs = %+v", songs)
	}
	_, files, err := l.PlaylistFiles(ctx, id)
	must(t, err)
	if len(files) != 3 || files[1].MusicFolder != "/music" || files[1].Path != "X/a.flac" || !files[1].Missing {
		t.Errorf("files = %+v", files)
	}
	copied := l.playlist("Copy", c)
	must(t, l.DeletePlaylist(ctx, copied))

	folder, err := l.AddMusicFolder(ctx, "/other", "")
	must(t, err)
	l.folder = folder.ID
	l.save(file("Z/a.flac", "X", "One", "Aa", 1), file("Z/b.flac", "X", "One", "Bbb", 2), file("Z/c.flac", "Y", "Two", "Cccc", 1))
	entries = l.entries(id)
	if got := entryTitles(entries); got != "Cccc, Aa, Cccc" || entries[0].Track.Missing || entries[0].Track.ID != c {
		t.Fatalf("entries = %+v", entries)
	}
	if p, err := l.Playlist(ctx, id); err != nil || p.MissingCount != 0 || p.Duration != 180 {
		t.Errorf("playlist = %+v, %v", p, err)
	}
	lost, err := queryAll(ctx, l.read, scanInt, "SELECT id FROM lost_tracks")
	must(t, err)
	if len(lost) != 0 {
		t.Errorf("still lost: %v", lost)
	}

	// Without any playlist, nothing is remembered.
	must(t, l.RemoveMusicFolder(ctx, l.folder))
	must(t, l.RemoveMissingFromPlaylist(ctx, id))
	if lost, err = queryAll(ctx, l.read, scanInt, "SELECT id FROM lost_tracks"); err != nil || len(lost) != 0 {
		t.Errorf("remembered %v, %v", lost, err)
	}
}

func TestAutomaticPlaylists(t *testing.T) {
	l := openLibrary(t)
	ctx := t.Context()
	a, b, c := l.threeSongs()
	for _, id := range []string{a, b, b, c} {
		l.clock.t = l.clock.t.Add(time.Minute)
		must(t, l.RecordPlay(ctx, id))
		must(t, l.SetFavorite(ctx, id, id != b))
	}
	for id, want := range map[string]string{
		model.PlaylistFavorites:      "Cccc, Aa",
		model.PlaylistRecentlyAdded:  "Cccc, Bbb, Aa",
		model.PlaylistRecentlyPlayed: "Cccc, Bbb, Aa",
		model.PlaylistMostPlayed:     "Bbb, Cccc, Aa",
	} {
		entries := l.entries(id)
		if got := entryTitles(entries); got != want {
			t.Errorf("%s = %s, want %s", id, got, want)
		}
		if entries[0].ID != entries[0].Track.ID {
			t.Errorf("%s: entry %s isn't named after its song", id, entries[0].ID)
		}
		if p, err := l.Playlist(ctx, id); err != nil || p.TrackCount != len(entries) || !p.Automatic || p.UpdatedAt != nil || len(p.Covers) != 2 {
			t.Errorf("%s = %+v, %v", id, p, err)
		}
		if _, files, err := l.PlaylistFiles(ctx, id); err != nil || len(files) != len(entries) {
			t.Errorf("%s has files %+v, %v", id, files, err)
		}
	}
	page, err := l.PlaylistPage(ctx, model.PlaylistRecentlyAdded, Range{Offset: 1, Limit: 1})
	must(t, err)
	if page.Total != 3 || entryTitles(page.Items) != "Bbb" {
		t.Errorf("page = %+v", page)
	}
}

func TestAutomaticPlaylistsEnd(t *testing.T) {
	l := openLibrary(t)
	var files []AudioFile
	for i := range automaticSongs + 20 {
		files = append(files, file(fmt.Sprintf("%d.flac", i), "X", "One", fmt.Sprint("Song ", i), i))
	}
	l.save(files...)
	if n := len(l.entries(model.PlaylistRecentlyAdded)); n != automaticSongs {
		t.Errorf("%d songs, want %d", n, automaticSongs)
	}
}

func TestSearchPlaylists(t *testing.T) {
	l := openLibrary(t)
	l.playlist("Summer party")
	l.playlist("Party")
	l.playlist("Café")
	for text, want := range map[string]string{
		"party": "Party, Summer party", "summer pa": "Summer party", "cafe": "Café", "fav": "Favorites", "x": "", " ": "",
	} {
		list, err := l.SearchPlaylists(t.Context(), text, 5)
		must(t, err)
		var names []string
		for _, p := range list.Items {
			names = append(names, p.Name)
		}
		if got := strings.Join(names, ", "); got != want {
			t.Errorf("%q finds %q, want %q", text, got, want)
		}
	}
}

// With -library-tracks 200000, this shows how long the largest playlists take.
func TestPlaylistScale(t *testing.T) {
	l := openLibrary(t)
	ctx := t.Context()
	_, err := l.SaveTracks(ctx, l.folder, syntheticFiles(*libraryTracks))
	must(t, err)
	ids, err := queryAll(ctx, l.read, scanInt, "SELECT id FROM tracks ORDER BY title")
	must(t, err)
	songs := make([]string, 0, MaxPlaylistSongs)
	for i := range min(MaxPlaylistSongs, *libraryTracks) {
		songs = append(songs, formatID(ids[i]))
	}
	timed := func(what string, limit time.Duration, do func()) {
		t.Helper()
		start := time.Now()
		do()
		took := time.Since(start)
		t.Logf("%-28s %v", what, took)
		if *libraryTracks >= 100_000 && took > limit {
			t.Errorf("%s took %v, want at most %v", what, took, limit)
		}
	}
	var id string
	timed("create", 3*time.Second, func() { id = l.playlist("Big", songs...) })
	timed("find repeated songs", time.Second, func() {
		stop := errors.New("stop")
		_, err := l.AddToPlaylist(ctx, id, songs, func(Repeated) (bool, error) { return false, stop })
		wantErr(t, err, stop)
	})
	entries := l.entries(id)
	middle, end := entries[len(entries)/2].ID, entries[len(entries)-1].ID
	timed("move one", 50*time.Millisecond, func() { must(t, l.MoveInPlaylist(ctx, id, []string{end}, middle)) })
	timed("move 32 to one place", 2*time.Second, func() {
		for _, e := range entries[10:42] {
			must(t, l.MoveInPlaylist(ctx, id, []string{e.ID}, middle))
		}
	})
	all := make([]string, len(entries))
	for i, e := range entries {
		all[i] = e.ID
	}
	timed("move half", 3*time.Second, func() { must(t, l.MoveInPlaylist(ctx, id, all[:len(all)/2], "")) })
	timed("remove one", 100*time.Millisecond, func() { must(t, l.RemoveFromPlaylist(ctx, id, all[:1])) })
	timed("last page", 100*time.Millisecond, func() {
		_, err := l.PlaylistPage(ctx, id, Range{Offset: len(all) - 101, Limit: 100})
		must(t, err)
	})
	timed("list playlists", time.Second, func() {
		_, err := l.Playlists(ctx)
		must(t, err)
	})
	timed("songs to play", time.Second, func() {
		_, _, err := l.PlaylistSongs(ctx, id)
		must(t, err)
	})
	timed("read the library's files", 5*time.Second, func() { must(t, l.EachSongFile(ctx, func(SongFile) {})) })
	timed("delete", 3*time.Second, func() { must(t, l.DeletePlaylist(ctx, id)) })
}
