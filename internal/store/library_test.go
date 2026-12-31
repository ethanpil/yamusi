package store

import (
	"cmp"
	"context"
	"fmt"
	"math/rand/v2"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/model"
)

// library is a store with one music folder.
type library struct {
	*Store
	t      *testing.T
	clock  *clock
	folder string
}

func openLibrary(t *testing.T) *library {
	t.Helper()
	s, c := openTest(t)
	folder, err := s.AddMusicFolder(t.Context(), "/music", "Music")
	must(t, err)
	return &library{s, t, c, folder.ID}
}

// save stores files and checks that everything derived from them still agrees.
func (l *library) save(files ...AudioFile) SaveResult {
	l.t.Helper()
	result, err := l.SaveTracks(l.t.Context(), l.folder, files)
	must(l.t, err)
	checkLibrary(l.t, l.Store)
	return result
}

func (l *library) setMissing(missing bool, ids ...string) {
	l.t.Helper()
	must(l.t, l.SetTracksMissing(l.t.Context(), ids, missing))
	checkLibrary(l.t, l.Store)
}

// track returns the track of a file.
func (l *library) track(path string) model.Track {
	l.t.Helper()
	id, err := l.TrackIDByPath(l.t.Context(), "/music/"+path)
	must(l.t, err)
	track, err := l.Track(l.t.Context(), id)
	must(l.t, err)
	return track
}

func (l *library) albums(sort string) []model.Album {
	l.t.Helper()
	page, err := l.Albums(l.t.Context(), sort, Range{})
	must(l.t, err)
	if page.Total != len(page.Items) {
		l.t.Errorf("total is %d for %d albums", page.Total, len(page.Items))
	}
	return page.Items
}

// file makes up a file whose size depends on its title, so that different songs differ.
func file(p, artist, album, title string, number int) AudioFile {
	return AudioFile{
		Path: p, Size: int64(1000 + len(title)), ModTime: time.Unix(1, 5),
		Title: title, Artist: artist, Album: album, Number: number, Duration: 60, Format: "flac",
	}
}

func titles(tracks []model.Track) string {
	var out []string
	for _, t := range tracks {
		out = append(out, t.Title)
	}
	return strings.Join(out, ", ")
}

func albumNames(albums []model.Album) string {
	var out []string
	for _, a := range albums {
		out = append(out, a.Artist+": "+a.Title)
	}
	return strings.Join(out, ", ")
}

func equal[T any](t *testing.T, what string, got, want T) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s:\n got %+v\nwant %+v", what, got, want)
	}
}

func TestTrackRoundTrip(t *testing.T) {
	l := openLibrary(t)
	f := AudioFile{
		Path: "A/B/01 x.flac", Size: 5, ModTime: time.Unix(7, 123456789), AddedAt: time.UnixMilli(99_000).UTC(),
		Title: " Song ", Artist: "Ann feat. Bob", AlbumArtist: "Ann", Album: "Record", Genres: []string{"Rock; Pop", "rock"},
		Year: 1999, Disc: 2, Number: 3, Duration: 12.5, Format: "flac",
		SampleRate: 96000, BitDepth: 24, Channels: 2, Bitrate: 3000, HasArt: true,
	}
	equal(t, "result", l.save(f), SaveResult{Added: 1})
	got := l.track(f.Path)
	album := l.albums(SortTitle)[0]
	equal(t, "track", got, model.Track{
		ID: got.ID, Title: "Song", Artist: "Ann feat. Bob", ArtistID: album.ArtistID, AlbumArtist: "Ann",
		Album: "Record", AlbumID: album.ID, FolderID: "3", Genre: "Rock; Pop; rock", Year: 1999, Disc: 2, Number: 3, Duration: 12.5,
		Format: "flac", SampleRate: 96000, BitDepth: 24, Channels: 2, Bitrate: 3000, AddedAt: f.AddedAt,
	})
	equal(t, "album", album, model.Album{
		ID: album.ID, Title: "Record", Artist: "Ann", ArtistID: got.ArtistID, Year: 1999, TrackCount: 1, Duration: 12.5,
	})
	audio, err := l.TrackFile(t.Context(), got.ID)
	must(t, err)
	equal(t, "file", audio, TrackFile{
		TrackID: got.ID, Path: filepath.FromSlash("/music/A/B/01 x.flac"), Size: 5, ModTime: f.ModTime, HasArt: true,
		Format: "flac", SampleRate: 96000, BitDepth: 24, Channels: 2, Bitrate: 3000, Duration: 12.5,
	})
	files, err := l.AlbumFiles(t.Context(), album.ID)
	must(t, err)
	equal(t, "album files", files, []TrackFile{audio})
	genres, err := l.Genres(t.Context(), Range{})
	must(t, err)
	if genres.Total != 2 || genres.Items[1].Name != "Rock" || genres.Items[1].TrackCount != 1 {
		t.Errorf("got genres %+v", genres)
	}
}

func TestControlCharactersStayOut(t *testing.T) {
	l := openLibrary(t)
	f := file("new\nline/a\nb.flac", "\x01", "Two\nLines", "\x01\x02", 0)
	f.Genres = []string{"Hip\nHop\x00Pop", "\x03"}
	l.save(f)
	got := l.track(f.Path)
	equal(t, "track", []string{got.Title, got.Artist, got.ArtistID, got.Album, got.Genre}, []string{"a b", "", "", "Two Lines", "Hip Hop; Pop"})
	folders, err := l.Folders(t.Context(), "1", Range{})
	must(t, err)
	equal(t, "folder", folders.Items[0].Name, "new line")
}

func TestTrackKeepsIDWhenTagsChange(t *testing.T) {
	l := openLibrary(t)
	l.save(file("a/1.mp3", "Ann", "Old", "One", 1), file("a/2.mp3", "Ann", "Old", "Two", 2))
	before, album := l.track("a/1.mp3"), l.albums(SortTitle)[0]
	must(t, l.SetFavorite(t.Context(), before.ID, true))

	l.clock.advance(time.Hour)
	result := l.save(file("a/1.mp3", "Ann", "New", "Uno", 1), file("a/2.mp3", "Ann", "New", "Dos", 2))
	equal(t, "result", result, SaveResult{Updated: 2})
	after := l.track("a/1.mp3")
	if after.ID != before.ID || after.Title != "Uno" || !after.Favorite || !after.AddedAt.Equal(before.AddedAt) {
		t.Errorf("got %+v, before %+v", after, before)
	}
	equal(t, "albums", l.albums(SortTitle), []model.Album{{
		ID: album.ID, Title: "New", Artist: "Ann", ArtistID: album.ArtistID, TrackCount: 2, Duration: 120,
	}})
	// The album artist can change too.
	l.save(file("a/1.mp3", "Bea", "New", "Uno", 1), file("a/2.mp3", "Bea", "New", "Dos", 2))
	if got := l.albums(SortTitle); len(got) != 1 || got[0].ID != album.ID || got[0].Artist != "Bea" {
		t.Errorf("got %+v", got)
	}
}

func TestAlbumSplitsWhenSomeTracksLeave(t *testing.T) {
	l := openLibrary(t)
	l.save(file("a/1.mp3", "Ann", "Old", "One", 1), file("a/2.mp3", "Ann", "Old", "Two", 2))
	old := l.albums(SortTitle)[0]
	l.save(file("a/2.mp3", "Ann", "Other", "Two", 2))
	albums := l.albums(SortTitle)
	if albumNames(albums) != "Ann: Old, Ann: Other" || albums[0].ID != old.ID || albums[0].TrackCount != 1 {
		t.Errorf("got %+v", albums)
	}
	l.save(file("a/2.mp3", "Ann", "", "Two", 2))
	equal(t, "albums", albumNames(l.albums(SortTitle)), "Ann: Old")
}

func TestMovedFileKeepsID(t *testing.T) {
	l := openLibrary(t)
	f := file("old/1.mp3", "Ann", "Record", "One", 1)
	l.save(f)
	id, album := l.track(f.Path).ID, l.albums(SortTitle)[0].ID

	// A copy is a track of its own while the first file exists.
	duplicate := f
	duplicate.Path = "copy/1.mp3"
	equal(t, "copy", l.save(duplicate), SaveResult{Added: 1})

	l.setMissing(true, id)
	f.Path = "new/x/1.mp3"
	equal(t, "move", l.save(f), SaveResult{Moved: 1})
	if got := l.track(f.Path); got.ID != id || got.AlbumID != album || got.Missing {
		t.Errorf("got %+v, want ID %s", got, id)
	}
	_, err := l.TrackIDByPath(t.Context(), "/music/old/1.mp3")
	wantErr(t, err, ErrNotFound)

	// Untagged files are recognized only by name too.
	untagged := AudioFile{Path: "u/a.wav", Size: 10}
	l.save(untagged)
	l.setMissing(true, l.track("u/a.wav").ID)
	untagged.Path = "u/b.wav"
	equal(t, "another file", l.save(untagged), SaveResult{Added: 1})
	untagged.Path = "v/a.wav"
	equal(t, "moved file", l.save(untagged), SaveResult{Moved: 1})
}

func TestMissingTracksLeaveListsAndReturn(t *testing.T) {
	l := openLibrary(t)
	ctx := t.Context()
	f := file("a/1.mp3", "Ann", "Record", "One", 1)
	f.Genres = []string{"Rock"}
	l.save(f)
	track := l.track(f.Path)
	must(t, l.SetFavorite(ctx, track.ID, true))
	must(t, l.RecordPlay(ctx, track.ID))

	counts := func() []int {
		var out []int
		add := func(n int, err error) { must(t, err); out = append(out, n) }
		tracks, err := l.Tracks(ctx, SortTitle, Range{})
		add(len(tracks.Items)+tracks.Total, err)
		albums, err := l.Albums(ctx, SortTitle, Range{})
		add(albums.Total, err)
		artists, err := l.Artists(ctx, true, Range{})
		add(artists.Total, err)
		genres, err := l.Genres(ctx, Range{})
		add(genres.Total, err)
		favorites, err := l.Favorites(ctx, Range{})
		add(favorites.Total, err)
		played, err := l.MostPlayed(ctx, Range{})
		add(played.Total, err)
		found, err := l.SearchLibrary(ctx, "one", 5)
		add(len(found.Tracks), err)
		return out
	}
	equal(t, "before", counts(), []int{2, 1, 1, 1, 1, 1, 1})
	l.setMissing(true, track.ID, "999", "x")
	equal(t, "missing", counts(), make([]int, 7))
	// Playlists still show it.
	byID, err := l.TracksByID(ctx, []string{track.ID, "x", "999", track.ID})
	must(t, err)
	if len(byID) != 2 || !byID[0].Missing || byID[0].AlbumID != track.AlbumID {
		t.Errorf("got %+v", byID)
	}
	lengths, err := l.TrackLengths(ctx, []string{track.ID, "x", "999", track.ID})
	must(t, err)
	equal(t, "length of a missing song", lengths, map[string]float64{track.ID: 0})
	known, err := l.KnownFiles(ctx, l.folder, "")
	must(t, err)
	equal(t, "known files", known, map[string]KnownFile{f.Path: {TrackID: track.ID, Size: f.Size, ModTime: f.ModTime, Missing: true}})

	l.setMissing(false, track.ID)
	equal(t, "back", counts(), []int{2, 1, 1, 1, 1, 1, 1})
	equal(t, "track", l.track(f.Path).AlbumID, track.AlbumID)
	lengths, err = l.TrackLengths(ctx, []string{track.ID})
	must(t, err)
	equal(t, "length", lengths, map[string]float64{track.ID: track.Duration})
}

func TestUnavailableMusicFolderKeepsTracksListed(t *testing.T) {
	l := openLibrary(t)
	l.save(file("a/1.mp3", "Ann", "Record", "One", 1))
	must(t, l.SetMusicFolderAvailable(t.Context(), l.folder, false))
	page, err := l.Tracks(t.Context(), SortTitle, Range{})
	must(t, err)
	if page.Total != 1 || !page.Items[0].Missing {
		t.Errorf("got %+v", page)
	}
	folders, err := l.MusicFolders(t.Context())
	must(t, err)
	equal(t, "folders", folders, []model.MusicFolder{{ID: l.folder, Path: "/music", Name: "Music", TrackCount: 1}})
}

func TestAlbumGrouping(t *testing.T) {
	compilation := func(f AudioFile) AudioFile { f.Compilation = true; return f }
	by := func(albumArtist string, f AudioFile) AudioFile { f.AlbumArtist = albumArtist; return f }
	tests := []struct {
		name  string
		files []AudioFile
		want  string
	}{
		{"one artist in two directories", []AudioFile{
			file("a/1", "Ann", "X", "1", 1), file("b/2", "ANN", "x", "2", 2)}, "ANN: x"},
		{"guests", []AudioFile{
			file("a/1", "Ann", "X", "1", 1), file("a/2", "Ann (feat. Bob)", "X", "2", 2), file("a/3", "Ann ft. Cy", "X", "3", 3)}, "Ann: X"},
		{"several artists", []AudioFile{
			file("a/1", "Ann", "X", "1", 1), file("a/2", "Bob", "X", "2", 2)}, "Various Artists: X"},
		{"several artists in several directories", []AudioFile{
			file("a/1", "Ann", "Hits", "1", 1), file("a/2", "Bob", "Hits", "2", 2),
			file("b/1", "Cy", "Hits", "1", 1), file("b/2", "Di", "Hits", "2", 2)}, "Various Artists: Hits, Various Artists: Hits"},
		{"marked compilation", []AudioFile{
			compilation(file("a/1", "Ann", "X", "1", 1))}, "Various Artists: X"},
		{"album artist", []AudioFile{
			by("DJ", file("a/1", "Ann", "X", "1", 1)), by("DJ", file("b/2", "Bob", "X", "2", 2))}, "DJ: X"},
		{"same title by two artists", []AudioFile{
			by("Ann", file("a/1", "Ann", "X", "1", 1)), by("Bob", file("a/2", "Bob", "X", "2", 2))}, "Ann: X, Bob: X"},
		{"unknown artists", []AudioFile{
			file("a/1", "", "X", "1", 1), file("a/2", "", "X", "2", 2), file("b/1", "", "X", "3", 1)}, ": X, : X"},
		{"disc directories", []AudioFile{
			file("a/CD 1/1", "Ann", "X", "1", 1), file("a/cd2/1", "Bob", "X", "2", 1)}, "Various Artists: X"},
		{"discs in titles", []AudioFile{
			file("a/1", "Ann", "X (Disc 1)", "1", 1), file("b/1", "Ann", "X [CD 2]", "2", 1), file("c/1", "Ann", "X, Disc 3", "3", 1)}, "Ann: X"},
		{"ways to write various", []AudioFile{
			by("VA", file("a/1", "Ann", "X", "1", 1)), by("various artists", file("a/2", "Bob", "X", "2", 2))}, "Various Artists: X"},
		{"no album", []AudioFile{file("a/1", "Ann", "", "1", 1)}, ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			l := openLibrary(t)
			l.save(test.files...)
			equal(t, "albums", albumNames(l.albums(SortArtist)), test.want)
			// The outcome must not depend on when files were found.
			l = openLibrary(t)
			for _, f := range slices.Backward(test.files) {
				l.save(f)
			}
			if got := albumNames(l.albums(SortArtist)); !strings.EqualFold(got, test.want) {
				t.Errorf("one by one: got %s, want %s", got, test.want)
			}
		})
	}
}

func TestAlbumBecomesCompilationAndBack(t *testing.T) {
	l := openLibrary(t)
	l.save(file("a/1", "Ann", "X", "One", 1), file("a/2", "Ann", "X", "Two", 2))
	id := l.albums(SortTitle)[0].ID
	odd := file("a/3", "Bob", "X", "Three", 3)
	l.save(odd)
	got := l.albums(SortTitle)
	if len(got) != 1 || got[0].ID != id || got[0].Artist != variousArtists || got[0].TrackCount != 3 {
		t.Errorf("got %+v", got)
	}
	l.setMissing(true, l.track("a/3").ID)
	if got := l.albums(SortTitle); len(got) != 1 || got[0].ID != id || got[0].Artist != "Ann" {
		t.Errorf("got %+v", got)
	}
}

func TestAlbumOrderAcrossDiscs(t *testing.T) {
	l := openLibrary(t)
	l.save(
		file("a/CD 2/1", "Ann", "X", "C", 1), file("a/CD 1/10", "Ann", "X", "B", 10), file("a/CD 1/2", "Ann", "X", "A", 2),
		file("a/bonus", "Ann", "X", "Z", 0),
	)
	detail, err := l.Album(t.Context(), l.albums(SortTitle)[0].ID)
	must(t, err)
	// Without a disc number, a track belongs to the first disc, after the numbered ones.
	equal(t, "order", titles(detail.Tracks), "A, B, Z, C")
	ids, err := l.TrackIDs(t.Context(), model.PlayItem{Kind: "album", ID: detail.Album.ID})
	must(t, err)
	if len(ids) != 4 || ids[0] != detail.Tracks[0].ID || ids[3] != detail.Tracks[3].ID {
		t.Errorf("got %v", ids)
	}
}

func TestSortedLists(t *testing.T) {
	l := openLibrary(t)
	ctx := t.Context()
	add := func(p, artist, album, title string, year int, added int64) {
		f := file(p, artist, album, title, 1)
		f.Year, f.AddedAt = year, time.Unix(added, 0)
		l.save(f)
	}
	add("1", "The Zed", "Éclair", "10 Ways", 2001, 3)
	add("2", "Älva", "A Bee", "(What) Now", 1999, 1)
	add("3", "beta", "The Dog", "2 Ways", 2000, 4)
	add("4", "1st", "99", "ábc", 1990, 2)
	add("5", "", "", "!!!", 0, 5)

	for sort, want := range map[string]string{
		SortTitle:  "!!!, 2 Ways, 10 Ways, ábc, (What) Now",
		SortArtist: "ábc, (What) Now, 2 Ways, 10 Ways, !!!",
		SortAlbum:  "ábc, (What) Now, 2 Ways, 10 Ways, !!!",
		SortAdded:  "!!!, 2 Ways, 10 Ways, ábc, (What) Now",
	} {
		page, err := l.Tracks(ctx, sort, Range{})
		must(t, err)
		equal(t, "tracks by "+sort, titles(page.Items), want)
		equal(t, "total", page.Total, 5)
		page, err = l.Tracks(ctx, sort, Range{Offset: 1, Limit: 2})
		must(t, err)
		equal(t, "page of tracks by "+sort, titles(page.Items), strings.Join(strings.Split(want, ", ")[1:3], ", "))
	}
	for sort, want := range map[string]string{
		SortTitle:  "1st: 99, Älva: A Bee, beta: The Dog, The Zed: Éclair",
		SortArtist: "1st: 99, Älva: A Bee, beta: The Dog, The Zed: Éclair",
		SortYear:   "1st: 99, Älva: A Bee, beta: The Dog, The Zed: Éclair",
		SortAdded:  "beta: The Dog, The Zed: Éclair, 1st: 99, Älva: A Bee",
	} {
		equal(t, "albums by "+sort, albumNames(l.albums(sort)), want)
	}
	letters := func(list, sort string) string {
		all, err := l.Letters(ctx, list, sort)
		must(t, err)
		var out []string
		for _, one := range all {
			out = append(out, fmt.Sprint(one.Letter, one.Offset))
		}
		return strings.Join(out, " ")
	}
	equal(t, "letters of titles", letters(ListTracks, SortTitle), "#0 A3 W4")
	equal(t, "letters of artists' songs", letters(ListTracks, SortArtist), "#0 A1 B2 Z3 …4")
	equal(t, "letters of albums' songs", letters(ListTracks, SortAlbum), "#0 B1 D2 E3 …4")
	equal(t, "letters of albums", letters(ListAlbums, SortTitle), "#0 B1 D2 E3")
	equal(t, "letters of artists' albums", letters(ListAlbums, SortArtist), "#0 A1 B2 Z3")
	equal(t, "letters of artists", letters(ListArtists, SortTitle), "#0 A1 B2 Z3")
	_, err := l.Letters(ctx, ListAlbums, SortYear)
	wantErr(t, err, ErrInvalid)
	_, err = l.Tracks(ctx, SortYear, Range{})
	wantErr(t, err, ErrInvalid)
	_, err = l.Albums(ctx, "x", Range{})
	wantErr(t, err, ErrInvalid)
	page, err := l.Tracks(ctx, SortTitle, Range{Offset: 50})
	must(t, err)
	if page.Items == nil || page.Total != 5 {
		t.Errorf("got %+v past the end", page)
	}
}

func TestArtistsAndTheirTracks(t *testing.T) {
	l := openLibrary(t)
	ctx := t.Context()
	late := file("late/1", "Ann", "Late", "L1", 1)
	late.Year = 2010
	early := file("early/1", "Ann feat. Cy", "Early", "E1", 1)
	early.Year = 2000
	l.save(late, early,
		file("mix/1", "Ann", "Mix", "M1", 1), file("mix/2", "Bob", "Mix", "M2", 2),
		file("loose", "Ann", "", "S1", 0), file("other", "Dee", "", "S2", 0))

	names := func(guests bool) string {
		page, err := l.Artists(ctx, guests, Range{})
		must(t, err)
		var out []string
		for _, a := range page.Items {
			out = append(out, fmt.Sprint(a.Name, " ", a.AlbumCount, " ", a.TrackCount))
		}
		equal(t, "total", page.Total, len(out))
		return strings.Join(out, ", ")
	}
	equal(t, "artists", names(false), "Ann 2 4, Dee 0 1, Various Artists 1 2")
	equal(t, "all artists", names(true), "Ann 2 4, Bob 0 1, Dee 0 1, Various Artists 1 2")

	ann := l.track("late/1").ArtistID
	detail, err := l.Artist(ctx, ann)
	must(t, err)
	equal(t, "albums", albumNames(detail.Albums), "Ann: Early, Ann: Late")
	page, err := l.ArtistTracks(ctx, ann, Range{})
	must(t, err)
	equal(t, "tracks", titles(page.Items), "E1, L1, M1, S1")
	equal(t, "total", page.Total, 4)
	page, err = l.ArtistTracks(ctx, ann, Range{Offset: 1, Limit: 2})
	must(t, err)
	equal(t, "page", titles(page.Items), "L1, M1")
}

func TestGenres(t *testing.T) {
	l := openLibrary(t)
	ctx := t.Context()
	tagged := func(f AudioFile, genres ...string) AudioFile { f.Genres = genres; return f }
	l.save(
		tagged(file("b/1", "Bob", "Y", "B1", 1), "Jazz"),
		tagged(file("a/2", "Ann", "X", "A2", 2), "Jazz", "Pop"),
		tagged(file("a/1", "Ann", "X", "A1", 1), "jazz"),
	)
	genres, err := l.Genres(ctx, Range{})
	must(t, err)
	if len(genres.Items) != 2 || genres.Items[0].TrackCount != 3 {
		t.Fatalf("got %+v", genres)
	}
	jazz, pop := genres.Items[0], genres.Items[1]
	page, err := l.GenreTracks(ctx, jazz.ID, Range{})
	must(t, err)
	equal(t, "tracks", titles(page.Items), "A1, A2, B1")
	albums, err := l.GenreAlbums(ctx, jazz.ID, SortTitle, Range{Limit: 1})
	must(t, err)
	if albums.Total != 2 || albumNames(albums.Items) != "Ann: X" {
		t.Errorf("got %+v", albums)
	}
	l.save(tagged(file("a/2", "Ann", "X", "A2", 2), "Jazz"))
	genres, err = l.Genres(ctx, Range{})
	must(t, err)
	equal(t, "genres", genres.Items, []model.Genre{jazz})
	albums, err = l.GenreAlbums(ctx, pop.ID, SortTitle, Range{})
	must(t, err)
	equal(t, "albums left", albums.Total, 0)
}

func TestFolders(t *testing.T) {
	l := openLibrary(t)
	ctx := t.Context()
	l.save(
		file("Rock/2.mp3", "A", "", "R2", 0), file("Rock/10.mp3", "A", "", "R10", 0), file("Rock/Live/1.mp3", "A", "", "Live", 0),
		file("Rock 2/1.mp3", "A", "", "Second", 0), file("rock/1.mp3", "A", "", "Lower", 0), file("top.mp3", "A", "", "Top", 0),
	)
	other, err := l.AddMusicFolder(ctx, "/more", "")
	must(t, err)
	names := func(parent string) (out []string) {
		page, err := l.Folders(ctx, parent, Range{})
		must(t, err)
		for _, f := range page.Items {
			out = append(out, fmt.Sprint(f.Name, " ", f.TrackCount))
		}
		equal(t, "total", page.Total, len(out))
		return out
	}
	equal(t, "music folders", names(""), []string{"more 0", "Music 6"})
	top, err := l.Folders(ctx, "", Range{})
	must(t, err)
	root := top.Items[1].ID
	equal(t, "folders", names(root), []string{"rock 1", "Rock 3", "Rock 2 1"})

	children, err := l.Folders(ctx, root, Range{})
	must(t, err)
	rock := children.Items[1].ID
	tracks := func(id string, recursive bool) string {
		page, err := l.FolderTracks(ctx, id, recursive, Range{})
		must(t, err)
		equal(t, "total", page.Total, len(page.Items))
		return titles(page.Items)
	}
	equal(t, "own tracks", tracks(rock, false), "R2, R10")
	equal(t, "all tracks", tracks(rock, true), "R2, R10, Live")
	equal(t, "everything", tracks(root, true), "Top, Lower, R2, R10, Live, Second")

	for _, id := range []string{root, rock} {
		all := strings.Split(tracks(id, true), ", ")
		for offset := range len(all) + 2 {
			page, err := l.FolderTracks(ctx, id, true, Range{Offset: offset, Limit: 2})
			must(t, err)
			from := min(offset, len(all))
			equal(t, "page", titles(page.Items), strings.Join(all[from:min(from+2, len(all))], ", "))
			equal(t, "total", page.Total, len(all))
		}
	}

	live, err := l.Folders(ctx, rock, Range{})
	must(t, err)
	detail, err := l.Folder(ctx, live.Items[0].ID)
	must(t, err)
	if len(detail.Parents) != 2 || detail.Parents[0].Name != "Music" || detail.Parents[1].ID != rock || detail.Folder.Name != "Live" {
		t.Errorf("got %+v", detail)
	}
	known, err := l.KnownFiles(ctx, l.folder, "Rock")
	must(t, err)
	equal(t, "known files", len(known), 3)
	l.setMissing(true, known["Rock/Live/1.mp3"].TrackID)
	equal(t, "empty folders", names(rock), nil)
	must(t, l.RemoveMusicFolder(ctx, other.ID))
}

func TestMusicFolderChanges(t *testing.T) {
	l := openLibrary(t)
	ctx := t.Context()
	for _, p := range []string{"/music", "/music/sub", "/", "relative", ""} {
		_, err := l.AddMusicFolder(ctx, p, "")
		wantErr(t, err, ErrInvalid)
	}
	second, err := l.AddMusicFolder(ctx, "/music2/", " ")
	must(t, err)
	equal(t, "folder", second, model.MusicFolder{ID: second.ID, Path: "/music2", Name: "music2", Available: true})
	_, err = l.UpdateMusicFolder(ctx, second.ID, "/music/x", "")
	wantErr(t, err, ErrInvalid)

	var files []AudioFile
	for i := range batchSize + 20 {
		f := file(fmt.Sprintf("d%d/%d", i/9, i), "Ann", fmt.Sprint("Album ", i/9), fmt.Sprint("T", i), i)
		f.Genres = []string{"Pop"}
		files = append(files, f)
	}
	l.save(files...)
	id := l.track(files[0].Path).ID
	must(t, l.SetFavorite(ctx, id, true))
	must(t, l.RecordPlay(ctx, id))
	moved, err := l.UpdateMusicFolder(ctx, l.folder, "/mnt/music", "Moved")
	must(t, err)
	equal(t, "moved", moved.TrackCount, len(files))
	audio, err := l.TrackFile(ctx, id)
	must(t, err)
	equal(t, "path", audio.Path, filepath.FromSlash("/mnt/music/"+files[0].Path))

	must(t, l.RemoveMusicFolder(ctx, l.folder))
	checkLibrary(t, l.Store)
	for _, table := range []string{"tracks", "albums", "artists", "track_genres", "album_genres", "favorites", "plays"} {
		var n int
		must(t, l.read.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&n)) //nolint:gosec // The names are above.
		if n != 0 {
			t.Errorf("%d rows left in %s", n, table)
		}
	}
	wantErr(t, l.RemoveMusicFolder(ctx, l.folder), ErrNotFound)
	_, err = l.SaveTracks(ctx, l.folder, files[:1])
	wantErr(t, err, ErrNotFound)
}

func TestFavoritesAndPlays(t *testing.T) {
	l := openLibrary(t)
	ctx := t.Context()
	l.save(file("1", "A", "", "One", 0), file("2", "A", "", "Two", 0), file("3", "A", "", "Three", 0))
	one, two := l.track("1").ID, l.track("2").ID
	for _, id := range []string{one, one, two} {
		l.clock.advance(time.Minute)
		must(t, l.RecordPlay(ctx, id))
		must(t, l.SetFavorite(ctx, id, true))
	}
	for name, test := range map[string]struct {
		list func(context.Context, Range) (model.Page[model.Track], error)
		want string
	}{
		"favorites": {l.Favorites, "Two, One"},
		"recent":    {l.RecentlyPlayed, "Two, One"},
		"most":      {l.MostPlayed, "One, Two"},
	} {
		page, err := test.list(ctx, Range{})
		must(t, err)
		equal(t, name, titles(page.Items), test.want)
		equal(t, name, page.Total, 2)
	}
	must(t, l.SetFavorite(ctx, one, false))
	if l.track("1").Favorite || !l.track("2").Favorite {
		t.Error("the wrong track is a favorite")
	}
	wantErr(t, l.SetFavorite(ctx, "99", true), ErrNotFound)
	wantErr(t, l.RecordPlay(ctx, "x"), ErrNotFound)
}

func TestSearch(t *testing.T) {
	l := openLibrary(t)
	ctx := t.Context()
	l.save(
		file("1", "The Beatles", "Help!", "Help!", 1),
		file("2", "The Beatles", "Help!", "Yesterday", 2),
		file("3", "Beatles Revival Band", "Live", "Helpless Yesterday", 1),
		file("4", "Björk", "Début", "Human Behaviour", 1),
		file("5", "AC/DC", "Back in Black", "Hells Bells", 1),
		file("6", "R.E.M.", "Green", "Don’t Go", 1),
		file("7", "Motörhead", "Smørrebrød", "Yesterday Once More", 1),
		file("8", "हिन्दी", "1999", "東京", 1),
	)
	find := func(text string) string {
		r, err := l.SearchLibrary(ctx, text, 10)
		must(t, err)
		var artists, albums []string
		for _, a := range r.Artists {
			artists = append(artists, a.Name)
		}
		for _, a := range r.Albums {
			albums = append(albums, a.Title)
		}
		return strings.Join(artists, ", ") + " | " + strings.Join(albums, ", ") + " | " + titles(r.Tracks)
	}
	for text, want := range map[string]string{
		"beatles":           "The Beatles, Beatles Revival Band | Live, Help! | Help!, Yesterday, Helpless Yesterday",
		"The Beatles":       "The Beatles, Beatles Revival Band | Live, Help! | Help!, Yesterday, Helpless Yesterday",
		"help":              " | Help! | Help!, Helpless Yesterday, Yesterday",
		"yesterday":         " |  | Yesterday, Yesterday Once More, Helpless Yesterday",
		"yesterday beatles": " |  | Yesterday, Helpless Yesterday",
		"BJORK":             "Björk | Début | Human Behaviour",
		"debut bj":          " | Début | Human Behaviour",
		"smorrebrod":        " | Smørrebrød | Yesterday Once More",
		"acdc":              "AC/DC | Back in Black | Hells Bells",
		"ac/dc":             "AC/DC | Back in Black | Hells Bells",
		"rem":               "R.E.M. | Green | Don’t Go",
		"dont":              " |  | Don’t Go",
		"don't":             " |  | Don’t Go",
		"हिन्दी":            "हिन्दी | 1999 | 東京",
		"199":               " | 1999 | 東京",
		"東":                 " |  | 東京",
		"京":                 " |  | 東京",
		"nothing":           " |  | ",
		"":                  " |  | ",
		`"*(`:               " |  | ",
	} {
		equal(t, text, find(text), want)
	}
	// Nothing people type may be taken for query syntax.
	for _, text := range []string{`"`, "a AND", "NOT", "title:", "x*", "^y", "a\x00b", "\u0301", "\u093f", "\u0483 a", strings.Repeat("a ", 5000)} {
		find(text)
	}
	r, err := l.SearchLibrary(ctx, "yesterday", 1)
	must(t, err)
	equal(t, "limit", titles(r.Tracks), "Yesterday")
}

func TestAllSongsPlayInTheChosenOrder(t *testing.T) {
	l := openLibrary(t)
	l.save(file("d/1", "Zoe", "A", "One", 1), file("d/2", "Ann", "B", "Two", 1))
	for _, sort := range []string{"", SortTitle, SortArtist, SortAlbum, SortAdded} {
		ids, err := l.TrackIDs(t.Context(), model.PlayItem{Kind: "playlist", ID: PlaylistSongs, Sort: sort})
		must(t, err)
		page, err := l.Tracks(t.Context(), cmp.Or(sort, SortTitle), Range{})
		must(t, err)
		var shown []string
		for _, track := range page.Items {
			shown = append(shown, track.ID)
		}
		equal(t, "by "+sort, ids, shown)
	}
	_, err := l.TrackIDs(t.Context(), model.PlayItem{Kind: "playlist", ID: PlaylistSongs, Sort: "x"})
	wantErr(t, err, ErrInvalid)
}

func TestTrackIDs(t *testing.T) {
	l := openLibrary(t)
	ctx := t.Context()
	f := file("d/1", "Ann", "X", "One", 1)
	f.Genres = []string{"Pop"}
	l.save(f)
	track := l.track("d/1")
	genres, err := l.Genres(ctx, Range{})
	must(t, err)
	folders, err := l.Folders(ctx, "", Range{})
	must(t, err)
	for kind, id := range map[string]string{
		"track": track.ID, "album": track.AlbumID, "artist": track.ArtistID, "genre": genres.Items[0].ID, "folder": folders.Items[0].ID,
	} {
		ids, err := l.TrackIDs(ctx, model.PlayItem{Kind: kind, ID: id})
		must(t, err)
		equal(t, kind, ids, []string{track.ID})
		for _, unknown := range []string{"12345", "x", "-1", ""} {
			_, err = l.TrackIDs(ctx, model.PlayItem{Kind: kind, ID: unknown})
			wantErr(t, err, ErrNotFound)
		}
	}
	must(t, l.SetFavorite(ctx, track.ID, true))
	for _, id := range []string{PlaylistFavorites, PlaylistSongs} {
		ids, err := l.TrackIDs(ctx, model.PlayItem{Kind: "playlist", ID: id})
		must(t, err)
		equal(t, id, ids, []string{track.ID})
	}
	_, err = l.TrackIDs(ctx, model.PlayItem{Kind: "playlist", ID: "1"})
	wantErr(t, err, ErrNotFound)
	_, err = l.TrackIDs(ctx, model.PlayItem{Kind: "station", ID: "1"})
	wantErr(t, err, ErrInvalid)
}

func TestSaveTracksRefusesOutsidePaths(t *testing.T) {
	l := openLibrary(t)
	for _, p := range []string{"", ".", "/x", "../x", "a/../x", "a//x"} {
		_, err := l.SaveTracks(t.Context(), l.folder, []AudioFile{file(p, "", "", "T", 0)})
		wantErr(t, err, ErrInvalid)
	}
}

func TestBatchesKeepDirectoriesTogether(t *testing.T) {
	var files []AudioFile
	for i := range batchSize + 5 {
		files = append(files, AudioFile{Path: fmt.Sprint("a/", i)})
	}
	files = append(files, AudioFile{Path: "b/1"})
	equal(t, "end", batchEnd(files), batchSize+5)
	for i := range 2 * maxBatchSize {
		files = append(files, AudioFile{Path: fmt.Sprint("b/", i)})
	}
	equal(t, "end", batchEnd(files[batchSize+5:]), maxBatchSize)
}

// TestRandomChanges looks for changes whose bookkeeping is wrong in combination.
func TestRandomChanges(t *testing.T) {
	l := openLibrary(t)
	r := rand.New(rand.NewPCG(3, 4)) //nolint:gosec // A failure must be repeatable.
	pick := func(values ...string) string { return values[r.IntN(len(values))] }
	for range 25 {
		var files []AudioFile
		seen := map[string]bool{}
		for range 1 + r.IntN(12) {
			p := path.Join(pick("a", "b", "a/CD 1", "a/CD 2", "."), fmt.Sprint(r.IntN(8)))
			if seen[p] {
				continue
			}
			seen[p] = true
			f := file(p, pick("Ann", "Bob", "Ann feat. Bob", ""), pick("X", "Y", "x", ""), pick("One", "Two", "Three"), r.IntN(4))
			f.AlbumArtist = pick("", "", "", "Ann", "VA")
			f.Compilation = r.IntN(8) == 0
			f.Genres = []string{pick("Pop", "Rock", "pop; Jazz", "")}
			files = append(files, f)
		}
		l.save(files...)
		known, err := l.KnownFiles(t.Context(), l.folder, "")
		must(t, err)
		var gone, back []string
		for _, f := range known {
			switch r.IntN(6) {
			case 0:
				gone = append(gone, f.TrackID)
			case 1:
				back = append(back, f.TrackID)
			}
		}
		l.setMissing(true, gone...)
		l.setMissing(false, back...)
		if t.Failed() {
			return
		}
	}
}

func TestReadersDontWaitForSaving(t *testing.T) {
	l := openLibrary(t)
	files := syntheticFiles(700)
	var saving sync.WaitGroup
	done := make(chan struct{})
	saving.Go(func() {
		defer close(done)
		if _, err := l.SaveTracks(t.Context(), l.folder, files); err != nil {
			t.Error(err)
		}
	})
	last := 0
	for running := true; running; {
		select {
		case <-done:
			running = false
		default:
		}
		page, err := l.Tracks(t.Context(), SortTitle, Range{Limit: 1000})
		must(t, err)
		// Each picture must be complete, with batches in full.
		if page.Total != len(page.Items) || page.Total < last {
			t.Fatalf("total is %d for %d tracks, after %d", page.Total, len(page.Items), last)
		}
		last = page.Total
	}
	saving.Wait()
	equal(t, "tracks", last, len(files))
}

func TestSaveTracksStopsWithContext(t *testing.T) {
	l := openLibrary(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := l.SaveTracks(ctx, l.folder, syntheticFiles(10))
	wantErr(t, err, context.Canceled)
}
