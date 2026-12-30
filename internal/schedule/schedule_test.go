package schedule

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/player"
	"github.com/ethanpil/yamusi/internal/store"
)

// 2026-12-30 is a Wednesday.
const (
	newYork = "America/New_York"
	evening = "2026-12-29 20:00"
)

func TestStartAndEnd(t *testing.T) {
	l := newLab(t, newYork, evening)
	volume := 20
	one := l.add("Breakfast", func(p *model.SchedulePlan) { p.Volume, p.ZoneIDs = &volume, []string{aMain, bMain} })
	if want := l.clock("2026-12-30 07:00"); one.Next == nil || !one.Next.Equal(want) || !one.NextEnd.Equal(want.Add(time.Hour)) {
		t.Errorf("next is %v until %v", one.Next, one.NextEnd)
	}
	l.change(func() { l.zones[bMain].Power, l.zones[bMain].Muted = true, true })
	l.lookAt("2026-12-30 06:59")
	l.wantLog()
	l.lookAt("2026-12-30 07:00")
	l.wantLog("play rb-1 in a.main b.main")
	l.wantRuns(1)
	l.wantZone(aMain, true, 20)
	if z, _ := l.Zone(bMain); z.Muted {
		t.Error("it is still muted")
	}
	if one, _ = l.Get(t.Context(), one.ID); !one.Running || !one.EndsAt.Equal(l.clock("2026-12-30 08:00")) || !one.Next.Equal(l.clock("2026-12-31 07:00")) {
		t.Errorf("got %+v", one)
	}
	l.restart()
	l.lookAt("2026-12-30 07:59")
	l.wantLog()
	l.lookAt("2026-12-30 08:00")
	l.wantLog("stop b.main a.main off=false", "stop a.main off=true")
	l.wantZone(bMain, true, 20)
	l.wantRuns(0)
	l.lookAt("2026-12-30 08:05")
	l.wantLog()
	l.wantNotices()
}

func TestMissed(t *testing.T) {
	l := newLab(t, newYork, evening)
	daily := l.add("Breakfast", nil)
	once := l.add("Party", func(p *model.SchedulePlan) {
		p.Weekdays, p.Date, p.Start, p.End, p.ZoneIDs = nil, "2026-12-31", "20:00", "21:00", []string{cMain}
	})
	l.lookAt("2026-12-30 07:05") // Five minutes are fine.
	l.wantLog("play rb-1 in b.main")
	l.lookAt("2026-12-30 08:00")
	l.wantLog("stop b.main off=true")
	l.restart()
	l.lookAt("2027-01-02 07:06")
	l.wantLog()
	l.wantNotices("Yamusi missed Breakfast 3 times, last on Saturday, January 2, at 7:00 AM.", "Yamusi missed Party on Thursday, December 31, at 8:00 PM.")
	if once, _ = l.Get(t.Context(), once.ID); once.Enabled || once.Next != nil {
		t.Errorf("it is still on: %+v", once)
	}
	if daily, _ = l.Get(t.Context(), daily.ID); !daily.Next.Equal(l.clock("2027-01-03 07:00")) {
		t.Errorf("next is %v", daily.Next)
	}
	l.lookAt("2027-01-02 07:07")
	l.wantNotices()
	_, err := l.SetEnabled(t.Context(), once.ID, true)
	wantInvalid(t, err, "this time has passed")
}

func TestShortOneIsMissedAfterItsEnd(t *testing.T) {
	l := newLab(t, newYork, evening)
	l.add("Bell", func(p *model.SchedulePlan) { p.End = "07:02" })
	l.lookAt("2026-12-30 07:03")
	l.wantLog()
	l.wantNotices("Yamusi missed Bell on Wednesday, December 30, at 7:00 AM.")
}

func TestOneTimeStart(t *testing.T) {
	l := newLab(t, newYork, evening)
	once := l.add("Party", func(p *model.SchedulePlan) { p.Weekdays, p.Date, p.Start, p.End = nil, "2026-12-31", "23:30", "00:30" })
	l.lookAt("2026-12-31 23:30")
	l.wantLog("play rb-1 in b.main")
	if once, _ = l.Get(t.Context(), once.ID); once.Enabled || !once.Running {
		t.Errorf("got %+v", once)
	}
	l.lookAt("2027-01-01 00:30")
	l.wantLog("stop b.main off=true")
}

// TestRestartDuringStart stops yamusi before the music plays, so the next start of the program tries again.
func TestRestartDuringStart(t *testing.T) {
	l := newLab(t, newYork, evening)
	daily := l.add("Breakfast", nil)
	once := l.add("Party", func(p *model.SchedulePlan) {
		p.Weekdays, p.Date, p.End, p.ZoneIDs = nil, "2026-12-30", "09:00", []string{cMain}
	})
	l.refuse = context.Canceled
	l.lookAt("2026-12-30 07:00")
	l.refuse = nil
	l.wantLog()
	l.wantNotices()
	l.restart()
	l.lookAt("2026-12-30 07:01")
	for _, id := range []string{daily.ID, once.ID} {
		if one, err := l.Get(t.Context(), id); err != nil || !one.Running {
			t.Errorf("got %+v and %v", one, err)
		}
	}
}

// TestCrashDuringStart ends the program without a word after it turned on a zone, and before the music played.
func TestCrashDuringStart(t *testing.T) {
	l := newLab(t, newYork, evening)
	l.add("Breakfast", func(p *model.SchedulePlan) { p.FadeIn = 1 })
	l.refuse = context.Canceled
	l.lookAt("2026-12-30 07:00")
	l.refuse = nil
	l.change(func() { l.zones[bMain].Power, l.zones[bMain].Volume = true, 0 })
	l.restart()
	l.lookAt("2026-12-30 07:01")
	l.wantRuns(1)
	l.pass(2*time.Minute, 10*time.Second)
	l.wantZone(bMain, true, 30)
	l.lookAt("2026-12-30 08:00")
	l.wantLog("play rb-1 in b.main", "stop b.main off=true")
	l.wantRuns(0)

	// An attempt that is too old is only reported, and doesn't count for the next day.
	l.refuse = context.Canceled
	l.lookAt("2026-12-31 07:00")
	l.refuse = nil
	l.restart()
	l.lookAt("2026-12-31 07:30")
	l.wantRuns(0)
	l.wantNotices("Yamusi missed Breakfast on Thursday, December 31, at 7:00 AM.")
	l.change(func() { l.zones[bMain].Power, l.zones[bMain].Volume = true, 50 })
	l.lookAt("2027-01-01 07:00")
	l.pass(2*time.Minute, 10*time.Second)
	l.wantZone(bMain, true, 50)
	l.lookAt("2027-01-01 08:00")
	l.wantLog("play rb-1 in b.main", "stop b.main off=false")
}

func TestSkip(t *testing.T) {
	l := newLab(t, newYork, evening)
	one := l.add("Breakfast", nil)
	one, err := l.SetSkip(t.Context(), one.ID, true)
	if err != nil || !one.Skipped.Equal(l.clock("2026-12-30 07:00")) || !one.Next.Equal(l.clock("2026-12-31 07:00")) {
		t.Fatalf("got %+v and %v", one, err)
	}
	l.restart()
	l.lookAt("2026-12-30 07:00")
	l.wantLog()
	l.wantNotices()
	if one, _ = l.Get(t.Context(), one.ID); one.Skipped != nil {
		t.Error("the next one is skipped, too")
	}
	l.lookAt("2026-12-31 07:00")
	l.wantLog("play rb-1 in b.main")
	if _, err := l.SetSkip(t.Context(), one.ID, true); err != nil {
		t.Fatal(err)
	}
	if one, err = l.SetSkip(t.Context(), one.ID, false); err != nil || one.Skipped != nil || !one.Next.Equal(l.clock("2027-01-01 07:00")) {
		t.Errorf("got %+v and %v", one, err)
	}
	if _, err := l.SetEnabled(t.Context(), one.ID, false); err != nil {
		t.Fatal(err)
	}
	_, err = l.SetSkip(t.Context(), one.ID, true)
	wantInvalid(t, err, "turn on this schedule first")
}

func TestRunNow(t *testing.T) {
	l := newLab(t, newYork, evening)
	one := l.add("Breakfast", func(p *model.SchedulePlan) { p.Enabled = false })
	if _, err := l.RunNow(t.Context(), one.ID, ""); err != nil {
		t.Fatal(err)
	}
	l.wantLog("play rb-1 in b.main")
	if one, _ = l.Get(t.Context(), one.ID); !one.Running || !one.EndsAt.Equal(l.clock("2026-12-29 21:00")) || one.Next != nil {
		t.Errorf("got %+v", one)
	}
	if err := l.Delete(t.Context(), one.ID); err != nil { // The run ends all the same.
		t.Fatal(err)
	}
	l.lookAt("2026-12-29 21:00")
	l.wantLog("stop b.main off=true")
	if _, err := l.RunNow(t.Context(), one.ID, ""); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("got %v", err)
	}
}

func TestPeopleWin(t *testing.T) {
	for _, tt := range []struct {
		name   string
		change func(*lab)
		want   []string
	}{
		{"nobody does anything", func(*lab) {}, []string{"stop a.main b.main off=true"}},
		{"turned off and on again", func(l *lab) {
			l.zones[aMain].Power = false
			l.mu.Unlock()
			l.lookAt("2026-12-30 07:20")
			l.mu.Lock()
			l.zones[aMain].Power = true
		}, []string{"stop b.main off=true"}},
		{"plays something else", func(l *lab) {
			l.streams["other"] = &music{end: make(chan struct{})}
			l.zones[aMain].StreamID = "other"
		}, []string{"stop b.main off=true"}},
		{"watches TV", func(l *lab) { l.zones[aMain].Input, l.zones[aMain].StreamID = "hdmi1", "" }, []string{"stop b.main off=true"}},
		{"stopped the music", func(l *lab) { l.zones[aMain].StreamID, l.zones[bMain].StreamID = "", "" }, []string{"stop a.main b.main off=true"}},
		{"unplugged", func(l *lab) { l.offline["a"] = true }, []string{"stop b.main off=true"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			l := newLab(t, newYork, evening)
			l.add("Breakfast", func(p *model.SchedulePlan) { p.ZoneIDs = []string{aMain, bMain} })
			l.lookAt("2026-12-30 07:00")
			l.lookAt("2026-12-30 07:10")
			l.wantLog("play rb-1 in a.main b.main")
			l.change(func() { tt.change(l) })
			l.lookAt("2026-12-30 07:30")
			l.lookAt("2026-12-30 08:00")
			l.wantLog(tt.want...)
			l.wantNotices()
		})
	}
}

// TestUndo checks that a zone that gets the music back after an undo is the schedule's again.
func TestUndo(t *testing.T) {
	l := newLab(t, newYork, evening)
	l.add("Breakfast", nil)
	l.lookAt("2026-12-30 07:00")
	l.change(func() {
		l.streams["other"] = &music{end: make(chan struct{})}
		l.zones[bMain].StreamID = "other"
	})
	l.lookAt("2026-12-30 07:30")
	l.change(func() { l.zones[bMain].StreamID = "stream1" })
	l.lookAt("2026-12-30 07:31")
	l.wantLog("play rb-1 in b.main")
	l.lookAt("2026-12-30 08:00")
	l.wantLog("stop b.main off=true")
}

func TestEndWaitsForAnAnnouncement(t *testing.T) {
	l := newLab(t, newYork, evening)
	l.add("Breakfast", nil)
	l.lookAt("2026-12-30 07:00")
	l.lookAt("2026-12-30 07:59")
	l.change(func() {
		l.streams["dinner"] = &music{kind: kindAnnouncement, end: make(chan struct{})}
		l.zones[bMain].StreamID = "dinner"
	})
	l.wantLog("play rb-1 in b.main")
	l.lookAt("2026-12-30 08:00")
	l.wantLog()
	l.change(func() {
		delete(l.streams, "dinner")
		l.zones[bMain].StreamID = "stream1"
	})
	l.pass(10*time.Second, 10*time.Second)
	l.wantLog("stop b.main off=true")
}

func TestInputs(t *testing.T) {
	l := newLab(t, newYork, evening)
	l.add("News", func(p *model.SchedulePlan) {
		p.Item, p.ZoneIDs = &model.PlayItem{Kind: kindInput, ID: "c.hdmi1"}, []string{cMain, cTV}
	})
	l.change(func() { l.zones[cTV].Power = true })
	l.lookAt("2026-12-30 07:00")
	l.wantLog("play c.hdmi1 in c.main c.tv")
	l.lookAt("2026-12-30 08:00")
	l.wantLog("stop c.main off=true") // Only turning off cTV would silence it, but the schedule didn't turn it on.
	l.wantRuns(0)
}

// TestSourcesInZonesThatWereOn stops what can stop without turning off the zone.
func TestSourcesInZonesThatWereOn(t *testing.T) {
	for input, want := range map[string][]string{"net_radio": {"stop b.main off=false"}, "hdmi1": nil} {
		l := newLab(t, newYork, evening)
		l.zones[bMain].Power = true
		l.zones[bMain].Inputs = []model.Input{{ID: "net_radio", Network: true}, {ID: "hdmi1"}}
		l.add("Morning", func(p *model.SchedulePlan) { p.Item = &model.PlayItem{Kind: kindInput, ID: "b." + input} })
		l.slow = true
		l.lookAt("2026-12-30 07:00")
		l.wantRuns(1)
		l.change(func() { l.zones[bMain].StreamID = "b." + input })
		l.lookAt("2026-12-30 07:01")
		l.wantLog("play b." + input + " in b.main")
		l.lookAt("2026-12-30 08:00")
		l.wantLog(want...)
	}
}

// A zone can report its old source for a moment, also if the schedule started late.
func TestOldSourceAfterALateStart(t *testing.T) {
	l := newLab(t, newYork, evening)
	l.add("News", func(p *model.SchedulePlan) { p.Item = &model.PlayItem{Kind: kindInput, ID: "b.hdmi1"} })
	l.slow = true
	l.lookAt("2026-12-30 07:04") // Yamusi didn't run at 7.
	l.change(func() { l.zones[bMain].StreamID = "b.hdmi2" })
	l.pass(4*time.Second, 2*time.Second)
	l.wantRuns(1)
	l.change(func() { l.zones[bMain].StreamID = "b.hdmi1" })
	l.lookAt("2026-12-30 08:00")
	l.wantLog("play b.hdmi1 in b.main", "stop b.main off=true")
	l.wantRuns(0)
}

func TestMusicThatEndsByItself(t *testing.T) {
	l := newLab(t, newYork, evening)
	l.add("Breakfast", func(p *model.SchedulePlan) { p.ZoneIDs = []string{aMain, bMain} })
	l.change(func() { l.zones[aMain].Power = true })
	l.lookAt("2026-12-30 07:00")
	l.wantLog("play rb-1 in a.main b.main")
	l.ends("stream1", nil)
	l.lookAt("2026-12-30 07:20")
	l.wantLog("stop b.main off=true")
	l.wantRuns(0)
}

// TestStoppedWithoutEnd checks that a schedule without an end lets go of its zones after somebody stopped the music.
func TestStoppedWithoutEnd(t *testing.T) {
	l := newLab(t, newYork, evening)
	one := l.add("Breakfast", nil)
	l.lookAt("2026-12-30 07:00")
	l.change(func() { // Like an album.
		l.runs[0].End, l.runs[0].Expected = time.Time{}, l.at.Add(time.Hour)
	})
	l.lookAt("2026-12-30 07:01")
	l.wantLog("play rb-1 in b.main")
	l.ends("stream1", player.ErrSuperseded)
	l.lookAt("2026-12-30 07:10")
	l.wantRuns(1)
	l.pass(2*time.Minute, 10*time.Second)
	l.wantRuns(0)
	l.wantLog()
	if one, _ = l.Get(t.Context(), one.ID); one.Running {
		t.Error("it still runs")
	}
}

func TestFadeIn(t *testing.T) {
	volume := 40
	setUp := func(t *testing.T) *lab {
		l := newLab(t, newYork, evening)
		l.add("Wake up", func(p *model.SchedulePlan) { p.Volume, p.FadeIn, p.ZoneIDs = &volume, 10, []string{aMain, bMain} })
		l.zones[aMain].Muted = true // As someone left it in the evening.
		l.lookAt("2026-12-30 07:00")
		l.wantZone(aMain, true, 0)
		l.pass(5*time.Minute, 2*time.Second)
		l.wantZone(aMain, true, 20)
		return l
	}
	t.Run("to the end", func(t *testing.T) {
		l := setUp(t)
		l.restart()
		l.pass(6*time.Minute, 2*time.Second)
		l.wantZone(aMain, true, 40)
		l.change(func() { l.zones[aMain].Volume = 10 })
		l.pass(time.Minute, 2*time.Second)
		l.wantZone(aMain, true, 10)
	})
	t.Run("somebody changes one zone", func(t *testing.T) {
		l := setUp(t)
		l.change(func() { l.zones[aMain].Volume = 12 })
		l.pass(6*time.Minute, 2*time.Second)
		l.wantZone(aMain, true, 12)
		l.wantZone(bMain, true, 40)
	})
	t.Run("somebody mutes a zone", func(t *testing.T) {
		l := setUp(t)
		l.change(func() { l.zones[aMain].Muted = true })
		l.pass(10*time.Second, 2*time.Second)
		l.change(func() { l.zones[aMain].Muted = false })
		l.pass(6*time.Minute, 2*time.Second)
		l.wantZone(aMain, true, 20)
	})
	t.Run("to the volume that a zone has", func(t *testing.T) {
		l := newLab(t, newYork, evening)
		l.add("Wake up", func(p *model.SchedulePlan) { p.FadeIn = 1 })
		l.lookAt("2026-12-30 07:00")
		l.wantZone(bMain, true, 0)
		l.pass(2*time.Minute, 2*time.Second)
		l.wantZone(bMain, true, 30)
	})
	t.Run("a zone joins late", func(t *testing.T) {
		l := newLab(t, newYork, evening)
		l.late = []string{aMain}
		l.add("Wake up", func(p *model.SchedulePlan) { p.Volume, p.ZoneIDs = &volume, []string{aMain, bMain} })
		l.lookAt("2026-12-30 07:00")
		l.wantZone(aMain, false, 30)
		l.change(func() { l.zones[aMain].Power, l.zones[aMain].StreamID = true, "stream1" })
		l.lookAt("2026-12-30 07:01")
		l.wantZone(aMain, true, 40)
		l.wantLog("play rb-1 in a.main b.main")
		l.lookAt("2026-12-30 08:00")
		l.wantLog("stop a.main b.main off=true")
	})
}

func TestReceiversThatAreAway(t *testing.T) {
	both := func(p *model.SchedulePlan) { p.ZoneIDs = []string{aMain, bMain} }
	t.Run("one comes back", func(t *testing.T) {
		l := newLab(t, newYork, evening)
		l.add("Breakfast", both)
		l.offline["a"] = true
		l.lookAt("2026-12-30 07:00")
		l.wantLog()
		l.change(func() { l.offline["a"] = false })
		l.pass(2*time.Second, 2*time.Second)
		l.wantLog("play rb-1 in a.main b.main")
	})
	t.Run("one stays away", func(t *testing.T) {
		l := newLab(t, newYork, evening)
		l.add("Breakfast", both)
		l.offline["a"] = true
		l.lookAt("2026-12-30 07:00")
		l.pass(58*time.Second, 2*time.Second)
		l.wantLog()
		l.pass(2*time.Second, 2*time.Second)
		l.wantLog("play rb-1 in a.main b.main")
		l.wantNotices("Breakfast: Zone a.main doesn't answer.")
	})
	t.Run("all stay away", func(t *testing.T) {
		l := newLab(t, newYork, evening)
		l.add("Breakfast", nil)
		l.offline["b"] = true
		l.lookAt("2026-12-30 07:00")
		l.pass(6*time.Minute, 10*time.Second)
		l.wantLog()
		l.wantNotices("Breakfast couldn't start. Check the power and network of its zones.")
	})
}

func TestHebrewNamesInSentences(t *testing.T) {
	l := newLab(t, newYork, evening)
	l.add("בוקר 7", nil)
	_, err := l.Create(t.Context(), radioPlan("Second", nil))
	wantInvalid(t, err, "this overlaps with \u2068בוקר 7\u2069. Choose")
	l.refuse = invalid("être doesn't answer")
	l.lookAt("2026-12-30 07:00")
	l.wantNotices("\u2068בוקר 7\u2069 couldn't start. Être doesn't answer.")
}

func TestProblems(t *testing.T) {
	l := newLab(t, newYork, evening)
	l.add("Breakfast", nil)
	l.refuse = invalid("this station doesn't answer")
	l.lookAt("2026-12-30 07:00")
	l.wantNotices("Breakfast couldn't start. This station doesn't answer.")
	l.wantRuns(0)
	l.pass(time.Minute, 10*time.Second)
	l.wantNotices()

	l.change(func() { l.refuse = nil })
	l.lookAt("2026-12-31 07:00")
	l.change(func() { l.refuse = errors.New("broken") })
	l.lookAt("2026-12-31 08:00")
	l.wantNotices()
	l.pass(31*time.Minute, 30*time.Second)
	l.wantNotices("Breakfast couldn't end on time. Check its zones.")
	l.wantRuns(0)
}

func TestRemovedReceiver(t *testing.T) {
	l := newLab(t, newYork, evening)
	one := l.add("Breakfast", func(p *model.SchedulePlan) { p.ZoneIDs = []string{aMain, bMain} })
	l.change(func() { delete(l.zones, aMain) })
	l.lookAt("2026-12-30 07:00")
	l.wantLog("play rb-1 in b.main")
	l.wantNotices()
	if _, err := l.Update(t.Context(), one.ID, one.SchedulePlan); err != nil { // The receiver can come back.
		t.Error(err)
	}
	l.lookAt("2026-12-30 08:00")
	l.wantLog("stop b.main off=true")
	l.change(func() { delete(l.zones, bMain) })
	l.lookAt("2026-12-31 07:00")
	l.wantNotices("Breakfast couldn't start. Its zones were deleted. Choose others.")
}

func TestEndAfterDowntime(t *testing.T) {
	l := newLab(t, newYork, evening)
	l.add("Breakfast", nil)
	l.lookAt("2026-12-30 07:00")
	l.wantLog("play rb-1 in b.main")
	l.restart()
	l.lookAt("2026-12-30 08:20")
	l.wantLog("stop b.main off=true")
	l.lookAt("2026-12-31 07:00")
	l.wantLog("play rb-1 in b.main")
	l.restart()
	l.lookAt("2026-12-31 12:00") // Hours later, people know better.
	l.wantLog()
	l.wantNotices("Breakfast couldn't end on time. Check its zones.")
}

// TestEndWaitsForReceivers is about the first moments after a restart, and about receivers without power.
func TestEndWaitsForReceivers(t *testing.T) {
	l := newLab(t, newYork, evening)
	l.add("Breakfast", func(p *model.SchedulePlan) { p.ZoneIDs = []string{aMain, bMain} })
	l.lookAt("2026-12-30 07:00")
	l.restart()
	l.change(func() { l.offline["a"], l.offline["b"] = true, true })
	l.lookAt("2026-12-30 08:00")
	l.change(func() { l.offline["a"] = false })
	l.pass(2*time.Second, 2*time.Second)
	l.wantLog("play rb-1 in a.main b.main", "stop a.main off=true")
	l.wantRuns(1)
	l.change(func() { l.offline["b"] = false })
	l.pass(2*time.Second, 2*time.Second)
	l.wantLog("stop b.main off=true")
	l.wantRuns(0)
}

func TestOneAfterTheOther(t *testing.T) {
	l := newLab(t, newYork, evening)
	l.add("Breakfast", func(p *model.SchedulePlan) { p.ZoneIDs = []string{aMain, bMain} })
	l.add("Work", func(p *model.SchedulePlan) { p.Start, p.End = "08:00", "09:00" })
	l.lookAt("2026-12-30 07:00")
	l.wantLog("play rb-1 in a.main b.main")
	l.lookAt("2026-12-30 08:00")
	l.wantLog("play rb-1 in b.main", "stop a.main off=true") // bMain doesn't turn off in between.
	l.wantNotices()
	l.lookAt("2026-12-30 09:00")
	l.wantLog("stop b.main off=true") // It is still on only because of schedules.
}

// TestCollision is about music that got longer since the schedules were saved.
func TestCollision(t *testing.T) {
	l := newLab(t, newYork, evening)
	l.add("Album", nil)
	l.add("Work", func(p *model.SchedulePlan) { p.Start, p.End = "08:00", "09:00" })
	l.lookAt("2026-12-30 07:00")
	l.change(func() { l.runs[0].End, l.runs[0].Expected = time.Time{}, l.at.Add(2*time.Hour) })
	l.wantLog("play rb-1 in b.main")
	l.lookAt("2026-12-30 08:00")
	l.wantLog("play rb-1 in b.main")
	l.wantNotices("Work ended Album early. Choose an end time for it.")
	l.wantRuns(1)
}

func TestAnnouncementsAndScenes(t *testing.T) {
	l := newLab(t, newYork, evening)
	bell, err := l.db.AddAnnouncement(t.Context(), store.Announcement{Name: "Dinner", File: "x", Duration: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	volume := 5
	l.add("Bell", func(p *model.SchedulePlan) { // It has no end and no volume, and may overlap.
		p.Item, p.End, p.Volume, p.FadeIn = &model.PlayItem{Kind: kindAnnouncement, ID: bell.ID}, "07:10", &volume, 3
	})
	l.add("Breakfast", nil)
	l.lookAt("2026-12-30 07:00")
	l.wantLog("play rb-1 in b.main", "announce "+bell.ID+" in b.main")
	if err := l.db.DeleteAnnouncement(t.Context(), bell.ID); err != nil {
		t.Fatal(err)
	}
	list, err := l.List(t.Context())
	if i := slices.IndexFunc(list, func(one model.Schedule) bool { return one.Name == "Bell" }); err != nil || !list[i].Missing || list[i].ItemName != "Dinner" {
		t.Errorf("got %+v and %v", list, err)
	}
}

func TestScenes(t *testing.T) {
	l := newLab(t, newYork, evening)
	radio, empty := l.scene("Radio", &model.PlayItem{Kind: "station", ID: "rb-2"}, bMain), l.scene("Off", nil, aMain)
	one := l.add("Morning", sceneOnly(radio))
	if one.ItemName != "Radio" {
		t.Errorf("it is called %q", one.ItemName)
	}
	_, err := l.Create(t.Context(), radioPlan("Endless", func(p *model.SchedulePlan) { sceneOnly(radio)(p); p.End = "" }))
	wantInvalid(t, err, "this doesn't end by itself")
	if one = l.add("Quiet", sceneOnly(empty)); one.End != "" {
		t.Error("nothing starts, so nothing can end")
	}
	l.lookAt("2026-12-30 07:00")
	l.wantLog("play rb-2 in b.main", "scene "+empty)
	l.lookAt("2026-12-30 08:00")
	l.wantLog("stop b.main off=true")
}

func TestEdits(t *testing.T) {
	l := newLab(t, newYork, evening)
	one := l.add("Breakfast", nil)
	l.lookAt("2026-12-30 07:00")
	l.wantLog("play rb-1 in b.main")
	plan := one.SchedulePlan
	plan.End = "07:30"
	one, err := l.Update(t.Context(), one.ID, plan)
	if err != nil || !one.Running || !one.EndsAt.Equal(l.clock("2026-12-30 07:30")) {
		t.Fatalf("got %+v and %v", one, err)
	}
	plan.Start, plan.End = "06:00", "08:00" // Another start counts from the next time on.
	if one, err = l.Update(t.Context(), one.ID, plan); err != nil || !one.EndsAt.Equal(l.clock("2026-12-30 07:30")) {
		t.Fatalf("got %+v and %v", one, err)
	}
	l.lookAt("2026-12-30 07:01")
	l.wantLog() // It doesn't start for 6:00.
	if _, err = l.SetEnabled(t.Context(), one.ID, false); err != nil {
		t.Fatal(err)
	}
	l.lookAt("2026-12-30 07:30")
	l.wantLog("stop b.main off=true")
	l.lookAt("2026-12-31 06:00")
	if _, err = l.SetEnabled(t.Context(), one.ID, true); err != nil {
		t.Fatal(err)
	}
	l.lookAt("2026-12-31 06:01")
	l.wantLog() // Nor for a time at which it was off.
	l.wantNotices()
}

func TestClockJumps(t *testing.T) {
	t.Run("back by some minutes", func(t *testing.T) {
		l := newLab(t, newYork, evening)
		l.add("Breakfast", nil)
		l.lookAt("2026-12-30 07:01")
		l.wantLog("play rb-1 in b.main")
		l.lookAt("2026-12-30 06:50")
		l.lookAt("2026-12-30 07:00")
		l.wantLog()
	})
	t.Run("back until the time server answers", func(t *testing.T) {
		l := newLab(t, newYork, evening)
		l.add("Breakfast", nil)
		l.lookAt("2026-12-30 07:01")
		l.lookAt("2026-12-30 08:00")
		l.wantLog("play rb-1 in b.main", "stop b.main off=true")
		l.restart()
		l.lookAt("2026-12-20 03:00")
		l.lookAt("2026-12-30 08:10")
		l.wantLog()
		l.wantNotices()
	})
	t.Run("back for good", func(t *testing.T) {
		l := newLab(t, newYork, evening)
		one := l.add("Breakfast", nil)
		l.lookAt("2026-12-30 07:00")
		l.wantLog("play rb-1 in b.main")
		l.lookAt("2026-12-20 07:30")
		l.lookAt("2026-12-20 07:40")
		if one, _ = l.Get(t.Context(), one.ID); !one.Next.Equal(l.clock("2026-12-21 07:00")) || !one.EndsAt.Equal(l.clock("2026-12-20 08:40")) {
			t.Errorf("got %+v", one)
		}
		l.lookAt("2026-12-20 08:40")
		l.wantLog("stop b.main off=true")
	})
}

func TestDaylightSavingTime(t *testing.T) {
	l := newLab(t, newYork, "2026-10-31 12:00")
	l.add("Night", func(p *model.SchedulePlan) { p.Start, p.End = "01:30", "01:50" })
	first := l.clock("2026-11-01 01:30")
	l.look(first)
	l.look(first.Add(20 * time.Minute))
	l.wantLog("play rb-1 in b.main", "stop b.main off=true")
	l.look(first.Add(time.Hour)) // 1:30 again.
	l.wantLog()
}

func TestRefusesOverlaps(t *testing.T) {
	l := newLab(t, newYork, evening)
	l.add("Breakfast", func(p *model.SchedulePlan) { p.ZoneIDs = []string{aZone2} })
	hdmi := &model.PlayItem{Kind: kindInput, ID: "hdmi1"}
	empty, movie := l.scene("Off", nil, aMain), l.scene("Movie", hdmi, aMain)
	for _, tt := range []struct {
		name    string
		change  func(*model.SchedulePlan)
		refused bool
	}{
		{"same zone", func(p *model.SchedulePlan) { p.ZoneIDs = []string{aZone2} }, true},
		{"same network player", func(p *model.SchedulePlan) { p.ZoneIDs = []string{bMain, aMain} }, true},
		{"other receiver", nil, false},
		{"right after", func(p *model.SchedulePlan) { p.ZoneIDs, p.Start, p.End = []string{aMain}, "08:00", "07:00" }, false},
		{"once", func(p *model.SchedulePlan) {
			p.ZoneIDs, p.Weekdays, p.Date, p.Start, p.End = []string{aMain}, nil, "2027-02-01", "23:00", "07:01"
		}, true},
		{"scene", sceneOnly(movie), true},
		{"scene that starts nothing", sceneOnly(empty), false},
		{"off", func(p *model.SchedulePlan) { p.ZoneIDs, p.Enabled = []string{aMain}, false }, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			one, err := l.Create(t.Context(), radioPlan("Second", tt.change))
			if tt.refused {
				wantInvalid(t, err, "this overlaps with Breakfast")
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !one.Enabled {
				_, err := l.SetEnabled(t.Context(), one.ID, true)
				wantInvalid(t, err, "this overlaps with Breakfast")
			}
			if err := l.Delete(t.Context(), one.ID); err != nil {
				t.Error(err)
			}
		})
	}
	t.Run("HDMI-only zone", func(t *testing.T) {
		one := l.add("Music", func(p *model.SchedulePlan) { p.ZoneIDs = []string{cMain} })
		l.add("TV", func(p *model.SchedulePlan) { p.ZoneIDs, p.Item = []string{cTV}, hdmi })
		_, err := l.Create(t.Context(), radioPlan("More TV", func(p *model.SchedulePlan) { p.ZoneIDs, p.Item = []string{cTV}, hdmi }))
		wantInvalid(t, err, "this overlaps with TV")
		if _, err := l.Update(t.Context(), one.ID, one.SchedulePlan); err != nil { // It doesn't overlap with itself.
			t.Error(err)
		}
	})
}

func TestRefuses(t *testing.T) {
	l := newLab(t, newYork, evening)
	for _, tt := range []struct {
		text   string
		change func(*model.SchedulePlan)
	}{
		{"enter a schedule name", func(p *model.SchedulePlan) { p.Name = " " }},
		{"enter a shorter schedule name", func(p *model.SchedulePlan) { p.Name = strings.Repeat("x", 61) }},
		{"choose a date or weekdays", func(p *model.SchedulePlan) { p.Weekdays = nil }},
		{"choose a date or weekdays", func(p *model.SchedulePlan) { p.Weekdays = []model.Weekday{"someday"} }},
		{"choose either a date or weekdays", func(p *model.SchedulePlan) { p.Date = "2027-01-01" }},
		{"choose a date", func(p *model.SchedulePlan) { p.Weekdays, p.Date = nil, "2027-02-30" }},
		{"this time has passed", func(p *model.SchedulePlan) { p.Weekdays, p.Date = nil, "2026-12-29" }},
		{"choose a start time", func(p *model.SchedulePlan) { p.Start = "24:00" }},
		{"choose an end time that differs", func(p *model.SchedulePlan) { p.End = "07:00" }},
		{"choose either an end time or a length", func(p *model.SchedulePlan) { p.Length = 5 }},
		{"choose a length of at most 24 hours", func(p *model.SchedulePlan) { p.End, p.Length = "", 1441 }},
		{"this doesn't end by itself", func(p *model.SchedulePlan) { p.End = "" }},
		{"choose what to play", func(p *model.SchedulePlan) { p.Item = nil }},
		{"choose what to play", func(p *model.SchedulePlan) { p.SceneID = "x" }},
		{"choose what to play", func(p *model.SchedulePlan) { p.Item = &model.PlayItem{Kind: "smell", ID: "1"} }},
		{"choose at least one zone", func(p *model.SchedulePlan) { p.ZoneIDs = nil }},
		{"a zone was deleted", func(p *model.SchedulePlan) { p.ZoneIDs = []string{"x.main"} }},
		{"can't play music", func(p *model.SchedulePlan) { p.ZoneIDs = []string{cTV} }},
		{"what this plays was deleted", func(p *model.SchedulePlan) { p.Item = &model.PlayItem{Kind: "album", ID: "77"} }},
		{"what this plays was deleted", func(p *model.SchedulePlan) { p.Item, p.ZoneIDs, p.SceneID = nil, nil, "gone" }},
		{"at most 60 minutes", func(p *model.SchedulePlan) { p.FadeIn = 61 }},
	} {
		_, err := l.Create(t.Context(), radioPlan("Breakfast", tt.change))
		wantInvalid(t, err, tt.text)
	}
	if list, err := l.List(t.Context()); err != nil || len(list) != 0 || list == nil {
		t.Errorf("got %v and %v", list, err)
	}
}

// TestItemsThatStayOnTheirReceiver refuses other zones, but not changes of what was saved before yamusi looked at that.
func TestItemsThatStayOnTheirReceiver(t *testing.T) {
	l := newLab(t, newYork, evening)
	phone := func(zones ...string) func(*model.SchedulePlan) {
		return func(p *model.SchedulePlan) {
			p.Item, p.ZoneIDs = &model.PlayItem{Kind: kindInput, ID: "a.airplay"}, zones
		}
	}
	one := l.add("Phone", phone(aMain, bMain))
	l.change(func() { l.stays = "a.airplay" })
	const problem = "Name of a.airplay only plays on a. Choose other zones"

	for _, enabled := range []bool{true, false} {
		plan := radioPlan("Other", phone(bMain))
		plan.Enabled = enabled
		_, err := l.Create(t.Context(), plan)
		wantInvalid(t, err, problem)
	}
	old := one.SchedulePlan
	old.Name, old.Start, old.End, old.ZoneIDs = "Mobile", "09:00", "10:00", []string{bMain, aMain}
	if _, err := l.Update(t.Context(), one.ID, old); err != nil {
		t.Errorf("change the time: %v", err)
	}
	for _, on := range []bool{false, true} {
		if _, err := l.SetEnabled(t.Context(), one.ID, on); err != nil {
			t.Errorf("turn it on %v: %v", on, err)
		}
	}
	if _, err := l.RunNow(t.Context(), one.ID, ""); err != nil {
		t.Errorf("start it: %v", err)
	}
	l.wantLog("play a.airplay in b.main a.main")

	changed := old
	changed.ZoneIDs = []string{aMain, bMain, cMain}
	_, err := l.Update(t.Context(), one.ID, changed)
	wantInvalid(t, err, problem)
	radio := l.add("Radio", func(p *model.SchedulePlan) { p.ZoneIDs, p.Start, p.End = []string{cMain}, "12:00", "13:00" })
	changed = radio.SchedulePlan
	changed.Item = old.Item
	_, err = l.Update(t.Context(), radio.ID, changed)
	wantInvalid(t, err, problem)
	old.ZoneIDs = []string{aMain}
	if _, err := l.Update(t.Context(), one.ID, old); err != nil {
		t.Errorf("choose a zone that hears it: %v", err)
	}
}
