package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/ethanpil/yamusi/internal/model"
)

// MaxSchedules is how many schedules there can be.
const MaxSchedules = 200

// Schedule is a schedule with what yamusi has to remember about it. Package schedule checks what is in it.
type Schedule struct {
	ID   string
	Plan model.SchedulePlan
	// Label is the name of what it plays, as of the last change.
	Label string
	// HandledAt is the time up to which its starts were done, skipped, or reported.
	HandledAt time.Time
	// Skip is the local date of the start to leave out, or empty.
	Skip string
}

// Schedules returns all schedules in the order they were made.
func (s *Store) Schedules(ctx context.Context) ([]Schedule, error) {
	list, err := queryAll(ctx, s.read, scanSchedule, "SELECT id, plan, label, handled_at, skip FROM schedules ORDER BY created_at, rowid")
	if err != nil {
		return nil, fmt.Errorf("list schedules: %w", err)
	}
	return list, nil
}

func scanSchedule(row scanner) (Schedule, error) {
	var (
		one     Schedule
		plan    string
		handled int64
	)
	if err := row.Scan(&one.ID, &plan, &one.Label, &handled, &one.Skip); err != nil {
		return one, err
	}
	one.HandledAt = fromMillis(handled)
	return one, json.Unmarshal([]byte(plan), &one.Plan)
}

// CreateSchedule saves a new schedule and returns it with its ID. It ignores the ID it is given.
func (s *Store) CreateSchedule(ctx context.Context, one Schedule) (Schedule, error) {
	one.ID = newID()
	err := s.write(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM schedules").Scan(&n); err != nil {
			return err
		}
		if n >= MaxSchedules {
			return fmt.Errorf("%w: there are too many schedules. Delete one first", ErrInvalid)
		}
		return s.insertSchedule(ctx, tx, one)
	})
	if err != nil {
		return Schedule{}, fmt.Errorf("save schedule: %w", err)
	}
	return one, nil
}

func (s *Store) insertSchedule(ctx context.Context, tx *sql.Tx, one Schedule) error {
	plan, err := json.Marshal(one.Plan)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO schedules (id, plan, label, handled_at, skip, created_at) VALUES (?, ?, ?, ?, ?, ?)",
		one.ID, string(plan), one.Label, one.HandledAt.UnixMilli(), one.Skip, s.now().UnixMilli())
	return err
}

// UpdateSchedule replaces the schedule with the same ID, or returns ErrNotFound.
func (s *Store) UpdateSchedule(ctx context.Context, one Schedule) error {
	plan, err := json.Marshal(one.Plan)
	if err == nil {
		err = s.write(ctx, func(tx *sql.Tx) error {
			return execOne(ctx, tx, "UPDATE schedules SET plan = ?, label = ?, handled_at = ?, skip = ? WHERE id = ?",
				string(plan), one.Label, one.HandledAt.UnixMilli(), one.Skip, one.ID)
		})
	}
	if err != nil {
		return fmt.Errorf("save schedule: %w", err)
	}
	return nil
}

// DeleteSchedule deletes a schedule, or returns ErrNotFound.
func (s *Store) DeleteSchedule(ctx context.Context, id string) error {
	err := s.write(ctx, func(tx *sql.Tx) error { return execOne(ctx, tx, "DELETE FROM schedules WHERE id = ?", id) })
	if err != nil {
		return fmt.Errorf("delete schedule: %w", err)
	}
	return nil
}

// ReplaceSchedules puts these schedules in place of all others. They keep their IDs.
func (s *Store) ReplaceSchedules(ctx context.Context, tx *Tx, list []Schedule) error {
	_, err := tx.tx.ExecContext(ctx, "DELETE FROM schedules")
	for _, one := range list {
		if err == nil {
			err = s.insertSchedule(ctx, tx.tx, one)
		}
	}
	if err != nil {
		return fmt.Errorf("replace schedules: %w", err)
	}
	return nil
}

// ScheduleRuns returns what is known about schedules that play, by an ID that package schedule chose.
func (s *Store) ScheduleRuns(ctx context.Context) (map[string]json.RawMessage, error) {
	type run struct {
		id    string
		state string
	}
	list, err := queryAll(ctx, s.read, func(row scanner) (r run, err error) { return r, row.Scan(&r.id, &r.state) },
		"SELECT id, state FROM schedule_runs")
	if err != nil {
		return nil, fmt.Errorf("list running schedules: %w", err)
	}
	runs := make(map[string]json.RawMessage, len(list))
	for _, r := range list {
		runs[r.id] = json.RawMessage(r.state)
	}
	return runs, nil
}

// SaveScheduleRun notes what a schedule does now. A nil state means that it is over.
func (s *Store) SaveScheduleRun(ctx context.Context, id string, state json.RawMessage) error {
	err := s.write(ctx, func(tx *sql.Tx) (err error) {
		if state == nil {
			_, err = tx.ExecContext(ctx, "DELETE FROM schedule_runs WHERE id = ?", id)
			return err
		}
		_, err = tx.ExecContext(ctx, `
			INSERT INTO schedule_runs (id, state) VALUES (?, ?)
			ON CONFLICT (id) DO UPDATE SET state = excluded.state`, id, string(state))
		return err
	})
	if err != nil {
		return fmt.Errorf("save a running schedule: %w", err)
	}
	return nil
}

// PlayLength returns how long songs play that start as an item says. Missing ones don't count. It returns ErrNotFound if
// the item or its first song is gone, and for items without songs.
func (s *Store) PlayLength(ctx context.Context, item model.PlayItem) (time.Duration, error) {
	songs, err := s.itemSongs(ctx, item)
	if err != nil {
		return 0, fmt.Errorf("measure an item: %w", err)
	}
	start := item.StartEntryID
	found := start == "" && item.StartTrackID == ""
	var seconds float64
	for _, song := range songs {
		if !found {
			found = song.entry == start || start == "" && song.track == item.StartTrackID
		}
		if found || item.Shuffle { // Shuffled songs come after the first one, wherever they were.
			seconds += song.seconds
		}
	}
	if !found {
		return 0, fmt.Errorf("measure an item: %w", ErrNotFound)
	}
	return time.Duration(seconds * float64(time.Second)), nil
}

type songLength struct {
	entry, track string
	seconds      float64
}

func (s *Store) itemSongs(ctx context.Context, item model.PlayItem) (songs []songLength, err error) {
	scan := func(row scanner) (songLength, error) {
		var (
			entry, track int64
			one          songLength
		)
		err := row.Scan(&entry, &track, &one.seconds)
		one.entry, one.track = formatID(entry), formatID(track)
		return one, err
	}
	err = s.readTx(ctx, func(tx *sql.Tx) error {
		if item.Kind == "playlist" && item.ID != PlaylistSongs {
			p, err := findPlaylist(ctx, tx, item.ID)
			if err != nil {
				return err
			}
			entries, err := p.entries()
			if err != nil {
				return err
			}
			songs, err = queryAll(ctx, tx, scan, `
				SELECT e.entry_id, e.track_id, t.duration
				FROM (`+entries.sql+`) e JOIN tracks t ON t.id = e.track_id AND t.missing = 0`+entryOrder, entries.args...)
			return err
		}
		if _, ok := itemNames[item.Kind]; !ok && item.Kind != "playlist" {
			return ErrNotFound
		}
		list, err := itemTracks(ctx, tx, item)
		if err != nil {
			return err
		}
		ids, err := queryPage(ctx, tx, everything, scanInt, list.count, list.ids)
		if err != nil {
			return err
		}
		text, err := idList(ids.Items)
		if err != nil {
			return err
		}
		songs, err = queryAll(ctx, tx, scan, `
			SELECT t.id, t.id, t.duration FROM json_each(?) AS j CROSS JOIN tracks t ON t.id = j.value AND t.missing = 0 ORDER BY j.key`, text)
		return err
	})
	return songs, err
}
