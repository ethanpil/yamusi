package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"unicode/utf8"

	"github.com/ethanpil/yamusi/internal/charset"
	"github.com/ethanpil/yamusi/internal/model"
)

const (
	// MaxPlaylistSongs is how many songs a playlist can have.
	MaxPlaylistSongs = 50_000
	// MaxPlaylistName is the longest name, in characters.
	MaxPlaylistName = 100

	// MaxPlaylists is how many playlists there can be.
	MaxPlaylists = 1000
	// automaticSongs is how many songs the automatic playlists have that would otherwise go on through the
	// whole library.
	automaticSongs = 500
	// positionGap is between the entries of a playlist, so that others fit in between.
	positionGap = 1 << 32
	// maxCovers is how many covers show what a playlist is like, and coverSongs how many songs are searched for them.
	maxCovers  = 4
	coverSongs = 500
)

// Playlist is a playlist with the songs whose covers it shows. Of these, only the IDs are filled in.
type Playlist struct {
	model.Playlist
	Covers []model.Track
}

// automaticPlaylist is a playlist that is a query. Its entries have the IDs of their tracks.
type automaticPlaylist struct {
	id, name string
	// tracks selects the track_id of its songs, and their position.
	tracks string
}

var automaticPlaylists = []automaticPlaylist{
	{model.PlaylistFavorites, "Favorites", userTrackIDs("favorites", "u.added_at DESC, u.track_id DESC", MaxPlaylistSongs)},
	{model.PlaylistRecentlyAdded, "Recently added", numbered("SELECT id FROM tracks WHERE missing = 0 ORDER BY added_at DESC, id DESC",
		automaticSongs)},
	{model.PlaylistRecentlyPlayed, "Recently played", userTrackIDs("plays", "u.last_played_at DESC, u.track_id DESC", automaticSongs)},
	{model.PlaylistMostPlayed, "Most played", userTrackIDs("plays", "u.count DESC, u.last_played_at DESC, u.track_id DESC", automaticSongs)},
}

func userTrackIDs(table, order string, limit int) string {
	return numbered("SELECT u.track_id AS id FROM "+table+" u CROSS JOIN tracks t ON t.id = u.track_id AND t.missing = 0 ORDER BY "+order, limit)
}

func numbered(ids string, limit int) string {
	return fmt.Sprintf("SELECT row_number() OVER () AS position, id AS entry_id, id AS track_id FROM (%s LIMIT %d)", ids, limit)
}

func findAutomatic(id string) (automaticPlaylist, bool) {
	i := slices.IndexFunc(automaticPlaylists, func(a automaticPlaylist) bool { return a.id == id })
	if i < 0 {
		return automaticPlaylist{}, false
	}
	return automaticPlaylists[i], true
}

// ownPlaylistID returns the number of a playlist that people can change.
func ownPlaylistID(id string) (int64, error) {
	if _, ok := findAutomatic(id); ok {
		return 0, fmt.Errorf("%w: this playlist fills itself. Choose another one", ErrInvalid)
	}
	return parseID(id)
}

// CleanPlaylistName makes text from elsewhere fit for a name.
func CleanPlaylistName(name string) string {
	return cleanText(charset.Cut(cleanText(name), MaxPlaylistName))
}

const playlistColumns = "SELECT id, name, updated_at FROM playlists "

func scanPlaylist(row scanner) (Playlist, error) {
	var (
		p           Playlist
		id, updated int64
	)
	err := row.Scan(&id, &p.Name, &updated)
	at := fromMillis(updated)
	p.ID, p.UpdatedAt = formatID(id), &at
	return p, err
}

// Playlists lists the automatic playlists, and then the others by name.
func (s *Store) Playlists(ctx context.Context) ([]Playlist, error) {
	list := make([]Playlist, 0, len(automaticPlaylists))
	for _, a := range automaticPlaylists {
		list = append(list, a.describe())
	}
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		own, err := queryAll(ctx, tx, scanPlaylist, playlistColumns+"ORDER BY sort_key, id")
		if err != nil {
			return err
		}
		list = append(list, own...)
		return measureAll(ctx, tx, list)
	})
	if err != nil {
		return nil, fmt.Errorf("list playlists: %w", err)
	}
	return list, nil
}

// Playlist returns a playlist, or ErrNotFound.
func (s *Store) Playlist(ctx context.Context, id string) (Playlist, error) {
	var p Playlist
	err := s.readTx(ctx, func(tx *sql.Tx) (err error) {
		if p, err = findPlaylist(ctx, tx, id); err != nil {
			return err
		}
		return p.measure(ctx, tx)
	})
	if err != nil {
		return Playlist{}, fmt.Errorf("get playlist: %w", err)
	}
	return p, nil
}

// SearchPlaylists returns the playlists whose names match, as Named does.
func (s *Store) SearchPlaylists(ctx context.Context, text string, limit int) (model.Page[Playlist], error) {
	var (
		list []Playlist
		page model.Page[Playlist]
	)
	for _, a := range automaticPlaylists {
		list = append(list, a.describe())
	}
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		own, err := queryAll(ctx, tx, scanPlaylist, playlistColumns+"ORDER BY sort_key, id")
		if err != nil {
			return err
		}
		page = Named(append(list, own...), text, limit, func(p Playlist) string { return p.Name })
		return measureAll(ctx, tx, page.Items)
	})
	if err != nil {
		return model.Page[Playlist]{}, fmt.Errorf("search playlists: %w", err)
	}
	return page, nil
}

func (a automaticPlaylist) describe() Playlist {
	return Playlist{Playlist: model.Playlist{ID: a.id, Name: a.name, Automatic: true}}
}

// findPlaylist returns a playlist without its size and covers.
func findPlaylist(ctx context.Context, q querier, id string) (Playlist, error) {
	if a, ok := findAutomatic(id); ok {
		return a.describe(), nil
	}
	n, err := parseID(id)
	if err != nil {
		return Playlist{}, err
	}
	p, err := scanPlaylist(q.QueryRowContext(ctx, playlistColumns+"WHERE id = ?", n))
	return p, notFound(err)
}

// entries selects the entry_id, track_id, and position of a playlist's songs. Add entryOrder.
func (p *Playlist) entries() (query, error) {
	if a, ok := findAutomatic(p.ID); ok {
		return query{a.tracks, nil}, nil
	}
	id, err := parseID(p.ID)
	return query{"SELECT position, id AS entry_id, track_id FROM playlist_entries WHERE playlist_id = ?", []any{id}}, err
}

// entryOrder sorts entries that are called e. An index has them in this order.
const entryOrder = " ORDER BY e.position, e.entry_id"

func measureAll(ctx context.Context, q querier, list []Playlist) error {
	for i := range list {
		if err := list[i].measure(ctx, q); err != nil {
			return err
		}
	}
	return nil
}

// measure fills in what depends on the songs.
func (p *Playlist) measure(ctx context.Context, q querier) error {
	entries, err := p.entries()
	if err != nil {
		return err
	}
	err = q.QueryRowContext(ctx, `
		SELECT count(*), count(*) - count(t.id), coalesce(sum(t.duration), 0)
		FROM (`+entries.sql+`) e LEFT JOIN tracks t ON t.id = e.track_id AND t.missing = 0`, entries.args...).
		Scan(&p.TrackCount, &p.MissingCount, &p.Duration)
	if err != nil {
		return err
	}
	p.Covers, err = covers(ctx, q, entries)
	return err
}

// covers returns the first songs that are on different albums. It rarely reads more than a few.
func covers(ctx context.Context, q querier, entries query) ([]model.Track, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT t.id, t.album_id FROM (`+entries.sql+`) e CROSS JOIN tracks t ON t.id = e.track_id AND t.missing = 0`+entryOrder+" LIMIT ?",
		append(slices.Clone(entries.args), coverSongs)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	seen := map[model.Track]bool{}
	var found []model.Track
	for len(found) < maxCovers && rows.Next() {
		var (
			id    int64
			album sql.NullInt64
		)
		if err := rows.Scan(&id, &album); err != nil {
			return nil, err
		}
		key := model.Track{AlbumID: optionalID(album)}
		if !album.Valid {
			key.ID = formatID(id)
		}
		if !seen[key] {
			seen[key] = true
			found = append(found, model.Track{ID: formatID(id), AlbumID: key.AlbumID})
		}
	}
	return found, rows.Err()
}

// PlaylistSong is an entry of a playlist.
type PlaylistSong struct {
	EntryID string
	TrackID string
	// Missing is true if the file is gone, or not in the library anymore.
	Missing bool
}

// PlaylistSongs returns all songs of a playlist in order, missing ones included, and its name.
func (s *Store) PlaylistSongs(ctx context.Context, id string) (name string, songs []PlaylistSong, err error) {
	err = s.readTx(ctx, func(tx *sql.Tx) error {
		p, err := findPlaylist(ctx, tx, id)
		if err != nil {
			return err
		}
		entries, err := p.entries()
		if err != nil {
			return err
		}
		name = p.Name
		songs, err = queryAll(ctx, tx, scanPlaylistSong, `
			SELECT e.entry_id, e.track_id, t.id IS NULL
			FROM (`+entries.sql+`) e LEFT JOIN tracks t ON t.id = e.track_id AND t.missing = 0`+entryOrder, entries.args...)
		return err
	})
	if err != nil {
		return "", nil, fmt.Errorf("list the songs of a playlist: %w", err)
	}
	return name, songs, nil
}

func scanPlaylistSong(row scanner) (PlaylistSong, error) {
	var (
		entry, track int64
		song         PlaylistSong
	)
	err := row.Scan(&entry, &track, &song.Missing)
	song.EntryID, song.TrackID = formatID(entry), formatID(track)
	return song, err
}

// PlaylistPage lists the songs of a playlist in order. Missing ones are marked.
func (s *Store) PlaylistPage(ctx context.Context, id string, r Range) (model.Page[model.PlaylistEntry], error) {
	page := model.Page[model.PlaylistEntry]{Items: []model.PlaylistEntry{}}
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		p, err := findPlaylist(ctx, tx, id)
		if err != nil {
			return err
		}
		entries, err := p.entries()
		if err != nil {
			return err
		}
		// This leaves out Missing, because loadTracks finds out.
		found, err := queryPage(ctx, tx, r, scanPlaylistSong,
			query{"SELECT count(*) FROM (" + entries.sql + ")", entries.args},
			query{"SELECT e.entry_id, e.track_id, 0 FROM (" + entries.sql + ") e" + entryOrder, entries.args})
		if err != nil {
			return err
		}
		page.Total = found.Total
		page.Items, err = loadEntries(ctx, tx, found.Items)
		return err
	})
	if err != nil {
		return model.Page[model.PlaylistEntry]{}, fmt.Errorf("list the songs of a playlist: %w", err)
	}
	return page, nil
}

func loadEntries(ctx context.Context, q querier, songs []PlaylistSong) ([]model.PlaylistEntry, error) {
	ids := make([]int64, len(songs))
	for i, song := range songs {
		var err error
		if ids[i], err = parseID(song.TrackID); err != nil {
			return nil, err
		}
	}
	tracks, err := loadTracks(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	if len(tracks) < len(ids) {
		lost, err := loadLostTracks(ctx, q, ids)
		if err != nil {
			return nil, err
		}
		tracks = append(tracks, lost...)
	}
	byID := make(map[string]model.Track, len(tracks))
	for _, t := range tracks {
		byID[t.ID] = t
	}
	out := make([]model.PlaylistEntry, len(songs))
	for i, song := range songs {
		out[i] = model.PlaylistEntry{ID: song.EntryID, Track: byID[song.TrackID]}
	}
	return out, nil
}

// CreatePlaylist saves a new playlist with these songs, and returns its ID.
func (s *Store) CreatePlaylist(ctx context.Context, name string, trackIDs []string) (string, error) {
	var id int64
	err := s.write(ctx, func(tx *sql.Tx) error {
		name, err := checkPlaylistName(name)
		if err != nil {
			return err
		}
		var n int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM playlists").Scan(&n); err != nil {
			return err
		}
		if n >= MaxPlaylists {
			return fmt.Errorf("%w: there are too many playlists. Delete one first", ErrInvalid)
		}
		now := s.now().UnixMilli()
		res, err := tx.ExecContext(ctx, "INSERT INTO playlists (name, sort_key, created_at, updated_at) VALUES (?, ?, ?, ?)",
			name, sortKey(name), now, now)
		if err != nil {
			return err
		}
		if id, err = res.LastInsertId(); err != nil {
			return err
		}
		_, err = appendSongs(ctx, tx, id, trackIDs)
		return err
	})
	if err != nil {
		return "", fmt.Errorf("create playlist: %w", err)
	}
	return formatID(id), nil
}

func checkPlaylistName(name string) (string, error) {
	name = cleanText(name)
	switch {
	case name == "":
		return "", fmt.Errorf("%w: enter a playlist name", ErrInvalid)
	case utf8.RuneCountInString(name) > MaxPlaylistName:
		return "", fmt.Errorf("%w: enter a shorter playlist name", ErrInvalid)
	}
	return name, nil
}

// changePlaylist runs change for a playlist of people, and notes the time.
func (s *Store) changePlaylist(ctx context.Context, id string, change func(tx *sql.Tx, id int64) error) error {
	n, err := ownPlaylistID(id)
	if err != nil {
		return err
	}
	return s.write(ctx, func(tx *sql.Tx) error {
		if err := execOne(ctx, tx, "UPDATE playlists SET updated_at = ? WHERE id = ?", s.now().UnixMilli(), n); err != nil {
			return err
		}
		return change(tx, n)
	})
}

// RenamePlaylist changes a playlist's name. Its ID stays.
func (s *Store) RenamePlaylist(ctx context.Context, id, name string) error {
	err := s.changePlaylist(ctx, id, func(tx *sql.Tx, id int64) error {
		name, err := checkPlaylistName(name)
		if err != nil {
			return err
		}
		return execOne(ctx, tx, "UPDATE playlists SET name = ?, sort_key = ? WHERE id = ?", name, sortKey(name), id)
	})
	if err != nil {
		return fmt.Errorf("rename playlist: %w", err)
	}
	return nil
}

// DeletePlaylist deletes a playlist, or returns ErrNotFound. Its songs stay in the library.
func (s *Store) DeletePlaylist(ctx context.Context, id string) error {
	err := s.changePlaylist(ctx, id, func(tx *sql.Tx, id int64) error {
		if err := execOne(ctx, tx, "DELETE FROM playlists WHERE id = ?", id); err != nil {
			return err
		}
		return forgetLostTracks(ctx, tx)
	})
	if err != nil {
		return fmt.Errorf("delete playlist: %w", err)
	}
	return nil
}

// AddToPlaylist adds songs at the end. Unknown ones are left out, and if that is all, it returns ErrNotFound.
//
// If the playlist has some of them already, missing ones included, it asks repeats what to do, unless that is nil. An error
// from there means that nothing is added. It returns how many entries are new.
func (s *Store) AddToPlaylist(ctx context.Context, id string, trackIDs []string, repeats func(Repeated) (onlyNew bool, err error)) (added int, err error) {
	err = s.changePlaylist(ctx, id, func(tx *sql.Tx, id int64) error {
		if repeats == nil {
			added, err = appendSongs(ctx, tx, id, trackIDs)
			return err
		}
		found, fresh, err := findRepeated(ctx, tx, id, trackIDs)
		if err != nil {
			return err
		}
		if found.Count > 0 {
			onlyNew, err := repeats(found)
			if err != nil {
				return err
			}
			if onlyNew {
				trackIDs = fresh
			}
		}
		added, err = appendSongs(ctx, tx, id, trackIDs)
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("add to playlist: %w", err)
	}
	return added, nil
}

// Repeated tells how many of the songs that are to be added a playlist has already. A song that is there or among the
// added ones more than once counts once.
type Repeated struct {
	Playlist string // its name
	Count    int
	Songs    int // all that are to be added
}

// findRepeated also returns the songs that the playlist doesn't have, each once.
func findRepeated(ctx context.Context, tx *sql.Tx, playlistID int64, trackIDs []string) (found Repeated, fresh []string, err error) {
	list, err := parseIDs(trackIDs)
	if err != nil {
		return found, nil, err
	}
	if err := tx.QueryRowContext(ctx, "SELECT name FROM playlists WHERE id = ?", playlistID).Scan(&found.Playlist); err != nil {
		return found, nil, err
	}
	ids, err := queryAll(ctx, tx, scanInt, "SELECT j.value FROM json_each(?) AS j WHERE "+knownSong+" GROUP BY j.value ORDER BY min(j.key)", list)
	if err != nil {
		return found, nil, err
	}
	here, err := queryAll(ctx, tx, scanInt, "SELECT DISTINCT track_id FROM playlist_entries WHERE playlist_id = ?", playlistID)
	if err != nil {
		return found, nil, err
	}
	has := make(map[int64]bool, len(here))
	for _, id := range here {
		has[id] = true
	}
	found.Songs = len(ids)
	for _, id := range ids {
		if has[id] {
			found.Count++
		} else {
			fresh = append(fresh, formatID(id))
		}
	}
	return found, fresh, nil
}

// knownSong is SQL that leaves out IDs from json_each, called j, which no song has.
const knownSong = "(EXISTS (SELECT 1 FROM tracks WHERE id = j.value) OR EXISTS (SELECT 1 FROM lost_tracks WHERE id = j.value))"

func appendSongs(ctx context.Context, tx *sql.Tx, playlistID int64, trackIDs []string) (added int, err error) {
	if len(trackIDs) == 0 {
		return 0, nil
	}
	list, err := parseIDs(trackIDs)
	if err != nil {
		return 0, err
	}
	var count, end int64
	err = tx.QueryRowContext(ctx, "SELECT count(*), coalesce(max(position), 0) FROM playlist_entries WHERE playlist_id = ?", playlistID).
		Scan(&count, &end)
	if err != nil {
		return 0, err
	}
	res, err := tx.ExecContext(ctx, `
		INSERT INTO playlist_entries (playlist_id, position, track_id)
		SELECT ?, ? + (j.key + 1) * ?, j.value FROM json_each(?) AS j WHERE `+knownSong+` ORDER BY j.key`,
		playlistID, end, int64(positionGap), list)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	switch {
	case err != nil:
		return 0, err
	case n == 0:
		return 0, ErrNotFound
	case count+n > MaxPlaylistSongs:
		return 0, fmt.Errorf("%w: a playlist can have 50,000 songs. Choose fewer songs", ErrInvalid)
	}
	return int(n), nil
}

// parseIDs returns the IDs for json_each, without those that can't exist.
func parseIDs(ids []string) (string, error) {
	numbers := make([]int64, 0, len(ids))
	for _, id := range ids {
		if n, err := parseID(id); err == nil {
			numbers = append(numbers, n)
		}
	}
	return idList(numbers)
}

// RemoveFromPlaylist removes entries. Those that are gone already are fine.
func (s *Store) RemoveFromPlaylist(ctx context.Context, id string, entryIDs []string) error {
	list, err := parseIDs(entryIDs)
	if err == nil {
		err = s.changePlaylist(ctx, id, func(tx *sql.Tx, id int64) error {
			_, err := tx.ExecContext(ctx, "DELETE FROM playlist_entries WHERE playlist_id = ? AND id IN (SELECT value FROM json_each(?))", id, list)
			if err != nil {
				return err
			}
			return forgetLostTracks(ctx, tx)
		})
	}
	if err != nil {
		return fmt.Errorf("remove from playlist: %w", err)
	}
	return nil
}

// RemoveMissingFromPlaylist removes the songs whose files are gone. Those on a share that is disconnected stay.
func (s *Store) RemoveMissingFromPlaylist(ctx context.Context, id string) error {
	err := s.changePlaylist(ctx, id, func(tx *sql.Tx, id int64) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM playlist_entries
			WHERE playlist_id = ? AND NOT EXISTS (SELECT 1 FROM tracks t WHERE t.id = track_id AND t.missing = 0)`, id)
		if err != nil {
			return err
		}
		return forgetLostTracks(ctx, tx)
	})
	if err != nil {
		return fmt.Errorf("remove missing songs from playlist: %w", err)
	}
	return nil
}

// MoveInPlaylist puts entries before another one, or at the end if before is empty. Among themselves, they get the order
// of entryIDs.
func (s *Store) MoveInPlaylist(ctx context.Context, id string, entryIDs []string, before string) error {
	err := s.changePlaylist(ctx, id, func(tx *sql.Tx, id int64) error {
		entryIDs := unique(entryIDs)
		list, err := parseIDs(entryIDs)
		if err != nil {
			return err
		}
		var known int
		err = tx.QueryRowContext(ctx, "SELECT count(*) FROM playlist_entries WHERE playlist_id = ? AND id IN (SELECT value FROM json_each(?))", id, list).
			Scan(&known)
		if err != nil {
			return err
		}
		if known != len(entryIDs) {
			return errPlaylistChanged
		}
		first, step, err := makeRoom(ctx, tx, id, list, int64(known), before)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE playlist_entries SET position = ? + j.key * ? FROM json_each(?) AS j
			WHERE playlist_entries.id = j.value`, first, step, list)
		return err
	})
	if err != nil {
		return fmt.Errorf("move in playlist: %w", err)
	}
	return nil
}

var errPlaylistChanged = fmt.Errorf("%w: this song isn't in the playlist anymore. Reload the page", ErrInvalid)

// makeRoom finds n positions in front of an entry, or at the end. moved is the list of the entries that go there, which
// don't count.
func makeRoom(ctx context.Context, tx *sql.Tx, playlistID int64, moved string, n int64, before string) (first, step int64, err error) {
	for {
		low, high, err := neighbors(ctx, tx, playlistID, moved, before)
		switch {
		case err != nil:
			return 0, 0, err
		case !high.Valid:
			return low.Int64 + positionGap, positionGap, nil
		case !low.Valid:
			return high.Int64 - n*positionGap, positionGap, nil
		}
		if step := (high.Int64 - low.Int64) / (n + 1); step > 0 {
			return low.Int64 + step, step, nil
		}
		// It takes 32 moves to one place until this is necessary, and then there is room again.
		_, err = tx.ExecContext(ctx, `
			UPDATE playlist_entries SET position = o.place * ? FROM (
				SELECT e.id, row_number() OVER (ORDER BY e.position, e.id) AS place FROM playlist_entries e WHERE e.playlist_id = ?
			) AS o WHERE playlist_entries.id = o.id`, int64(positionGap), playlistID)
		if err != nil {
			return 0, 0, err
		}
	}
}

// neighbors returns the positions between which the moved entries go. Either is NULL if there is nothing on that side.
func neighbors(ctx context.Context, tx *sql.Tx, playlistID int64, moved, before string) (low, high sql.NullInt64, err error) {
	const others = "FROM playlist_entries WHERE playlist_id = ? AND id NOT IN (SELECT value FROM json_each(?))"
	if before != "" {
		var target int64
		id, err := parseID(before)
		if err == nil {
			err = tx.QueryRowContext(ctx, "SELECT position FROM playlist_entries WHERE playlist_id = ? AND id = ?", playlistID, id).Scan(&target)
		}
		if errors.Is(notFound(err), ErrNotFound) {
			return low, high, errPlaylistChanged
		}
		if err != nil {
			return low, high, err
		}
		// The entry can be one of those that move. Then, the next one that stays counts.
		err = tx.QueryRowContext(ctx, "SELECT min(position) "+others+" AND position >= ?", playlistID, moved, target).Scan(&high)
		if err != nil {
			return low, high, err
		}
	}
	if high.Valid {
		err = tx.QueryRowContext(ctx, "SELECT max(position) "+others+" AND position < ?", playlistID, moved, high.Int64).Scan(&low)
	} else {
		err = tx.QueryRowContext(ctx, "SELECT max(position) "+others, playlistID, moved).Scan(&low)
	}
	return low, high, err
}

// SongFile is a song and where its file is, for M3U files.
type SongFile struct {
	TrackID string
	// MusicFolder is the full path of the music folder, and Path the one inside it, with slashes.
	MusicFolder string
	Path        string
	Title       string
	Artist      string
	Duration    float64 // seconds
	Missing     bool
}

func scanSongFile(row scanner) (SongFile, error) {
	var (
		f  SongFile
		id int64
	)
	err := row.Scan(&id, &f.MusicFolder, &f.Path, &f.Title, &f.Artist, &f.Duration, &f.Missing)
	f.TrackID = formatID(id)
	return f, err
}

// EachSongFile calls fn for every song in the library, missing ones included, in the order of their IDs.
func (s *Store) EachSongFile(ctx context.Context, fn func(SongFile)) error {
	rows, err := s.read.QueryContext(ctx, `
		SELECT t.id, m.path, t.path, t.title, t.artist, t.duration, t.missing OR NOT m.available
		FROM tracks t CROSS JOIN music_folders m ON m.id = t.music_folder_id ORDER BY t.id`)
	if err != nil {
		return fmt.Errorf("read the library's files: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		f, err := scanSongFile(rows)
		if err != nil {
			return fmt.Errorf("read the library's files: %w", err)
		}
		fn(f)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read the library's files: %w", err)
	}
	return nil
}

// PlaylistFiles returns the files of a playlist's songs in order, missing ones included, and its name.
func (s *Store) PlaylistFiles(ctx context.Context, id string) (name string, files []SongFile, err error) {
	err = s.readTx(ctx, func(tx *sql.Tx) error {
		p, err := findPlaylist(ctx, tx, id)
		if err != nil {
			return err
		}
		entries, err := p.entries()
		if err != nil {
			return err
		}
		name = p.Name
		files, err = queryAll(ctx, tx, scanSongFile, `
			SELECT e.track_id, coalesce(m.path, l.music_folder), coalesce(t.path, l.path), coalesce(t.title, l.title),
				coalesce(t.artist, l.artist), coalesce(t.duration, l.duration), t.id IS NULL OR t.missing OR NOT m.available
			FROM (`+entries.sql+`) e LEFT JOIN tracks t ON t.id = e.track_id LEFT JOIN music_folders m ON m.id = t.music_folder_id
			LEFT JOIN lost_tracks l ON l.id = e.track_id`+entryOrder, entries.args...)
		return err
	})
	if err != nil {
		return "", nil, fmt.Errorf("list the files of a playlist: %w", err)
	}
	return name, files, nil
}

// PlaylistNames returns the names that people gave their playlists.
func (s *Store) PlaylistNames(ctx context.Context) ([]string, error) {
	names, err := queryAll(ctx, s.read, scanString, "SELECT name FROM playlists")
	if err != nil {
		return nil, fmt.Errorf("list the names of playlists: %w", err)
	}
	return names, nil
}

// SameText returns text in a form in which two spellings of a name are alike: without case, accents, and extra spaces.
// The name of a file can be in an old encoding.
func SameText(text string) string { return fold(charset.Decode(text)) }

// Lost tracks. Only removing a music folder deletes tracks. Songs in playlists leave a trace here then, so that adding the
// folder again, even at another place, makes the playlists whole.

// keepLostTrack remembers a track that is about to be deleted, if a playlist has it.
func (b *libraryBatch) keepLostTrack(ctx context.Context, id int64) error {
	return b.exec(ctx, `
		INSERT INTO lost_tracks (id, content_key, music_folder, path, title, artist, album, duration)
		SELECT t.id, t.content_key, m.path, t.path, t.title, t.artist, t.album, t.duration
		FROM tracks t JOIN music_folders m ON m.id = t.music_folder_id
		WHERE t.id = ? AND EXISTS (SELECT 1 FROM playlist_entries WHERE track_id = t.id)`, id)
}

// findLostTrack returns the ID that a new file had before its music folder was removed, or that a backup gave it, or NULL.
func (b *libraryBatch) findLostTrack(ctx context.Context, content []byte) (sql.NullInt64, error) {
	var id sql.NullInt64
	_, err := b.get(ctx, []any{&id}, "SELECT id FROM lost_tracks WHERE content_key = ? ORDER BY id LIMIT 1", content)
	return id, err
}

// endLostTrack gives a track that is back in the library what waited for it.
func (b *libraryBatch) endLostTrack(ctx context.Context, id int64) error {
	for _, query := range []string{
		"INSERT INTO favorites (track_id, added_at) SELECT track_id, added_at FROM lost_favorites WHERE track_id = ?",
		"INSERT INTO plays (track_id, count, last_played_at) SELECT track_id, count, last_played_at FROM lost_plays WHERE track_id = ?",
		"DELETE FROM lost_tracks WHERE id = ?",
	} {
		if err := b.exec(ctx, query, id); err != nil {
			return err
		}
	}
	return nil
}

func loadLostTracks(ctx context.Context, q querier, ids []int64) ([]model.Track, error) {
	list, err := idList(ids)
	if err != nil {
		return nil, err
	}
	return queryAll(ctx, q, scanLostTrack,
		"SELECT id, title, artist, album, duration FROM lost_tracks WHERE id IN (SELECT value FROM json_each(?))", list)
}

func scanLostTrack(row scanner) (model.Track, error) {
	var id int64
	t := model.Track{Missing: true}
	err := row.Scan(&id, &t.Title, &t.Artist, &t.Album, &t.Duration)
	t.ID = formatID(id)
	return t, err
}

// forgetLostTracks deletes those that no playlist has anymore, and that weren't favorites or played either.
func forgetLostTracks(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM lost_tracks WHERE NOT EXISTS (SELECT 1 FROM playlist_entries WHERE track_id = lost_tracks.id)
		AND NOT EXISTS (SELECT 1 FROM lost_favorites WHERE track_id = lost_tracks.id)
		AND NOT EXISTS (SELECT 1 FROM lost_plays WHERE track_id = lost_tracks.id)`)
	return err
}
