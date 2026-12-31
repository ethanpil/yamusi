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

// maxCount is where the search stops counting. Counting all of 60,000 matches takes longer than finding the best.
const maxCount = 1000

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
	searchGenres = searchTable{
		table: "genres", name: "name", live: "track_count > 0", weight: "track_count",
	}
	searchFolders = searchTable{
		table: "directories", name: "name", live: "track_count > 0", weight: "track_count",
	}
)

const foundFolderColumns = `
	SELECT id, parent_id, name, track_count, coalesce((SELECT p.name FROM directories p WHERE p.id = d.parent_id), '')
	FROM directories d `

func scanFoundFolder(row scanner) (model.FoundFolder, error) {
	var (
		f      model.FoundFolder
		id     int64
		parent sql.NullInt64
	)
	err := row.Scan(&id, &parent, &f.Name, &f.TrackCount, &f.ParentName)
	f.ID, f.ParentID = formatID(id), optionalID(parent)
	return f, err
}

// SearchLibrary returns the best matches among artists, albums, tracks, genres, and folders, up to limit of each, and
// how many there are. Every word must match, the last one also as the beginning of a word. Words can come from the
// title, the artist, and a track's album together.
func (s *Store) SearchLibrary(ctx context.Context, text string, limit int) (model.SearchResult, error) {
	result := model.SearchResult{
		Artists: []model.Artist{}, Albums: []model.Album{}, Tracks: []model.Track{},
		Genres: []model.Genre{}, Folders: []model.FoundFolder{},
	}
	wanted := newSearch(text)
	if wanted.prefix == last {
		return result, nil
	}
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		for _, kind := range []struct {
			table searchTable
			count *model.Count
			load  func(ids []int64) error
		}{
			{searchArtists, &result.Counts.Artists, func(ids []int64) (err error) {
				result.Artists, err = loadInOrder(ctx, tx, scanArtist, artistColumns, ids)
				return err
			}},
			{searchAlbums, &result.Counts.Albums, func(ids []int64) (err error) {
				result.Albums, err = loadInOrder(ctx, tx, scanAlbum, albumColumns, ids)
				return err
			}},
			{searchTracks, &result.Counts.Tracks, func(ids []int64) (err error) {
				result.Tracks, err = loadTracks(ctx, tx, ids)
				return err
			}},
			{searchGenres, &result.Counts.Genres, func(ids []int64) (err error) {
				result.Genres, err = loadInOrder(ctx, tx, scanGenre, genreColumns, ids)
				return err
			}},
			{searchFolders, &result.Counts.Folders, func(ids []int64) (err error) {
				result.Folders, err = loadInOrder(ctx, tx, scanFoundFolder, foundFolderColumns, ids)
				return err
			}},
		} {
			var err error
			if *kind.count, err = kind.table.count(ctx, tx, wanted); err != nil {
				return err
			}
			ids, err := search(ctx, tx, kind.table, wanted, limit)
			if err != nil {
				return err
			}
			if err := kind.load(ids); err != nil {
				return err
			}
		}
		return nil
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
	// hidden is true if a term can be in names with a prefix, as in Hebrew.
	hidden bool
}

// matches reports whether a name has every word, by the same rules as the search index. hidden is true if some
// words are there only with a prefix.
func (w wantedText) matches(name string) (ok, hidden bool) {
	if strings.HasPrefix(sortKey(name), w.prefix) {
		return true, false
	}
	if len(w.terms) == 0 {
		return false, false
	}
	text := " " + searchText(name) + " "
	has := func(signs ...string) bool {
		for i, term := range w.terms {
			end := " "
			if i == len(w.terms)-1 {
				end = ""
			}
			if !slices.ContainsFunc(signs, func(sign string) bool { return strings.Contains(text, " "+sign+term+end) }) {
				return false
			}
		}
		return true
	}
	if has("") {
		return true, false
	}
	hidden = w.hidden && has("", likelyWord, doubtfulWord)
	return hidden, hidden
}

// Named returns the items whose names match a text, the best first and up to limit, and how many match. The rules are
// those of SearchLibrary. It suits lists that are too short for an index. Equal matches keep their order.
func Named[T any](items []T, text string, limit int, name func(T) string) model.Page[T] {
	type match struct {
		item  T
		score int
	}
	wanted := newSearch(text)
	var found []match
	if wanted.prefix != last {
		for _, item := range items {
			if ok, hidden := wanted.matches(name(item)); ok {
				found = append(found, match{item, wanted.rank(name(item), hidden)})
			}
		}
	}
	slices.SortStableFunc(found, func(a, b match) int { return cmp.Compare(b.score, a.score) })
	page := model.Page[T]{Items: make([]T, 0, min(limit, len(found))), Total: len(found)}
	for _, m := range found[:min(limit, len(found))] {
		page.Items = append(page.Items, m.item)
	}
	return page
}

// newSearch drops a leading article if there is more, because the name may be stored without it.
func newSearch(text string) wantedText {
	terms := words(text)
	if len(terms) > 1 && withoutArticle(terms[0]+" x") == "x" {
		terms = terms[1:]
	}
	terms = terms[:min(len(terms), maxSearchWords)]
	return wantedText{terms, sortKey(text), slices.ContainsFunc(terms, canHavePrefix)}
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
	hidden bool // Found only by a word with a prefix.
	score  int
}

// search returns the IDs of the best matches. It collects a limited number from the kinds of
// matches that rank highest, and then ranks those.
func search(ctx context.Context, q querier, t searchTable, wanted wantedText, limit int) ([]int64, error) {
	hidden := map[int64]bool{}
	var ids []int64
	collect := func(stages []query, prefixed bool) error {
		for _, stage := range stages {
			found, err := queryAll(ctx, q, scanInt, stage.sql, stage.args...)
			if err != nil {
				return err
			}
			for _, id := range found {
				if _, seen := hidden[id]; !seen {
					hidden[id] = prefixed
					ids = append(ids, id)
				}
			}
		}
		return nil
	}
	if err := collect(t.stages(wanted), false); err != nil {
		return nil, err
	}
	if wanted.hidden {
		if err := collect(t.hiddenStages(wanted), true); err != nil {
			return nil, err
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
	for i := range found {
		found[i].hidden = hidden[found[i].id]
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
	return []query{
		byPrefix,
		t.match(t.name + " : (" + whole + ")"),
		t.match(t.name + " : (" + whole + "*)"),
		t.match(whole + "*"),
	}
}

// hiddenStages returns the queries for names that have some of the words only with a prefix: first those that surely do,
// and then all, also with the last word unfinished.
func (t searchTable) hiddenStages(wanted wantedText) []query {
	sure, all := make([]string, len(wanted.terms)), make([]string, len(wanted.terms))
	for i, term := range wanted.terms {
		signs := []string{""}
		if canHavePrefix(term) {
			signs = append(signs, likelyWord, doubtfulWord)
		}
		end := ""
		if i == len(wanted.terms)-1 {
			end = "*"
		}
		sure[i] = `("` + strings.Join(signs[:min(len(signs), 2)], term+`" OR "`) + term + `")`
		all[i] = `("` + strings.Join(signs, term+`"`+end+` OR "`) + term + `"` + end + `)`
	}
	return []query{
		t.match(t.name + " : (" + strings.Join(sure, " AND ") + ")"),
		t.match(strings.Join(all, " AND ")),
	}
}

// count returns how many items the stages find together, if nothing limits them.
func (t searchTable) count(ctx context.Context, q querier, wanted wantedText) (model.Count, error) {
	stages := t.stages(wanted)
	if wanted.hidden {
		stages = append(stages, t.hiddenStages(wanted)...)
	}
	// The last stage finds everything that those before it do, except for the first, which goes by the sort key.
	parts := []query{stages[0]}
	if len(stages) > 1 {
		parts = append(parts, stages[len(stages)-1])
	}
	var (
		each []string
		args []any
		n    int
	)
	for _, part := range parts {
		each = append(each, "SELECT id FROM ("+part.sql+")")
		args = append(append(args, part.args[:len(part.args)-1]...), maxCount+1)
	}
	err := q.QueryRowContext(ctx, "SELECT count(*) FROM ("+strings.Join(each, " UNION ")+")", args...).Scan(&n)
	return model.Count{Total: min(n, maxCount), More: n > maxCount}, err
}

func (t searchTable) match(text string) query {
	return query{
		fmt.Sprintf("SELECT i.id FROM %[1]s_fts f CROSS JOIN %[1]s i ON i.id = f.rowid WHERE %[1]s_fts MATCH ? AND i.%[2]s LIMIT ?",
			t.table, t.live),
		[]any{text, maxCandidates},
	}
}

func best(found []candidate, wanted wantedText, limit int) []int64 {
	for i := range found {
		c := &found[i]
		c.score = wanted.rank(c.name, c.hidden)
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

// Scores, from the worst match to the best. The hidden ones are words with a prefix.
const (
	hiddenElsewhere = iota - 2 // in another column
	doubtful                   // Often, the first letters aren't a prefix.
	elsewhere                  // in another column
	hiddenUnfinished
	scattered
	unfinished
	hidden
	apart // All words without a prefix, but not side by side. Only names in Hebrew and Arabic get this instead of scattered.
	contained
	beginsUnfinished
	begins
	same
)

// rank rates an item that matches. hidden says that some words are there only with a prefix.
func (w wantedText) rank(name string, hidden bool) int {
	score := w.score(name)
	if hidden && score == elsewhere {
		score = hiddenElsewhere
	}
	if w.hidden && score < apart {
		score = max(score, w.rateHidden(name))
	}
	return score
}

// score rates how well a name matches, from the same name down to a match somewhere else.
func (w wantedText) score(name string) int {
	terms := w.terms
	if len(terms) == 0 {
		if strings.HasPrefix(sortKey(name), w.prefix) {
			return beginsUnfinished
		}
		return elsewhere
	}
	folded := fold(name)
	joined := strings.Join(split(folded, ""), " ")
	best := max(rate(joined, terms), rate(withoutArticle(joined), terms))
	if strings.Contains(folded, "'") { // "estate" also means "L'estate".
		best = max(best, rate(strings.Join(split(withoutArticle(trimPunctuation(folded)), " "), " "), terms))
	}
	return best
}

// rate is score for the words of a name.
func rate(words string, terms []string) int {
	text := " " + words + " "
	wanted := " " + strings.Join(terms, " ")
	switch {
	case text == wanted+" ":
		return same
	case strings.HasPrefix(text, wanted+" "):
		return begins
	case strings.HasPrefix(text, wanted):
		return beginsUnfinished
	case strings.Contains(text, wanted+" "):
		return contained
	case strings.Contains(text, wanted):
		return unfinished
	}
	for _, term := range terms {
		if !strings.Contains(text, " "+term) {
			return elsewhere
		}
	}
	return scattered
}

// rateHidden is score for names that have some of the words only with a prefix. The worst word counts.
func (w wantedText) rateHidden(name string) int {
	score := apart
	for i, term := range w.terms {
		fits := func(word string) bool { return word == term }
		begins := func(word string) bool { return i == len(w.terms)-1 && strings.HasPrefix(word, term) }
		best := hiddenElsewhere
		for _, word := range words(name) {
			likely, unsure := withoutPrefix(word)
			switch {
			case fits(word):
				best = apart
			case slices.ContainsFunc(likely, fits):
				best = max(best, hidden)
			case begins(word), slices.ContainsFunc(likely, begins):
				best = max(best, hiddenUnfinished)
			case slices.ContainsFunc(unsure, fits), slices.ContainsFunc(unsure, begins):
				best = max(best, doubtful)
			}
		}
		score = min(score, best)
	}
	return score
}
