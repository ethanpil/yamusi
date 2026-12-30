package store

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/ethanpil/yamusi/internal/charset"
	"github.com/ethanpil/yamusi/internal/model"
)

// Here is what only backups need: songs as other installations can recognize them, and methods that replace everything
// of one kind in a transaction. See internal/backup.

// BackupSong describes a song so that another installation can find it.
type BackupSong struct {
	MusicFolder DiskPath `json:"musicFolder"`
	Path        DiskPath `json:"path"` // In the music folder, with slashes.
	Title       string   `json:"title"`
	Artist      string   `json:"artist"`
	Album       string   `json:"album"`
	Duration    float64  `json:"duration"` // Seconds.
	// Content recognizes the file by its size and tags. It is the content_key of a track.
	Content []byte `json:"content"`
}

// DiskPath is a path as the disk has it. Names on old disks may not be UTF-8, and JSON can't hold those in a text. So
// JSON has an object with their bytes instead.
type DiskPath string

type pathBytes struct {
	Bytes []byte `json:"bytes"`
}

// MarshalJSON implements json.Marshaler.
func (p DiskPath) MarshalJSON() ([]byte, error) {
	if utf8.ValidString(string(p)) {
		return json.Marshal(string(p))
	}
	return json.Marshal(pathBytes{[]byte(p)})
}

// UnmarshalJSON implements json.Unmarshaler.
func (p *DiskPath) UnmarshalJSON(data []byte) error {
	if !bytes.HasPrefix(data, []byte("{")) {
		return json.Unmarshal(data, (*string)(p))
	}
	var raw pathBytes
	err := json.Unmarshal(data, &raw)
	*p = DiskPath(raw.Bytes)
	return err
}

// spelledAlike returns a path to compare, with accents in one piece. Each name in it can have its own encoding.
func spelledAlike(p string) string {
	names := strings.Split(p, "/")
	for i, name := range names {
		names[i] = norm.NFC.String(charset.Decode(name))
	}
	return strings.Join(names, "/")
}

// SamePath reports whether two paths have the same names, however a disk writes them.
func SamePath(a, b string) bool { return a == b || spelledAlike(a) == spelledAlike(b) }

// ContentSize is the length of BackupSong.Content.
const ContentSize = 16

// LibraryData is what people made with the songs of the library. Songs are named by their track IDs, also those in
// lost_tracks.
type LibraryData struct {
	Playlists []PlaylistData
	Favorites []FavoriteData
	Plays     []PlayData
}

// PlaylistData is a whole playlist.
type PlaylistData struct {
	ID, Name             string
	CreatedAt, UpdatedAt time.Time
	TrackIDs             []string
}

// FavoriteData is a favorite song.
type FavoriteData struct {
	TrackID string
	AddedAt time.Time
}

// PlayData says how often a song was played.
type PlayData struct {
	TrackID      string
	Count        int64
	LastPlayedAt time.Time
}

// LibraryData reads all playlists, favorites, and plays, those of songs that are gone included.
func (s *Store) LibraryData(ctx context.Context) (LibraryData, error) {
	var data LibraryData
	err := s.readTx(ctx, func(tx *sql.Tx) (err error) {
		data.Playlists, err = queryAll(ctx, tx, func(row scanner) (PlaylistData, error) {
			var (
				p                    PlaylistData
				id, created, updated int64
			)
			err := row.Scan(&id, &p.Name, &created, &updated)
			p.ID, p.CreatedAt, p.UpdatedAt = formatID(id), fromMillis(created), fromMillis(updated)
			return p, err
		}, "SELECT id, name, created_at, updated_at FROM playlists ORDER BY id")
		if err != nil {
			return err
		}
		for i, p := range data.Playlists {
			data.Playlists[i].TrackIDs, err = queryAll(ctx, tx, scanTrackID,
				"SELECT track_id FROM playlist_entries WHERE playlist_id = ? ORDER BY position, id", p.ID)
			if err != nil {
				return err
			}
		}
		data.Favorites, err = queryAll(ctx, tx, func(row scanner) (FavoriteData, error) {
			var id, added int64
			err := row.Scan(&id, &added)
			return FavoriteData{formatID(id), fromMillis(added)}, err
		}, "SELECT track_id, added_at FROM favorites UNION ALL SELECT track_id, added_at FROM lost_favorites ORDER BY 2, 1")
		if err != nil {
			return err
		}
		data.Plays, err = queryAll(ctx, tx, func(row scanner) (PlayData, error) {
			var id, count, last int64
			err := row.Scan(&id, &count, &last)
			return PlayData{formatID(id), count, fromMillis(last)}, err
		}, `SELECT track_id, count, last_played_at FROM plays
			UNION ALL SELECT track_id, count, last_played_at FROM lost_plays ORDER BY 3, 1`)
		return err
	})
	if err != nil {
		return LibraryData{}, fmt.Errorf("read what people made with the library: %w", err)
	}
	return data, nil
}

func scanTrackID(row scanner) (string, error) {
	id, err := scanInt(row)
	return formatID(id), err
}

type foundSong struct {
	BackupSong
	id      string
	missing bool
}

func scanFoundSong(row scanner) (foundSong, error) {
	var (
		f  foundSong
		id int64
	)
	err := row.Scan(&id, &f.MusicFolder, &f.Path, &f.Title, &f.Artist, &f.Album, &f.Duration, &f.Content, &f.missing)
	f.id = formatID(id)
	return f, err
}

// allSongs has the songs of the library, and the lost ones.
const allSongs = `(
	SELECT t.id, m.path AS music_folder, t.path, t.title, t.artist, t.album, t.duration, t.content_key, t.missing
	FROM tracks t JOIN music_folders m ON m.id = t.music_folder_id
	UNION ALL SELECT id, music_folder, path, title, artist, album, duration, content_key, 1 FROM lost_tracks)`

// BackupSongs describes songs by their track IDs. IDs without a song are left out.
func (s *Store) BackupSongs(ctx context.Context, trackIDs []string) (map[string]BackupSong, error) {
	songs := make(map[string]BackupSong, len(trackIDs))
	for ids := range slices.Chunk(trackIDs, batchSize) {
		list, err := parseIDs(ids)
		var found []foundSong
		if err == nil {
			found, err = queryAll(ctx, s.read, scanFoundSong, "SELECT * FROM "+allSongs+" WHERE id IN (SELECT value FROM json_each(?))", list)
		}
		if err != nil {
			return nil, fmt.Errorf("describe songs for a backup: %w", err)
		}
		for _, f := range found {
			songs[f.id] = f.BackupSong
		}
	}
	return songs, nil
}

// SameSongs finds songs by their files. The result has a track ID for each, or "" without a match. With lost, it looks
// only at those that aren't in the library anymore, and otherwise only at the library.
func (s *Store) SameSongs(ctx context.Context, songs []BackupSong, lost bool) ([]string, error) {
	table := "tracks t JOIN music_folders m ON m.id = t.music_folder_id"
	columns := "t.id, m.path, t.path, t.title, t.artist, t.album, t.duration, t.content_key, t.missing OR NOT m.available"
	if lost {
		table, columns = "lost_tracks t", "t.id, t.music_folder, t.path, t.title, t.artist, t.album, t.duration, t.content_key, 1"
	}
	ids := make([]string, len(songs))
	for start := 0; start < len(songs); start += batchSize {
		part := songs[start:min(start+batchSize, len(songs))]
		keys := make([]string, len(part))
		for i, song := range part {
			keys[i] = fmt.Sprintf("%x", song.Content)
		}
		list, err := json.Marshal(unique(keys))
		if err != nil {
			return nil, err
		}
		found, err := queryAll(ctx, s.read, scanFoundSong, "SELECT "+columns+" FROM json_each(?) k CROSS JOIN "+table+
			" WHERE t.content_key = unhex(k.value) ORDER BY t.id", string(list))
		if err != nil {
			return nil, fmt.Errorf("find the songs of a backup: %w", err)
		}
		byContent := map[string][]foundSong{}
		for _, f := range found {
			byContent[string(f.Content)] = append(byContent[string(f.Content)], f)
		}
		for i, song := range part {
			if same := byContent[string(song.Content)]; len(same) > 0 {
				ids[start+i] = slices.MaxFunc(same, func(a, b foundSong) int { return cmp.Compare(song.closeness(a), song.closeness(b)) }).id
			}
		}
	}
	return ids, nil
}

// closeness orders copies of one file: the one at the same place is the likeliest. Among those that look the same, it is
// the one that is written the same.
func (b BackupSong) closeness(f foundSong) int {
	n := 0
	if !f.missing {
		n += 2
	}
	here, there := string(b.Path), string(f.Path)
	if SamePath(path.Base(here), path.Base(there)) {
		n += 4
	}
	if SamePath(here, there) {
		n += 8
	}
	if SamePath(string(b.MusicFolder), string(f.MusicFolder)) {
		n += 16
	}
	if here == there && b.MusicFolder == f.MusicFolder {
		n++
	}
	return n
}

// ReserveTrackIDs returns the first of n IDs that no track has or gets. They are for songs that a backup knows, but the
// library doesn't.
func (s *Store) ReserveTrackIDs(ctx context.Context, n int) (first int64, err error) {
	err = s.write(ctx, func(tx *sql.Tx) error {
		var last int64
		err := tx.QueryRowContext(ctx, `SELECT max(coalesce((SELECT max(seq) FROM sqlite_sequence WHERE name = 'tracks'), 0),
			coalesce((SELECT max(id) FROM tracks), 0), coalesce((SELECT max(id) FROM lost_tracks), 0))`).Scan(&last)
		if err != nil {
			return err
		}
		first = last + 1
		if _, err := tx.ExecContext(ctx, "DELETE FROM sqlite_sequence WHERE name = 'tracks'"); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO sqlite_sequence (name, seq) VALUES ('tracks', ?)", last+int64(n))
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("reserve IDs for songs: %w", err)
	}
	return first, nil
}

// ReplaceLibraryData puts playlists, favorites, and plays in place of all others. songs describes those that may not be
// in the library, by the track ID they get.
func (s *Store) ReplaceLibraryData(ctx context.Context, tx *Tx, data LibraryData, songs map[string]BackupSong) error {
	if err := replaceLibraryData(ctx, tx.tx, data, songs); err != nil {
		return fmt.Errorf("replace what people made with the library: %w", err)
	}
	return nil
}

func replaceLibraryData(ctx context.Context, tx *sql.Tx, data LibraryData, songs map[string]BackupSong) error {
	for _, table := range []string{"playlists", "favorites", "plays", "lost_favorites", "lost_plays"} {
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+table); err != nil {
			return err
		}
	}
	for id, song := range songs {
		// A scan can have found or removed it since.
		_, err := tx.ExecContext(ctx, `
			INSERT INTO lost_tracks (id, content_key, music_folder, path, title, artist, album, duration)
			SELECT ?1, ?, ?, ?, ?, ?, ?, ? WHERE NOT EXISTS (SELECT 1 FROM tracks WHERE id = ?1) AND NOT EXISTS (SELECT 1 FROM lost_tracks WHERE id = ?1)`,
			id, song.Content, string(song.MusicFolder), string(song.Path), cleanText(song.Title), cleanText(song.Artist), cleanText(song.Album), song.Duration)
		if err != nil {
			return err
		}
	}
	for _, p := range data.Playlists {
		if err := insertPlaylist(ctx, tx, p); err != nil {
			return err
		}
	}
	for _, f := range data.Favorites {
		err := insertForTrack(ctx, tx, "favorites", f.TrackID, "(track_id, added_at) SELECT ?1, ?2",
			"DO UPDATE SET added_at = min(added_at, excluded.added_at)", f.AddedAt.UnixMilli())
		if err != nil {
			return err
		}
	}
	for _, p := range data.Plays {
		err := insertForTrack(ctx, tx, "plays", p.TrackID, "(track_id, count, last_played_at) SELECT ?1, ?2, ?3",
			"DO UPDATE SET count = count + excluded.count, last_played_at = max(last_played_at, excluded.last_played_at)",
			p.Count, p.LastPlayedAt.UnixMilli())
		if err != nil {
			return err
		}
	}
	return forgetLostTracks(ctx, tx)
}

// insertForTrack inserts into a table for the tracks of the library, or into its twin for the lost ones. Two songs of a
// backup can be the same one here, so there can be a conflict.
func insertForTrack(ctx context.Context, tx *sql.Tx, table, trackID, what, conflict string, args ...any) error {
	for name, tracks := range map[string]string{table: "tracks", "lost_" + table: "lost_tracks"} {
		_, err := tx.ExecContext(ctx, "INSERT INTO "+name+" "+what+" WHERE EXISTS (SELECT 1 FROM "+tracks+" WHERE id = ?1) ON CONFLICT (track_id) "+conflict,
			append([]any{trackID}, args...)...)
		if err != nil {
			return err
		}
	}
	return nil
}

func insertPlaylist(ctx context.Context, tx *sql.Tx, p PlaylistData) error {
	id, err := parseID(p.ID)
	if err != nil {
		return err
	}
	name, err := checkPlaylistName(p.Name)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO playlists (id, name, sort_key, created_at, updated_at) VALUES (?, ?, ?, ?, ?)",
		id, name, sortKey(name), p.CreatedAt.UnixMilli(), p.UpdatedAt.UnixMilli())
	if err != nil {
		return err
	}
	tracks, err := parseIDs(p.TrackIDs)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO playlist_entries (playlist_id, position, track_id) SELECT ?, (j.key + 1) * ?, j.value FROM json_each(?) j
		WHERE EXISTS (SELECT 1 FROM tracks WHERE id = j.value) OR EXISTS (SELECT 1 FROM lost_tracks WHERE id = j.value) ORDER BY j.key`,
		id, int64(positionGap), tracks)
	return err
}

// ReplaceGroups puts these groups in place of all others. They keep their IDs and order. Zones that don't exist are left
// out, and groups without any zone, too. dropped are the names of those that lost something.
func (s *Store) ReplaceGroups(ctx context.Context, tx *Tx, groups []model.Group) (dropped []string, err error) {
	defer func() {
		if err != nil {
			err = fmt.Errorf("replace groups: %w", err)
		}
	}()
	if _, err := tx.tx.ExecContext(ctx, "DELETE FROM zone_groups"); err != nil {
		return nil, err
	}
	now := s.now().UnixMilli()
	for i, g := range groups {
		zones, err := knownZones(ctx, tx.tx, unique(g.ZoneIDs))
		if err != nil {
			return nil, err
		}
		if len(zones) < len(unique(g.ZoneIDs)) {
			dropped = append(dropped, g.Name)
		}
		if g.ZoneIDs = zones; len(zones) == 0 {
			continue
		}
		_, err = tx.tx.ExecContext(ctx, "INSERT INTO zone_groups (id, name, icon, created_at) VALUES (?, ?, ?, ?)", g.ID, g.Name, g.Icon, now+int64(i))
		if err == nil {
			err = replaceMembers(ctx, tx.tx, g)
		}
		if err != nil {
			return nil, err
		}
	}
	return dropped, nil
}

func knownZones(ctx context.Context, tx *sql.Tx, ids []string) ([]string, error) {
	var known []string
	for _, id := range ids {
		var one int
		switch err := tx.QueryRowContext(ctx, "SELECT 1 FROM zones WHERE id = ?", id).Scan(&one); {
		case errors.Is(err, sql.ErrNoRows):
		case err != nil:
			return nil, err
		default:
			known = append(known, id)
		}
	}
	return known, nil
}

// ReplaceStations puts these stations in place of all others. They keep their IDs and order.
func (s *Store) ReplaceStations(ctx context.Context, tx *Tx, stations []Station) error {
	if _, err := tx.tx.ExecContext(ctx, "DELETE FROM stations"); err != nil {
		return fmt.Errorf("replace stations: %w", err)
	}
	for i, st := range stations {
		_, err := tx.tx.ExecContext(ctx, `INSERT INTO stations (id, name, url, favicon, radio_browser_id, position, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)`, st.ID, st.Name, st.URL, st.Favicon, st.RadioBrowserID, i+1, s.now().UnixMilli())
		if err != nil {
			return fmt.Errorf("replace stations: %w", err)
		}
	}
	return nil
}

// RestoreReceivers brings back what people chose for receivers and zones, and adds those that aren't known. Others stay,
// and so does what known receivers told about themselves.
func (s *Store) RestoreReceivers(ctx context.Context, tx *Tx, receivers []Receiver) error {
	for _, r := range receivers {
		if err := s.restoreReceiver(ctx, tx.tx, r); err != nil {
			return fmt.Errorf("restore receiver %s: %w", r.ID, err)
		}
	}
	return nil
}

func (s *Store) restoreReceiver(ctx context.Context, tx *sql.Tx, r Receiver) error {
	added := r.AddedAt
	if added.IsZero() {
		added = s.now()
	}
	_, err := tx.ExecContext(ctx, `
		INSERT INTO receivers (id, name, icon, model, host, firmware, features, added_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET name = excluded.name, icon = excluded.icon`,
		r.ID, r.Name, r.Icon, r.Model, r.Host, r.Firmware, r.Features, added.UnixMilli())
	if err != nil {
		return err
	}
	for _, z := range r.Zones {
		if err := z.validate(); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `
			INSERT INTO zones (id, receiver_id, key, reported_name, name, max_volume, announce_volume, do_not_disturb) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (id) DO UPDATE SET name = excluded.name, max_volume = excluded.max_volume,
				announce_volume = excluded.announce_volume, do_not_disturb = excluded.do_not_disturb`,
			ZoneID(r.ID, z.Key), r.ID, z.Key, z.ReportedName, z.Name, z.MaxVolume, z.AnnounceVolume, z.DoNotDisturb)
		if err != nil {
			return err
		}
	}
	return nil
}

// SetTx saves a value in a transaction.
func (k Setting[T]) SetTx(ctx context.Context, tx *Tx, value T) error {
	return k.save(ctx, tx.tx, value)
}

// FolderPlace returns where a folder of the library is: the full path of its music folder, and the path inside.
func (s *Store) FolderPlace(ctx context.Context, folderID string) (musicFolder, inside string, err error) {
	id, err := parseID(folderID)
	if err == nil {
		err = s.read.QueryRowContext(ctx, "SELECT m.path, d.path FROM directories d JOIN music_folders m ON m.id = d.music_folder_id WHERE d.id = ?", id).
			Scan(&musicFolder, &inside)
	}
	if err != nil {
		return "", "", fmt.Errorf("find a folder: %w", notFound(err))
	}
	return musicFolder, inside, nil
}

// FolderAt returns the ID of the folder at a place, or of the only one with the same path in another music folder. For a
// music folder itself, one with the same name will do.
func (s *Store) FolderAt(ctx context.Context, musicFolder, inside string) (string, error) {
	type place struct{ id, root, path string }
	found, err := queryAll(ctx, s.read, func(row scanner) (place, error) {
		var (
			p  place
			id int64
		)
		err := row.Scan(&id, &p.root, &p.path)
		p.id = formatID(id)
		return p, err
	}, `SELECT d.id, m.path, d.path FROM directories d JOIN music_folders m ON m.id = d.music_folder_id
		WHERE d.path = ?1 OR d.path <> '' AND d.name = ?2`, inside, ReadableName(path.Base(inside)))
	if err != nil {
		return "", fmt.Errorf("find a folder: %w", err)
	}
	best, id := -1, ""
	for _, p := range found {
		n := 0
		switch same := SamePath(p.root, musicFolder); {
		case !SamePath(p.path, inside), !same && inside == "" && !SamePath(baseName(p.root), baseName(musicFolder)):
			continue
		case same:
			n = 4
		}
		if p.root == musicFolder {
			n += 2
		}
		if p.path == inside { // Two folders can look the same.
			n++
		}
		switch {
		case n > best:
			best, id = n, p.id
		case n == best:
			id = "" // That would be a guess.
		}
	}
	if id == "" {
		return "", fmt.Errorf("find a folder: %w", ErrNotFound)
	}
	return id, nil
}

// baseName is the last name of a path from any system.
func baseName(p string) string { return path.Base(strings.ReplaceAll(p, `\`, "/")) }

// NamedID returns the ID of the artist or genre with a name.
func (s *Store) NamedID(ctx context.Context, kind, name string) (string, error) {
	var id int64
	query, key := "SELECT id FROM genres WHERE key = ? AND track_count > 0", fold(name)
	if kind == "artist" {
		query, key = "SELECT id FROM artists WHERE key = ? AND track_count > 0", fold(mainArtist(name))
	}
	if err := s.read.QueryRowContext(ctx, query, key).Scan(&id); err != nil {
		return "", fmt.Errorf("find a %s: %w", kind, notFound(err))
	}
	return formatID(id), nil
}

// CleanName makes a name from a backup fit to be shown, and cuts it to a length in characters.
func CleanName(name string, longest int) string {
	name = cleanText(name)
	if utf8.RuneCountInString(name) > longest {
		name = cleanText(charset.Cut(name, longest))
	}
	return name
}
