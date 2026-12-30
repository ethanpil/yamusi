package house

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/sim"
	"github.com/ethanpil/yamusi/internal/musiccast/upnp"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
	"github.com/ethanpil/yamusi/internal/store"
)

func TestPlayInLinkedReceivers(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602, sim.RXS602)
	result := l.play("one", ConnectRequest{ZoneIDs: l.ids("a.main", "b.main")})
	l.wantHears("one", "a.main", "b.main")
	l.wantOn(false, "a.zone2", "b.zone2", "c.main")
	if !result.Route.Restart || len(result.Route.Listeners) != 2 || result.Route.Host != "127.0.0.2" {
		t.Errorf("route: %+v", result.Route)
	}

	// One more zone joins without an interruption.
	keep := result.Route.ReceiverID
	result = l.play("other", ConnectRequest{ZoneIDs: l.ids("a.main", "b.main", "c.main"), Keep: keep})
	if result.Route.Restart || result.Route.ReceiverID != keep {
		t.Errorf("the music was interrupted: %+v", result.Route)
	}
	l.wantHears("one", "a.main", "b.main", "c.main")

	// The leader goes. The others play on from another receiver.
	leader := l.short([]string{result.Route.LeaderZoneID})
	result, err := l.Release(t.Context(), ReleaseRequest{ZoneIDs: l.ids(leader...), Off: true})
	must(t, err)
	if len(result.Moves) != 1 || !result.Moves[0].Route.Restart || result.Moves[0].From != keep {
		t.Fatalf("the leader left, but nothing moves: %+v", result)
	}
	l.start("moved", &Result{Route: &result.Moves[0].Route})
	l.wantHears("moved", l.short(result.Moves[0].Route.ZoneIDs)...)
	l.wantOn(false, leader...)

	// All off.
	result, err = l.AllOff(t.Context())
	must(t, err)
	if len(result.Failed) > 0 || len(result.Ended) != 1 {
		t.Errorf("all off: %+v", result)
	}
	l.wantOn(false, "a.main", "b.main", "c.main")
	for name, r := range l.sims {
		if link := r.State().Link; link.Role != yxc.RoleNone {
			t.Errorf("%s is still in a group: %+v", name, link)
		}
	}
	l.wantPolite()
}

func TestReleaseTheLeaderMovesTheMusic(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602, sim.RXS602)
	l.sims["b"].SetInputByRemote("main", "av1")
	l.sims["c"].SetInputByRemote("main", "av1")
	result := l.play("one", ConnectRequest{ZoneIDs: l.ids("a.main", "b.main", "c.main")})
	l.wantHears("one", "a.main", "b.main", "c.main")
	wantIDs(t, l.short([]string{result.Route.LeaderZoneID}), "a.main")

	result, err := l.Release(t.Context(), ReleaseRequest{ZoneIDs: l.ids("a.main")})
	must(t, err)
	if len(result.Moves) != 1 || result.Moves[0].From != l.id("a") || len(result.Moves[0].Route.ZoneIDs) != 2 || len(result.Ended) != 0 {
		t.Fatalf("got %+v", result)
	}
	moved := result.Moves[0].Route
	l.start("one again", &Result{Route: &moved})
	l.wantHears("one again", "b.main", "c.main")
	l.wantHears("", "a.main")
	l.wantOn(true, "a.main")

	// A zone that leaves a link gets its earlier input back.
	client := "b.main"
	if moved.LeaderZoneID == l.id(client) {
		client = "c.main"
	}
	_, err = l.Release(t.Context(), ReleaseRequest{ZoneIDs: l.ids(client)})
	must(t, err)
	l.wantHears("input:av1", client)
	l.wantHears("one again", l.short([]string{moved.LeaderZoneID})...)
}

// A zone that was off must not begin to play the TV after the music.
func TestStopTurnsOffWokenZones(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602, sim.RXS602)
	for _, name := range []string{"b", "c"} {
		l.sims[name].SetInputByRemote("main", "av1")
	}
	l.sims["b"].SetPowerByRemote("main", false)
	l.sims["c"].SetPowerByRemote("main", true)
	l.eventually("the house knows", func() bool {
		b, _ := l.Zone(l.id("b.main"))
		c, _ := l.Zone(l.id("c.main"))
		return !b.Power && b.Input == "av1" && c.Power && c.Input == "av1"
	})
	all := l.ids("a.main", "b.main", "c.main")
	stop := func() {
		t.Helper()
		_, err := l.Release(t.Context(), ReleaseRequest{ZoneIDs: all})
		must(t, err)
		l.wantHears("", "a.main", "b.main")
		l.wantHears("input:av1", "c.main")
		l.wantOn(true, "a.main", "c.main")
		l.wantOn(false, "b.main")
		if calls := l.sims["b"].CallsTo("main/setInput"); len(calls) != 1 {
			t.Errorf("b changed its input %d times, want only to the link", len(calls))
		}
		l.sims["b"].ForgetCalls()
	}
	l.play("one", ConnectRequest{ZoneIDs: all})
	l.play("two", ConnectRequest{ZoneIDs: all}) // It is on by now, but was off before the music.
	l.wantHears("two", "a.main", "b.main", "c.main")
	stop()

	// It is still on the link, and yamusi restarts while it plays.
	l.play("three", ConnectRequest{ZoneIDs: all})
	l.stop()
	l.open(labOptions{})
	l.Own(l.id("a"), true)
	stop()
}

// A zone that yamusi woke for a link must not play its old input when the link fails.
func TestFailedLinkTurnsOffWokenZones(t *testing.T) {
	p := quick
	p.react = 300 * time.Millisecond
	for name, refuse := range map[string][2]string{
		"client": {"b", "dist/setClientInfo"}, "leader": {"a", "dist/setServerInfo"}, "start": {"a", "dist/startDistribution"},
	} {
		for _, on := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s refuses, on is %v", name, on), func(t *testing.T) {
				l := newLab(t, labOptions{pace: &p}, sim.RXA6A, sim.RXS602)
				l.play("old", ConnectRequest{ZoneIDs: l.ids("a.main")}) // So that a leads.
				for zone, input := range map[string]string{"main": "av1", "zone2": "av3"} {
					l.sims["b"].SetInputByRemote(zone, input)
					l.sims["b"].SetPowerByRemote(zone, on)
				}
				l.eventually("the house knows", func() bool {
					main, _ := l.Zone(l.id("b.main"))
					second, _ := l.Zone(l.id("b.zone2"))
					return main.Power == on && main.Input == "av1" && second.Power == on && second.Input == "av3"
				})
				l.sims[refuse[0]].Refuse(refuse[1], yxc.CodeInternalError, -1)
				result := l.play("one", ConnectRequest{ZoneIDs: l.ids("a.main", "b.main", "b.zone2"), ReceiverID: l.id("a")})
				var failed []string
				for _, f := range result.Failed {
					failed = append(failed, f.ZoneID)
				}
				wantIDs(t, l.short(failed), "b.main", "b.zone2")
				l.wantHears("one", "a.main")
				l.wantOn(on, "b.main", "b.zone2")
				if on {
					l.wantHears("input:av1", "b.main")
					l.wantHears("input:av3", "b.zone2")
				} else {
					l.wantHears("", "b.main", "b.zone2")
				}
			})
		}
	}
}

// People who turn a zone on, or choose its source, want it to stay on.
func TestForgetsWhoWokeZones(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602)
	l.sims["b"].SetInputByRemote("main", "av1")
	l.sims["b"].SetPowerByRemote("main", false)
	l.eventually("the house knows", func() bool { z, _ := l.Zone(l.id("b.main")); return !z.Power && z.Input == "av1" })
	both := l.ids("a.main", "b.main")
	woken := func(want bool) func() bool {
		return func() bool { _, z := l.snapshot().zone(l.id("b.main")); return z.woken == want }
	}
	l.play("one", ConnectRequest{ZoneIDs: both})
	l.eventually("it is noted", woken(true))
	l.sims["b"].SetPowerByRemote("main", false)
	l.eventually("it is forgotten when the zone is off", woken(false))
	l.sims["b"].SetPowerByRemote("main", true)
	l.eventually("the house knows", func() bool { z, _ := l.Zone(l.id("b.main")); return z.Power })
	l.play("two", ConnectRequest{ZoneIDs: both})
	_, err := l.Release(t.Context(), ReleaseRequest{ZoneIDs: both})
	must(t, err)
	l.wantHears("input:av1", "b.main")

	l.sims["b"].SetPowerByRemote("main", false)
	l.eventually("the house knows", func() bool { z, _ := l.Zone(l.id("b.main")); return !z.Power })
	l.play("three", ConnectRequest{ZoneIDs: both})
	_, err = l.Connect(t.Context(), ConnectRequest{ZoneIDs: l.ids("b.main"), Input: "av1"})
	must(t, err)
	if !woken(false)() {
		t.Error("somebody chose its input")
	}
}

// Turning on one zone says nothing about the others of its receiver.
func TestPowerOnKeepsWhoWokeOthers(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A, sim.RXA6A)
	l.sims["b"].SetInputByRemote("main", "av1")
	for _, zone := range []string{"main", "zone2"} {
		l.sims["b"].SetPowerByRemote(zone, false)
	}
	l.eventually("the house knows", func() bool {
		main, _ := l.Zone(l.id("b.main"))
		second, _ := l.Zone(l.id("b.zone2"))
		return !main.Power && main.Input == "av1" && !second.Power
	})
	both := l.ids("a.main", "b.main")
	l.play("one", ConnectRequest{ZoneIDs: both})
	_, err := l.PowerOn(t.Context(), l.ids("b.zone2"), "")
	must(t, err)
	_, err = l.Release(t.Context(), ReleaseRequest{ZoneIDs: both})
	must(t, err)
	l.wantHears("", "b.main")
	l.wantOn(false, "b.main")
	l.wantOn(true, "b.zone2")
}

// Zone 2 follows Main in party mode, and has its own input again afterwards.
func TestStopTurnsOffWokenPartyZones(t *testing.T) {
	for _, on := range []bool{false, true} {
		l := newLab(t, labOptions{}, sim.RXS602)
		l.sims["a"].SetInputByRemote("zone2", "av3")
		l.sims["a"].SetPowerByRemote("zone2", on)
		l.eventually("the house knows", func() bool {
			z, _ := l.Zone(l.id("a.zone2"))
			return z.Power == on && z.Input == "av3"
		})
		both := l.ids("a.main", "a.zone2")
		l.play("one", ConnectRequest{ZoneIDs: both})
		l.wantHears("one", "a.main", "a.zone2")
		_, err := l.Release(t.Context(), ReleaseRequest{ZoneIDs: both})
		must(t, err)
		l.wantOn(true, "a.main")
		l.wantOn(on, "a.zone2")
		want := ""
		if on {
			want = "input:av3"
		}
		l.wantHears(want, "a.zone2")
	}
}

// Receivers from the settings are listed as they are there, also if a later one answers sooner.
func TestConfiguredOrder(t *testing.T) {
	l := newLab(t, labOptions{noWait: true})
	var hosts, want []string
	for i, name := range []string{"c", "a", "b"} {
		r, err := sim.New(sim.Options{Fixture: sim.RXS602, DeviceID: labID(name), Addr: fmt.Sprintf("127.0.0.%d:0", i+2)})
		must(t, err)
		t.Cleanup(r.Close)
		l.sims[name] = r
		hosts, want = append(hosts, r.Addr()), append(want, r.DeviceID())
	}
	finder := slowFinder{quietFinder{upnp.NewFinder(slog.New(slog.DiscardHandler))}, hosts[0]}
	gone := "127.0.0.9:1" // Nobody is there, and that holds up nobody.
	l.stop()
	l.open(labOptions{options: Options{Finder: finder, Receivers: []string{gone, hosts[0], gone, hosts[1], hosts[2]}}})
	var got []string
	for _, r := range l.Receivers() {
		got = append(got, r.ID)
	}
	wantIDs(t, got, want...)
}

// slowFinder takes a while for one address.
type slowFinder struct {
	quietFinder
	host string
}

func (f slowFinder) Describe(ctx context.Context, host string) (upnp.Device, error) {
	if host == f.host {
		if err := pause(ctx, 300*time.Millisecond); err != nil {
			return upnp.Device{}, err
		}
	}
	return f.quietFinder.Describe(ctx, host)
}

func TestConflictChangesNothing(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXS602)
	// Zone 2 has no network music of its own.
	_, err := l.Connect(t.Context(), ConnectRequest{ZoneIDs: l.ids("a.zone2")})
	conflict, ok := errors.AsType[*model.Conflict](err)
	if !ok || conflict.Kind != model.ConflictNeedsMain || len(conflict.Options) == 0 {
		t.Fatalf("got %v", err)
	}
	if calls := l.sims["a"].CallsTo("system/setPartyMode"); len(calls) > 0 {
		t.Error("something changed before the answer")
	}
	l.wantOn(false, "a.main", "a.zone2")
	l.play("one", ConnectRequest{ZoneIDs: l.ids("a.zone2"), Resolve: conflict.Options[0].ID})
	l.wantHears("one", "a.main", "a.zone2")
	r, err := l.Receiver(l.id("a"))
	must(t, err)
	if !r.Zones[1].FollowsMain || r.Zones[1].StreamID != l.id("a")+".server" || r.Zones[1].StreamID != r.Zones[0].StreamID {
		t.Errorf("zones: %+v", r.Zones)
	}
}

func TestInputForSeveralReceivers(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602)
	_, err := l.Connect(t.Context(), ConnectRequest{ZoneIDs: l.ids("a.main", "b.main"), Input: "hdmi1", ReceiverID: l.id("a")})
	must(t, err)
	l.wantHears("input:hdmi1", "a.main", "b.main")
	if z, _ := l.Zone(l.id("b.main")); z.StreamID != l.id("a")+".hdmi1" {
		t.Errorf("stream %q", z.StreamID)
	}
	// Two zones of one receiver with an input that both have need no link.
	l.sims["a"].ForgetCalls()
	_, err = l.Connect(t.Context(), ConnectRequest{ZoneIDs: l.ids("a.main", "a.zone2"), Input: "av1", Resolve: ResolveAuto})
	must(t, err)
	l.wantHears("input:av1", "a.main", "a.zone2")
	if len(l.sims["a"].CallsTo("dist/startDistribution")) > 0 {
		t.Error("linked for nothing")
	}
	_, err = l.Connect(t.Context(), ConnectRequest{ZoneIDs: l.ids("a.main"), Input: yxc.InputMCLink})
	if !errors.Is(err, store.ErrInvalid) {
		t.Errorf("got %v", err)
	}
	_, err = l.Connect(t.Context(), ConnectRequest{ZoneIDs: []string{"nobody.main"}})
	if !errors.Is(err, store.ErrNotFound) {
		t.Errorf("got %v", err)
	}
}

func TestSlowAndStubbornReceivers(t *testing.T) {
	tests := map[string]func(name string, o *sim.Options){
		"links fail once": func(_ string, o *sim.Options) {
			o.Quirks.FailLinks = 1
		},
		"links take long": func(_ string, o *sim.Options) {
			o.BuildDelay = 700 * time.Millisecond
		},
		"slow to wake": func(_ string, o *sim.Options) {
			o.PowerOnDelay = 500 * time.Millisecond
		},
		"play is ignored once": func(_ string, o *sim.Options) {
			o.Quirks.IgnorePlay = 1
		},
		"the leader hides": func(_ string, o *sim.Options) {
			o.Quirks.HideLeader = 3
		},
		"answers take long": func(_ string, o *sim.Options) {
			o.Quirks.Delay = 30 * time.Millisecond
		},
		"everything": func(_ string, o *sim.Options) {
			o.BuildDelay, o.PowerOnDelay = 300*time.Millisecond, 200*time.Millisecond
			o.Quirks = sim.Quirks{FailLinks: 1, IgnorePlay: 1, HideLeader: 2, Delay: 10 * time.Millisecond, UnlinkOnInputChange: true}
		},
	}
	for name, change := range tests {
		t.Run(name, func(t *testing.T) {
			p := quick
			p.react = 1500 * time.Millisecond
			l := newLab(t, labOptions{change: change, pace: &p}, sim.RXA6A, sim.RXS602, sim.RXS602)
			l.sims["b"].SetPowerByRemote("main", true)
			result := l.play("one", ConnectRequest{ZoneIDs: l.ids("a.main", "a.zone2", "b.main", "c.main")})
			if len(result.Failed) > 0 {
				t.Errorf("failed: %+v", result.Failed)
			}
			l.wantHears("one", "a.main", "a.zone2", "b.main", "c.main")
			_, err := l.Release(t.Context(), ReleaseRequest{ZoneIDs: l.ids("b.main")})
			must(t, err)
			l.wantHears("input:hdmi1", "b.main") // What it was on before.
			l.wantHears("one", "a.main", "a.zone2", "c.main")
			l.wantPolite()
		})
	}
}

func TestRefusedRequestsAreRepeated(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602)
	l.sims["a"].Refuse("main/setPower", yxc.CodeGuarded, 2)
	l.sims["b"].Refuse("main/setInput", yxc.CodeGuarded, 2)
	l.sims["a"].Refuse("dist/startDistribution", yxc.CodeLinking, 2)
	result := l.play("one", ConnectRequest{ZoneIDs: l.ids("a.main", "b.main")})
	if len(result.Failed) > 0 {
		t.Errorf("failed: %+v", result.Failed)
	}
	l.wantHears("one", "a.main", "b.main")
}

func TestOneZoneFails(t *testing.T) {
	p := quick
	p.react = 300 * time.Millisecond
	t.Run("a client", func(t *testing.T) {
		l := newLab(t, labOptions{pace: &p}, sim.RXA6A, sim.RXS602, sim.RXS602)
		l.sims["c"].Refuse("dist/setClientInfo", yxc.CodeInternalError, -1)
		result := l.play("one", ConnectRequest{ZoneIDs: l.ids("a.main", "b.main", "c.main")})
		l.wantHears("one", "a.main", "b.main")
		if len(result.Failed) != 1 || result.Failed[0].ZoneID != l.id("c.main") || result.Failed[0].Text == "" {
			t.Errorf("failed: %+v", result.Failed)
		}
		wantIDs(t, l.short(result.Route.ZoneIDs), "a.main", "b.main")
	})
	t.Run("the leader", func(t *testing.T) {
		l := newLab(t, labOptions{pace: &p}, sim.RXA6A, sim.RXS602, sim.RXS602)
		first := l.play("one", ConnectRequest{ZoneIDs: l.ids("a.main", "b.main", "c.main")}).Route
		leader := l.short([]string{first.LeaderZoneID})[0]
		_, err := l.AllOff(t.Context())
		must(t, err)
		l.sims[leader[:1]].Refuse("main/setPower", yxc.CodeInternalError, -1)
		result := l.play("two", ConnectRequest{ZoneIDs: l.ids("a.main", "b.main", "c.main")})
		if len(result.Failed) != 1 || result.Failed[0].ZoneID != first.LeaderZoneID || len(result.Route.ZoneIDs) != 2 {
			t.Errorf("got %+v", result)
		}
		l.wantHears("two", l.short(result.Route.ZoneIDs)...)
	})
	t.Run("all", func(t *testing.T) {
		l := newLab(t, labOptions{pace: &p}, sim.RXS602)
		l.sims["a"].Refuse("main/setPower", yxc.CodeInternalError, -1)
		_, err := l.Connect(t.Context(), ConnectRequest{ZoneIDs: l.ids("a.main")})
		if !errors.Is(err, store.ErrInvalid) {
			t.Errorf("got %v", err)
		}
	})
}

func TestOfflineReceiver(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602)
	l.sims["b"].SetOffline(true)
	l.eventually("b counts as offline", func() bool { r, _ := l.Receiver(l.id("b")); return !r.Online })
	r, _ := l.Receiver(l.id("b"))
	if r.Problem != problemSilent || len(r.Zones) != 2 || r.Zones[0].Power {
		t.Errorf("offline receiver: %+v", r)
	}
	result := l.play("one", ConnectRequest{ZoneIDs: l.ids("a.main", "b.main")})
	if len(result.Failed) != 1 || result.Failed[0].Text != "Main (RX-S602) doesn't answer." {
		t.Errorf("failed: %+v", result.Failed)
	}
	l.wantHears("one", "a.main")
	_, err := l.Connect(t.Context(), ConnectRequest{ZoneIDs: l.ids("b.main")})
	if !errors.Is(err, store.ErrInvalid) {
		t.Errorf("got %v", err)
	}
	l.sims["b"].SetOffline(false)
	l.eventually("b is back", func() bool { r, _ := l.Receiver(l.id("b")); return r.Online && r.Problem == "" })
}

func TestUnaskedWakesNobody(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602, sim.RXS602)
	l.play("one", ConnectRequest{ZoneIDs: l.ids("a.main")})
	l.sims["c"].SetInputByRemote("main", "hdmi1")
	l.sims["c"].SetPowerByRemote("main", true)
	keep := ConnectRequest{ZoneIDs: l.ids("b.main", "c.main"), Keep: l.id("a"), Unasked: true}
	if _, err := l.Connect(t.Context(), keep); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("nobody was left, but got %v", err)
	}
	if l.zone("b.main").On {
		t.Error("it turned a zone on")
	}
	l.wantHears("one", "a.main")
	l.wantHears("input:hdmi1", "c.main")
}

func TestReceiverVanishesUnnoticed(t *testing.T) {
	p := quick
	p.active, p.idle, p.look = time.Hour, time.Hour, time.Second
	l := newLab(t, labOptions{pace: &p}, sim.RXA6A, sim.RXS602)
	l.sims["b"].SetOffline(true)
	begin := time.Now()
	result := l.play("one", ConnectRequest{ZoneIDs: l.ids("a.main", "b.main")})
	if time.Since(begin) > 10*time.Second || len(result.Failed) != 1 {
		t.Errorf("after %s: %+v", time.Since(begin), result)
	}
	l.wantHears("one", "a.main")
}

func TestNewerActionWins(t *testing.T) {
	l := newLab(t, labOptions{change: func(_ string, o *sim.Options) {
		o.PowerOnDelay, o.BuildDelay = 200*time.Millisecond, 500*time.Millisecond
	}}, sim.RXA6A, sim.RXS602, sim.RXS602)
	type outcome struct {
		result *Result
		err    error
	}
	outcomes := make([]chan outcome, 6)
	all := [][]string{l.ids("a.main", "b.main"), l.ids("a.main", "b.main", "c.main")}
	for i := range outcomes {
		outcomes[i] = make(chan outcome, 1)
		go func() {
			result, err := l.Connect(context.Background(), ConnectRequest{ZoneIDs: all[i/3], Resolve: ResolveAuto})
			outcomes[i] <- outcome{result, err}
		}()
		time.Sleep(time.Duration(i) * 40 * time.Millisecond)
	}
	for _, c := range outcomes[:len(outcomes)-1] {
		if o := <-c; !errors.Is(o.err, ErrSuperseded) {
			t.Errorf("got %+v", o)
		}
	}
	last := <-outcomes[len(outcomes)-1]
	must(t, last.err)
	l.start("last", last.result)
	l.wantHears("last", "a.main", "b.main", "c.main")
	l.wantPolite()
}

// Someone uses the remote control, and no event ever arrives.
func TestOthersChangeThings(t *testing.T) {
	l := newLab(t, labOptions{change: func(_ string, o *sim.Options) { o.Quirks.DropEvents = true }}, sim.RXA6A, sim.RXS602, sim.RXS602)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	seen := l.Watch(ctx)
	route := l.play("one", ConnectRequest{ZoneIDs: l.ids("a.main", "b.main", "c.main")}).Route
	next := func(what string, ok func(Observation) bool) Observation {
		t.Helper()
		timeout := time.After(patience)
		for {
			select {
			case o := <-seen:
				if o.ReceiverID == route.ReceiverID && !o.Changing && ok(o) {
					return o
				}
			case <-timeout:
				t.Fatalf("no observation that %s", what)
			}
		}
	}
	o := next("it plays", func(o Observation) bool { return o.State == model.StatePlaying && len(o.ZoneIDs) == 3 })
	if o.URL != l.url("one") || !o.Online || o.Input != yxc.InputServer || o.Position == nil {
		t.Errorf("observation: %+v", o)
	}
	leader := l.short([]string{route.LeaderZoneID})[0][:1]
	client := "b"
	if leader == "b" {
		client = "c"
	}
	l.sims[client].SetInputByRemote("main", "hdmi1")
	next("a zone left", func(o Observation) bool { return len(o.ZoneIDs) == 2 && o.State == model.StatePlaying })
	if why := l.Why(l.id(client+".main"), route.ReceiverID); why == "" {
		t.Error("no reason")
	}
	l.eventually("the group is tidy", func() bool {
		return len(l.sims[leader].State().Link.Clients) == 1 && l.sims[client].State().Link.Group == ""
	})
	l.wantHears("input:hdmi1", client+".main")

	player, err := l.Player(route.ReceiverID)
	must(t, err)
	must(t, player.Seek(ctx, 10*time.Minute))
	next("it jumped", func(o Observation) bool { return o.Position != nil && *o.Position >= 10*time.Minute })
	must(t, player.Pause(ctx))
	next("it is paused by yamusi", func(o Observation) bool { return o.State == model.StatePaused })
	must(t, player.Play(ctx))
	next("it goes on", func(o Observation) bool { return o.State == model.StatePlaying })

	l.sims[leader].PressByRemote(yxc.PlaybackPause)
	next("it is paused", func(o Observation) bool { return o.State == model.StatePaused && len(o.ZoneIDs) == 2 })
	l.sims[leader].PlayByOtherApp("main", "spotify", "Theirs", time.Hour)
	next("someone took over", func(o Observation) bool { return o.Input == "spotify" })
	for _, s := range l.Sources() {
		if s.ReceiverID == route.ReceiverID && (s.Input != "spotify" || s.Stream.Now.Title != "Theirs" || s.Stream.Now.Kind != "service") {
			t.Errorf("source: %+v", s)
		}
	}
	l.sims[leader].SetPowerByRemote("main", false)
	next("nobody listens", func(o Observation) bool { return len(o.ZoneIDs) == 0 })
}

func TestClientWasAway(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602, sim.RXS602)
	route := l.play("one", ConnectRequest{ZoneIDs: l.ids("a.main", "b.main", "c.main")}).Route
	l.sims["b"].SetOffline(true)
	l.eventually("the house notices", func() bool { r, _ := l.Receiver(l.id("b")); return !r.Online })
	if why := l.Why(l.id("b.main"), route.ReceiverID); why != "Main (RX-S602) doesn't answer" {
		t.Errorf("why: %q", why)
	}
	l.sims["b"].SetOffline(false)
	l.eventually("the leader forgets it", func() bool { return len(l.sims["a"].State().Link.Clients) == 1 })
	l.ready()
	l.wantHears("one", "a.main", "c.main")
	result := l.play("one", ConnectRequest{ZoneIDs: l.ids("b.main"), Keep: route.ReceiverID})
	if result.Route.Restart || len(result.Route.ZoneIDs) != 3 {
		t.Errorf("route: %+v", result.Route)
	}
	l.wantHears("one", "a.main", "b.main", "c.main")
}

func TestStaleGroupAfterRestart(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602)
	l.play("one", ConnectRequest{ZoneIDs: l.ids("a.main", "b.main")})
	l.stop()
	l.sims["a"].PlayByOtherApp("main", "spotify", "Theirs", time.Hour)
	l.sims["a"].SetInputByRemote("main", "hdmi1")
	l.sims["b"].SetInputByRemote("main", "hdmi1")
	l.open(labOptions{})
	l.eventually("the group is gone", func() bool {
		return l.sims["a"].State().Link.Role == yxc.RoleNone && l.sims["b"].State().Link.Role == yxc.RoleNone
	})
	l.wantHears("input:hdmi1", "a.main")
	l.wantHears("input:hdmi1", "b.main")
}

func TestUndo(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602, sim.RXS602)
	l.sims["c"].SetInputByRemote("main", "hdmi1")
	one := l.play("one", ConnectRequest{ZoneIDs: l.ids("a.main", "b.main")})
	// The next music takes everything.
	two := l.play("two", ConnectRequest{ZoneIDs: l.ids("a.main", "b.main", "c.main", "a.zone2")})
	since := l.Save(two.Route.ZoneIDs)
	// Someone turns one zone off.
	l.sims["a"].SetPowerByRemote("zone2", false)
	l.eventually("the house knows", func() bool { z, _ := l.Zone(l.id("a.zone2")); return !z.Power })
	out, err := l.Restore(t.Context(), RestoreRequest{To: two.Before, Since: &since, Music: []string{one.Route.ReceiverID}})
	must(t, err)
	if len(out.Failed) > 0 || len(out.Music) != 1 {
		t.Fatalf("restored: %+v", out)
	}
	wantIDs(t, l.short(out.Skipped), "a.zone2")
	l.start("one", &Result{Route: &out.Music[0].Route})
	l.wantHears("one", "a.main", "b.main")
	l.wantHears("input:hdmi1", "c.main")
	l.wantOn(false, "a.zone2")
}

// A receiver that reads a menu answers nothing for up to half a minute.
func TestBlockedReceiverDelaysNobody(t *testing.T) {
	p := quick
	p.look = 300 * time.Millisecond
	l := newLab(t, labOptions{pace: &p}, sim.RXA6A, sim.RXS602, sim.RXS602)
	l.sims["c"].ChangeQuirks(func(q *sim.Quirks) { q.Delay = 4 * time.Second })
	time.Sleep(200 * time.Millisecond) // Until a request hangs. Any order is fine, though.
	begin := time.Now()
	result := l.play("one", ConnectRequest{ZoneIDs: l.ids("a.main", "b.main", "c.main")})
	must(t, l.SetVolume(t.Context(), l.id("a.main"), 20))
	if took := time.Since(begin); took > 3*time.Second {
		t.Errorf("took %s", took)
	}
	if len(result.Failed) != 1 || result.Failed[0].ZoneID != l.id("c.main") {
		t.Errorf("failed: %+v", result.Failed)
	}
	l.wantHears("one", "a.main", "b.main")
	if r, _ := l.Receiver(l.id("c")); !r.Online {
		t.Error("a receiver that is only busy counts as offline")
	}
	l.sims["c"].ChangeQuirks(func(q *sim.Quirks) { q.Delay = 0 })
	route := result.Route
	l.eventually("c joins", func() bool {
		result, err := l.Connect(t.Context(), ConnectRequest{ZoneIDs: l.ids("a.main", "b.main", "c.main"), Keep: route.ReceiverID})
		return err == nil && len(result.Failed) == 0 && !result.Route.Restart
	})
	l.wantHears("one", "a.main", "b.main", "c.main")
}

// Whatever got lost on the way, the next action puts things right.
func TestFlakyNetwork(t *testing.T) {
	seeds := 5
	if testing.Short() {
		seeds = 1
	}
	for seed := range seeds {
		random := rand.New(rand.NewPCG(uint64(seed), 7))
		p := quick
		p.react, p.power, p.link, p.look = 300*time.Millisecond, 300*time.Millisecond, 500*time.Millisecond, 500*time.Millisecond
		l := newLab(t, labOptions{pace: &p, change: func(_ string, o *sim.Options) { o.Quirks.DropEvents = true }}, sim.RXA6A, sim.RXS602, sim.RXS602)
		for range 6 {
			ctx, cancel := context.WithCancel(t.Context())
			stop, away := make(chan struct{}), time.Duration(random.IntN(60))*time.Millisecond
			go func() {
				defer close(stop)
				for _, name := range []string{"a", "b", "c"} {
					l.sims[name].SetOffline(true)
					_ = pause(ctx, away)
					l.sims[name].SetOffline(false)
				}
			}()
			zones := [][]string{l.ids("a.main", "b.main"), l.ids("b.main", "c.main"), l.ids("a.zone2", "c.main")}[random.IntN(3)]
			var err error
			if random.IntN(3) == 0 {
				_, err = l.Release(ctx, ReleaseRequest{ZoneIDs: zones, Off: random.IntN(2) == 0, Resolve: ResolveAuto})
			} else {
				_, err = l.Connect(ctx, ConnectRequest{ZoneIDs: zones, Resolve: ResolveAuto})
			}
			if err != nil && !errors.Is(err, store.ErrInvalid) {
				t.Errorf("got %v", err)
			}
			cancel()
			<-stop
		}
		l.ready()
		result := l.play("one", ConnectRequest{ZoneIDs: l.ids("a.main", "b.main", "c.main"), Resolve: ResolveAuto})
		if len(result.Failed) > 0 {
			t.Errorf("failed: %+v", result.Failed)
		}
		l.wantHears("one", "a.main", "b.main", "c.main")
		_, err := l.AllOff(t.Context())
		must(t, err)
		for name, r := range l.sims {
			if role := r.State().Link.Role; role != yxc.RoleNone {
				t.Errorf("%s is still a %s", name, role)
			}
		}
		l.stop()
	}
}

func TestUndoAllOff(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602)
	one := l.play("one", ConnectRequest{ZoneIDs: l.ids("a.main", "b.main")})
	must(t, l.SetVolume(t.Context(), l.id("b.main"), 33))
	volume := l.zone("b.main").Volume
	stopped, err := l.AllOff(t.Context())
	must(t, err)
	l.wantOn(false, "a.main", "b.main")
	l.sims["b"].SetVolumeByRemote("main", 10)
	since := l.Save(l.ids("a.main", "b.main"))
	out, err := l.Restore(t.Context(), RestoreRequest{To: stopped.Before, Since: &since, Music: []string{one.Route.ReceiverID}})
	must(t, err)
	if len(out.Failed)+len(out.Skipped) > 0 || len(out.Music) != 1 {
		t.Fatalf("restored: %+v", out)
	}
	l.RestoreVolumes(t.Context(), stopped.Before.Zones)
	l.start("one", &Result{Route: &out.Music[0].Route})
	l.wantHears("one", "a.main", "b.main")
	if got := l.zone("b.main").Volume; got != volume {
		t.Errorf("volume %d, want %d", got, volume)
	}
}
