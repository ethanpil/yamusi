package house

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/sim"
	"github.com/ethanpil/yamusi/internal/store"
)

// TestTheRuleWithRealReceivers does random things in a simulated house, and checks after each that nobody else hears
// something else. The simulator decides what zones hear, not the house.
func TestTheRuleWithRealReceivers(t *testing.T) {
	houses := 8
	if testing.Short() {
		houses = 2
	}
	for seed := range houses {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			random := rand.New(rand.NewPCG(uint64(seed), 5))
			change := func(_ string, o *sim.Options) {
				o.Quirks.DropEvents = random.IntN(2) == 0
				o.BuildDelay = time.Duration(random.IntN(40)) * time.Millisecond
				o.PowerOnDelay = time.Duration(random.IntN(20)) * time.Millisecond
				o.Quirks.UnlinkOnInputChange = random.IntN(2) == 0
				o.Quirks.IgnorePlay = random.IntN(2)
				o.Quirks.FailLinks = random.IntN(2)
				o.Quirks.HideLeader = random.IntN(3)
			}
			p := quick
			p.active, p.idle, p.react = 500*time.Millisecond, 500*time.Millisecond, 1500*time.Millisecond
			l := newLab(t, labOptions{change: change, pace: &p}, sim.RXA6A, sim.RXS602, sim.RXA6A, sim.RXS602)
			visit := &visit{lab: l, random: random, songs: map[string]string{}}
			for i := range 25 {
				visit.act(i)
				if t.Failed() {
					return
				}
			}
			l.wantPolite()
		})
	}
}

type visit struct {
	*lab
	random *rand.Rand
	// songs says what yamusi plays, by receiver ID.
	songs map[string]string
}

func (v *visit) zones() []string {
	var all []string
	for _, r := range v.Receivers() {
		for _, z := range r.Zones {
			if z.Music && v.random.IntN(4) == 0 {
				all = append(all, z.ID)
			}
		}
	}
	if len(all) == 0 {
		all = append(all, v.Receivers()[v.random.IntN(4)].Zones[0].ID)
	}
	return all
}

type heard struct {
	on   bool
	what string
}

func (v *visit) heard() map[string]heard {
	all := map[string]heard{}
	for _, r := range v.Receivers() {
		for _, z := range r.Zones {
			zone := v.zone(v.short([]string{z.ID})[0])
			all[z.ID] = heard{zone.On, zone.Hears}
		}
	}
	return all
}

func (v *visit) act(i int) {
	t := v.t
	zones := v.zones()
	song := fmt.Sprintf("song%d", i)
	var act func(resolve string) (*Result, error)
	var what string
	switch n := v.random.IntN(10); {
	case n < 4:
		what = "play"
		act = func(resolve string) (*Result, error) {
			return v.Connect(t.Context(), ConnectRequest{ZoneIDs: zones, Resolve: resolve})
		}
	case n < 6 && len(v.songs) > 0:
		keep := ""
		for id := range v.songs {
			keep = max(keep, id)
		}
		what, song = "add to "+v.short([]string{keep + ".main"})[0], v.songs[keep]
		act = func(resolve string) (*Result, error) {
			return v.Connect(t.Context(), ConnectRequest{ZoneIDs: zones, Keep: keep, Resolve: resolve})
		}
	case n < 7:
		what, song = "input", ""
		input := []string{"av3", "audio2", "tuner"}[v.random.IntN(3)]
		act = func(resolve string) (*Result, error) {
			return v.Connect(t.Context(), ConnectRequest{ZoneIDs: zones, Input: input, Resolve: resolve})
		}
	default:
		off := v.random.IntN(2) == 0
		what, song = fmt.Sprintf("release, off %v", off), ""
		act = func(resolve string) (*Result, error) {
			return v.Release(t.Context(), ReleaseRequest{ZoneIDs: zones, Off: off, Resolve: resolve})
		}
	}
	before := v.heard()
	resolve := ""
	asked := []string{}
	allowed := slices.Clone(zones)
	var result *Result
	for {
		var err error
		result, err = act(resolve)
		conflict, isConflict := errors.AsType[*model.Conflict](err)
		if errors.Is(err, store.ErrInvalid) && !isConflict {
			t.Logf("%d: %s in %v isn't possible: %v", i, what, v.short(zones), err)
			break
		}
		if !isConflict {
			must(t, err)
			break
		}
		if after := v.heard(); !sameSound(before, after) {
			t.Errorf("%d: a question changed something: %v, %v", i, before, after)
		}
		if len(asked) > 10 || len(conflict.Options) == 0 {
			t.Fatalf("%d: %s in %v: no end of questions %v", i, what, v.short(zones), asked)
		}
		option := conflict.Options[v.random.IntN(len(conflict.Options))]
		resolve = option.ID
		asked = append(asked, resolve)
	}
	c := parseChoices(resolve)
	allowed = without(union(allowed, c.add, c.stop), c.skip)
	t.Logf("%d: %s in %v, answers %v", i, what, v.short(zones), asked)
	if result == nil {
		return
	}
	if len(result.Failed) > 0 {
		t.Errorf("%d: failed %+v", i, result.Failed)
	}
	for _, id := range result.Ended {
		delete(v.songs, id)
	}
	moved := map[string]string{}
	for _, m := range result.Moves {
		moved[m.Route.ReceiverID] = v.songs[m.From]
		delete(v.songs, m.From)
	}
	for _, m := range result.Moves {
		id := m.Route.ReceiverID
		v.songs[id] = moved[id]
		v.start(moved[id], &Result{Route: &m.Route})
	}
	if route := result.Route; route != nil {
		if song != "" {
			for id, name := range v.songs {
				if name == song {
					delete(v.songs, id)
				}
			}
			v.songs[route.ReceiverID] = song
			v.start(song, result)
			v.wantHears(song, v.short(route.ZoneIDs)...)
		} else if route.Restart {
			t.Errorf("%d: nothing to start: %+v", i, route)
		}
	}
	matches := func() bool {
		after := v.heard()
		for id, was := range before {
			if !slices.Contains(allowed, id) && after[id] != was {
				return false
			}
		}
		return true
	}
	for deadline := time.Now().Add(5 * time.Second); !matches(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			after := v.heard()
			for id, was := range before {
				if !slices.Contains(allowed, id) && after[id] != was {
					t.Errorf("%d: %v changed from %v to %v", i, v.short([]string{id}), was, after[id])
				}
			}
			return
		}
	}
}

func sameSound(a, b map[string]heard) bool {
	for id := range a {
		if a[id] != b[id] {
			return false
		}
	}
	return true
}
