package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"math"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/text/unicode/norm"
)

// Tracks per transaction. Readers never wait for a writer, but other writers do, so a batch must
// be short. A directory is kept in one batch if possible, because album IDs survive a rename best
// when the whole album changes at once.
const (
	batchSize    = 250
	maxBatchSize = 1000
)

// variousArtists is the album artist of compilations.
const variousArtists = "Various Artists"

// AudioFile is a file that a scan found, with its tags. Empty and zero values mean "not tagged".
type AudioFile struct {
	// Path is inside the music folder, with slashes.
	Path    string
	Size    int64
	ModTime time.Time
	// AddedAt is when the track counts as added if it is new. The zero value means now.
	AddedAt time.Time

	Title       string
	Artist      string
	AlbumArtist string
	Album       string
	Genres      []string
	Compilation bool
	Year        int
	Disc        int
	Number      int

	Duration   float64 // seconds
	Format     string  // lowercase codec name
	SampleRate int
	BitDepth   int
	Channels   int
	Bitrate    int // kbit/s
	HasArt     bool

	// Set by repairTags, before it changes the texts.
	content []byte // the content key
	rawTags string // the column of that name
}

// SaveResult counts what SaveTracks did.
type SaveResult struct {
	Added   int
	Updated int
	// Moved are files that appeared in a new place and kept their ID.
	Moved int
}

// SaveTracks adds or updates the tracks of a music folder. A file keeps its track ID if its path is
// known, whatever its tags say now. A new path takes over the ID of a missing track with the same
// size and tags, so call SetTracksMissing before SaveTracks, or moved files become new tracks.
//
// It saves in batches, and lists stay readable meanwhile. After an error, the batches before it
// are kept, and the result counts them. Pass each path once, sorted, so that albums stay together.
func (s *Store) SaveTracks(ctx context.Context, musicFolderID string, files []AudioFile) (SaveResult, error) {
	var total SaveResult
	folderID, err := parseID(musicFolderID)
	if err != nil {
		return total, fmt.Errorf("save tracks: %w", err)
	}
	for len(files) > 0 {
		n := batchEnd(files)
		var batch SaveResult
		err := s.writeLibrary(ctx, func(b *libraryBatch) error {
			repaired, others, err := b.repairTags(ctx, folderID, files[:n])
			if err != nil {
				return fmt.Errorf("repair tags: %w", err)
			}
			for _, f := range repaired {
				if err := b.saveFile(ctx, folderID, f, &batch); err != nil {
					return fmt.Errorf("%s: %w", f.Path, err)
				}
			}
			return b.saveAgain(ctx, folderID, others)
		})
		if err != nil {
			return total, fmt.Errorf("save tracks: %w", err)
		}
		total.Added += batch.Added
		total.Updated += batch.Updated
		total.Moved += batch.Moved
		files = files[n:]
	}
	return total, nil
}

// batchEnd returns how many files to save next.
func batchEnd(files []AudioFile) int {
	n := min(batchSize, len(files))
	for n < len(files) && n < maxBatchSize && path.Dir(files[n].Path) == path.Dir(files[n-1].Path) {
		n++
	}
	return n
}

// SetTracksMissing records that files are gone or back. Missing tracks keep their ID, favorites,
// and plays, but leave every list except those asked for by ID. Don't mark the files of an
// unavailable music folder: use SetMusicFolderAvailable. Unknown IDs are ignored.
func (s *Store) SetTracksMissing(ctx context.Context, trackIDs []string, missing bool) error {
	for chunk := range slices.Chunk(trackIDs, batchSize) {
		err := s.writeLibrary(ctx, func(b *libraryBatch) error {
			var back []int64
			for _, trackID := range chunk {
				id, err := parseID(trackID)
				if err != nil {
					continue
				}
				if err := b.setMissing(ctx, id, missing); err != nil {
					return err
				}
				back = append(back, id)
			}
			if missing {
				return nil
			}
			return b.repairBack(ctx, back)
		})
		if err != nil {
			return fmt.Errorf("mark missing tracks: %w", err)
		}
	}
	return nil
}

// libraryBatch is one transaction that changes tracks. It collects what the changes affect, and
// finish then brings albums, artists, genres, and counts up to date once for all of them.
type libraryBatch struct {
	tx    *sql.Tx
	stmts map[string]statement
	now   time.Time

	directories map[directoryPath]directory
	parents     map[int64]int64 // directory to parent, 0 at the top
	artists     map[string]int64
	genres      map[string]int64

	albums *albumPlan
	// changed are tracks whose genres need to be written again. The value is false for new tracks,
	// which have none yet.
	changed        map[int64]bool
	touchedAlbums  map[int64]bool
	touchedArtists map[int64]bool
	directoryDelta map[int64]int
	genreDelta     map[int64]int
}

type directoryPath struct {
	musicFolderID int64
	path          string
}

type directory struct {
	id  int64
	key string
}

// writeLibrary runs fn in a transaction and completes the changes it made.
func (s *Store) writeLibrary(ctx context.Context, fn func(b *libraryBatch) error) error {
	return s.write(ctx, func(tx *sql.Tx) (err error) {
		b := &libraryBatch{
			tx: tx, stmts: map[string]statement{}, now: s.now(),
			directories: map[directoryPath]directory{}, parents: map[int64]int64{},
			artists: map[string]int64{}, genres: map[string]int64{},
			albums: newAlbumPlan(), changed: map[int64]bool{},
			touchedAlbums: map[int64]bool{}, touchedArtists: map[int64]bool{},
			directoryDelta: map[int64]int{}, genreDelta: map[int64]int{},
		}
		defer func() {
			for _, stmt := range b.stmts {
				err = errors.Join(err, stmt.prepared.Close())
			}
		}()
		if err := fn(b); err != nil {
			return err
		}
		return b.finish(ctx)
	})
}

// statement is a prepared statement that lives as long as the batch, whose end closes it.
type statement struct{ prepared *sql.Stmt }

// prepare returns the statement for a query. Preparing is most of the cost of a small one, so each
// is prepared once.
func (b *libraryBatch) prepare(ctx context.Context, query string) (statement, error) {
	if stmt, ok := b.stmts[query]; ok {
		return stmt, nil
	}
	prepared, err := b.tx.PrepareContext(ctx, query)
	if err != nil {
		return statement{}, err
	}
	b.stmts[query] = statement{prepared}
	return b.stmts[query], nil
}

func (b *libraryBatch) exec(ctx context.Context, query string, args ...any) error {
	stmt, err := b.prepare(ctx, query)
	if err != nil {
		return err
	}
	_, err = stmt.prepared.ExecContext(ctx, args...)
	return err
}

func (b *libraryBatch) insert(ctx context.Context, query string, args ...any) (id int64, err error) {
	stmt, err := b.prepare(ctx, query)
	if err != nil {
		return 0, err
	}
	res, err := stmt.prepared.ExecContext(ctx, args...)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// get reads one row. It reports false if there is none.
func (b *libraryBatch) get(ctx context.Context, dest []any, query string, args ...any) (bool, error) {
	stmt, err := b.prepare(ctx, query)
	if err != nil {
		return false, err
	}
	err = stmt.prepared.QueryRowContext(ctx, args...).Scan(dest...)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// storedTrack is what a change needs to know about a track's row before it.
type storedTrack struct {
	id          int64
	directoryID int64
	missing     bool
	albumID     sql.NullInt64
	artistID    sql.NullInt64
	groupDir    sql.NullInt64
	groupKey    sql.NullString
}

const storedTrackColumns = "SELECT id, directory_id, missing, album_id, artist_id, group_dir, group_key FROM tracks "

func (t *storedTrack) dest() []any {
	return []any{&t.id, &t.directoryID, &t.missing, &t.albumID, &t.artistID, &t.groupDir, &t.groupKey}
}

// leave notes everything that the track's present row counts in.
func (b *libraryBatch) leave(t storedTrack) {
	if !t.missing {
		b.directoryDelta[t.directoryID]--
	}
	if t.albumID.Valid {
		b.touchedAlbums[t.albumID.Int64] = true
	}
	if t.artistID.Valid {
		b.touchedArtists[t.artistID.Int64] = true
	}
	if t.groupDir.Valid {
		b.albums.addGroup(albumGroup{t.groupDir.Int64, t.groupKey.String})
	}
}

func (b *libraryBatch) saveFile(ctx context.Context, folderID int64, f AudioFile, result *SaveResult) error {
	if !filepath.IsLocal(f.Path) || path.Clean(f.Path) != f.Path || f.Path == "." {
		return fmt.Errorf("%w: not a path inside a music folder", ErrInvalid)
	}
	f = tidyTags(f)
	dirPath := parentPath(f.Path)
	dir, err := b.directory(ctx, directoryPath{folderID, dirPath})
	if err != nil {
		return err
	}
	artistID, err := b.artist(ctx, f.Artist)
	if err != nil {
		return err
	}
	group, err := b.groupOf(ctx, folderID, f, dirPath, dir.id)
	if err != nil {
		return err
	}
	row := trackRow{f, folderID, dir.id, artistID, group}

	old, moved, err := b.findTrack(ctx, folderID, f)
	if err != nil {
		return err
	}
	id := old.id
	if id == 0 {
		if id, err = b.insertTrack(ctx, row); err != nil {
			return err
		}
		result.Added++
	} else {
		b.leave(old)
		if err = b.updateTrack(ctx, id, row); err != nil {
			return err
		}
		if moved {
			result.Moved++
		} else {
			result.Updated++
		}
	}
	b.changed[id] = old.id != 0
	b.directoryDelta[dir.id]++
	if artistID.Valid {
		b.touchedArtists[artistID.Int64] = true
	}
	b.planAlbum(id, old.albumID, f, group)
	return b.exec(ctx, "INSERT INTO tracks_fts (rowid, title, artist, album) VALUES (?, ?, ?, ?)",
		id, searchText(f.Title), searchText(f.Artist+" "+f.AlbumArtist), searchText(f.Album))
}

// findTrack returns the row that a file belongs to: the one at its path, or a missing track that
// was moved there. The row's ID is 0 if the file is new.
func (b *libraryBatch) findTrack(ctx context.Context, folderID int64, f AudioFile) (t storedTrack, moved bool, err error) {
	found, err := b.get(ctx, t.dest(), storedTrackColumns+"WHERE music_folder_id = ? AND path = ?", folderID, f.Path)
	if err != nil || found {
		return t, false, err
	}
	// Copies of one file are alike. The one with the same name is the likeliest.
	found, err = b.get(ctx, t.dest(), storedTrackColumns+
		"WHERE content_key = ? AND missing = 1 ORDER BY file_key = ? DESC, id LIMIT 1", f.content, fileKey(path.Base(f.Path)))
	return t, found, err
}

// trackRow is what the columns of a track are made from.
type trackRow struct {
	AudioFile
	folderID    int64
	directoryID int64
	artistID    sql.NullInt64
	group       albumGroup
}

// trackColumns must match trackRow.values.
const trackColumns = `music_folder_id, directory_id, path, size, mtime_ns, content_key,
	title, artist, album_artist, album, genre, compilation, year, disc, number, duration,
	format, sample_rate, bit_depth, channels, bitrate, has_art, raw_tags,
	artist_id, group_dir, group_key, sort_key, artist_sort_key, album_sort_key, file_key`

const trackValues = "?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?"

func (r trackRow) values() []any {
	grouped := r.group.dir != 0
	name := fileKey(path.Base(r.Path))
	return []any{
		r.folderID, r.directoryID, r.Path, r.Size, r.ModTime.UnixNano(), r.content,
		r.Title, r.Artist, r.AlbumArtist, r.Album, strings.Join(r.Genres, "; "), r.Compilation,
		r.Year, r.Disc, r.Number, r.Duration,
		r.Format, r.SampleRate, r.BitDepth, r.Channels, r.Bitrate, r.HasArt, r.rawTags,
		r.artistID, sql.NullInt64{Int64: r.group.dir, Valid: grouped}, sql.NullString{String: r.group.title, Valid: grouped},
		// The album part is replaced when the track gets its album. This is right for one without.
		sortKey(r.Title), sortKey(r.Artist), last + sepPart + sortKey(r.Title), name,
	}
}

func (b *libraryBatch) insertTrack(ctx context.Context, r trackRow) (int64, error) {
	added := r.AddedAt
	if added.IsZero() {
		added = b.now
	}
	lost, err := b.findLostTrack(ctx, r.content)
	if err != nil {
		return 0, err
	}
	id, err := b.insert(ctx, "INSERT INTO tracks (id, added_at, "+trackColumns+") VALUES (?, ?, "+trackValues+")",
		append([]any{lost, added.UnixMilli()}, r.values()...)...)
	if err != nil || !lost.Valid {
		return id, err
	}
	return id, b.endLostTrack(ctx, id)
}

// updateTrack rewrites a row. A track that still has an album keeps the old one for now, which
// tells albumFor which album was renamed.
func (b *libraryBatch) updateTrack(ctx context.Context, id int64, r trackRow) error {
	if err := b.exec(ctx, "DELETE FROM tracks_fts WHERE rowid = ?", id); err != nil {
		return err
	}
	return b.exec(ctx, "UPDATE tracks SET ("+trackColumns+") = ("+trackValues+`),
		missing = 0, appearance = 2, album_id = iif(?, NULL, album_id) WHERE id = ?`,
		append(r.values(), r.Album == "", id)...)
}

func (b *libraryBatch) setMissing(ctx context.Context, id int64, missing bool) error {
	var t storedTrack
	found, err := b.get(ctx, t.dest(), storedTrackColumns+"WHERE id = ?", id)
	if err != nil || !found || t.missing == missing {
		return err
	}
	b.leave(t)
	if !missing {
		b.directoryDelta[t.directoryID]++
	}
	b.changed[id] = true
	return b.exec(ctx, "UPDATE tracks SET missing = ? WHERE id = ?", missing, id)
}

func (b *libraryBatch) deleteTrack(ctx context.Context, id int64) error {
	var t storedTrack
	found, err := b.get(ctx, t.dest(), storedTrackColumns+"WHERE id = ?", id)
	if err != nil || !found {
		return err
	}
	b.leave(t)
	if err := b.keepLostTrack(ctx, id); err != nil {
		return err
	}
	if err := b.dropGenres(ctx, id); err != nil {
		return err
	}
	if err := b.exec(ctx, "DELETE FROM tracks_fts WHERE rowid = ?", id); err != nil {
		return err
	}
	return b.exec(ctx, "DELETE FROM tracks WHERE id = ?", id)
}

// directory returns a directory's row, and creates it and its parents if needed. Directories
// without tracks are hidden, and stay so that a folder that comes back keeps its ID.
func (b *libraryBatch) directory(ctx context.Context, at directoryPath) (directory, error) {
	if dir, ok := b.directories[at]; ok {
		return dir, nil
	}
	dir, found, err := b.storedDirectory(ctx, at)
	if err != nil {
		return directory{}, err
	}
	if !found {
		if at.path == "" {
			return directory{}, ErrNotFound // The music folder was removed meanwhile.
		}
		parent, err := b.directory(ctx, directoryPath{at.musicFolderID, parentPath(at.path)})
		if err != nil {
			return directory{}, err
		}
		// If the parent has only another spelling now, this one came along.
		if dir, found, err = b.storedDirectory(ctx, at); err != nil {
			return directory{}, err
		}
		if !found {
			if dir, err = b.newDirectory(ctx, at, parent); err != nil {
				return directory{}, err
			}
		}
	}
	b.directories[at] = dir
	return dir, nil
}

func (b *libraryBatch) storedDirectory(ctx context.Context, at directoryPath) (dir directory, found bool, err error) {
	found, err = b.get(ctx, []any{&dir.id, &dir.key},
		"SELECT id, tree_key FROM directories WHERE music_folder_id = ? AND path = ?", at.musicFolderID, at.path)
	return dir, found, err
}

func (b *libraryBatch) newDirectory(ctx context.Context, at directoryPath, parent directory) (directory, error) {
	name := path.Base(at.path)
	dir := directory{key: directoryKey(parent.key, name)}
	var err error
	if dir.id, err = b.respelledDirectory(ctx, at, parent, dir.key); err != nil || dir.id != 0 {
		return dir, err
	}
	shown := ReadableName(name)
	dir.id, err = b.insert(ctx, "INSERT INTO directories (music_folder_id, parent_id, path, name, tree_key, sort_key) VALUES (?, ?, ?, ?, ?, ?)",
		at.musicFolderID, parent.id, at.path, shown, dir.key, sortKey(shown))
	if err != nil {
		return dir, err
	}
	return dir, b.exec(ctx, "INSERT INTO directories_fts (rowid, name) VALUES (?, ?)", dir.id, searchText(shown))
}

// respelledDirectory finds the row of a new directory under the same name with its accents apart or in one
// piece, if nothing is there anymore, and gives it the new path. A share can change that for all names, for
// example when it is connected in another way. The ID is 0 if there is no such row.
func (b *libraryBatch) respelledDirectory(ctx context.Context, at directoryPath, parent directory, key string) (id int64, err error) {
	name := path.Base(at.path)
	composed := norm.NFC.String(name)
	if composed == name && norm.NFD.String(name) == name {
		return 0, nil // There is only one way to write it.
	}
	first := parent.key + sepPart + fileKey(name) // Then come those that differ in accents or case.
	others, err := b.paths(ctx, "SELECT id, path, tree_key FROM directories WHERE parent_id = ? AND tree_key >= ? AND tree_key <= ? AND track_count = 0",
		parent.id, first, first+sepTwin+last)
	if err != nil {
		return 0, err
	}
	for _, old := range others {
		_, inUse := b.directories[directoryPath{at.musicFolderID, old.path}]
		if inUse || norm.NFC.String(path.Base(old.path)) != composed {
			continue
		}
		// What was inside moves along, or it would not be found at its own turn.
		inside, err := b.paths(ctx, "SELECT id, path, tree_key FROM directories WHERE music_folder_id = ? AND tree_key > ? AND tree_key <= ?",
			at.musicFolderID, old.key+sepPart, old.key+sepPart+last)
		if err != nil {
			return 0, err
		}
		for _, dir := range append(inside, old) {
			if err := b.exec(ctx, "UPDATE directories SET path = ?, tree_key = ? WHERE id = ?",
				at.path+strings.TrimPrefix(dir.path, old.path), key+strings.TrimPrefix(dir.key, old.key), dir.id); err != nil {
				return 0, err
			}
		}
		return old.id, nil
	}
	return 0, nil
}

type directoryRow struct {
	id        int64
	path, key string
}

func (b *libraryBatch) paths(ctx context.Context, query string, args ...any) ([]directoryRow, error) {
	return queryAll(ctx, b.tx, func(row scanner) (d directoryRow, err error) {
		err = row.Scan(&d.id, &d.path, &d.key)
		return d, err
	}, query, args...)
}

// parentPath returns the directory of a path, with "" for the top.
func parentPath(p string) string {
	if dir := path.Dir(p); dir != "." {
		return dir
	}
	return ""
}

// artist returns the ID of the artist with this name, without guests, or NULL for no name. The
// spelling saved last is shown.
func (b *libraryBatch) artist(ctx context.Context, name string) (sql.NullInt64, error) {
	name = mainArtist(name)
	key := fold(name)
	if key == "" {
		return sql.NullInt64{}, nil
	}
	if id, ok := b.artists[key]; ok {
		return sql.NullInt64{Int64: id, Valid: true}, nil
	}
	var (
		id    int64
		known string
	)
	found, err := b.get(ctx, []any{&id, &known}, "SELECT id, name FROM artists WHERE key = ?", key)
	switch {
	case err != nil:
	case !found:
		id, err = b.insert(ctx, "INSERT INTO artists (key, name, sort_key) VALUES (?, ?, ?)", key, name, sortKey(name))
		if err == nil {
			err = b.exec(ctx, "INSERT INTO artists_fts (rowid, name) VALUES (?, ?)", id, searchText(name))
		}
	case known != name:
		// The key is the same, so sorting and search don't change.
		err = b.exec(ctx, "UPDATE artists SET name = ? WHERE id = ?", name, id)
	}
	if err != nil {
		return sql.NullInt64{}, err
	}
	b.artists[key] = id
	return sql.NullInt64{Int64: id, Valid: true}, nil
}

func (b *libraryBatch) genre(ctx context.Context, name string) (int64, error) {
	key := fold(name)
	if id, ok := b.genres[key]; ok {
		return id, nil
	}
	var id int64
	found, err := b.get(ctx, []any{&id}, "SELECT id FROM genres WHERE key = ?", key)
	if err == nil && !found {
		id, err = b.insert(ctx, "INSERT INTO genres (key, name, sort_key) VALUES (?, ?, ?)", key, name, sortKey(name))
		if err == nil {
			err = b.exec(ctx, "INSERT INTO genres_fts (rowid, name) VALUES (?, ?)", id, searchText(name))
		}
	}
	if err != nil {
		return 0, err
	}
	b.genres[key] = id
	return id, nil
}

// finish updates everything that is derived from tracks. The order matters: genres sort by album,
// albums collect their tracks' genres, and artists add up their albums.
func (b *libraryBatch) finish(ctx context.Context) error {
	if err := b.placeInAlbums(ctx); err != nil {
		return fmt.Errorf("group albums: %w", err)
	}
	for _, id := range slices.Sorted(maps.Keys(b.changed)) {
		if err := b.updateGenres(ctx, id); err != nil {
			return fmt.Errorf("update genres: %w", err)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(b.touchedAlbums)) {
		if err := b.recountAlbum(ctx, id); err != nil {
			return fmt.Errorf("update albums: %w", err)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(b.touchedArtists)) {
		if err := b.recountArtist(ctx, id); err != nil {
			return fmt.Errorf("update artists: %w", err)
		}
	}
	for id, n := range b.genreDelta {
		if err := b.exec(ctx, "UPDATE genres SET track_count = track_count + ? WHERE id = ?", n, id); err != nil {
			return fmt.Errorf("count genres: %w", err)
		}
	}
	return b.countDirectories(ctx)
}

func (b *libraryBatch) dropGenres(ctx context.Context, trackID int64) error {
	stmt, err := b.prepare(ctx, "SELECT genre_id FROM track_genres WHERE track_id = ?")
	if err != nil {
		return err
	}
	rows, err := stmt.prepared.QueryContext(ctx, trackID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return err
		}
		b.genreDelta[id]--
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return b.exec(ctx, "DELETE FROM track_genres WHERE track_id = ?", trackID)
}

// updateGenres writes the genre rows of a changed track again.
func (b *libraryBatch) updateGenres(ctx context.Context, trackID int64) error {
	if b.changed[trackID] {
		if err := b.dropGenres(ctx, trackID); err != nil {
			return err
		}
	}
	var genres, playKey string
	found, err := b.get(ctx, []any{&genres, &playKey}, `
		SELECT t.genre, coalesce(a.artist_sort_key, t.artist_sort_key) || char(1) || t.album_sort_key
		FROM tracks t LEFT JOIN albums a ON a.id = t.album_id WHERE t.id = ? AND t.missing = 0`, trackID)
	if err != nil || !found {
		return err
	}
	seen := map[int64]bool{}
	for _, name := range splitGenres(genres) {
		id, err := b.genre(ctx, name)
		if err != nil {
			return err
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		b.genreDelta[id]++
		err = b.exec(ctx, "INSERT INTO track_genres (track_id, genre_id, play_key) VALUES (?, ?, ?)", trackID, id, playKey)
		if err != nil {
			return err
		}
	}
	return nil
}

// recountArtist updates an artist's counts, and deletes one that nothing refers to.
func (b *libraryBatch) recountArtist(ctx context.Context, id int64) error {
	var used bool
	_, err := b.get(ctx, []any{&used}, `
		SELECT EXISTS (SELECT 1 FROM tracks WHERE artist_id = ?1) OR EXISTS (SELECT 1 FROM albums WHERE artist_id = ?1)`, id)
	if err != nil {
		return err
	}
	if !used {
		if err := b.exec(ctx, "DELETE FROM artists_fts WHERE rowid = ?", id); err != nil {
			return err
		}
		return b.exec(ctx, "DELETE FROM artists WHERE id = ?", id)
	}
	return b.exec(ctx, `
		UPDATE artists SET album_count = own.albums, track_count = own.tracks + guest.tracks,
			main = own.albums > 0 OR guest.loose > 0
		FROM (SELECT count(*) AS albums, coalesce(sum(track_count), 0) AS tracks
				FROM albums WHERE artist_id = ?1 AND track_count > 0) AS own,
			(SELECT count(*) AS tracks, coalesce(sum(appearance = 2), 0) AS loose
				FROM tracks WHERE artist_id = ?1 AND missing = 0 AND appearance > 0) AS guest
		WHERE id = ?1`, id)
}

// countDirectories adds the changes to each directory and all that contain it.
func (b *libraryBatch) countDirectories(ctx context.Context) error {
	total := map[int64]int{}
	for id, n := range b.directoryDelta {
		if n == 0 {
			continue
		}
		for id != 0 {
			total[id] += n
			parent, err := b.parent(ctx, id)
			if err != nil {
				return fmt.Errorf("count folders: %w", err)
			}
			id = parent
		}
	}
	for id, n := range total {
		if err := b.exec(ctx, "UPDATE directories SET track_count = track_count + ? WHERE id = ?", n, id); err != nil {
			return fmt.Errorf("count folders: %w", err)
		}
	}
	return nil
}

func (b *libraryBatch) parent(ctx context.Context, directoryID int64) (int64, error) {
	if parent, ok := b.parents[directoryID]; ok {
		return parent, nil
	}
	var parent sql.NullInt64
	if _, err := b.get(ctx, []any{&parent}, "SELECT parent_id FROM directories WHERE id = ?", directoryID); err != nil {
		return 0, err
	}
	b.parents[directoryID] = parent.Int64
	return parent.Int64, nil
}

// contentKey identifies a file by its size and tags, so that a moved file is recognized without
// reading all of it.
func contentKey(f AudioFile) []byte {
	name := ""
	if f.Title == "" && f.Artist == "" && f.Album == "" {
		// Untagged files of the same length are easily alike.
		name = norm.NFC.String(path.Base(f.Path)) // A copy on another system can have it apart.
	}
	sum := sha256.Sum256(fmt.Appendf(nil, "%d %d %d %d %q %q %q %q %q %q", f.Size, f.Disc, f.Number,
		int64(math.Round(f.Duration*1000)), f.Title, f.Artist, f.AlbumArtist, f.Album, f.Format, name))
	return sum[:16]
}

// tidyTags cleans up tags and fills the gaps that the file's name and directory can fill.
func tidyTags(f AudioFile) AudioFile {
	for _, text := range []*string{&f.Title, &f.Artist, &f.AlbumArtist, &f.Album} {
		*text = cleanText(*text)
	}
	if f.Title == "" {
		base := path.Base(f.Path)
		f.Title = ReadableName(strings.TrimSuffix(base, path.Ext(base)))
	}
	switch fold(f.AlbumArtist) {
	case "various", "various artists", "va", "v.a.":
		f.AlbumArtist = variousArtists
	}
	for _, n := range []*int{&f.Year, &f.Disc, &f.Number} {
		*n = max(*n, 0)
	}
	album, disc := splitDisc(f.Album)
	f.Album = album
	if f.Disc == 0 {
		f.Disc = disc
	}
	if f.Disc == 0 {
		f.Disc = folderDisc(parentPath(f.Path))
	}
	f.Genres = splitGenres(strings.Join(f.Genres, ";"))
	return f
}

// splitGenres takes apart genres that were written into one tag.
func splitGenres(joined string) []string {
	var genres []string
	for name := range strings.FieldsFuncSeq(joined, func(r rune) bool { return r == ';' || r == 0 }) {
		if name = cleanText(name); fold(name) != "" {
			genres = append(genres, name)
		}
	}
	return genres
}
