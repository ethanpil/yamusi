package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/ethanpil/yamusi/internal/model"
)

// SetFavorite adds a track to the favorites or removes it. Unknown tracks give ErrNotFound.
func (s *Store) SetFavorite(ctx context.Context, trackID string, favorite bool) error {
	err := s.changeTrack(ctx, trackID, func(tx *sql.Tx, id int64) (err error) {
		if favorite {
			_, err = tx.ExecContext(ctx, "INSERT INTO favorites (track_id, added_at) VALUES (?, ?) ON CONFLICT DO NOTHING",
				id, s.now().UnixMilli())
		} else {
			_, err = tx.ExecContext(ctx, "DELETE FROM favorites WHERE track_id = ?", id)
		}
		return err
	})
	if err != nil {
		return fmt.Errorf("change a favorite: %w", err)
	}
	return nil
}

// RecordPlay counts a track as played now. Unknown tracks give ErrNotFound.
func (s *Store) RecordPlay(ctx context.Context, trackID string) error {
	err := s.changeTrack(ctx, trackID, func(tx *sql.Tx, id int64) error {
		_, err := tx.ExecContext(ctx, `
			INSERT INTO plays (track_id, count, last_played_at) VALUES (?, 1, ?)
			ON CONFLICT DO UPDATE SET count = count + 1, last_played_at = excluded.last_played_at`,
			id, s.now().UnixMilli())
		return err
	})
	if err != nil {
		return fmt.Errorf("record a play: %w", err)
	}
	return nil
}

func (s *Store) changeTrack(ctx context.Context, trackID string, change func(tx *sql.Tx, id int64) error) error {
	id, err := parseID(trackID)
	if err != nil {
		return err
	}
	return s.write(ctx, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, "SELECT id FROM tracks WHERE id = ?", id).Scan(&id); err != nil {
			return notFound(err)
		}
		return change(tx, id)
	})
}

// Favorites lists the favorite tracks, those added last first.
func (s *Store) Favorites(ctx context.Context, r Range) (model.Page[model.Track], error) {
	return s.userTracks(ctx, "favorites", "u.added_at DESC, u.track_id DESC", r)
}

// RecentlyPlayed lists the tracks that were played, the last one first.
func (s *Store) RecentlyPlayed(ctx context.Context, r Range) (model.Page[model.Track], error) {
	return s.userTracks(ctx, "plays", "u.last_played_at DESC, u.track_id DESC", r)
}

// MostPlayed lists the tracks that were played, the most frequent first.
func (s *Store) MostPlayed(ctx context.Context, r Range) (model.Page[model.Track], error) {
	return s.userTracks(ctx, "plays", "u.count DESC, u.last_played_at DESC, u.track_id DESC", r)
}

// userTracks lists the tracks of favorites or plays that aren't missing.
func (s *Store) userTracks(ctx context.Context, table, order string, r Range) (model.Page[model.Track], error) {
	from := " FROM " + table + " u CROSS JOIN tracks t ON t.id = u.track_id AND t.missing = 0"
	page, err := s.trackPage(ctx, r, func(querier) (trackList, error) {
		return trackList{
			count: query{"SELECT count(*)" + from, nil},
			ids:   query{"SELECT u.track_id" + from + " ORDER BY " + order, nil},
		}, nil
	})
	if err != nil {
		return page, fmt.Errorf("list %s: %w", table, err)
	}
	return page, nil
}
