package tags

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"go.senan.xyz/taglib"

	"github.com/ethanpil/yamusi/internal/charset"
)

// maxText keeps a file with nonsense in its tags from filling the database. Real names are far
// shorter.
const maxText = 1000

// fromTags picks what yamusi uses out of a file's tags, whose names are in upper case.
func fromTags(tags map[string][]string) Info {
	info := Info{
		Title:       text(tags, taglib.Title),
		Artist:      text(tags, taglib.Artist, taglib.Artists),
		AlbumArtist: text(tags, taglib.AlbumArtist, "ALBUM ARTIST"),
		Album:       text(tags, taglib.Album),
		Genres:      genres(tags[taglib.Genre]),
		Compilation: isTrue(text(tags, taglib.Compilation)),
		Year:        year(tags),
		Disc:        number(text(tags, taglib.DiscNumber)),
		Number:      number(text(tags, taglib.TrackNumber)),
	}
	garbled := []*string{&info.Title, &info.Artist, &info.AlbumArtist, &info.Album}
	for i := range info.Genres {
		garbled = append(garbled, &info.Genres[i])
	}
	charset.Repair(garbled...)
	return info
}

// text returns the first of the named tags that isn't blank. Several values, such as two artists,
// are joined for display.
func text(tags map[string][]string, names ...string) string {
	for _, name := range names {
		var parts []string
		for _, value := range tags[name] {
			if value = strings.TrimSpace(value); value != "" {
				parts = append(parts, value)
			}
		}
		if len(parts) > 0 {
			return shorten(strings.Join(parts, ", "))
		}
	}
	return ""
}

func genres(values []string) []string {
	var out []string
	for _, value := range values[:min(len(values), 20)] {
		if value = strings.TrimSpace(value); value != "" {
			out = append(out, shorten(value))
		}
	}
	return out
}

// shorten cuts long text between two characters.
func shorten(s string) string {
	if len(s) <= maxText {
		return s
	}
	cut := maxText
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// year returns the year of the release, or of the original one if only that is tagged.
func year(tags map[string][]string) int {
	for _, name := range []string{taglib.Date, "YEAR", taglib.ReleaseDate, taglib.OriginalDate} {
		date := text(tags, name)
		if len(date) < 4 {
			continue
		}
		if y, err := strconv.Atoi(date[:4]); err == nil && y >= 1000 {
			return y
		}
	}
	return 0
}

// number reads numbers such as "3" and "3/12". Anything else counts as not tagged.
func number(s string) int {
	s, _, _ = strings.Cut(s, "/")
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < 0 || n > 99999 {
		return 0
	}
	return n
}

func isTrue(s string) bool {
	return s == "1" || strings.EqualFold(s, "true") || strings.EqualFold(s, "yes")
}
