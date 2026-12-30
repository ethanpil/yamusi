package store

import (
	"context"
	"fmt"

	"github.com/ethanpil/yamusi/internal/model"
)

// itemNames selects the name of what a PlayItem means, by its kind.
var itemNames = map[string]string{
	"track":  "SELECT title FROM tracks WHERE id = ?",
	"album":  "SELECT title FROM albums WHERE id = ? AND track_count > 0",
	"artist": "SELECT name FROM artists WHERE id = ? AND track_count > 0",
	"genre":  "SELECT name FROM genres WHERE id = ? AND track_count > 0",
	"folder": "SELECT CASE d.path WHEN '' THEN m.name ELSE d.name END FROM directories d JOIN music_folders m ON m.id = d.music_folder_id WHERE d.id = ?",
}

// ItemName returns the name of something in the library, a playlist, or a saved station. It returns ErrNotFound if that is
// gone, and for other kinds.
func (s *Store) ItemName(ctx context.Context, item model.PlayItem) (string, error) {
	name, err := s.itemName(ctx, item)
	if err != nil {
		return "", fmt.Errorf("find the name of an item: %w", err)
	}
	return name, nil
}

func (s *Store) itemName(ctx context.Context, item model.PlayItem) (name string, err error) {
	switch item.Kind {
	case "station":
		st, err := s.Station(ctx, item.ID)
		return st.Name, err
	case "playlist":
		if item.ID == PlaylistSongs {
			return "All songs", nil
		}
		p, err := findPlaylist(ctx, s.read, item.ID)
		return p.Name, err
	}
	query, ok := itemNames[item.Kind]
	if !ok {
		return "", ErrNotFound
	}
	id, err := parseID(item.ID)
	if err != nil {
		return "", err
	}
	err = s.read.QueryRowContext(ctx, query, id).Scan(&name)
	return name, notFound(err)
}
