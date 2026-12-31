package player

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/ethanpil/yamusi/internal/house"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
	"github.com/ethanpil/yamusi/internal/store"
)

// InterruptRequest asks to play something live for a moment, and to go back to what was before.
type InterruptRequest struct {
	ZoneIDs []string
	Item    model.PlayItem
	Live    Live
	// Volume returns the volume of a zone in percent for this time.
	Volume func(zoneID string) int
	// Avoid are zones that must not hear it, whatever the answer to a question is.
	Avoid   []string
	Resolve string
	// Done is called when the zones are back. err says why it ended early. It is ErrNotHeard if nobody wanted that. If
	// Interrupt itself returns an error, Done isn't called.
	Done func(err error)
}

const (
	// maxInterrupted is how long after an announcement a restart may still bring back what it interrupted. Later, people
	// can only resume it.
	maxInterrupted = 10 * time.Minute
	// maxLoud is how long a volume waits for a zone that is off.
	maxLoud = 30 * 24 * time.Hour
)

// interruption is what is needed to put zones back. It is saved before the first change, because the program can end
// at any time.
type interruption struct {
	id     string
	before *Moment
	// since is what the announcement made of the zones. It is nil while that isn't certain.
	since *house.Saved
	// heard are the zones that the announcement began in, without those that joined late.
	heard []string
	// stream is the ID of the announcement, empty before it begins, and said the stream itself.
	stream string
	said   *stream
	// until is when it is over for sure.
	until time.Time
	// back says that only volumes are left to restore, because their zones are off or away. left are those zones.
	back bool
	left []string
	done func(error)
}

type savedInterruption struct {
	Before   house.Saved   `json:"before"`
	Streams  []savedStream `json:"streams,omitempty"`
	Since    *house.Saved  `json:"since,omitempty"`
	StreamID string        `json:"streamId,omitempty"`
	Heard    []string      `json:"heard,omitempty"`
	Until    time.Time     `json:"until"`
	Left     []string      `json:"left,omitempty"`
	Back     bool          `json:"back,omitempty"`
}

type savedStream struct {
	ID    string     `json:"id"`
	State savedState `json:"state"`
	Songs []entry    `json:"songs,omitempty"`
}

// Interrupt plays something in the zones, and puts them back when it is over: power, inputs, links, volumes, the tuner,
// queues, and positions. That also happens after a restart. Whatever people change meanwhile stays as they want it.
//
// It returns when the zones are ready.
func (p *Player) Interrupt(ctx context.Context, req InterruptRequest) (*Outcome, error) {
	i := &interruption{id: newID(), before: &Moment{}, done: req.Done}
	if err := p.queueInterruption(ctx, i, req.ZoneIDs); err != nil {
		return nil, err
	}
	// It is polite, or it would end what someone asked for a moment ago.
	a, err := p.begin(ctx, req.ZoneIDs, claim{polite: true})
	if err != nil {
		p.forgetInterruption(ctx, i)
		return nil, err
	}
	before := a.moment(req.ZoneIDs)
	p.mu.Lock()
	i.before = before
	i.until = p.now().Add(p.longest(req.Live.Duration)) // For a restart from now on. It counts anew when it begins.
	p.mu.Unlock()
	changed := false
	result, err := p.house.Connect(a.ctx, house.ConnectRequest{ //nolint:contextcheck // a.ctx comes from ctx.
		ZoneIDs: req.ZoneIDs, Resolve: req.Resolve, Avoid: req.Avoid, Brief: true, Before: func(now house.Saved) {
			changed = true
			p.mu.Lock()
			i.before.saved = now
			p.mu.Unlock()
			p.saveInterruption(ctx, i)
		},
	})
	a.settleOrLeave(result, err, nil)
	if err != nil {
		if !changed {
			p.forgetInterruption(ctx, i)
			a.end()
			return nil, err
		}
		i.done = nil
		p.note(ctx, i, "")
		a.end()
		p.goRun(func(ctx context.Context) { p.goBack(ctx, i, false) })
		return nil, err
	}
	defer a.end()
	if !changed {
		now := result.Before // Nothing had to change for the zones to hear it.
		if len(now.Zones) == 0 {
			now = p.house.Save(union(req.ZoneIDs, result.Route.ZoneIDs))
		}
		p.mu.Lock()
		i.before.saved = now
		p.mu.Unlock()
		p.saveInterruption(ctx, i)
	}
	out := newOutcome(result)
	// The old music must not get louder.
	if receiver, err := p.house.Player(result.Route.ReceiverID); err == nil {
		if err := receiver.Stop(a.ctx); err != nil { //nolint:contextcheck // As above.
			p.log.Debug("couldn't stop the music before an announcement", "error", err)
		}
	}
	p.raise(a.ctx, i, req, union(result.Route.ZoneIDs, result.Route.Late), out) //nolint:contextcheck // As above.
	s := newStream(req.Item, &Program{Live: &req.Live}, *result.Route, p.now())
	p.mu.Lock()
	i.said, i.heard = s, without(result.Route.ZoneIDs, result.Route.Late)
	i.until = p.now().Add(p.longest(req.Live.Duration)) // Only now, because the way here can take long.
	p.mu.Unlock()
	p.note(ctx, i, s.id)
	p.replace(s)
	out.StreamID = s.id
	p.goRun(func(ctx context.Context) { // It goes on when the request ends.
		p.goBackAfter(ctx, i, s)
	})
	return out, nil
}

// longest is the time after which something must be over, whatever goes wrong.
func (p *Player) longest(length time.Duration) time.Duration {
	return time.Duration(float64(length)/p.speed) + 3*p.pace.begin
}

// raise sets the volumes for the announcement.
func (p *Player) raise(ctx context.Context, i *interruption, req InterruptRequest, zones []string, out *Outcome) {
	volumes := map[string]int{}
	var muted []string
	for _, z := range i.before.saved.Zones {
		if !slices.Contains(zones, z.ID) {
			continue
		}
		if z.Volume != nil {
			volumes[z.ID] = req.Volume(z.ID)
		}
		if z.Muted {
			muted = append(muted, z.ID)
		}
	}
	p.setLevels(ctx, volumes, out)
	if len(muted) > 0 {
		if err := p.house.SetMute(ctx, muted, false); err != nil {
			p.log.Warn("couldn't end mute for an announcement", "zones", muted, "error", err)
		}
	}
}

// note saves what the zones do now as the work of the announcement.
func (p *Player) note(ctx context.Context, i *interruption, stream string) {
	p.mu.Lock()
	since := p.house.Save(i.before.zones())
	i.since, i.stream = &since, stream
	p.mu.Unlock()
	p.saveInterruption(ctx, i)
}

// goBackAfter waits until an announcement is over, and puts everything back.
func (p *Player) goBackAfter(ctx context.Context, i *interruption, s *stream) {
	paused, err := p.hearOut(ctx, i, s)
	if ctx.Err() == nil {
		p.goBack(ctx, i, paused)
	}
	if i.done != nil {
		i.done(err)
	}
}

var (
	// ErrNotHeard means that an announcement failed.
	ErrNotHeard = errors.New("it didn't play")
	errPaused   = errors.New("someone paused it")
)

// hearOut waits for the end. paused says that someone wanted silence. err says why the end wasn't heard.
func (p *Player) hearOut(ctx context.Context, i *interruption, s *stream) (paused bool, err error) {
	for {
		select {
		case <-ctx.Done():
			return false, context.Cause(ctx)
		case <-s.ctx.Done():
			if cause := context.Cause(s.ctx); !errors.Is(cause, context.Canceled) { //nolint:contextcheck // This is the end of the stream.
				return errors.Is(cause, errStopped), cause
			}
			return false, ctx.Err()
		case <-time.After(p.pace.loading):
		}
		p.mu.Lock()
		stands, problem := !s.goal.playing && !s.done.playing && s.busy+s.held == 0, s.problem
		leaves := p.now().Sub(s.stoppedAt) < leavesSoon
		p.mu.Unlock()
		switch {
		case stands && problem == "" && leaves:
			// Maybe somebody turned off the zone that the others get it from. Then it goes on there.
		case stands && problem != "":
			return false, fmt.Errorf("%w: %s", ErrNotHeard, problem)
		case stands:
			return true, errPaused
		case p.now().After(i.until):
			return false, fmt.Errorf("%w: it didn't end in time", ErrNotHeard)
		}
	}
}

// goBack puts the zones back, except those that someone changed since. With paused, someone wanted silence, so the music only waits for them.
func (p *Player) goBack(ctx context.Context, i *interruption, paused bool) {
	p.mu.Lock()
	zones := i.before.zones()
	p.mu.Unlock()
	var a *action
	for { // What people ask for meanwhile can end the wait, but volumes still have to go back.
		var err error
		if a, err = p.begin(ctx, zones, claim{polite: true}); err == nil {
			break
		}
		if sleep(ctx, p.pace.loading) != nil {
			return // The program ends.
		}
	}
	defer a.end()
	p.mu.Lock()
	m, since, said := *i.before, i.since, i.said // Only now, because the wait can be for one that notes something. See noteDropped.
	p.mu.Unlock()
	p.house.LookAgain(a.ctx, m.zones()) //nolint:contextcheck // a.ctx comes from ctx.
	if since != nil && said != nil {
		since = p.followed(said, since)
	}
	left := p.levelsBack(ctx, m.saved.Zones, since) // Also if somebody ends the action now.

	p.mu.Lock()
	// Music that someone started meanwhile stays.
	m.saved.Zones = slices.DeleteFunc(slices.Clone(m.saved.Zones), func(z house.SavedZone) bool {
		return slices.ContainsFunc(p.streams, func(s *stream) bool { return s != said && slices.Contains(s.route.ZoneIDs, z.ID) })
	})
	back := m
	if said != nil {
		// Zones that left the announcement did that because someone stopped it there.
		gone := without(i.heard, said.route.ZoneIDs)
		back.saved.Zones = slices.DeleteFunc(slices.Clone(m.saved.Zones), func(z house.SavedZone) bool { return slices.Contains(gone, z.ID) })
	}
	m.streams = slices.Clone(m.streams)
	for n, s := range m.streams {
		m.streams[n] = s.copy()
		m.streams[n].goal.playing = s.goal.playing && !paused
	}
	back.streams = m.streams
	over := ""
	if said != nil {
		id := said.route.ReceiverID
		if s := p.at(id); (s == nil || s == said) && p.house.Joined(id, m.zones()) {
			over = id
		}
	}
	p.mu.Unlock()

	p.log.Debug("putting zones back after an announcement", "to", back.saved.Zones, "since", since, "now", p.house.Save(m.zones()).Zones)
	if since != nil {
		p.house.LookAgain(a.ctx, back.zones()) //nolint:contextcheck // As above.
	}
	out, err := p.restoreIn(a, &back, since, over)
	switch {
	case p.base.Err() != nil:
		return
	case err != nil:
		p.log.Info("an announcement couldn't put everything back", "error", err)
	case len(out.Failed) > 0:
		p.log.Warn("an announcement couldn't put everything back", "zones", out.Failed)
		p.Notify(LevelWarning, p.house.ZoneName(out.Failed[0].ZoneID)+" isn't as it was before an announcement.")
	}
	p.mu.Lock()
	if said != nil && p.has(said) {
		p.house.Own(said.route.ReceiverID, false)
		p.drop(said, errStopped)
	}
	p.offerLost(&m, "")
	p.mu.Unlock()
	p.keepLeft(ctx, i, left)
}

// offerLost lets people resume music that didn't come back. Without a reason, someone changed its zones. mu is held.
func (p *Player) offerLost(m *Moment, reason string) {
	for _, s := range m.streams {
		heard := slices.ContainsFunc(m.saved.Zones, func(z house.SavedZone) bool { return z.ReceiverID == s.route.ReceiverID })
		known := slices.ContainsFunc(p.parked, func(old *parked) bool { return old.id == s.id })
		if heard && !known && p.find(s.id) == nil {
			p.offer(s.copy(), cmp.Or(reason, p.zoneName(s.route)+" changed during an announcement"))
			p.changed()
		}
	}
}

// followed returns since with the zones that joined the announcement late, or got it from another receiver in the end.
// That was yamusi, and not somebody else.
func (p *Player) followed(said *stream, since *house.Saved) *house.Saved {
	p.mu.Lock()
	defer p.mu.Unlock()
	all := *since
	all.Zones = slices.Clone(since.Zones)
	// The house can still believe that the announcement plays, and as it isn't ours anymore, take it for somebody else's.
	receiver, err := p.house.Player(said.route.ReceiverID)
	ours := err == nil && said.knows(receiver.Last().URL)
	for _, now := range p.house.Save(said.route.ZoneIDs).Zones {
		at := slices.IndexFunc(all.Zones, func(z house.SavedZone) bool { return z.ID == now.ID })
		if at >= 0 && now.On && (ours || !now.Theirs) && now.Source == yxc.InputServer && now.ReceiverID == said.route.ReceiverID {
			now.Volume, now.Muted = all.Zones[at].Volume, all.Zones[at].Muted
			all.Zones[at] = now
		}
	}
	return &all
}

// noteDropped looks for zones that couldn't come along when an announcement had to go on from another receiver. Nobody chose
// that for them. So it notes what they do now as the work of the announcement, or they wouldn't go back.
func (p *Player) noteDropped(ctx context.Context, s *stream, zones []string) {
	p.mu.Lock()
	at := slices.IndexFunc(p.interruptions, func(i *interruption) bool { return i.said == s && i.since != nil })
	if at < 0 {
		p.mu.Unlock()
		return
	}
	i, dropped := p.interruptions[at], []string(nil)
	since := *i.since
	since.Zones = slices.Clone(since.Zones)
	for _, now := range p.house.Save(zones).Zones {
		n := slices.IndexFunc(since.Zones, func(z house.SavedZone) bool { return z.ID == now.ID })
		hears := now.Source == yxc.InputServer && now.ReceiverID == s.route.ReceiverID
		// Yamusi leaves such zones silent. Whatever else they do is a person's choice, or how it was before.
		if n < 0 || hears || !now.On || now.Theirs || now.Source != "" && now.Source != yxc.InputServer {
			continue
		}
		now.Volume, now.Muted = since.Zones[n].Volume, since.Zones[n].Muted
		since.Zones[n], dropped = now, append(dropped, now.ID)
	}
	i.since, i.heard = &since, without(i.heard, dropped)
	p.mu.Unlock()
	if len(dropped) > 0 {
		p.saveInterruption(ctx, i)
	}
}

// levelsBack restores volume and mute where nobody changed them since. It returns the zones that take none now, because
// they are off or away. Without since, it restores all, and leaves out those.
func (p *Player) levelsBack(ctx context.Context, zones []house.SavedZone, since *house.Saved) (left []string) {
	for _, was := range zones {
		var set house.Saved
		if since != nil {
			set = *since
		} else {
			set = p.house.Save([]string{was.ID})
		}
		at := slices.IndexFunc(set.Zones, func(z house.SavedZone) bool { return z.ID == was.ID })
		if at < 0 || same(set.Zones[at], was) {
			continue
		}
		done, err := p.house.RestoreVolume(ctx, was, set.Zones[at])
		if err != nil && !errors.Is(err, house.ErrTesting) { // After a receiver test, it works.
			p.log.Warn("couldn't restore a volume after an announcement", "zone", was.ID, "error", err)
		}
		if (!done || err != nil) && since != nil {
			left = append(left, was.ID)
		}
	}
	return left
}

// same reports whether two zones are equally loud.
func same(a, b house.SavedZone) bool {
	return a.Muted == b.Muted && (a.Volume == nil || b.Volume == nil || *a.Volume == *b.Volume)
}

// keepLeft forgets an interruption, unless zones still wait for their volume. Then it goes on until they are on, so that
// nobody is startled by a zone that woke up too loud.
func (p *Player) keepLeft(ctx context.Context, i *interruption, left []string) {
	if len(left) == 0 {
		p.forgetInterruption(ctx, i)
		return
	}
	p.mu.Lock()
	first := !i.back
	i.back, i.left, i.before.streams = true, left, nil
	if first {
		i.until = p.now().Add(maxLoud)
	}
	p.turned()
	p.mu.Unlock()
	p.saveInterruption(ctx, i)
	p.goRun(func(ctx context.Context) { p.watchLeft(ctx, i) })
}

func (p *Player) watchLeft(ctx context.Context, i *interruption) {
	for p.now().Before(i.until) {
		if sleep(ctx, p.pace.loading) != nil {
			return
		}
		p.mu.Lock()
		// During another announcement, that one looks after the volume.
		busy := slices.ContainsFunc(p.interruptions, func(o *interruption) bool { return !o.back && overlap(o.before.zones(), i.left) })
		zones := slices.DeleteFunc(slices.Clone(i.before.saved.Zones), func(z house.SavedZone) bool { return !slices.Contains(i.left, z.ID) })
		p.mu.Unlock()
		if busy {
			continue
		}
		left := p.levelsBack(ctx, zones, i.since)
		if len(left) == len(i.left) {
			continue
		}
		p.mu.Lock()
		i.left = left
		p.mu.Unlock()
		if len(left) == 0 {
			break
		}
		p.saveInterruption(ctx, i)
	}
	p.forgetInterruption(ctx, i)
}

// saveInterruption writes at once, because the next step may be the one that fails.
func (p *Player) saveInterruption(ctx context.Context, i *interruption) {
	p.mu.Lock()
	state := savedInterruption{
		Before: i.before.saved, Since: i.since, StreamID: i.stream, Heard: i.heard, Until: i.until, Left: i.left, Back: i.back,
	}
	for _, s := range i.before.streams {
		// The others go on, and are saved as always.
		if slices.ContainsFunc(state.Before.Zones, func(z house.SavedZone) bool { return z.ReceiverID == s.route.ReceiverID }) {
			one := savedStream{ID: s.id}
			one.Songs = p.describe(s, &one.State)
			state.Streams = append(state.Streams, one)
		}
	}
	p.mu.Unlock()
	text, err := json.Marshal(state)
	if err == nil {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		err = p.store.SaveInterruption(ctx, store.Interruption{ID: i.id, State: text})
	}
	if err != nil {
		p.log.Warn("a restart during this announcement couldn't put everything back", "error", err)
	}
}

func (p *Player) forgetInterruption(ctx context.Context, i *interruption) {
	p.mu.Lock()
	p.interruptions = slices.DeleteFunc(p.interruptions, func(o *interruption) bool { return o == i })
	p.turned()
	p.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := p.store.DeleteInterruption(ctx, i.id); err != nil {
		p.log.Warn("couldn't forget an announcement that is over", "error", err)
	}
}

// queueInterruption waits until the zones are back from earlier announcements, or what one plays would be taken for what
// they did before.
func (p *Player) queueInterruption(ctx context.Context, i *interruption, zones []string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.suspended {
		return house.ErrTesting
	}
	i.before.saved = p.house.Save(zones)
	for slices.ContainsFunc(p.interruptions, func(o *interruption) bool {
		return !o.back && overlap(p.reach(zones), p.reach(o.before.zones()))
	}) || slices.ContainsFunc(p.reserved, func(r *reservation) bool { return overlap(p.reach(zones), p.reach(r.zones)) }) {
		if err := p.waitTurn(ctx); err != nil {
			return err
		}
		if p.suspended {
			return house.ErrTesting
		}
	}
	p.interruptions = append(p.interruptions, i)
	return nil
}

// loadInterruptions reads what wasn't back when the program ended.
func (p *Player) loadInterruptions(ctx context.Context) error {
	saved, err := p.store.Interruptions(ctx)
	if err != nil {
		return err
	}
	for _, one := range saved {
		var state savedInterruption
		if err := json.Unmarshal(one.State, &state); err != nil {
			p.log.Warn("a saved announcement is damaged", "error", err)
			_ = p.store.DeleteInterruption(ctx, one.ID) // It is only tried again at the next start.
			continue
		}
		i := &interruption{
			id: one.ID, before: &Moment{saved: state.Before}, since: state.Since, stream: state.StreamID, heard: state.Heard, until: state.Until,
			left: state.Left, back: state.Back,
		}
		i.said = p.find(i.stream) // Now, because it can turn out that it doesn't play anymore. Its addresses still count.
		for _, s := range state.Streams {
			past := unpackState(s.ID, s.State, s.Songs, state.Before.At)
			i.before.streams = append(i.before.streams, past)
		}
		p.interruptions = append(p.interruptions, i)
	}
	return nil
}

// recoverInterruption puts back what an announcement changed before the restart.
func (p *Player) recoverInterruption(ctx context.Context, i *interruption) {
	if i.back {
		p.watchLeft(ctx, i)
		return
	}
	if p.now().Sub(i.until) > maxInterrupted {
		p.mu.Lock()
		p.offerLost(i.before, "Yamusi restarted")
		p.mu.Unlock()
		var left []string
		if i.since != nil {
			for _, z := range i.before.saved.Zones {
				left = append(left, z.ID)
			}
		}
		p.keepLeft(ctx, i, left)
		return
	}
	// After a power cut, receivers need a while.
	for begin := p.now(); !p.ready(i) && p.now().Sub(begin) < p.pace.grace; {
		if sleep(ctx, p.pace.loading) != nil {
			return
		}
	}
	p.awaitWaking(ctx, i)
	if ctx.Err() != nil {
		return
	}
	p.log.Info("putting zones back after an announcement before the restart")
	p.mu.Lock()
	s := i.said
	plays := s != nil && p.has(s)
	p.mu.Unlock()
	if !plays {
		p.goBack(ctx, i, false)
		return
	}
	p.goBackAfter(ctx, i, s)
}

// awaitWaking gives receivers the time to do what the last program asked for right before it ended. A zone that is still
// waking looks off, so putting it back would do nothing, and then it would stay on.
func (p *Player) awaitWaking(ctx context.Context, i *interruption) {
	if i.since != nil {
		return // The announcement had all of its zones.
	}
	asleep := func() bool {
		return slices.ContainsFunc(i.before.saved.Zones, func(was house.SavedZone) bool {
			z, err := p.house.Zone(was.ID)
			return err == nil && !was.On && !z.Power
		})
	}
	for asleep() && p.now().Sub(i.before.saved.At) < p.pace.wake {
		if sleep(ctx, p.pace.loading) != nil {
			return
		}
	}
}

// reservation keeps announcements waiting that would begin in zones. See Reserve.
type reservation struct{ zones []string }

// ready reports whether everything is known that is needed to put zones back.
func (p *Player) ready(i *interruption) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	var receivers []string
	for _, z := range i.before.saved.Zones {
		receivers = union(receivers, []string{receiverOf(z.ID)})
		if z.ReceiverID != "" {
			receivers = union(receivers, []string{z.ReceiverID})
		}
	}
	for _, id := range receivers {
		if r, err := p.house.Receiver(id); err == nil && !r.Online {
			return false
		}
	}
	return !p.recovers(receivers)
}
