package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

// Kinds of playback.
const (
	PlaybackStream    = "stream"
	PlaybackResumable = "resumable"
)

// Playback is what the player keeps about one queue. Only the player knows what the JSON means.
type Playback struct {
	ID string
	// Kind is PlaybackStream or PlaybackResumable.
	Kind  string
	State json.RawMessage
	// Queue holds the songs. SavePlayback leaves the saved ones as they are if it is nil.
	Queue     json.RawMessage
	UpdatedAt time.Time
}

// Playbacks returns all saved queues, the one that changed last first.
func (s *Store) Playbacks(ctx context.Context) ([]Playback, error) {
	list, err := queryAll(ctx, s.read, scanPlayback,
		`
		SELECT id, kind, state, songs, updated_at FROM playback JOIN playback_queue ON playback_id = id
		ORDER BY updated_at DESC, id`)
	if err != nil {
		return nil, fmt.Errorf("list saved queues: %w", err)
	}
	return list, nil
}

func scanPlayback(row scanner) (Playback, error) {
	var (
		p            Playback
		state, queue string
		updated      int64
	)
	err := row.Scan(&p.ID, &p.Kind, &state, &queue, &updated)
	p.State, p.Queue, p.UpdatedAt = json.RawMessage(state), json.RawMessage(queue), fromMillis(updated)
	return p, err
}

// SavePlayback saves a queue, new or not. A new one needs songs.
func (s *Store) SavePlayback(ctx context.Context, p Playback) error {
	now := s.now().UnixMilli()
	err := s.write(ctx, func(tx *sql.Tx) error {
		if p.Queue == nil {
			return execOne(ctx, tx, "UPDATE playback SET kind = ?, state = ?, updated_at = ? WHERE id = ?",
				p.Kind, string(p.State), now, p.ID)
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO playback (id, kind, state, updated_at) VALUES (?, ?, ?, ?)
			ON CONFLICT (id) DO UPDATE SET kind = excluded.kind, state = excluded.state, updated_at = excluded.updated_at`,
			p.ID, p.Kind, string(p.State), now); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `
			INSERT INTO playback_queue (playback_id, songs) VALUES (?, ?)
			ON CONFLICT (playback_id) DO UPDATE SET songs = excluded.songs`, p.ID, string(p.Queue))
		return err
	})
	if err != nil {
		return fmt.Errorf("save a queue: %w", err)
	}
	return nil
}

// DeletePlayback deletes a queue. It is fine if it was never saved.
func (s *Store) DeletePlayback(ctx context.Context, id string) error {
	err := s.write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "DELETE FROM playback WHERE id = ?", id)
		return err
	})
	if err != nil {
		return fmt.Errorf("delete a queue: %w", err)
	}
	return nil
}
