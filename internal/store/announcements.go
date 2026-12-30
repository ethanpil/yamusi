package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
	"unicode/utf8"
)

// Announcement is a recording.
type Announcement struct {
	ID string
	// Name is empty for one that nobody saved.
	Name string
	// File is its name in the directory for announcements. The content never changes.
	File      string
	Duration  time.Duration
	CreatedAt time.Time
}

const (
	// MaxAnnouncements is how many can be saved.
	MaxAnnouncements = 500
	// maxAnnouncementName is the longest name, in characters.
	maxAnnouncementName = 100
)

const announcementColumns = "SELECT id, name, file, duration, created_at FROM announcements "

func scanAnnouncement(row scanner) (Announcement, error) {
	var (
		a                 Announcement
		duration, created int64
	)
	err := row.Scan(&a.ID, &a.Name, &a.File, &duration, &created)
	a.Duration, a.CreatedAt = time.Duration(duration)*time.Millisecond, fromMillis(created)
	return a, err
}

// Announcements lists the recordings by name, also those that nobody saved.
func (s *Store) Announcements(ctx context.Context) ([]Announcement, error) {
	list, err := queryAll(ctx, s.read, scanAnnouncement, announcementColumns+"ORDER BY name COLLATE NOCASE, created_at, id")
	if err != nil {
		return nil, fmt.Errorf("list announcements: %w", err)
	}
	return list, nil
}

// Announcement returns a recording, or ErrNotFound.
func (s *Store) Announcement(ctx context.Context, id string) (Announcement, error) {
	a, err := scanAnnouncement(s.read.QueryRowContext(ctx, announcementColumns+"WHERE id = ?", id))
	if err != nil {
		return Announcement{}, fmt.Errorf("get announcement: %w", notFound(err))
	}
	return a, nil
}

// CheckAnnouncementName tidies a name. An empty one is fine for a recording that nobody saves.
func CheckAnnouncementName(name string) (string, error) {
	name = cleanText(name)
	if utf8.RuneCountInString(name) > maxAnnouncementName {
		return "", fmt.Errorf("%w: enter a shorter name", ErrInvalid)
	}
	return name, nil
}

// AddAnnouncement notes a recording whose file is in place, and returns it with its ID.
func (s *Store) AddAnnouncement(ctx context.Context, a Announcement) (Announcement, error) {
	a.ID, a.CreatedAt = newID(), s.now()
	err := s.write(ctx, func(tx *sql.Tx) error {
		if a.Name != "" {
			if err := roomForAnnouncement(ctx, tx); err != nil {
				return err
			}
		}
		return insertAnnouncement(ctx, tx, a)
	})
	if err != nil {
		return Announcement{}, fmt.Errorf("save announcement: %w", err)
	}
	return a, nil
}

func insertAnnouncement(ctx context.Context, tx *sql.Tx, a Announcement) error {
	_, err := tx.ExecContext(ctx, "INSERT INTO announcements (id, name, file, duration, created_at) VALUES (?, ?, ?, ?, ?)",
		a.ID, a.Name, a.File, a.Duration.Milliseconds(), a.CreatedAt.UnixMilli())
	return err
}

func roomForAnnouncement(ctx context.Context, tx *sql.Tx) error {
	var n int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM announcements WHERE name <> ''").Scan(&n); err != nil {
		return err
	}
	if n >= MaxAnnouncements {
		return fmt.Errorf("%w: there are too many announcements. Delete one first", ErrInvalid)
	}
	return nil
}

// RenameAnnouncement gives a recording a name, which also saves one that had none. It returns ErrNotFound if it isn't
// there.
func (s *Store) RenameAnnouncement(ctx context.Context, id, name string) error {
	name, err := CheckAnnouncementName(name)
	if err == nil && name == "" {
		err = fmt.Errorf("%w: enter a name", ErrInvalid)
	}
	if err != nil {
		return err
	}
	err = s.write(ctx, func(tx *sql.Tx) error {
		var old string
		if err := tx.QueryRowContext(ctx, "SELECT name FROM announcements WHERE id = ?", id).Scan(&old); err != nil {
			return notFound(err)
		}
		if old == "" {
			if err := roomForAnnouncement(ctx, tx); err != nil {
				return err
			}
		}
		return execOne(ctx, tx, "UPDATE announcements SET name = ? WHERE id = ?", name, id)
	})
	if err != nil {
		return fmt.Errorf("rename announcement: %w", err)
	}
	return nil
}

// DeleteAnnouncement forgets a recording, or returns ErrNotFound. The caller deletes the file.
func (s *Store) DeleteAnnouncement(ctx context.Context, id string) error {
	err := s.write(ctx, func(tx *sql.Tx) error {
		return execOne(ctx, tx, "DELETE FROM announcements WHERE id = ?", id)
	})
	if err != nil {
		return fmt.Errorf("delete announcement: %w", err)
	}
	return nil
}

// DeleteUnsavedAnnouncement forgets a recording, unless it has a name by now. It reports whether it did.
func (s *Store) DeleteUnsavedAnnouncement(ctx context.Context, id string) (deleted bool, err error) {
	err = s.write(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, "DELETE FROM announcements WHERE id = ? AND name = ''", id)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		deleted = n > 0
		return err
	})
	if err != nil {
		return false, fmt.Errorf("delete an announcement that nobody saved: %w", err)
	}
	return deleted, nil
}

// ReplaceAnnouncements puts these recordings in place of all saved ones. They keep their IDs. Their files must be in
// place.
func (s *Store) ReplaceAnnouncements(ctx context.Context, tx *Tx, list []Announcement) error {
	if _, err := tx.tx.ExecContext(ctx, "DELETE FROM announcements WHERE name <> ''"); err != nil {
		return fmt.Errorf("replace announcements: %w", err)
	}
	for _, a := range list {
		if err := insertAnnouncement(ctx, tx.tx, a); err != nil {
			return fmt.Errorf("replace announcements: %w", err)
		}
	}
	return nil
}

// Interruption is what the player keeps about an announcement that isn't over.
type Interruption struct {
	ID    string
	State json.RawMessage
}

// Interruptions returns those that weren't over when yamusi stopped.
func (s *Store) Interruptions(ctx context.Context) ([]Interruption, error) {
	list, err := queryAll(ctx, s.read, func(row scanner) (Interruption, error) {
		var (
			i     Interruption
			state string
		)
		err := row.Scan(&i.ID, &state)
		i.State = json.RawMessage(state)
		return i, err
	}, "SELECT id, state FROM interruptions ORDER BY rowid")
	if err != nil {
		return nil, fmt.Errorf("list interruptions: %w", err)
	}
	return list, nil
}

// SaveInterruption saves an interruption, new or not.
func (s *Store) SaveInterruption(ctx context.Context, i Interruption) error {
	err := s.write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
			INSERT INTO interruptions (id, state) VALUES (?, ?) ON CONFLICT (id) DO UPDATE SET state = excluded.state`,
			i.ID, string(i.State))
		return err
	})
	if err != nil {
		return fmt.Errorf("save an interruption: %w", err)
	}
	return nil
}

// DeleteInterruption deletes an interruption. It is fine if it was never saved.
func (s *Store) DeleteInterruption(ctx context.Context, id string) error {
	err := s.write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "DELETE FROM interruptions WHERE id = ?", id)
		return err
	})
	if err != nil {
		return fmt.Errorf("delete an interruption: %w", err)
	}
	return nil
}
