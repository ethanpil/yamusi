package schedule

import (
	"slices"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/store"
)

// A schedule that starts during an announcement waits for its end, and still ends on time.
func TestStartWaitsForAnnouncement(t *testing.T) {
	l := newLab(t, "Europe/Berlin", "2026-03-02 06:00")
	l.add("Radio", nil)
	over := l.announceAtSeven()
	l.wantLog()
	over()
	l.wantLog("play " + foundStation + "1 in b.main")
	l.lookAt("2026-03-02 07:59")
	l.wantLog()
	l.lookAt("2026-03-02 08:00")
	l.wantLog("stop b.main off=true") // The zone was only on because of the announcement.
	l.wantNotices()
	l.wantRuns(0)
}

func TestStartAfterAnnouncementSurvivesRestart(t *testing.T) {
	l := newLab(t, "Europe/Berlin", "2026-03-02 06:00")
	l.add("Radio", nil)
	over := l.announceAtSeven()
	l.restart()
	l.lookAt("2026-03-02 07:01")
	l.wantLog()
	over()
	l.wantLog("play " + foundStation + "1 in b.main")
	l.lookAt("2026-03-02 08:00")
	l.wantLog("stop b.main off=true")
	l.wantNotices()
	l.wantRuns(0)
}

// If yamusi ends during the wait, the volume of the announcement isn't what the zone had before.
func TestFadeInAfterAnnouncementAndRestart(t *testing.T) {
	l := newLab(t, "Europe/Berlin", "2026-03-02 06:00")
	l.add("Radio", func(p *model.SchedulePlan) { p.FadeIn = 10 })
	l.change(func() { l.zones[bMain].Volume = 30 })
	over := l.announceAtSeven()
	l.restart()
	l.lookAt("2026-03-02 07:01")
	over()
	l.wantZone(bMain, true, 0)
	l.lookAt("2026-03-02 07:11")
	l.wantZone(bMain, true, 30)
}

func TestNoStartAfterAnnouncement(t *testing.T) {
	const date = "2026-03-02 "
	for name, test := range map[string]struct {
		meanwhile func(*testing.T, *lab, model.Schedule)
		log       []string
		notices   []string
	}{
		"deleted": {meanwhile: func(t *testing.T, l *lab, one model.Schedule) {
			if err := l.Delete(t.Context(), one.ID); err != nil {
				t.Fatal(err)
			}
		}},
		"turned off": {meanwhile: func(t *testing.T, l *lab, one model.Schedule) {
			if _, err := l.SetEnabled(t.Context(), one.ID, false); err != nil {
				t.Fatal(err)
			}
		}},
		"turned off and on": {meanwhile: func(t *testing.T, l *lab, one model.Schedule) {
			l.change(func() { l.at = l.clock(date + "07:01") })
			for _, on := range []bool{false, true} {
				if _, err := l.SetEnabled(t.Context(), one.ID, on); err != nil {
					t.Fatal(err)
				}
			}
		}},
		"restored": {meanwhile: func(t *testing.T, l *lab, one model.Schedule) {
			l.change(func() { l.at = l.clock(date + "07:01") })
			restore, err := l.Backup().Prepare(t.Context(), oneSchedule{plan: savedSchedule{ID: one.ID, Plan: one.SchedulePlan}})
			if err != nil {
				t.Fatal(err)
			}
			restore.Begin()
			err = l.db.Replace(t.Context(), func(tx *store.Tx) error { return restore.Apply(t.Context(), tx) })
			restore.Finish(err == nil)
			if err != nil {
				t.Fatal(err)
			}
		}},
		"used by people": {
			meanwhile: func(_ *testing.T, l *lab, _ model.Schedule) {
				l.lookAt(date + "07:01")
				l.choose(bMain)
			},
			log: []string{"play jazz in b.main"},
		},
		"turned off by people": {meanwhile: func(_ *testing.T, l *lab, _ model.Schedule) {
			l.lookAt(date + "07:01")
			l.change(func() { l.zones[bMain].Power, l.chosen[bMain] = false, l.at })
		}},
		"too late": {
			meanwhile: func(_ *testing.T, l *lab, _ model.Schedule) { l.change(func() { l.at = l.clock(date + "08:00") }) },
			notices:   []string{model.Isolated("Radio") + " couldn't start. An announcement played until its end time."},
		},
	} {
		t.Run(name, func(t *testing.T) {
			l := newLab(t, "Europe/Berlin", date+"06:00")
			one := l.add("Radio", nil)
			over := l.announceAtSeven()
			test.meanwhile(t, l, one)
			over()
			l.pass(time.Minute, 10*time.Second)
			l.wantLog(test.log...)
			l.wantNotices(test.notices...)
			l.wantRuns(0)
			if len(l.held) > 0 || l.reserved > 0 {
				t.Errorf("still waiting: %v, %d", l.held, l.reserved)
			}
		})
	}
}

// People change a schedule while it waits. What it is then counts.
func TestChangedDuringAnnouncement(t *testing.T) {
	const date = "2026-03-02 "
	for name, test := range map[string]struct {
		change      func(*model.SchedulePlan)
		seven, nine []string
		end         string
	}{
		"another time": {func(p *model.SchedulePlan) { p.Start, p.End = "09:00", "10:00" }, nil, []string{"play " + foundStation + "1 in b.main"}, "10:00"},
		"another end":  {func(p *model.SchedulePlan) { p.End = "07:30" }, []string{"play " + foundStation + "1 in b.main"}, nil, "07:30"},
		"another item": {func(p *model.SchedulePlan) { p.Item.ID = foundStation + "2" }, []string{"play " + foundStation + "2 in b.main"}, nil, "08:00"},
	} {
		t.Run(name, func(t *testing.T) {
			l := newLab(t, "Europe/Berlin", date+"06:00")
			one := l.add("Radio", nil)
			over := l.announceAtSeven()
			l.change(func() { l.at = l.clock(date + "07:01") })
			if _, err := l.Update(t.Context(), one.ID, radioPlan("Radio", test.change)); err != nil {
				t.Fatal(err)
			}
			over()
			l.lookAt(date + "07:02")
			l.wantLog(test.seven...)
			if test.nine == nil {
				l.wantRuns(1)
			}
			if test.nine != nil {
				l.lookAt(date + "09:00")
				l.wantLog(test.nine...)
			}
			l.lookAt(date + test.end)
			l.wantLog("stop b.main off=true")
			l.wantNotices()
			l.wantRuns(0)
		})
	}
}

// The time that a start waits doesn't make it late, whatever people change meanwhile, except its times.
func TestLongAnnouncement(t *testing.T) {
	const date = "2026-03-02 "
	for name, times := range map[string]func(*model.SchedulePlan){
		"every day": func(*model.SchedulePlan) {},
		"once":      func(p *model.SchedulePlan) { p.Weekdays, p.Date = nil, "2026-03-02" },
	} {
		for _, edit := range []bool{false, true} {
			t.Run(name, func(t *testing.T) {
				l := newLab(t, "Europe/Berlin", date+"06:00")
				one := l.add("Radio", times)
				over := l.announceAtSeven()
				l.pass(6*time.Minute, 2*time.Second)
				volume := 30
				if edit {
					volume = 40
					plan := radioPlan("Jazz", times)
					plan.Volume = &volume
					if _, err := l.Update(t.Context(), one.ID, plan); err != nil {
						t.Fatal(err)
					}
				}
				l.pass(time.Minute, 2*time.Second)
				l.wantLog()
				over()
				l.wantLog("play " + foundStation + "1 in b.main")
				l.wantZone(bMain, true, volume)
				now, err := l.Get(t.Context(), one.ID)
				if err != nil || !now.Running || now.Enabled != (name == "every day") {
					t.Errorf("got %+v and %v", now, err)
				}
				l.wantNotices()
				l.wantRuns(1)
			})
		}
	}
}

// A one-time schedule can start while somebody saves it. It must not look as if it would start again.
func TestSavedWhileItStarts(t *testing.T) {
	l := newLab(t, newYork, evening)
	once := func(p *model.SchedulePlan) { p.Weekdays, p.Date = nil, "2026-12-30" }
	one := l.add("Radio", once)
	l.change(func() { l.at = l.clock("2026-12-30 07:00") })
	due := l.due(t.Context())
	got, err := l.update(t.Context(), one.ID, func(plan model.SchedulePlan) model.SchedulePlan {
		if !l.handled(t.Context(), due[0].Schedule, due[0].occurrence) {
			t.Error("it can't start")
		}
		plan.Name = "Jazz"
		return plan
	})
	if err != nil || got.Enabled || got.Name != "Jazz" {
		t.Errorf("got %+v and %v", got, err)
	}
}

func TestSkipWhileWaiting(t *testing.T) {
	l := newLab(t, "Europe/Berlin", "2026-03-02 06:00")
	one := l.add("Radio", nil)
	over := l.announceAtSeven()
	got, err := l.SetSkip(t.Context(), one.ID, true)
	if err != nil || !got.Skipped.Equal(l.clock("2026-03-03 07:00")) {
		t.Errorf("got %+v and %v", got, err)
	}
	over()
	l.lookAt("2026-03-02 08:00")
	l.wantLog("play "+foundStation+"1 in b.main", "stop b.main off=true")
	l.lookAt("2026-03-03 07:00")
	l.wantLog()
}

// What a scene is after the wait counts, and it waits for announcements in its new zones, too.
func TestSceneChangedWhileWaiting(t *testing.T) {
	l := newLab(t, "Europe/Berlin", "2026-03-02 06:00")
	id := l.scene("Morning", &model.PlayItem{Kind: "station", ID: "rb-2"}, bMain)
	l.add("Morning", sceneOnly(id))
	quiet := l.scene("Quiet", nil, cTV)
	l.add("Quiet", sceneOnly(quiet))
	over := l.announceAtSeven()
	l.wantLog("scene " + quiet)
	l.change(func() {
		l.scenes[id].zones = []string{cMain}
		l.scenes[quiet] = &labScene{&model.PlayItem{Kind: "station", ID: "rb-3"}, []string{cTV}}
	})
	over()
	l.wantLog("play rb-2 in c.main")
	l.lookAt("2026-03-02 08:00")
	l.wantLog("stop c.main off=true")

	l.change(func() { l.announcing = []string{cMain} })
	l.lookAt("2026-03-03 07:00")
	l.wantNotices(model.Isolated("Quiet") + " couldn't start. This doesn't end by itself. Choose an end time.")
	l.change(func() { l.announcing, l.scenes[id].zones = []string{bMain}, []string{bMain} })
	l.pass(10*time.Second, 2*time.Second)
	l.wantLog()
	l.change(func() { l.announcing = nil })
	l.pass(2*time.Second, 2*time.Second)
	l.wantLog("play rb-2 in b.main")
}

// What people chose after the planned start stays, and the schedule plays in the other zones.
func TestPeopleChooseWhileWaiting(t *testing.T) {
	three := func(p *model.SchedulePlan) { p.ZoneIDs = []string{aMain, aZone2, bMain} }
	for name, test := range map[string]struct {
		choose func(l *lab)
		want   string
	}{
		"nothing": {func(*lab) {}, "a.main a.zone2 b.main"},
		"before the start": {func(l *lab) {
			l.choose(aMain)
			l.chosen[aMain], l.zones[aMain].Power = l.clock("2026-03-02 06:59"), false
		}, "a.main a.zone2 b.main"},
		"music":            {func(l *lab) { l.choose(aMain) }, "b.main"},
		"music next to it": {func(l *lab) { l.zones[aZone2].FollowsMain = false; l.choose(aZone2) }, "b.main"},
		"the TV next to it": {func(l *lab) {
			l.zones[aZone2].FollowsMain = false
			l.choose(aZone2)
			l.zones[aZone2].Input = "hdmi1"
		}, "a.main b.main"},
		"the TV through Main": {func(l *lab) { // Party mode: receivers report Main's input for both.
			for _, id := range []string{aMain, aZone2} {
				l.zones[id].Power, l.zones[id].Input, l.zones[id].StreamID = true, "hdmi1", "a.hdmi1"
			}
			l.zones[aZone2].FollowsMain = false
			l.chosen[aZone2] = l.at
		}, "b.main"},
		"Main off":           {func(l *lab) { l.chosen[aMain] = l.at }, "b.main"},
		"another zone off":   {func(l *lab) { l.chosen[aZone2] = l.at }, "a.main b.main"},
		"music in the other": {func(l *lab) { l.choose(bMain) }, "a.main a.zone2"},
	} {
		for _, scene := range []bool{false, true} {
			t.Run(name, func(t *testing.T) {
				l := newLab(t, "Europe/Berlin", "2026-03-02 06:00")
				plan, id := three, foundStation+"1"
				if scene {
					id = "rb-2"
					saved := l.scene("Morning", &model.PlayItem{Kind: "station", ID: id}, bMain)
					l.scenes[saved].zones = []string{aMain, aZone2, bMain}
					plan = sceneOnly(saved)
				}
				l.add("Radio", plan)
				over := l.announceAtSeven()
				l.lookAt("2026-03-02 07:01")
				test.choose(l)
				l.change(func() { l.log = nil })
				over()
				l.wantLog("play " + id + " in " + test.want)
				l.lookAt("2026-03-02 08:00")
				l.wantLog("stop " + test.want + " off=true")
			})
		}
	}
}

// Announcements start while a schedule waits. A scene waits behind it, because that was planned for later.
func TestOthersWhileWaiting(t *testing.T) {
	l := newLab(t, "Europe/Berlin", "2026-03-02 06:00")
	bell, err := l.db.AddAnnouncement(t.Context(), store.Announcement{Name: "Dinner", File: "x", Duration: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	l.add("Radio", func(p *model.SchedulePlan) { p.ZoneIDs = []string{bMain, cMain} })
	l.add("Bell", func(p *model.SchedulePlan) {
		p.Item, p.Start = &model.PlayItem{Kind: kindAnnouncement, ID: bell.ID}, "07:01"
	})
	off, other := l.scene("Off", nil, cMain), l.scene("Other", nil, aMain)
	for _, id := range []string{off, other} {
		l.add("Scene", func(p *model.SchedulePlan) { sceneOnly(id)(p); p.Start = "07:01" })
	}
	over := l.announceAtSeven()
	l.lookAt("2026-03-02 07:01")
	l.wantLog("announce "+bell.ID+" in b.main", "scene "+other)
	l.pass(7*time.Minute, 2*time.Second)
	l.wantLog()
	over()
	l.mu.Lock()
	order := slices.Clone(l.log)
	l.mu.Unlock()
	if want := []string{"play " + foundStation + "1 in b.main c.main", "scene " + off}; !slices.Equal(order, want) {
		t.Errorf("got %q, want %q", order, want)
	}
	l.wantNotices()
}

// Announcements wait for each other in the player, for as long as it takes. Nothing that is planned meanwhile is missed.
func TestAnnouncementsInARow(t *testing.T) {
	l := newLab(t, "Europe/Berlin", "2026-03-02 06:00")
	bell, err := l.db.AddAnnouncement(t.Context(), store.Announcement{Name: "Dinner", File: "x", Duration: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	for _, start := range []string{"07:00", "07:01"} {
		l.add("Bell", func(p *model.SchedulePlan) {
			p.Item, p.Start = &model.PlayItem{Kind: kindAnnouncement, ID: bell.ID}, start
		})
	}
	l.add("Radio", func(p *model.SchedulePlan) { p.Start = "07:01" })
	l.announcing, l.queue = []string{bMain}, make(chan struct{})
	for at := l.clock("2026-03-02 07:00"); at.Before(l.clock("2026-03-02 07:10")); at = at.Add(2 * time.Second) {
		l.change(func() { l.at = at })
		l.tick(t.Context())
	}
	l.change(func() { l.announcing = nil })
	close(l.queue)
	l.jobs.Wait()
	l.look(l.time())
	l.wantLog("announce "+bell.ID+" in b.main", "announce "+bell.ID+" in b.main", "play "+foundStation+"1 in b.main")
	l.wantNotices()
}

// The end of a schedule waits with the start of the next one, so that zones stay on in between.
func TestNextScheduleWaits(t *testing.T) {
	l := newLab(t, "Europe/Berlin", "2026-03-02 05:00")
	l.add("Early", func(p *model.SchedulePlan) { p.Start, p.End, p.ZoneIDs = "06:00", "07:00", []string{cMain} })
	l.add("Radio", func(p *model.SchedulePlan) { p.ZoneIDs = []string{bMain, cMain} })
	l.lookAt("2026-03-02 06:00")
	l.wantLog("play " + foundStation + "1 in c.main")
	over := l.announceAtSeven()
	l.lookAt("2026-03-02 07:01")
	l.wantLog()
	over()
	l.wantLog("play " + foundStation + "1 in b.main c.main")
	l.lookAt("2026-03-02 08:00")
	l.wantLog("stop b.main c.main off=true")
}

// A scene loses its zones when their receivers are removed. Nobody chose anything instead, so people hear about it.
func TestSceneWithoutZones(t *testing.T) {
	l := newLab(t, "Europe/Berlin", "2026-03-02 06:00")
	id := l.scene("Morning", &model.PlayItem{Kind: "station", ID: "rb-2"}, bMain)
	l.add("Morning", sceneOnly(id))
	l.change(func() { l.scenes[id].zones = nil })
	l.lookAt("2026-03-02 07:00")
	l.wantNotices(model.Isolated("Morning") + " couldn't start. These zones don't work now. Check their power and network.")
	l.wantRuns(0)
}

// People can hear an input of a receiver in the zone of another one. If the schedule used that input's zone, they would lose it.
func TestInputForOthersWhileWaiting(t *testing.T) {
	for source, want := range map[string]string{"a.hdmi1": "b.main c.main", "a.server": "b.main c.main", "a.hdmi2": "a.main b.main c.main"} {
		t.Run(source, func(t *testing.T) {
			l := newLab(t, "Europe/Berlin", "2026-03-02 06:00")
			l.add("Radio", func(p *model.SchedulePlan) { p.ZoneIDs = []string{aMain, bMain, cMain} })
			l.change(func() { l.zones[aMain].Power, l.zones[aMain].Input, l.zones[aMain].StreamID = true, "hdmi1", "a.hdmi1" })
			l.zones["d.main"] = &model.Zone{ID: "d.main", ReceiverID: "d", Name: "Zone d.main", Music: true}
			over := l.announceAtSeven()
			l.lookAt("2026-03-02 07:01")
			l.change(func() {
				l.zones["d.main"].Power, l.zones["d.main"].Input, l.zones["d.main"].StreamID = true, "mc_link", source
				l.chosen["d.main"] = l.at
			})
			over()
			l.wantLog("play " + foundStation + "1 in " + want)
		})
	}
}

// Several things happen during one wait.
func TestManyChangesWhileWaiting(t *testing.T) {
	const date = "2026-03-02 "
	both := func(p *model.SchedulePlan) { p.ZoneIDs = []string{bMain, cMain} }
	once := func(p *model.SchedulePlan) { both(p); p.Weekdays, p.Date = nil, "2026-03-02" }
	for name, test := range map[string]struct {
		plan      func(*model.SchedulePlan)
		meanwhile func(t *testing.T, l *lab, id string)
		want      []string
	}{
		"used, then edited": {once, func(t *testing.T, l *lab, id string) {
			l.choose(cMain)
			plan := radioPlan("Jazz", once)
			plan.Item.ID = foundStation + "3"
			if _, err := l.Update(t.Context(), id, plan); err != nil {
				t.Error(err)
			}
		}, []string{"play jazz in c.main", "play " + foundStation + "3 in b.main"}},
		"edited to only the used zone": {both, func(t *testing.T, l *lab, id string) {
			l.choose(cMain)
			if _, err := l.Update(t.Context(), id, radioPlan("Radio", func(p *model.SchedulePlan) { p.ZoneIDs = []string{cMain} })); err != nil {
				t.Error(err)
			}
		}, []string{"play jazz in c.main"}},
		"edited to other zones": {both, func(t *testing.T, l *lab, id string) {
			if _, err := l.Update(t.Context(), id, radioPlan("Radio", func(p *model.SchedulePlan) { p.ZoneIDs = []string{aMain} })); err != nil {
				t.Error(err)
			}
			l.lookAt(date + "07:01")
			l.wantLog("play " + foundStation + "1 in a.main")
		}, nil},
		"skipped, then turned off": {both, func(t *testing.T, l *lab, id string) {
			if _, err := l.SetSkip(t.Context(), id, true); err != nil {
				t.Error(err)
			}
			if _, err := l.SetEnabled(t.Context(), id, false); err != nil {
				t.Error(err)
			}
		}, nil},
		"skipped, then edited": {both, func(t *testing.T, l *lab, id string) {
			if _, err := l.SetSkip(t.Context(), id, true); err != nil {
				t.Error(err)
			}
			got, err := l.Update(t.Context(), id, radioPlan("Jazz", both))
			if err != nil || got.Skipped == nil {
				t.Errorf("got %+v and %v", got, err)
			}
		}, []string{"play " + foundStation + "1 in b.main c.main"}},
		"used, then a restart": {both, func(_ *testing.T, l *lab, _ string) {
			l.choose(cMain)
			l.restart()
			l.lookAt(date + "07:02")
		}, []string{"play jazz in c.main", "play " + foundStation + "1 in b.main"}},
		"started by hand": {both, func(t *testing.T, l *lab, id string) {
			if _, err := l.RunNow(t.Context(), id, ""); err != nil {
				t.Error(err)
			}
			l.change(func() { l.chosen[bMain], l.chosen[cMain] = l.at, l.at })
		}, []string{"play " + foundStation + "1 in b.main c.main"}},
		"a receiver goes away": {both, func(_ *testing.T, l *lab, _ string) {
			l.change(func() { l.offline["c"] = true })
		}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			l := newLab(t, "Europe/Berlin", date+"06:00")
			one := l.add("Radio", test.plan)
			over := l.announceAtSeven()
			l.lookAt(date + "07:01")
			test.meanwhile(t, l, one.ID)
			over()
			l.pass(10*time.Second, 2*time.Second)
			l.wantLog(test.want...)
			l.wantNotices()
			if l.reserved > 0 {
				t.Error("announcements still wait")
			}
		})
	}
}
