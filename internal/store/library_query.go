package store

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"slices"

	"github.com/ethanpil/yamusi/internal/model"
)

// Range selects a page of a list.
type Range struct {
	Offset int
	// Limit is the most items to return. Zero means defaultLimit.
	Limit int
}

const defaultLimit = 100

// everything is a range without an end. SQLite takes a negative limit as none.
var everything = Range{Limit: -1}

func (r Range) args() []any {
	if r.Limit == 0 {
		r.Limit = defaultLimit
	}
	return []any{r.Limit, max(r.Offset, 0)}
}

// Orders for lists of albums and tracks.
const (
	SortTitle  = "title"
	SortArtist = "artist"
	SortAlbum  = "album" // Tracks only.
	SortYear   = "year"  // Albums only.
	SortAdded  = "added" // Newest first. The others are ascending.
)

// query is a statement with its arguments.
type query struct {
	sql  string
	args []any
}

func (q query) paged(r Range) query {
	return query{q.sql + " LIMIT ? OFFSET ?", append(slices.Clone(q.args), r.args()...)}
}

func queryPage[T any](ctx context.Context, q querier, r Range, scan func(scanner) (T, error), count, items query) (model.Page[T], error) {
	var page model.Page[T]
	if err := q.QueryRowContext(ctx, count.sql, count.args...).Scan(&page.Total); err != nil {
		return page, notFound(err)
	}
	items = items.paged(r)
	var err error
	page.Items, err = queryAll(ctx, q, scan, items.sql, items.args...)
	return page, err
}

// trackList counts and lists tracks. Its ids query selects only track IDs, because an index alone
// answers that, even far down a long list.
type trackList struct {
	count query
	ids   query
	// skipped is how many tracks of the range's offset ids already leaves out.
	skipped int
}

func (s *Store) trackPage(ctx context.Context, r Range, find func(q querier) (trackList, error)) (model.Page[model.Track], error) {
	page := model.Page[model.Track]{Items: []model.Track{}}
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		list, err := find(tx)
		if err != nil {
			return err
		}
		rest := Range{Offset: r.Offset - list.skipped, Limit: r.Limit}
		ids, err := queryPage(ctx, tx, rest, scanInt, list.count, list.ids)
		if err != nil {
			return err
		}
		page.Total = ids.Total
		page.Items, err = loadTracks(ctx, tx, ids.Items)
		return err
	})
	if err != nil {
		return model.Page[model.Track]{}, err
	}
	return page, nil
}

// loadTracks returns the tracks in the order of ids, repeats included. Unknown IDs are left out.
func loadTracks(ctx context.Context, q querier, ids []int64) ([]model.Track, error) {
	list, err := idList(ids)
	if err != nil {
		return nil, err
	}
	// CROSS JOIN keeps SQLite from reading all tracks first.
	return queryAll(ctx, q, scanTrack, `
		SELECT t.id, t.title, t.artist, t.artist_id, coalesce(a.artist, t.album_artist), t.album, t.album_id, t.directory_id,
			t.genre, t.year, t.disc, t.number, t.duration, t.format, t.sample_rate, t.bit_depth, t.channels,
			t.bitrate, t.added_at, f.track_id IS NOT NULL, t.missing OR NOT m.available
		FROM json_each(?) AS j
		CROSS JOIN tracks t ON t.id = j.value
		CROSS JOIN music_folders m ON m.id = t.music_folder_id
		LEFT JOIN albums a ON a.id = t.album_id
		LEFT JOIN favorites f ON f.track_id = t.id
		ORDER BY j.key`, list)
}

func scanTrack(row scanner) (model.Track, error) {
	var (
		t                 model.Track
		id, folder, added int64
		artistID, albumID sql.NullInt64
	)
	err := row.Scan(&id, &t.Title, &t.Artist, &artistID, &t.AlbumArtist, &t.Album, &albumID, &folder,
		&t.Genre, &t.Year, &t.Disc, &t.Number, &t.Duration, &t.Format, &t.SampleRate, &t.BitDepth, &t.Channels,
		&t.Bitrate, &added, &t.Favorite, &t.Missing)
	t.ID, t.ArtistID, t.AlbumID, t.FolderID = formatID(id), optionalID(artistID), optionalID(albumID), formatID(folder)
	t.AddedAt = fromMillis(added)
	return t, err
}

// TracksByID returns tracks in the order of ids, repeats included. Tracks that were deleted are
// left out, and missing ones are marked.
func (s *Store) TracksByID(ctx context.Context, ids []string) ([]model.Track, error) {
	numbers := make([]int64, 0, len(ids))
	for _, id := range ids {
		if n, err := parseID(id); err == nil {
			numbers = append(numbers, n)
		}
	}
	tracks, err := loadTracks(ctx, s.read, numbers)
	if err != nil {
		return nil, fmt.Errorf("find tracks: %w", err)
	}
	return tracks, nil
}

// TrackLengths returns the lengths of tracks in seconds. It is 0 for missing ones, and those that were deleted are left out.
func (s *Store) TrackLengths(ctx context.Context, ids []string) (map[string]float64, error) {
	list, err := parseIDs(ids)
	if err != nil {
		return nil, fmt.Errorf("find lengths: %w", err)
	}
	type length struct {
		id      int64
		seconds float64
	}
	found, err := queryAll(ctx, s.read, func(row scanner) (l length, err error) {
		err = row.Scan(&l.id, &l.seconds)
		return l, err
	}, `
		SELECT t.id, iif(t.missing OR NOT m.available, 0, t.duration)
		FROM json_each(?) AS j
		CROSS JOIN tracks t ON t.id = j.value
		CROSS JOIN music_folders m ON m.id = t.music_folder_id`, list)
	if err != nil {
		return nil, fmt.Errorf("find lengths: %w", err)
	}
	lengths := make(map[string]float64, len(found))
	for _, l := range found {
		lengths[formatID(l.id)] = l.seconds
	}
	return lengths, nil
}

// Track returns one track, or ErrNotFound.
func (s *Store) Track(ctx context.Context, id string) (model.Track, error) {
	tracks, err := s.TracksByID(ctx, []string{id})
	if err != nil {
		return model.Track{}, err
	}
	if len(tracks) == 0 {
		return model.Track{}, fmt.Errorf("find track: %w", ErrNotFound)
	}
	return tracks[0], nil
}

var trackOrders = map[string]string{
	SortTitle:  "sort_key, id",
	SortArtist: "artist_sort_key, album_sort_key, id",
	SortAlbum:  "album_sort_key, id",
	SortAdded:  "added_at DESC, id DESC",
}

// Tracks lists all tracks, sorted by SortTitle, SortArtist, SortAlbum, or SortAdded.
func (s *Store) Tracks(ctx context.Context, sort string, r Range) (model.Page[model.Track], error) {
	page, err := s.trackPage(ctx, r, func(querier) (trackList, error) {
		order, ok := trackOrders[sort]
		if !ok {
			return trackList{}, fmt.Errorf("%w: songs can't be sorted by %q", ErrInvalid, sort)
		}
		return allTracks(order), nil
	})
	if err != nil {
		return page, fmt.Errorf("list tracks: %w", err)
	}
	return page, nil
}

func allTracks(order string) trackList {
	return trackList{
		// The music folders' counts add up to the whole library.
		count: query{"SELECT coalesce(sum(track_count), 0) FROM directories WHERE parent_id IS NULL", nil},
		ids:   query{"SELECT id FROM tracks WHERE missing = 0 ORDER BY " + order, nil},
	}
}

const albumColumns = `
	SELECT id, title, artist, artist_id, year, track_count, duration FROM albums `

func scanAlbum(row scanner) (model.Album, error) {
	var (
		a        model.Album
		id       int64
		artistID sql.NullInt64
	)
	err := row.Scan(&id, &a.Title, &a.Artist, &artistID, &a.Year, &a.TrackCount, &a.Duration)
	a.ID, a.ArtistID = formatID(id), optionalID(artistID)
	return a, err
}

var albumOrders = map[string]string{
	SortTitle:  "sort_key, artist_sort_key, id",
	SortArtist: "artist_sort_key, year, sort_key, id",
	SortYear:   "year, sort_key, id",
	SortAdded:  "added_at DESC, id DESC",
}

func (s *Store) albumPage(ctx context.Context, sort string, r Range, where query) (model.Page[model.Album], error) {
	order, ok := albumOrders[sort]
	if !ok {
		return model.Page[model.Album]{}, fmt.Errorf("list albums: %w: albums can't be sorted by %q", ErrInvalid, sort)
	}
	var page model.Page[model.Album]
	err := s.readTx(ctx, func(tx *sql.Tx) (err error) {
		page, err = queryPage(ctx, tx, r, scanAlbum,
			query{"SELECT count(*) FROM albums " + where.sql, where.args},
			query{albumColumns + where.sql + " ORDER BY " + order, where.args})
		return err
	})
	if err != nil {
		return model.Page[model.Album]{}, fmt.Errorf("list albums: %w", err)
	}
	return page, nil
}

// Albums lists all albums, sorted by SortTitle, SortArtist, SortYear, or SortAdded. An album is as
// new as its newest track.
func (s *Store) Albums(ctx context.Context, sort string, r Range) (model.Page[model.Album], error) {
	return s.albumPage(ctx, sort, r, query{"WHERE track_count > 0", nil})
}

// GenreAlbums lists the albums with tracks of a genre, sorted like Albums. The page is empty if
// the genre doesn't exist.
func (s *Store) GenreAlbums(ctx context.Context, genreID, sort string, r Range) (model.Page[model.Album], error) {
	id, err := parseID(genreID)
	if err != nil {
		return model.Page[model.Album]{}, fmt.Errorf("list albums: %w", err)
	}
	return s.albumPage(ctx, sort, r,
		query{"WHERE track_count > 0 AND id IN (SELECT album_id FROM album_genres WHERE genre_id = ?)", []any{id}})
}

// Album returns an album with its tracks in order, or ErrNotFound. If all its files are missing,
// there are no tracks.
func (s *Store) Album(ctx context.Context, albumID string) (model.AlbumDetail, error) {
	var detail model.AlbumDetail
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		id, err := parseID(albumID)
		if err != nil {
			return err
		}
		detail.Album, err = scanAlbum(tx.QueryRowContext(ctx, albumColumns+"WHERE id = ?", id))
		if err != nil {
			return notFound(err)
		}
		q := albumTracks(id).ids
		ids, err := queryAll(ctx, tx, scanInt, q.sql, q.args...)
		if err != nil {
			return err
		}
		detail.Tracks, err = loadTracks(ctx, tx, ids)
		return err
	})
	if err != nil {
		return model.AlbumDetail{}, fmt.Errorf("find album: %w", err)
	}
	return detail, nil
}

func albumTracks(id int64) trackList {
	return trackList{
		count: query{"SELECT track_count FROM albums WHERE id = ?", []any{id}},
		ids:   query{"SELECT id FROM tracks WHERE album_id = ? AND missing = 0 ORDER BY album_sort_key, id", []any{id}},
	}
}

const artistColumns = "SELECT id, name, album_count, track_count FROM artists "

func scanArtist(row scanner) (model.Artist, error) {
	var (
		a  model.Artist
		id int64
	)
	err := row.Scan(&id, &a.Name, &a.AlbumCount, &a.TrackCount)
	a.ID = formatID(id)
	return a, err
}

// Artists lists the artists that have albums, or songs outside of albums. With guests, it also
// lists those who appear only on other artists' albums.
func (s *Store) Artists(ctx context.Context, guests bool, r Range) (model.Page[model.Artist], error) {
	where := "WHERE main = 1"
	if guests {
		where = "WHERE track_count > 0"
	}
	var page model.Page[model.Artist]
	err := s.readTx(ctx, func(tx *sql.Tx) (err error) {
		page, err = queryPage(ctx, tx, r, scanArtist,
			query{"SELECT count(*) FROM artists " + where, nil},
			query{artistColumns + where + " ORDER BY sort_key, id", nil})
		return err
	})
	if err != nil {
		return model.Page[model.Artist]{}, fmt.Errorf("list artists: %w", err)
	}
	return page, nil
}

// Artist returns an artist with their albums, oldest first, or ErrNotFound.
func (s *Store) Artist(ctx context.Context, artistID string) (model.ArtistDetail, error) {
	var detail model.ArtistDetail
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		id, err := parseID(artistID)
		if err != nil {
			return err
		}
		detail.Artist, err = scanArtist(tx.QueryRowContext(ctx, artistColumns+"WHERE id = ?", id))
		if err != nil {
			return notFound(err)
		}
		detail.Albums, err = queryAll(ctx, tx, scanAlbum,
			albumColumns+"WHERE artist_id = ? AND track_count > 0 ORDER BY year, sort_key, id", id)
		return err
	})
	if err != nil {
		return model.ArtistDetail{}, fmt.Errorf("find artist: %w", err)
	}
	return detail, nil
}

// ArtistTracks lists an artist's tracks in play order: their albums from the oldest, then songs on
// other albums, then songs without an album. Unknown artists give ErrNotFound.
func (s *Store) ArtistTracks(ctx context.Context, artistID string, r Range) (model.Page[model.Track], error) {
	page, err := s.trackPage(ctx, r, func(querier) (trackList, error) {
		id, err := parseID(artistID)
		return artistTracks(id), err
	})
	if err != nil {
		return page, fmt.Errorf("list the artist's tracks: %w", err)
	}
	return page, nil
}

func artistTracks(id int64) trackList {
	return trackList{
		count: query{"SELECT track_count FROM artists WHERE id = ?", []any{id}},
		// Each half comes from an index in order. SQLite reads the halves of a UNION ALL one after
		// the other, so there is no need to sort thousands of tracks for one page.
		ids: query{`
			SELECT id FROM (
				SELECT t.id FROM albums a CROSS JOIN tracks t ON t.album_id = a.id AND t.missing = 0
				WHERE a.artist_id = ?1 ORDER BY a.year, a.sort_key, a.id, t.album_sort_key, t.id)
			UNION ALL
			SELECT id FROM (
				SELECT id FROM tracks WHERE artist_id = ?1 AND missing = 0 AND appearance > 0
				ORDER BY appearance, album_sort_key, id)`, []any{id}},
	}
}

const genreColumns = "SELECT id, name, track_count FROM genres "

func scanGenre(row scanner) (model.Genre, error) {
	var (
		g  model.Genre
		id int64
	)
	err := row.Scan(&id, &g.Name, &g.TrackCount)
	g.ID = formatID(id)
	return g, err
}

// Genres lists the genres by name.
func (s *Store) Genres(ctx context.Context, r Range) (model.Page[model.Genre], error) {
	const where = "WHERE track_count > 0"
	var page model.Page[model.Genre]
	err := s.readTx(ctx, func(tx *sql.Tx) (err error) {
		page, err = queryPage(ctx, tx, r, scanGenre,
			query{"SELECT count(*) FROM genres " + where, nil},
			query{genreColumns + where + " ORDER BY sort_key, id", nil})
		return err
	})
	if err != nil {
		return model.Page[model.Genre]{}, fmt.Errorf("list genres: %w", err)
	}
	return page, nil
}

// Genre returns one genre, or ErrNotFound.
func (s *Store) Genre(ctx context.Context, genreID string) (model.Genre, error) {
	id, err := parseID(genreID)
	if err != nil {
		return model.Genre{}, fmt.Errorf("find genre: %w", err)
	}
	g, err := scanGenre(s.read.QueryRowContext(ctx, genreColumns+"WHERE id = ?", id))
	if err != nil {
		return model.Genre{}, fmt.Errorf("find genre: %w", notFound(err))
	}
	return g, nil
}

// GenreTracks lists a genre's tracks by album artist and album, or gives ErrNotFound.
func (s *Store) GenreTracks(ctx context.Context, genreID string, r Range) (model.Page[model.Track], error) {
	page, err := s.trackPage(ctx, r, func(querier) (trackList, error) {
		id, err := parseID(genreID)
		return genreTracks(id), err
	})
	if err != nil {
		return page, fmt.Errorf("list the genre's tracks: %w", err)
	}
	return page, nil
}

func genreTracks(id int64) trackList {
	return trackList{
		count: query{"SELECT track_count FROM genres WHERE id = ?", []any{id}},
		ids:   query{"SELECT track_id FROM track_genres WHERE genre_id = ? ORDER BY play_key, track_id", []any{id}},
	}
}

const folderColumns = "SELECT id, parent_id, name, track_count FROM directories "

func scanFolder(row scanner) (model.Folder, error) {
	var (
		f      model.Folder
		id     int64
		parent sql.NullInt64
	)
	err := row.Scan(&id, &parent, &f.Name, &f.TrackCount)
	f.ID, f.ParentID = formatID(id), optionalID(parent)
	return f, err
}

// Folder returns a folder and those that contain it, or ErrNotFound.
func (s *Store) Folder(ctx context.Context, folderID string) (model.FolderDetail, error) {
	detail := model.FolderDetail{Parents: []model.Folder{}}
	err := s.readTx(ctx, func(tx *sql.Tx) (err error) {
		if detail.Folder, err = folderByID(ctx, tx, folderID); err != nil {
			return err
		}
		for next := detail.Folder.ParentID; next != ""; {
			parent, err := folderByID(ctx, tx, next)
			if err != nil {
				return err
			}
			detail.Parents = append(detail.Parents, parent)
			next = parent.ParentID
		}
		slices.Reverse(detail.Parents)
		return nil
	})
	if err != nil {
		return model.FolderDetail{}, fmt.Errorf("find folder: %w", err)
	}
	return detail, nil
}

func folderByID(ctx context.Context, q querier, folderID string) (model.Folder, error) {
	id, err := parseID(folderID)
	if err != nil {
		return model.Folder{}, err
	}
	f, err := scanFolder(q.QueryRowContext(ctx, folderColumns+"WHERE id = ?", id))
	return f, notFound(err)
}

// Folders lists the folders in a folder, without those that hold no tracks. An empty ID lists the
// music folders, which are always shown.
func (s *Store) Folders(ctx context.Context, parentID string, r Range) (model.Page[model.Folder], error) {
	where, order := query{"WHERE parent_id IS NULL", nil}, "name COLLATE NOCASE, id"
	if parentID != "" {
		id, err := parseID(parentID)
		if err != nil {
			return model.Page[model.Folder]{}, fmt.Errorf("list folders: %w", err)
		}
		where, order = query{"WHERE parent_id = ? AND track_count > 0", []any{id}}, "tree_key, id"
	}
	var page model.Page[model.Folder]
	err := s.readTx(ctx, func(tx *sql.Tx) (err error) {
		page, err = queryPage(ctx, tx, r, scanFolder,
			query{"SELECT count(*) FROM directories " + where.sql, where.args},
			query{folderColumns + where.sql + " ORDER BY " + order, where.args})
		return err
	})
	if err != nil {
		return model.Page[model.Folder]{}, fmt.Errorf("list folders: %w", err)
	}
	return page, nil
}

// FolderTracks lists the tracks in a folder by file name, or gives ErrNotFound. With recursive,
// the tracks of each folder are followed by those of its subfolders.
func (s *Store) FolderTracks(ctx context.Context, folderID string, recursive bool, r Range) (model.Page[model.Track], error) {
	page, err := s.trackPage(ctx, r, func(q querier) (trackList, error) {
		id, err := parseID(folderID)
		if err != nil {
			return trackList{}, err
		}
		if recursive {
			return treeTracks(ctx, q, id, r.Offset)
		}
		return trackList{
			count: query{"SELECT (SELECT count(*) FROM tracks WHERE directory_id = d.id AND missing = 0) FROM directories d WHERE id = ?", []any{id}},
			ids:   query{"SELECT id FROM tracks WHERE directory_id = ? AND missing = 0 ORDER BY file_key, id", []any{id}},
		}, nil
	})
	if err != nil {
		return page, fmt.Errorf("list the folder's tracks: %w", err)
	}
	return page, nil
}

// treeDirectory is a directory as a step of a walk through the tree.
type treeDirectory struct {
	id     int64
	key    string
	tracks int // includes subdirectories
}

const treeColumns = "SELECT id, tree_key, track_count FROM directories "

func scanTreeDirectory(row scanner) (treeDirectory, error) {
	var d treeDirectory
	err := row.Scan(&d.id, &d.key, &d.tracks)
	return d, err
}

// treeTracks finds the tracks in and below a directory, whose keys all start with its own key. The
// result may start later, up to offset.
func treeTracks(ctx context.Context, q querier, directoryID int64, offset int) (trackList, error) {
	var musicFolderID int64
	top := treeDirectory{id: directoryID}
	err := q.QueryRowContext(ctx, "SELECT music_folder_id, tree_key, track_count FROM directories WHERE id = ?", directoryID).
		Scan(&musicFolderID, &top.key, &top.tracks)
	if err != nil {
		return trackList{}, notFound(err)
	}
	start, skipped, err := treeStart(ctx, q, top, offset)
	if err != nil {
		return trackList{}, err
	}
	return trackList{
		count: query{"SELECT track_count FROM directories WHERE id = ?", []any{directoryID}},
		ids: query{`
			SELECT t.id FROM directories d CROSS JOIN tracks t ON t.directory_id = d.id AND t.missing = 0
			WHERE d.music_folder_id = ? AND d.tree_key >= ? AND d.tree_key < ?
			ORDER BY d.tree_key, d.id, t.file_key, t.id`, []any{musicFolderID, start, top.key + sepTwin}},
		skipped: skipped,
	}, nil
}

// treeStart returns the key of the directory that holds the track at offset, and how many tracks
// come before that directory. Going down by the stored counts is much faster than reading past
// the tracks of thousands of directories.
func treeStart(ctx context.Context, q querier, dir treeDirectory, offset int) (key string, skipped int, err error) {
	for skipped < offset && offset < skipped+dir.tracks {
		children, err := queryAll(ctx, q, scanTreeDirectory, treeColumns+"WHERE parent_id = ? AND track_count > 0 ORDER BY tree_key, id", dir.id)
		if err != nil {
			return "", 0, err
		}
		// A directory's own tracks come first.
		before := skipped + dir.tracks
		for _, child := range children {
			before -= child.tracks
		}
		if offset < before {
			break
		}
		for _, child := range children {
			if offset < before+child.tracks {
				dir = child
				break
			}
			before += child.tracks
		}
		skipped = before
	}
	return dir.key, skipped, nil
}

// IDs of the playlists that the library itself keeps, for model.PlayItem.
const (
	PlaylistFavorites = "favorites"
	PlaylistSongs     = "songs" // Every song.
)

// TrackIDs returns the tracks that a track, album, artist, genre, folder, or one of the library's
// own playlists plays, in order. It leaves out missing ones, except for a single track. Shuffle
// and StartTrackID are up to the caller. Other kinds give ErrInvalid.
func (s *Store) TrackIDs(ctx context.Context, item model.PlayItem) ([]string, error) {
	out := []string{}
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		list, err := itemTracks(ctx, tx, item)
		if err != nil {
			return err
		}
		ids, err := queryPage(ctx, tx, everything, scanInt, list.count, list.ids)
		if err != nil {
			return err
		}
		for _, id := range ids.Items {
			out = append(out, formatID(id))
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("find the tracks of a %s: %w", item.Kind, err)
	}
	return out, nil
}

func itemTracks(ctx context.Context, q querier, item model.PlayItem) (trackList, error) {
	if item.Kind == "playlist" {
		switch item.ID {
		case PlaylistFavorites:
			return favoriteTracks, nil
		case PlaylistSongs:
			order, ok := trackOrders[cmp.Or(item.Sort, SortTitle)]
			if !ok {
				return trackList{}, fmt.Errorf("%w: songs can't be sorted by %q", ErrInvalid, item.Sort)
			}
			return allTracks(order), nil
		}
		return trackList{}, ErrNotFound
	}
	id, err := parseID(item.ID)
	if err != nil {
		return trackList{}, err
	}
	switch item.Kind {
	case "track":
		one := query{"SELECT id FROM tracks WHERE id = ?", []any{id}}
		return trackList{count: one, ids: one}, nil
	case "album":
		return albumTracks(id), nil
	case "artist":
		return artistTracks(id), nil
	case "genre":
		return genreTracks(id), nil
	case "folder":
		return treeTracks(ctx, q, id, 0)
	}
	return trackList{}, fmt.Errorf("%w: only library items have tracks", ErrInvalid)
}
