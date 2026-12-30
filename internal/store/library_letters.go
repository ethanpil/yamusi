package store

import (
	"context"
	"fmt"
	"strings"
	"unicode"

	"github.com/ethanpil/yamusi/internal/model"
)

// Lists that Letters knows.
const (
	ListArtists = "artists"
	ListAlbums  = "albums"
	ListTracks  = "tracks"
)

// letterKeys has the table, the condition, and the first sort key of each list with letters. They
// must match the indexes, and the orders of Artists, Albums, and Tracks.
var letterKeys = map[[2]string][3]string{
	{ListArtists, SortTitle}: {"artists", "main = 1", "sort_key"},
	{ListAlbums, SortTitle}:  {"albums", "track_count > 0", "sort_key"},
	{ListAlbums, SortArtist}: {"albums", "track_count > 0", "artist_sort_key"},
	{ListTracks, SortTitle}:  {"tracks", "missing = 0", "sort_key"},
	{ListTracks, SortArtist}: {"tracks", "missing = 0", "artist_sort_key"},
	{ListTracks, SortAlbum}:  {"tracks", "missing = 0", "album_sort_key"},
}

// Letters returns where each first letter begins in a list that Artists (without guests), Albums,
// or Tracks returns with this sort. It leaves out letters without items.
func (s *Store) Letters(ctx context.Context, list, sort string) ([]model.Letter, error) {
	q, ok := lettersQuery(list, sort)
	if !ok {
		return nil, fmt.Errorf("list letters: %w: there are no letters for %s by %s", ErrInvalid, list, sort)
	}
	counts, err := queryAll(ctx, s.read, scanInt, q.sql, q.args...)
	if err != nil {
		return nil, fmt.Errorf("list letters: %w", err)
	}
	letters := []model.Letter{}
	offset := 0
	for i, count := range counts {
		if count > 0 {
			letters = append(letters, model.Letter{Letter: letterNames[i], Offset: offset})
		}
		offset += int(count)
	}
	return letters, nil
}

// letterStarts are the first characters of the letters after "#", in the order of sort keys. What isn't
// in the list, such as Turkish "ə", counts to the letter before it. Scripts with too many letters, or
// few songs, are one letter.
var letterStarts = []rune("abcdefghijklmnopqrstuvwxyz" + "αβγδεζηθικλμνξοπρστυφχψω" +
	"абвгдежзиклмнопрстуфхцчшщъыьэюяђєѕіјљњћџ" + "ա" + // The last one is Armenian.
	"\u05d0\u05d1\u05d2\u05d3\u05d4\u05d5\u05d6\u05d7\u05d8\u05d9\u05db\u05dc\u05de\u05e0\u05e1\u05e2\u05e4\u05e6\u05e7\u05e8\u05e9\u05ea" + // Hebrew
	"\u0627\u0628\u062a\u062b\u062c\u062d\u062e\u062f\u0630\u0631\u0632\u0633\u0634\u0635\u0636\u0637\u0638\u0639\u063a" + // Arabic
	"\u0641\u0642\u0643\u0644\u0645\u0646\u0647\u0648\u064a\u067e\u0686\u0698\u06af" +
	"अঅਅઅଅஅఅಅഅ" + // India
	"กა" + // Thai and Georgian
	"あア漢가나다라마바사아자차카타파하")

// unnamed is where empty names start, and signs that no script has.
const unnamed = "\ue000"

// letterBounds are the sort keys at which the letters begin.
var letterBounds = func() []string {
	bounds := make([]string, 0, len(letterStarts)+1)
	for _, r := range letterStarts {
		if r == '漢' {
			r = 0x3400 // The first of all Chinese characters. This one is only the best known.
		}
		bounds = append(bounds, string(r))
	}
	return append(bounds, unnamed)
}()

// letterNames are the names of "#", letterStarts, and the empty names.
var letterNames = func() []string {
	names := []string{"#"}
	for _, r := range letterStarts {
		names = append(names, string(unicode.ToTitle(r))) // Georgian stays as it is, unlike with ToUpper.
	}
	return append(names, "…")
}()

// lettersQuery counts the items of each letter, in the order of letterNames. Each count reads its
// own part of the index, so together they read it once. Grouping by letter would sort everything.
func lettersQuery(list, sort string) (query, bool) {
	from, ok := letterKeys[[2]string{list, sort}]
	if !ok {
		return query{}, false
	}
	table, where, key := from[0], from[1], from[2]
	// Sort keys are lowercase, without accents, and with numbers and symbols before letters.
	parts := []string{key + " < '" + letterBounds[0] + "'"}
	for i, start := range letterBounds {
		part := key + " >= '" + start + "'"
		if i+1 < len(letterBounds) {
			part += " AND " + key + " < '" + letterBounds[i+1] + "'"
		}
		parts = append(parts, part)
	}
	for i, part := range parts {
		parts[i] = "SELECT count(*) FROM " + table + " WHERE " + where + " AND " + part
	}
	return query{strings.Join(parts, " UNION ALL "), nil}, true
}
