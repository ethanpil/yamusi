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
		if a.asked.wanted.After(since) && overlap(reach, a.claims) {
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
	return chosen, p.reserve(zoneIDs), true
}

// reserve keeps new announcements out of zones until free is called. mu is held.
func (p *Player) reserve(zoneIDs []string) (free func()) {
	r := &reservation{zoneIDs}
	p.reserved = append(p.reserved, r)
	return func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.reserved = slices.DeleteFunc(p.reserved, func(o *reservation) bool { return o == r })
		p.turned()
	}
}

// choose notes that people chose something for zones, also silence. Automation doesn't count. Everything that people do in
// yamusi comes here: from settle if it changes which zones hear what, from together if it changes what they hear, and from
// PowerOn. mu is held.
func (p *Player) choose(r request) {
	if r.wanted.IsZero() {
		return
	}
	for _, id := range house.Answered(r.zones, r.resolve) {
		p.chosen[id] = later(p.chosen[id], r.wanted)
	}
}

// unchoose goes back to what people had chosen for zones before an undone action, unless they chose something after at,
// when they asked for the undo. Whatever they did in between, such as pausing the wrong music, is undone, too. mu is held.
func (p *Player) unchoose(m *Moment, zones []string, at time.Time) {
	for _, id := range zones {
		if p.chosen[id].After(at) {
			continue
		}
		delete(p.chosen, id)
		if before, ok := m.chosen[id]; ok {
			p.chosen[id] = before
		}
	}
}

// chooseSwitched does that for the zones of a stream that somebody switched without yamusi. Those that only lost their
// network, or the zone that they got the music from, don't count, nor do those that are off after their receiver was away,
// because that is how receivers return from a power cut. mu is held.
func (p *Player) chooseSwitched(s *stream, o house.Observation, v verdict) {
	zones := s.route.ZoneIDs
	if v != taken {
		stay, _ := p.remaining(s, o)
		zones = slices.DeleteFunc(without(zones, stay), func(id string) bool {
			z, err := p.house.Zone(id)
			r, gone := p.house.Receiver(receiverOf(id))
			return err != nil || gone != nil || !r.Online || z.Power && z.StreamID == "" || !z.Power && !s.troubled.IsZero()
		})
	}
	p.choose(request{zones: zones, wanted: p.now()})
	p.house.StayAwake(zones)
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}
