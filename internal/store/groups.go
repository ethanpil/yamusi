package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/ethanpil/yamusi/internal/model"
)

// Groups lists the saved groups, in the order they were made.
func (s *Store) Groups(ctx context.Context) ([]model.Group, error) {
	var groups []model.Group
	err := s.readTx(ctx, func(tx *sql.Tx) (err error) {
		groups, err = queryAll(ctx, tx, scanGroup, "SELECT id, name, icon FROM zone_groups ORDER BY created_at, id")
		if err != nil {
			return err
		}
		for i := range groups {
			groups[i].ZoneIDs, err = queryAll(ctx, tx, scanString,
				"SELECT zone_id FROM zone_group_members WHERE group_id = ? ORDER BY position", groups[i].ID)
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("list groups: %w", err)
	}
	return groups, nil
}

// CreateGroup saves a new group and returns it with its ID. It ignores the ID it is given.
func (s *Store) CreateGroup(ctx context.Context, g model.Group) (model.Group, error) {
	g.ID = newID()
	return s.saveGroup(ctx, g, func(tx *sql.Tx, g model.Group) error {
		_, err := tx.ExecContext(ctx, "INSERT INTO zone_groups (id, name, icon, created_at) VALUES (?, ?, ?, ?)",
			g.ID, g.Name, g.Icon, s.now().UnixMilli())
		return err
	})
}

// UpdateGroup replaces the group with the same ID, or returns ErrNotFound.
func (s *Store) UpdateGroup(ctx context.Context, g model.Group) (model.Group, error) {
	return s.saveGroup(ctx, g, func(tx *sql.Tx, g model.Group) error {
		return execOne(ctx, tx, "UPDATE zone_groups SET name = ?, icon = ? WHERE id = ?", g.Name, g.Icon, g.ID)
	})
}

// DeleteGroup deletes a group, or returns ErrNotFound. Its zones aren't affected.
func (s *Store) DeleteGroup(ctx context.Context, id string) error {
	err := s.write(ctx, func(tx *sql.Tx) error {
		return execOne(ctx, tx, "DELETE FROM zone_groups WHERE id = ?", id)
	})
	if err != nil {
		return fmt.Errorf("delete group: %w", err)
	}
	return nil
}

// saveGroup checks g, stores its own row with saveRow, and replaces its members.
func (s *Store) saveGroup(ctx context.Context, g model.Group, saveRow func(*sql.Tx, model.Group) error) (model.Group, error) {
	g.Name = strings.TrimSpace(g.Name)
	g.ZoneIDs = unique(g.ZoneIDs)
	if g.Name == "" {
		return model.Group{}, fmt.Errorf("%w: enter a group name", ErrInvalid)
	}
	if len(g.ZoneIDs) == 0 {
		return model.Group{}, fmt.Errorf("%w: choose at least one zone", ErrInvalid)
	}
	err := s.write(ctx, func(tx *sql.Tx) error {
		if err := saveRow(tx, g); err != nil {
			return err
		}
		return replaceMembers(ctx, tx, g)
	})
	if err != nil {
		return model.Group{}, fmt.Errorf("save group: %w", err)
	}
	return g, nil
}

func replaceMembers(ctx context.Context, tx *sql.Tx, g model.Group) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM zone_group_members WHERE group_id = ?", g.ID); err != nil {
		return err
	}
	for i, zoneID := range g.ZoneIDs {
		var known int
		err := tx.QueryRowContext(ctx, "SELECT 1 FROM zones WHERE id = ?", zoneID).Scan(&known)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: a zone in this group was deleted. Reload the page", ErrInvalid)
		}
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO zone_group_members (group_id, zone_id, position) VALUES (?, ?, ?)",
			g.ID, zoneID, i)
		if err != nil {
			return err
		}
	}
	return nil
}

func scanGroup(row scanner) (model.Group, error) {
	var g model.Group
	err := row.Scan(&g.ID, &g.Name, &g.Icon)
	return g, err
}

func scanString(row scanner) (string, error) {
	var v string
	err := row.Scan(&v)
	return v, err
}

// unique returns the values without repeats, in the order they first appear.
func unique(values []string) []string {
	seen := make(map[string]bool, len(values))
	out := make([]string, 0, len(values))
	for _, v := range values {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}
