package store

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/ethanpil/yamusi/internal/model"
)

func self(name string) string { return name }

func TestNamed(t *testing.T) {
	long := strings.Repeat("Donaudampfschifffahrt", 200)
	names := []string{
		"Movie night", "Night", "Good night", "Nightcap", "L’estate a casa", "Caffè è pronto", "AC/DC live", "R.E.M.",
		"\u05d4\u05dc\u05d9\u05dc\u05d4",              // הלילה
		"\u05dc\u05d9\u05dc\u05d4 \u05d8\u05d5\u05d1", // לילה טוב
		"\u05e9\u05c1\u05b8\u05dc\u05d5\u05b9\u05dd",  // שָׁלוֹם
		"\u05d7\u05d3\u05e9\u05d5\u05ea \u05d1-8",     // חדשות ב-8
		"夜の街", "HDMI 1", "HDMI 10", "!!!", "\U0001f680", "\u202eThgin\u0000", "", long, "NOT \"x\" OR (y*)",
	}
	for text, want := range map[string]string{
		"night":                          "Night, Nightcap, Movie night, Good night",
		"NIGHT mov":                      "Movie night",
		"estate":                         "L’estate a casa",
		"l'estate":                       "L’estate a casa",
		"caffe e":                        "Caffè è pronto",
		"acdc":                           "AC/DC live",
		"rem":                            "R.E.M.",
		"\u05dc\u05d9\u05dc\u05d4":       "\u05dc\u05d9\u05dc\u05d4 \u05d8\u05d5\u05d1, \u05d4\u05dc\u05d9\u05dc\u05d4", // The word itself comes before the one with "the".
		"\u05e9\u05dc\u05d5\u05de":       "\u05e9\u05c1\u05b8\u05dc\u05d5\u05b9\u05dd",
		"\u05d7\u05d3\u05e9\u05d5\u05ea": "\u05d7\u05d3\u05e9\u05d5\u05ea \u05d1-8",
		"街":                              "夜の街",
		"夜街":                             "",
		"hdmi 1":                         "HDMI 1, HDMI 10",
		"!!!":                            "!!!",
		"\U0001f680":                     "\U0001f680",
		"thgin":                          "\u202eThgin\u0000",
		long:                             long,
		long + "x":                       "",
		`NOT "x"`:                        `NOT "x" OR (y*)`,
		"":                               "", " ": "", "\u05b8": "", `"`: "", "*": "", "\x00": "",
	} {
		page := Named(names, text, 10, self)
		equal(t, fmt.Sprintf("%.40q", text), strings.Join(page.Items, ", "), want)
		if page.Total != len(page.Items) || page.Items == nil {
			t.Errorf("%.40q: %d of %d", text, len(page.Items), page.Total)
		}
	}
	page := Named(names, "night", 2, self)
	equal(t, "limited", strings.Join(page.Items, ", "), "Night, Nightcap")
	equal(t, "all of them", page.Total, 4)
	equal(t, "an empty list", len(Named(nil, "night", 2, self).Items), 0)
}

// Playlists, inputs, and the like must be found by the same rules as songs, although no index helps with them.
func TestNamedAgreesWithTheIndex(t *testing.T) {
	l := openLibrary(t)
	titles := []string{"AC/DC", "Ode an die Freude", "The Wall 2", "The Wall 10", "\u05d5\u05d4\u05dc\u05d9\u05dc\u05d4", "\u05dc\u05e8\u05d5\u05de\u05d0", "a.b.c", "Don't"}
	for _, title := range scriptTitles {
		titles = append(titles, cleanText(title))
	}
	slices.Sort(titles)
	var texts []string
	for i, title := range titles {
		l.save(file(fmt.Sprint(i), "", "", title, 1))
		letters := []rune(title)
		for n := range letters {
			texts = append(texts, string(letters[:n+1]), string(letters[n:]))
		}
	}
	for _, text := range append(texts, "the", "a", "l'e", "\u05dc\u05d9\u05dc \u05d5", "1", "2", "10", "wall 1", "b", "e", "c b") {
		found, err := l.SearchLibrary(t.Context(), text, 100)
		must(t, err)
		page := Named(titles, text, 100, self)
		var want []string
		for _, track := range found.Tracks {
			want = append(want, track.Title)
		}
		slices.Sort(want)
		slices.Sort(page.Items)
		if !slices.Equal(page.Items, want) {
			t.Errorf("%q finds %q, but songs %q", text, page.Items, want)
		}
		equal(t, fmt.Sprintf("count of %q", text), found.Counts.Tracks, model.Count{Total: len(want)})
	}
}

func TestSearchCounts(t *testing.T) {
	l := openLibrary(t)
	ctx := t.Context()
	var files []AudioFile
	for i := range maxCount + 1 {
		title := fmt.Sprint("Night ", i)
		if i < 30 {
			title = fmt.Sprint("Moon ", i)
		}
		if i < 3 {
			title = fmt.Sprint("\u05d4\u05dc\u05d9\u05dc\u05d4 ", i)
		}
		files = append(files, file(fmt.Sprintf("%d.flac", i), fmt.Sprint("Ann ", i%40), fmt.Sprint("Moon ", i/500), title, i%500))
	}
	l.save(files...)
	counts := func(text string, limit int) model.SearchCounts {
		t.Helper()
		found, err := l.SearchLibrary(ctx, text, limit)
		must(t, err)
		if len(found.Tracks) > limit || found.Counts.Tracks.Total < len(found.Tracks) {
			t.Errorf("%q: %d songs, counted %+v", text, len(found.Tracks), found.Counts.Tracks)
		}
		return found.Counts
	}
	equal(t, "every song", counts("ann", 1), model.SearchCounts{
		Artists: model.Count{Total: 40}, Albums: counts("ann", 1).Albums, Tracks: model.Count{Total: maxCount, More: true},
	})
	equal(t, "by the title", counts("night", 5).Tracks, model.Count{Total: maxCount + 1 - 30})
	equal(t, "with a prefix", counts("\u05dc\u05d9\u05dc\u05d4", 1).Tracks, model.Count{Total: 3})
	equal(t, "nothing", counts("zzz", 5), model.SearchCounts{})
	equal(t, "no words", counts(" ", 5), model.SearchCounts{})

	// Exactly as many as the most that are counted, and songs that are gone.
	must(t, l.SetTracksMissing(ctx, []string{l.track("0.flac").ID}, true))
	equal(t, "without a missing one", counts("ann", 1).Tracks, model.Count{Total: maxCount})
	equal(t, "with a prefix", counts("\u05dc\u05d9\u05dc\u05d4", 1).Tracks, model.Count{Total: 2})
}

func genreNames(found model.SearchResult) string {
	var names []string
	for _, g := range found.Genres {
		names = append(names, g.Name)
	}
	return strings.Join(names, ", ")
}

// folderNames also has the folder around each, as in "One < Ann".
func folderNames(found model.SearchResult) string {
	var names []string
	for _, f := range found.Folders {
		names = append(names, strings.TrimSuffix(f.Name+" < "+f.ParentName, " < "))
	}
	return strings.Join(names, ", ")
}

func TestSearchGenresAndFolders(t *testing.T) {
	l := openLibrary(t)
	ctx := t.Context()
	const night = "\u05d4\u05dc\u05d9\u05dc\u05d4" // הלילה
	song := func(path string, genres ...string) AudioFile {
		f := file(path, "Ann", "", path, 1)
		f.Genres = genres
		return f
	}
	l.save(
		song("Ann/Best/CD 1/a", "Hip-Hop", "Rock"), song("Ann/Best/CD 1/b", "Rock"), song("Bob/Best/CD 1/a", "Rock & Roll"),
		song("Bob/Caff\u00e8/a", "Punk Rock"), song("AC-DC/a", "Drum'n'Bass"), song(night+"/a", night), song("Gone/a", "Gone"),
	)
	search := func(text string) model.SearchResult {
		t.Helper()
		found, err := l.SearchLibrary(ctx, text, 20)
		must(t, err)
		return found
	}
	for text, want := range map[string][2]string{
		"rock":                     {"Rock, Rock & Roll, Punk Rock", ""},
		"roll roc":                 {"Rock & Roll", ""},
		"hiphop":                   {"Hip-Hop", ""},
		"caffe":                    {"", "Caff\u00e8 < Bob"},
		"acdc":                     {"", "AC-DC < Music"},
		"music":                    {"", "Music"},
		"ann best":                 {"", ""}, // Only the name counts, not the way to it.
		"\u05dc\u05d9\u05dc\u05d4": {night, night + " < Music"},
		"gone":                     {"Gone", "Gone < Music"},
		"zzz":                      {"", ""}, "": {"", ""}, " ": {"", ""},
	} {
		found := search(text)
		equal(t, "genres for "+text, genreNames(found), want[0])
		equal(t, "folders for "+text, folderNames(found), want[1])
		equal(t, "count for "+text, [2]int{found.Counts.Genres.Total, found.Counts.Folders.Total}, [2]int{len(found.Genres), len(found.Folders)})
	}
	// The one with more songs comes first.
	discs := search("cd 1").Folders
	if len(discs) != 2 || discs[0].TrackCount != 2 || discs[1].TrackCount != 1 || discs[0].ParentName != "Best" || discs[0].ParentID == discs[1].ParentID {
		t.Errorf("discs = %+v", discs)
	}

	// Without songs, they are gone, but they come back with them.
	gone := l.track("Gone/a").ID
	l.setMissing(true, gone)
	if found := search("gone"); len(found.Genres)+len(found.Folders) != 0 || found.Counts != (model.SearchCounts{}) {
		t.Errorf("found empty ones: %+v", found)
	}
	l.setMissing(false, gone)
	equal(t, "back again", folderNames(search("gone")), "Gone < Music")

	must(t, second(l.UpdateMusicFolder(ctx, l.folder, "/music", "Records")))
	checkLibrary(t, l.Store)
	equal(t, "by the old name", folderNames(search("music")), "")
	equal(t, "by the new name", folderNames(search("records")), "Records")
	equal(t, "inside of it", folderNames(search("gone")), "Gone < Records")
	must(t, l.RemoveMusicFolder(ctx, l.folder))
	checkLibrary(t, l.Store)
	equal(t, "after the removal", search("cd").Counts, model.SearchCounts{})
}

// Genres and folders must be found by the same rules as everything else.
func TestGenresAndFoldersAgreeWithNamed(t *testing.T) {
	l := openLibrary(t)
	var (
		names []string
		texts = []string{"the", "a", "l'e", "1", "wall 1", "music"}
	)
	for _, title := range scriptTitles {
		names = append(names, strings.ReplaceAll(cleanText(title), "/", "-"))
	}
	names = append(names, "The Wall 2", "The Wall 10", "AC-DC")
	slices.Sort(names)
	for _, name := range names {
		f := file(name+"/a", "", "", "x", 1)
		f.Genres = []string{name}
		l.save(f)
		letters := []rune(name)
		texts = append(texts, name, string(letters[:len(letters)/2+1]), string(letters[len(letters)/2:]), string(letters[:1]))
	}
	folders := append(slices.Clone(names), "Music")
	for _, text := range texts {
		found, err := l.SearchLibrary(t.Context(), text, 100)
		must(t, err)
		var genres, dirs []string
		for _, g := range found.Genres {
			genres = append(genres, g.Name)
		}
		for _, f := range found.Folders {
			dirs = append(dirs, f.Name)
		}
		for what, lists := range map[string][2][]string{
			"genres": {genres, Named(names, text, 100, self).Items}, "folders": {dirs, Named(folders, text, 100, self).Items},
		} {
			slices.Sort(lists[0])
			slices.Sort(lists[1])
			if !slices.Equal(lists[0], lists[1]) {
				t.Errorf("%q finds the %s %q, want %q", text, what, lists[0], lists[1])
			}
		}
	}
}

// A library from version 0.0.1 is searched without a new scan.
func TestSearchInOldDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	db, err := sql.Open("sqlite", dsn(path, "_txlock=immediate"))
	must(t, err)
	old := fstest.MapFS{}
	steps, err := loadMigrations(migrationFiles)
	must(t, err)
	for _, step := range steps[:8] {
		old["migrations/"+step.name] = &fstest.MapFile{Data: []byte(step.sql)}
	}
	must(t, migrate(t.Context(), db, old))
	_, err = db.ExecContext(t.Context(), `
		INSERT INTO music_folders (id, path, name) VALUES (1, '/music', 'Music');
		INSERT INTO directories (id, music_folder_id, parent_id, path, name, tree_key, track_count) VALUES
			(1, 1, NULL, '', 'Music', '', 3), (2, 1, 1, 'The Café', 'The Café', 'x', 3), (3, 1, 1, 'Café old', 'Café old', 'y', 0);
		INSERT INTO genres (id, key, name, sort_key, track_count) VALUES (1, 'cafe jazz', 'Café Jazz', 'cafe jazz', 3);`)
	must(t, err)
	must(t, db.Close())

	s := openAt(t, path)
	found, err := s.SearchLibrary(t.Context(), "cafe", 20)
	must(t, err)
	equal(t, "genres", genreNames(found), "Café Jazz")
	equal(t, "folders", folderNames(found), "The Café < Music")
	// The article doesn't count at the start of a name.
	var key string
	must(t, s.read.QueryRowContext(t.Context(), "SELECT sort_key FROM directories WHERE id = 2").Scan(&key))
	equal(t, "sort key", key, "cafe")
}
