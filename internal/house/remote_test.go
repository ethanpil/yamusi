package house

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/musiccast/sim"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

// when does something as soon as a receiver got a request.
func (l *lab) when(name, endpoint string, do func()) {
	l.sims[name].ForgetCalls()
	for _, r := range l.sims {
		r.ChangeQuirks(func(q *sim.Quirks) { q.Delay = 50 * time.Millisecond }) // Or it comes too late.
	}
	var waiting sync.WaitGroup
	waiting.Go(func() {
		for len(l.sims[name].CallsTo(endpoint)) == 0 {
			if l.t.Context().Err() != nil {
				return
			}
			time.Sleep(time.Millisecond)
		}
		do()
	})
	l.t.Cleanup(waiting.Wait)
}

// wantTheirs checks that zones which somebody took aren't among those to put back, and that Restore leaves them alone.
func (l *lab) wantTheirs(result *Result, told Saved, hears string, zones ...string) {
	l.t.Helper()
	for _, saved := range []Saved{result.Before, told} {
		if slices.ContainsFunc(saved.Zones, func(z SavedZone) bool { return slices.Contains(l.ids(zones...), z.ID) }) {
			l.t.Errorf("one of %q goes back, although somebody chose something else there", zones)
		}
	}
	if len(result.Failed) > 0 {
		l.t.Errorf("problems for people: %+v", result.Failed)
	}
	_, err := l.Restore(l.t.Context(), RestoreRequest{To: result.Before, Music: l.ids("b")})
	must(l.t, err)
	l.wantHears(hears, zones...)
}

// TestRemoteDuringARescue: somebody takes the new leader, and then a zone that was about to go on without it.
func TestRemoteDuringARescue(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602, sim.RXS602, sim.RXS602)
	l.play("song", ConnectRequest{ZoneIDs: l.ids("b.main", "a.main", "c.main", "d.main"), ReceiverID: l.id("b")})
	l.wantHears("song", "b.main", "a.main", "c.main", "d.main")
	var told Saved
	first := sync.OnceFunc(func() {
		l.when("a", "main/setInput", func() {
			l.sims["a"].SetInputByRemote("main", "av1")
			l.when("c", "dist/startDistribution", func() { l.sims["d"].SetInputByRemote("main", "av1") })
		})
	})
	result, err := l.Connect(t.Context(), ConnectRequest{ZoneIDs: l.ids("b.main"), Input: "hdmi1", Before: func(now Saved) {
		told = now
		first()
	}})
	must(t, err)
	if len(l.sims["c"].CallsTo("dist/startDistribution")) == 0 {
		t.Fatal("there was no rescue")
	}
	l.wantTheirs(result, told, "input:av1", "a.main", "d.main")
}

// TestRemoteBeforeTheSecondAttempt: somebody takes a zone when the first attempt is over. The second one must not begin with
// that as if it had always been so.
func TestRemoteBeforeTheSecondAttempt(t *testing.T) {
	p := quick
	p.react = 500 * time.Millisecond
	var l *lab
	tried := false
	l = newLab(t, labOptions{pace: &p, onLog: func(message string) {
		if strings.Contains(message, "trying again") {
			tried = true
			l.sims["a"].SetInputByRemote("main", "av1")
		}
	}}, sim.RXA6A, sim.RXS602, sim.RXS602, sim.RXS602)
	l.play("song", ConnectRequest{ZoneIDs: l.ids("b.main", "a.main", "c.main"), ReceiverID: l.id("b")})
	l.wantHears("song", "b.main", "a.main", "c.main")
	var told Saved
	first := sync.OnceFunc(func() {
		l.when("b", "main/setInput", func() {
			l.when("b", "dist/startDistribution", func() { l.sims["d"].SetInputByRemote("main", "av1") })
		})
	})
	result, err := l.Connect(t.Context(), ConnectRequest{ZoneIDs: l.ids("b.main", "d.main"), Input: "hdmi1", ReceiverID: l.id("b"), Before: func(now Saved) {
		told = now
		first()
	}})
	must(t, err)
	if !tried {
		t.Fatal("there was no second attempt")
	}
	l.wantTheirs(result, told, "input:av1", "a.main")
}

// TestRemoteTakesTheLeaderOfOthers: what happens to other music says nothing about the selected zones, which still get time.
func TestRemoteTakesTheLeaderOfOthers(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602, sim.RXS602)
	l.play("song", ConnectRequest{ZoneIDs: l.ids("a.main", "c.main"), ReceiverID: l.id("a")})
	a := l.begin(t.Context(), l.ids("a.main", "b.main", "c.main"), false)
	defer a.finish()
	w, err := a.survey(a.zones)
	must(t, err)
	d := newDraft(w)
	d.target, d.lead, d.zones = source{l.id("b"), "hdmi1"}, l.id("b.main"), l.ids("b.main")
	d.moves = []move{{to: source{l.id("a"), yxc.InputServer}, lead: l.id("a.main"), zones: l.ids("a.main", "c.main")}}
	a.selected = l.ids("b.main")
	a.expect(d)
	r := a.runner()
	l.sims["a"].SetInputByRemote("main", "av1")
	l.LookAgain(t.Context(), a.zones)
	var later sync.WaitGroup
	later.Go(func() {
		time.Sleep(200 * time.Millisecond)
		l.sims["b"].SetPowerByRemote("main", true)
		l.sims["b"].SetInputByRemote("main", "hdmi1")
	})
	defer later.Wait()

	if route := r.conclude(t.Context(), d).Route; len(route.ZoneIDs) != 1 || r.missed[l.id("b.main")] != "" {
		t.Errorf("it is in %d zones, and these are missed: %v", len(route.ZoneIDs), r.missed)
	}
}

// TestNewerActionDuringTheLastLook: a request that a newer one replaced must not begin after yamusi looked at the zones.
func TestNewerActionDuringTheLastLook(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602, sim.RXS602)
	l.play("song", ConnectRequest{ZoneIDs: l.ids("b.main", "a.main", "c.main"), ReceiverID: l.id("b")})
	l.wantHears("song", "b.main", "a.main", "c.main")
	ctx, cancel := context.WithCancelCause(t.Context())
	_, err := l.Connect(ctx, ConnectRequest{ZoneIDs: l.ids("b.main"), Input: "hdmi1", Before: func(Saved) { cancel(ErrSuperseded) }})
	if !errors.Is(err, ErrSuperseded) {
		t.Errorf("got %v, want that a newer action took over", err)
	}
	if len(l.sims["b"].CallsTo("dist/stopDistribution")) > 0 {
		t.Error("yamusi changed the group for a request that nobody wants anymore")
	}
	l.wantHears("song", "b.main", "a.main", "c.main")
}

// TestRemoteTakesZonesThatFollowMain: they hear what Main plays now, so that counts for them, too.
func TestRemoteTakesZonesThatFollowMain(t *testing.T) {
	for name, follow := range map[string]func(l *lab){
		"party mode": func(l *lab) { l.sims["a"].SetPartyModeByRemote(true) },
		"main sync":  func(l *lab) { l.sims["a"].SetInputByRemote("zone2", yxc.InputMainSync) },
	} {
		for when, endpoint := range map[string]string{"before": "", "after a step": "dist/setClientInfo"} {
			t.Run(name+", "+when, func(t *testing.T) {
				t.Parallel()
				l := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602, sim.RXS602)
				l.play("song", ConnectRequest{ZoneIDs: l.ids("b.main", "a.main", "c.main"), ReceiverID: l.id("b")})
				follow(l)
				l.wantHears("song", "b.main", "a.main", "a.zone2", "c.main")
				l.LookAgain(t.Context(), l.ids("a.main"))
				party := l.sims["a"].State().PartyMode
				var told Saved
				take := func() { l.sims["a"].SetInputByRemote("main", "av1") }
				press := sync.OnceFunc(func() {
					if endpoint == "" {
						take()
					} else {
						l.when("a", endpoint, take)
					}
				})
				result, err := l.Connect(t.Context(), ConnectRequest{ZoneIDs: l.ids("b.main"), Input: "hdmi1", Before: func(now Saved) {
					told = now
					press()
				}})
				must(t, err)
				l.wantTheirs(result, told, "input:av1", "a.main", "a.zone2")
				if l.sims["a"].State().PartyMode != party {
					t.Error("party mode changed")
				}
			})
		}
	}
}

// TestRemoteBeforeLinkingFails: a zone that yamusi woke for a link is turned off when that fails, but not if somebody chose
// something there by then.
func TestRemoteBeforeLinkingFails(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602, sim.RXS602)
	l.play("song", ConnectRequest{ZoneIDs: l.ids("b.main", "a.main", "c.main"), ReceiverID: l.id("b")})
	l.wantHears("song", "b.main", "a.main", "c.main")
	l.remember(t.Context(), func(m *memory) { m.Woken = l.ids("a.main", "c.main") })
	first := sync.OnceFunc(func() {
		for _, name := range []string{"a", "c"} {
			l.sims[name].Refuse("dist/startDistribution", yxc.CodeInternalError, -1)
			l.when(name, "dist/startDistribution", func() {
				for _, client := range []string{"a", "c"} {
					if client != name {
						l.sims[client].SetInputByRemote("main", "av1")
					}
				}
			})
		}
	})
	_, err := l.Connect(t.Context(), ConnectRequest{ZoneIDs: l.ids("b.main"), Input: "hdmi1", Before: func(Saved) { first() }})
	must(t, err)
	if l.zone("a.main").Hears != "input:av1" && l.zone("c.main").Hears != "input:av1" {
		t.Errorf("a hears %q and c %q, although somebody chose something", l.zone("a.main").Hears, l.zone("c.main").Hears)
	}
}

// TestRemoteBeforeLinkingFailsInPartyMode: a zone that follows Main plays what somebody chose there, so it also stays on.
func TestRemoteBeforeLinkingFailsInPartyMode(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXS602, sim.RXS602, sim.RXA6A)
	l.play("song", ConnectRequest{ZoneIDs: l.ids("b.main", "a.main", "c.main"), ReceiverID: l.id("b")})
	l.sims["c"].SetPartyModeByRemote(true)
	l.wantHears("song", "b.main", "a.main", "c.main", "c.zone2")
	l.LookAgain(t.Context(), l.ids("c.main"))
	l.remember(t.Context(), func(m *memory) { m.Woken = l.ids("a.main", "c.main", "c.zone2") })
	var told Saved
	first := sync.OnceFunc(func() {
		l.sims["a"].Refuse("dist/startDistribution", yxc.CodeInternalError, -1)
		l.when("a", "dist/startDistribution", func() { l.sims["c"].SetInputByRemote("main", "av1") })
	})
	result, err := l.Connect(t.Context(), ConnectRequest{ZoneIDs: l.ids("b.main"), Input: "hdmi1", Before: func(now Saved) {
		told = now
		first()
	}})
	must(t, err)
	l.wantOn(true, "c.main", "c.zone2")
	l.wantTheirs(result, told, "input:av1", "c.main", "c.zone2") // It also isn't a problem that linking failed there.
}

// TestRemoteNeedsNoSecondAttempt: it would interrupt the music of the selected zones, but the zone that is missing isn't part
// of this anymore.
func TestRemoteNeedsNoSecondAttempt(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602, sim.RXS602, sim.RXS602, sim.RXS602)
	l.play("song", ConnectRequest{ZoneIDs: l.ids("b.main", "a.main", "c.main", "d.main"), ReceiverID: l.id("b")})
	l.play("other", ConnectRequest{ZoneIDs: l.ids("e.main"), ReceiverID: l.id("e")})
	first := sync.OnceFunc(func() {
		l.when("a", "main/setInput", func() {
			l.sims["a"].SetInputByRemote("main", "av1")
			l.when("c", "dist/startDistribution", func() { l.sims["d"].SetInputByRemote("main", "av1") })
		})
	})
	req := ConnectRequest{ZoneIDs: l.ids("b.main", "e.main"), Keep: l.id("e"), Before: func(Saved) { first() }}
	result, err := l.Connect(t.Context(), req)
	must(t, err)
	if len(l.sims["c"].CallsTo("dist/startDistribution")) == 0 {
		t.Fatal("there was no rescue")
	}
	if result.Route.Restart {
		t.Error("the music of the selected zones starts again")
	}
	l.wantHears("other", "b.main", "e.main")
	l.wantHears("input:av1", "a.main", "d.main")
}

// TestRemoteWhileAReceiverIsBusy: yamusi repeats a request that a receiver refused for a moment, but not if somebody chose
// something there meanwhile.
func TestRemoteWhileAReceiverIsBusy(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602, sim.RXS602)
	l.play("song", ConnectRequest{ZoneIDs: l.ids("b.main", "a.main", "c.main"), ReceiverID: l.id("b")})
	l.wantHears("song", "b.main", "a.main", "c.main")
	var told Saved
	first := sync.OnceFunc(func() {
		l.sims["a"].Refuse("main/setInput", yxc.CodeGuarded, 10)
		l.when("a", "main/setInput", func() { l.sims["a"].SetInputByRemote("main", "av1") })
	})
	result, err := l.Connect(t.Context(), ConnectRequest{ZoneIDs: l.ids("b.main"), Input: "hdmi1", Before: func(now Saved) {
		told = now
		first()
	}})
	must(t, err)
	l.wantTheirs(result, told, "input:av1", "a.main")
}

// TestRemoteTurnsOffTheLeaderWhileItLinks: the others go on without it, although a receiver that is off can't be linked.
func TestRemoteTurnsOffTheLeaderWhileItLinks(t *testing.T) {
	p := quick
	p.react = 500 * time.Millisecond
	l := newLab(t, labOptions{pace: &p}, sim.RXA6A, sim.RXS602, sim.RXS602, sim.RXS602)
	l.play("song", ConnectRequest{ZoneIDs: l.ids("b.main", "a.main", "c.main", "d.main"), ReceiverID: l.id("b")})
	l.wantHears("song", "b.main", "a.main", "c.main", "d.main")
	var told Saved
	first := sync.OnceFunc(func() {
		l.when("a", "dist/setServerInfo", func() { l.sims["a"].SetPowerByRemote("main", false) })
	})
	result, err := l.Connect(t.Context(), ConnectRequest{ZoneIDs: l.ids("b.main"), Input: "hdmi1", Before: func(now Saved) {
		told = now
		first()
	}})
	must(t, err)
	for _, m := range result.Moves {
		l.start("song", &Result{Route: &m.Route})
	}
	l.wantHears("song", "c.main", "d.main")
	l.wantTheirs(result, told, "", "a.main")
	l.wantOn(false, "a.main")
}

// TestRemoteAfterLinkingFailed: yamusi turned a zone off, and then somebody turns it on with something else.
func TestRemoteAfterLinkingFailed(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602, sim.RXS602)
	l.play("song", ConnectRequest{ZoneIDs: l.ids("b.main", "a.main", "c.main"), ReceiverID: l.id("b")})
	l.wantHears("song", "b.main", "a.main", "c.main")
	l.remember(t.Context(), func(m *memory) { m.Woken = l.ids("a.main", "c.main") })
	var told Saved
	first := sync.OnceFunc(func() {
		l.sims["a"].Refuse("dist/startDistribution", yxc.CodeInternalError, -1)
		l.when("c", "main/setPower", func() { l.sims["c"].SetInputByRemote("main", "av1") })
	})
	result, err := l.Connect(t.Context(), ConnectRequest{ZoneIDs: l.ids("b.main"), Input: "hdmi1", Before: func(now Saved) {
		told = now
		first()
	}})
	must(t, err)
	l.wantTheirs(result, told, "input:av1", "c.main")
}

// TestRemoteBetweenTwoLooks: Main is switched right after yamusi looked at it. The look at a zone that follows it shows that.
func TestRemoteBetweenTwoLooks(t *testing.T) {
	p := quick
	p.active, p.idle = time.Minute, time.Minute // Only the action itself asks for the state.
	l := newLab(t, labOptions{pace: &p}, sim.RXS602, sim.RXS602, sim.RXA6A)
	l.play("song", ConnectRequest{ZoneIDs: l.ids("b.main", "a.main", "c.main"), ReceiverID: l.id("b")})
	l.sims["c"].SetInputByRemote("zone2", yxc.InputMainSync)
	l.wantHears("song", "b.main", "a.main", "c.main", "c.zone2")
	l.LookAgain(t.Context(), l.ids("c.main"))
	var told Saved
	first := sync.OnceFunc(func() {
		l.when("a", "main/setInput", func() {
			l.when("c", "zone2/getStatus", func() { l.sims["c"].SetInputByRemote("main", "av1") })
		})
	})
	result, err := l.Connect(t.Context(), ConnectRequest{ZoneIDs: l.ids("b.main"), Input: "hdmi1", Before: func(now Saved) {
		told = now
		first()
	}})
	must(t, err)
	l.wantTheirs(result, told, "input:av1", "c.main", "c.zone2")
}

// TestRemoteTakesTwoLeaders: one after the other. The last zone goes on by itself.
func TestRemoteTakesTwoLeaders(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602, sim.RXS602, sim.RXS602)
	l.play("song", ConnectRequest{ZoneIDs: l.ids("b.main", "a.main", "c.main", "d.main"), ReceiverID: l.id("b")})
	l.wantHears("song", "b.main", "a.main", "c.main", "d.main")
	var told Saved
	first := sync.OnceFunc(func() {
		l.when("a", "main/setInput", func() {
			l.sims["a"].SetInputByRemote("main", "av1")
			l.when("c", "dist/startDistribution", func() { l.sims["c"].SetInputByRemote("main", "av1") })
		})
	})
	result, err := l.Connect(t.Context(), ConnectRequest{ZoneIDs: l.ids("b.main"), Input: "hdmi1", Before: func(now Saved) {
		told = now
		first()
	}})
	must(t, err)
	for _, m := range result.Moves {
		l.start("song", &Result{Route: &m.Route})
	}
	l.wantHears("song", "d.main")
	l.wantTheirs(result, told, "input:av1", "a.main", "c.main")
}

// TestRemoteTakesTheLeaderFromASplitGroup: a zone of the same receiver goes on by itself, and the others with it.
func TestRemoteTakesTheLeaderFromASplitGroup(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602, sim.RXA6A)
	l.play("song", ConnectRequest{ZoneIDs: l.ids("b.main", "a.main", "c.main"), ReceiverID: l.id("b")})
	l.sims["a"].SetInputByRemote("zone2", yxc.InputMainSync)
	l.sims["c"].SetInputByRemote("zone2", yxc.InputMainSync)
	l.wantHears("song", "b.main", "a.main", "a.zone2", "c.main", "c.zone2")
	l.LookAgain(t.Context(), l.ids("a.main", "c.main"))
	var told Saved
	first := sync.OnceFunc(func() {
		l.when("a", "zone2/setInput", func() { l.sims["a"].SetInputByRemote("main", "av1") })
	})
	result, err := l.Connect(t.Context(), ConnectRequest{ZoneIDs: l.ids("b.main"), Input: "hdmi1", Before: func(now Saved) {
		told = now
		first()
	}})
	must(t, err)
	for _, m := range result.Moves {
		l.start("song", &Result{Route: &m.Route})
	}
	l.wantHears("song", "a.zone2", "c.main", "c.zone2")
	l.wantTheirs(result, told, "input:av1", "a.main")
}
