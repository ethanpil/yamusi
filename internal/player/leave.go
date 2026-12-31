package player

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/ethanpil/yamusi/internal/house"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

// Others change receivers, too: with the remote, another app, or the power plug. Yamusi gives way at once. It takes
// nothing back that somebody wanted otherwise.

// followZones takes note of zones that came or went while the receiver plays on. It returns false if the music has to
// move, because the zone that the others got it from is gone. mu is held.
func (p *Player) followZones(s *stream, o house.Observation) bool {
	if s.busy > 0 {
		return true
	}
	p.rejoinLost(s, o)
	left, came := without(s.route.ZoneIDs, o.ZoneIDs), without(o.ZoneIDs, s.route.ZoneIDs)
	if len(left)+len(came) == 0 {
		return true
	}
	if !slices.Contains(o.ZoneIDs, s.route.LeaderZoneID) {
		if stay, _ := p.remaining(s, o); len(without(stay, o.ZoneIDs)) > 0 {
			p.moveTo(s, stay, "")
			return false
		}
	}
	for _, zone := range left {
		r, err := p.house.Receiver(receiverOf(zone))
		z, gone := p.house.Zone(zone)
		switch {
		case err != nil || gone != nil:
		case !r.Online, z.Power && z.Input == yxc.InputMCLink:
			// Nobody switched it, so it lost its network. The leader can notice that first.
			s.miss(zone, p.now())
		case !z.Power:
			if s.off == nil {
				s.off = map[string]time.Time{}
			}
			s.off[zone] = p.now()
		}
	}
	p.setZones(s, o.ZoneIDs)
	return true
}

// absence is a zone that dropped out of a stream because of its network.
type absence struct {
	since time.Time
	// tried is when it was last asked to join again.
	tried time.Time
	// away says that its receiver was seen offline since then.
	away bool
}

func (s *stream) miss(zone string, now time.Time) {
	if s.lost == nil {
		s.lost = map[string]absence{}
	}
	s.lost[zone] = absence{since: now, tried: now}
}

// setZones notes who hears the stream. mu is held.
func (p *Player) setZones(s *stream, zones []string) {
	if len(zones) == len(s.route.ZoneIDs) && len(without(zones, s.route.ZoneIDs)) == 0 {
		return
	}
	s.route.ZoneIDs = slices.Clone(zones)
	s.route.Listeners = p.listeners(zones, s.route.Listeners)
	if !slices.Contains(zones, s.route.LeaderZoneID) {
		for _, zone := range zones {
			if receiverOf(zone) == s.route.ReceiverID {
				s.route.LeaderZoneID = zone
				break
			}
		}
	}
	s.recheck = true
	p.save(s, false)
	p.changed()
}

// listeners describes zones that joined or left without an action.
func (p *Player) listeners(zones []string, known []house.Listener) []house.Listener {
	var list []house.Listener
	for _, id := range zones {
		i := slices.IndexFunc(known, func(l house.Listener) bool { return l.ReceiverID+"."+l.Zone == id })
		if i >= 0 {
			list = append(list, known[i])
			continue
		}
		r, err := p.house.Receiver(receiverOf(id))
		if err != nil {
			continue
		}
		for _, z := range r.Zones {
			if z.ID == id {
				list = append(list, house.Listener{ReceiverID: r.ID, Model: r.Model, Zone: z.Key, FollowsMain: z.FollowsMain})
			}
		}
	}
	return list
}

// remaining lists the zones of a stream that nobody switched, even if they hear something else now, because the zone
// that they got the music from was switched. why says in a few words what happened to one of the others.
func (p *Player) remaining(s *stream, o house.Observation) (stay []string, why string) {
	hears := o.Online && o.Input == yxc.InputServer
	zones := s.route.ZoneIDs
	for id, lost := range s.lost { // The group can end a moment before the leader's zone looks off.
		if p.now().Sub(lost.since) < leavesSoon {
			zones = union(zones, []string{id})
		}
	}
	for _, id := range zones {
		if hears && slices.Contains(o.ZoneIDs, id) {
			stay = append(stay, id)
			continue
		}
		if p.hearsAnother(id, s) {
			continue
		}
		z, err := p.house.Zone(id)
		if err == nil && receiverOf(id) != s.route.ReceiverID && z.Power && z.Input == yxc.InputMCLink {
			stay = append(stay, id)
			continue
		}
		if reason := p.house.Why(id, s.route.ReceiverID); why == "" {
			why = reason
		}
	}
	// Zones that can only follow Main can't stay without it.
	stay = slices.DeleteFunc(stay, func(id string) bool {
		z, err := p.house.Zone(id)
		return err != nil || z.FollowsMain && !slices.Contains(stay, receiverOf(id)+"."+yxc.ZoneMain)
	})
	return stay, why
}

// hearsAnother reports whether another stream has the zone by now. mu is held.
func (p *Player) hearsAnother(zone string, s *stream) bool {
	return slices.ContainsFunc(p.streams, func(o *stream) bool { return o != s && slices.Contains(o.route.ZoneIDs, zone) })
}

// leave deals with a player that no zone hears anymore. mu is held.
func (p *Player) leave(s *stream, o house.Observation) time.Duration {
	stay, why := p.remaining(s, o)
	if len(stay) == 0 {
		p.park(s, why)
		return 0
	}
	p.moveTo(s, stay, why)
	return p.pace.loading
}

// vanished deals with a receiver that doesn't answer. If others got their music from it, they go on without it.
// Otherwise the stream waits for it for a while. mu is held.
func (p *Player) vanished(s *stream) time.Duration {
	s.disturbed = true
	wait := p.trouble(s)
	if !p.has(s) {
		return 0
	}
	stay, _ := p.remaining(s, house.Observation{})
	if len(stay) == 0 || !s.goal.playing {
		return wait
	}
	for _, zone := range without(s.route.ZoneIDs, stay) {
		if receiverOf(zone) == s.route.ReceiverID {
			s.miss(zone, p.now())
		}
	}
	p.moveTo(s, stay, "")
	return wait
}

// leavesSoon is how long after its music a receiver can report that a zone left.
const leavesSoon = 2 * time.Second

// moveTo lets the music go on in the given zones from another receiver. If that doesn't work, the stream gives way. mu
// is held.
func (p *Player) moveTo(s *stream, zones []string, why string) {
	s.busy++
	if !s.goal.playing && p.now().Sub(s.stoppedAt) < leavesSoon {
		s.goal.playing = true // It only stopped because the zone left.
	}
	s.rest(p.now(), p.speed, s.status)
	if s.goal.playing {
		s.status = model.StateLoading
	}
	from := s.route.ReceiverID
	p.log.Info("music goes on from another receiver", "stream", s.id, "zones", zones)
	p.goRun(func(ctx context.Context) {
		err := p.connectMore(ctx, s, zones)
		p.mu.Lock()
		defer p.mu.Unlock()
		s.busy--
		signal(s.kick)
		if err == nil || errors.Is(err, ErrSuperseded) || !p.has(s) || s.route.ReceiverID != from {
			return
		}
		p.log.Info("music couldn't go on", "stream", s.id, "error", err)
		if ctx.Err() != nil {
			return
		}
		if p.quietFor(s) {
			if why == "" {
				why = p.receiverName(from) + " stopped playing"
			}
			p.park(s, why)
			return
		}
		// Trying again wouldn't help. It goes on in the zones that still hear it.
		if receiver, err := p.house.Player(from); err == nil {
			p.setZones(s, receiver.Last().ZoneIDs)
		}
	})
}

// quietFor reports whether nobody hears the stream's receiver. mu is held.
func (p *Player) quietFor(s *stream) bool {
	receiver, err := p.house.Player(s.route.ReceiverID)
	if err != nil {
		return true
	}
	o := receiver.Last()
	return !o.Online || o.Input != yxc.InputServer || len(o.ZoneIDs) == 0
}

// connectMore connects zones to a stream that keeps playing, without a question to anybody.
func (p *Player) connectMore(ctx context.Context, s *stream, zones []string) error {
	a, err := p.begin(ctx, zones, claim{polite: true, keep: s.id})
	if err != nil {
		return err
	}
	defer a.end()
	p.mu.Lock()
	keep, alive := s.route.ReceiverID, p.has(s)
	p.mu.Unlock()
	if !alive {
		return nil
	}
	result, err := p.house.Connect(a.ctx, house.ConnectRequest{ZoneIDs: zones, Keep: keep, Unasked: true}) //nolint:contextcheck // a.ctx comes from ctx.
	a.settle(result, s, nil)
	if !errors.Is(err, ErrSuperseded) {
		p.noteDropped(ctx, s, zones)
	}
	return err
}

// rejoinLost brings zones back whose receivers were away for a moment. They are still set to the link, but have
// forgotten the group. mu is held.
func (p *Player) rejoinLost(s *stream, o house.Observation) {
	var back []string
	now := p.now()
	for zone, lost := range s.lost {
		r, err := p.house.Receiver(receiverOf(zone))
		if err != nil || slices.Contains(o.ZoneIDs, zone) || now.Sub(lost.since) > p.pace.grace {
			delete(s.lost, zone)
			continue
		}
		if !r.Online {
			lost.away = true
			s.lost[zone] = lost
			continue
		}
		z, err := p.house.Zone(zone)
		alone := z.Input == yxc.InputServer && p.playsAlone(s, r.ID)
		waits := (z.Input == yxc.InputMCLink || z.Input == yxc.InputServer) && z.StreamID == "" || alone
		if err != nil || !z.Power || !waits {
			delete(s.lost, zone) // Somebody uses it for something else.
			continue
		}
		first := lost.tried.Equal(lost.since)
		if lost.away || alone && first || now.Sub(lost.tried) > 2*p.pace.tick {
			s.lost[zone] = absence{since: lost.since, tried: now}
			back = append(back, zone)
		}
	}
	if len(back) == 0 {
		return
	}
	p.log.Info("zones are back", "zones", back)
	s.busy++
	p.goRun(func(ctx context.Context) {
		if err := p.connectMore(ctx, s, back); err != nil {
			p.log.Info("zones that were away couldn't join again", "zones", back, "error", err)
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		s.busy--
		signal(s.kick)
	})
}

// playsAlone reports whether a receiver that lost its network plays on what it got from the stream before.
func (p *Player) playsAlone(s *stream, receiverID string) bool {
	receiver, err := p.house.Player(receiverID)
	return err == nil && receiverID != s.route.ReceiverID && s.knows(receiver.Last().URL)
}

const (
	// maxParked is how many streams can wait to be resumed, and parkedAge how long.
	maxParked = 8
	parkedAge = 7 * 24 * time.Hour
)

// park ends a stream that gives way, and offers to resume it. why starts with the name of a zone or receiver. mu is
// held.
func (p *Player) park(s *stream, why string) {
	if !p.has(s) {
		return
	}
	now := p.now()
	if why == "" {
		why = p.zoneName(s.route) + " stopped playing"
	}
	s.rest(now, p.speed, model.StatePaused)
	p.log.Info("a stream gives way", "stream", s.id, "reason", why)
	p.house.Own(s.route.ReceiverID, false)
	p.drop(s, errGaveWay)
	if s.item.Kind == "announcement" {
		return // It is of no use later.
	}
	copied := s.copy()
	for zone, at := range s.off { // Whoever turns off several zones does that one after another.
		if now.Sub(at) < p.pace.begin {
			copied.route.ZoneIDs = union(copied.route.ZoneIDs, []string{zone})
		}
	}
	p.offer(copied, why)
}

// offer lets people resume a stream that isn't there anymore. mu is held.
func (p *Player) offer(copied *stream, why string) {
	copied.goal.playing, copied.problem = false, ""
	// Only the last one of the same zones counts.
	p.parked = slices.DeleteFunc(p.parked, func(old *parked) bool {
		same := len(old.route.ZoneIDs) == len(copied.route.ZoneIDs) && len(without(old.route.ZoneIDs, copied.route.ZoneIDs)) == 0
		if same {
			p.forget(old)
		}
		return same
	})
	p.parked = slices.Insert(p.parked, 0, &parked{stream: copied, reason: why, at: p.now()})
	if len(p.parked) > p.room {
		for _, old := range p.parked[p.room:] {
			p.forget(old)
		}
		p.parked = slices.Delete(p.parked, p.room, len(p.parked))
	}
	p.save(copied, true)
}

// forget deletes the saved copy of a parked stream. mu is held.
func (p *Player) forget(old *parked) {
	p.unsaved[old.id] = false
	signal(p.saving)
}

// welcomeBack goes on with a stream that gave way, if its receiver plays its music all the same: after a network
// problem, or because someone pressed play on the remote. mu is held.
func (p *Player) welcomeBack(o house.Observation) {
	if o.Changing || !o.Online || o.Input != yxc.InputServer || o.URL == "" || len(o.ZoneIDs) == 0 || report(o) != model.StatePlaying {
		return
	}
	for _, a := range p.actions {
		if slices.Contains(a.claims, o.ReceiverID) {
			return
		}
	}
	i := slices.IndexFunc(p.parked, func(old *parked) bool {
		return old.route.ReceiverID == o.ReceiverID && o.At.After(old.at) && (old.now.matches(o.URL) || old.next != nil && old.next.matches(o.URL))
	})
	if i < 0 {
		return
	}
	s := p.parked[i].stream
	p.parked = slices.Delete(p.parked, i, i+1)
	p.log.Info("a receiver plays a stream again", "stream", s.id)
	p.takeOver(s, o)
	p.add(s)
}

// takeOver goes on with what a receiver plays already. mu is held.
func (p *Player) takeOver(s *stream, o house.Observation) {
	p.house.Own(o.ReceiverID, true)
	p.setZones(s, o.ZoneIDs)
	s.goal = point{load: s.goal.load + 1, playing: report(o) == model.StatePlaying || report(o) == model.StateLoading}
	s.done = s.goal
	s.began, s.settled, s.seen, s.disturbed = p.now(), time.Time{}, -1, false
	if s.now.Tag != "" { // Otherwise, it was paused before it began.
		s.length = s.now.Length
	}
	s.status, s.posAt = model.StatePaused, p.now()
	if s.goal.playing {
		s.status = model.StateLoading
		if at, ok := s.at(o); ok && s.now.matches(o.URL) {
			s.pos, s.posAt = at, o.At
		}
	}
}

func (p *Player) zoneName(route house.Route) string {
	for _, id := range append([]string{route.LeaderZoneID}, route.ZoneIDs...) {
		if _, err := p.house.Zone(id); err == nil {
			return p.house.ZoneName(id)
		}
	}
	return "a zone"
}
