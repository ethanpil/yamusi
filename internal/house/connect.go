package house

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"slices"
	"strings"

	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
	"github.com/ethanpil/yamusi/internal/store"
)

// ConnectRequest asks that zones hear one source together.
type ConnectRequest struct {
	// ZoneIDs are the selected zones. With Keep, the ones that hear it already are added: Connect takes no zone
	// away from music. Release does.
	ZoneIDs []string
	// Off are zones to turn off in the same step, such as for a scene, so that all questions come before any change.
	Off []string
	// Input is the source. Empty means the server input, on which receivers play yamusi's music.
	Input string
	// ReceiverID says whose input it is, such as the receiver with the TV. Empty leaves the choice to the house.
	ReceiverID string
	// Keep is the receiver whose network player or input some of the zones hear already. The house then
	// changes as little as possible, so that the music goes on.
	Keep string
	// Unasked is for music that goes on without anybody asking for that, such as after its leader left. Zones that
	// were turned off or switched to another input by now are left alone.
	Unasked bool
	// Fresh says that the input will play something else than now, such as a preset. Zones that hear it already then
	// count as changed.
	Fresh bool
	// Quiet says that the input played nothing before, and must not begin to play by itself.
	Quiet bool
	// Avoid are zones that no answer may add, not even ResolveAuto, such as those that announcements leave alone.
	Avoid []string
	// Before is called with what the zones do now, right before the first change. If more zones turn out to be involved, or
	// somebody chooses something else in one of them, it is called again, with all that count. It may be nil.
	Before func(Saved)
	// Resolve is the ID of the chosen option of an earlier *model.Conflict, or ResolveAuto.
	Resolve string
	// Over is that of the RestoreRequest.
	Over string
	// plain is that of the connectTask, for Restore.
	plain []string
}

// ReleaseRequest asks for silence in zones.
type ReleaseRequest struct {
	ZoneIDs []string
	// Off also turns the zones off. Otherwise they stay on where that is possible.
	Off bool
	// Resolve is like in ConnectRequest.
	Resolve string
	// hush and party are those of the releaseTask, for Restore, and over that of the RestoreRequest.
	hush, party []string
	over        string
}

// Route is where to play something so that zones hear it.
type Route struct {
	// ReceiverID is the receiver that plays, and LeaderZoneID its zone that the others get their music from.
	ReceiverID   string
	LeaderZoneID string
	// Host is the receiver's address, for media.Server.
	Host  string
	Input string
	// ZoneIDs are the zones that hear it now, the leader's included.
	ZoneIDs []string
	// Listeners describe the same zones for media.Server.
	Listeners []Listener
	// Restart is true if the music has to be started. It is false if music that was to be kept plays on, and
	// for sources that need no music from yamusi.
	Restart bool
	// Late are zones among ZoneIDs whose receivers are still linking. They join by themselves.
	Late []string
}

// Listener has the same fields as media.Listener.
type Listener struct {
	ReceiverID  string
	Model       string
	Zone        string
	FollowsMain bool
}

// Move says that music of yamusi has to go on from another receiver, or start again on the same one.
type Move struct {
	// From is the receiver that played it.
	From  string
	Route Route
}

// ZoneProblem says why a zone didn't take part.
type ZoneProblem struct {
	ZoneID string
	// Text is a sentence for people.
	Text string
}

// Result is what an action did. If several streams change receivers, they do it at the same time: a receiver in
// Ended or From can also be the one where something else goes on.
type Result struct {
	// Route is where to play now. It is nil after a Release.
	Route *Route
	// Moves are other streams that lost their receiver. Start them again at their positions.
	Moves []Move
	// Ended are the receivers whose network player played for nobody but the zones that changed. If it was
	// yamusi's music, its stream is over. This includes music that should have moved, but no zone could follow.
	Ended []string
	// Failed are zones that didn't do what was asked. The rest did.
	Failed []ZoneProblem
	// Before is what all zones that were part of this did before, for Restore. Zones in which somebody chose something else
	// meanwhile aren't in it.
	Before Saved
}

// Connect lets zones hear one source together. It wakes them, selects inputs, uses party mode or main sync for
// zones that can only follow Main, links receivers, and waits until that works.
//
// It returns a *model.Conflict if it would change other zones, before it changes anything. If some zones fail,
// the others go on. It fails only if none is left. Next to an error there can be a Result with Moves and Ended,
// which count anyway. Yamusi's music isn't started: see Route.Restart and Player.Start.
//
// From then on, the server input of the route's receiver counts as yamusi's. See Own.
func (h *House) Connect(ctx context.Context, req ConnectRequest) (*Result, error) {
	if req.Input == "" {
		req.Input = yxc.InputServer
	}
	if slices.Contains(hidden, req.Input) {
		return nil, invalid("choose another source")
	}
	return h.change(ctx, union(req.ZoneIDs, req.Off), req.Resolve, req.manner(), func(w *world, zones []string) planner {
		task := req.task(w, zones)
		return func(c choices) *draft { return planConnect(w, task, c) }
	})
}

func (req ConnectRequest) manner() manner {
	how := manner{unasked: req.Unasked, wakes: !req.Unasked, avoid: req.Avoid, before: req.Before, over: req.Over}
	if (req.Fresh || req.Quiet) && req.Input != yxc.InputTuner { // Only network inputs know the mode.
		how.quiet = req.Input // Or the old station would play for a moment.
	}
	return how
}

// task is about those of the request's zones that can be reached.
func (req ConnectRequest) task(w *world, ready []string) connectTask {
	off := without(req.Off, without(req.Off, ready))
	zones := ready
	if req.Keep != "" {
		zones = union(zones, w.listeners(source{req.Keep, req.Input}))
	}
	return connectTask{
		zones: without(zones, off), off: off, input: req.Input, receiver: req.ReceiverID, keep: req.Keep, fresh: req.Fresh, plain: req.plain,
	}
}

// Release silences zones. Music that others hear goes on for them. Linked receivers leave their group and get their
// earlier inputs back, except that zones which yamusi woke for the link are turned off, because the input could make a
// sound. A zone that can't be silenced otherwise is turned off, too. The others stay on.
//
// It returns a *model.Conflict if other zones can't go on.
func (h *House) Release(ctx context.Context, req ReleaseRequest) (*Result, error) {
	return h.change(ctx, req.ZoneIDs, req.Resolve, manner{over: req.over}, func(w *world, zones []string) planner {
		return func(c choices) *draft {
			return planRelease(w, releaseTask{zones: zones, off: req.Off, hush: req.hush, party: req.party}, c)
		}
	})
}

// CheckConnect returns the error that Connect would return for what is known now, and changes nothing.
func (h *House) CheckConnect(req ConnectRequest) error {
	if req.Input == "" {
		req.Input = yxc.InputServer
	}
	w := h.snapshot()
	zones, _, err := w.available(union(req.ZoneIDs, req.Off))
	if err != nil {
		return err
	}
	task := req.task(w, zones)
	c := parseChoices(req.Resolve).avoiding(req.Avoid)
	_, err = decide(w, func(c choices) *draft { return planConnect(w, task, c) }, c)
	return err
}

// PowerOn turns zones on. Nothing starts to play. Unlike the others, it doesn't supersede older actions. It returns a
// *model.Conflict if zones that are on, but silent, would begin to sound because they follow one of these.
func (h *House) PowerOn(ctx context.Context, zoneIDs []string, resolve string) (*Result, error) {
	return h.change(ctx, zoneIDs, resolve, manner{polite: true, wakes: true}, func(w *world, zones []string) planner {
		return func(c choices) *draft { return planPowerOn(w, zones, c) }
	})
}

// AllOff turns off every zone that can be reached.
func (h *House) AllOff(ctx context.Context) (*Result, error) {
	w := h.snapshot()
	on := w.zoneIDs(func(r *receiver, _ *zone) bool { return r.online })
	if len(on) == 0 {
		return &Result{}, nil
	}
	return h.Release(ctx, ReleaseRequest{ZoneIDs: on, Off: true})
}

// Own says whether the music on a receiver's server input is yamusi's, also while it is paused. Such music may go on
// from another receiver when its zones have to split up, and its zones aren't silent during a pause. Connect,
// Release, and Player.Start keep track of it. Others call it when a stream ends, when someone else takes over the
// receiver, and to take over music that plays on after a restart.
func (h *House) Own(receiverID string, yes bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.owned[receiverID] != yes {
		delete(h.owned, receiverID)
		if yes {
			h.owned[receiverID] = true
		}
		h.changed()
	}
}

func (r *receiver) keys(zones []string) []string {
	var keys []string
	for i := range r.zones {
		if slices.Contains(zones, r.zones[i].id) {
			keys = append(keys, r.zones[i].key)
		}
	}
	return keys
}

// available splits zones into those that can be controlled now and problems. It fails if a zone is unknown or none
// is left.
func (w *world) available(zones []string) (ok []string, problems map[string]string, err error) {
	problems = map[string]string{}
	for _, id := range union(zones) {
		switch r, z := w.zone(id); {
		case z == nil:
			return nil, nil, unknownZone(id)
		case !r.online:
			problems[id] = "doesn't answer"
		default:
			ok = append(ok, id)
		}
	}
	switch {
	case len(zones) == 0:
		return nil, nil, invalid("choose a zone")
	case len(ok) == 0:
		return nil, nil, w.nothingLeft(problems)
	}
	return ok, problems, nil
}

func (w *world) nothingLeft(problems map[string]string) error {
	names := namer{w}
	var ids []string
	text := ""
	for _, id := range w.zoneIDs(func(_ *receiver, z *zone) bool { return problems[z.id] != "" }) {
		ids, text = append(ids, id), problems[id]
	}
	if len(ids) == 1 {
		return invalid("%s %s. Check its power and network", names.list(ids), text)
	}
	return invalid("these zones don't work now. Check their power and network")
}

// decide plans, and turns questions without an answer into errors.
func decide(w *world, p planner, c choices) (*draft, error) {
	d, conflict := p.decide(c, namer{w})
	switch {
	case conflict != nil && len(conflict.Options) > 0:
		return nil, conflict
	case conflict != nil, d == nil:
		if conflict != nil && conflict.Kind == model.ConflictNeedsMain {
			return nil, invalid("%s", strings.TrimSuffix(conflict.Body, "."))
		}
		return nil, invalid("the selected zones can't play this. Choose another source")
	}
	return d, nil
}

// manner says how an action treats others. A polite one doesn't end older actions. One that wakes zones for somebody ends
// their sleep timers whose time was up. quiet is an input that must not begin to play by itself. avoid and before are
// those of ConnectRequest.
type manner struct {
	polite, unasked, wakes bool
	quiet                  string
	avoid                  []string
	before                 func(Saved)
	over                   string
}

// change plans and carries out an action. If the leader fails, it plans again without it. If zones didn't get where they
// should, such as because a group fell apart on the way, it tries once more from where everything is then.
func (h *House) change(ctx context.Context, zones []string, resolve string, how manner, plan func(*world, []string) planner) (result *Result, err error) {
	c := parseChoices(resolve).avoiding(how.avoid)
	all := union(zones, c.add, c.stop)
	a := h.begin(ctx, all, how.polite)
	a.exact, a.tell = how.unasked, how.before
	if !how.unasked {
		a.selected = without(all, c.skip)
	}
	defer a.finish()
	total := &Result{}
	defer func() {
		a.notice(h.snapshot())
		if result != nil {
			result.Before = a.before
		}
	}()
	var tried []string // Receivers that weren't yamusi's before, and got a route.
	defer func() {
		// Nobody will play anything where an earlier attempt led.
		if err == nil && total.Route != nil {
			tried = remove(tried, total.Route.ReceiverID)
		}
		for _, m := range total.Moves {
			tried = remove(tried, m.Route.ReceiverID)
		}
		for _, id := range tried {
			h.Own(id, false)
		}
	}()
	out := map[string]string{}    // Why zones don't take part.
	missed := map[string]string{} // The same, if another attempt may help.
	for again := false; ; {
		w, err := a.survey(all) //nolint:contextcheck // It uses a.ctx, which comes from ctx.
		if err != nil {
			return total.orNil(), err
		}
		a.notice(w)
		w.chosen, w.over = zones, how.over
		ready, problems, err := w.available(zones)
		if err != nil {
			return total.orNil(), err
		}
		if how.unasked {
			for _, id := range ready {
				if !w.waits(w.zone(id)) {
					problems[id] = "plays something else"
				}
			}
		}
		maps.Copy(out, problems)
		ready = slices.DeleteFunc(ready, func(id string) bool { return out[id] != "" })
		if len(ready) == 0 {
			return total.orNil(), w.nothingLeft(out)
		}
		var d *draft
		if how.unasked {
			if d = plan(w, ready).unasked(); d == nil {
				err = invalid("nobody can play this without a change in other zones")
			}
		} else {
			d, err = decide(w, plan(w, ready), c)
		}
		if err != nil {
			if total.Route != nil && len(total.Route.ZoneIDs) > 0 {
				break // It's too late for questions.
			}
			return total.orNil(), err
		}
		if grew, err := a.claim(d.touched()); err != nil {
			return total.orNil(), err
		} else if grew {
			continue
		}
		if how.wakes {
			h.stayAwake(ctx, union(zones, c.add))
		}
		if a.before.Grow(h.Save(d.involved())) && how.before != nil {
			how.before(a.before)
		}
		r := a.runner()
		r.quiet = how.quiet
		a.expect(d)
		if r.takenAlready(context.WithoutCancel(a.ctx), d.steps) { //nolint:contextcheck // a.ctx comes from ctx.
			continue // The next plan knows it.
		}
		if a.ctx.Err() != nil {
			return total.orNil(), context.Cause(a.ctx) //nolint:contextcheck // As above. That look can take a while.
		}
		if d.carries {
			defer a.steady()()
		}
		h.rememberInputs(ctx, w, d)
		if err := r.run(a.ctx, d.steps); err != nil { //nolint:contextcheck // a.ctx comes from ctx.
			h.refresh(context.WithoutCancel(ctx), a.awake(), 0, h.pace.look)
			if !d.wakes && !errors.Is(err, ErrSuperseded) { // A newer action looks after all zones itself.
				a.sleepAgain(context.WithoutCancel(ctx), w, d.target.input)
			}
			return total.orNil(), err
		}
		result := r.conclude(a.ctx, d) //nolint:contextcheck // As above.
		r.rescue(a.ctx, d, result)     //nolint:contextcheck // As above.
		a.notice(h.snapshot())
		a.forgive(r.missed) // Or another attempt interrupts music for zones that aren't part of this anymore.
		total.add(result)
		if route := result.Route; route != nil && !w.owned[route.ReceiverID] {
			tried = add(tried, route.ReceiverID)
		}
		known := len(out)
		maps.Copy(out, r.failed)
		if d.lead != "" && len(out) > known && r.failed[d.lead] != "" {
			again = true // The others can still play, with another leader.
			continue
		}
		if len(r.missed) > 0 && len(missed) == 0 {
			h.log.Info("some zones didn't join, trying again", "zones", slices.Sorted(maps.Keys(r.missed)))
			again, missed = true, r.missed
			continue
		}
		missed = r.missed
		if again && total.Route != nil && total.Route.Input == yxc.InputServer {
			total.Route.Restart = true // Nobody knows what the first attempt interrupted.
		}
		break
	}
	maps.Copy(out, missed)
	a.forgive(out)
	total.Failed = h.problems(out)
	if total.Route != nil && len(total.Route.ZoneIDs) == 0 {
		return total.orNil(), h.snapshot().nothingLeft(out)
	}
	return total, nil
}

// add takes over what another attempt did.
func (t *Result) add(next *Result) {
	t.Route = next.Route
	t.Ended = union(t.Ended, next.Ended)
	for _, m := range next.Moves {
		i := slices.IndexFunc(t.Moves, func(old Move) bool { return old.Route.ReceiverID == m.From })
		if i >= 0 {
			t.Moves[i].Route = m.Route
			continue
		}
		t.Moves = append(t.Moves, m)
	}
}

// orNil is the result next to an error: nil if there is nothing in it that the caller must look after.
func (t *Result) orNil() *Result {
	if len(t.Moves)+len(t.Ended) == 0 {
		return nil
	}
	return &Result{Moves: t.Moves, Ended: t.Ended, Failed: t.Failed}
}

// waits reports whether a zone, or Main if the zone follows it, is still where yamusi's music comes from.
func (w *world) waits(r *receiver, z *zone) bool {
	z = r.decides(z)
	return z.on && (z.input == yxc.InputMCLink || z.input == yxc.InputServer)
}

// touched lists the receivers that the steps change.
func (d *draft) touched() []string {
	var ids []string
	for _, s := range d.steps {
		ids = union(ids, s.touches())
	}
	return ids
}

// involved lists the zones that the plan is about.
func (d *draft) involved() []string {
	zones := union(d.zones, d.stopped)
	for _, m := range d.moves {
		zones = union(zones, m.zones)
	}
	return zones
}

func (h *House) problems(out map[string]string) []ZoneProblem {
	w := h.snapshot()
	var list []ZoneProblem
	for _, id := range w.zoneIDs(func(_ *receiver, z *zone) bool { return out[z.id] != "" }) {
		list = append(list, ZoneProblem{ZoneID: id, Text: namer{w}.name(id) + " " + out[id] + "."})
	}
	return list
}

// rememberInputs notes what zones go back to after a link: an input, or standby.
func (h *House) rememberInputs(ctx context.Context, w *world, d *draft) {
	touched := d.touched()
	h.remember(ctx, func(m *memory) {
		note := func(r *receiver, keys []string) {
			for _, key := range keys {
				if z := r.zone(key); z.input != "" && !slices.Contains(hidden, z.input) {
					m.Earlier[z.id] = z.input
				}
			}
		}
		for _, s := range d.steps {
			if s.kind == stepInput && slices.Contains(hidden, s.input) {
				note(w.receiver(s.receiver), s.zones)
			}
			for _, j := range s.joins {
				note(w.receiver(j.receiver), j.zones)
			}
		}
		for _, id := range touched {
			before, after := w.receiver(id), d.receiver(id)
			for i := range after.zones {
				switch z := &after.zones[i]; {
				case !after.follows(z):
					m.Woken = remove(m.Woken, z.id)
				case before.zones[i].on:
					// Whoever woke it did that earlier.
				case d.wakes:
					m.Woken = remove(m.Woken, z.id) // Somebody wants it on.
				default:
					m.Woken = add(m.Woken, z.id)
				}
			}
		}
	})
}

// conclude looks at what became of the plan.
func (r *runner) conclude(ctx context.Context, d *draft) *Result {
	h := r.h
	result := &Result{}
	expected := map[string]hope{}
	for _, id := range d.zones {
		expected[id] = hope{d.target, d.lead}
	}
	for _, m := range d.moves {
		for _, id := range m.zones {
			expected[id] = hope{m.to, m.lead}
		}
	}
	w := r.settled(ctx, expected)
	arrived := func(zones []string, s source, lead string) []string {
		var there []string
		for _, id := range zones {
			switch owner, z := w.zone(id); {
			case z != nil && w.source(owner, z) == s:
				there = append(there, id)
			case r.takenIn(w, id):
				// It isn't part of this anymore.
			case r.failed[id] == "" && r.failed[lead] == "":
				r.missed[id] = "couldn't join"
			}
		}
		return there
	}
	if d.lead != "" {
		result.Route = h.route(w, d.target, d.lead, arrived(d.zones, d.target, d.lead), r.late)
		result.Route.Restart = d.restart && d.target.input == yxc.InputServer
		h.capVolumes(ctx, result.Route.ZoneIDs)
	}
	for _, m := range d.moves {
		zones := arrived(m.zones, m.to, "")
		if len(zones) == 0 {
			result.Ended = append(result.Ended, m.from.receiver)
			continue
		}
		route := h.route(w, m.to, m.lead, zones, r.late)
		route.Restart = true
		result.Moves = append(result.Moves, Move{From: m.from.receiver, Route: *route})
	}
	for _, s := range d.ended {
		result.Ended = append(result.Ended, s.receiver)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, id := range result.Ended {
		delete(h.owned, id)
	}
	for _, m := range result.Moves {
		delete(h.owned, m.From)
	}
	for _, m := range result.Moves {
		h.owned[m.Route.ReceiverID] = true
	}
	if d.kept != "" {
		delete(h.owned, d.kept)
	}
	if result.Route != nil && result.Route.Input == yxc.InputServer && len(result.Route.ZoneIDs) > 0 {
		h.owned[result.Route.ReceiverID] = true
	}
	return result
}

// rescue looks after music that was to go on from another receiver, if somebody switched the very zone there that the others
// get it from. They go on without that zone, because nobody selected them. result is what conclude made of the plan.
func (r *runner) rescue(ctx context.Context, d *draft, result *Result) {
	for _, m := range d.moves {
		for lead, to := m.lead, m.to; ; { // Somebody can take the next one, too.
			w := r.h.snapshot()
			r.notice(w)
			rest := slices.DeleteFunc(slices.Clone(m.zones), func(id string) bool {
				return r.failed[id] != "" || slices.Contains(r.theirs, id) || !w.waits(w.zone(id))
			})
			lost := slices.ContainsFunc(rest, func(id string) bool { return w.source(w.zone(id)) != to })
			if !lost || !slices.Contains(r.theirs, lead) {
				break
			}
			next := planner(func(c choices) *draft { return planConnect(w, connectTask{zones: rest, input: to.input}, c) }).unasked()
			if next == nil || len(next.moves) > 0 || !r.has(next.touched()) {
				break // They stay silent, and people can resume the music.
			}
			another := r.runner()
			another.expect(next)
			if another.run(ctx, next.steps) != nil {
				return
			}
			route := another.conclude(ctx, next).Route
			lead, to = next.lead, next.target
			if len(route.ZoneIDs) == 0 {
				continue
			}
			route.Restart = true
			result.Moves = slices.DeleteFunc(result.Moves, func(old Move) bool { return old.From == m.from.receiver })
			result.Moves = append(result.Moves, Move{From: m.from.receiver, Route: *route})
			result.Ended = remove(result.Ended, m.from.receiver)
			for _, id := range route.ZoneIDs {
				delete(r.missed, id)
			}
			if route.ReceiverID != m.to.receiver {
				r.h.Own(m.to.receiver, false)
			}
		}
	}
}

// hope is what a zone should hear, and from which zone it gets that.
type hope struct {
	source
	lead string
}

// settled reads the claimed receivers until all zones hear what they should, or for a moment at most. Zones without their
// leader wait for nothing.
func (r *runner) settled(ctx context.Context, expected map[string]hope) *world {
	h := r.h
	for begin := h.now(); ; {
		h.refresh(context.WithoutCancel(ctx), r.awake(), 0, h.pace.power)
		w := h.snapshot()
		gone := func(id string) bool { return r.failed[id] != "" || r.takenIn(w, id) }
		done := true
		for id, s := range expected {
			if owner, z := w.zone(id); z != nil && w.source(owner, z) != s.source && !gone(id) && !gone(s.lead) {
				done = false
			}
		}
		if done || h.now().Sub(begin) > h.pace.react || pause(ctx, h.pace.step) != nil {
			return w
		}
	}
}

func (h *House) route(w *world, s source, lead string, zones, late []string) *Route {
	route := &Route{ReceiverID: s.receiver, LeaderZoneID: lead, Input: s.input, ZoneIDs: zones}
	for _, id := range zones {
		if slices.Contains(late, id) {
			route.Late = append(route.Late, id)
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, d := range h.devices {
		if d.id == s.receiver {
			route.Host = d.host
			if host, _, err := net.SplitHostPort(d.host); err == nil {
				route.Host = host
			}
		}
		for _, id := range zones {
			if r, z := w.zone(id); r != nil && r.id == d.id {
				route.Listeners = append(route.Listeners, Listener{
					ReceiverID: d.id, Model: d.saved.Model, Zone: z.key, FollowsMain: r.inParty(z) || z.input == yxc.InputMainSync,
				})
			}
		}
	}
	return route
}

func unknownZone(id string) error {
	return fmt.Errorf("find zone %s: %w", id, store.ErrNotFound)
}
