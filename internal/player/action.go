package player

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/ethanpil/yamusi/internal/house"
	"github.com/ethanpil/yamusi/internal/model"
)

// ErrSuperseded means that a newer action for the same zones took over. What that one asked for is what happens, so
// there is nothing to report to people.
var ErrSuperseded = house.ErrSuperseded

// errGaveWay is why a stream ended that can be resumed.
var errGaveWay = errors.New("someone else took over the receiver")

// action is one change of which zones hear what. It claims all receivers that streams in its zones reach, so that
// actions that could disturb each other run one after another. Streams on those receivers rest meanwhile.
type action struct {
	p      *Player
	zones  []string
	claims []string
	ctx    context.Context
	cancel context.CancelCauseFunc
	stop   func() bool
	held   []*stream
	keep   *stream
	failed bool
	// asked is its request. Polite actions have none.
	asked request
}

// claim says how an action begins.
type claim struct {
	// polite actions don't end older ones for the same zones.
	polite bool
	// keep is the ID of a stream that goes on during the action.
	keep string
	// asked is what arrive returned, if the songs were looked up first.
	asked *request
	// resolve is that of the request. Only automation has house.ResolveAuto.
	resolve string
	// test is for the one that stops the music before a receiver test, when no other may begin.
	test bool
}

// request is something that was asked for zones.
type request struct {
	zones []string
	// turn is higher for newer requests.
	turn uint64
	// wanted is when people asked for it. It is zero if nobody did, as for the end of a schedule.
	wanted time.Time
	// resolve is the answer to an earlier question. It can name more zones.
	resolve string
}

// arrive gives a request its turn. The last request wins, also if an older one took longer to find its songs. done must be
// called when it is over.
func (p *Player) arrive(zones []string, resolve string) (r *request, done func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	r = p.ask(zones, resolve)
	p.requests = append(p.requests, r)
	return r, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.requests = slices.DeleteFunc(p.requests, func(o *request) bool { return o == r })
	}
}

// ask is arrive for a request that begins at once. mu is held.
func (p *Player) ask(zones []string, resolve string) *request {
	p.arrivals++
	r := &request{zones: zones, turn: p.arrivals, resolve: resolve}
	if resolve != house.ResolveAuto {
		r.wanted = p.now()
	}
	return r
}

// overtaken reports whether every zone was asked to do something else after a request arrived. mu is held.
func (p *Player) overtaken(zones []string, asked uint64) bool {
	return len(zones) > 0 && !slices.ContainsFunc(zones, func(id string) bool { return p.asked[id] <= asked })
}

// begin waits for its turn. A newer action for all of the same zones ends an older one. The action doesn't end with
// ctx, because a browser that leaves must not stop it halfway.
func (p *Player) begin(ctx context.Context, zones []string, c claim) (*action, error) {
	a := &action{p: p, zones: zones}
	a.ctx, a.cancel = context.WithCancelCause(context.WithoutCancel(ctx))
	a.stop = context.AfterFunc(p.base, func() { a.cancel(context.Canceled) }) //nolint:contextcheck // Run ends it, too.
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.suspended && !c.test {
		a.stop()
		a.cancel(house.ErrTesting)
		return nil, house.ErrTesting
	}
	a.claims = p.claims(zones, c.keep)
	if !c.polite {
		if c.asked == nil {
			c.asked = p.ask(zones, c.resolve)
		}
		a.asked = *c.asked
		if p.overtaken(zones, c.asked.turn) {
			a.stop()
			a.cancel(ErrSuperseded)
			return nil, ErrSuperseded
		}
		for _, id := range zones {
			p.asked[id] = max(p.asked[id], c.asked.turn)
		}
		for _, other := range p.actions {
			if len(without(other.zones, zones)) == 0 {
				other.cancel(ErrSuperseded)
			}
		}
	}
	p.actions = append(p.actions, a)
	p.house.Hurry(zones)
	for {
		a.claims = p.claims(zones, c.keep)
		if !p.mustWait(a) {
			break
		}
		err := p.waitTurn(a.ctx) //nolint:contextcheck // It comes from ctx.
		if err == nil && p.suspended && !c.test {
			err = house.ErrTesting
		}
		if err != nil {
			p.leaveQueue(a)
			return nil, err
		}
	}
	for _, s := range p.streams {
		if !overlap(s.receivers(), a.claims) {
			continue
		}
		if s.id == c.keep {
			a.keep = s
			s.busy++
			continue
		}
		s.held++
		a.held = append(a.held, s)
		s.change(errHeld)
	}
	for slices.ContainsFunc(a.held, func(s *stream) bool { return s.working }) {
		if err := p.waitTurn(a.ctx); err != nil { //nolint:contextcheck // As above.
			a.letGo()
			return nil, err
		}
	}
	return a, nil
}

// waitTurn waits until something ends. mu is held, but not during the wait.
func (p *Player) waitTurn(ctx context.Context) error {
	turn := p.turn
	p.mu.Unlock()
	defer p.mu.Lock()
	select {
	case <-turn:
		return nil
	case <-ctx.Done():
		return context.Cause(ctx)
	}
}

// mustWait reports whether an earlier action or a stream that isn't sure of its receiver yet is in the way.
func (p *Player) mustWait(a *action) bool {
	for _, other := range p.actions {
		if other == a {
			break
		}
		if overlap(other.claims, a.claims) {
			return true
		}
	}
	return p.recovers(a.claims)
}

func (p *Player) recovers(receivers []string) bool {
	return slices.ContainsFunc(p.streams, func(s *stream) bool { return s.recovering && overlap(s.receivers(), receivers) })
}

// reach returns the receivers of the zones, and all that share a stream with them. mu is held.
func (p *Player) reach(zones []string) []string {
	var ids []string
	for _, zone := range zones {
		ids = append(ids, receiverOf(zone))
	}
	ids = union(ids)
	for before := -1; before != len(ids); {
		before = len(ids)
		for _, s := range p.streams {
			if r := s.receivers(); overlap(r, ids) {
				ids = union(ids, r)
			}
		}
	}
	return ids
}

// claims returns the receivers that an action needs, with those of the stream that zones join. mu is held.
func (p *Player) claims(zones []string, keep string) []string {
	if s := p.find(keep); s != nil {
		zones = union(zones, s.route.ZoneIDs, []string{s.route.LeaderZoneID})
	}
	return p.reach(zones)
}

func (a *action) end() {
	a.p.mu.Lock()
	defer a.p.mu.Unlock()
	a.letGo()
}

// letGo is called with mu held.
func (a *action) letGo() {
	for _, s := range a.held {
		s.held--
		s.disturbed = s.disturbed || a.failed
		signal(s.kick)
	}
	if a.keep != nil {
		a.keep.busy--
		signal(a.keep.kick)
	}
	a.held, a.keep = nil, nil
	a.p.leaveQueue(a)
}

func (p *Player) leaveQueue(a *action) {
	a.stop()
	a.cancel(nil)
	p.actions = slices.DeleteFunc(p.actions, func(other *action) bool { return other == a })
	p.turned()
}

// settle gives all streams what the house made of their zones. keep is the stream that goes on on the result's route, or
// nil. chosen are the zones that people agreed to stop, or nil for all: other streams that ended are offered for
// resuming.
func (a *action) settle(result *house.Result, keep *stream, chosen func(zone string) bool) {
	p := a.p
	p.mu.Lock()
	defer p.mu.Unlock()
	if result == nil {
		a.failed = true
		return
	}
	p.choose(a.asked)
	// Several streams can change places at the same time, so find all of them first.
	old := map[string]*stream{}
	for _, s := range p.streams {
		old[s.route.ReceiverID] = s
		p.told[s.route.ReceiverID] = slices.Clone(s.sent)
	}
	moved := map[*stream]bool{}
	for _, m := range result.Moves {
		if s := old[m.From]; s != nil && s != keep {
			moved[s] = true
			p.reroute(s, m.Route)
		}
	}
	for _, id := range result.Ended {
		s := old[id]
		if s == nil || s == keep || moved[s] {
			continue
		}
		if chosen == nil || !slices.ContainsFunc(s.route.ZoneIDs, func(zone string) bool { return !chosen(zone) }) {
			p.drop(s, errStopped)
			continue
		}
		owned := p.owns(id, result)
		p.park(s, p.zoneName(s.route)+" couldn't go on alone")
		if owned {
			p.house.Own(id, true) // Something else plays there now.
		}
	}
	if keep != nil && result.Route != nil {
		if p.has(keep) {
			p.reroute(keep, *result.Route)
		} else {
			p.house.Own(result.Route.ReceiverID, false)
		}
	}
	// The others may have fewer zones now, or none if they had no sound that the house could see.
	var taken []string
	if result.Route != nil {
		taken = result.Route.ZoneIDs
	}
	for _, m := range result.Moves {
		taken = union(taken, m.Route.ZoneIDs)
	}
	for _, s := range a.held {
		if moved[s] || s == keep || !p.has(s) {
			continue
		}
		rest := without(s.route.ZoneIDs, taken)
		if len(rest) == 0 {
			p.drop(s, errStopped)
			continue
		}
		p.setZones(s, rest)
		if receiver, err := p.house.Player(s.route.ReceiverID); err == nil {
			if o := receiver.Last(); o.Online && len(o.ZoneIDs) > 0 {
				p.setZones(s, o.ZoneIDs)
			}
		}
	}
	p.changed()
}

// owns reports whether yamusi's music plays on a receiver after an action.
func (p *Player) owns(receiverID string, result *house.Result) bool {
	if result.Route != nil && result.Route.ReceiverID == receiverID {
		return true
	}
	return slices.ContainsFunc(result.Moves, func(m house.Move) bool { return m.Route.ReceiverID == receiverID })
}

// errStopped is why a stream ended that people stopped.
var errStopped = errors.New("the music was stopped")

// reroute lets a stream go on in other zones or from another receiver. mu is held.
func (p *Player) reroute(s *stream, route house.Route) {
	now := p.now()
	if route.Restart {
		status := s.status
		if s.goal.playing {
			status = model.StateLoading
		}
		s.rest(now, p.speed, status)
		s.restart()
		s.done, s.now = unknown, load{}
		s.change(errChanged)
	} else {
		s.recheck = true
	}
	for _, zone := range route.ZoneIDs {
		delete(s.lost, zone)
	}
	if s.route.ReceiverID != route.ReceiverID {
		s.inherit(p.told[route.ReceiverID])
	}
	s.route = route
	s.settled = now
	s.answers()
	p.save(s, false)
	p.changed()
}

// copy is a stream without everything that only a running one needs. It keeps the ID, so that people see the same one
// again.
func (s *stream) copy() *stream {
	return &stream{
		id: s.id, item: s.item, from: s.from, queue: s.queue.clone(), live: s.live, show: s.show, title: s.title, route: s.route,
		goal: point{load: s.goal.load + 1, playing: s.goal.playing}, status: model.StatePaused, pos: s.pos, posAt: s.posAt,
		length: s.length, heard: s.heard, counted: s.counted, now: s.now, next: s.next, sent: slices.Clone(s.sent),
	}
}

// chosen accepts the zones that a request named itself or in the answer to a question.
func chosen(zones []string, resolve string) func(string) bool {
	if resolve == house.ResolveAuto {
		return nil
	}
	return func(zone string) bool { return slices.Contains(zones, zone) || strings.Contains(resolve, zone) }
}
