package store

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
)

// How tracks become albums:
//
//   - With an album artist, the album is the artist and the title, wherever the files are.
//   - Without one, the tracks with that title in one directory are looked at together. If they all
//     have the same artist, that is the album artist. If not, or if the files are marked as a
//     compilation, it is an album by "Various Artists". Those, and albums without any artist, stay
//     apart from albums with the same title in other directories.
//   - Directories such as "CD 2" count as the directory they are in.

// albumGroup are the tracks without an album artist that are looked at together.
type albumGroup struct {
	dir   int64  // directory ID, 0 for no group
	title string // folded
}

// albumMember is a track that belongs in an album.
type albumMember struct {
	trackID int64
	// albumID is the album it was in before.
	albumID sql.NullInt64
}

// plannedAlbum is an album that tracks of the batch belong in.
type plannedAlbum struct {
	key     string
	title   string
	artist  string
	members []albumMember
}

// albumPlan collects the albums of a batch, in the order they came up.
type albumPlan struct {
	albums []*plannedAlbum
	byKey  map[string]*plannedAlbum
	groups []albumGroup
	known  map[albumGroup]bool
}

func newAlbumPlan() *albumPlan {
	return &albumPlan{byKey: map[string]*plannedAlbum{}, known: map[albumGroup]bool{}}
}

func (p *albumPlan) addGroup(g albumGroup) {
	if !p.known[g] {
		p.known[g] = true
		p.groups = append(p.groups, g)
	}
}

func (p *albumPlan) add(key, title, artist string, members ...albumMember) {
	a := p.byKey[key]
	if a == nil {
		a = &plannedAlbum{key: key}
		p.byKey[key] = a
		p.albums = append(p.albums, a)
	}
	a.title, a.artist = title, artist
	a.members = append(a.members, members...)
}

// groupOf returns the group of a file, or none if its tags name an album artist or no album.
func (b *libraryBatch) groupOf(ctx context.Context, folderID int64, f AudioFile, dirPath string, dirID int64) (albumGroup, error) {
	if f.Album == "" || f.AlbumArtist != "" {
		return albumGroup{}, nil
	}
	if folderDisc(dirPath) != 0 {
		parent, err := b.directory(ctx, directoryPath{folderID, parentPath(dirPath)})
		if err != nil {
			return albumGroup{}, err
		}
		dirID = parent.id
	}
	return albumGroup{dirID, fold(f.Album)}, nil
}

// planAlbum notes where a saved file belongs. Groups are decided at the end, when all of the
// batch's tracks are stored.
func (b *libraryBatch) planAlbum(trackID int64, oldAlbum sql.NullInt64, f AudioFile, group albumGroup) {
	switch {
	case group.dir != 0:
		b.albums.addGroup(group)
	case f.Album != "":
		artist := mainArtist(f.AlbumArtist)
		b.albums.add(artistAlbumKey(artist, f.Album), f.Album, artist, albumMember{trackID, oldAlbum})
	}
}

// Keys of albums. The separator can't be part of a folded text.

func artistAlbumKey(artist, title string) string {
	return "artist" + sepPart + fold(artist) + sepPart + fold(title)
}

func directoryAlbumKey(kind string, g albumGroup) string {
	return fmt.Sprint(kind, sepPart, g.dir, sepPart, g.title)
}

// placeInAlbums puts every track of the batch into its album.
func (b *libraryBatch) placeInAlbums(ctx context.Context) error {
	for _, g := range b.albums.groups {
		if err := b.planGroup(ctx, g); err != nil {
			return err
		}
	}
	for _, a := range b.albums.albums {
		if err := b.placeAlbum(ctx, a); err != nil {
			return err
		}
	}
	return nil
}

// planGroup decides which album a group is.
func (b *libraryBatch) planGroup(ctx context.Context, g albumGroup) error {
	stmt, err := b.prepare(ctx, `
		SELECT id, album_id, album, artist, compilation, missing FROM tracks
		WHERE group_dir = ? AND group_key = ? ORDER BY id`)
	if err != nil {
		return err
	}
	rows, err := stmt.prepared.QueryContext(ctx, g.dir, g.title)
	if err != nil {
		return err
	}
	defer rows.Close()
	var (
		members       []albumMember
		title, artist string
		present       bool
		various       bool
	)
	for rows.Next() {
		var (
			m                    albumMember
			album, by            string
			compilation, missing bool
		)
		if err := rows.Scan(&m.trackID, &m.albumID, &album, &by, &compilation, &missing); err != nil {
			return err
		}
		members = append(members, m)
		if missing {
			continue
		}
		by = mainArtist(by)
		if !present {
			present, title, artist = true, album, by
		}
		various = various || compilation || fold(by) != fold(artist)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	switch {
	case !present: // All of it is missing, and stays what it was.
	case various:
		b.albums.add(directoryAlbumKey("various", g), title, variousArtists, members...)
	case fold(artist) == "":
		b.albums.add(directoryAlbumKey("unknown", g), title, "", members...)
	default:
		b.albums.add(artistAlbumKey(artist, title), title, artist, members...)
	}
	return nil
}

func (b *libraryBatch) placeAlbum(ctx context.Context, a *plannedAlbum) error {
	artistID, err := b.artist(ctx, a.artist)
	if err != nil {
		return err
	}
	albumID, renamed, err := b.albumFor(ctx, a, artistID)
	if err != nil {
		return err
	}
	b.touchedAlbums[albumID] = true
	prefix := fmt.Sprintf("%s%s%010d%s", sortKey(a.title), sepPart, albumID, sepPart)
	for _, m := range a.members {
		_, changed := b.changed[m.trackID]
		if !changed && !renamed && m.albumID.Int64 == albumID {
			continue
		}
		if !changed {
			b.changed[m.trackID] = true
		}
		if m.albumID.Valid {
			b.touchedAlbums[m.albumID.Int64] = true
		}
		// Tracks without a number come after those with one.
		err := b.exec(ctx, `
			UPDATE tracks SET album_id = ?, appearance = artist_id IS NOT ?,
				album_sort_key = ? || printf('%04d%05d', max(disc, 1), iif(number = 0, 99999, number)) || char(1) || file_key
			WHERE id = ?`, albumID, artistID, prefix, m.trackID)
		if err != nil {
			return err
		}
	}
	return nil
}

// albumFor finds the album's row or creates it. If all tracks of another album now belong here,
// that album was renamed, and keeps its ID.
func (b *libraryBatch) albumFor(ctx context.Context, a *plannedAlbum, artistID sql.NullInt64) (id int64, renamed bool, err error) {
	var title, artist string
	found, err := b.get(ctx, []any{&id, &title, &artist}, "SELECT id, title, artist FROM albums WHERE key = ?", a.key)
	if err != nil || found && title == a.title && artist == a.artist {
		return id, false, err
	}
	if !found {
		if id, err = b.renamedAlbum(ctx, a.members); err != nil {
			return 0, false, err
		}
		renamed = id != 0
	}
	if id == 0 {
		id, err = b.insert(ctx, "INSERT INTO albums (key, title, sort_key, artist_id, artist, artist_sort_key) VALUES (?, ?, ?, ?, ?, ?)",
			a.key, a.title, sortKey(a.title), artistID, a.artist, sortKey(a.artist))
	} else {
		err = b.updateAlbum(ctx, id, a, artistID)
	}
	if err != nil {
		return 0, false, err
	}
	return id, renamed, b.exec(ctx, "INSERT INTO albums_fts (rowid, title, artist) VALUES (?, ?, ?)",
		id, searchText(a.title), searchText(a.artist))
}

func (b *libraryBatch) updateAlbum(ctx context.Context, id int64, a *plannedAlbum, artistID sql.NullInt64) error {
	var oldArtist sql.NullInt64
	if _, err := b.get(ctx, []any{&oldArtist}, "SELECT artist_id FROM albums WHERE id = ?", id); err != nil {
		return err
	}
	if oldArtist.Valid {
		b.touchedArtists[oldArtist.Int64] = true
	}
	if err := b.exec(ctx, "DELETE FROM albums_fts WHERE rowid = ?", id); err != nil {
		return err
	}
	return b.exec(ctx, "UPDATE albums SET key = ?, title = ?, sort_key = ?, artist_id = ?, artist = ?, artist_sort_key = ? WHERE id = ?",
		a.key, a.title, sortKey(a.title), artistID, a.artist, sortKey(a.artist), id)
}

// renamedAlbum returns the first album that the members were in and that has no other tracks, or 0.
func (b *libraryBatch) renamedAlbum(ctx context.Context, members []albumMember) (int64, error) {
	moving := map[int64]int{}
	var order []int64
	for _, m := range members {
		if m.albumID.Valid {
			if moving[m.albumID.Int64] == 0 {
				order = append(order, m.albumID.Int64)
			}
			moving[m.albumID.Int64]++
		}
	}
	slices.Sort(order)
	for _, id := range order {
		var tracks int
		if _, err := b.get(ctx, []any{&tracks}, "SELECT count(*) FROM tracks WHERE album_id = ?", id); err != nil {
			return 0, err
		}
		if tracks == moving[id] {
			return id, nil
		}
	}
	return 0, nil
}

// recountAlbum updates what an album sums up from its tracks, and deletes one without any.
func (b *libraryBatch) recountAlbum(ctx context.Context, id int64) error {
	var (
		artistID sql.NullInt64
		used     bool
	)
	found, err := b.get(ctx, []any{&artistID, &used},
		"SELECT artist_id, EXISTS (SELECT 1 FROM tracks WHERE album_id = albums.id) FROM albums WHERE id = ?", id)
	if err != nil || !found {
		return err
	}
	if artistID.Valid {
		b.touchedArtists[artistID.Int64] = true
	}
	if !used {
		if err := b.exec(ctx, "DELETE FROM albums_fts WHERE rowid = ?", id); err != nil {
			return err
		}
		return b.exec(ctx, "DELETE FROM albums WHERE id = ?", id)
	}
	// The year is the one that most tracks have.
	err = b.exec(ctx, `
		UPDATE albums SET track_count = t.n, duration = t.duration, added_at = t.added_at, year = coalesce((
			SELECT year FROM tracks WHERE album_id = ?1 AND missing = 0 AND year > 0
			GROUP BY year ORDER BY count(*) DESC, year LIMIT 1), 0)
		FROM (SELECT count(*) AS n, coalesce(sum(duration), 0) AS duration, coalesce(max(added_at), 0) AS added_at
			FROM tracks WHERE album_id = ?1 AND missing = 0) AS t
		WHERE id = ?1`, id)
	if err != nil {
		return err
	}
	if err := b.exec(ctx, "DELETE FROM album_genres WHERE album_id = ?", id); err != nil {
		return err
	}
	return b.exec(ctx, `
		INSERT INTO album_genres (album_id, genre_id)
		SELECT DISTINCT ?1, g.genre_id FROM tracks t CROSS JOIN track_genres g ON g.track_id = t.id
		WHERE t.album_id = ?1 AND t.missing = 0`, id)
}
