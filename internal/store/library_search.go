package store

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"

	"github.com/ethanpil/yamusi/internal/model"
)

// maxCandidates limits how many matches of each kind of match are ranked. A search for "a" matches
// most of a library, and ranking everything takes too long while people type.
const maxCandidates = 200

// maxSearchWords keeps a pasted text from becoming a huge query.
const maxSearchWords = 12

// searchTable describes where one kind of item is searched. The names are constants of this file.
type searchTable struct {
	table string
	name  string // the column with its title, in the search index too
	live  string // what keeps empty and missing items out, as in the index on sort_key
	// weight is SQL for how much people care about an item. It decides between equal matches.
	weight string
}

var (
	searchTracks = searchTable{
		table: "tracks", name: "title", live: "missing = 0",
		weight: "coalesce((SELECT count FROM plays WHERE track_id = i.id), 0)",
	}
	searchAlbums = searchTable{
		table: "albums", name: "title", live: "track_count > 0", weight: "0",
	}
	searchArtists = searchTable{
		table: "artists", name: "name", live: "track_count > 0", weight: "track_count",
	}
)

// SearchLibrary returns the best matches among artists, albums, and tracks, up to limit of each.
// Every word must match, the last one also as the beginning of a word. Words can come from the
// title, the artist, and a track's album together.
func (s *Store) SearchLibrary(ctx context.Context, text string, limit int) (model.SearchResult, error) {
	result := model.SearchResult{Artists: []model.Artist{}, Albums: []model.Album{}, Tracks: []model.Track{}}
	wanted := newSearch(text)
	if wanted.prefix == last {
		return result, nil
	}
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		ids, err := search(ctx, tx, searchArtists, wanted, limit)
		if err != nil {
			return err
		}
		if result.Artists, err = loadInOrder(ctx, tx, scanArtist, artistColumns, ids); err != nil {
			return err
		}
		if ids, err = search(ctx, tx, searchAlbums, wanted, limit); err != nil {
			return err
		}
		if result.Albums, err = loadInOrder(ctx, tx, scanAlbum, albumColumns, ids); err != nil {
			return err
		}
		if ids, err = search(ctx, tx, searchTracks, wanted, limit); err != nil {
			return err
		}
		result.Tracks, err = loadTracks(ctx, tx, ids)
		return err
	})
	if err != nil {
		return model.SearchResult{}, fmt.Errorf("search the library: %w", err)
	}
	return result, nil
}

// wantedText is what someone searches for.
type wantedText struct {
	// terms are the words to look for, as in words. There are none if the text has only signs, such as
	// "!!!".
	terms []string
	// prefix is what the sort keys of names begin with that begin with the text.
	prefix string
}

// newSearch drops a leading article if there is more, because the name may be stored without it.
func newSearch(text string) wantedText {
	terms := words(text)
	if len(terms) > 1 && withoutArticle(terms[0]+" x") == "x" {
		terms = terms[1:]
	}
	return wantedText{terms[:min(len(terms), maxSearchWords)], sortKey(text)}
}

// loadInOrder reads rows by ID and returns them in the order of ids.
func loadInOrder[T any](ctx context.Context, q querier, scan func(scanner) (T, error), columns string, ids []int64) ([]T, error) {
	out := make([]T, 0, len(ids))
	for _, id := range ids {
		v, err := scan(q.QueryRowContext(ctx, columns+"WHERE id = ?", id))
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// candidate is an item that matches, before ranking.
type candidate struct {
	id     int64
	name   string
	weight int
	score  int
}

// search returns the IDs of the best matches. It collects a limited number from the kinds of
// matches that rank highest, and then ranks those.
func search(ctx context.Context, q querier, t searchTable, wanted wantedText, limit int) ([]int64, error) {
	seen := map[int64]bool{}
	var ids []int64
	for _, stage := range t.stages(wanted) {
		found, err := queryAll(ctx, q, scanInt, stage.sql, stage.args...)
		if err != nil {
			return nil, err
		}
		for _, id := range found {
			if !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}
	list, err := idList(ids)
	if err != nil {
		return nil, err
	}
	found, err := queryAll(ctx, q, scanCandidate, fmt.Sprintf(
		"SELECT i.id, i.%s, %s FROM json_each(?) AS j CROSS JOIN %s i ON i.id = j.value", t.name, t.weight, t.table), list)
	if err != nil {
		return nil, err
	}
	return best(found, wanted, limit), nil
}

func scanCandidate(row scanner) (candidate, error) {
	var c candidate
	err := row.Scan(&c.id, &c.name, &c.weight)
	return c, err
}

// stages returns the queries for candidates: names that start with the text, then names with all
// words, then names with the last word unfinished, and then matches in any column.
func (t searchTable) stages(wanted wantedText) []query {
	byPrefix := query{
		fmt.Sprintf("SELECT id FROM %s WHERE %s AND sort_key >= ? AND sort_key < ? ORDER BY sort_key LIMIT ?", t.table, t.live),
		[]any{wanted.prefix, wanted.prefix + last, maxCandidates},
	}
	if len(wanted.terms) == 0 {
		return []query{byPrefix}
	}
	quoted := make([]string, len(wanted.terms))
	for i, term := range wanted.terms {
		// Words have no quotes in them. One with spaces is a phrase, whose parts must follow each other.
		quoted[i] = `"` + term + `"`
	}
	whole := strings.Join(quoted, " ")
	match := fmt.Sprintf("SELECT i.id FROM %[1]s_fts f CROSS JOIN %[1]s i ON i.id = f.rowid WHERE %[1]s_fts MATCH ? AND i.%[2]s LIMIT ?",
		t.table, t.live)
	return []query{
		byPrefix,
		{match, []any{t.name + " : (" + whole + ")", maxCandidates}},
		{match, []any{t.name + " : (" + whole + "*)", maxCandidates}},
		{match, []any{whole + "*", maxCandidates}},
	}
}

func best(found []candidate, wanted wantedText, limit int) []int64 {
	for i := range found {
		found[i].score = wanted.score(found[i].name)
	}
	slices.SortFunc(found, func(a, b candidate) int {
		return cmp.Or(
			cmp.Compare(b.score, a.score),
			cmp.Compare(b.weight, a.weight),
			cmp.Compare(len(a.name), len(b.name)),
			cmp.Compare(a.id, b.id),
		)
	})
	ids := make([]int64, 0, min(limit, len(found)))
	for _, c := range found[:min(limit, len(found))] {
		ids = append(ids, c.id)
	}
	return ids
}

// score rates how well a name matches, from the same name down to a match somewhere else.
func (w wantedText) score(name string) int {
	terms := w.terms
	if len(terms) == 0 {
		if strings.HasPrefix(sortKey(name), w.prefix) {
			return 1
		}
		return 0
	}
	folded := fold(name)
	joined := strings.Join(split(folded, ""), " ")
	best := max(rate(joined, terms), rate(withoutArticle(joined), terms))
	if strings.Contains(folded, "'") { // "estate" also means "L'estate".
		best = max(best, rate(withoutArticle(strings.Join(split(folded, " "), " ")), terms))
	}
	return best
}

// rate is score for the words of a name.
func rate(words string, terms []string) int {
	text := " " + words + " "
	wanted := " " + strings.Join(terms, " ")
	switch {
	case text == wanted+" ":
		return 6
	case strings.HasPrefix(text, wanted+" "):
		return 5
	case strings.HasPrefix(text, wanted):
		return 4
	case strings.Contains(text, wanted+" "):
		return 3
	case strings.Contains(text, wanted):
		return 2
	}
	for _, term := range terms {
		if !strings.Contains(text, " "+term) {
			return 0
		}
	}
	return 1
}
