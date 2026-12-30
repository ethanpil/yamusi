package player

import (
	"slices"
	"time"

	"github.com/ethanpil/yamusi/internal/house"
)

// Reserve is for schedules, right before they start something. Whoever plays something by hand wants it now.
//
// It returns false while an announcement is on its way in the zones or on their receivers, because the music would cut it
// off. That is never longer than the announcement may take. It also does while a request that people made after since is still
// at work there. Otherwise, new announcements wait there until free is called. chosen are all zones in the house for which
// people chose something after since.
func (p *Player) Reserve(zoneIDs []string, since time.Time) (chosen []string, free func(), ok bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	reach := p.reach(zoneIDs)
	for _, i := range p.interruptions {
		// It doesn't know how long it takes while it waits for its zones. Going back takes a moment, too.
		over := i.until.IsZero() || i.until.Add(p.pace.begin).After(p.now())
		if over && !i.back && overlap(reach, p.reach(i.before.zones())) {
			return nil, nil, false
		}
	}
	for _, a := range p.actions {
		if a.wanted.After(since) && overlap(reach, a.claims) {
			return nil, nil, false
		}
	}
	for _, r := range p.requests { // Yamusi can still be looking for the songs.
		if r.wanted.After(since) && overlap(reach, p.reach(r.zones)) {
			return nil, nil, false
		}
	}
	now := p.now().Round(0) // Without the monotonic clock, or a clock that was set back wouldn't show.
	for id, at := range p.chosen {
		if at.After(since) && !at.Round(0).After(now) {
			chosen = append(chosen, id)
		}
	}
	slices.Sort(chosen)
	r := &reservation{zoneIDs}
	p.reserved = append(p.reserved, r)
	return chosen, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.reserved = slices.DeleteFunc(p.reserved, func(o *reservation) bool { return o == r })
		p.turned()
	}, true
}

// choose notes that people chose something for zones, also silence. mu is held.
func (p *Player) choose(zones []string, at time.Time) {
	for _, id := range zones {
		p.chosen[id] = later(p.chosen[id], at)
	}
}

// chooseSwitched does that for the zones of a stream that somebody switched without yamusi. Those that only lost their
// network, or the zone that they got the music from, don't count. mu is held.
func (p *Player) chooseSwitched(s *stream, o house.Observation, v verdict) {
	zones := s.route.ZoneIDs
	if v != taken {
		stay, _ := p.remaining(s, o)
		zones = slices.DeleteFunc(without(zones, stay), func(id string) bool {
			z, err := p.house.Zone(id)
			r, gone := p.house.Receiver(receiverOf(id))
			return err != nil || gone != nil || !r.Online || z.Power && z.StreamID == ""
		})
	}
	p.choose(zones, p.now())
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}
