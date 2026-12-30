package house

import (
	"context"
	"errors"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/musiccast/sim"
	"github.com/ethanpil/yamusi/internal/musiccast/upnp"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
	"github.com/ethanpil/yamusi/internal/store"
)

// sleepSoon stores timers, as if yamusi had been off since then.
func (l *lab) sleepSoon(timers map[string]time.Time) {
	l.t.Helper()
	db, err := store.Open(l.t.Context(), l.path)
	must(l.t, err)
	_, err = memorySetting.Update(l.t.Context(), db, func(m *memory) error {
		if m.Sleep == nil {
			m.Sleep = map[string]time.Time{}
		}
		for zone, at := range timers {
			m.Sleep[l.id(zone)] = at
		}
		return nil
	})
	must(l.t, err)
	must(l.t, db.Close())
}

func (l *lab) timer(zone string) *time.Time {
	z, _ := l.Zone(l.id(zone))
	return z.SleepAt
}

// TestSleepTimerWaitsForEveryone: one receiver can take much longer to answer after a start than another.
func TestSleepTimerWaitsForEveryone(t *testing.T) {
	for name, power := range map[string]time.Duration{"answers soon": 10 * time.Second, "answers late": 100 * time.Millisecond} {
		t.Run(name, func(t *testing.T) {
			l := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602)
			for _, r := range l.sims {
				r.SetInputByRemote("main", "hdmi1")
				r.SetPowerByRemote("main", true)
			}
			l.stop()
			up := time.Now().Add(-time.Minute)
			l.sleepSoon(map[string]time.Time{"a.main": up, "b.main": up})
			l.sims["b"].SetOffline(true)
			p := quick
			p.power = power
			l.open(labOptions{noWait: true, pace: &p})
			l.eventually("a answers", func() bool { r, _ := l.Receiver(l.id("a")); return r.Online })
			if power < time.Second {
				l.eventually("the zone that answers is off", func() bool { return !l.zone("a.main").On })
				if l.timer("b.main") == nil {
					t.Error("the timer is lost")
				}
			} else {
				time.Sleep(200 * time.Millisecond)
			}
			l.sims["b"].SetOffline(false)
			l.eventually("both are off", func() bool { return !l.zone("a.main").On && !l.zone("b.main").On })
			l.eventually("the timers ended", func() bool { return l.timer("a.main") == nil && l.timer("b.main") == nil })
		})
	}
}

func TestSleepTimerTriesAgain(t *testing.T) {
	setup := func(t *testing.T, o Options, late time.Duration) *lab {
		l := newLab(t, labOptions{}, sim.RXS602)
		l.sims["a"].SetPowerByRemote("main", true)
		l.stop()
		l.sleepSoon(map[string]time.Time{"a.main": time.Now().Add(-late)})
		p := quick
		p.react = 200 * time.Millisecond
		l.open(labOptions{pace: &p, options: o})
		return l
	}
	t.Run("alone", func(t *testing.T) {
		l := newLab(t, labOptions{}, sim.RXS602)
		l.sims["a"].SetPowerByRemote("main", true)
		l.sims["a"].Refuse("main/setPower", yxc.CodeInternalError, 2)
		l.stop()
		l.sleepSoon(map[string]time.Time{"a.main": time.Now().Add(-time.Minute)})
		l.open(labOptions{})
		l.eventually("the zone is off", func() bool { return !l.zone("a.main").On })
		l.eventually("the timer ended", func() bool { return l.timer("a.main") == nil })
	})
	t.Run("ended by a person", func(t *testing.T) {
		var asked atomic.Int32
		l := setup(t, Options{OnSleep: func(_ context.Context, zones []string) []string { asked.Add(1); return zones }}, time.Minute)
		l.eventually("it tries again", func() bool { return asked.Load() >= 2 })
		if l.timer("a.main") == nil {
			t.Error("the timer is lost")
		}
		must(t, l.SetSleep(t.Context(), l.ids("a.main"), 0))
		time.Sleep(100 * time.Millisecond) // One may be on its way.
		n := asked.Load()
		time.Sleep(3 * l.pace.retryMax)
		if asked.Load() != n {
			t.Error("it goes on after the timer was ended")
		}
	})
	// Whoever plays something after the time was up is awake.
	for name, wake := range map[string]func(l *lab) error{
		"played by a person": func(l *lab) error {
			_, err := l.Connect(l.t.Context(), ConnectRequest{ZoneIDs: l.ids("a.main")})
			return err
		},
		"turned on by a person": func(l *lab) error {
			_, err := l.PowerOn(l.t.Context(), l.ids("a.main"), "")
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			var asked atomic.Int32
			l := setup(t, Options{OnSleep: func(_ context.Context, zones []string) []string { asked.Add(1); return zones }}, time.Minute)
			l.eventually("it tries again", func() bool { return asked.Load() >= 2 })
			must(t, wake(l))
			if l.timer("a.main") != nil {
				t.Error("the timer goes on")
			}
			time.Sleep(100 * time.Millisecond) // One may be on its way.
			n := asked.Load()
			time.Sleep(3 * l.pace.retryMax)
			if asked.Load() != n {
				t.Error("it still turns the zone off")
			}
		})
	}
	t.Run("not during an action", func(t *testing.T) {
		l := setup(t, Options{OnSleep: func(_ context.Context, zones []string) []string { return zones }}, time.Minute)
		timers := map[string]time.Time{l.id("a.main"): *l.timer("a.main")}
		d, err := l.find(l.id("a"))
		must(t, err)
		busy := func(yes bool) {
			l.mu.Lock()
			defer l.mu.Unlock()
			d.busy = yes
		}
		busy(true)
		defer busy(false)
		if ready, silent := l.drowsyZones(t.Context(), timers, true); len(ready) != 0 || len(silent) != 1 {
			t.Errorf("ready %v, silent %v", ready, silent)
		}
		if ready, _ := l.drowsyZones(t.Context(), timers, false); len(ready) != 1 {
			t.Errorf("the first time: ready %v", ready)
		}
	})
	t.Run("a new timer stays", func(t *testing.T) {
		l := newLab(t, labOptions{}, sim.RXS602)
		must(t, l.SetSleep(t.Context(), l.ids("a.main"), 10))
		_, err := l.Connect(t.Context(), ConnectRequest{ZoneIDs: l.ids("a.main")})
		must(t, err)
		if l.timer("a.main") == nil {
			t.Error("the timer is lost")
		}
	})
	t.Run("not forever", func(t *testing.T) {
		l := setup(t, Options{OnSleep: func(_ context.Context, zones []string) []string { return zones }}, sleepGrace-time.Second)
		l.eventually("it gives up", func() bool { return l.timer("a.main") == nil })
		l.wantOn(true, "a.main")
	})
}

// movingFinder finds no UPnP service at first, and then one at another address.
type movingFinder struct {
	quietFinder
	missing atomic.Int32
	moved   atomic.Bool
}

const newService = "http://127.0.0.2:9/moved"

func (f *movingFinder) Describe(ctx context.Context, host string) (upnp.Device, error) {
	found, err := f.quietFinder.Describe(ctx, host)
	if f.moved.Load() {
		found.AVTransport.URL = newService
	}
	if f.missing.Add(-1) >= 0 {
		found.AVTransport = upnp.Service{}
	}
	return found, err
}

// TestServiceMovesInARestart: a receiver answers before its UPnP service does, which can have another address then.
func TestServiceMovesInARestart(t *testing.T) {
	f := &movingFinder{quietFinder: quietFinder{upnp.NewFinder(slog.New(slog.DiscardHandler))}}
	l := newLab(t, labOptions{options: Options{Finder: f}}, sim.RXS602)
	l.sims["a"].SetOffline(true)
	l.eventually("it is offline", func() bool { return !l.Receivers()[0].Online })
	f.missing.Store(2)
	f.moved.Store(true)
	l.sims["a"].SetOffline(false)
	l.eventually("the new address is known", func() bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		return l.devices[0].service.URL == newService
	})
}

func TestRemovedReceiverFromTheSettings(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXS602)
	addr := l.sims["a"].Addr()
	l.stop()
	fixed := labOptions{options: Options{Receivers: []string{addr}}}
	l.open(fixed)
	must(t, l.Forget(t.Context(), l.id("a")))
	time.Sleep(10 * l.pace.retryMax)
	if n := len(l.Receivers()); n != 0 {
		t.Errorf("%d receivers after it was removed", n)
	}
	_, err := l.Add(t.Context(), addr)
	must(t, err)
	if n := len(l.Receivers()); n != 1 {
		t.Errorf("%d receivers after a person added it", n)
	}
	must(t, l.Forget(t.Context(), l.id("a")))
	l.stop()
	l.open(fixed) // Waits until it is there.
}

// TestLateReport: a look at a receiver can still run when somebody removes it.
func TestLateReport(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXS602)
	d, err := l.find(l.id("a"))
	must(t, err)
	must(t, l.Forget(t.Context(), d.id))
	if err := l.greet(t.Context(), d); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
	saved, err := l.store.Receivers(t.Context())
	must(t, err)
	if len(saved) != 0 {
		t.Errorf("it is back: %+v", saved)
	}
	r, err := l.Add(t.Context(), l.sims["a"].Addr())
	must(t, err)
	if !r.Online {
		t.Errorf("after a person added it: %+v", r)
	}
}

func TestOwnsNothingAfterAFailure(t *testing.T) {
	p := quick
	p.react = 300 * time.Millisecond
	l := newLab(t, labOptions{pace: &p}, sim.RXS602)
	l.sims["a"].Refuse("main/setPower", yxc.CodeInternalError, -1)
	if _, err := l.Connect(t.Context(), ConnectRequest{ZoneIDs: l.ids("a.main")}); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("got %v", err)
	}
	if w := l.snapshot(); len(w.owned) != 0 {
		t.Errorf("owned: %v", w.owned)
	}
}

// TestSilentGroupAfterRestart: nobody else looks after a group that is complete, but plays nothing.
func TestSilentGroupAfterRestart(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602)
	route := l.play("one", ConnectRequest{ZoneIDs: l.ids("a.main", "b.main")}).Route
	l.stop()
	l.sims[l.short([]string{route.LeaderZoneID})[0][:1]].PressByRemote(yxc.PlaybackStop)
	l.open(labOptions{})
	l.eventually("the group is gone", func() bool {
		return l.sims["a"].State().Link.Role == yxc.RoleNone && l.sims["b"].State().Link.Role == yxc.RoleNone
	})
}

// TestGroupsInUse: a group whose leader is away isn't in use, so it can still turn out to be a leftover.
func TestGroupsInUse(t *testing.T) {
	w := build(fixture(t, sim.RXS602))
	r := w.receivers[0]
	r.link = link{role: yxc.RoleServer, group: "G", zone: yxc.ZoneMain}
	r.zones[0].on, r.zones[0].input = true, yxc.InputServer
	if w.sounds("G") {
		t.Error("a silent group counts")
	}
	w.owned[r.id] = true // Also if it is paused.
	if !w.sounds("G") || w.sounds("H") {
		t.Error("yamusi's music doesn't count")
	}
	r.online = false
	if w.sounds("G") {
		t.Error("a leader that is away counts")
	}
}

// TestOwnsNothingAfterTheSecondAttempt: the first attempt reached a zone, but the action ended before the music.
func TestOwnsNothingAfterTheSecondAttempt(t *testing.T) {
	p := quick
	p.react = 300 * time.Millisecond
	l := newLab(t, labOptions{pace: &p}, sim.RXA6A, sim.RXS602)
	for _, r := range l.sims {
		r.SetInputByRemote("main", yxc.InputServer)
		r.SetPowerByRemote("main", true)
	}
	ctx, cancel := context.WithCancel(t.Context())
	attempts, owned := 0, 0
	_, err := l.change(ctx, l.ids("a.main", "b.main"), "", manner{}, func(w *world, zones []string) planner {
		attempts++
		again := attempts > 1
		if again {
			owned = len(w.owned)
			cancel()
		}
		return func(c choices) *draft {
			d := planConnect(w, connectTask{zones: zones, input: yxc.InputServer}, c)
			if d != nil && !again {
				d.steps = nil // Nobody links them.
			}
			return d
		}
	})
	if !errors.Is(err, context.Canceled) || attempts != 2 || owned != 1 {
		t.Fatalf("error %v after %d attempts, the second with %d receivers", err, attempts, owned)
	}
	if w := l.snapshot(); len(w.owned) != 0 {
		t.Errorf("owned: %v", w.owned)
	}
}

// TestStopStaysSilent: a zone goes back to its earlier input after a link, but not to the station that played there.
func TestStopStaysSilent(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602)
	l.sims["b"].PlayByOtherApp("main", "net_radio", "Night Jazz", 0)
	l.eventually("the station plays", func() bool { return l.zone("b.main").Input == "net_radio" })
	zones := l.ids("a.main", "b.main")
	l.play("one", ConnectRequest{ZoneIDs: zones})
	_, err := l.Release(t.Context(), ReleaseRequest{ZoneIDs: zones})
	must(t, err)
	l.eventually("it has its input back", func() bool { return l.zone("b.main").Input == "net_radio" })
	l.wantHears("", "b.main")
}
