package player

import (
	"context"
	"errors"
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

// comeback is what zones heard from other receivers through links before a receiver test, but not yamusi's music. It is
// tried again until it works, or until people chose something else.
type comeback struct {
	house.Saved
	// since is how the zones were when they could change again. It is nil during a test.
	since *house.Saved
	keep  func(house.Saved) error
}

// Hold is for the start of the program, before Run. Requests get house.ErrTesting until Continue, except Suspend. links is
// what keep of Suspend got last, or nil.
func (p *Player) Hold(links *house.Saved, keep func(house.Saved) error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.suspended, p.holds = true, true
	if links != nil {
		p.returning = &comeback{Saved: *links, keep: keep}
	}
}

// Suspend stops yamusi's music and offers all queues for resuming. Until Continue, nothing starts anymore, and requests get
// house.ErrTesting. A patient call waits for what goes on after a restart, instead of refusing. keep must store which links
// come back. It is called before they end, and without zones when nothing has to come back anymore.
func (p *Player) Suspend(ctx context.Context, patient bool, keep func(house.Saved) error) error {
	if err := p.quiet(ctx, patient); err != nil {
		return err
	}
	if err := p.silence(ctx, keep); err != nil {
		p.Continue()
		return err
	}
	return nil
}

// quiet lets nothing new begin.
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
	return nil
}

// silence waits for the actions that have begun, and then ends all streams and links.
func (p *Player) silence(ctx context.Context, keep func(house.Saved) error) error {
	limited, cancel := context.WithTimeout(ctx, suspendWait)
	defer cancel()
	p.mu.Lock()
	for len(p.actions) > 0 {
		if p.waitTurn(limited) != nil {
			p.mu.Unlock()
			if ctx.Err() != nil {
				return context.Cause(ctx)
			}
			return invalid("zones are still changing. Try again in a minute")
		}
	}
	var zones []string
	for _, s := range p.streams {
		zones = union(zones, s.route.ZoneIDs)
	}
	p.mu.Unlock()
	linked := without(p.house.LinkedZones(), zones)
	a, err := p.begin(ctx, union(zones, linked), claim{polite: true, test: true})
	if err != nil {
		return err
	}
	defer a.end()
	if err := p.noteLinks(linked, keep); err != nil {
		return err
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
	return ctx.Err()
}

// noteLinks notes what comes back after a test: what the linked zones hear now, and what isn't back yet from an earlier test,
// unless people chose something else since.
func (p *Player) noteLinks(linked []string, keep func(house.Saved) error) error {
	p.keeping.Lock()
	defer p.keeping.Unlock()
	next := &comeback{Saved: p.house.Save(linked), keep: keep}
	p.mu.Lock()
	before := p.returning
	if before != nil {
		rest := before.Saved
		rest.Zones = slices.DeleteFunc(slices.Clone(rest.Zones), func(z house.SavedZone) bool {
			return before.since != nil && !p.unchanged(z.ID, before.since)
		})
		next.Grow(rest)
	}
	p.mu.Unlock()
	if before == nil && len(next.Zones) == 0 {
		return nil
	}
	if err := next.save(); err != nil {
		return err
	}
	if len(next.Zones) == 0 {
		next = nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.returning = next
	return nil
}

// forgetLinks is called when links are back, or shouldn't come back anymore.
func (p *Player) forgetLinks(c *comeback) {
	p.keeping.Lock()
	defer p.keeping.Unlock()
	if !p.stillReturns(c) {
		return
	}
	p.mu.Lock()
	p.returning = nil
	p.mu.Unlock()
	if err := (&comeback{keep: c.keep}).save(); err != nil {
		p.log.Warn("couldn't forget the links from before a receiver test", "error", err)
	}
}

func (c *comeback) save() error {
	if c.keep == nil {
		return nil
	}
	return c.keep(c.Saved)
}

func (p *Player) stillReturns(c *comeback) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.returning == c
}

// Continue ends Suspend and Hold. In the background, zones hear other receivers through links again, unless somebody changed
// them.
func (p *Player) Continue() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.suspended, p.holds = false, false
	c := p.returning
	if c == nil {
		return
	}
	if c.since == nil {
		c.since = new(p.house.Save((&Moment{saved: c.Saved}).zones()))
	}
	p.goRun(func(ctx context.Context) { p.linkAgain(ctx, c) })
}

// linkAgain leaves the links to the next Continue if another test begins, and to the next start if the program ends.
func (p *Player) linkAgain(ctx context.Context, c *comeback) {
	m := &Moment{saved: c.Saved}
	a, err := p.begin(ctx, m.zones(), claim{polite: true})
	var out *Outcome
	if err == nil {
		defer a.end() // After forgetLinks, so that a new test comes after it.
		if !p.stillReturns(c) {
			return
		}
		p.house.LookAgain(a.ctx, m.zones()) //nolint:contextcheck // a.ctx comes from ctx.
		out, err = p.restoreIn(a, m, c.since, "")
	}
	if ctx.Err() != nil || errors.Is(err, house.ErrTesting) {
		return
	}
	p.forgetLinks(c)
	if errors.Is(err, ErrSuperseded) {
		return // People chose something else.
	}
	away := func(z house.SavedZone) bool { // The house doesn't count that as a failure.
		r, err := p.house.Receiver(z.ReceiverID)
		return err != nil || !r.Online
	}
	if err != nil || len(out.Failed) > 0 || slices.ContainsFunc(c.Zones, away) {
		p.log.Warn("couldn't link zones again after a receiver test", "zones", m.zones(), "error", err)
		p.Notify(LevelWarning, "Couldn't link "+p.house.ZoneName(m.zones()[0])+" again after the receiver test.")
	}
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
