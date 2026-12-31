package store

import (
	"context"
	"database/sql"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/ethanpil/yamusi/internal/model"
)

// UnreadableSong is a file that a scan couldn't read.
type UnreadableSong struct {
	// Path is inside the music folder, with slashes.
	Path    string
	Reason  string // One of model.Unreadable*.
	TriedAt time.Time
}

// UpdateUnreadable adds files of a music folder to the list of those that can't be read, or updates them,
// and takes others off it.
func (s *Store) UpdateUnreadable(ctx context.Context, musicFolderID string, failed []UnreadableSong, cleared []string) error {
	folderID, err := parseID(musicFolderID)
	if err != nil {
		return fmt.Errorf("update the unreadable songs: %w", err)
	}
	// In batches, because other writers wait.
	for chunk := range slices.Chunk(cleared, batchSize) {
		err := s.write(ctx, func(tx *sql.Tx) error {
			for _, p := range chunk {
				if _, err := tx.ExecContext(ctx, "DELETE FROM unreadable_songs WHERE music_folder_id = ? AND path = ?", folderID, p); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return fmt.Errorf("update the unreadable songs: %w", err)
		}
	}
	for chunk := range slices.Chunk(failed, batchSize) {
		err := s.write(ctx, func(tx *sql.Tx) error {
			for _, f := range chunk {
				_, err := tx.ExecContext(ctx, `INSERT INTO unreadable_songs (music_folder_id, path, sort_key, reason, tried_at)
					VALUES (?, ?, ?, ?, ?)
					ON CONFLICT DO UPDATE SET reason = excluded.reason, tried_at = excluded.tried_at`,
					folderID, f.Path, pathKey(f.Path), f.Reason, f.TriedAt.UnixMilli())
				if err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return fmt.Errorf("update the unreadable songs: %w", err)
		}
	}
	return nil
}

// pathKey sorts files by directory, in the order of directoryKey.
func pathKey(p string) string {
	key := ""
	for name := range strings.SplitSeq(p, "/") {
		key = directoryKey(key, name)
	}
	return key
}

// UnreadablePaths returns the paths of the files in a music folder that can't be read.
func (s *Store) UnreadablePaths(ctx context.Context, musicFolderID string) ([]string, error) {
	folderID, err := parseID(musicFolderID)
	if err != nil {
		return nil, fmt.Errorf("list the unreadable songs: %w", err)
	}
	paths, err := queryAll(ctx, s.read, scanString, "SELECT path FROM unreadable_songs WHERE music_folder_id = ?", folderID)
	if err != nil {
		return nil, fmt.Errorf("list the unreadable songs: %w", err)
	}
	return paths, nil
}

// UnreadableSongs lists the files in some music folders that can't be read, by folder and name. Their paths are as
// on the disk, so they may not be UTF-8.
func (s *Store) UnreadableSongs(ctx context.Context, musicFolderIDs []string, r Range) (model.Page[model.UnreadableSong], error) {
	var page model.Page[model.UnreadableSong]
	ids := make([]int64, 0, len(musicFolderIDs))
	for _, text := range musicFolderIDs {
		if id, err := parseID(text); err == nil {
			ids = append(ids, id)
		}
	}
	list, err := idList(ids)
	if err != nil {
		return page, fmt.Errorf("list the unreadable songs: %w", err)
	}
	const from = " FROM unreadable_songs u JOIN music_folders m ON m.id = u.music_folder_id WHERE m.id IN (SELECT value FROM json_each(?))"
	err = s.readTx(ctx, func(tx *sql.Tx) (err error) {
		page, err = queryPage(ctx, tx, r, scanUnreadable,
			query{"SELECT count(*)" + from, []any{list}},
			query{"SELECT m.id, m.name, u.path, u.reason, u.tried_at" + from + " ORDER BY m.id, u.sort_key, u.path", []any{list}})
		return err
	})
	if err != nil {
		return page, fmt.Errorf("list the unreadable songs: %w", err)
	}
	return page, nil
}

func scanUnreadable(row scanner) (model.UnreadableSong, error) {
	var (
		u         model.UnreadableSong
		id, tried int64
	)
	err := row.Scan(&id, &u.SourceName, &u.Path, &u.Reason, &tried)
	u.SourceID, u.TriedAt = formatID(id), fromMillis(tried)
	u.Name, u.Folder = ReadableName(path.Base(u.Path)), readableInside(parentPath(u.Path))
	return u, err
}

// readableInside is ReadablePath for a path inside a music folder, which has slashes on every system.
func readableInside(p string) string {
	if p == "" {
		return ""
	}
	names := strings.Split(p, "/")
	for i, name := range names {
		names[i] = ReadableName(name)
	}
	return strings.Join(names, "/")
}
