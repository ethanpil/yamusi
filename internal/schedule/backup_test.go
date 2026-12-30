package schedule

import (
	"context"
	"log/slog"
	"testing"

	"github.com/ethanpil/yamusi/internal/backup"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/playlist"
)

func TestBackup(t *testing.T) {
	l := newLab(t, newYork, evening)
	service := func(l *lab) *backup.Service {
		return backup.New(backup.Options{
			Store: l.db, Dir: t.TempDir(), Version: "test", Log: slog.New(slog.DiscardHandler), Parts: []backup.Part{l.Backup()},
			FindSongs: func(_ context.Context, w []playlist.Wanted) ([]string, error) { return make([]string, len(w)), nil },
		})
	}
	first := l.add("Breakfast", nil)
	once := l.add("Party", func(p *model.SchedulePlan) { p.Weekdays, p.Date, p.Start, p.End = nil, "2026-12-31", "20:00", "21:00" })
	dinner := l.scene("Dinner", nil, aMain)
	l.add("Scene", sceneOnly(dinner))
	file, err := service(l).Create(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()

	other := newLab(t, "Europe/Berlin", "2027-01-05 06:00")
	other.add("Mine", func(p *model.SchedulePlan) { p.ZoneIDs = []string{cMain} })
	other.stays = first.Item.ID // A backup can have what nobody could save now.
	if _, err := service(other).Restore(t.Context(), file.File); err != nil {
		t.Fatal(err)
	}
	other.scenes = l.scenes
	for range 2 {
		list, err := other.List(t.Context())
		if err != nil || len(list) != 3 {
			t.Fatalf("got %+v and %v", list, err)
		}
		if list[0].ID != first.ID || list[0].ItemName != "Name of rb-1" || !list[0].Next.Equal(other.clock("2027-01-05 07:00")) || list[2].ID != once.ID || list[2].Enabled {
			t.Errorf("got %+v", list)
		}
		other.restart()
	}
	other.lookAt("2027-01-05 07:00")
	other.wantLog("play rb-1 in b.main", "scene "+dinner)
	other.wantNotices()
	if _, err := other.SetEnabled(t.Context(), first.ID, false); err != nil { // Nothing is locked.
		t.Error(err)
	}
}
