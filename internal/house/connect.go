package house

import (
	"cmp"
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
	// Leaves lets the music of Keep leave the zones that aren't in ZoneIDs. Those in From fall silent, as with Release. If
	// others hear it, too, Connect asks. The old zones stop last, and not at all if no new zone works. Then, Connect fails.
	Leaves bool
	From   []string
	// Unasked is for music that goes on without anybody asking for that, such as after its leader left. Zones that
	// were turned off or switched to another input by now are left alone.
	Unasked bool
	// Fresh says that the input will play something else than now, such as a preset. Zones that hear it already then
	// count as changed.
	Fresh bool
	// Quiet says that the input played nothing before, and must not begin to play by itself.
	Quiet bool
	// Brief is for something that is over soon, such as an announcement. Sleep timers that wait for the end of a song go on.
	Brief bool
	// Avoid are zones that no answer may add, not even ResolveAuto, such as those that announcements leave alone.
	Avoid []string
	// Before is called with what the zones do now, right before the first change. If more zones turn out to be involved, or
	// somebody chooses something else in one of them, it is called again, with all that count. It may be nil.
	Before func(Saved)
	// Resolve is the ID of the chosen option of an earlier *model.Conflict, or ResolveAuto.
	Resolve string
	// Over is that of the RestoreRequest.
	Over string
	// Return says that the zones go back to something. What somebody chooses there meanwhile then stays. It may be nil.
	Return *Return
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
	// hush and party are those of the releaseTask, for Restore, and over and back that of the RestoreRequest.
	hush, party []string
	over        string
	back        *Return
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
// From then on, the server input of the route's receiver counts as yamusi's, unless Keep has another app's music. See Own.
func (h *House) Connect(ctx context.Context, req ConnectRequest) (*Result, error) {
	if req.Input == "" {
		req.Input = yxc.InputServer
	}
	if slices.Contains(hidden, req.Input) {
		return nil, invalid("choose another source")
	}
	ours := false
	return h.change(ctx, union(req.ZoneIDs, req.Off, req.From), req.Resolve, req.manner(), func(w *world, zones []string) planner {
		task := req.task(w, zones)
		// A first attempt that failed can have ended this, but the music may still go on elsewhere.
		ours = ours || w.owned[req.Keep]
		task.ours = ours && req.Leaves
		return func(c choices) *draft { return planConnect(w, task, c) }
	})
}

func (req ConnectRequest) manner() manner {
	how := manner{unasked: req.Unasked, wakes: !req.Unasked, brief: req.Brief || req.Return != nil, avoid: req.Avoid, before: req.Before, over: req.Over, back: req.Return}
	if req.Leaves {
		how.leaves, how.from = source{req.Keep, req.Input}, without(req.From, req.ZoneIDs)
	}
	if (req.Fresh || req.Quiet) && req.Input != yxc.InputTuner { // Only network inputs know the mode.
		how.quiet = req.Input // Or the old station would play for a moment.
	}
	return how
}

// task is about those of the request's zones that can be reached.
func (req ConnectRequest) task(w *world, ready []string) connectTask {
	off := without(req.Off, without(req.Off, ready))
	from := without(req.From, req.ZoneIDs)
	zones := without(ready, from)
	if req.Keep != "" && !req.Leaves {
		zones = union(zones, w.listeners(source{req.Keep, req.Input}))
	}
	return connectTask{
		zones: without(zones, off), off: off, leaves: req.Leaves, from: from, input: req.Input, receiver: req.ReceiverID, keep: req.Keep, fresh: req.Fresh, plain: req.plain,
	}
}

// Release silences zones. Music that others hear goes on for them. Linked receivers leave their group and get their
// earlier inputs back, except that zones which yamusi woke for the link are turned off, because the input could make a
// sound. A zone that can't be silenced otherwise is turned off, too. The others stay on.
//
// It returns a *model.Conflict if other zones can't go on.
func (h *House) Release(ctx context.Context, req ReleaseRequest) (*Result, error) {
	return h.change(ctx, req.ZoneIDs, req.Resolve, manner{over: req.over, back: req.back}, func(w *world, zones []string) planner {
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
	return h.powerOn(ctx, zoneIDs, resolve, nil)
}

func (h *House) powerOn(ctx context.Context, zoneIDs []string, resolve string, back *Return) (*Result, error) {
	return h.change(ctx, zoneIDs, resolve, manner{polite: true, wakes: true, brief: back != nil, back: back}, func(w *world, zones []string) planner {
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

// noneWorks returns an error if all of the zones have a problem.
func (w *world) noneWorks(zones []string, problems map[string]string) error {
	theirs := map[string]string{}
	for _, id := range zones {
		if problems[id] == "" {
			return nil
		}
		theirs[id] = problems[id]
	}
	if len(theirs) == 0 {
		return nil
	}
	return w.nothingLeft(theirs)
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
// their sleep timers whose time was up, unless it is brief and they only wait for the end of a song. quiet is an input that must
// not begin to play by itself. avoid, before, and back are those of ConnectRequest.
type manner struct {
	polite, unasked, wakes, brief bool
	quiet                         string
	avoid                         []string
	before                        func(Saved)
	over                          string
	back                          *Return
	// leaves is the music that leaves the zones in from, or nothing. See ConnectRequest.Leaves.
	leaves source
	from   []string
}

// change plans and carries out an action. If the leader fails, it plans again without it. If zones didn't get where they
// should, such as because a group fell apart on the way, it tries once more from where everything is then.
func (h *House) change(ctx context.Context, zones []string, resolve string, how manner, plan func(*world, []string) planner) (result *Result, err error) {
	c := parseChoices(resolve).avoiding(how.avoid)
	all := union(zones, c.add, c.stop)
	a := h.begin(ctx, all, how.polite)
	a.exact, a.tell = how.unasked || how.back != nil, how.before
	if how.back != nil {
		a.watch = &how.back.watch
	} else if !how.unasked {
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
	var needs []string // Zones that music moves to. Without any of them, it stays.
	surveyed := false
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
		if how.leaves != (source{}) {
			if !surveyed {
				needs, surveyed = without(zones, how.from, w.listeners(how.leaves)), true
			}
			if err := w.noneWorks(needs, out); err != nil {
				return total.orNil(), err
			}
		}
		ready = slices.DeleteFunc(ready, func(id string) bool { return out[id] != "" || how.back != nil && slices.Contains(a.taken, id) })
		if len(ready)+len(out) == 0 {
			break
		} else if len(ready) == 0 {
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
		// Zones that an answer left out can't work.
		needs = slices.DeleteFunc(needs, func(id string) bool { return out[id] == "" && !slices.Contains(d.zones, id) })
		if err := w.noneWorks(needs, out); err != nil {
			return total.orNil(), err
		}
		if grew, err := a.claim(d.touched()); err != nil {
			return total.orNil(), err
		} else if grew {
			continue
		}
		if how.wakes {
			h.stayAwake(ctx, without(union(zones, c.add), how.from), how.brief)
		}
		if a.before.Grow(h.Save(d.involved())) && how.before != nil {
			how.before(a.before)
		}
		r := a.runner()
		r.quiet, r.needs = how.quiet, slices.DeleteFunc(slices.Clone(needs), func(id string) bool { return out[id] != "" })
		a.expect(d)
		a.ours = a.ours || d.kept == "" || w.owned[d.kept]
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
		a.notice(h.snapshot())
		a.forgive(r.failed)
		a.forgive(r.missed) // Or another attempt interrupts music for zones that aren't part of this anymore.
		total.Route, total.Moves, total.Ended = result.Route, result.Moves, union(total.Ended, result.Ended)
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
	if how.back != nil && len(without(zones, a.taken)) == 0 {
		total.Route = nil // Somebody chose something else in all of them.
	}
	if total.Route != nil && len(total.Route.ZoneIDs) == 0 {
		return total.orNil(), h.snapshot().nothingLeft(out)
	}
	if total.Route != nil && len(needs) > 0 && !overlap(total.Route.ZoneIDs, needs) {
		for _, id := range needs { // Somebody can have taken it.
			out[id] = cmp.Or(out[id], "couldn't join")
		}
		if err := h.snapshot().noneWorks(needs, out); err != nil {
			return total.orNil(), err
		}
	}
	return total, nil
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
	if z != nil { // The receiver can be removed at any time.
		z = r.decides(z)
	}
	return z != nil && z.on && (z.input == yxc.InputMCLink || z.input == yxc.InputServer)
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

// conclude looks at what became of the plan, and of the music that this action moved so far.
func (r *runner) conclude(ctx context.Context, d *draft) *Result {
	moves := slices.Clone(d.moves)
	for _, old := range r.moves {
		if i := slices.IndexFunc(d.moves, func(m move) bool { return m.from == old.to }); i >= 0 {
			moves[i].from = old.from
		} else if len(old.zones) > 0 {
			moves = append(moves, old)
		}
	}
	r.moves = moves
	for {
		w := r.settled(ctx, d)
		if result := r.outcome(ctx, d, w); !r.rescue(ctx, d, w) {
			return result
		}
	}
}

// outcome compares w with the plan and the moves. The house then owns the music that arrived, also in w.
func (r *runner) outcome(ctx context.Context, d *draft, w *world) *Result {
	h, result := r.h, &Result{}
	arrived := func(zones []string, s source) []string {
		return slices.DeleteFunc(slices.Clone(zones), func(id string) bool {
			owner, z := w.zone(id)
			return z == nil || w.source(owner, z) != s
		})
	}
	if d.lead != "" {
		zones := arrived(d.zones, d.target)
		clear(r.missed)
		for _, id := range without(d.zones, zones) {
			if r.failed[id] == "" && r.failed[d.lead] == "" && !r.takenIn(w, id) {
				r.missed[id] = "couldn't join"
			}
		}
		result.Route = h.route(w, d.target, d.lead, zones, r.late)
		result.Route.Restart = d.restart && d.target.input == yxc.InputServer
		h.capVolumes(ctx, zones)
	}
	for _, m := range r.moves {
		if zones := arrived(m.zones, m.to); len(zones) > 0 {
			route := h.route(w, m.to, m.lead, zones, r.late)
			route.Restart = true
			result.Moves = append(result.Moves, Move{From: m.from.receiver, Route: *route})
		} else {
			result.Ended = append(result.Ended, m.from.receiver)
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.owned, d.kept)
	for _, s := range d.ended {
		result.Ended = append(result.Ended, s.receiver)
		delete(h.owned, s.receiver)
	}
	for _, m := range d.moves {
		delete(h.owned, m.from.receiver)
	}
	for _, m := range r.moves {
		delete(h.owned, m.to.receiver)
	}
	for _, m := range result.Moves {
		h.owned[m.Route.ReceiverID] = true
	}
	if route := result.Route; route != nil && route.Input == yxc.InputServer && len(route.ZoneIDs) > 0 && r.ours {
		h.owned[route.ReceiverID] = true
	}
	w.owned = maps.Clone(h.owned)
	return result
}

// rescue looks after zones whose music should go on from another receiver, but that don't hear it: somebody took the zone there
// that they get it from, or they didn't get into the group, which is worth one more try. Zones without a way go back to what
// they did before the link. It returns true if something else is to be expected now.
func (r *runner) rescue(ctx context.Context, d *draft, w *world) bool {
	r.notice(w)
	for i := range r.moves {
		m := &r.moves[i]
		var stuck []string
		m.zones = slices.DeleteFunc(slices.Clone(m.zones), func(id string) bool {
			if slices.Contains(r.theirs, id) || !w.waits(w.zone(id)) {
				return true
			}
			heard := w.sound(w.zone(id))
			if r.failed[id] != "" && heard == (source{}) {
				stuck = append(stuck, id)
			}
			// Another app can link a zone to something else, too.
			return r.failed[id] != "" || heard != source{} && heard.receiver != m.from.receiver && heard.receiver != m.to.receiver
		})
		r.sendHome(context.WithoutCancel(ctx), d.before, stuck)
		alone := !slices.Contains(m.zones, m.lead)
		lost := slices.DeleteFunc(slices.Clone(m.zones), func(id string) bool {
			return w.source(w.zone(id)) == m.to || !alone && slices.Contains(r.late, id)
		})
		if len(lost) == 0 {
			continue
		}
		var next *draft
		if alone || !m.again {
			next = planner(func(c choices) *draft { return planConnect(w, connectTask{zones: m.zones, input: m.to.input}, c) }).unasked()
		}
		if next == nil || len(next.moves) > 0 || !r.has(next.touched()) {
			m.zones = without(m.zones, lost)
			r.sendHome(context.WithoutCancel(ctx), d.before, lost)
			continue
		}
		r.h.log.Info("music of others didn't arrive, looking for another way", "from", m.to.receiver, "to", next.target.receiver, "zones", lost)
		r.expect(next)
		r.h.rememberInputs(ctx, w, next)
		r.late = without(r.late, m.zones)
		if r.run(ctx, next.steps) != nil {
			return false
		}
		r.h.Own(m.to.receiver, false)
		m.to, m.lead, m.again = next.target, next.lead, !alone
		return true
	}
	return false
}

// settled reads the claimed receivers until all zones hear what they should, or for a moment at most. Zones without their
// leader wait for nothing, and neither do those that an earlier look missed.
func (r *runner) settled(ctx context.Context, d *draft) *world {
	h := r.h
	for begin := h.now(); ; {
		h.refresh(context.WithoutCancel(ctx), r.awake(), 0, h.pace.power)
		w := h.snapshot()
		gone := func(id string) bool { return r.failed[id] != "" || r.missed[id] != "" || r.takenIn(w, id) }
		done := true
		for _, m := range append(slices.Clone(r.moves), move{to: d.target, lead: d.lead, zones: d.zones}) {
			done = done && (gone(m.lead) || !slices.ContainsFunc(m.zones, func(id string) bool {
				owner, z := w.zone(id)
				return z != nil && w.source(owner, z) != m.to && !gone(id)
			}))
		}
		if done || h.now().Sub(begin) > h.pace.react || pause(ctx, h.pace.step) != nil {
			return w
		}
	}
}

func (h *House) route(w *world, s source, lead string, zones, late []string) *Route {
	if len(zones) > 0 && !slices.Contains(zones, lead) {
		lead = zones[0] // Somebody took the leader, but others on its receiver go on.
	}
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
