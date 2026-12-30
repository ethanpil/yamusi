package store

import (
	"context"
	"fmt"
	"strings"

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

var letterNames = strings.Split("#ABCDEFGHIJKLMNOPQRSTUVWXYZ…", "")

// lettersQuery counts the items of each letter, in the order of letterNames. Each count reads its
// own part of the index, so together they read it once. Grouping by letter would sort everything.
func lettersQuery(list, sort string) (query, bool) {
	from, ok := letterKeys[[2]string{list, sort}]
	if !ok {
		return query{}, false
	}
	table, where, key := from[0], from[1], from[2]
	// Sort keys are lowercase, without accents, and with numbers and symbols before letters.
	parts := []string{key + " < 'a'"}
	for c := 'a'; c <= 'z'; c++ {
		parts = append(parts, fmt.Sprintf("%s >= '%c' AND %[1]s < '%[3]c'", key, c, c+1))
	}
	parts = append(parts, key+" >= '{'") // The character after z.
	for i, part := range parts {
		parts[i] = "SELECT count(*) FROM " + table + " WHERE " + where + " AND " + part
	}
	return query{strings.Join(parts, " UNION ALL "), nil}, true
}
