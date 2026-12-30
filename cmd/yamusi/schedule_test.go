package main

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/config"
	"github.com/ethanpil/yamusi/internal/library/audiotest"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/sim"
	"github.com/ethanpil/yamusi/internal/store"
)

// TestScheduleAcrossRestarts starts a schedule whose time came while yamusi was off, and ends it after another restart.
func TestScheduleAcrossRestarts(t *testing.T) {
	if testing.Short() {
		t.Skip("it takes some seconds")
	}
	if runtime.GOOS != "linux" {
		t.Skip("only Linux has all of 127.0.0.0/8, and linked receivers need different addresses")
	}
	music := t.TempDir()
	path := filepath.Join(music, "one.wav")
	audiotest.File(t, path, silence(time.Minute))
	audiotest.Tag(t, path, map[string]string{"TITLE": "One", "ALBUM": "Numbers"})
	var receivers []*sim.Receiver
	cfg := &config.Config{DataDir: t.TempDir(), MusicDirs: []string{music}, HTTPAddr: fmt.Sprintf("127.0.0.1:%d", freePort(t))}
	for i, fixture := range []string{sim.RXS602, sim.RXA6A} {
		r, err := sim.New(sim.Options{Fixture: fixture, Addr: fmt.Sprintf("127.0.4.%d:0", i+1)})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(r.Close)
		receivers = append(receivers, r)
		cfg.Receivers = append(cfg.Receivers, r.Addr())
	}
	sleeping, awake := receivers[0].DeviceID()+".main", receivers[1].DeviceID()+".main"

	_, base, stop := runApp(t, cfg)
	p := &listener{t, base}
	track := firstTrack(t, base)
	p.wait("the receivers are there", func(s model.State) bool {
		return len(s.Receivers) == 2 && s.Receivers[0].Online && s.Receivers[1].Online
	})
	receivers[1].SetPowerByRemote("main", true)
	stop()

	zone := func(s model.State, id string) model.Zone {
		for _, r := range s.Receivers {
			for _, z := range r.Zones {
				if z.ID == id {
					return z
				}
			}
		}
		return model.Zone{}
	}
	withStore := func(f func(*store.Store)) {
		t.Helper()
		db, err := store.Open(t.Context(), filepath.Join(cfg.DataDir, store.FileName))
		if err != nil {
			t.Fatal(err)
		}
		f(db)
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
	start, volume := time.Now().Add(-time.Minute), 60
	withStore(func(db *store.Store) {
		_, err := db.CreateSchedule(t.Context(), store.Schedule{
			Plan: model.SchedulePlan{
				Name: "Breakfast", Enabled: true, Start: start.Format("15:04"), Length: 60, Volume: &volume, FadeIn: 1, Repeat: model.RepeatAll,
				Weekdays: []model.Weekday{"monday", "tuesday", "wednesday", "thursday", "friday", "saturday", "sunday"},
				Item:     &model.PlayItem{Kind: "album", ID: track.AlbumID}, ZoneIDs: []string{sleeping, awake},
			},
			HandledAt: start.Add(-time.Minute),
		})
		if err != nil {
			t.Fatal(err)
		}
	})

	a, _, stop := runApp(t, cfg)
	id := ""
	p.wait("the volume rises in both zones", func(s model.State) bool {
		one, two := zone(s, sleeping), zone(s, awake)
		id = one.StreamID
		return id != "" && id == two.StreamID && one.Power && slices.Contains([]int{3, 4, 5, 6, 7, 8}, one.Volume) && two.Volume > 2 && two.Volume < 9
	})
	if s := p.state(); len(s.Notices) > 0 || s.Streams[0].Queue.Repeat != model.RepeatAll {
		t.Errorf("notices %+v, streams %+v", s.Notices, s.Streams)
	}
	runs, err := a.store.ScheduleRuns(t.Context())
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs %v and %v", runs, err)
	}
	stop()

	// It is due while yamusi restarts.
	withStore(func(db *store.Store) {
		runs, err := db.ScheduleRuns(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for id, state := range runs {
			var run map[string]any
			if err := json.Unmarshal(state, &run); err != nil {
				t.Fatal(err)
			}
			run["End"] = time.Now()
			if state, err = json.Marshal(run); err != nil {
				t.Fatal(err)
			}
			if err := db.SaveScheduleRun(t.Context(), id, state); err != nil {
				t.Fatal(err)
			}
		}
	})
	a, _, stop = runApp(t, cfg)
	defer stop()
	state := p.wait("the music ended", func(s model.State) bool {
		one, two := zone(s, sleeping), zone(s, awake)
		return !one.Power && two.Power && two.StreamID != id && !slices.ContainsFunc(s.Streams, func(s model.Stream) bool { return s.Owned })
	})
	if len(state.Notices) > 0 {
		t.Errorf("notices %+v", state.Notices)
	}
	time.Sleep(3 * time.Second) // It must not start again.
	if runs, err := a.store.ScheduleRuns(t.Context()); err != nil || len(runs) != 0 || zone(p.state(), sleeping).Power {
		t.Errorf("runs %v and %v", runs, err)
	}
}
