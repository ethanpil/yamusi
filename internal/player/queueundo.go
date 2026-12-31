package player

import (
	"maps"
	"slices"
	"time"
)

// queueChange is what an action changed in queues.
type queueChange struct {
	queues []oldQueue
	// chosen is that of the Player before the action, and since after it.
	chosen, since map[string]time.Time
}

// oldQueue has the songs of a stream from before a change. from and to are the versions before and after it.
type oldQueue struct {
	streamID string
	entries  []entry
	from, to int64
}

// maxKept is how many entries the undos of queue changes may hold together. The latest undo always stays.
const maxKept = 600_000

// beforeEdit is called before the action notes what people chose. mu is held.
func (p *Player) beforeEdit() *queueChange { return &queueChange{chosen: maps.Clone(p.chosen)} }

// note keeps the songs of a stream right before they change. mu is held.
func (c *queueChange) note(s *stream) {
	c.queues = append(c.queues, oldQueue{streamID: s.id, entries: slices.Clone(s.queue.entries), from: s.queue.version})
}

// changed reports whether the queue that was noted last has other songs now.
func (c *queueChange) changed(s *stream) bool {
	return c.queues[len(c.queues)-1].from != s.queue.version
}

// rememberEdit offers to undo a change of queues, and returns the ID for that, or "" if nothing changed. mu is held.
func (p *Player) rememberEdit(c *queueChange) string {
	for i := range c.queues {
		c.queues[i].to = p.find(c.queues[i].streamID).queue.version
	}
	c.queues = slices.DeleteFunc(c.queues, func(q oldQueue) bool { return q.from == q.to })
	if len(c.queues) == 0 {
		return ""
	}
	c.since = maps.Clone(p.chosen)
	p.forgetUndos()
	id := p.offerUndo(&undo{queues: c})
	kept := 0
	for i := len(p.undos) - 1; i >= 0; i-- {
		size := p.undos[i].queues.size()
		if kept += size; size > 0 && kept > maxKept && p.undos[i].id != id {
			p.undos = slices.Delete(p.undos, i, i+1)
		}
	}
	return id
}

func (c *queueChange) size() int {
	size := 0
	if c != nil {
		for _, q := range c.queues {
			size += len(q.entries)
		}
	}
	return size
}

// undoQueues puts the songs back around the current one, wherever the music is by now. It never interrupts the music. If
// anybody changed the songs since, it does nothing, and the undo stays: it works again once the later change is undone.
// mu is held.
func (p *Player) undoQueues(u *undo) (*Outcome, error) {
	out := &Outcome{}
	for _, old := range u.queues.queues {
		s := p.find(old.streamID)
		if s == nil {
			continue // The music is over, or gave way.
		}
		if s.queue.version != old.to {
			return nil, invalid("the queue has changed since, so this can't be undone")
		}
		out.StreamID = s.id
	}
	if out.StreamID == "" {
		return nil, invalid("it's too late to undo this")
	}
	p.undos = slices.DeleteFunc(p.undos, func(other *undo) bool { return other == u })
	for _, old := range u.queues.queues {
		s := p.find(old.streamID)
		if s == nil {
			continue
		}
		s.queue.putBack(old.entries)
		p.edited(s, true)
		p.allowEarlier(old, s.queue.version)
	}
	// An undo isn't a choice itself. What people chose after the change, such as a pause, stays.
	for id, at := range u.queues.since {
		if before, ok := u.queues.chosen[id]; before.Equal(at) || !p.chosen[id].Equal(at) {
			continue
		} else if ok {
			p.chosen[id] = before
		} else {
			delete(p.chosen, id)
		}
	}
	signal(p.unmeasured)
	return out, nil
}

// allowEarlier lets the change before an undone one be undone, too: the queue is as it left it. mu is held.
func (p *Player) allowEarlier(undone oldQueue, version int64) {
	for _, u := range p.undos {
		if u.queues == nil {
			continue
		}
		for i := range u.queues.queues {
			if q := &u.queues.queues[i]; q.streamID == undone.streamID && q.to == undone.from {
				q.to = version
			}
		}
	}
}
