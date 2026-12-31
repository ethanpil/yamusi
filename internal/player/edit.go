package player

import (
	"context"
	"slices"

	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/store"
)

// Queue returns a part of a stream's queue, in the order in which it plays, and what is around it. Songs that were
// deleted from the library are marked as missing.
func (p *Player) Queue(ctx context.Context, streamID string, r store.Range) (page model.Page[model.QueueItem], info model.QueueInfo, err error) {
	p.mu.Lock()
	s, err := p.withQueue(streamID)
	if err != nil {
		p.mu.Unlock()
		return page, info, err
	}
	info = *s.queue.info(s.from)
	from := min(max(r.Offset, 0), len(s.queue.entries))
	to := len(s.queue.entries)
	if r.Limit > 0 {
		to = min(to, from+r.Limit)
	}
	entries := slices.Clone(s.queue.entries[from:to])
	p.mu.Unlock()

	ids := make([]string, len(entries))
	for i, e := range entries {
		ids[i] = e.Track
	}
	tracks, err := p.tracks(ctx, ids)
	if err != nil {
		return page, info, err
	}
	page = model.Page[model.QueueItem]{Items: make([]model.QueueItem, len(entries)), Total: info.Length}
	for i, e := range entries {
		page.Items[i] = model.QueueItem{ID: e.ID, Track: tracks[e.Track]}
	}
	return page, info, nil
}

// TrackIDs returns the songs of a queue in the order in which they play, such as to save them as a playlist.
func (p *Player) TrackIDs(streamID string) ([]string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	s, err := p.withQueue(streamID)
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(s.queue.entries))
	for i, e := range s.queue.entries {
		ids[i] = e.Track
	}
	return ids, nil
}

// tracks finds songs by ID. Deleted ones are in the result, too, without anything but a title.
func (p *Player) tracks(ctx context.Context, ids []string) (map[string]model.Track, error) {
	found, err := p.store.TracksByID(ctx, union(ids))
	if err != nil {
		return nil, err
	}
	if p.options.LinkTracks != nil {
		p.options.LinkTracks(found)
	}
	tracks := make(map[string]model.Track, len(ids))
	for _, id := range ids {
		tracks[id] = model.Track{ID: id, Title: "Deleted song", Missing: true}
	}
	for _, t := range found {
		tracks[t.ID] = t
	}
	return tracks, nil
}

// withQueue is called with mu held.
func (p *Player) withQueue(streamID string) (*stream, error) {
	s := p.find(streamID)
	if s == nil {
		return nil, gone("find a stream")
	}
	if s.queue == nil {
		return nil, invalid("a station has no queue")
	}
	return s, nil
}

// Edit says which queue to change and for whom. If zones that aren't selected hear the same, the player asks first,
// because they hear the change later.
type Edit struct {
	StreamID string
	// ZoneIDs are the selected zones.
	ZoneIDs []string
	// Resolve is the ID of the chosen option of an earlier *model.Conflict, or house.ResolveAuto. An answer is good for
	// more changes, as long as no other zones hear the queue.
	Resolve string
}

// edit changes a queue. If songs came, went, or moved, the Outcome offers to undo that.
func (p *Player) edit(e Edit, change func(*queue) error) (*Outcome, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	s, err := p.withQueue(e.StreamID)
	if err != nil {
		return nil, err
	}
	before := p.beforeEdit()
	if conflict := p.together(commandEdit, e.ZoneIDs, e.Resolve, s.route.ZoneIDs); conflict != nil {
		return nil, conflict
	}
	before.note(s)
	if err := change(s.queue); err != nil {
		return nil, err
	}
	p.edited(s, before.changed(s))
	return &Outcome{StreamID: s.id, UndoID: p.rememberEdit(before)}, nil
}

// order changes in which order a queue plays. People turn that back by themselves.
func (p *Player) order(e Edit, change func(*queue)) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	s, err := p.withQueue(e.StreamID)
	if err != nil {
		return err
	}
	if conflict := p.together(commandEdit, e.ZoneIDs, e.Resolve, s.route.ZoneIDs); conflict != nil {
		return conflict
	}
	version := s.queue.version
	change(s.queue)
	p.edited(s, s.queue.version != version)
	return nil
}

// edited follows a change of the songs or of what repeats. The receiver may have to get another next song. mu is held.
func (p *Player) edited(s *stream, withSongs bool) {
	s.noNext = ""
	signal(s.kick)
	p.save(s, withSongs)
	p.changed()
}

// Move puts an entry of the queue in front of another, or at the end if before is empty.
func (p *Player) Move(e Edit, entryID, before string) (*Outcome, error) {
	return p.edit(e, func(q *queue) error { return q.move(entryID, before) })
}

// Remove takes entries off the queue. The current song can only be skipped.
func (p *Player) Remove(e Edit, entryIDs []string) (*Outcome, error) {
	return p.edit(e, func(q *queue) error { return q.remove(entryIDs) })
}

// Clear takes everything but the current song off the queue.
func (p *Player) Clear(e Edit) (*Outcome, error) {
	return p.edit(e, func(q *queue) error { q.clear(); return nil })
}

// SetShuffle mixes the songs behind the current one, or goes back to the original order.
func (p *Player) SetShuffle(e Edit, on bool) error {
	return p.order(e, func(q *queue) { q.setShuffle(on) })
}

// SetRepeat takes one of the Repeat modes in model.
func (p *Player) SetRepeat(e Edit, mode string) error {
	if !slices.Contains([]string{model.RepeatOff, model.RepeatAll, model.RepeatOne}, mode) {
		return invalid("choose what to repeat")
	}
	return p.order(e, func(q *queue) { q.repeat = mode })
}
