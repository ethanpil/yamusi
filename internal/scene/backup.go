package scene

import (
	"context"
	"slices"

	"github.com/ethanpil/yamusi/internal/backup"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/store"
)

// Backup is the part for the scenes.
func (s *Service) Backup() backup.Part { return backupPart{s} }

type backupPart struct{ *Service }

type savedScene struct {
	ID       string            `json:"id"`
	Name     string            `json:"name"`
	Icon     string            `json:"icon"`
	Zones    []model.SceneZone `json:"zones"`
	Item     *backup.Item      `json:"item,omitempty"`
	ItemName string            `json:"itemName,omitempty"`
}

// kinds are what a scene can play.
var kinds = []string{"track", "album", "artist", "genre", "folder", "playlist", "station", "input", "tuner", "preset"}

func (backupPart) Name() string { return "scenes" }

func (p backupPart) Export(ctx context.Context, out backup.Out) error {
	scenes, err := p.List(ctx)
	if err != nil {
		return err
	}
	list := make([]savedScene, len(scenes))
	for i, scene := range scenes {
		list[i] = savedScene{ID: scene.ID, Name: scene.Name, Icon: scene.Icon, Zones: scene.Zones, ItemName: scene.ItemName}
		if scene.Item != nil {
			item, err := out.Item(ctx, *scene.Item)
			if err != nil {
				return err
			}
			list[i].Item = &item
		}
	}
	return out.JSON(list)
}

func (p backupPart) Prepare(_ context.Context, in backup.In) (backup.Restore, error) {
	var list []savedScene
	if err := in.JSON(&list); err != nil {
		return backup.Restore{}, err
	}
	scenes := make([]model.Scene, len(list))
	ids := map[string]bool{}
	for i, saved := range list {
		if err := backup.CheckID(saved.ID, ids); err != nil {
			return backup.Restore{}, err
		}
		scene := model.Scene{ID: saved.ID, Name: saved.Name, Icon: saved.Icon, Zones: saved.Zones, ItemName: store.CleanName(saved.ItemName, 200)}
		if saved.Item != nil {
			if !slices.Contains(kinds, saved.Item.Kind) || len(saved.Item.ID) > 200 {
				return backup.Restore{}, backup.Damaged("a scene plays something unknown")
			}
			item, found := in.Item(*saved.Item)
			if scene.Item = &item; !found {
				backup.WarnMusic(in, scene.Name)
			}
		}
		if _, _, err := store.CheckScene(scene); err != nil || !slices.Contains(model.Icons, scene.Icon) {
			return backup.Restore{}, backup.Damaged("wrong scene")
		}
		scenes[i] = scene
	}
	return backup.Restore{
		Apply: func(ctx context.Context, tx *store.Tx) error {
			dropped, err := p.Store.ReplaceScenes(ctx, tx, scenes)
			backup.WarnZones(in, dropped)
			return err
		},
		Finish: func(ok bool) {
			if ok {
				p.OnChange()
			}
		},
	}, nil
}
