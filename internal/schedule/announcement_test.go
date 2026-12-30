package schedule

import (
	"testing"

	"github.com/ethanpil/yamusi/internal/model"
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
	l.stop()
	over()
	l.restart()
	l.lookAt("2026-03-02 07:01")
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
	l.stop()
	over()
	l.restart()
	l.lookAt("2026-03-02 07:01")
	l.wantZone(bMain, true, 0)
	l.lookAt("2026-03-02 07:11")
	l.wantZone(bMain, true, 30)
}

func TestNoStartAfterAnnouncement(t *testing.T) {
	const date = "2026-03-02 "
	for name, test := range map[string]struct {
		meanwhile func(*testing.T, *lab, model.Schedule)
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
			l.wantLog()
			l.wantNotices(test.notices...)
			l.wantRuns(0)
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
