package store

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/model"
)

func TestSchedules(t *testing.T) {
	s, c := openTest(t)
	ctx := t.Context()
	volume := 0
	first := Schedule{
		Plan: model.SchedulePlan{
			Name: "Breakfast", Enabled: true, Weekdays: []model.Weekday{"monday"}, Start: "07:00", End: "08:00", Volume: &volume, FadeIn: 5,
			Item: &model.PlayItem{Kind: "station", ID: "1"}, ZoneIDs: []string{"a.main"}, Repeat: model.RepeatAll,
		},
		Label: "Radio", HandledAt: fromMillis(c.now().UnixMilli()), Skip: "2026-12-31",
	}
	var err error
	first, err = s.CreateSchedule(ctx, first)
	must(t, err)
	second, err := s.CreateSchedule(ctx, Schedule{Plan: model.SchedulePlan{Name: "Dinner", SceneID: "x"}, HandledAt: first.HandledAt})
	must(t, err)
	list, err := s.Schedules(ctx)
	must(t, err)
	if !reflect.DeepEqual(list, []Schedule{first, second}) {
		t.Errorf("got  %+v\nwant %+v", list, []Schedule{first, second})
	}

	first.Skip, first.Plan.Name = "", "Early"
	must(t, s.UpdateSchedule(ctx, first))
	must(t, s.DeleteSchedule(ctx, second.ID))
	if err := s.UpdateSchedule(ctx, second); !errors.Is(err, ErrNotFound) {
		t.Errorf("updated a deleted one: %v", err)
	}
	if err := s.DeleteSchedule(ctx, second.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted twice: %v", err)
	}
	must(t, s.Replace(ctx, func(tx *Tx) error { return s.ReplaceSchedules(ctx, tx, []Schedule{second, first}) }))
	list, err = s.Schedules(ctx)
	must(t, err)
	if !reflect.DeepEqual(list, []Schedule{second, first}) {
		t.Errorf("after a restore: %+v", list)
	}
	for range MaxSchedules - 2 {
		_, err := s.CreateSchedule(ctx, second)
		must(t, err)
	}
	if _, err := s.CreateSchedule(ctx, second); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "too many schedules") {
		t.Errorf("no limit: %v", err)
	}
}

func TestScheduleRuns(t *testing.T) {
	s, _ := openTest(t)
	ctx := t.Context()
	must(t, s.SaveScheduleRun(ctx, "x", json.RawMessage(`{"a":1}`)))
	must(t, s.SaveScheduleRun(ctx, "x", json.RawMessage(`{"a":2}`)))
	must(t, s.SaveScheduleRun(ctx, "y", json.RawMessage(`{}`)))
	must(t, s.SaveScheduleRun(ctx, "y", nil))
	runs, err := s.ScheduleRuns(ctx)
	must(t, err)
	if len(runs) != 1 || string(runs["x"]) != `{"a":2}` {
		t.Errorf("got %s", runs)
	}
}

func TestPlayLength(t *testing.T) {
	l := openLibrary(t)
	ctx := t.Context()
	a, b, c := l.threeSongs() // A minute each. Album One has the first two.
	mix := l.playlist("Mix", a, b, a, c)
	entries := l.entries(mix)
	check := func(item model.PlayItem, want time.Duration) {
		t.Helper()
		if got, err := l.PlayLength(ctx, item); err != nil || got != want {
			t.Errorf("%+v: %v and %v, want %v", item, got, err, want)
		}
	}
	album := l.track("X/a.flac").AlbumID
	check(model.PlayItem{Kind: "track", ID: a}, time.Minute)
	check(model.PlayItem{Kind: "album", ID: album}, 2*time.Minute)
	check(model.PlayItem{Kind: "album", ID: album, StartTrackID: b}, time.Minute)
	check(model.PlayItem{Kind: "album", ID: album, StartTrackID: b, Shuffle: true}, 2*time.Minute)
	check(model.PlayItem{Kind: "playlist", ID: PlaylistSongs}, 3*time.Minute)
	check(model.PlayItem{Kind: "playlist", ID: mix}, 4*time.Minute)
	check(model.PlayItem{Kind: "playlist", ID: mix, StartEntryID: entries[2].ID}, 2*time.Minute)
	check(model.PlayItem{Kind: "playlist", ID: mix, StartTrackID: c}, time.Minute)
	l.setMissing(true, a)
	check(model.PlayItem{Kind: "playlist", ID: mix}, 2*time.Minute)
	for _, item := range []model.PlayItem{
		{Kind: "album", ID: "999"}, {Kind: "playlist", ID: "999"}, {Kind: "album", ID: album, StartTrackID: c}, {Kind: "station", ID: "1"},
	} {
		if got, err := l.PlayLength(ctx, item); !errors.Is(err, ErrNotFound) {
			t.Errorf("%+v: %v and %v", item, got, err)
		}
	}
}
