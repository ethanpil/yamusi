package house

import (
	"context"
	"errors"
	"log/slog"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/model"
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

// TestSleepTimerWaitsForSongs: the player says when songs end, and the house does the rest.
func TestSleepTimerWaitsForSongs(t *testing.T) {
	// asleep is a house that was off since the timer of its zone was up, with a player that says when the song ends.
	asleep := func(t *testing.T, at time.Duration, wait songWait, end func() (time.Time, bool)) *lab {
		l := newLab(t, labOptions{}, sim.RXS602)
		l.turnOn("a.main")
		l.stop()
		db, err := store.Open(t.Context(), l.path)
		must(t, err)
		_, err = memorySetting.Update(t.Context(), db, func(m *memory) error {
			m.Sleep = map[string]time.Time{l.id("a.main"): time.Now().Add(at)}
			m.SleepSongs = map[string]songWait{l.id("a.main"): wait}
			return nil
		})
		must(t, err)
		must(t, db.Close())
		l.open(labOptions{options: Options{SongEnds: func(zones []string) map[string]time.Time {
			ends := map[string]time.Time{}
			if at, plays := end(); plays {
				ends[zones[0]] = at
			}
			return ends
		}}})
		return l
	}
	later := func() time.Time { return time.Now().Add(time.Hour) }
	t.Run("until it is over", func(t *testing.T) {
		var over atomic.Bool
		l := asleep(t, -time.Hour, songWait{Latest: later()}, func() (time.Time, bool) { return later(), !over.Load() })
		time.Sleep(4 * l.pace.active)
		l.wantOn(true, "a.main")
		over.Store(true)
		l.eventually("the zone is off", func() bool { return !l.zone("a.main").On })
		l.eventually("the timer ended", func() bool { return l.timer("a.main") == nil })
	})
	t.Run("not forever", func(t *testing.T) {
		l := asleep(t, -time.Hour, songWait{Latest: time.Now().Add(-time.Minute), Ends: later()}, func() (time.Time, bool) { return later(), true })
		l.eventually("the zone is off", func() bool { return !l.zone("a.main").On })
	})
	t.Run("a song that ended a moment ago", func(t *testing.T) {
		l := asleep(t, -time.Hour, songWait{Latest: later(), Ends: time.Now().Add(-time.Minute)}, func() (time.Time, bool) { return time.Time{}, false })
		l.eventually("the zone is off", func() bool { return !l.zone("a.main").On })
	})
	t.Run("too late", func(t *testing.T) {
		l := asleep(t, -2*time.Hour, songWait{Latest: later(), Ends: time.Now().Add(-time.Hour)}, func() (time.Time, bool) { return time.Time{}, false })
		l.eventually("it gives up", func() bool { return l.timer("a.main") == nil })
		l.wantOn(true, "a.main")
	})
	t.Run("people and announcements", func(t *testing.T) {
		l := asleep(t, -time.Hour, songWait{Latest: later()}, func() (time.Time, bool) { return later(), true })
		_, err := l.Connect(t.Context(), ConnectRequest{ZoneIDs: l.ids("a.main"), Brief: true})
		must(t, err)
		if l.timer("a.main") == nil {
			t.Error("an announcement ended the timer")
		}
		_, err = l.Connect(t.Context(), ConnectRequest{ZoneIDs: l.ids("a.main")})
		must(t, err)
		if l.timer("a.main") != nil {
			t.Error("the timer goes on")
		}
		// A new timer leaves nothing of the old one.
		must(t, l.SleepAfterSong(t.Context(), l.ids("a.main"), 0))
		must(t, l.SetSleep(t.Context(), l.ids("a.main"), 30))
		if z, _ := l.Zone(l.id("a.main")); z.SleepAfterSong || z.SleepAt == nil {
			t.Errorf("zone: %+v", z)
		}
	})
}

// Whoever lets paused music go on is awake. But if the timer waits for the end of that song, it still does.
func TestResumedMusicEndsLateTimers(t *testing.T) {
	l := newLab(t, labOptions{options: Options{SongEnds: func(zones []string) map[string]time.Time {
		ends := map[string]time.Time{}
		for _, id := range zones {
			ends[id] = time.Now().Add(time.Hour)
		}
		return ends
	}}}, sim.RXS602, sim.RXS602)
	l.turnOn("a.main")
	l.turnOn("b.main")
	l.sims["a"].Refuse("main/setPower", yxc.CodeInternalError, -1)
	must(t, l.SleepAfterSong(t.Context(), l.ids("b.main"), 0))
	l.remember(t.Context(), func(m *memory) { m.Sleep[l.id("a.main")] = time.Now() })
	signal(l.sleepers)
	l.eventually("the zone can't go off", func() bool { return len(l.sims["a"].CallsTo("main/setPower")) > 0 })
	if l.timer("a.main") == nil {
		t.Fatal("the timer is over already")
	}
	l.Resumed(l.ids("a.main", "b.main"))
	l.eventually("the timer is over", func() bool { return l.timer("a.main") == nil })
	if l.timer("b.main") == nil {
		t.Error("the timer doesn't wait for the song anymore")
	}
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

// TestErrorOvertakesAnAnswer: a look can still wait for its last answers when the music fails. Its first one says "play".
func TestErrorOvertakesAnAnswer(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXS602)
	l.stop() // The test does all looks itself.
	d, err := l.find(l.id("a"))
	must(t, err)
	d.online = true
	look := func() live {
		playing := &yxc.PlayInfo{Input: yxc.InputServer, Playback: yxc.PlaybackPlay}
		return live{zones: d.live.zones, funcs: d.live.funcs, dist: d.live.dist, play: playing, playAsked: l.now(), playAt: l.now()}
	}
	problem := yxc.PlayErrorUnavailable
	for name, keep := range map[string]func(next live){
		"player":     func(next live) { l.keepPlayer(d, next) },
		"everything": func(next live) { l.keep(d, next, next.playAsked) },
	} {
		slow := look()
		time.Sleep(time.Millisecond)
		l.handleEvent(netip.Addr{}, &yxc.Event{DeviceID: d.id, NetUSB: &yxc.NetUSBEvent{PlayError: &problem}})
		keep(slow)
		if d.live.playError == "" {
			t.Errorf("%s: the error is lost", name)
		}
		time.Sleep(time.Millisecond)
		keep(look())
		if d.live.playError != "" {
			t.Errorf("%s: it plays again, but the error stays", name)
		}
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

// TestRemoteDuringAnAction: zones that nobody selected can be part of a plan so that their music goes on. Somebody can
// choose something else there after the plan was made.
func TestRemoteDuringAnAction(t *testing.T) {
	av1 := func(l *lab, zone string) {
		name, key, _ := strings.Cut(zone, ".")
		l.sims[name].SetInputByRemote(key, "av1")
	}
	off := func(l *lab, zone string) {
		name, key, _ := strings.Cut(zone, ".")
		l.sims[name].SetPowerByRemote(key, false)
	}
	for name, test := range map[string]struct {
		press func(l *lab, zone string)
		// switched is the zone in which somebody does that, and rest the one that goes on.
		switched, rest string
		hears          string
		// late presses while yamusi works: as soon as a receiver got a request. Otherwise, that happens right before the first one.
		receiver, late string
	}{
		"the new leader":                    {av1, "a.main", "c.main", "input:av1", "", ""},
		"the new leader, after a step":      {av1, "a.main", "c.main", "input:av1", "a", "dist/setClientInfo"},
		"the new leader, before the link":   {av1, "a.main", "c.main", "input:av1", "a", "main/setInput"},
		"the new leader is off before that": {off, "a.main", "c.main", "", "a", "main/setInput"},
		"a client":                          {av1, "c.main", "a.main", "input:av1", "", ""},
		"a client is turned off":            {off, "c.main", "a.main", "", "", ""},
		"a client, after a step":            {av1, "c.main", "a.main", "input:av1", "b", "dist/stopDistribution"},
		"turned off, after a step":          {off, "c.main", "a.main", "", "b", "dist/stopDistribution"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel() // They mostly wait.
			l := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602, sim.RXS602)
			l.play("song", ConnectRequest{ZoneIDs: l.ids("b.main", "a.main", "c.main"), ReceiverID: l.id("b")})
			l.wantHears("song", "b.main", "a.main", "c.main")
			req := ConnectRequest{ZoneIDs: l.ids("b.main"), Input: "hdmi1"}
			var pressing sync.WaitGroup
			press := sync.OnceFunc(func() {
				if test.late == "" {
					test.press(l, test.switched)
					return
				}
				l.sims[test.receiver].ForgetCalls()
				for _, r := range l.sims {
					r.ChangeQuirks(func(q *sim.Quirks) { q.Delay = 100 * time.Millisecond }) // Or the press comes too late.
				}
				pressing.Go(func() {
					for len(l.sims[test.receiver].CallsTo(test.late)) == 0 && t.Context().Err() == nil {
						time.Sleep(time.Millisecond)
					}
					test.press(l, test.switched)
				})
			})
			var before Saved
			atOnce := false
			req.Before = func(now Saved) {
				before = now
				press() // The plan is made, but nothing was done yet.
				known := !slices.ContainsFunc(now.Zones, func(z SavedZone) bool { return z.ID == l.id(test.switched) })
				atOnce = atOnce || known && len(l.sims["b"].CallsTo("dist/stopDistribution")) == 0
			}
			t.Cleanup(pressing.Wait)
			result, err := l.Connect(t.Context(), req)
			must(t, err)
			if len(result.Failed) > 0 {
				t.Errorf("problems for people: %+v", result.Failed)
			}
			if test.late == "" && !atOnce {
				t.Error("yamusi began to change receivers with an old plan")
			}
			for _, m := range result.Moves {
				l.start("song", &Result{Route: &m.Route})
			}
			l.wantHears("song", test.rest)
			l.wantHears("input:hdmi1", "b.main")
			l.wantHears(test.hears, test.switched)
			l.wantPolite()

			// It also stays when the zones go back, such as after an announcement.
			var zones []string
			for _, z := range result.Before.Zones {
				zones = append(zones, z.ID)
			}
			if len(before.Zones) != len(zones) {
				t.Errorf("the caller has %d zones to put back, want %q", len(before.Zones), l.short(zones))
			}
			since := l.Save(zones)
			_, err = l.Restore(t.Context(), RestoreRequest{To: result.Before, Since: &since, Music: l.ids("b")})
			must(t, err)
			if z := l.zone(test.switched); z.Hears != test.hears || z.On != (test.hears != "") {
				t.Errorf("%s hears %q and on is %v, although somebody chose something else", test.switched, z.Hears, z.On)
			}
		})
	}
}

// TestProblemIsNobodysChoice: a zone that nobody selected gets its own input back when linking fails. Yamusi did that, so
// the zone still goes back to its music later.
func TestProblemIsNobodysChoice(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602, sim.RXS602)
	l.sims["c"].SetInputByRemote("main", "av1")
	l.sims["a"].SetInputByRemote("main", "av1")
	l.play("song", ConnectRequest{ZoneIDs: l.ids("b.main", "a.main", "c.main"), ReceiverID: l.id("b")})
	l.wantHears("song", "b.main", "a.main", "c.main")
	req := ConnectRequest{ZoneIDs: l.ids("b.main"), Input: "hdmi1"}
	req.Before = func(Saved) {
		for _, name := range []string{"a", "c"} {
			l.sims[name].Refuse("dist/startDistribution", yxc.CodeInternalError, -1)
		}
	}
	result, err := l.Connect(t.Context(), req)
	must(t, err)
	if len(result.Failed) == 0 || len(result.Before.Zones) != 3 {
		t.Errorf("failed %+v, and %d zones to put back, want 3", result.Failed, len(result.Before.Zones))
	}
}

// TestLinkStaysForOthers: a zone on HDMI goes on when Main leaves that input, and needs no change for that. So the receiver
// stays in its group, or the zone that follows would fall silent for a moment.
func TestLinkStaysForOthers(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602)
	l.sims["a"].SetInputByRemote("main", "hdmi1")
	l.sims["a"].SetInputByRemote("zone4", "hdmi1")
	l.play("song", ConnectRequest{ZoneIDs: l.ids("b.main", "a.zone3"), ReceiverID: l.id("b")})
	l.wantHears("song", "b.main", "a.zone3")
	l.sims["a"].ForgetCalls()
	result, err := l.Connect(t.Context(), ConnectRequest{ZoneIDs: l.ids("a.main", "b.main"), Keep: l.id("b")})
	must(t, err)
	if result.Route.Restart {
		t.Error("the music starts again")
	}
	if calls := l.sims["a"].CallsTo("dist/setClientInfo"); len(calls) > 0 {
		t.Errorf("the group was built again: %+v", calls)
	}
	l.wantHears("song", "a.main", "a.zone3", "b.main")
	l.wantHears("input:hdmi1", "a.zone4")
}

// TestAnotherInputLeavesTheMusicOurs: Main goes on with the TV of its receiver, and Zone 2 with yamusi's music from the same
// receiver, which still counts as yamusi's.
func TestAnotherInputLeavesTheMusicOurs(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A)
	l.play("song", ConnectRequest{ZoneIDs: l.ids("a.main", "a.zone2")})
	l.wantHears("song", "a.main", "a.zone2")
	result, err := l.Connect(t.Context(), ConnectRequest{ZoneIDs: l.ids("a.main"), Input: "hdmi1", Keep: l.id("a")})
	must(t, err)
	l.wantHears("song", "a.zone2")
	if len(result.Moves)+len(result.Ended) > 0 || !l.snapshot().owned[l.id("a")] {
		t.Errorf("moves %+v, ended %v, owned %v", result.Moves, result.Ended, l.snapshot().owned)
	}
}

// awaitFirstLook waits until the house has looked at a receiver on its own. With a slow pace, nothing disturbs a test after that.
func (l *lab) awaitFirstLook(name string) {
	l.t.Helper()
	d, err := l.find(l.id(name))
	must(l.t, err)
	time.Sleep(100 * time.Millisecond) // Until it is due.
	l.eventually("the first look began", func() bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		return !d.due.all
	})
	l.LookAgain(l.t.Context(), l.ids(name+".main")) // This waits for the first one.
}

// TestNobodyCutsRequestsOff: a receiver goes on with a request that nobody waits for anymore, so the next one must wait for it.
func TestNobodyCutsRequestsOff(t *testing.T) {
	p := quick
	p.active, p.idle = time.Hour, time.Hour // Or a poll could have the turn when somebody leaves.
	l := newLab(t, labOptions{pace: &p}, sim.RXA6A)
	l.awaitFirstLook("a")
	l.sims["a"].SetInputByRemote("main", "net_radio")
	l.sims["a"].PlayByOtherApp("main", "net_radio", "Song", time.Hour)
	d, err := l.find(l.id("a"))
	must(t, err)
	l.eventually("there is a cover", func() bool {
		l.LookAgain(t.Context(), l.ids("a.main"))
		address, _, own := l.currentArt(d)
		return address != "" && own == artOnReceiver
	})
	found, err := l.describe(t.Context(), l.sims["a"].Addr())
	must(t, err)
	l.sims["a"].ChangeQuirks(func(q *sim.Quirks) { q.Delay = 150 * time.Millisecond })
	for _, tt := range []struct {
		name string
		ask  func(context.Context) error
	}{
		{"presets", func(ctx context.Context) error { _, err := l.Presets(ctx, l.id("a")); return err }},
		{"what was sent", func(ctx context.Context) error {
			return l.push(ctx, d, func(ctx context.Context, t *upnp.Transport) error { _, err := t.GetTransportInfo(ctx); return err })
		}},
		{"a cover", func(ctx context.Context) error { _, err := l.Art(ctx, l.id("a")); return err }},
		{"its name", func(ctx context.Context) error { _, err := l.describe(ctx, l.sims["a"].Addr()); return err }},
		{"everything", func(ctx context.Context) error {
			must(t, l.Forget(t.Context(), l.id("a")))
			_, err := l.adopt(ctx, found, byPerson)
			return err
		}},
	} {
		ctx, leave := context.WithCancel(t.Context())
		answer := make(chan error, 1)
		go func() { answer <- tt.ask(ctx) }()
		time.Sleep(75 * time.Millisecond) // Until the receiver works on it.
		leave()
		if err := <-answer; err != nil {
			t.Errorf("%s: %v", tt.name, err)
		}
		_, err := l.adopt(t.Context(), found, byPerson)
		must(t, err)
		_, err = l.Presets(t.Context(), l.id("a"))
		must(t, err)
	}
	l.wantPolite()
}

// leftFinder is a search during which somebody closes the page.
type leftFinder struct {
	quietFinder
	leave context.CancelFunc
	cut   error
}

func (f *leftFinder) Search(ctx context.Context, _ time.Duration) ([]upnp.Device, error) {
	f.leave()
	f.cut = ctx.Err()
	return nil, f.cut
}

// TestNobodyCutsASearchOff: receivers may be describing themselves at that moment.
func TestNobodyCutsASearchOff(t *testing.T) {
	ctx, leave := context.WithCancel(t.Context())
	finder := &leftFinder{quietFinder: quietFinder{upnp.NewFinder(slog.New(slog.DiscardHandler))}, leave: leave}
	l := newLab(t, labOptions{options: Options{Finder: finder}}, sim.RXS602)
	if err := l.Search(ctx); !errors.Is(err, context.Canceled) || finder.cut != nil {
		t.Errorf("got %v, and the search got %v", err, finder.cut)
	}
}

// TestPartyModeEndedByRemote: party mode that people turn on later is theirs, although yamusi had turned it on once.
func TestPartyModeEndedByRemote(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXS602)
	r := l.sims["a"]
	r.SetInputByRemote(yxc.Zone2, "av3")
	both := ConnectRequest{ZoneIDs: l.ids("a.main", "a.zone2")}
	l.play("one", both)
	l.knows(func(w *world) bool { return w.receivers[0].partyIsOurs })
	r.SetPartyModeByRemote(false)
	l.eventually("the house forgets that it turned party mode on", func() bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		return len(l.memory.Party) == 0
	})
	r.SetPartyModeByRemote(true)
	l.knows(func(w *world) bool { return w.receivers[0].party })
	l.play("two", both)
	l.wantHears("two", "a.main", "a.zone2")
	_, err := l.Release(t.Context(), ReleaseRequest{ZoneIDs: both.ZoneIDs})
	must(t, err)
	l.wantHears("", "a.main", "a.zone2")
	l.wantParty(true)
}

// TestMusicOfAnotherAppStaysTheirs: it can't move to another receiver, so nobody may stop its receiver without a question.
func TestMusicOfAnotherAppStaysTheirs(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A, sim.RXA6A)
	l.sims["a"].PlayByOtherApp("main", yxc.InputServer, "Theirs", time.Hour)
	l.knows(func(w *world) bool { return len(w.listeners(source{l.id("a"), yxc.InputServer})) == 1 })
	theirs := l.zone("a.main").Hears
	_, err := l.Connect(t.Context(), ConnectRequest{ZoneIDs: l.ids("b.main"), Keep: l.id("a")})
	must(t, err)
	hears := func(zone string) {
		t.Helper()
		l.eventually(zone+" hears it", func() bool { return theirs != "" && l.zone(zone).Hears == theirs })
	}
	hears("b.main")
	if saved := l.Save(l.ids("a.main", "b.main")); !saved.Zones[0].Theirs || !saved.Zones[1].Theirs {
		t.Errorf("it counts as yamusi's: %+v", saved.Zones)
	}
	_, err = l.Release(t.Context(), ReleaseRequest{ZoneIDs: l.ids("a.main")})
	wantConflict(t, asConflict(t, err), model.ConflictFollows, "stop:"+l.id("b.main"))
	hears("a.main")
	hears("b.main")
}

// TestEventBringsAReceiverBack: the next look on its own could come much later.
func TestEventBringsAReceiverBack(t *testing.T) {
	p := quick
	p.active, p.idle, p.retry, p.retryMax = time.Hour, time.Hour, time.Hour, time.Hour
	l := newLab(t, labOptions{pace: &p}, sim.RXS602)
	l.awaitFirstLook("a") // One that is still due would hide the problem.
	l.sims["a"].SetOffline(true)
	online := func() bool { r, _ := l.Receiver(l.id("a")); return r.Online }
	l.eventually("it is offline", func() bool { l.LookAgain(t.Context(), l.ids("a.main")); return !online() })
	time.Sleep(100 * time.Millisecond) // Until the first try to reach it again failed.
	l.sims["a"].SetOffline(false)
	l.eventually("it is back", func() bool {
		l.handleEvent(netip.Addr{}, &yxc.Event{DeviceID: l.id("a")})
		return online()
	})
}

// TestRestoreVolumesWhileAReceiverIsGreeted: only the race detector sees a problem with that.
func TestRestoreVolumesWhileAReceiverIsGreeted(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXS602)
	_, err := l.PowerOn(t.Context(), l.ids("a.main"), "")
	must(t, err)
	d, err := l.find(l.id("a"))
	must(t, err)
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			select {
			case <-stop:
				return
			default:
			}
			l.mu.Lock()
			features := *d.features
			d.features = &features
			l.mu.Unlock()
		}
	}()
	for volume := 30; volume < 50; volume++ {
		l.RestoreVolumes(t.Context(), []SavedZone{{ID: l.id("a.main"), Volume: &volume}})
		l.eventually("the volume is back", func() bool { return l.zone("a.main").Volume == volume })
	}
	close(stop)
	<-stopped
}
