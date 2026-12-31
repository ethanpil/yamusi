package player

import (
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/ethanpil/yamusi/internal/house"
	"github.com/ethanpil/yamusi/internal/model"
)

// Sleep timers belong to the house. Some wait for the end of a song, and only the player knows when that is. So it gives a
// receiver no next song when zones go off after this one (prepareNext). When the song is over, it tells the house, and the
// next song waits until these zones are off, for the others that hear it (nod).

const (
	// maxPaused is how long a sleep timer waits for a song that was paused. Longer, and the zones would stay on all night.
	maxPaused = 5 * time.Minute
	// maxUnknown is how long it waits for a song whose length nobody knows.
	maxUnknown = 30 * time.Minute
)

// Sleep turns off zones whose sleep timer ended. It returns those that didn't do it. It is for house.Options.OnSleep.
func (p *Player) Sleep(ctx context.Context, zoneIDs []string) (failed []string) {
	defer func() { p.stopNodding(failed) }()
	out, err := p.Stop(ctx, StopRequest{ZoneIDs: zoneIDs, Off: true, Resolve: house.ResolveAuto})
	switch {
	case errors.Is(err, ErrSuperseded):
		return nil // Somebody wants something else there now.
	case err != nil:
		p.log.Warn("the sleep timer couldn't turn off zones", "zones", zoneIDs, "error", err)
		return zoneIDs
	}
	for _, z := range out.Failed {
		failed = append(failed, z.ZoneID)
	}
	return failed
}

// TimersChanged is for house.Options.OnTimers. A receiver may have to forget the next song, or get it after all.
func (p *Player) TimersChanged() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, s := range p.streams {
		signal(s.kick)
	}
}

// SongEnds is for house.Options.SongEnds. The times are guesses, but never depend on when somebody asks about music that
// may be over since a restart.
func (p *Player) SongEnds(zoneIDs []string) map[string]time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	ends := map[string]time.Time{}
	for _, i := range p.interruptions {
		if !i.back && !i.until.IsZero() { // The song goes on after the announcement.
			for _, id := range i.before.zones() {
				ends[id] = i.until
			}
		}
	}
	for _, s := range p.streams {
		end, ok := p.songEnd(s)
		if !ok {
			continue
		}
		for _, id := range without(s.withLost(), s.nodding) {
			if _, interrupted := ends[id]; !interrupted {
				ends[id] = end
			}
		}
	}
	for id := range ends {
		if !slices.Contains(zoneIDs, id) {
			delete(ends, id)
		}
	}
	return ends
}

// songEnd returns when a sleep timer has to stop waiting for the current song, if there is one that ends. mu is held.
func (p *Player) songEnd(s *stream) (time.Time, bool) {
	now := p.now()
	left := func() time.Duration { return p.inTime(s.length - s.position(now, p.speed)) }
	switch {
	case s.queue == nil:
		return time.Time{}, false
	case s.recovering:
		return s.posAt.Add(left()), true // Nothing says yet that it still plays.
	case !s.goal.playing:
		end := s.posAt.Add(maxPaused)
		return end, now.Before(end)
	case s.length == 0 && s.status == model.StatePlaying:
		end := s.began.Add(maxUnknown)
		return end, now.Before(end)
	}
	return now.Add(left()), true
}

// withLost returns the zones that hear the stream, and those that will again when their network is back.
func (s *stream) withLost() []string {
	return union(s.route.ZoneIDs, slices.Collect(maps.Keys(s.lost)))
}

// inTime is how long music takes.
func (p *Player) inTime(music time.Duration) time.Duration {
	return time.Duration(float64(max(0, music)) / p.speed)
}

// endsForSome reports whether zones go off after the current song, so that nothing may follow without a gap. mu is held.
func (p *Player) endsForSome(s *stream) bool {
	end := p.now().Add(p.inTime(s.length - s.position(p.now(), p.speed)))
	return len(p.house.SleepsAfterSong(s.route.ZoneIDs, end)) > 0
}

// songOver turns off the zones whose timers waited for the song that just ended. Until then, the next one doesn't
// start. mu is held.
func (p *Player) songOver(s *stream) {
	if s.queue == nil {
		return // The end of an announcement isn't the end of the song that it interrupted.
	}
	zones := p.house.SleepsAfterSong(s.withLost(), p.now())
	if len(zones) == 0 {
		return
	}
	s.nodding, s.nodUntil = zones, p.now().Add(p.pace.wake)
	p.house.SongOver(zones)
}

// nod returns how long the stream has to wait before it looks again whether zones that hear it went off, and 0 if it can go
// on. If nobody else hears it, and they don't go off, there must be silence. mu is held.
func (p *Player) nod(s *stream) time.Duration {
	if len(s.nodding) == 0 {
		return 0
	}
	// A timer can have been ended or changed at the last moment.
	s.nodding = p.house.Sleepy(slices.DeleteFunc(s.nodding, func(id string) bool { return !slices.Contains(s.route.ZoneIDs, id) }))
	if len(s.nodding) > 0 && p.now().Before(s.nodUntil) {
		return p.pace.loading
	}
	if len(s.nodding) > 0 && len(without(s.route.ZoneIDs, s.nodding)) == 0 {
		s.goal.playing = false
		s.rest(p.now(), p.speed, model.StatePaused)
		p.save(s, false)
		p.changed()
	}
	s.nodding = nil
	return 0
}

// stopNodding lets music go on for the others if zones didn't go off.
func (p *Player) stopNodding(failed []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, s := range p.streams {
		if overlap(s.nodding, failed) {
			s.nodUntil = time.Time{}
		}
		signal(s.kick)
	}
}
