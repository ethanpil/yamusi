package library

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/store"
)

func TestLastDue(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skipf("no time zones here: %v", err)
	}
	const layout = "2006-01-02 15:04"
	tests := []struct{ every, now, want string }{
		{"hourly", "2026-05-06 10:19", "2026-05-06 09:20"},
		{"hourly", "2026-05-06 10:20", "2026-05-06 10:20"},
		{"hourly", "2026-05-06 00:05", "2026-05-05 23:20"},
		{"daily", "2026-05-06 03:19", "2026-05-05 03:20"},
		{"daily", "2026-05-06 03:20", "2026-05-06 03:20"},
		{"daily", "2026-01-01 01:00", "2025-12-31 03:20"},
		{"daily", "2026-03-29 12:00", "2026-03-29 03:20"}, // The clocks jumped from 2 to 3.
		{"weekly", "2026-05-06 12:00", "2026-05-03 03:20"},
		{"weekly", "2026-05-03 03:00", "2026-04-26 03:20"},
		{"weekly", "2026-05-03 04:00", "2026-05-03 03:20"},
		{"monthly", "2026-05-06 12:00", "2026-05-01 03:20"},
		{"monthly", "2026-01-01 03:00", "2025-12-01 03:20"},
	}
	for _, tt := range tests {
		now, err := time.ParseInLocation(layout, tt.now, berlin)
		if err != nil {
			t.Fatal(err)
		}
		got, ok := lastDue(tt.every, now)
		if !ok || got.Format(layout) != tt.want {
			t.Errorf("%s at %s: got %s, want %s", tt.every, tt.now, got.Format(layout), tt.want)
		}
	}
	if _, ok := lastDue("manual", time.Now()); ok {
		t.Error("a manual scan is planned")
	}
}

func TestScanDue(t *testing.T) {
	now := time.Date(2026, 5, 6, 12, 0, 0, 0, time.UTC)
	for name, tt := range map[string]struct {
		every string
		last  time.Time
		want  bool
	}{
		"first start":          {"daily", time.Time{}, true},
		"done this morning":    {"daily", now.Add(-8 * time.Hour), false},
		"missed while off":     {"daily", now.Add(-24 * time.Hour), true},
		"changed to weekly":    {"weekly", now.Add(-24 * time.Hour), false},
		"changed to hourly":    {"hourly", now.Add(-8 * time.Hour), true},
		"by hand only":         {"manual", time.Time{}, false},
		"the clock went wrong": {"daily", now.Add(1000 * time.Hour), true},
	} {
		if got := scanDue(tt.every, tt.last, now); got != tt.want {
			t.Errorf("%s: got %v", name, got)
		}
	}
}

func TestScheduleFollowsClockAndSetting(t *testing.T) {
	b := newBench(t)
	b.add()
	noWatching(b)
	noon := time.Date(2026, 5, 6, 12, 0, 0, 0, time.Local)
	b.setTime(noon)
	b.song("Album/one.wav", "One")
	b.start()
	b.eventually("One") // The first start is due.
	finished := func(at time.Time) {
		t.Helper()
		waitFor(t, func() bool {
			state, err := scanSetting.Get(t.Context(), b.db)
			return err == nil && state.LastScan.Equal(at)
		}, func() any { return b.titles() })
	}
	finished(noon)

	b.song("Album/two.wav", "Two")
	b.setTime(noon.Add(10 * time.Hour))
	time.Sleep(5 * b.tick)
	b.want("One")

	night := noon.Add(16 * time.Hour)
	b.setTime(night)
	b.eventually("One", "Two")
	finished(night)

	b.song("Album/three.wav", "Three")
	set := model.Settings{ScanEvery: "manual"}
	if err := store.GeneralSettings.Set(t.Context(), b.db, set); err != nil {
		t.Fatal(err)
	}
	b.setTime(night.Add(1000 * time.Hour))
	time.Sleep(5 * b.tick)
	b.want("One", "Two")

	set.ScanEvery = "hourly"
	if err := store.GeneralSettings.Set(t.Context(), b.db, set); err != nil {
		t.Fatal(err)
	}
	b.eventually("One", "Three", "Two")
}

// noWatching makes the service behave as on a share.
func noWatching(b *bench) { b.quiet, b.maxQuiet = time.Hour, time.Hour }

func TestReturningShareIsNoticed(t *testing.T) {
	b := newBench(t)
	b.add()
	b.song("Album/one.wav", "One")
	b.scanNow()
	aside := b.music + "-aside"
	rename(t, b.music, aside)
	if err := os.Mkdir(b.music, 0o755); err != nil {
		t.Fatal(err)
	}
	b.scanNow()
	b.want("One?")

	// The last scan was moments ago, so only the check for returned folders can help.
	noWatching(b)
	b.start()
	time.Sleep(5 * b.tick)
	b.want("One?")
	if err := os.Remove(b.music); err != nil {
		t.Fatal(err)
	}
	rename(t, aside, b.music)
	b.eventually("One")
}

func TestReasonAfterARestart(t *testing.T) {
	b := newBench(t)
	b.add()
	b.song("Album/one.wav", "One")
	b.scanNow()
	rename(t, b.music, filepath.Join(filepath.Dir(b.music), "aside"))
	b.scanNow()
	b.restart()
	if got := b.problem(); !strings.Contains(got, b.music) {
		t.Errorf("got %q", got)
	}
}
