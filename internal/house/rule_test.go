package house

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/sim"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

// A receiver that reads a menu gives no answer, but its zones still play.
func TestBusyReceiverIsAskedAbout(t *testing.T) {
	p := quick
	p.look = 300 * time.Millisecond
	l := newLab(t, labOptions{pace: &p}, sim.RXA6A, sim.RXS602)
	l.play("one", ConnectRequest{ZoneIDs: l.ids("a.main", "b.main")})
	l.wantHears("one", "a.main", "b.main")
	l.sims["b"].ChangeQuirks(func(q *sim.Quirks) { q.Delay = 4 * time.Second })
	time.Sleep(200 * time.Millisecond) // Until a request hangs. Any order is fine, though.
	_, err := l.Connect(t.Context(), ConnectRequest{ZoneIDs: l.ids("a.main")})
	wantConflict(t, asConflict(t, err), model.ConflictShared, "stop:"+l.id("b.main"))
	l.wantHears("one", "a.main", "b.main")
	_, err = l.Release(t.Context(), ReleaseRequest{ZoneIDs: l.ids("a.main")})
	wantConflict(t, asConflict(t, err), model.ConflictFollows, "stop:"+l.id("b.main"))
	l.wantHears("one", "a.main", "b.main")
	result := l.play("two", ConnectRequest{ZoneIDs: l.ids("a.main"), Resolve: "stop:" + l.id("b.main")})
	if len(result.Route.ZoneIDs) != 1 {
		t.Errorf("route: %+v", result.Route)
	}
	l.wantHears("two", "a.main")
	l.wantHears("", "b.main")
}

func asConflict(t *testing.T, err error) *model.Conflict {
	t.Helper()
	conflict, ok := errors.AsType[*model.Conflict](err)
	if !ok {
		t.Fatalf("got %v, want a question", err)
	}
	return conflict
}

// A zone that heard the TV of another receiver hears it again, and that receiver doesn't change.
func TestUndoReturnsToAnotherReceiversInput(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602)
	_, err := l.Connect(t.Context(), ConnectRequest{ZoneIDs: l.ids("a.main", "b.main"), Input: "av1", ReceiverID: l.id("a")})
	must(t, err)
	l.wantHears("input:av1", "a.main", "b.main")
	two := l.play("two", ConnectRequest{ZoneIDs: l.ids("b.main")})
	l.wantHears("two", "b.main")
	out, err := l.Restore(t.Context(), RestoreRequest{To: two.Before})
	must(t, err)
	if len(out.Failed) > 0 {
		t.Errorf("restored: %+v", out)
	}
	l.wantHears("input:av1", "a.main", "b.main")
	l.wantOn(false, "a.zone2", "a.zone3", "b.zone2")
}

// In party mode, zones keep an input of their own, which says nothing about what they hear.
func TestPlanUnaskedKeepsZonesThatFollowMain(t *testing.T) {
	w := both(t)
	b := w.receiver("b")
	b.party = true
	for i := range b.zones {
		b.zones[i].on = true
	}
	b.zone(yxc.ZoneMain).input = yxc.InputMCLink
	b.zone(yxc.Zone2).input = "av3"
	if !w.waits(w.zone("b.zone2")) {
		t.Error("Zone 2 follows Main, but counts as in use for something else")
	}
	b.party = false
	if w.waits(w.zone("b.zone2")) {
		t.Error("Zone 2 plays its own input, but counts as waiting for music")
	}
}

func TestPlanPowerOnAsksAboutZonesThatWouldSound(t *testing.T) {
	w := both(t)
	b := w.receiver("b")
	b.party = true
	b.zone(yxc.Zone2).on = true
	powerOn := func(resolve string) (*draft, *model.Conflict) {
		return planner(func(c choices) *draft { return planPowerOn(w, []string{"b.main"}, c) }).ask(w, resolve)
	}
	_, c := powerOn("")
	wantConflict(t, c, model.ConflictShared, "add:b.zone2", "stop:b.zone2")
	d, c := powerOn("stop:b.zone2")
	wantNoConflict(t, d, c)
	if _, z := d.zone("b.zone2"); z.on {
		t.Error("Zone 2 stays on")
	}
}

// After the router gave an address to another receiver, the one that is offline still has it, too.
func TestAddressBelongsToWhoAnswers(t *testing.T) {
	w := build(fixture(t, sim.RXS602), fixture(t, sim.RXS602))
	w.receivers[0].online = false
	w.receivers[1].ip = w.receivers[0].ip
	if r := w.at(w.receivers[0].ip); r.id != "b" {
		t.Errorf("found %s", r.id)
	}
}

// What was wrong when the cleaning began can be right by now.
func TestTidyLooksAgain(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602)
	l.play("one", ConnectRequest{ZoneIDs: l.ids("a.main", "b.main")})
	old := step{kind: stepUnlink, receiver: l.id("a"), leaves: l.ids("b"), end: true}
	l.tidyUp(t.Context(), old, func() []step { return nil })
	l.wantHears("one", "a.main", "b.main")
}

// Whenever somebody gives up, other zones are as before, and the next request works.
func TestCancelAtEveryStep(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602, sim.RXS602)
	l.sims["c"].SetInputByRemote("main", "hdmi1")
	l.sims["a"].SetInputByRemote("zone3", "av1")
	changes := func() int {
		n := 0
		for _, r := range l.sims {
			for _, c := range r.Calls() {
				if !strings.Contains(c.Endpoint, "/get") {
					n++
				}
			}
		}
		return n
	}
	for step := range 14 {
		both := map[string]string{"a": "av2", "b": "av1"}
		for name, input := range both {
			l.sims[name].SetInputByRemote("main", input)
			l.sims[name].SetPowerByRemote("main", false)
		}
		l.eventually("the house knows", func() bool {
			return !slices.ContainsFunc([]string{"a", "b"}, func(name string) bool {
				z, _ := l.Zone(l.id(name + ".main"))
				return z.Power || z.Input != both[name]
			})
		})
		for _, r := range l.sims {
			r.ForgetCalls()
		}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() {
			defer close(done)
			for changes() < step && ctx.Err() == nil {
				time.Sleep(200 * time.Microsecond)
			}
			cancel()
		}()
		_, err := l.Connect(ctx, ConnectRequest{ZoneIDs: l.ids("a.main", "b.main")})
		cancel()
		<-done
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Errorf("step %d: %v", step, err)
		}
		l.wantHears("input:hdmi1", "c.main")
		l.wantHears("input:av1", "a.zone3")
		if err != nil {
			l.wantHears("", "a.main", "b.main") // Not what they played before they were off.
		}
		l.wantOn(false, "a.zone2", "b.zone2", "c.zone2")
		if step%2 == 0 {
			l.play("one", ConnectRequest{ZoneIDs: l.ids("a.main", "b.main")})
			l.wantHears("one", "a.main", "b.main")
		}
		_, err = l.Release(t.Context(), ReleaseRequest{ZoneIDs: l.ids("a.main", "b.main"), Off: true})
		must(t, err)
		l.wantOn(false, "a.main", "b.main")
		l.eventually("no link is left behind", func() bool {
			return !slices.ContainsFunc([]string{"a", "b", "c"}, func(name string) bool {
				role := l.sims[name].State().Link.Role
				return role == yxc.RoleClient || role == yxc.RoleServer && len(l.sims[name].State().Link.Clients) > 0
			})
		})
	}
}

// In party mode, receivers report Main's input for all zones. What yamusi remembers of a zone's own can be old.
func TestPlanSetsTheInputThatPartyModeHid(t *testing.T) {
	w := both(t)
	a := w.receiver("a")
	a.party = true
	for i := range a.zones {
		a.zones[i].on = a.zones[i].key != yxc.Zone4
		a.zones[i].input = "av1"
	}
	d, c := connect(w, connectTask{zones: []string{"a.main", "a.zone3"}}).ask(w, "")
	wantNoConflict(t, d, c)
	if !slices.ContainsFunc(d.steps, func(s step) bool {
		return s.kind == stepInput && s.input == "av1" && slices.Equal(s.zones, []string{yxc.Zone2})
	}) {
		t.Errorf("Zone 2 is to hear av1, but nothing makes sure of that: %+v", d.steps)
	}
}

// A zone that waits for music which can't come back stays silent. It doesn't begin to play its earlier input.
func TestPlanUnaskedStartsNothing(t *testing.T) {
	w := play(t, both(t), "a.main", "a.zone3")
	w.receiver("a").zone(yxc.ZoneMain).input = "hdmi1" // Zone 3 can't send music to others.
	w.receiver("b").playable = false                   // And this one can't lead.
	b := w.receiver("b").zone(yxc.ZoneMain)
	b.on, b.input, b.earlier = true, yxc.InputMCLink, "hdmi1"
	d := connect(w, connectTask{zones: []string{"b.main", "a.zone3"}, keep: "a"}).unasked()
	if d == nil {
		t.Fatal("Zone 3 can go on")
	}
	if _, z := d.zone("b.main"); z.input != yxc.InputMCLink || !z.on {
		t.Errorf("it changed to %+v", z)
	}
	wantZones(t, d.zones, "a.zone3")
}

// Receivers that are linked to a leader hear it at once, so its old music has to end first.
func TestPlanStopsTheOldMusicBeforeItLinks(t *testing.T) {
	w := play(t, both(t), "a.main")
	d, c := connect(w, connectTask{zones: []string{"a.main", "b.main"}}).ask(w, "")
	wantNoConflict(t, d, c)
	stop := slices.IndexFunc(d.steps, func(s step) bool { return s.kind == stepStop })
	link := slices.IndexFunc(d.steps, func(s step) bool { return s.kind == stepLink })
	if stop < 0 || link < stop {
		t.Errorf("steps %+v", d.steps)
	}
	d, c = connect(w, connectTask{zones: []string{"a.main", "b.main"}, keep: "a"}).ask(w, "")
	wantNoConflict(t, d, c)
	if d.restart || slices.ContainsFunc(d.steps, func(s step) bool { return s.kind == stepStop }) {
		t.Errorf("one more zone interrupts the music: %+v", d.steps)
	}
}
