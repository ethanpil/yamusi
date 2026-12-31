package player

import (
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/ethanpil/yamusi/internal/house"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

// Moment is what zones played at one time, with the queues and positions. Restore brings it back.
type Moment struct {
	saved house.Saved
	// streams are copies of what played on the receivers of the zones.
	streams []*stream
	// after are the zones that each stream had after the action, by its ID. It is only for Undo.
	after map[string][]string
	// levels are the volumes that the action changed. Restore doesn't use them.
	levels *levels
	// chosen is that of the Player before the action.
	chosen map[string]time.Time
}

// undo is a moment to go back to for a short time.
type undo struct {
	Moment
	id string
	at time.Time
	// since is what the action made of the zones. A zone that is different by now belongs to someone else.
	since house.Saved
	// resumed can be resumed again when the action is undone.
	resumed *parked
	// queues is set if the action only changed queues. Then the rest is empty.
	queues *queueChange
}

// moment copies all streams, because an action can also change those that nobody expects: the answer to a question adds
// zones, and music of others moves away. The zones follow from its result.
func (a *action) moment(zones []string) *Moment {
	p := a.p
	p.mu.Lock()
	defer p.mu.Unlock()
	m := p.moment(p.streams, zones)
	m.chosen = maps.Clone(p.chosen)
	return m
}

func (p *Player) moment(streams []*stream, zones []string) *Moment {
	m := &Moment{saved: p.house.Save(zones)}
	for _, s := range streams {
		if s.item.Kind == "announcement" {
			continue // Nobody wants to hear it again.
		}
		now, c := p.now(), s.copy()
		c.pos, c.heard, c.posAt = s.position(now, p.speed), s.heard+s.passed(now, p.speed), now
		m.streams = append(m.streams, c)
	}
	return m
}

// remember offers to undo an action, and returns the ID for that.
func (p *Player) remember(m *Moment, result *house.Result) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.rememberLocked(m, result)
}

const maxUndos = 20

func (p *Player) rememberLocked(m *Moment, result *house.Result) string {
	if len(result.Before.Zones) > 0 {
		m.saved = result.Before
	}
	if len(m.saved.Zones) == 0 && m.levels == nil {
		return ""
	}
	p.forgetUndos()
	m.after = map[string][]string{}
	for _, s := range p.streams {
		m.after[s.id] = slices.Clone(s.route.ZoneIDs)
	}
	return p.offerUndo(&undo{Moment: *m, since: p.house.Save(m.zones())})
}

// offerUndo is called with mu held.
func (p *Player) offerUndo(u *undo) string {
	u.id, u.at = newID(), p.now()
	p.undos = append(p.undos, u)
	if len(p.undos) > maxUndos {
		p.undos = slices.Delete(p.undos, 0, 1)
	}
	return u.id
}

// forgetUndos drops what is too old, because queues can be long. mu is held.
func (p *Player) forgetUndos() {
	p.undos = slices.DeleteFunc(p.undos, func(u *undo) bool { return p.now().Sub(u.at) > p.pace.undo })
}

func (m *Moment) zones() []string {
	ids := make([]string, len(m.saved.Zones))
	for i, z := range m.saved.Zones {
		ids[i] = z.ID
	}
	return ids
}

// Undo puts the zones of an action back: power, inputs, links, the tuner, queue, position, and the volumes that it set. Zones that someone changed since
// then stay as they are. An action that only changed queues is another matter: see undoQueues.
func (p *Player) Undo(ctx context.Context, id string) (*Outcome, error) {
	if err := p.available(); err != nil {
		return nil, err
	}
	p.mu.Lock()
	p.forgetUndos()
	i := slices.IndexFunc(p.undos, func(u *undo) bool { return u.id == id })
	if i < 0 {
		p.mu.Unlock()
		return nil, invalid("it's too late to undo this")
	}
	u := p.undos[i]
	if u.queues != nil {
		defer p.mu.Unlock()
		return p.undoQueues(u)
	}
	p.undos = slices.Delete(p.undos, i, i+1)
	p.mu.Unlock()
	if u.levels != nil {
		var zones []string
		for _, z := range u.levels.before.Zones {
			zones = append(zones, z.ID)
		}
		p.house.LookAgain(ctx, zones)
	}
	back := p.oldLevels(&u.Moment)
	p.house.RestoreVolumes(ctx, back.woken)
	if len(u.saved.Zones) == 0 {
		p.house.RestoreVolumes(ctx, back.others)
		return &Outcome{}, nil
	}
	out, err := p.restore(ctx, &u.Moment, &u.since)
	// After the music, so that it doesn't get louder for a moment.
	p.house.RestoreVolumes(ctx, back.others)
	if err == nil && u.resumed != nil {
		p.mu.Lock()
		defer p.mu.Unlock()
		// It can have given way again meanwhile. Then that one knows better how far it got.
		again := slices.ContainsFunc(p.parked, func(old *parked) bool { return old.id == u.resumed.id })
		if p.find(u.resumed.id) == nil && !again {
			p.parked = slices.Insert(p.parked, 0, u.resumed)
			p.save(u.resumed.stream, true)
			p.changed()
		}
	}
	return out, err
}

// restore brings a moment back, except where zones changed since then. It never changes other zones. What people chose is as
// before, too, in the zones that go back: an undo isn't a choice itself.
func (p *Player) restore(ctx context.Context, m *Moment, since *house.Saved) (*Outcome, error) {
	a, err := p.begin(ctx, m.zones(), claim{})
	if err != nil {
		return nil, err
	}
	defer a.end()
	a.asked.zones = nil
	p.house.LookAgain(a.ctx, m.zones()) //nolint:contextcheck // a.ctx comes from ctx.
	back := slices.DeleteFunc(m.zones(), func(id string) bool { return p.house.Changed(id, since) != house.Unchanged })
	out, err := p.restoreIn(a, m, since, "")
	if err == nil {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.unchoose(m, back, a.asked.wanted)
	}
	return out, err
}

// restoreIn is restore within an action for the zones. over is that of house.RestoreRequest.
func (p *Player) restoreIn(a *action, m *Moment, since *house.Saved, over string) (*Outcome, error) {
	req := house.RestoreRequest{To: house.Saved{At: m.saved.At, Tuners: m.saved.Tuners, Parties: m.saved.Parties}, Since: since, Over: over}
	req.Return = p.house.NewReturn(m.zones())
	// Zones go back to streams that still play elsewhere. The others begin again.
	var rejoins []rejoin
	p.mu.Lock()
	for _, z := range m.saved.Zones {
		var s *stream
		if z.On && z.Source == yxc.InputServer {
			if past := m.at(z.ReceiverID); past != nil {
				s = p.find(past.id)
				req.Music = union(req.Music, []string{z.ReceiverID})
			}
		}
		if s == nil {
			req.To.Zones = append(req.To.Zones, z)
			continue
		}
		if p.house.Changed(z.ID, since) != house.Unchanged {
			continue
		}
		i := slices.IndexFunc(rejoins, func(r rejoin) bool { return r.stream == s })
		if i < 0 {
			i, rejoins = len(rejoins), append(rejoins, rejoin{stream: s})
		}
		rejoins[i].zones = append(rejoins[i].zones, z.ID)
	}
	p.mu.Unlock()

	out := &Outcome{}
	since, again, err := p.goHome(a, m, rejoins, req, out)
	if err != nil {
		return nil, err
	}
	req.Since = since
	for _, z := range m.saved.Zones {
		if slices.Contains(again, z.ID) {
			req.To.Zones = append(req.To.Zones, z)
		}
	}
	rejoins = slices.DeleteFunc(rejoins, func(r rejoin) bool { return overlap(r.zones, again) })

	// The zones can be in each other's way, so what doesn't work yet comes again after the rest.
	joined := map[string]bool{}
	for _, r := range rejoins {
		for _, id := range r.zones {
			joined[id] = true
		}
	}
	for {
		restored, err := p.house.Restore(a.ctx, req)
		if restored != nil {
			out.Failed = append(out.Failed, restored.Failed...)
			p.settleRestored(a, m, restored, out)
		}
		if err != nil {
			return nil, err
		}
		waiting := len(rejoins)
		if rejoins, err = p.rejoin(a, rejoins, req, out); err != nil {
			return nil, err
		}
		if len(rejoins) == waiting || len(restored.Skipped)+len(rejoins) == 0 {
			if len(joined) == 0 {
				return out, nil
			}
			req.To.Zones = slices.DeleteFunc(slices.Clone(m.saved.Zones), func(z house.SavedZone) bool { return !joined[z.ID] })
			return out, p.house.RestoreParties(a.ctx, req)
		}
		req.To.Zones = slices.DeleteFunc(req.To.Zones, func(z house.SavedZone) bool { return !slices.Contains(restored.Skipped, z.ID) })
	}
}

// rejoin says which zones go back to a stream that still plays.
type rejoin struct {
	stream *stream
	zones  []string
}

// rejoin connects zones with their streams again. It returns those for which that would change others now.
func (p *Player) rejoin(a *action, list []rejoin, req house.RestoreRequest, out *Outcome) (blocked []rejoin, err error) {
	for _, r := range list {
		p.mu.Lock()
		keep, alive := r.stream.route.ReceiverID, p.has(r.stream)
		p.mu.Unlock()
		if !alive {
			continue
		}
		result, err := p.house.Connect(a.ctx, house.ConnectRequest{ZoneIDs: r.zones, Keep: keep, Over: req.Over, Return: req.Return})
		if result != nil {
			a.settle(result, r.stream, nil)
			out.Failed = append(out.Failed, result.Failed...)
		}
		if _, isQuestion := errors.AsType[*model.Conflict](err); isQuestion {
			blocked = append(blocked, r)
			continue
		}
		if err != nil {
			return nil, err
		}
		out.StreamID = r.stream.id
	}
	return blocked, nil
}

// settleRestored applies what the house did step by step, and starts the old streams again.
func (p *Player) settleRestored(a *action, m *Moment, restored *house.Restored, out *Outcome) {
	music := restored.Music
	for _, result := range restored.Results {
		a.settle(result, nil, nil)
		if result.Route == nil || result.Route.Input != yxc.InputServer || len(music) == 0 {
			continue
		}
		from := music[0].From
		music = music[1:]
		past := m.at(from)
		if past == nil {
			continue
		}
		s := past.copy()
		s.begin(*result.Route, past.goal.playing, p.now())
		p.mu.Lock()
		p.parked = slices.DeleteFunc(p.parked, func(old *parked) bool { return old.id == s.id })
		if old := p.find(s.id); old != nil { // It moved, and couldn't come back itself.
			p.drop(old, errStopped)
		}
		p.mu.Unlock()
		p.replace(s)
		out.StreamID = s.id
	}
}

func (m *Moment) at(receiverID string) *stream {
	for _, s := range m.streams {
		if s.route.ReceiverID == receiverID {
			return s
		}
	}
	return nil
}
