package store

import (
	"fmt"
	"slices"
	"strings"
	"testing"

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
