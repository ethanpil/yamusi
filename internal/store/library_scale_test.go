package store

import (
	"database/sql"
	"flag"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/ethanpil/yamusi/internal/model"
)

// Run the full size with:
//
//	go test ./internal/store -run TestLibraryScale -library-tracks 200000 -v
var libraryTracks = flag.Int("library-tracks", 500, "tracks in TestLibraryScale. Time limits apply from 100000")

const (
	queryLimit = 50 * time.Millisecond
	buildLimit = 90 * time.Second
)

var vocabulary = strings.Fields(`love night day river stone blue black light dark heart fire water moon sun star road
	home time dream dance rain storm summer winter city street little big old new last first good bad sweet bitter
	golden silver broken silent burning falling rising wild free lonely crazy happy sad deep high low far near
	the a in of on with without over under
	notte città perché l'estate אהבה לילה הלילה לרומא ночь 東京 夜の街 사랑해`)

func phrase(r *rand.Rand, n int) string {
	parts := make([]string, n)
	for i := range parts {
		// Squaring makes some words much more common than others, as in real titles.
		x := r.Float64()
		word := vocabulary[int(x*x*float64(len(vocabulary)))]
		first, size := utf8.DecodeRuneInString(word)
		parts[i] = string(unicode.ToUpper(first)) + word[size:]
	}
	return strings.Join(parts, " ")
}

// syntheticFiles makes up a library with 14 tracks per album, a big genre, and compilations.
func syntheticFiles(n int) []AudioFile {
	r := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // Test data must be the same every time.
	files := make([]AudioFile, 0, n)
	for album := 0; len(files) < n; album++ {
		artist := fmt.Sprintf("%s %d", phrase(r, 2), r.IntN(n/60+1))
		f := AudioFile{
			AlbumArtist: artist, Album: phrase(r, 3), Year: 1960 + r.IntN(60), Format: "flac",
			SampleRate: 44100, BitDepth: 16, Channels: 2, Bitrate: 900,
			Genres: []string{"Rock"}, ModTime: time.Unix(int64(album), 0), AddedAt: time.Unix(int64(album)*1000, 0),
		}
		if album%2 == 1 {
			f.Genres = []string{fmt.Sprint("Genre ", r.IntN(80)), "Other"}
		}
		if album%10 == 0 {
			f.AlbumArtist = "Various Artists"
		}
		dir := fmt.Sprintf("%s/%s %d", artist, f.Album, album)
		for number := 1; number <= 14 && len(files) < n; number++ {
			f.Artist = artist
			if album%10 == 0 {
				f.Artist = fmt.Sprintf("%s %d", phrase(r, 2), r.IntN(n/60+1))
			}
			f.Title, f.Number = phrase(r, 1+r.IntN(4)), number
			f.Duration, f.Size = 120+r.Float64()*200, 20_000_000+r.Int64N(10_000_000)
			f.Path = fmt.Sprintf("%s/%02d %s.flac", dir, number, f.Title)
			files = append(files, f)
		}
	}
	return files
}

func TestLibraryScale(t *testing.T) {
	s, _ := openTest(t)
	ctx := t.Context()
	n := *libraryTracks
	files := syntheticFiles(n)
	folder, err := s.AddMusicFolder(ctx, "/music", "")
	must(t, err)

	start := time.Now()
	result, err := s.SaveTracks(ctx, folder.ID, files)
	must(t, err)
	built := time.Since(start)
	t.Logf("saved %d tracks in %v", n, built)
	if result.Added != n {
		t.Fatalf("added %d tracks, want %d", result.Added, n)
	}
	if n >= 100_000 && built > buildLimit {
		t.Errorf("building took %v, want at most %v", built, buildLimit)
	}
	checkLibrary(t, s)

	repeat := 1
	if n >= 100_000 {
		repeat = 3
	}
	for _, q := range scaleQueries(t, s, folder.ID, n) {
		t.Run(q.name, func(t *testing.T) {
			// Another program can slow down any one of the repetitions, so the best counts.
			best := time.Hour
			for range repeat {
				start := time.Now()
				must(t, q.run())
				best = min(best, time.Since(start))
			}
			t.Log(best)
			if n >= 100_000 && best > queryLimit {
				t.Errorf("took %v, want at most %v", best, queryLimit)
			}
		})
	}
}

type scaleQuery struct {
	name string
	run  func() error
}

func scaleQueries(t *testing.T, s *Store, folderID string, n int) []scaleQuery {
	ctx := t.Context()
	first, deep := Range{Limit: 100}, Range{Offset: n * 9 / 10, Limit: 100}
	id := func(query string) string {
		var id int64
		must(t, s.read.QueryRowContext(ctx, query).Scan(&id))
		return formatID(id)
	}
	rock := id("SELECT id FROM genres WHERE key = 'rock'")
	various := id("SELECT id FROM artists WHERE key = 'various artists'")
	root := id("SELECT id FROM directories WHERE path = ''")
	leaf := id("SELECT max(id) FROM directories")
	album := id("SELECT max(id) FROM albums")

	var out []scaleQuery
	add := func(name string, run func() error) { out = append(out, scaleQuery{name, run}) }
	for name, r := range map[string]Range{"first": first, "deep": deep} {
		for sort := range trackOrders {
			add("tracks/"+sort+"/"+name, func() error { return second(s.Tracks(ctx, sort, r)) })
		}
		for sort := range albumOrders {
			r := Range{Offset: r.Offset / 14, Limit: 100}
			add("albums/"+sort+"/"+name, func() error { return second(s.Albums(ctx, sort, r)) })
			add("genre albums/"+sort+"/"+name, func() error { return second(s.GenreAlbums(ctx, rock, sort, r)) })
		}
		small := Range{Offset: r.Offset / 60, Limit: 100}
		add("artists/"+name, func() error { return second(s.Artists(ctx, false, small)) })
		add("artists and guests/"+name, func() error { return second(s.Artists(ctx, true, small)) })
		add("folders/"+name, func() error { return second(s.Folders(ctx, root, small)) })
		add("folder tracks/"+name, func() error { return second(s.FolderTracks(ctx, root, true, r)) })
		add("genre tracks/"+name, func() error {
			return second(s.GenreTracks(ctx, rock, Range{Offset: r.Offset / 2, Limit: 100}))
		})
		add("artist tracks/"+name, func() error {
			return second(s.ArtistTracks(ctx, various, Range{Offset: r.Offset / 10, Limit: 100}))
		})
	}
	for key := range letterKeys {
		add("letters/"+key[0]+"/"+key[1], func() error { return second(s.Letters(ctx, key[0], key[1])) })
	}
	add("genres", func() error { return second(s.Genres(ctx, first)) })
	add("album", func() error { return second(s.Album(ctx, album)) })
	add("artist", func() error { return second(s.Artist(ctx, various)) })
	add("folder", func() error { return second(s.Folder(ctx, leaf)) })
	add("known files in a directory", func() error { return second(s.KnownFiles(ctx, folderID, "Love Love 1")) })
	for _, text := range []string{"l", "lo", "love", "the love", "love night", "love n", "rock", "various", "a",
		"blue river stone", "genre", "zzz", "the", "1", "love night day river stone blue", "estate", "\u05d0\u05d4\u05d1", "\u05dc\u05d9\u05dc\u05d4", "\u05e8\u05d5\u05de\u05d0", "\u05dc\u05d9 \u05e8\u05d5\u05de", "夜", "夜の", "사"} {
		add("search/"+text, func() error { return second(s.SearchLibrary(ctx, text, 20)) })
	}
	return out
}

func second[T any](_ T, err error) error { return err }

// TestLibraryPlans makes sure that no list reads or sorts a whole table.
func TestLibraryPlans(t *testing.T) {
	s, _ := openTest(t)
	ctx := t.Context()
	folder, err := s.AddMusicFolder(ctx, "/music", "")
	must(t, err)
	must(t, second(s.SaveTracks(ctx, folder.ID, syntheticFiles(50))))

	plans := map[string]query{
		"album tracks":  albumTracks(1).ids,
		"artist tracks": artistTracks(1).ids,
		"genre tracks":  genreTracks(1).ids,
		"artists":       {artistColumns + "WHERE main = 1 ORDER BY sort_key, id", nil},
		"guests":        {artistColumns + "WHERE track_count > 0 ORDER BY sort_key, id", nil},
		"folders":       {folderColumns + "WHERE parent_id = 1 AND track_count > 0 ORDER BY tree_key, id", nil},
		"files":         {"SELECT id FROM tracks WHERE directory_id = ? AND missing = 0 ORDER BY file_key, id", []any{1}},
	}
	must(t, s.readTx(ctx, func(tx *sql.Tx) error {
		list, err := treeTracks(ctx, tx, 1, 0)
		plans["folder tracks"] = list.ids
		return err
	}))
	for sort, order := range trackOrders {
		plans["tracks by "+sort] = query{"SELECT id FROM tracks WHERE missing = 0 ORDER BY " + order, nil}
	}
	for sort, order := range albumOrders {
		plans["albums by "+sort] = query{albumColumns + "WHERE track_count > 0 ORDER BY " + order, nil}
	}
	for key := range letterKeys {
		plans["letters of "+key[0]+" by "+key[1]], _ = lettersQuery(key[0], key[1])
	}
	for _, table := range []searchTable{searchTracks, searchAlbums, searchArtists, searchGenres, searchFolders} {
		plans["names of "+table.table] = table.stages(newSearch("love"))[0]
	}
	for name, q := range plans {
		q = q.paged(Range{})
		if strings.HasPrefix(name, "names of") {
			q = plans[name]
		}
		steps, err := queryAll(ctx, s.read, func(row scanner) (string, error) {
			var (
				id, parent, unused int
				detail             string
			)
			err := row.Scan(&id, &parent, &unused, &detail)
			return detail, err
		}, "EXPLAIN QUERY PLAN "+q.sql, q.args...)
		must(t, err)
		plan := strings.Join(steps, "\n")
		if strings.Contains(plan, "TEMP B-TREE") {
			t.Errorf("%s sorts:\n%s", name, plan)
		}
		for _, step := range steps {
			if strings.HasPrefix(step, "SCAN") && !strings.Contains(step, "USING") && !strings.Contains(step, "(subquery") {
				t.Errorf("%s reads a whole table:\n%s", name, plan)
			}
		}
	}
}

// checkLibrary compares everything that is derived with what the tracks say.
func checkLibrary(t *testing.T, s *Store) {
	t.Helper()
	checks := map[string]string{
		"album counts": `SELECT count(*) FROM albums a WHERE track_count <>
			(SELECT count(*) FROM tracks WHERE album_id = a.id AND missing = 0)`,
		"albums without tracks": `SELECT count(*) FROM albums a WHERE NOT EXISTS (SELECT 1 FROM tracks WHERE album_id = a.id)`,
		"artist track counts": `SELECT count(*) FROM artists r WHERE track_count <>
			(SELECT count(*) FROM tracks t LEFT JOIN albums a ON a.id = t.album_id
			 WHERE t.artist_id = r.id AND t.missing = 0 AND a.artist_id IS NOT r.id) +
			(SELECT count(*) FROM albums a CROSS JOIN tracks t ON t.album_id = a.id WHERE a.artist_id = r.id AND t.missing = 0)`,
		"artist album counts": `SELECT count(*) FROM artists r WHERE album_count <>
			(SELECT count(*) FROM albums WHERE artist_id = r.id AND track_count > 0)`,
		"artists without anything": `SELECT count(*) FROM artists r WHERE NOT EXISTS (SELECT 1 FROM tracks WHERE artist_id = r.id)
			AND NOT EXISTS (SELECT 1 FROM albums WHERE artist_id = r.id)`,
		"appearances": `SELECT count(*) FROM tracks t LEFT JOIN albums a ON a.id = t.album_id WHERE appearance <>
			CASE WHEN a.id IS NULL THEN 2 WHEN a.artist_id IS t.artist_id THEN 0 ELSE 1 END`,
		"genre counts": `SELECT count(*) FROM genres g WHERE track_count <>
			(SELECT count(*) FROM track_genres WHERE genre_id = g.id)`,
		"genres of missing tracks": `SELECT count(*) FROM track_genres g JOIN tracks t ON t.id = g.track_id WHERE t.missing = 1`,
		"genre order": `SELECT count(*) FROM track_genres g JOIN tracks t ON t.id = g.track_id LEFT JOIN albums a ON a.id = t.album_id
			WHERE g.play_key <> coalesce(a.artist_sort_key, t.artist_sort_key) || char(1) || t.album_sort_key`,
		"album order": `SELECT count(*) FROM tracks t JOIN albums a ON a.id = t.album_id
			WHERE t.album_sort_key NOT GLOB replace(replace(a.sort_key, '[', '?'), ']', '?') || char(1) || printf('%010d', a.id) || '*'`,
		"folder counts": `SELECT count(*) FROM directories d WHERE parent_id IS NULL AND track_count <>
			(SELECT count(*) FROM tracks WHERE music_folder_id = d.music_folder_id AND missing = 0)`,
		"subfolder counts": `SELECT count(*) FROM (SELECT d.track_count AS n,
			(SELECT count(*) FROM tracks WHERE directory_id = d.id AND missing = 0) +
			(SELECT coalesce(sum(track_count), 0) FROM directories WHERE parent_id = d.id) AS want
			FROM directories d) WHERE n <> want`,
		"track index":  `SELECT (SELECT count(*) FROM tracks) - (SELECT count(*) FROM tracks_fts)`,
		"album index":  `SELECT (SELECT count(*) FROM albums) - (SELECT count(*) FROM albums_fts)`,
		"artist index": `SELECT (SELECT count(*) FROM artists) - (SELECT count(*) FROM artists_fts)`,
		"genre index":  `SELECT (SELECT count(*) FROM genres) - (SELECT count(*) FROM genres_fts)`,
		"folder index": `SELECT (SELECT count(*) FROM directories) - (SELECT count(*) FROM directories_fts)`,
		"folder names": `SELECT count(*) FROM directories WHERE sort_key <> sort_key(name)`,
	}
	for name, sql := range checks {
		var wrong int
		must(t, s.read.QueryRowContext(t.Context(), sql).Scan(&wrong))
		if wrong != 0 {
			t.Errorf("%s: %d wrong", name, wrong)
		}
	}
}

// BenchmarkSearchLibrary measures a search as people type it.
func BenchmarkSearchLibrary(b *testing.B) {
	s, err := Open(b.Context(), b.TempDir()+"/"+FileName)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { s.Close() })
	folder, err := s.AddMusicFolder(b.Context(), "/music", "")
	if err != nil {
		b.Fatal(err)
	}
	if _, err := s.SaveTracks(b.Context(), folder.ID, syntheticFiles(*libraryTracks)); err != nil {
		b.Fatal(err)
	}
	var result model.SearchResult
	for b.Loop() {
		if result, err = s.SearchLibrary(b.Context(), "love ni", 20); err != nil {
			b.Fatal(err)
		}
	}
	if len(result.Tracks) == 0 {
		b.Error("found nothing")
	}
}
