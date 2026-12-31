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

const (
	// suspendWait is how long Suspend waits for what has begun. After a restart, that can take longer.
	suspendWait, suspendPatience = 30 * time.Second, time.Minute
	stoppedByTest                = "A receiver test stopped this"
)

// comeback is what zones heard from other receivers through links before a receiver test, but not yamusi's music. It
// has only links that people may still want, and its Zones change only with keeping and mu held.
type comeback struct {
	house.Saved
	// since is how yamusi left the zones. Those that it doesn't know for sure are missing: whatever yamusi changes is
	// taken out before, and comes back only if that worked. During a test, it has only zones that were offline.
	since house.Saved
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
// come back. It is called before they end, and without zones when nothing has to come back anymore. A Suspend that fails
// changes nothing, so after Hold, the music still waits for Continue.
func (p *Player) Suspend(ctx context.Context, patient bool, keep func(house.Saved) error) error {
	held, err := p.quiet(ctx, patient)
	if err != nil {
		return err
	}
	err = p.silence(ctx, held, keep)
	switch {
	case err == nil:
	case held:
		p.mu.Lock()
		defer p.mu.Unlock()
		p.holds = true
	default:
		p.Continue()
	}
	return err
}

// quiet lets nothing new begin. held says that Hold did that already.
func (p *Player) quiet(ctx context.Context, patient bool) (held bool, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	patience, stop := context.WithTimeout(ctx, suspendPatience)
	defer stop()
	for {
		if p.suspended && !p.holds {
			return false, house.ErrTesting
		}
		talks := slices.ContainsFunc(p.interruptions, func(i *interruption) bool { return !i.back })
		recovers := slices.ContainsFunc(p.streams, func(s *stream) bool { return s.recovering })
		if !talks && !recovers {
			break
		}
		switch {
		case patient && p.waitTurn(patience) == nil:
		case ctx.Err() != nil:
			return false, context.Cause(ctx)
		case talks:
			return false, invalid("an announcement is playing. Try again when it ends")
		default:
			return false, invalid("yamusi is still starting. Try again in a minute")
		}
	}
	held = p.holds
	p.suspended, p.holds = true, false
	p.turned() // Actions that wait for their turn give up now.
	return held, nil
}

// silence waits for the actions that have begun, and then ends all streams and links. held is that of quiet.
func (p *Player) silence(ctx context.Context, held bool, keep func(house.Saved) error) error {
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
	if err := p.noteLinks(linked, held, keep); err != nil {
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
	return nil    // Even if ctx is over: the zones have changed, so Returned must come before Continue.
}

// noteLinks notes what comes back after a test: what the linked zones hear now, and what isn't back yet from an earlier test,
// unless people chose something else since. After Hold, the zones still do what that test left, so nothing is unclear.
func (p *Player) noteLinks(linked []string, held bool, keep func(house.Saved) error) error {
	p.keeping.Lock()
	defer p.keeping.Unlock()
	next := &comeback{Saved: p.house.Save(linked), keep: keep}
	next.Zones = slices.DeleteFunc(next.Zones, isOurs)
	var unclear []string
	p.mu.Lock()
	before := p.returning
	if before != nil {
		var declined []string
		if declined, unclear = p.judge(before); held {
			unclear = nil
		}
		next.Grow(before.except(append(declined, unclear...)))
		next.since.Zones = slices.DeleteFunc(slices.Clone(before.since.Zones), func(z house.SavedZone) bool {
			return p.house.Changed(z.ID, &before.since) != house.Unknown
		})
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
	p.returning = next
	p.mu.Unlock()
	p.tellLost(unclear, nil)
	return nil
}

// judge finds the links that shouldn't come back. Those that are declined belong to zones for which people chose something
// else. Unclear ones play something, but nobody knows whether people chose it. So it stays, and people must hear of it.
// Zones that are offline are in neither list, unless yamusi's music has begun there since. mu is held.
func (p *Player) judge(c *comeback) (declined, unclear []string) {
	now := p.house.Save(c.zones())
	for _, z := range c.Zones {
		is, online := zoneIn(now, z.ID)
		was, known := zoneIn(c.since, z.ID)
		// A zone that is on a link before and after can change without anybody touching it, because of the other receiver.
		linked := was.On && is.On && was.ReceiverID != receiverOf(z.ID) && is.ReceiverID != receiverOf(z.ID)
		switch {
		case p.hasMusic(z.ID, is):
			declined = append(declined, z.ID)
		case !online, known && p.house.Changed(z.ID, &c.since) != house.ByPeople:
		case known && !linked:
			declined = append(declined, z.ID)
		case !isSilent(is) && !hears(is, z):
			unclear = append(unclear, z.ID)
		}
	}
	return declined, unclear
}

// hasMusic says that a zone belongs to music of yamusi that isn't over, also if it is paused. In what the house saves, music
// that is over looks the same. mu is held.
func (p *Player) hasMusic(id string, is house.SavedZone) bool {
	return slices.ContainsFunc(p.streams, func(s *stream) bool {
		_, lost := s.lost[id]
		return lost || slices.Contains(s.route.ZoneIDs, id) || is.On && is.Source == yxc.InputServer && is.ReceiverID == s.route.ReceiverID
	})
}

func zoneIn(s house.Saved, id string) (house.SavedZone, bool) {
	i := slices.IndexFunc(s.Zones, func(z house.SavedZone) bool { return z.ID == id })
	if i < 0 {
		return house.SavedZone{}, false
	}
	return s.Zones[i], true
}

func isSilent(z house.SavedZone) bool { return !z.On || z.ReceiverID == "" || z.Quiet || isOurs(z) }

// isOurs says that a zone is on the server input, and no other app plays there. Without a stream, yamusi's music there is over.
// Such a link can't come back.
func isOurs(z house.SavedZone) bool { return z.Source == yxc.InputServer && !z.Theirs }

func hears(is, wanted house.SavedZone) bool {
	return is.On && is.ReceiverID == wanted.ReceiverID && is.Source == wanted.Source
}

func (c *comeback) zones() []string { return (&Moment{saved: c.Saved}).zones() }

func (c *comeback) except(zones []string) house.Saved {
	rest := c.Saved
	rest.Zones = slices.DeleteFunc(slices.Clone(c.Zones), func(z house.SavedZone) bool { return slices.Contains(zones, z.ID) })
	return rest
}

// dropLinks forgets the links of some zones for good.
func (p *Player) dropLinks(c *comeback, zones []string) {
	p.keeping.Lock()
	defer p.keeping.Unlock()
	if len(zones) == 0 || !p.stillReturns(c) {
		return
	}
	p.mu.Lock()
	c.Saved = c.except(zones)
	p.mu.Unlock()
	if err := c.save(); err != nil {
		p.log.Warn("couldn't forget links from before a receiver test", "error", err)
	}
}

func (p *Player) tellLost(zones []string, err error) {
	if len(zones) > 0 {
		p.log.Warn("couldn't link zones again after a receiver test", "zones", zones, "error", err)
		p.Notify(LevelWarning, "Couldn't link "+p.house.ZoneName(zones[0])+" again after the receiver test.")
	}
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

// Returned is called when people can use the receivers again, although the player still waits for Continue. It notes what the
// zones do, because links don't come back to those that people change from now on.
func (p *Player) Returned() {
	p.mu.Lock()
	c := p.returning
	if c == nil {
		p.mu.Unlock()
		return
	}
	// These were offline before the test. By now, the test can have changed them, or people.
	changed, _ := p.judge(c)
	c.since.Grow(p.house.Save(c.zones()))
	p.mu.Unlock()
	p.dropLinks(c, changed)
	p.tellLost(changed, nil)
}

// Restoring is called before a late receiver is restored, begin right before the first change, and done after that. So the
// player doesn't think that people did it. Without begin, nothing changes. After it, nobody knows what the zones do until done
// says that the receiver was restored. used says that people have used it, so it stays as it is, without its links.
func (p *Player) Restoring(ctx context.Context, receiverID string) (begin func() (done func(restored, used bool))) {
	p.mu.Lock()
	c := p.returning
	var zones []string
	if c != nil {
		zones = slices.DeleteFunc(c.zones(), func(id string) bool { return receiverOf(id) != receiverID })
	}
	p.mu.Unlock()
	if len(zones) == 0 {
		return func() func(bool, bool) { return func(bool, bool) {} }
	}
	p.house.LookAgain(ctx, zones)
	p.mu.Lock()
	declined, _ := p.judge(c)
	p.mu.Unlock()
	p.dropLinks(c, declined)
	return func() func(bool, bool) {
		p.mu.Lock()
		defer p.mu.Unlock()
		c.since.Zones = slices.DeleteFunc(slices.Clone(c.since.Zones), func(z house.SavedZone) bool { return receiverOf(z.ID) == receiverID })
		c.since.Parties = slices.DeleteFunc(slices.Clone(c.since.Parties), func(s house.SavedParty) bool { return s.ReceiverID == receiverID })
		return func(restored, used bool) {
			switch {
			case used:
				p.dropLinks(c, zones)
			case restored:
				p.mu.Lock()
				defer p.mu.Unlock()
				c.since.Grow(p.house.Save(zones))
			}
		}
	}
}

// Continue ends Suspend and Hold. In the background, zones hear other receivers through links again, unless somebody changed
// them since Returned. New announcements wait for that, or they would count as somebody's choice, and the links be lost.
func (p *Player) Continue() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.suspended, p.holds = false, false
	if c := p.returning; c != nil {
		zones := c.zones()
		for _, z := range c.Zones {
			zones = union(zones, []string{z.ReceiverID + ".main"}) // It sends the sound.
		}
		free := p.reserve(zones)
		p.goRun(func(ctx context.Context) {
			defer free()
			p.linkAgain(ctx, c)
		})
	}
}

// linkAgain leaves the links to the next Continue if another test begins, and to the next start if the program ends.
func (p *Player) linkAgain(ctx context.Context, c *comeback) {
	p.mu.Lock()
	back := c.Saved
	p.mu.Unlock()
	a, err := p.begin(ctx, (&Moment{saved: back}).zones(), claim{polite: true})
	if err == nil {
		defer a.end() // After forgetLinks, so that a new test comes after it.
		if !p.stillReturns(c) {
			return
		}
		p.house.LookAgain(a.ctx, (&Moment{saved: back}).zones()) //nolint:contextcheck // a.ctx comes from ctx.
		p.mu.Lock()
		since := c.since
		since.Zones = p.house.Save(c.zones()).Zones // Or the house skips zones that judge allows. What people do from now on counts.
		declined, unclear := p.judge(c)
		back = c.except(append(declined, unclear...))
		m := &Moment{saved: back}
		// Those that are offline now stay as they are, also if they come back in the middle.
		since.Grow(house.Saved{Zones: slices.Concat(c.since.Zones, back.Zones)})
		p.mu.Unlock()
		p.dropLinks(c, append(declined, unclear...))
		p.tellLost(unclear, nil)
		_, err = p.restoreIn(a, m, &since, "")
	}
	if ctx.Err() != nil || errors.Is(err, house.ErrTesting) {
		return
	}
	p.forgetLinks(c)
	if errors.Is(err, ErrSuperseded) {
		return // People chose something else.
	}
	var lost []string
	now := p.house.Save((&Moment{saved: back}).zones())
	for _, z := range back.Zones {
		if is, _ := zoneIn(now, z.ID); !hears(is, z) {
			lost = append(lost, z.ID)
		}
	}
	p.tellLost(lost, err)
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
