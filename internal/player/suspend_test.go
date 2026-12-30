package player

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/house"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/sim"
	"github.com/ethanpil/yamusi/internal/store"
)

func (l *lab) suspend() *Suspended {
	l.t.Helper()
	was, err := l.Suspend(l.t.Context(), false, nil)
	must(l.t, err)
	if n := l.owned(); n > 0 {
		l.t.Errorf("%d streams still play", n)
	}
	return was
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

	was := l.suspend()
	l.wantHears("", "a.main", "b.main", "c.main")
	// Zone b goes off, because yamusi woke it for the link.
	if !l.zone("a.main").On || !l.zone("c.main").On || l.zone("b.main").On || len(was.Linked.Zones) > 0 {
		t.Errorf("zones %+v and %+v, linked %+v", l.zone("a.main"), l.zone("c.main"), was.Linked)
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
		"suspend":   func() error { _, err := l.Suspend(ctx, true, nil); return err },
	} {
		if err := command(); !errors.Is(err, house.ErrTesting) {
			t.Errorf("%s: %v", name, err)
		}
	}

	l.Continue(was)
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
	l.Continue(l.suspend())
	if n := len(l.resumables()); n != len(fixtures) {
		t.Errorf("%d can be resumed, want %d", n, len(fixtures))
	}

	// Later, there are only as many as ever, also after a restart.
	l.play("one", "a.main", "b.main")
	l.Continue(l.suspend())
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
	l.Hold()
	if _, err := l.Play(t.Context(), PlayRequest{ZoneIDs: l.ids("a.main"), Item: l.album("one")}); !errors.Is(err, house.ErrTesting) {
		t.Errorf("held: %v", err)
	}
	was := l.suspend()
	if _, err := l.Suspend(t.Context(), true, nil); !errors.Is(err, house.ErrTesting) {
		t.Errorf("a second one: %v", err)
	}
	l.Continue(was)
	l.play("one", "a.main")
	l.Hold()
	l.Continue(nil)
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
	left := l.suspend()
	loan, err := l.house.Lend(t.Context())
	must(t, err)
	alone := &Player{house: l.house, log: slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelWarn}))}
	if zones := alone.levelsBack(t.Context(), was.Zones, &since); len(zones) != 1 {
		t.Errorf("zones that wait: %v", zones)
	}
	loan.Return(t.Context())
	l.Continue(left)
	if log.Len() > 0 {
		t.Errorf("log:\n%s", log.String())
	}
}

// A tuner that another receiver plays through a link comes back by itself.
func TestSuspendLinksAgain(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602)
	_, err := l.Play(t.Context(), PlayRequest{ZoneIDs: l.ids("a.main", "b.main"), Item: model.PlayItem{Kind: "input", ID: l.id("a") + ".tuner"}})
	must(t, err)
	l.wantHears("input:tuner", "a.main", "b.main")
	l.eventually("yamusi sees the link", func() bool { return len(l.house.LinkedZones()) == 1 })
	kept := false
	was, err := l.Suspend(t.Context(), false, func(s *Suspended) error {
		kept = l.sims["a"].State().Link.Group != "" && len(s.Linked.Zones) == 1
		return nil
	})
	must(t, err)
	if !kept {
		t.Error("the link wasn't kept before it ended")
	}
	l.eventually("the link is gone", func() bool { return l.sims["a"].State().Link.Group == "" })
	loan, err := l.house.Lend(t.Context())
	must(t, err)
	loan.Return(t.Context())
	done := make(chan struct{})
	was.Done = func() { close(done) }
	l.Continue(was)
	l.wantHears("input:tuner", "a.main", "b.main")
	<-done

	// Another test can begin before the link is back.
	first := l.suspend()
	l.mu.Lock()
	l.returning = first
	l.mu.Unlock()
	l.Continue(nil)
	second := l.suspend()
	if len(second.Linked.Zones) != 1 {
		t.Errorf("links %+v", second.Linked)
	}
	l.Continue(second)
	l.wantHears("input:tuner", "a.main", "b.main")
	l.eventually("it is over", func() bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		return l.returning == nil && len(l.actions) == 0
	})

	// Unless somebody chose something else meanwhile.
	was = l.suspend()
	loan, err = l.house.Lend(t.Context())
	must(t, err)
	l.sims["b"].SetPowerByRemote("main", false)
	loan.Return(t.Context())
	l.Continue(was)
	time.Sleep(300 * time.Millisecond)
	if l.zone("b.main").On && l.zone("b.main").Hears == "" {
		t.Errorf("zone %+v", l.zone("b.main"))
	}
}

func TestSuspendRefuses(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{4000, 4000}}, sim.RXA6A)
	l.play("one", "a.main")
	s := l.interrupt(l.interruption(4000*time.Second, "a.main"))
	l.wantHears("two", "a.main")
	_, err := l.Suspend(t.Context(), false, nil)
	if !errors.Is(err, store.ErrInvalid) || !strings.Contains(err.Error(), "an announcement is playing") {
		t.Errorf("during an announcement: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if _, err := l.Suspend(ctx, true, nil); !errors.Is(err, context.DeadlineExceeded) {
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
	was, err := l.Suspend(t.Context(), true, nil)
	must(t, err)
	if err := <-first; err != nil && !errors.Is(err, house.ErrTesting) {
		t.Errorf("the first: %v", err)
	}
	if err := <-second; err != nil && !errors.Is(err, house.ErrTesting) {
		t.Errorf("the second: %v", err)
	}
	if n := l.owned(); n > 0 {
		t.Errorf("%d streams", n)
	}
	l.Continue(was)
}
