package schedule

import (
	"context"
	"slices"

	"github.com/ethanpil/yamusi/internal/backup"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/store"
)

// Backup is the part for the schedules. What plays right now isn't in it.
func (s *Service) Backup() backup.Part { return backupPart{s} }

type backupPart struct{ *Service }

type savedSchedule struct {
	ID string `json:"id"`
	// Plan has no item, because Item is the one that other installations can find.
	Plan     model.SchedulePlan `json:"plan"`
	Item     *backup.Item       `json:"item,omitempty"`
	ItemName string             `json:"itemName,omitempty"`
}

// maxID is longer than any ID.
const maxID = 200

func (backupPart) Name() string { return "schedules" }

func (p backupPart) Export(ctx context.Context, out backup.Out) error {
	items := p.others("")
	list := make([]savedSchedule, len(items))
	for i, one := range items {
		list[i] = savedSchedule{ID: one.ID, Plan: one.Plan, ItemName: one.Label}
		if one.Plan.Item != nil {
			item, err := out.Item(ctx, *one.Plan.Item)
			if err != nil {
				return err
			}
			list[i].Plan.Item, list[i].Item = nil, &item
		}
	}
	return out.JSON(list)
}

func (p backupPart) Prepare(_ context.Context, in backup.In) (backup.Restore, error) {
	var list []savedSchedule
	if err := in.JSON(&list); err != nil {
		return backup.Restore{}, err
	}
	if len(list) > store.MaxSchedules {
		return backup.Restore{}, backup.Damaged("too many schedules")
	}
	items := make([]store.Schedule, len(list))
	ids := map[string]bool{}
	for i, saved := range list {
		if err := backup.CheckID(saved.ID, ids); err != nil {
			return backup.Restore{}, err
		}
		one := store.Schedule{ID: saved.ID, Plan: saved.Plan, Label: store.CleanName(saved.ItemName, maxID)}
		found := true
		if saved.Item != nil {
			kind := saved.Item.Kind
			known := kind == "station" || kind == kindAnnouncement || slices.Contains(songKinds, kind) || slices.Contains(receiverKinds, kind)
			if !known || len(saved.Item.ID) > maxID {
				return backup.Restore{}, backup.Damaged("a schedule plays something unknown")
			}
			var item model.PlayItem
			item, found = in.Item(*saved.Item)
			one.Plan.Item = &item
		}
		var err error
		if one.Plan, err = tidy(one.Plan); err != nil || len(one.Plan.SceneID) > maxID ||
			slices.ContainsFunc(one.Plan.ZoneIDs, func(id string) bool { return len(id) > maxID }) {
			return backup.Restore{}, backup.Damaged("wrong schedule")
		}
		if !found {
			backup.WarnMusic(in, one.Plan.Name)
		}
		items[i] = one
	}
	locked := false
	return backup.Restore{
		// Until Finish, nothing else changes schedules. Taking this lock in Apply would be too late: whoever has it can be
		// waiting for the same transaction. In Prepare, it would be too early: the clock needs it to start and end schedules.
		Begin: func() {
			p.saving.Lock()
			locked = true
		},
		Apply: func(ctx context.Context, tx *store.Tx) error {
			now := p.now()
			for i := range items {
				items[i].HandledAt = now // What was planned before the restore isn't missed.
				if _, ok := newTiming(items[i].Plan, 0).next(now, p.Location); !ok {
					items[i].Plan.Enabled = false
				}
			}
			return p.Store.ReplaceSchedules(ctx, tx, items)
		},
		Finish: func(ok bool) {
			if ok {
				p.mu.Lock()
				p.items = items
				clear(p.waiting)
				clear(p.held)
				p.mu.Unlock()
			}
			if locked {
				p.saving.Unlock()
			}
			if ok {
				p.changed()
			}
		},
	}, nil
}
