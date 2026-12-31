package player

import (
	"context"
	"slices"
)

// LibraryChanged tells that songs may have another length, or that they came or went.
func (p *Player) LibraryChanged() { signal(p.unmeasured) }

// measure keeps the lengths of the songs in all queues right until the player ends. That happens in the background, because
// a queue can have the whole library. Everything that brings songs into a queue must signal unmeasured: also an old copy,
// because the library can have changed since.
func (p *Player) measure() {
	for {
		select {
		case <-p.base.Done():
			return
		case <-p.unmeasured:
		}
		if err := p.measureQueues(p.base); err != nil && p.base.Err() == nil {
			p.log.Warn("couldn't work out how long the queues are", "error", err)
			signal(p.unmeasured)
			if sleep(p.base, p.pace.retry) != nil {
				return
			}
		}
	}
}

func (p *Player) measureQueues(ctx context.Context) error {
	var ids []string
	p.mu.Lock()
	for _, s := range p.streams {
		if s.queue == nil {
			continue
		}
		ids = slices.Grow(ids, len(s.queue.entries))
		for _, e := range s.queue.entries {
			ids = append(ids, e.Track)
		}
	}
	p.mu.Unlock()
	if len(ids) == 0 {
		return nil
	}
	lengths, err := p.lengths(ctx, ids)
	if err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, s := range p.streams {
		if s.queue != nil && s.queue.learn(lengths) {
			p.changed()
		}
	}
	return nil
}

// lengths finds out how many seconds songs take. It is 0 for those that don't play.
func (p *Player) lengths(ctx context.Context, trackIDs []string) (map[string]float64, error) {
	lengths, err := p.store.TrackLengths(ctx, trackIDs)
	if err != nil {
		return nil, err
	}
	for _, id := range trackIDs {
		if _, ok := lengths[id]; !ok {
			lengths[id] = 0
		}
	}
	return lengths, nil
}
