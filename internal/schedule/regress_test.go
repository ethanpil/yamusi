package schedule

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/backup"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/player"
	"github.com/ethanpil/yamusi/internal/playlist"
	"github.com/ethanpil/yamusi/internal/store"
)

// A reason can begin with a letter that takes several bytes.
func TestReasonInEveryScript(t *testing.T) {
	l := newLab(t, newYork, evening)
	l.add("Breakfast", nil)
	l.refuse = fmt.Errorf("play: %w: \u00e9lan doesn't answer", store.ErrInvalid)
	l.lookAt("2026-12-30 07:00")
	l.refuse = fmt.Errorf("play: %w: \u05e1\u05dc\u05d5\u05df doesn't answer", store.ErrInvalid)
	l.lookAt("2026-12-31 07:00")
	l.wantNotices("Breakfast couldn't start. \u00c9lan doesn't answer.", "Breakfast couldn't start. \u05e1\u05dc\u05d5\u05df doesn't answer.")
}

func TestRefusesUnsavedAnnouncements(t *testing.T) {
	l := newLab(t, newYork, evening)
	bell, err := l.db.AddAnnouncement(t.Context(), store.Announcement{File: "x", Duration: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	plan := radioPlan("Bell", func(p *model.SchedulePlan) { p.Item, p.End = &model.PlayItem{Kind: kindAnnouncement, ID: bell.ID}, "" })
	_, err = l.Create(t.Context(), plan)
	wantInvalid(t, err, "this announcement isn't saved. Save it first")
	plan.Enabled = false
	_, err = l.Create(t.Context(), plan)
	wantInvalid(t, err, "this announcement isn't saved")
	other := l.add("Breakfast", nil)
	_, err = l.Update(t.Context(), other.ID, plan)
	wantInvalid(t, err, "this announcement isn't saved")
	if err := l.db.RenameAnnouncement(t.Context(), bell.ID, "Bell"); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Create(t.Context(), plan); err != nil {
		t.Error(err)
	}
}

// failOn makes a change of the database fail until undo is called.
func (l *lab) failOn(name, change string) (undo func()) {
	l.t.Helper()
	db, err := sql.Open("sqlite", "file:"+l.path)
	if err != nil {
		l.t.Fatal(err)
	}
	exec := func(query string) {
		l.t.Helper()
		if _, err := db.ExecContext(l.t.Context(), query); err != nil {
			l.t.Fatal(err)
		}
	}
	exec("CREATE TRIGGER " + name + " BEFORE " + change + " BEGIN SELECT RAISE(ABORT, 'broken'); END")
	return func() {
		l.t.Helper()
		exec("DROP TRIGGER " + name)
		if err := db.Close(); err != nil {
			l.t.Error(err)
		}
	}
}

// A start whose time can't be saved is tried again, and leaves nothing that a restart would take for another one.
func TestStartThatCannotBeNoted(t *testing.T) {
	l := newLab(t, newYork, evening)
	l.add("Breakfast", nil)
	saved := func() int {
		t.Helper()
		runs, err := l.db.ScheduleRuns(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return len(runs)
	}
	fixed := l.failOn("a", "UPDATE ON schedules")
	l.lookAt("2026-12-30 07:00")
	fixed()
	l.wantLog()
	if n := saved(); n != 0 {
		t.Errorf("%d attempts are left", n)
	}

	// Now the attempt can't be deleted either.
	fixed = l.failOn("a", "UPDATE ON schedules")
	alsoFixed := l.failOn("b", "DELETE ON schedule_runs")
	l.lookAt("2026-12-30 07:01")
	fixed()
	alsoFixed()
	l.wantLog()
	l.lookAt("2026-12-30 07:02")
	l.wantLog("play rb-1 in b.main")
	if n := saved(); n != 1 {
		t.Errorf("%d runs are saved", n)
	}
	l.restart()
	l.lookAt("2026-12-30 07:03")
	l.wantLog()
	l.wantRuns(1)
}

// TestDeletedDuringStart deletes a schedule at the moment when it is due.
func TestDeletedDuringStart(t *testing.T) {
	l := newLab(t, newYork, evening)
	one := l.add("Breakfast", nil)
	l.change(func() { l.at = l.clock("2026-12-30 07:00") })
	due := l.due(t.Context())
	state, _ := l.state(t.Context())
	if err := l.Delete(t.Context(), one.ID); err != nil || len(due) != 1 {
		t.Fatal(due, err)
	}
	l.startDue(t.Context(), due[0], newSnapshot(state), map[string]bool{})
	l.jobs.Wait()
	l.wantLog()
	l.wantRuns(0)
}

// What somebody starts during a fade-in is as loud as the music would have been in the end.
func TestSomethingElseDuringAFadeIn(t *testing.T) {
	volume, louder := 40, 60
	setUp := func(t *testing.T, item *model.PlayItem) *lab {
		l := newLab(t, newYork, evening)
		l.add("Wake up", func(p *model.SchedulePlan) {
			p.Volume, p.FadeIn, p.ZoneIDs = &volume, 10, []string{aMain, bMain}
			if item != nil {
				p.Item = item
			}
		})
		l.lookAt("2026-12-30 07:00")
		l.pass(2*time.Minute, 2*time.Second)
		l.wantZone(aMain, true, 8)
		return l
	}
	choose := func(l *lab, volumes map[string]int) {
		l.t.Helper()
		_, err := l.Play(l.t.Context(), player.PlayRequest{
			ZoneIDs: []string{aMain}, Item: model.PlayItem{Kind: "album", ID: "1"}, Volumes: volumes,
		})
		if err != nil {
			l.t.Fatal(err)
		}
		l.pass(6*time.Second, 2*time.Second)
	}
	for name, item := range map[string]*model.PlayItem{"music": nil, "an input": {Kind: kindInput, ID: "a.hdmi1"}} {
		t.Run("instead of "+name, func(t *testing.T) {
			l := setUp(t, item)
			choose(l, nil)
			l.wantZone(aMain, true, 40)
			l.wantZone(bMain, true, 8)
			l.change(func() { l.zones[aMain].Volume = 14 })
			l.pass(9*time.Minute, 2*time.Second)
			l.wantZone(aMain, true, 14)
			l.wantZone(bMain, true, 40)
		})
	}
	t.Run("with a volume of its own", func(t *testing.T) {
		l := setUp(t, nil)
		choose(l, map[string]int{aMain: 12})
		l.pass(9*time.Minute, 2*time.Second)
		l.wantZone(aMain, true, 12)
	})
	t.Run("after somebody changed the volume", func(t *testing.T) {
		l := setUp(t, nil)
		l.change(func() { l.zones[aMain].Volume = 4 })
		l.pass(6*time.Second, 2*time.Second)
		choose(l, nil)
		l.wantZone(aMain, true, 4)
	})
	for name, tt := range map[string]struct {
		change func(*model.SchedulePlan)
		want   int
	}{
		"another schedule":                  {func(*model.SchedulePlan) {}, 40},
		"another schedule that fades in":    {func(p *model.SchedulePlan) { p.FadeIn = 1 }, 40},
		"another schedule with its own one": {func(p *model.SchedulePlan) { p.Volume = &louder }, 60},
	} {
		t.Run(name, func(t *testing.T) {
			l := setUp(t, nil)
			other := radioPlan("Work", func(p *model.SchedulePlan) {
				p.Enabled, p.ZoneIDs = false, []string{aMain}
				tt.change(p)
			})
			one, err := l.Create(t.Context(), other)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := l.RunNow(t.Context(), one.ID, resolveAuto); err != nil {
				t.Fatal(err)
			}
			l.pass(2*time.Minute, 2*time.Second)
			l.wantZone(aMain, true, tt.want)
		})
	}
}

// slowPart is a part with slow steps.
type slowPart struct {
	step func(name string)
	// prepare and apply are the errors of these steps.
	prepare, apply error
}

func (slowPart) Name() string { return "slow" }

func (p slowPart) Export(_ context.Context, out backup.Out) error {
	p.step("copy")
	return out.JSON(1)
}

func (p slowPart) Prepare(context.Context, backup.In) (backup.Restore, error) {
	return backup.Restore{Apply: func(context.Context, *store.Tx) error { return p.apply }, Last: func() { p.step("last") }}, p.prepare
}

// The clock goes on during the slow steps of a restore: schedules start and end.
func TestRestoreDoesNotStopTheClock(t *testing.T) {
	l := newLab(t, newYork, evening)
	one := l.add("Breakfast", nil)
	var steps []string
	part := slowPart{step: func(name string) { steps = append(steps, name) }}
	service := backup.New(backup.Options{
		Store: l.db, Dir: t.TempDir(), Version: "test", Log: slog.New(slog.DiscardHandler),
		FindSongs: func(_ context.Context, w []playlist.Wanted) ([]string, error) { return make([]string, len(w)), nil },
		Parts:     []backup.Part{l.Backup(), &part},
	})
	file, err := service.Create(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	steps = nil
	part.step = func(name string) {
		steps = append(steps, name)
		if !l.saving.TryLock() {
			t.Errorf("the clock stands still during %q", name)
			return
		}
		l.saving.Unlock()
		if name == "copy" {
			l.lookAt("2026-12-30 07:00")
			l.wantLog("play rb-1 in b.main")
			return
		}
		l.lookAt("2026-12-30 08:00")
		l.wantLog("stop b.main off=true")
	}
	if _, err := service.Restore(t.Context(), file.File); err != nil {
		t.Fatal(err)
	}
	if len(steps) != 2 {
		t.Errorf("steps %q", steps)
	}

	// A restore that fails leaves nothing locked, wherever it stops.
	part.step = func(string) {}
	broken := errors.New("broken")
	for _, fail := range []*error{&part.prepare, &part.apply} {
		*fail = broken
		if _, err := service.Restore(t.Context(), file.File); !errors.Is(err, broken) {
			t.Errorf("got %v", err)
		}
		*fail = nil
		if _, err := l.SetEnabled(t.Context(), one.ID, false); err != nil {
			t.Error(err)
		}
	}
}

// A restore or a person can change a schedule at the moment when it is due. What was planned before doesn't count anymore.
func TestChangedDuringStart(t *testing.T) {
	for name, tt := range map[string]struct {
		change func(l *lab, id string, plan model.SchedulePlan) error
		log    []string
	}{
		"restored with another date": {func(l *lab, id string, plan model.SchedulePlan) error {
			plan.Date = "2026-12-31"
			restore, err := l.Backup().Prepare(l.t.Context(), oneSchedule{plan: savedSchedule{ID: id, Plan: plan}})
			if err != nil {
				return err
			}
			restore.Begin()
			err = l.db.Replace(l.t.Context(), func(tx *store.Tx) error { return restore.Apply(l.t.Context(), tx) })
			restore.Finish(err == nil)
			return err
		}, nil},
		"another date": {func(l *lab, id string, plan model.SchedulePlan) error {
			plan.Date = "2026-12-31"
			_, err := l.Update(l.t.Context(), id, plan)
			return err
		}, nil},
		"another zone": {func(l *lab, id string, plan model.SchedulePlan) error {
			plan.ZoneIDs = []string{cMain}
			_, err := l.Update(l.t.Context(), id, plan)
			return err
		}, []string{"play rb-1 in c.main"}},
	} {
		t.Run(name, func(t *testing.T) {
			l := newLab(t, newYork, evening)
			one := l.add("Breakfast", func(p *model.SchedulePlan) {
				if tt.log == nil {
					p.Weekdays, p.Date = nil, "2026-12-30"
				}
			})
			l.change(func() { l.at = l.clock("2026-12-30 07:00") })
			due := l.due(t.Context())
			state, _ := l.state(t.Context())
			if len(due) != 1 {
				t.Fatal(due)
			}
			if err := tt.change(l, one.ID, one.SchedulePlan); err != nil {
				t.Fatal(err)
			}
			l.startDue(t.Context(), due[0], newSnapshot(state), map[string]bool{})
			l.jobs.Wait()
			l.wantLog()
			l.lookAt("2026-12-30 07:00")
			l.wantLog(tt.log...)
			l.lookAt("2026-12-30 08:00")
			l.change(func() { l.log = nil })
			l.lookAt("2026-12-31 07:00")
			if tt.log == nil {
				l.wantLog("play rb-1 in b.main")
			}
		})
	}
}

// oneSchedule is a backup with a schedule that needs nothing else.
type oneSchedule struct {
	backup.In
	plan savedSchedule
}

func (o oneSchedule) JSON(to any) error {
	*to.(*[]savedSchedule) = []savedSchedule{o.plan}
	return nil
}
