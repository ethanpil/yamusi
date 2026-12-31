package player

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/house"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/sim"
	"github.com/ethanpil/yamusi/internal/store"
)

func (l *lab) suspend() {
	l.t.Helper()
	must(l.t, l.Suspend(l.t.Context(), false, nil))
	if n := l.owned(); n > 0 {
		l.t.Errorf("%d streams still play", n)
	}
}

// links are those that come back.
func (l *lab) links() []house.SavedZone {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.returning == nil {
		return nil
	}
	return l.returning.Zones
}

// Queues can be resumed where they were, whether they played or not.
func TestSuspend(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{4000, 4000, 4000}}, sim.RXA6A, sim.RXS602, sim.RXS602)
	first := l.play("two", "a.main", "b.main")
	paused := l.play("three", "c.main")
	l.wantState(paused.StreamID, model.StatePlaying, "three")
	l.control("pause", "c.main")
	l.wantState(paused.StreamID, model.StatePaused, "three")
	l.wantState(first.StreamID, model.StatePlaying, "two")
	at := time.Minute
	l.eventually("the song goes on", func() bool { return l.sims["a"].State().Player.Position > at })

	l.suspend()
	l.wantHears("", "a.main", "b.main", "c.main")
	// Zone b goes off, because yamusi woke it for the link.
	if !l.zone("a.main").On || !l.zone("c.main").On || l.zone("b.main").On || len(l.links()) > 0 {
		t.Errorf("zones %+v and %+v, linked %+v", l.zone("a.main"), l.zone("c.main"), l.links())
	}
	waiting := l.resumables()
	if len(waiting) != 2 || waiting[0].Reason != stoppedByTest {
		t.Fatalf("resumable: %+v", waiting)
	}

	ctx, zones := t.Context(), l.ids("a.main")
	for name, command := range map[string]func() error{
		"play":  func() error { _, err := l.Play(ctx, PlayRequest{ZoneIDs: zones, Item: l.album("one")}); return err },
		"join":  func() error { _, err := l.Join(ctx, JoinRequest{ZoneIDs: zones, StreamID: first.StreamID}); return err },
		"stop":  func() error { _, err := l.Stop(ctx, StopRequest{ZoneIDs: zones}); return err },
		"off":   func() error { _, err := l.AllOff(ctx); return err },
		"pause": func() error { _, err := l.Control(ctx, ControlRequest{ZoneIDs: zones, Command: "pause"}); return err },
		"resume": func() error {
			_, err := l.Resume(ctx, ResumeRequest{ID: waiting[0].ID})
			return err
		},
		"interrupt": func() error { _, err := l.Interrupt(ctx, l.interruption(time.Second, "a.main")); return err },
		"suspend":   func() error { return l.Suspend(ctx, true, nil) },
	} {
		if err := command(); !errors.Is(err, house.ErrTesting) {
			t.Errorf("%s: %v", name, err)
		}
	}

	l.Continue()
	l.wantHears("", "a.main", "b.main", "c.main") // Nothing starts by itself.
	for _, r := range l.resumables() {
		if r.Now.Title == "two" {
			_, err := l.Resume(ctx, ResumeRequest{ID: r.ID})
			must(t, err)
		}
	}
	l.wantHears("two", "a.main", "b.main")
	l.eventually("the song goes on where it was", func() bool {
		for _, s := range l.streams() {
			if s.Owned && s.State == model.StatePlaying && s.Position > at.Seconds()-5 && s.Queue.Length == 3 {
				return true
			}
		}
		return false
	})
	l.wantPolite()
}

// No queue gets lost, even if more play than yamusi normally keeps.
func TestSuspendManyStreams(t *testing.T) {
	fixtures := make([]string, maxParked+2)
	for i := range fixtures {
		fixtures[i] = sim.RXS602
	}
	l := newLab(t, labOptions{songs: []float64{4000}}, fixtures...)
	for name := range l.sims {
		l.play("one", name+".main")
	}
	l.suspend()
	l.Continue()
	if n := len(l.resumables()); n != len(fixtures) {
		t.Errorf("%d can be resumed, want %d", n, len(fixtures))
	}

	// Later, there are only as many as ever, also after a restart.
	l.play("one", "a.main", "b.main")
	l.suspend()
	l.Continue()
	if n := len(l.resumables()); n != maxParked {
		t.Errorf("%d can be resumed, want %d", n, maxParked)
	}
	l.eventually("the others are deleted", func() bool {
		saved, err := l.store.Playbacks(t.Context())
		return err == nil && len(saved) == maxParked
	})
}

// The start of the program can hold the music before it finishes a test.
func TestSuspendAfterHold(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{4000}}, sim.RXA6A)
	l.Hold(nil, nil)
	if _, err := l.Play(t.Context(), PlayRequest{ZoneIDs: l.ids("a.main"), Item: l.album("one")}); !errors.Is(err, house.ErrTesting) {
		t.Errorf("held: %v", err)
	}
	l.suspend()
	if err := l.Suspend(t.Context(), true, nil); !errors.Is(err, house.ErrTesting) {
		t.Errorf("a second one: %v", err)
	}
	l.Continue()
	l.play("one", "a.main")
	l.Hold(nil, nil)
	l.Continue()
	must(t, l.available())
}

// Restoring receivers after a restart must come before the music, also if Suspend fails.
func TestSuspendFailsAfterHold(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602)
	l.tuner("a.main", "b.main")
	broken := errors.New("the disk is full")
	l.Hold(nil, nil)
	if err := l.Suspend(t.Context(), true, func(house.Saved) error { return broken }); !errors.Is(err, broken) {
		t.Errorf("got %v", err)
	}
	if err := l.available(); !errors.Is(err, house.ErrTesting) {
		t.Errorf("after that: %v", err)
	}
	l.suspend()
	l.Continue()
	must(t, l.available())
}

// What waits for a zone after an announcement also waits for the test, without a word.
func TestSuspendBeforeAVolumeIsBack(t *testing.T) {
	var log strings.Builder
	l := newLab(t, labOptions{songs: []float64{4000, 4000}}, sim.RXA6A)
	was := l.house.Save(l.ids("a.main"))
	l.sims["a"].SetPowerByRemote("main", true)
	l.eventually("the zone is on", func() bool { z, _ := l.house.Zone(l.id("a.main")); return z.Power })
	since := l.house.Save(l.ids("a.main"))
	since.Zones[0].Volume = new(*since.Zones[0].Volume + 10)
	l.suspend()
	loan, err := l.house.Lend(t.Context())
	must(t, err)
	alone := &Player{house: l.house, log: slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelWarn}))}
	if zones := alone.levelsBack(t.Context(), was.Zones, &since); len(zones) != 1 {
		t.Errorf("zones that wait: %v", zones)
	}
	loan.Return(t.Context())
	l.Continue()
	if log.Len() > 0 {
		t.Errorf("log:\n%s", log.String())
	}
}

// memo is what the database would have.
type memo struct {
	mu    sync.Mutex
	links house.Saved
}

func (m *memo) keep(links house.Saved) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.links = links
	return nil
}

func (m *memo) zones() []house.SavedZone {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.links.Zones
}

// tuner plays the tuner of a in all zones.
func (l *lab) tuner(zones ...string) {
	l.t.Helper()
	_, err := l.Play(l.t.Context(), PlayRequest{ZoneIDs: l.ids(zones...), Item: model.PlayItem{Kind: "input", ID: l.id("a") + ".tuner"}})
	must(l.t, err)
	l.wantHears("input:tuner", zones...)
	l.eventually("yamusi sees the links", func() bool { return len(l.house.LinkedZones()) == len(zones)-1 })
}

// linksWait lets the links to b wait after a test, because another action has the receiver until end.
func (l *lab) linksWait(m *memo) (end func()) {
	l.t.Helper()
	l.tuner("a.main", "b.main")
	must(l.t, l.Suspend(l.t.Context(), false, m.keep))
	a, err := l.begin(l.t.Context(), l.ids("b.main"), claim{polite: true, test: true})
	must(l.t, err)
	l.Continue()
	l.eventually("the links wait", func() bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		return len(l.actions) == 2
	})
	if len(m.zones()) != 1 {
		l.t.Errorf("kept %+v", m.zones())
	}
	return a.end
}

func (l *lab) wantNoLinks(m *memo) {
	l.t.Helper()
	l.eventually("nothing has to come back", func() bool { return len(l.links())+len(m.zones()) == 0 })
	if n := l.Notices(); len(n) > 0 {
		l.t.Errorf("notices %+v", n)
	}
}

// A tuner that another receiver plays through a link comes back by itself.
func TestSuspendLinksAgain(t *testing.T) {
	l, m := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602), &memo{}
	l.tuner("a.main", "b.main")
	kept := false
	must(t, l.Suspend(t.Context(), false, func(links house.Saved) error {
		kept = kept || l.sims["a"].State().Link.Group != "" && len(links.Zones) == 1
		return m.keep(links)
	}))
	if !kept {
		t.Error("the link wasn't kept before it ended")
	}
	l.eventually("the link is gone", func() bool { return l.sims["a"].State().Link.Group == "" })
	loan, err := l.house.Lend(t.Context())
	must(t, err)
	loan.Return(t.Context())
	l.Continue()
	l.wantHears("input:tuner", "a.main", "b.main")
	l.wantNoLinks(m)
}

// Before the links are back, somebody turns to something else with a remote control.
func TestSuspendLinksAgainUnlessChanged(t *testing.T) {
	l, m := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602), &memo{}
	end := l.linksWait(m)
	l.sims["b"].SetPowerByRemote("main", true)
	l.sims["b"].SetInputByRemote("main", "hdmi1")
	end()
	l.wantNoLinks(m)
	l.wantHears("input:hdmi1", "b.main")
}

// The receiver with the tuner is away after the test. People hear of it, because nobody tries again.
func TestSuspendTellsWhenLinksDontWork(t *testing.T) {
	l, m := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602), &memo{}
	l.tuner("a.main", "b.main")
	must(t, l.Suspend(t.Context(), false, m.keep))
	loan, err := l.house.Lend(t.Context())
	must(t, err)
	l.sims["a"].SetOffline(true)
	loan.Return(t.Context())
	l.wantOnline("a", false)
	l.Continue()
	l.wantLost(m, "b.main")
}

func (l *lab) wantOnline(name string, online bool) {
	l.t.Helper()
	l.eventually("yamusi sees the network of "+name, func() bool {
		r, err := l.house.Receiver(l.id(name))
		return err == nil && r.Online == online
	})
}

func (l *lab) wantLost(m *memo, zone string) {
	l.t.Helper()
	text := "Couldn't link " + l.house.ZoneName(l.id(zone)) + " again after the receiver test."
	l.eventually("people hear of it", func() bool { n := l.Notices(); return len(n) == 1 && n[0].Text == text })
	l.eventually("nothing has to come back", func() bool { return len(l.links())+len(m.zones()) == 0 })
}

// chooseByRemote turns b to another input.
func (l *lab) chooseByRemote() {
	l.t.Helper()
	l.sims["b"].SetPowerByRemote("main", true)
	l.sims["b"].SetInputByRemote("main", "hdmi1")
	l.eventually("yamusi sees the other input", func() bool {
		z, err := l.house.Zone(l.id("b.main"))
		return err == nil && z.Power && z.Input == "hdmi1"
	})
}

// The receivers are free again, but the links wait until late receivers are restored.
func TestSuspendUnlessChangedBeforeContinue(t *testing.T) {
	l, m := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602), &memo{}
	l.tuner("a.main", "b.main")
	must(t, l.Suspend(t.Context(), false, m.keep))
	l.Returned()
	l.chooseByRemote()
	l.Continue()
	l.wantNoLinks(m)
	l.wantHears("input:hdmi1", "b.main")
}

// The zone that should hear the link is away, whether that was known when the test ended or not.
func TestSuspendTellsWhenListenersAreAway(t *testing.T) {
	for name, early := range map[string]bool{"before": true, "after": false} {
		t.Run(name, func(t *testing.T) {
			l, m := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602), &memo{}
			l.tuner("a.main", "b.main")
			must(t, l.Suspend(t.Context(), false, m.keep))
			if !early {
				l.Returned()
			}
			l.sims["b"].SetOffline(true)
			l.wantOnline("b", false)
			l.Continue()
			l.wantLost(m, "b.main")
		})
	}
}

// Nobody misses a link that people don't want anymore. The others count.
func TestSuspendTellsOnlyOfWantedLinks(t *testing.T) {
	for name, fixtures := range map[string][]string{"one": {sim.RXA6A, sim.RXS602}, "two": {sim.RXA6A, sim.RXS602, sim.RXS602}} {
		t.Run(name, func(t *testing.T) {
			l, m := newLab(t, labOptions{}, fixtures...), &memo{}
			l.tuner([]string{"a.main", "b.main", "c.main"}[:len(fixtures)]...)
			must(t, l.Suspend(t.Context(), false, m.keep))
			l.Returned()
			l.chooseByRemote()
			l.sims["a"].SetOffline(true)
			l.wantOnline("a", false)
			l.Continue()
			if len(fixtures) > 2 {
				l.wantLost(m, "c.main")
			} else {
				l.wantNoLinks(m)
			}
			l.wantHears("input:hdmi1", "b.main")
		})
	}
}

// Another test begins while a linked zone is away. Its link still comes back, unless somebody used it when it returned.
func TestSuspendKeepsLinksOfAwayZones(t *testing.T) {
	for name, people := range map[string]bool{"nobody": false, "people": true} {
		t.Run(name, func(t *testing.T) {
			l, m := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602), &memo{}
			end := l.linksWait(m)
			l.sims["b"].SetOffline(true)
			l.wantOnline("b", false)
			done := make(chan error)
			go func() { done <- l.Suspend(t.Context(), false, m.keep) }()
			l.eventually("the links give up for now", func() bool {
				l.mu.Lock()
				defer l.mu.Unlock()
				return l.suspended && len(l.actions) == 1
			})
			end()
			must(t, <-done)
			if len(l.links()) != 1 || len(m.zones()) != 1 {
				t.Errorf("links %+v, kept %+v", l.links(), m.zones())
			}
			l.sims["b"].SetOffline(false)
			l.wantOnline("b", true)
			want := "input:tuner"
			if people {
				l.chooseByRemote()
				want = "input:hdmi1"
			}
			l.Returned()
			l.Continue()
			l.wantNoLinks(m)
			l.wantHears(want, "b.main")
		})
	}
}

// A late receiver is restored before the links are back. That isn't a choice of people, but what they did before is.
func TestSuspendWhenLateReceiversAreRestored(t *testing.T) {
	for name, test := range map[string]struct{ off, used, linked bool }{
		"restored": {linked: true}, "off by then": {off: true}, "used": {used: true},
	} {
		t.Run(name, func(t *testing.T) {
			l, m := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602), &memo{}
			l.tuner("a.main", "b.main")
			must(t, l.Suspend(t.Context(), false, m.keep))
			l.chooseByRemote() // This is what the test left.
			if test.used {     // Nobody knows how it was.
				l.sims["b"].SetOffline(true)
				l.wantOnline("b", false)
			}
			l.Returned()
			l.sims["b"].SetOffline(false)
			l.wantOnline("b", true)
			if test.off {
				l.sims["b"].SetPowerByRemote("main", false)
			}
			done := l.Restoring(t.Context(), l.id("b"))
			if test.linked {
				l.sims["b"].SetInputByRemote("main", "hdmi2")
				l.eventually("yamusi sees the old input", func() bool {
					z, err := l.house.Zone(l.id("b.main"))
					return err == nil && z.Input == "hdmi2"
				})
			}
			done(test.used)
			l.Continue()
			if test.linked {
				l.wantHears("input:tuner", "a.main", "b.main")
			}
			l.wantNoLinks(m)
			if b := l.zone("b.main"); !test.linked && (b.Hears == "input:tuner" || b.On == test.off) {
				t.Errorf("zone %+v", b)
			}
		})
	}
}

// Another test begins before the links are back, but can't start. Then they still come back.
func TestSuspendFailsBeforeLinksAreBack(t *testing.T) {
	l, m := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602), &memo{}
	end := l.linksWait(m)
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	if err := l.Suspend(ctx, false, m.keep); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("got %v", err)
	}
	if len(l.links()) != 1 || len(m.zones()) != 1 {
		t.Errorf("links %+v, kept %+v", l.links(), m.zones())
	}
	end()
	l.wantHears("input:tuner", "a.main", "b.main")
	l.wantNoLinks(m)
}

// Another test begins before the links are back. It keeps them, but not those of zones that people changed since.
func TestSuspendBeforeLinksAreBack(t *testing.T) {
	for name, people := range map[string]bool{"nobody": false, "people": true} {
		t.Run(name, func(t *testing.T) {
			l, m := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602), &memo{}
			end := l.linksWait(m)
			if people {
				l.chooseByRemote()
			}
			done := make(chan error)
			go func() { done <- l.Suspend(t.Context(), false, m.keep) }()
			l.eventually("the links give up for now", func() bool {
				l.mu.Lock()
				defer l.mu.Unlock()
				return l.suspended && len(l.actions) == 1
			})
			end()
			must(t, <-done)
			if people {
				l.wantNoLinks(m)
				l.Continue()
				l.wantHears("input:hdmi1", "b.main")
				return
			}
			if len(l.links()) != 1 || len(m.zones()) != 1 {
				t.Errorf("links %+v, kept %+v", l.links(), m.zones())
			}
			l.Continue()
			l.wantHears("input:tuner", "a.main", "b.main")
			l.wantNoLinks(m)
		})
	}
}

// People choose something else before the links are back. Then nobody wants those anymore, also after a restart.
func TestSuspendWhenPeopleDontWantLinks(t *testing.T) {
	l, m := newLab(t, labOptions{songs: []float64{4000}}, sim.RXA6A, sim.RXS602), &memo{}
	end := l.linksWait(m)
	played := make(chan error, 1)
	go func() {
		_, err := l.Play(t.Context(), PlayRequest{ZoneIDs: l.ids("b.main"), Item: l.album("one")})
		played <- err
	}()
	l.wantNoLinks(m)
	end()
	must(t, <-played)
	l.wantHears("one", "b.main")
}

// The same, while the links are being made.
func TestSuspendWhenPeopleInterruptLinks(t *testing.T) {
	slow := func(_ string, o *sim.Options) { o.PowerOnDelay = 500 * time.Millisecond }
	l, m := newLab(t, labOptions{songs: []float64{4000}, change: slow}, sim.RXA6A, sim.RXS602), &memo{}
	l.tuner("a.main", "b.main")
	must(t, l.Suspend(t.Context(), false, m.keep))
	l.eventually("b is off", func() bool { return !l.zone("b.main").On })
	l.sims["b"].ForgetCalls()
	l.Continue()
	l.eventually("b wakes for the link", func() bool { return len(l.sims["b"].CallsTo("main/setPower")) > 0 })
	l.play("one", "b.main")
	l.wantHears("one", "b.main")
	l.wantNoLinks(m)
}

// The program ended during a test, which had ended only some of the links.
func TestSuspendKeepsLinksFromBeforeAStart(t *testing.T) {
	l, m := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602, sim.RXS602), &memo{}
	l.tuner("a.main", "b.main", "c.main")
	before := l.house.Save(l.ids("c.main"))
	_, err := l.house.Release(t.Context(), house.ReleaseRequest{ZoneIDs: l.ids("c.main"), Off: true})
	must(t, err)
	l.eventually("only b is linked", func() bool { return len(l.house.LinkedZones()) == 1 })
	l.Hold(&before, m.keep)
	must(t, l.Suspend(t.Context(), true, m.keep))
	if len(l.links()) != 2 || len(m.zones()) != 2 {
		t.Errorf("links %+v, kept %+v", l.links(), m.zones())
	}
	l.Continue()
	l.wantHears("input:tuner", "a.main", "b.main", "c.main")
	l.wantNoLinks(m)
}

func TestSuspendRefuses(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{4000, 4000}}, sim.RXA6A)
	l.play("one", "a.main")
	s := l.interrupt(l.interruption(4000*time.Second, "a.main"))
	l.wantHears("two", "a.main")
	err := l.Suspend(t.Context(), false, nil)
	if !errors.Is(err, store.ErrInvalid) || !strings.Contains(err.Error(), "an announcement is playing") {
		t.Errorf("during an announcement: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if err := l.Suspend(ctx, true, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a patient one: %v", err)
	}
	must(t, l.available())
	_, err = l.Stop(t.Context(), StopRequest{ZoneIDs: l.ids("a.main")})
	must(t, err)
	l.wantDone(s, false)
}

// Whoever waits for others hears at once why it doesn't work.
func TestSuspendDuringAnAction(t *testing.T) {
	l := newLab(t, labOptions{change: func(_ string, o *sim.Options) { o.PowerOnDelay = 500 * time.Millisecond }}, sim.RXA6A)
	first, second := make(chan error, 1), make(chan error, 1)
	go func() {
		_, err := l.Play(t.Context(), PlayRequest{ZoneIDs: l.ids("a.main"), Item: l.album("one")})
		first <- err
	}()
	l.eventually("the zone turns on", func() bool { return len(l.sims["a"].CallsTo("main/setPower")) > 0 })
	go func() {
		_, err := l.Interrupt(t.Context(), l.interruption(time.Second, "a.main"))
		second <- err
	}()
	l.eventually("the second waits", func() bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		return len(l.interruptions) > 0 || len(l.actions) > 0
	})
	must(t, l.Suspend(t.Context(), true, nil))
	if err := <-first; err != nil && !errors.Is(err, house.ErrTesting) {
		t.Errorf("the first: %v", err)
	}
	if err := <-second; err != nil && !errors.Is(err, house.ErrTesting) {
		t.Errorf("the second: %v", err)
	}
	if n := l.owned(); n > 0 {
		t.Errorf("%d streams", n)
	}
	l.Continue()
}
