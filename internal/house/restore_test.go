package house

import (
	"cmp"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/musiccast/sim"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

// interrupt plays something in zones for a moment, and puts all of them back, like an announcement. It returns what a zone
// hears after that is over.
func (l *lab) interrupt(req ConnectRequest, listener string, meanwhile ...func()) []string {
	l.t.Helper()
	req.Resolve = cmp.Or(req.Resolve, ResolveAuto)
	result := l.play("announcement", req)
	l.wantHears("announcement", l.short(req.ZoneIDs)...)
	var ids []string
	for _, z := range result.Before.Zones {
		ids = append(ids, z.ID)
	}
	since := l.Save(ids)
	l.Own(result.Route.ReceiverID, true) // The clip is over, but still counts as yamusi's.
	l.sims[l.short([]string{result.Route.LeaderZoneID})[0][:1]].PressByRemote(yxc.PlaybackStop)
	l.wantHears("", l.short(req.ZoneIDs)...)
	for _, act := range meanwhile {
		act()
	}
	heard := l.listen(listener)
	back := RestoreRequest{To: result.Before, Since: &since}
	if l.Joined(result.Route.ReceiverID, ids) {
		back.Over = result.Route.ReceiverID
	}
	out, err := l.Restore(l.t.Context(), back)
	must(l.t, err)
	if len(out.Failed) > 0 || len(out.Skipped) > 0 && len(meanwhile) == 0 {
		l.t.Errorf("restored: failed %+v, skipped %v", out.Failed, l.short(out.Skipped))
	}
	return heard()
}

// listen notes everything that a zone hears until the returned function is called.
func (l *lab) listen(zone string) (stop func() []string) {
	done := make(chan struct{})
	var all []string
	var running sync.WaitGroup
	running.Go(func() {
		for {
			if now := l.zone(zone).Hears; !slices.Contains(all, now) {
				all = append(all, now)
			}
			select {
			case <-done:
				return
			case <-time.After(200 * time.Microsecond):
			}
		}
	})
	return func() []string { close(done); running.Wait(); return all }
}

// wantQuiet checks that a zone heard nothing.
func (l *lab) wantQuiet(zone string, heard []string) {
	l.t.Helper()
	for _, what := range heard {
		if what != "" {
			l.t.Errorf("%s heard %q, although it was silent before", zone, what)
		}
	}
}

func (l *lab) knows(ok func(w *world) bool) {
	l.t.Helper()
	l.eventually("the house knows", func() bool { return ok(l.snapshot()) })
}

// TestRestoreKeepsOurPartyMode: Zone 2 follows a Main that is off, in the party mode that yamusi turned on. If that ended,
// Zone 2 would play its own input.
func TestRestoreKeepsOurPartyMode(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXS602)
	l.sims["a"].SetInputByRemote(yxc.Zone2, "av3")
	l.play("one", ConnectRequest{ZoneIDs: l.ids("a.main", "a.zone2")})
	l.sims["a"].SetPowerByRemote(yxc.ZoneMain, false)
	l.wantHears("", "a.zone2")
	l.Own(l.id("a"), false)
	l.knows(func(w *world) bool {
		r := w.receiver(l.id("a"))
		return r.partyIsOurs && !r.zones[0].on && r.zones[1].on
	})
	heard := l.interrupt(ConnectRequest{ZoneIDs: l.ids("a.main", "a.zone2")}, "a.zone2")
	l.wantQuiet("a.zone2", heard)
	l.wantOn(false, "a.main")
	l.wantOn(true, "a.zone2")
	if !l.sims["a"].State().PartyMode {
		t.Error("party mode is off")
	}
}

// TestRestoreTurnsPartyModeOnAgain: an announcement in Zone 2 alone ends party mode, because Zone 2 needs an input of its own.
func TestRestoreTurnsPartyModeOnAgain(t *testing.T) {
	for name, input := range map[string]string{"in silence": yxc.InputServer, "with the TV": "hdmi2"} {
		t.Run(name, func(t *testing.T) {
			l := newLab(t, labOptions{}, sim.RXA6A)
			r := l.sims["a"]
			r.SetInputByRemote(yxc.Zone2, "hdmi1")
			r.SetInputByRemote(yxc.Zone3, "av1")
			r.SetInputByRemote(yxc.ZoneMain, input)
			r.SetPartyModeByRemote(true)
			want := l.zone("a.main").Hears
			l.wantHears(want, "a.zone2", "a.zone3")
			l.knows(func(w *world) bool {
				r := w.receivers[0]
				return r.party && r.zones[1].on && r.zones[2].on && r.zones[0].input == input
			})
			heard := l.interrupt(ConnectRequest{ZoneIDs: l.ids("a.zone2")}, "a.zone2")
			l.wantHears(want, "a.main", "a.zone2", "a.zone3")
			l.wantOn(true, "a.main", "a.zone2", "a.zone3")
			if want == "" {
				l.wantQuiet("a.zone2", heard)
			}
			l.wantOn(false, "a.zone4")
			if !r.State().PartyMode {
				t.Error("party mode is off")
			}
			if l.snapshot().receivers[0].partyIsOurs {
				t.Error("it counts as yamusi's now, so yamusi would end it")
			}
		})
	}
}

// TestRestoreLeavesNoisyZonesOff: receivers refuse party mode while Main is off, so it can't come back. The zone's own input
// must not begin to play instead.
func TestRestoreLeavesNoisyZonesOff(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A)
	r := l.sims["a"]
	r.SetInputByRemote(yxc.Zone2, "hdmi1")
	r.SetPowerByRemote(yxc.Zone2, false)
	r.SetPartyModeByRemote(true)
	l.wantHears("", "a.zone2", "a.zone3")
	l.knows(func(w *world) bool { r := w.receivers[0]; return r.party && r.zones[1].on && r.zones[2].on })
	heard := l.interrupt(ConnectRequest{ZoneIDs: l.ids("a.zone3")}, "a.zone2") // It stops Zone 2, which follows Main, too.
	l.wantQuiet("a.zone2", heard)
	l.wantOn(false, "a.main", "a.zone2", "a.zone4")
	l.wantOn(true, "a.zone3")
}

// tunes lets both zones of an RX-S602 play the tuner, and waits until the house knows that.
func (l *lab) tunes(party bool) {
	l.t.Helper()
	r := l.sims["a"]
	r.SetInputByRemote(yxc.ZoneMain, "tuner")
	r.SetPowerByRemote(yxc.ZoneMain, true)
	r.SetInputByRemote(yxc.Zone2, "tuner")
	r.SetPowerByRemote(yxc.Zone2, true)
	l.knows(func(w *world) bool { // Before party mode hides the input of Zone 2.
		r := w.receivers[0]
		return r.zones[0].on && r.zones[1].on && r.zones[0].input == "tuner" && r.zones[1].input == "tuner"
	})
	r.SetPartyModeByRemote(party)
	l.knows(func(w *world) bool { return w.receivers[0].party == party })
}

// wantParty checks the party mode of receiver a. It must never count as yamusi's, or yamusi would end it.
func (l *lab) wantParty(on bool) {
	l.t.Helper()
	l.eventually("party mode is right", func() bool {
		r := l.snapshot().receivers[0]
		return l.sims["a"].State().PartyMode == on && r.party == on && !r.partyIsOurs
	})
}

// TestRestorePartyModeAroundMain: Zone 2 goes on by itself during an announcement in Main. Nobody hears then that party mode is
// off, but Zone 2 must follow Main again after it.
func TestRestorePartyModeAroundMain(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXS602)
	l.tunes(true)
	l.interrupt(ConnectRequest{ZoneIDs: l.ids("a.main")}, "a.zone2")
	l.wantHears("input:tuner", "a.main", "a.zone2")
	l.wantParty(true)
}

// TestRestoreEndsPartyModeOfTheAnnouncement: Zone 2 hears announcements only in party mode, but didn't follow Main before.
func TestRestoreEndsPartyModeOfTheAnnouncement(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXS602)
	l.tunes(false)
	l.interrupt(ConnectRequest{ZoneIDs: l.ids("a.main", "a.zone2")}, "a.zone2")
	l.wantHears("input:tuner", "a.main", "a.zone2")
	l.wantParty(false)
}

// TestRestorePartyModeOfSomebodyElse: Zone 2 can only follow Main in party mode, and was turned off for the announcement.
func TestRestorePartyModeOfSomebodyElse(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXS602)
	r := l.sims["a"]
	r.SetInputByRemote(yxc.ZoneMain, "hdmi1")
	r.SetPowerByRemote(yxc.ZoneMain, true)
	r.SetPartyModeByRemote(true)
	l.knows(func(w *world) bool { r := w.receivers[0]; return r.party && r.zones[0].on && r.zones[1].on })
	l.interrupt(ConnectRequest{ZoneIDs: l.ids("a.main"), Resolve: "stop:" + l.id("a.zone2")}, "a.zone2")
	l.wantHears("input:hdmi1", "a.main", "a.zone2")
	l.wantParty(true)
}

// TestRestoreLeavesPartyModeOff: somebody ends party mode during the announcement. The zones still seem to be as the
// announcement left them.
func TestRestoreLeavesPartyModeOff(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A)
	r := l.sims["a"]
	r.SetInputByRemote(yxc.ZoneMain, "hdmi1")
	r.SetPowerByRemote(yxc.ZoneMain, true)
	r.SetPartyModeByRemote(true)
	l.knows(func(w *world) bool {
		r := w.receivers[0]
		return r.party && r.zones[0].on && r.zones[1].on && r.zones[2].on
	})
	l.interrupt(ConnectRequest{ZoneIDs: l.ids("a.main", "a.zone2", "a.zone3")}, "a.zone2", func() {
		r.SetPartyModeByRemote(false)
		for _, key := range []string{yxc.Zone2, yxc.Zone3} {
			r.SetInputByRemote(key, yxc.InputServer)
			r.SetPowerByRemote(key, true)
		}
		l.knows(func(w *world) bool {
			r := w.receivers[0]
			return !r.party && r.zones[1].on && r.zones[2].on && r.zones[1].input == yxc.InputServer && r.zones[2].input == yxc.InputServer
		})
	})
	l.wantHears("input:hdmi1", "a.main")
	l.wantHears("", "a.zone2", "a.zone3")
	l.wantOn(true, "a.zone2", "a.zone3")
	l.wantParty(false)
}

// TestRestoreKeepsPartyModeOfAPerson: somebody turns on party mode during the announcement. The zones that wake then don't
// keep Main from going back, and follow it.
func TestRestoreKeepsPartyModeOfAPerson(t *testing.T) {
	for name, input := range map[string]string{"with the TV": "hdmi1", "off": ""} {
		t.Run(name, func(t *testing.T) {
			l := newLab(t, labOptions{}, sim.RXA6A)
			r := l.sims["a"]
			if input != "" {
				r.SetInputByRemote(yxc.ZoneMain, input)
				r.SetPowerByRemote(yxc.ZoneMain, true)
				l.knows(func(w *world) bool { r := w.receivers[0]; return r.zones[0].on && r.zones[0].input == input })
			}
			l.interrupt(ConnectRequest{ZoneIDs: l.ids("a.main", "a.zone2")}, "a.zone3", func() {
				r.SetPartyModeByRemote(true)
				l.knows(func(w *world) bool { r := w.receivers[0]; return r.party && r.zones[1].on && r.zones[2].on })
			})
			l.wantOn(input != "", "a.main")
			l.wantOn(true, "a.zone2", "a.zone3")
			l.wantHears(l.zone("a.main").Hears, "a.zone2", "a.zone3")
			l.wantParty(true)
		})
	}
}

// TestRestoreLinkedTunerNextToOwnInputs: two RX-S602 play the announcement in all zones, in party mode. The Mains go back to a
// linked tuner, and each Zone 2 to its own input. Nobody joined the announcement.
func TestRestoreLinkedTunerNextToOwnInputs(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602, sim.RXS602)
	mains, seconds := []string{"b.main", "c.main"}, []string{"b.zone2", "c.zone2"}
	for _, id := range []string{"b", "c"} {
		l.sims[id].SetInputByRemote(yxc.Zone2, "av3")
		l.sims[id].SetPowerByRemote(yxc.Zone2, true)
	}
	l.wantHears("input:av3", seconds...)
	_, err := l.Connect(t.Context(), ConnectRequest{ZoneIDs: l.ids(mains...), Input: "tuner", ReceiverID: l.id("b")})
	must(t, err)
	l.wantHears("input:tuner", mains...)
	heard := l.interrupt(ConnectRequest{ZoneIDs: l.ids("a.main", "b.main", "b.zone2", "c.main", "c.zone2")}, "c.zone2")
	l.wantHears("input:tuner", mains...)
	l.wantHears("input:av3", seconds...)
	l.wantOn(false, "a.main")
	if slices.Contains(heard, "input:tuner") {
		t.Errorf("Zone 2 heard %q", heard)
	}
}

func TestPlanPartyBackNeverWakesOthers(t *testing.T) {
	w := both(t)
	a := w.receiver("a")
	for i := range a.zones {
		a.zones[i].on, a.zones[i].input = a.zones[i].key != yxc.Zone4, yxc.InputServer
	}
	if d := planPartyBack(w, "a", []string{"a.zone2", "a.zone3"}, false); d.any() || len(d.steps) != 1 {
		t.Errorf("affected %v, steps %+v", d.affected, d.steps)
	}
	a.zone(yxc.Zone3).on = false
	wantZones(t, planPartyBack(w, "a", []string{"a.zone2"}, false).affected, "a.zone3")
	a.zone(yxc.Zone3).on, a.zone(yxc.Zone3).input = true, "av1"
	wantZones(t, planPartyBack(w, "a", []string{"a.zone2", "a.zone3"}, false).affected, "a.zone3")
	a.zone(yxc.Zone3).input, a.zone(yxc.ZoneMain).on = yxc.InputServer, false
	wantZones(t, planPartyBack(w, "a", []string{"a.zone2", "a.zone3"}, false).affected, "a.main")
}

// TestPlanKeepsAGroupThatSendsAnotherZone: Zone 2 sends its input to another receiver. A cable input in Zone 3 has nothing
// to do with that, and must not end the link.
func TestPlanKeepsAGroupThatSendsAnotherZone(t *testing.T) {
	w := play(t, both(t), "a.main", "a.zone2", "a.zone3", "b.main")
	d, c := connect(w, connectTask{zones: []string{"a.zone2", "b.main"}, input: "av3", receiver: "a"}).ask(w, "")
	wantNoConflict(t, d, c)
	w = d.world
	d, c = connect(w, connectTask{zones: []string{"a.zone3"}, input: "av1", receiver: "a"}).ask(w, "")
	wantNoConflict(t, d, c)
	if len(d.steps) != 1 || d.steps[0].kind != stepInput {
		t.Errorf("steps %+v", d.steps)
	}
	w = d.world
	w.owned["a"] = false
	d, c = connect(w, connectTask{zones: []string{"a.main"}, input: "net_radio", receiver: "a", keep: "a"}).ask(w, "")
	wantNoConflict(t, d, c)
	for id, input := range map[string]string{"a.main": "net_radio", "a.zone2": "av3", "a.zone3": "av1", "b.main": "av3"} {
		if r, z := d.zone(id); d.source(r, z) != (source{"a", input}) {
			t.Errorf("%s hears %v, want %s", id, d.source(r, z), input)
		}
	}
	// But a group ends if its zone gets the new source, and nobody else wants that.
	w = play(t, both(t), "a.main", "b.main")
	d = planConnect(w, connectTask{zones: []string{"a.main"}, input: "av1", receiver: "a"}, parseChoices("stop:b.main"))
	if d.receiver("a").link.role != yxc.RoleNone && d.receiver("a").link.role != "" {
		t.Errorf("link %+v", d.receiver("a").link)
	}
}

// TestPlanHushNeverSendsNoisyInputs: a zone that was on but silent, and joined for an announcement, must not go back to an
// input with sound first and turn off after that.
func TestPlanHushNeverSendsNoisyInputs(t *testing.T) {
	w := play(t, both(t), "a.main", "b.main")
	_, z := w.zone("b.main")
	z.earlier, z.woken = "hdmi1", false
	d := planRelease(w, releaseTask{zones: []string{"b.main"}, off: true, hush: []string{"b.main"}}, choices{})
	for _, s := range d.steps {
		if s.kind == stepInput {
			t.Errorf("it selects %s", s.input)
		}
	}
	if _, z := d.zone("b.main"); z.on {
		t.Error("the zone is on")
	}
}

// TestRestoreWithoutThoseInTheWay: B can't be silent again, because somebody added its Zone 2, which follows Main. A was off,
// and nothing speaks against that.
func TestRestoreWithoutThoseInTheWay(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXS602, sim.RXS602)
	l.sims["b"].SetInputByRemote(yxc.ZoneMain, yxc.InputServer)
	l.knows(func(w *world) bool { return w.receivers[1].zones[0].on && !w.receivers[0].zones[0].on })
	result := l.play("one", ConnectRequest{ZoneIDs: l.ids("a.main", "b.main")})
	since := l.Save(l.ids("a.main", "b.main"))
	l.play("one", ConnectRequest{ZoneIDs: l.ids("b.zone2"), Keep: result.Route.ReceiverID})
	l.wantHears("one", "a.main", "b.main", "b.zone2")
	out, err := l.Restore(t.Context(), RestoreRequest{To: result.Before, Since: &since})
	must(t, err)
	l.wantOn(false, "a.main")
	l.wantOn(true, "b.main", "b.zone2")
	if len(out.Failed) > 0 || !slices.Equal(out.Skipped, l.ids("b.main")) {
		t.Errorf("failed %+v, skipped %v", out.Failed, l.short(out.Skipped))
	}
}

func TestChanged(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXS602)
	zone := l.ids("a.main")
	l.sims["a"].SetInputByRemote(yxc.ZoneMain, yxc.InputServer)
	l.knows(func(w *world) bool { return w.receivers[0].zones[0].input == yxc.InputServer })
	since := l.Save(zone)
	want := func(want Change, what string) {
		t.Helper()
		l.eventually(what, func() bool { return l.Changed(zone[0], &since) == want })
	}
	want(Unchanged, "nobody did anything")
	l.sims["a"].PlayByOtherApp(yxc.ZoneMain, yxc.InputServer, "Theirs", time.Hour)
	want(ByPeople, "another app plays")
	since = l.Save(zone)
	l.sims["a"].SetInputByRemote(yxc.ZoneMain, "hdmi1")
	want(ByPeople, "somebody chose another input")
	l.sims["a"].SetOffline(true)
	want(Unknown, "the receiver is away")
	if l.Changed(zone[0], nil) != Unchanged || l.Changed(zone[0], &Saved{}) != Unchanged {
		t.Error("nothing was known, so nothing changed")
	}
}
