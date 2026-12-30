package store

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Station is a radio station.
type Station struct {
	// ID is empty for one that isn't saved.
	ID   string
	Name string
	URL  string
	// Favicon is where its picture is, or empty.
	Favicon string
	// RadioBrowserID is empty if people entered the address.
	RadioBrowserID string
}

const (
	maxStationName = 200
	// maxHeard is how many stations are remembered that played without being saved.
	maxHeard = 200
)

const stationColumns = "SELECT id, name, url, favicon, radio_browser_id FROM stations "

func scanStation(row scanner) (Station, error) {
	var st Station
	err := row.Scan(&st.ID, &st.Name, &st.URL, &st.Favicon, &st.RadioBrowserID)
	return st, err
}

// CleanStationName makes a name from elsewhere fit to show in one line.
func CleanStationName(name string) string {
	name = cleanText(name)
	if utf8.RuneCountInString(name) > maxStationName {
		name = strings.TrimSpace(string([]rune(name)[:maxStationName]))
	}
	return name
}

// Stations lists the saved stations in the order that people gave them.
func (s *Store) Stations(ctx context.Context) ([]Station, error) {
	list, err := queryAll(ctx, s.read, scanStation, stationColumns+"ORDER BY position, id")
	if err != nil {
		return nil, fmt.Errorf("list stations: %w", err)
	}
	return list, nil
}

// Station returns a saved station, or ErrNotFound.
func (s *Store) Station(ctx context.Context, id string) (Station, error) {
	st, err := scanStation(s.read.QueryRowContext(ctx, stationColumns+"WHERE id = ?", id))
	if err != nil {
		return Station{}, fmt.Errorf("get station: %w", notFound(err))
	}
	return st, nil
}

// AddStation saves a station after the others and returns it with its ID. It ignores the ID it is given.
func (s *Store) AddStation(ctx context.Context, st Station) (Station, error) {
	st.ID = newID()
	return s.saveStation(ctx, st, func(tx *sql.Tx, st Station) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO stations (id, name, url, favicon, radio_browser_id, position, created_at)
			VALUES (?, ?, ?, ?, ?, (SELECT coalesce(max(position), 0) + 1 FROM stations), ?)`,
			st.ID, st.Name, st.URL, st.Favicon, st.RadioBrowserID, s.now().UnixMilli())
		return err
	})
}

// UpdateStation replaces the station with the same ID, or returns ErrNotFound. Its place in the list stays.
func (s *Store) UpdateStation(ctx context.Context, st Station) (Station, error) {
	return s.saveStation(ctx, st, func(tx *sql.Tx, st Station) error {
		return execOne(ctx, tx, "UPDATE stations SET name = ?, url = ?, favicon = ?, radio_browser_id = ? WHERE id = ?",
			st.Name, st.URL, st.Favicon, st.RadioBrowserID, st.ID)
	})
}

func (s *Store) saveStation(ctx context.Context, st Station, saveRow func(*sql.Tx, Station) error) (Station, error) {
	st.Name = CleanStationName(st.Name)
	if st.Name == "" {
		return Station{}, fmt.Errorf("%w: enter a station name", ErrInvalid)
	}
	err := s.write(ctx, func(tx *sql.Tx) error {
		var twin string
		err := tx.QueryRowContext(ctx, `SELECT name FROM stations
			WHERE id <> ? AND (url = ? OR radio_browser_id = ? AND radio_browser_id <> '') LIMIT 1`,
			st.ID, st.URL, st.RadioBrowserID).Scan(&twin)
		if err == nil {
			return fmt.Errorf("%w: this station is saved already", ErrInvalid)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		return saveRow(tx, st)
	})
	if err != nil {
		return Station{}, fmt.Errorf("save station: %w", err)
	}
	return st, nil
}

// DeleteStation deletes a saved station, or returns ErrNotFound.
func (s *Store) DeleteStation(ctx context.Context, id string) error {
	err := s.write(ctx, func(tx *sql.Tx) error {
		return execOne(ctx, tx, "DELETE FROM stations WHERE id = ?", id)
	})
	if err != nil {
		return fmt.Errorf("delete station: %w", err)
	}
	return nil
}

// MoveStation puts a station before another one, or at the end if before is empty. It returns ErrNotFound if either
// isn't there.
func (s *Store) MoveStation(ctx context.Context, id, before string) error {
	err := s.write(ctx, func(tx *sql.Tx) error {
		ids, err := queryAll(ctx, tx, scanString, "SELECT id FROM stations ORDER BY position, id")
		if err != nil {
			return err
		}
		from := slices.Index(ids, id)
		if from < 0 || before != "" && !slices.Contains(ids, before) {
			return ErrNotFound
		}
		if id == before {
			return nil
		}
		ids = slices.Delete(ids, from, from+1)
		to := len(ids)
		if before != "" {
			to = slices.Index(ids, before)
		}
		for i, id := range slices.Insert(ids, to, id) {
			if err := execOne(ctx, tx, "UPDATE stations SET position = ? WHERE id = ?", i+1, id); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("move station: %w", err)
	}
	return nil
}

// SearchStations returns the saved stations whose names have every word, the best matches first. The last word may be
// unfinished. There are never so many that an index would help.
func (s *Store) SearchStations(ctx context.Context, text string, limit int) ([]Station, error) {
	terms := searchTerms(text)
	if len(terms) == 0 {
		return []Station{}, nil
	}
	list, err := s.Stations(ctx)
	if err != nil {
		return nil, err
	}
	scores := make(map[string]int, len(list))
	list = slices.DeleteFunc(list, func(st Station) bool {
		scores[st.ID] = score(st.Name, terms)
		return scores[st.ID] == 0
	})
	slices.SortStableFunc(list, func(a, b Station) int { return cmp.Compare(scores[b.ID], scores[a.ID]) })
	return list[:min(len(list), limit)], nil
}

// HeardStation returns a station from Radio Browser that played before, and when Radio Browser last confirmed what is
// known about it. It returns ErrNotFound if it played too long ago.
func (s *Store) HeardStation(ctx context.Context, radioBrowserID string) (st Station, confirmed time.Time, err error) {
	var ms int64
	err = s.read.QueryRowContext(ctx, "SELECT name, url, favicon, confirmed_at FROM heard_stations WHERE radio_browser_id = ?", radioBrowserID).
		Scan(&st.Name, &st.URL, &st.Favicon, &ms)
	if err != nil {
		return Station{}, time.Time{}, fmt.Errorf("get a station that played: %w", notFound(err))
	}
	st.RadioBrowserID = radioBrowserID
	return st, fromMillis(ms), nil
}

// SaveHeardStation notes a station from Radio Browser that plays, and forgets the oldest ones. confirmed is when
// Radio Browser said what st contains, which can be long before it plays.
func (s *Store) SaveHeardStation(ctx context.Context, st Station, confirmed time.Time) error {
	err := s.write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO heard_stations (radio_browser_id, name, url, favicon, heard_at, confirmed_at) VALUES (?, ?, ?, ?, ?, ?)",
			st.RadioBrowserID, st.Name, st.URL, st.Favicon, s.now().UnixMilli(), confirmed.UnixMilli())
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM heard_stations WHERE radio_browser_id NOT IN
			(SELECT radio_browser_id FROM heard_stations ORDER BY heard_at DESC, rowid DESC LIMIT ?)`, maxHeard)
		return err
	})
	if err != nil {
		return fmt.Errorf("note a station that plays: %w", err)
	}
	return nil
}
