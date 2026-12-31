package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/ethanpil/yamusi/internal/model"
)

// The library's files: library.go has music folders and the files in them, library_write.go saves
// what a scan finds, library_albums.go decides which tracks form an album, library_query.go has
// the lists, library_search.go the search, library_user.go favorites and plays, and
// library_text.go the text behind sorting and matching. library_unreadable.go has the files that can't be read.
//
// Queries are written for the indexes of the migration, without statistics. Don't run ANALYZE
// without checking the plans again.

// parseID reads an ID from the API. One that can't exist gives ErrNotFound.
func parseID(id string) (int64, error) {
	n, err := strconv.ParseInt(id, 10, 64)
	if err != nil || n <= 0 {
		return 0, ErrNotFound
	}
	return n, nil
}

func formatID(id int64) string { return strconv.FormatInt(id, 10) }

// optionalID formats an ID that may be NULL, which gives an empty string.
func optionalID(id sql.NullInt64) string {
	if !id.Valid {
		return ""
	}
	return formatID(id.Int64)
}

// idList is a JSON array of IDs, for json_each. SQLite limits the number of parameters.
func idList(ids []int64) (string, error) {
	text, err := json.Marshal(ids)
	return string(text), err
}

func scanInt(row scanner) (int64, error) {
	var v int64
	err := row.Scan(&v)
	return v, err
}

const musicFolderQuery = `
	SELECT m.id, m.path, m.name, m.available, d.track_count,
		(SELECT count(*) FROM unreadable_songs u WHERE u.music_folder_id = m.id)
	FROM music_folders m JOIN directories d ON d.music_folder_id = m.id AND d.path = ''`

func scanMusicFolder(row scanner) (model.MusicFolder, error) {
	var (
		m  model.MusicFolder
		id int64
	)
	err := row.Scan(&id, &m.Path, &m.Name, &m.Available, &m.TrackCount, &m.UnreadableCount)
	m.ID = formatID(id)
	return m, err
}

// MusicFolders lists the music folders in the order they were added.
func (s *Store) MusicFolders(ctx context.Context) ([]model.MusicFolder, error) {
	folders, err := queryAll(ctx, s.read, scanMusicFolder, musicFolderQuery+" ORDER BY m.id")
	if err != nil {
		return nil, fmt.Errorf("list music folders: %w", err)
	}
	return folders, nil
}

// AddMusicFolder adds a folder to the library. The name may be empty, for the directory's own. The
// caller checks that the directory exists, and scans it.
func (s *Store) AddMusicFolder(ctx context.Context, path, name string) (model.MusicFolder, error) {
	var folder model.MusicFolder
	err := s.write(ctx, func(tx *sql.Tx) error {
		path, name, err := checkMusicFolder(ctx, tx, 0, path, name)
		if err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, "INSERT INTO music_folders (path, name) VALUES (?, ?)", path, name)
		if err != nil {
			return err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx,
			"INSERT INTO directories (music_folder_id, path, name, tree_key) VALUES (?, '', ?, '')", id, name)
		if err != nil {
			return err
		}
		if err := nameTop(ctx, tx, id, name); err != nil {
			return err
		}
		folder, err = scanMusicFolder(tx.QueryRowContext(ctx, musicFolderQuery+" WHERE m.id = ?", id))
		return err
	})
	if err != nil {
		return model.MusicFolder{}, fmt.Errorf("add a music folder: %w", err)
	}
	return folder, nil
}

// UpdateMusicFolder changes a music folder's path and name. The tracks keep their IDs, so this is
// how to follow a folder that was moved as a whole.
func (s *Store) UpdateMusicFolder(ctx context.Context, id, path, name string) (model.MusicFolder, error) {
	var folder model.MusicFolder
	err := s.write(ctx, func(tx *sql.Tx) error {
		folderID, err := parseID(id)
		if err != nil {
			return err
		}
		path, name, err := checkMusicFolder(ctx, tx, folderID, path, name)
		if err != nil {
			return err
		}
		if err := execOne(ctx, tx, "UPDATE music_folders SET path = ?, name = ? WHERE id = ?", path, name, folderID); err != nil {
			return err
		}
		if err := nameTop(ctx, tx, folderID, name); err != nil {
			return err
		}
		folder, err = scanMusicFolder(tx.QueryRowContext(ctx, musicFolderQuery+" WHERE m.id = ?", folderID))
		return err
	})
	if err != nil {
		return model.MusicFolder{}, fmt.Errorf("change a music folder: %w", err)
	}
	return folder, nil
}

// nameTop gives the directory of a music folder the same name, also in the search index.
func nameTop(ctx context.Context, tx *sql.Tx, musicFolderID int64, name string) error {
	var id int64
	err := tx.QueryRowContext(ctx, "UPDATE directories SET name = ?, sort_key = ? WHERE music_folder_id = ? AND path = '' RETURNING id",
		name, sortKey(name), musicFolderID).Scan(&id)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM directories_fts WHERE rowid = ?", id); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO directories_fts (rowid, name) VALUES (?, ?)", id, searchText(name))
	return err
}

// checkMusicFolder tidies the path and name, and refuses a folder that overlaps another one,
// because its files would appear twice. id is the folder being changed, or 0.
func checkMusicFolder(ctx context.Context, tx *sql.Tx, id int64, path, name string) (cleanPath, cleanName string, err error) {
	path = filepath.Clean(path)
	if !filepath.IsAbs(path) {
		return "", "", fmt.Errorf("%w: enter the full path of the folder", ErrInvalid)
	}
	if name = strings.TrimSpace(name); name == "" {
		name = ReadableName(filepath.Base(path))
	}
	others, err := queryAll(ctx, tx, scanString, "SELECT path FROM music_folders WHERE id <> ?", id)
	if err != nil {
		return "", "", err
	}
	for _, other := range others {
		if inside(other, path) || inside(path, other) {
			return "", "", fmt.Errorf("%w: this folder overlaps %s. Choose another folder", ErrInvalid, model.Isolated(ReadablePath(other)))
		}
	}
	return path, name, nil
}

// inside reports whether path is dir or below it.
func inside(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && filepath.IsLocal(rel)
}

// SetMusicFolderAvailable records whether a music folder can be read now. The tracks of an
// unavailable one stay in every list, with Missing set, because a share is usually back soon.
func (s *Store) SetMusicFolderAvailable(ctx context.Context, id string, available bool) error {
	folderID, err := parseID(id)
	if err == nil {
		err = s.write(ctx, func(tx *sql.Tx) error {
			return execOne(ctx, tx, "UPDATE music_folders SET available = ? WHERE id = ?", available, folderID)
		})
	}
	if err != nil {
		return fmt.Errorf("update a music folder: %w", err)
	}
	return nil
}

// RemoveMusicFolder deletes a music folder with its tracks, their favorites, and their plays. Their
// places in playlists stay: see lost_tracks in playlists.go. If it stops halfway, the folder is still there, and calling it again goes on.
func (s *Store) RemoveMusicFolder(ctx context.Context, id string) error {
	if err := s.removeMusicFolder(ctx, id); err != nil {
		return fmt.Errorf("remove a music folder: %w", err)
	}
	return nil
}

func (s *Store) removeMusicFolder(ctx context.Context, id string) error {
	folderID, err := parseID(id)
	if err != nil {
		return err
	}
	for {
		var ids []int64
		err := s.writeLibrary(ctx, func(b *libraryBatch) (err error) {
			ids, err = queryAll(ctx, b.tx, scanInt,
				"SELECT id FROM tracks WHERE music_folder_id = ? LIMIT ?", folderID, batchSize)
			if err != nil {
				return err
			}
			for _, id := range ids {
				if err := b.deleteTrack(ctx, id); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			break
		}
	}
	return s.write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "DELETE FROM directories_fts WHERE rowid IN (SELECT id FROM directories WHERE music_folder_id = ?)", folderID)
		if err != nil {
			return err
		}
		return execOne(ctx, tx, "DELETE FROM music_folders WHERE id = ?", folderID)
	})
}

// KnownFile is what the library remembers about a file, to tell whether it changed.
type KnownFile struct {
	TrackID string
	Size    int64
	ModTime time.Time
	// Missing is true if the file was gone at the last check.
	Missing bool
}

// KnownFiles returns the files of a music folder by their path inside it, missing ones included. A
// directory other than "" limits the result to what is in and below it.
func (s *Store) KnownFiles(ctx context.Context, musicFolderID, directory string) (map[string]KnownFile, error) {
	files, err := s.knownFiles(ctx, musicFolderID, directory)
	if err != nil {
		return nil, fmt.Errorf("list the library's files: %w", err)
	}
	return files, nil
}

func (s *Store) knownFiles(ctx context.Context, musicFolderID, directory string) (map[string]KnownFile, error) {
	folderID, err := parseID(musicFolderID)
	if err != nil {
		return nil, err
	}
	query := "SELECT path, id, size, mtime_ns, missing FROM tracks WHERE music_folder_id = ?"
	args := []any{folderID}
	if directory != "" {
		query += " AND path > ? AND path < ?"
		args = append(args, directory+"/", directory+"0") // "0" follows "/".
	}
	rows, err := s.read.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	files := make(map[string]KnownFile)
	for rows.Next() {
		var (
			path      string
			id, mtime int64
			f         KnownFile
		)
		if err := rows.Scan(&path, &id, &f.Size, &mtime, &f.Missing); err != nil {
			return nil, err
		}
		f.TrackID, f.ModTime = formatID(id), time.Unix(0, mtime)
		files[path] = f
	}
	return files, rows.Err()
}

// TrackFile is where a track's audio is.
type TrackFile struct {
	TrackID string
	// Path is the full path on this machine.
	Path    string
	Size    int64
	ModTime time.Time
	HasArt  bool
	// Missing is true if the file was gone at the last check, or its music folder is unavailable.
	Missing bool

	Format     string
	SampleRate int
	BitDepth   int
	Channels   int
	Bitrate    int
	Duration   float64
}

const trackFileQuery = `
	SELECT t.id, m.path, t.path, t.size, t.mtime_ns, t.has_art, t.missing OR NOT m.available,
		t.format, t.sample_rate, t.bit_depth, t.channels, t.bitrate, t.duration
	FROM tracks t JOIN music_folders m ON m.id = t.music_folder_id`

func scanTrackFile(row scanner) (TrackFile, error) {
	var (
		f         TrackFile
		id, mtime int64
		root, rel string
	)
	err := row.Scan(&id, &root, &rel, &f.Size, &mtime, &f.HasArt, &f.Missing,
		&f.Format, &f.SampleRate, &f.BitDepth, &f.Channels, &f.Bitrate, &f.Duration)
	f.TrackID, f.Path, f.ModTime = formatID(id), filepath.Join(root, filepath.FromSlash(rel)), time.Unix(0, mtime)
	return f, err
}

// TrackFile returns a track's file, or ErrNotFound.
func (s *Store) TrackFile(ctx context.Context, trackID string) (TrackFile, error) {
	id, err := parseID(trackID)
	if err != nil {
		return TrackFile{}, fmt.Errorf("find a track's file: %w", err)
	}
	f, err := scanTrackFile(s.read.QueryRowContext(ctx, trackFileQuery+" WHERE t.id = ?", id))
	if err != nil {
		return TrackFile{}, fmt.Errorf("find a track's file: %w", notFound(err))
	}
	return f, nil
}

// AlbumFiles returns the files of an album in order, for finding its art. It leaves out files that
// were gone at the last check, so it may be empty.
func (s *Store) AlbumFiles(ctx context.Context, albumID string) ([]TrackFile, error) {
	id, err := parseID(albumID)
	if err != nil {
		return nil, fmt.Errorf("find an album's files: %w", err)
	}
	files, err := queryAll(ctx, s.read, scanTrackFile,
		trackFileQuery+" WHERE t.album_id = ? AND t.missing = 0 ORDER BY t.album_sort_key, t.id", id)
	if err != nil {
		return nil, fmt.Errorf("find an album's files: %w", err)
	}
	return files, nil
}

// TrackIDByPath finds the track of a file by its full path, for imported playlists.
func (s *Store) TrackIDByPath(ctx context.Context, path string) (string, error) {
	path = filepath.Clean(path)
	folders, err := s.MusicFolders(ctx)
	if err != nil {
		return "", err
	}
	for _, folder := range folders {
		if !inside(folder.Path, path) {
			continue
		}
		rel, err := filepath.Rel(folder.Path, path)
		if err != nil {
			return "", fmt.Errorf("find a track by path: %w", err)
		}
		folderID, err := parseID(folder.ID)
		if err != nil {
			return "", err
		}
		var id int64
		err = s.read.QueryRowContext(ctx,
			"SELECT id FROM tracks WHERE music_folder_id = ? AND path = ?",
			folderID, filepath.ToSlash(rel)).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			break // Music folders don't overlap.
		}
		if err != nil {
			return "", fmt.Errorf("find a track by path: %w", err)
		}
		return formatID(id), nil
	}
	return "", fmt.Errorf("find a track by path: %w", ErrNotFound)
}
