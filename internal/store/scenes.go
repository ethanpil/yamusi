package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"unicode/utf8"

	"github.com/ethanpil/yamusi/internal/model"
)

const (
	maxScenes = 500
	// maxSceneName is the longest name, in characters.
	maxSceneName = 60
)

// Scenes lists the scenes in the order they were made.
func (s *Store) Scenes(ctx context.Context) ([]model.Scene, error) {
	var scenes []model.Scene
	err := s.readTx(ctx, func(tx *sql.Tx) (err error) {
		scenes, err = loadScenes(ctx, tx, "ORDER BY created_at, rowid")
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("list scenes: %w", err)
	}
	return scenes, nil
}

// SearchScenes returns the scenes whose names match, as Named does.
func (s *Store) SearchScenes(ctx context.Context, text string, limit int) (model.Page[model.Scene], error) {
	page := model.Page[model.Scene]{Items: []model.Scene{}}
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		// Loading a scene takes a query for its zones, so that comes after the search.
		names, err := queryAll(ctx, tx, func(row scanner) (scene model.Scene, err error) {
			err = row.Scan(&scene.ID, &scene.Name)
			return scene, err
		}, "SELECT id, name FROM scenes ORDER BY created_at, rowid")
		if err != nil {
			return err
		}
		found := Named(names, text, limit, func(scene model.Scene) string { return scene.Name })
		page.Total = found.Total
		for _, scene := range found.Items {
			whole, err := loadScenes(ctx, tx, "WHERE id = ?", scene.ID)
			if err != nil {
				return err
			}
			page.Items = append(page.Items, whole...)
		}
		return nil
	})
	if err != nil {
		return model.Page[model.Scene]{}, fmt.Errorf("search scenes: %w", err)
	}
	return page, nil
}

// Scene returns a scene, or ErrNotFound.
func (s *Store) Scene(ctx context.Context, id string) (model.Scene, error) {
	var scenes []model.Scene
	err := s.readTx(ctx, func(tx *sql.Tx) (err error) {
		scenes, err = loadScenes(ctx, tx, "WHERE id = ?", id)
		return err
	})
	if err == nil && len(scenes) == 0 {
		err = ErrNotFound
	}
	if err != nil {
		return model.Scene{}, fmt.Errorf("get scene: %w", err)
	}
	return scenes[0], nil
}

func loadScenes(ctx context.Context, q querier, which string, args ...any) ([]model.Scene, error) {
	scenes, err := queryAll(ctx, q, scanScene, "SELECT id, name, icon, item, item_name FROM scenes "+which, args...)
	if err != nil {
		return nil, err
	}
	for i := range scenes {
		scenes[i].Zones, err = queryAll(ctx, q, scanSceneZone,
			"SELECT zone_id, turn_off, volume FROM scene_zones WHERE scene_id = ? ORDER BY position", scenes[i].ID)
		if err != nil {
			return nil, err
		}
	}
	return scenes, nil
}

func scanScene(row scanner) (model.Scene, error) {
	var (
		scene model.Scene
		item  string
	)
	if err := row.Scan(&scene.ID, &scene.Name, &scene.Icon, &item, &scene.ItemName); err != nil || item == "" {
		return scene, err
	}
	return scene, json.Unmarshal([]byte(item), &scene.Item)
}

func scanSceneZone(row scanner) (model.SceneZone, error) {
	var (
		z      model.SceneZone
		volume sql.NullInt64
	)
	err := row.Scan(&z.ZoneID, &z.Off, &volume)
	if volume.Valid {
		percent := int(volume.Int64)
		z.Volume = &percent
	}
	return z, err
}

// CreateScene saves a new scene and returns it with its ID. It ignores the ID it is given.
func (s *Store) CreateScene(ctx context.Context, scene model.Scene) (model.Scene, error) {
	scene.ID = newID()
	return s.saveScene(ctx, scene, func(tx *sql.Tx, scene model.Scene, item string) error {
		var n int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM scenes").Scan(&n); err != nil {
			return err
		}
		if n >= maxScenes {
			return fmt.Errorf("%w: there are too many scenes. Delete one first", ErrInvalid)
		}
		return insertScene(ctx, tx, scene, item, s.now().UnixMilli())
	})
}

func insertScene(ctx context.Context, tx *sql.Tx, scene model.Scene, item string, at int64) error {
	_, err := tx.ExecContext(ctx, "INSERT INTO scenes (id, name, icon, item, item_name, created_at) VALUES (?, ?, ?, ?, ?, ?)",
		scene.ID, scene.Name, scene.Icon, item, scene.ItemName, at)
	return err
}

// UpdateScene replaces the scene with the same ID, or returns ErrNotFound.
func (s *Store) UpdateScene(ctx context.Context, scene model.Scene) (model.Scene, error) {
	return s.saveScene(ctx, scene, func(tx *sql.Tx, scene model.Scene, item string) error {
		return execOne(ctx, tx, "UPDATE scenes SET name = ?, icon = ?, item = ?, item_name = ? WHERE id = ?",
			scene.Name, scene.Icon, item, scene.ItemName, scene.ID)
	})
}

// DeleteScene deletes a scene, or returns ErrNotFound.
func (s *Store) DeleteScene(ctx context.Context, id string) error {
	err := s.write(ctx, func(tx *sql.Tx) error {
		return execOne(ctx, tx, "DELETE FROM scenes WHERE id = ?", id)
	})
	if err != nil {
		return fmt.Errorf("delete scene: %w", err)
	}
	return nil
}

func (s *Store) saveScene(ctx context.Context, scene model.Scene, saveRow func(tx *sql.Tx, scene model.Scene, item string) error) (model.Scene, error) {
	scene, item, err := CheckScene(scene)
	if err != nil {
		return model.Scene{}, fmt.Errorf("save scene: %w", err)
	}
	err = s.write(ctx, func(tx *sql.Tx) error {
		if err := saveRow(tx, scene, item); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM scene_zones WHERE scene_id = ?", scene.ID); err != nil {
			return err
		}
		known, err := insertSceneZones(ctx, tx, scene)
		if err == nil && known < len(scene.Zones) {
			err = fmt.Errorf("%w: a zone in this scene was deleted. Reload the page", ErrInvalid)
		}
		return err
	})
	if err != nil {
		return model.Scene{}, fmt.Errorf("save scene: %w", err)
	}
	return scene, nil
}

// CheckScene tidies a scene, and returns its item as it is stored. It returns ErrInvalid if the scene makes no sense.
func CheckScene(scene model.Scene) (tidy model.Scene, item string, err error) {
	invalid := func(text string) (model.Scene, string, error) {
		return model.Scene{}, "", fmt.Errorf("%w: %s", ErrInvalid, text)
	}
	scene.Name = cleanText(scene.Name)
	seen := map[string]bool{}
	plays := false
	scene.Zones = slices.Clone(scene.Zones)
	for i, z := range scene.Zones {
		if seen[z.ZoneID] {
			return invalid("choose each zone once")
		}
		if z.Volume != nil && (*z.Volume < 0 || *z.Volume > 100) {
			return invalid("volume must be from 0 to 100")
		}
		if z.Off {
			scene.Zones[i].Volume = nil // Zones in standby take none.
		}
		seen[z.ZoneID] = true
		plays = plays || !z.Off
	}
	switch {
	case scene.Name == "":
		return invalid("enter a scene name")
	case utf8.RuneCountInString(scene.Name) > maxSceneName:
		return invalid("enter a shorter scene name")
	case len(scene.Zones) == 0:
		return invalid("choose at least one zone")
	case scene.Item != nil && !plays:
		return invalid("choose a zone to play in")
	case scene.Item == nil && !slices.ContainsFunc(scene.Zones, func(z model.SceneZone) bool { return z.Off || z.Volume != nil }):
		return invalid("choose a volume, or something to play")
	}
	if scene.Item == nil {
		scene.ItemName = ""
		return scene, "", nil
	}
	text, err := json.Marshal(scene.Item)
	return scene, string(text), err
}

// insertSceneZones returns how many of the scene's zones exist.
func insertSceneZones(ctx context.Context, tx *sql.Tx, scene model.Scene) (known int, err error) {
	for i, z := range scene.Zones {
		var one int
		err := tx.QueryRowContext(ctx, "SELECT 1 FROM zones WHERE id = ?", z.ZoneID).Scan(&one)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return known, err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO scene_zones (scene_id, zone_id, position, turn_off, volume) VALUES (?, ?, ?, ?, ?)",
			scene.ID, z.ZoneID, i, z.Off, z.Volume)
		if err != nil {
			return known, err
		}
		known++
	}
	return known, nil
}

// ReplaceScenes puts these scenes in place of all others. They keep their IDs. Zones that don't exist are left out, and
// scenes without any zone, too. dropped are the names of those that lost something.
func (s *Store) ReplaceScenes(ctx context.Context, tx *Tx, scenes []model.Scene) (dropped []string, err error) {
	if _, err := tx.tx.ExecContext(ctx, "DELETE FROM scenes"); err != nil {
		return nil, fmt.Errorf("replace scenes: %w", err)
	}
	now := s.now().UnixMilli()
	for _, scene := range scenes {
		scene, item, err := CheckScene(scene)
		if err == nil {
			err = insertScene(ctx, tx.tx, scene, item, now)
		}
		if err != nil {
			return nil, fmt.Errorf("replace scenes: %w", err)
		}
		known, err := insertSceneZones(ctx, tx.tx, scene)
		if err != nil {
			return nil, fmt.Errorf("replace scenes: %w", err)
		}
		if known < len(scene.Zones) {
			dropped = append(dropped, scene.Name)
		}
	}
	return dropped, deleteEmptyScenes(ctx, tx.tx)
}

// deleteEmptyScenes deletes those that lost their last zone.
func deleteEmptyScenes(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, "DELETE FROM scenes WHERE id NOT IN (SELECT scene_id FROM scene_zones)")
	return err
}
