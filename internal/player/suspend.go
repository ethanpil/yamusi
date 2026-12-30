package player

import (
	"context"
	"slices"
	"time"

	"github.com/ethanpil/yamusi/internal/house"
	"github.com/ethanpil/yamusi/internal/model"
)

const (
	// suspendWait is how long Suspend waits for what has begun. After a restart, that can take longer.
	suspendWait, suspendPatience = 30 * time.Second, time.Minute
	stoppedByTest                = "A receiver test stopped this"
)

// Suspended is what comes back after a receiver test by itself. It can be kept as JSON.
type Suspended struct {
	// Linked are zones that heard another receiver through a link, but not yamusi's music.
	Linked house.Saved
	// Done is called when Continue has brought them back, or couldn't. It isn't called if the program ends before.
	Done func() `json:"-"`
}

// Hold is for the start of the program, before Run. Requests get house.ErrTesting until Suspend and Continue, or only Continue.
func (p *Player) Hold() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.suspended, p.holds = true, true
}

// Suspend stops yamusi's music and offers all queues for resuming. Until Continue, nothing starts anymore, and requests get
// house.ErrTesting. A patient call waits for what goes on after a restart, instead of refusing. If something has to come back,
// keep gets it before anything stops, and can set its Done.
func (p *Player) Suspend(ctx context.Context, patient bool, keep func(*Suspended) error) (*Suspended, error) {
	if err := p.quiet(ctx, patient); err != nil {
		return nil, err
	}
	out, err := p.silence(ctx, keep)
	if err != nil {
		p.Continue(out)
		return nil, err
	}
	return out, nil
}

// quiet lets nothing new begin, and waits for the actions that have begun.
func (p *Player) quiet(ctx context.Context, patient bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	patience, stop := context.WithTimeout(ctx, suspendPatience)
	defer stop()
	for {
		if p.suspended && !p.holds {
			return house.ErrTesting
		}
		talks := slices.ContainsFunc(p.interruptions, func(i *interruption) bool { return !i.back })
		recovers := slices.ContainsFunc(p.streams, func(s *stream) bool { return s.recovering })
		if !talks && !recovers {
			break
		}
		switch {
		case patient && p.waitTurn(patience) == nil:
		case ctx.Err() != nil:
			return context.Cause(ctx)
		case talks:
			return invalid("an announcement is playing. Try again when it ends")
		default:
			return invalid("yamusi is still starting. Try again in a minute")
		}
	}
	p.suspended, p.holds = true, false
	p.turned() // Actions that wait for their turn give up now.
	limited, cancel := context.WithTimeout(ctx, suspendWait)
	defer cancel()
	for len(p.actions) > 0 {
		if p.waitTurn(limited) != nil {
			p.suspended = false
			if ctx.Err() != nil {
				return context.Cause(ctx)
			}
			return invalid("zones are still changing. Try again in a minute")
		}
	}
	return nil
}

// silence ends all streams and links. With an error, it can also return what has to come back.
func (p *Player) silence(ctx context.Context, keep func(*Suspended) error) (*Suspended, error) {
	p.mu.Lock()
	var zones []string
	for _, s := range p.streams {
		zones = union(zones, s.route.ZoneIDs)
	}
	p.mu.Unlock()
	linked := without(p.house.LinkedZones(), zones)
	out := &Suspended{Linked: p.house.Save(linked)}
	p.mu.Lock()
	if before := p.returning; before != nil { // The last test ended only a moment ago.
		for _, z := range before.Linked.Zones {
			if !slices.Contains(union(zones, linked), z.ID) {
				out.Linked.Zones = append(out.Linked.Zones, z)
			}
		}
		out.Linked.Tuners = append(out.Linked.Tuners, before.Linked.Tuners...)
	}
	p.mu.Unlock()
	a, err := p.begin(ctx, union(zones, linked), claim{polite: true, test: true})
	if err != nil {
		return nil, err
	}
	defer a.end()
	if keep != nil && len(out.Linked.Zones) > 0 {
		if err := keep(out); err != nil {
			return nil, err
		}
	}
	p.mu.Lock()
	for _, s := range a.held { // Before the receivers stop, or it isn't known how far they got.
		s.rest(p.now(), p.speed, model.StatePaused)
	}
	p.mu.Unlock()
	if len(a.zones) > 0 {
		_, err := p.house.Release(a.ctx, house.ReleaseRequest{ZoneIDs: a.zones, Resolve: house.ResolveAuto}) //nolint:contextcheck // a.ctx comes from ctx.
		if err != nil {
			p.log.Info("the music didn't stop before a receiver test", "error", err) // The test does that, too.
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.room = max(maxParked, len(p.streams))
	for _, s := range slices.Clone(p.streams) {
		p.park(s, stoppedByTest)
	}
	p.room = maxParked
	p.undos = nil // What they go back to is gone.
	return out, ctx.Err()
}

// Continue ends Suspend and Hold. In the background, zones hear other receivers through links again, unless somebody changed
// them.
func (p *Player) Continue(was *Suspended) {
	p.resumeActions()
	if was == nil || len(was.Linked.Zones) == 0 {
		return
	}
	m := &Moment{saved: was.Linked}
	since := p.house.Save(m.zones())
	p.mu.Lock()
	p.returning = was
	p.mu.Unlock()
	p.goRun(func(ctx context.Context) {
		a, err := p.begin(ctx, m.zones(), claim{polite: true})
		if err != nil {
			return
		}
		defer a.end()
		p.house.LookAgain(a.ctx, m.zones()) //nolint:contextcheck // a.ctx comes from ctx.
		out, err := p.restoreIn(a, m, &since, "")
		if ctx.Err() != nil {
			return
		}
		p.mu.Lock()
		p.returning = nil
		p.mu.Unlock()
		if was.Done != nil {
			was.Done() // Before the action ends, so that a new test comes after it.
		}
		if err != nil || len(out.Failed) > 0 {
			p.log.Warn("couldn't link zones again after a receiver test", "zones", m.zones(), "error", err)
			p.Notify(LevelWarning, "Couldn't link "+p.house.ZoneName(m.zones()[0])+" again after the receiver test.")
		}
	})
}

func (p *Player) resumeActions() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.suspended, p.holds = false, false
}

// available returns house.ErrTesting during a receiver test.
func (p *Player) available() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.suspended {
		return house.ErrTesting
	}
	return nil
}
