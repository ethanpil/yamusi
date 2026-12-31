package house

import (
	"fmt"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/sim"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

func fixture(t testing.TB, name string) *yxc.Features {
	t.Helper()
	data, err := os.ReadFile("../musiccast/sim/fixtures/" + name + ".features.json")
	if err != nil {
		t.Fatal(err)
	}
	f, err := yxc.ParseFeatures(data)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// syncOnly is a made-up receiver whose Zone 2 hears network music only through main_sync, and whose Zone 3
// only in party mode.
func syncOnly(t testing.TB) *yxc.Features {
	f := fixture(t, sim.RXA6A)
	for i := range f.Zones {
		z := &f.Zones[i]
		if z.ID == yxc.ZoneMain {
			continue
		}
		z.Inputs = slices.DeleteFunc(z.Inputs, func(input string) bool {
			return f.IsNetUSB(input) || (z.ID != yxc.Zone2 && input == yxc.InputMainSync)
		})
	}
	f.Distribution.ServerZones = nil
	return f
}

// oldFirmware can only be linked with receivers like itself, and has just one zone.
func oldFirmware(t testing.TB) *yxc.Features {
	f := fixture(t, sim.RXS602)
	f.Zones = f.Zones[:1]
	f.Distribution.Version, f.Distribution.CompatibleClients = 1, []int{1}
	return f
}

// build makes a world of receivers named a, b, c, and so on. All zones are off and on a cable input.
func build(features ...*yxc.Features) *world {
	w := &world{owned: map[string]bool{}}
	for i, f := range features {
		r := &receiver{
			id: string(rune('a' + i)), name: "Receiver " + string(rune('A'+i)), ip: fmt.Sprintf("192.0.2.%d", i+1),
			online: true, playable: true, features: f, player: yxc.InputServer, quiet: true,
		}
		for j := range f.Zones {
			z := &f.Zones[j]
			input := "aux"
			if !z.HasInput(input) {
				input = "hdmi1"
			}
			r.zones = append(r.zones, zone{
				id: r.id + "." + z.ID, key: z.ID, name: strings.ToUpper(r.id) + " " + z.ID, features: z, input: input, party: z.ID != yxc.ZoneMain,
			})
		}
		w.receivers = append(w.receivers, r)
	}
	return w
}

// play turns zones on and lets them hear new music of yamusi, without asking.
func play(t testing.TB, w *world, zones ...string) *world {
	t.Helper()
	d := (planner)(func(c choices) *draft {
		return planConnect(w, connectTask{zones: zones, input: yxc.InputServer}, c)
	}).settle(choices{auto: true}, verbStop)
	if d == nil {
		t.Fatal("no plan")
	}
	d.own(d.target.receiver, true)
	d.receiver(d.target.receiver).quiet = false
	for _, r := range d.receivers {
		r.cut = false
	}
	return d.world
}

func connect(w *world, task connectTask) planner {
	if task.input == "" {
		task.input = yxc.InputServer
	}
	return func(c choices) *draft { return planConnect(w, task, c) }
}

func release(w *world, off bool, zones ...string) planner {
	return func(c choices) *draft { return planRelease(w, releaseTask{zones: zones, off: off}, c) }
}

func (p planner) ask(w *world, resolve string) (*draft, *model.Conflict) {
	return p.decide(parseChoices(resolve), namer{w})
}

func wantConflict(t *testing.T, c *model.Conflict, kind string, options ...string) {
	t.Helper()
	if c == nil {
		t.Fatalf("got no conflict, want %q", kind)
	}
	var ids []string
	for _, o := range c.Options {
		ids = append(ids, o.ID)
	}
	if c.Kind != kind || !slices.Equal(ids, options) {
		t.Fatalf("got conflict %q with options %q, want %q with %q", c.Kind, ids, kind, options)
	}
}

func wantNoConflict(t *testing.T, d *draft, c *model.Conflict) {
	t.Helper()
	if c != nil {
		t.Fatalf("unexpected conflict %+v", c)
	}
	if d == nil {
		t.Fatal("no plan")
	}
}

func wantZones(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("got zones %q, want %q", got, want)
	}
}

func both(t *testing.T) *world { return build(fixture(t, sim.RXA6A), fixture(t, sim.RXS602)) }

func TestPlanPrefersTheReceiverWithMostZones(t *testing.T) {
	w := both(t)
	d, c := connect(w, connectTask{zones: []string{"b.main", "a.main", "a.zone2"}}).ask(w, "")
	wantNoConflict(t, d, c)
	if d.lead != "a.main" || !d.restart {
		t.Errorf("got lead %s, restart %v", d.lead, d.restart)
	}
	wantZones(t, d.zones, "a.main", "a.zone2", "b.main")
}

func TestPlanAddingAZoneKeepsTheMusic(t *testing.T) {
	w := play(t, both(t), "b.main")
	d, c := connect(w, connectTask{zones: []string{"a.main", "a.zone2", "b.main"}, keep: "b"}).ask(w, "")
	wantNoConflict(t, d, c)
	if d.lead != "b.main" || d.restart {
		t.Errorf("got lead %s, restart %v, want b.main to go on", d.lead, d.restart)
	}
	again, _ := connect(d.world, connectTask{zones: d.zones, keep: "b"}).ask(d.world, "")
	if len(again.steps) > 0 {
		t.Errorf("planning the same again changes something: %+v", again.steps)
	}
}

func TestPlanMovesTheLeadToAZoneThatCanServe(t *testing.T) {
	// Zone 3 can't send its music, so it has to follow the other receiver.
	w := play(t, both(t), "a.zone3")
	d, c := connect(w, connectTask{zones: []string{"a.zone3", "b.main"}, keep: "a"}).ask(w, "")
	wantNoConflict(t, d, c)
	if d.lead != "b.main" || !d.restart {
		t.Errorf("got lead %s, restart %v", d.lead, d.restart)
	}
}

func TestPlanSharedPlayer(t *testing.T) {
	w := play(t, both(t), "a.main")
	p := connect(w, connectTask{zones: []string{"a.zone2"}})
	_, c := p.ask(w, "")
	wantConflict(t, c, model.ConflictShared, "add:a.main", "stop:a.main")
	d, c := p.ask(w, "add:a.main")
	wantNoConflict(t, d, c)
	wantZones(t, d.zones, "a.main", "a.zone2")
	d, c = p.ask(w, "stop:a.main")
	wantNoConflict(t, d, c)
	wantZones(t, d.zones, "a.zone2")
	if _, main := d.zone("a.main"); main.on {
		t.Error("Main would hear the new music")
	}
}

func TestPlanAsksAboutAnIdleZoneThatWouldSound(t *testing.T) {
	w := play(t, both(t), "a.main")
	w.owned = nil
	w.receiver("a").quiet = true
	_, c := connect(w, connectTask{zones: []string{"a.zone2"}}).ask(w, "")
	wantConflict(t, c, model.ConflictShared, "add:a.main", "stop:a.main")
	// With a cable input, Main stays silent.
	d, c := connect(w, connectTask{zones: []string{"a.zone2"}, input: "hdmi2"}).ask(w, "")
	wantNoConflict(t, d, c)
}

func TestPlanZoneThatFollowsMain(t *testing.T) {
	w := both(t)
	_, c := connect(w, connectTask{zones: []string{"b.zone2"}}).ask(w, "")
	wantConflict(t, c, model.ConflictNeedsMain, "add:b.main")
	p := connect(w, connectTask{zones: []string{"a.main", "b.zone2"}})
	_, c = p.ask(w, "")
	wantConflict(t, c, model.ConflictNeedsMain, "add:b.main", "skip:b.zone2")
	d, c := p.ask(w, "add:b.main")
	wantNoConflict(t, d, c)
	wantZones(t, d.zones, "a.main", "b.main", "b.zone2")
	d, c = p.ask(w, "skip:b.zone2")
	wantNoConflict(t, d, c)
	wantZones(t, d.zones, "a.main")
}

func TestPlanPartyModeWakesOtherZones(t *testing.T) {
	w := build(syncOnly(t))
	p := connect(w, connectTask{zones: []string{"a.main", "a.zone3"}})
	_, c := p.ask(w, "")
	wantConflict(t, c, model.ConflictShared, "add:a.zone2", "stop:a.zone2")
	d, c := p.ask(w, "stop:a.zone2")
	wantNoConflict(t, d, c)
	if _, z := d.zone("a.zone2"); z.on {
		t.Error("Zone 2 stays on")
	}
	// Main sync wakes nobody.
	d, c = connect(w, connectTask{zones: []string{"a.main", "a.zone2"}}).ask(w, "")
	wantNoConflict(t, d, c)
}

func TestPlanUnreachable(t *testing.T) {
	w := both(t)
	p := connect(w, connectTask{zones: []string{"a.main", "a.zone4"}})
	_, c := p.ask(w, "")
	wantConflict(t, c, model.ConflictUnreachable, "skip:a.zone4")
	d, c := p.ask(w, "skip:a.zone4")
	wantNoConflict(t, d, c)
	wantZones(t, d.zones, "a.main")
	if d, _ := connect(w, connectTask{zones: []string{"a.zone4"}}).ask(w, ""); d != nil {
		t.Error("Zone 4 can't play this")
	}
}

func TestPlanStoppingOneOfSeveral(t *testing.T) {
	w := play(t, both(t), "a.main", "a.zone2", "b.main")
	t.Run("client", func(t *testing.T) {
		_, z := w.zone("b.main")
		z.earlier = "hdmi2"
		d, c := release(w, false, "b.main").ask(w, "")
		wantNoConflict(t, d, c)
		if _, z := d.zone("b.main"); !z.on || z.input != "hdmi2" {
			t.Errorf("got %+v, want its earlier input", z)
		}
		if len(d.moves) > 0 || d.receiver("a").link.role == yxc.RoleServer {
			t.Error("the leader should go on alone")
		}
	})
	t.Run("client that was off", func(t *testing.T) {
		w := w.clone()
		_, z := w.zone("b.main")
		z.earlier, z.woken = "hdmi2", true
		d, c := release(w, false, "b.main").ask(w, "")
		wantNoConflict(t, d, c)
		if _, z := d.zone("b.main"); z.on || z.input == "hdmi2" {
			t.Errorf("got %+v, want it off without a sound from its earlier input", z)
		}
		z.earlier = yxc.InputServer
		d, c = release(w, false, "b.main").ask(w, "")
		wantNoConflict(t, d, c)
		if _, z := d.zone("b.main"); !z.on || z.input != yxc.InputServer {
			t.Errorf("got %+v, want it on, because its earlier input is silent", z)
		}
	})
	t.Run("shares the player", func(t *testing.T) {
		d, c := release(w, false, "a.zone2").ask(w, "")
		wantNoConflict(t, d, c)
		if _, z := d.zone("a.zone2"); z.on {
			t.Error("Zone 2 can only be silenced by turning it off")
		}
		if len(d.steps) != 1 {
			t.Errorf("want one step, got %+v", d.steps)
		}
	})
	t.Run("whole leader", func(t *testing.T) {
		d, c := release(w, false, "a.main", "a.zone2").ask(w, "")
		wantNoConflict(t, d, c)
		if len(d.moves) != 1 || d.moves[0].lead != "b.main" {
			t.Fatalf("got moves %+v, want b.main to take over", d.moves)
		}
		if _, z := d.zone("a.main"); !z.on {
			t.Error("Main should stay on")
		}
	})
	t.Run("everything", func(t *testing.T) {
		d, c := release(w, false, "a.main", "a.zone2", "b.main").ask(w, "")
		wantNoConflict(t, d, c)
		if len(d.ended) != 1 || len(d.moves) > 0 {
			t.Errorf("got ended %v, moves %v", d.ended, d.moves)
		}
	})
}

func TestPlanStoppingAZoneThatAnotherFollows(t *testing.T) {
	w := play(t, both(t), "b.main", "b.zone2")
	p := release(w, false, "b.main")
	_, c := p.ask(w, "")
	wantConflict(t, c, model.ConflictFollows, "stop:b.zone2")
	if c.Options[0].Label != "Stop both" {
		t.Errorf("got label %q", c.Options[0].Label)
	}
	d, c := p.ask(w, "stop:b.zone2")
	wantNoConflict(t, d, c)
	if d.receiver("b").party {
		t.Error("yamusi's party mode should end")
	}
	for _, id := range []string{"b.main", "b.zone2"} {
		if _, z := d.zone(id); !z.on {
			t.Errorf("%s should stay on", id)
		}
	}
	d, c = release(w, false, "b.zone2").ask(w, "")
	wantNoConflict(t, d, c)
	if _, z := d.zone("b.zone2"); z.on || d.receiver("b").party {
		t.Error("Zone 2 should be off and the party over")
	}
}

func TestPlanNewMusicMovesTheOldOneAway(t *testing.T) {
	w := play(t, both(t), "a.main", "b.main")
	d, c := connect(w, connectTask{zones: []string{"a.main"}}).ask(w, "")
	wantNoConflict(t, d, c)
	if len(d.moves) != 1 || d.moves[0].to != (source{"b", yxc.InputServer}) {
		t.Fatalf("got moves %+v", d.moves)
	}
	// Music that yamusi doesn't own can't move.
	w.owned = nil
	_, c = connect(w, connectTask{zones: []string{"a.main"}}).ask(w, "")
	wantConflict(t, c, model.ConflictShared, "add:b.main", "stop:b.main")
}

// randomWorld changes a world with random legal steps, as people and other apps would.
func randomWorld(t testing.TB, rng *rand.Rand, w *world) *world {
	for range rng.IntN(3) {
		zones := randomZones(rng, w)
		if connect(w, connectTask{zones: zones}).settle(choices{auto: true}, verbStop) != nil {
			w = play(t, w, zones...)
		}
	}
	for range rng.IntN(6) {
		r := w.receivers[rng.IntN(len(w.receivers))]
		z := &r.zones[rng.IntN(len(r.zones))]
		switch rng.IntN(6) {
		case 0, 1:
			w.apply(step{kind: stepPower, receiver: r.id, zones: []string{z.key}, on: rng.IntN(4) > 0})
		case 2, 3:
			input := z.features.Inputs[rng.IntN(len(z.features.Inputs))]
			if rng.IntN(2) == 0 && z.features.HasInput(yxc.InputServer) {
				input = yxc.InputServer
			}
			if z.on && !r.inParty(z) && input != yxc.InputMCLink {
				w.apply(step{kind: stepInput, receiver: r.id, zones: []string{z.key}, input: input})
				r.quiet = rng.IntN(2) == 0
			}
		case 4:
			if main := r.zone(yxc.ZoneMain); main.on && len(r.zones) > 1 {
				w.apply(step{kind: stepParty, receiver: r.id, on: !r.party})
				r.partyIsOurs = r.party && rng.IntN(2) == 0
			}
		case 5:
			randomLink(rng, w, r)
		}
	}
	for _, r := range w.receivers {
		w.owned[r.id] = r.player == yxc.InputServer && w.heard(r) && rng.IntN(3) > 0
		r.online, r.cut = rng.IntN(12) > 0, false
		for i := range r.zones {
			if rng.IntN(2) == 0 {
				r.zones[i].earlier = r.zones[i].features.Inputs[rng.IntN(len(r.zones[i].features.Inputs))]
			}
		}
	}
	return w
}

func randomZones(rng *rand.Rand, w *world) []string {
	all := w.zoneIDs(func(r *receiver, _ *zone) bool { return r.online })
	rng.Shuffle(len(all), func(i, j int) { all[i], all[j] = all[j], all[i] })
	return all[:min(len(all), 1+rng.IntN(5))]
}

func randomLink(rng *rand.Rand, w *world, leader *receiver) {
	client := w.receivers[rng.IntN(len(w.receivers))]
	key := leader.features.Distribution.ZonesThatServe()[0]
	if client == leader || leader.link.role != "" || client.link.role != "" || !leader.zone(key).on ||
		!canLink(leader, key, leader.zone(key).input, client) {
		return
	}
	main := client.zone(yxc.ZoneMain)
	main.on = true
	w.apply(step{kind: stepLink, receiver: leader.id, zones: []string{key}, joins: []join{{receiver: client.id, zones: []string{main.key}}}})
}

// checkSteps replays the steps and fails if a receiver would refuse one.
func checkSteps(t *testing.T, before *world, steps []step) {
	t.Helper()
	w := before.clone()
	for i, s := range steps {
		r := w.receiver(s.receiver)
		refuse := func(why string) { t.Fatalf("step %d of %+v: %s", i, steps, why) }
		if r != nil && !r.online {
			refuse("the receiver is offline")
		}
		switch s.kind {
		case stepInput:
			for _, key := range s.zones {
				switch z := r.zone(key); {
				case !z.on:
					refuse("the zone is off")
				case r.inParty(z):
					refuse("party mode")
				case !z.features.HasInput(s.input):
					refuse("no such input")
				}
			}
		case stepParty:
			if s.on && !r.zone(yxc.ZoneMain).on {
				refuse("Main is off")
			}
		case stepLink:
			switch z := r.zone(s.zones[0]); {
			case !z.on || !r.linkable(z.input):
				refuse("the leader has nothing to send")
			case !r.features.Distribution.CanServe(z.key), r.link.role == yxc.RoleClient:
				refuse("it can't lead")
			}
			for _, j := range s.joins {
				c := w.receiver(j.receiver)
				if c.link.role == yxc.RoleServer || !c.online {
					refuse("the client leads or is offline")
				}
				for _, key := range j.zones {
					if z := c.zone(key); !z.on || c.inParty(z) || !z.features.HasInput(yxc.InputMCLink) {
						refuse("the client's zone can't follow")
					}
				}
			}
		case stepUnlink:
			if r != nil && r.link.role != yxc.RoleServer {
				refuse("nothing to unlink")
			}
		}
		w.apply(s)
	}
}

// checkRule fails if a zone that nobody named hears something else in the end.
func checkRule(t *testing.T, w *world, d *draft, fresh bool) {
	t.Helper()
	for _, r := range w.receivers {
		for i := range r.zones {
			z := &r.zones[i]
			if !r.online || slices.Contains(d.zones, z.id) || slices.Contains(d.stopped, z.id) {
				continue
			}
			now, zoneNow := d.zone(z.id)
			was, is := w.sound(r, z), d.sound(now, zoneNow)
			for _, m := range d.moves {
				if m.to == is {
					is = m.from
				}
			}
			if z.on != zoneNow.on || was != is || (fresh && d.target != (source{}) && d.source(now, zoneNow) == d.target) {
				t.Fatalf("%s wasn't selected, but changed from %v (on: %v) to %v (on: %v)\nsteps %+v",
					z.id, was, z.on, is, zoneNow.on, d.steps)
			}
		}
	}
}

// follow sends back every option, until there are no questions left.
func follow(t *testing.T, w *world, p planner, asked []string, check func(*draft)) {
	t.Helper()
	resolve := asked[len(asked)-1]
	d, c := p.ask(w, resolve)
	if c == nil {
		if d != nil {
			check(d)
		} else if resolve != "" {
			t.Fatalf("option %q leads nowhere", resolve)
		}
		return
	}
	if c.Kind != model.ConflictUnreachable && c.Kind != model.ConflictNeedsMain && len(c.Options) == 0 {
		t.Fatalf("no way out of %+v after %q", c, resolve)
	}
	for _, o := range c.Options {
		if slices.Contains(asked, o.ID) {
			t.Fatalf("the questions go in circles: %q, then %q", asked, o.ID)
		}
		follow(t, w, p, append(slices.Clone(asked), o.ID), check)
	}
}

func TestPlannerKeepsTheRule(t *testing.T) {
	a6a, s602, synced, old := fixture(t, sim.RXA6A), fixture(t, sim.RXS602), syncOnly(t), oldFirmware(t)
	houses := [][]*yxc.Features{{a6a, s602}, {a6a, s602, synced}, {a6a, s602, old}, {synced, a6a, s602, a6a}, {s602}, {synced, synced, old}}
	rounds := 6000
	if testing.Short() {
		rounds = 500
	}
	for seed := range rounds {
		rng := rand.New(rand.NewPCG(uint64(seed), 1))
		w := randomWorld(t, rng, build(houses[rng.IntN(len(houses))]...))
		zones := randomZones(rng, w)
		if len(zones) == 0 {
			continue
		}
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			task := connectTask{zones: zones, input: yxc.InputServer}
			if rng.IntN(4) == 0 {
				task.input = []string{"hdmi1", "aux", yxc.InputTuner, "spotify", "airplay"}[rng.IntN(5)]
			}
			if sources := w.sources(); len(sources) > 0 && rng.IntN(3) == 0 {
				// Add the zones to something that plays.
				s := sources[rng.IntN(len(sources))]
				if w.receiver(s.receiver).isNetwork(s.input) {
					task = connectTask{zones: union(w.listeners(s), zones), input: s.input, keep: s.receiver}
				}
			}
			follow(t, w, connect(w, task), []string{""}, func(d *draft) {
				checkSteps(t, w, d.steps)
				checkRule(t, w, d, task.keep == "" && task.input == yxc.InputServer)
				for _, id := range d.zones {
					if r, z := d.zone(id); d.source(r, z) != d.target {
						t.Fatalf("%s should hear %v, but hears %v after %+v", id, d.target, d.source(r, z), d.steps)
					}
				}
			})
			if s := (source{task.keep, task.input}); task.keep != "" && w.owned[task.keep] {
				hear := w.listeners(s)
				task := connectTask{zones: zones, input: s.input, keep: s.receiver, leaves: true, from: hear[rng.IntN(len(hear)):]}
				follow(t, w, connect(w, task), []string{""}, func(d *draft) {
					checkSteps(t, w, d.steps)
					checkRule(t, w, d, false)
					for _, id := range union(hear, d.zones) {
						if r, z := d.zone(id); (d.source(r, z) == d.target) != slices.Contains(d.zones, id) {
							t.Fatalf("%s hears %v, but %v moved to %v after %+v", id, d.source(r, z), s, d.zones, d.steps)
						}
					}
					for _, id := range hear {
						if r, z := d.zone(id); !slices.Contains(d.zones, id) && d.sound(r, z) == s {
							t.Fatalf("%s goes on after %+v", id, d.steps)
						}
					}
				})
			}
			off := rng.IntN(2) == 0
			follow(t, w, release(w, off, zones...), []string{""}, func(d *draft) {
				checkSteps(t, w, d.steps)
				checkRule(t, w, d, false)
				for _, id := range d.stopped {
					r, z := d.zone(id)
					was := w.sound(w.zone(id))
					if off && z.on || was != (source{}) && d.sound(r, z) == was {
						t.Fatalf("%s goes on after %+v", id, d.steps)
					}
				}
			})
			if d := connect(w, task).settle(choices{auto: true}, verbStop); d != nil {
				checkSteps(t, w, d.steps)
			}
		})
	}
}

func TestPlanMusicMoves(t *testing.T) {
	last := func(d *draft) (n int) {
		for _, s := range d.steps {
			if s.last {
				n++
			}
		}
		return n
	}
	// Both zones share a network player, so the music goes on without a break.
	w := play(t, both(t), "a.main")
	d, c := connect(w, connectTask{zones: []string{"a.zone2"}, keep: "a", leaves: true, from: []string{"a.main"}}).ask(w, "")
	wantNoConflict(t, d, c)
	if _, main := d.zone("a.main"); d.restart || main.on || last(d) == 0 {
		t.Errorf("restart %v, Main %+v, steps %+v", d.restart, main, d.steps)
	}

	// On another receiver, the old zone only falls silent, and at the end.
	d, c = connect(w, connectTask{zones: []string{"b.main"}, keep: "a", leaves: true, from: []string{"a.main"}}).ask(w, "")
	wantNoConflict(t, d, c)
	if _, main := d.zone("a.main"); !d.restart || !main.on || !d.steps[len(d.steps)-1].last {
		t.Errorf("restart %v, Main %+v, steps %+v", d.restart, main, d.steps)
	}

	// Zones that nobody selected can stay or stop.
	w = play(t, both(t), "a.main", "a.zone2")
	p := connect(w, connectTask{zones: []string{"b.main"}, keep: "a", leaves: true, from: []string{"a.main"}})
	_, c = p.ask(w, "")
	wantConflict(t, c, model.ConflictTogether, "stop:a.zone2", "add:a.zone2")
	d, c = p.ask(w, "add:a.zone2")
	wantNoConflict(t, d, c)
	wantZones(t, d.zones, "a.zone2", "b.main")
	d, c = p.ask(w, "stop:a.zone2")
	wantNoConflict(t, d, c)
	wantZones(t, d.zones, "b.main")
	if d := p.unasked(); d != nil {
		t.Errorf("a plan without an answer: %+v", d.steps)
	}

	// A zone that needs Main takes it along, although the music was to leave it.
	w = play(t, both(t), "b.main")
	p = connect(w, connectTask{zones: []string{"b.zone2"}, keep: "b", leaves: true, from: []string{"b.main"}})
	_, c = p.ask(w, "")
	wantConflict(t, c, model.ConflictNeedsMain, "add:b.main")
	d, c = p.ask(w, "add:b.main")
	wantNoConflict(t, d, c)
	wantZones(t, d.zones, "b.main", "b.zone2")
	if d.restart || last(d) > 0 {
		t.Errorf("restart %v, steps %+v", d.restart, d.steps)
	}
}
