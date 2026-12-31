package house

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ethanpil/yamusi/internal/musiccast/upnp"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

// runner carries out the steps of one plan. Steps for different receivers run at the same time. If one fails,
// the others go on, and the zones that it was for are left out.
type runner struct {
	*action
	mu sync.Mutex
	// failed says why zones didn't do what they should, by zone ID.
	failed map[string]string
	// missed is the same for zones that did, but still don't hear what they should.
	missed map[string]string
	// late are zones whose link takes longer than anybody wants to wait. They join by themselves.
	late []string
	// quiet is an input that must not begin to play by itself.
	quiet string
	// needs are the zones of which one has to work, or steps that are last aren't done. Without any, they are.
	needs []string
}

func (a *action) runner() *runner {
	return &runner{action: a, failed: map[string]string{}, missed: map[string]string{}}
}

// run returns an error only if a newer action took over or the caller gave up. That can happen only between
// steps, and each of them leaves links in order.
func (r *runner) run(ctx context.Context, steps []step) error {
	// What has begun is completed.
	doing, end := r.h.whole(ctx)
	defer end()

	done := make([]chan struct{}, len(steps))
	var running sync.WaitGroup
	for i, s := range steps {
		done[i] = make(chan struct{})
		running.Go(func() {
			defer close(done[i])
			for j, earlier := range steps[:i] {
				if s.last || overlap(earlier.touches(), s.touches()) {
					<-done[j]
				}
			}
			if ctx.Err() == nil {
				r.step(doing, s)
			}
		})
	}
	running.Wait()
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	return nil
}

func (r *runner) step(ctx context.Context, s step) {
	if s.last && r.lost(r.needs) {
		return // The music stays where it is.
	}
	switch s.kind {
	case stepUnlink:
		r.unlink(ctx, s)
		return
	case stepLink:
		r.link(ctx, s)
		return
	}
	d, err := r.h.find(s.receiver)
	if err != nil {
		return
	}
	switch s.kind {
	case stepPower:
		r.power(ctx, d, s)
	case stepInput:
		for _, key := range r.fine(d, s.zones) {
			if err := r.input(ctx, d, key, s.input, s.quiet); err != nil {
				r.fail(d, key, err, "couldn't change its source")
			}
		}
	case stepParty:
		if s.on && len(r.fine(d, []string{yxc.ZoneMain})) == 0 {
			return // There is nothing to follow.
		}
		if err := r.party(ctx, d, s.on, !s.theirs); err != nil {
			r.h.log.Warn("couldn't change party mode", "receiver", d.id, "on", s.on, "error", err)
		}
	case stepStop:
		if err := r.stopMusic(ctx, d); err != nil {
			r.h.log.Warn("couldn't stop the music", "receiver", d.id, "error", err)
		}
	}
}

// watch looks after the zones that nobody selected, and that an action changes only so that they go on. Somebody can choose
// something else there after a plan was made, and that counts. It is the same for all attempts of the action.
type watch struct {
	// selected are the zones that it doesn't look after.
	selected []string
	// lasts keeps it while others can change the receivers, too.
	lasts bool
	mu    sync.Mutex
	// usual are the inputs that zones can have because of the plans so far, by zone ID. An empty one is for a zone that is off.
	usual map[string][]string
	// theirs are the zones that somebody took, and that no plan has changed since. taken has all that ever were in theirs.
	theirs, taken []string
}

// plays is the input of a zone, or "" if it is off.
func (z *zone) plays() string {
	if !z.on {
		return ""
	}
	return z.input
}

// expect adds what a plan explains. Whoever calls it calls notice with the same world first.
func (a *action) expect(d *draft) {
	a.mu.Lock()
	defer a.mu.Unlock()
	w := d.before.clone()
	if a.usual == nil {
		a.usual = map[string][]string{}
	}
	// Nobody knows for sure with which input a zone wakes.
	unknown := append(w.zoneIDs(func(_ *receiver, z *zone) bool { return !z.on || z.input == "" || z.guessed }), a.selected...)
	planned := d.involved()
	for i := range len(d.steps) + 1 {
		if i > 0 {
			w.apply(d.steps[i-1])
			planned = append(planned, d.steps[i-1].named()...)
		}
		for _, owner := range w.receivers {
			if !a.has([]string{owner.id}) {
				continue // Others can change it at any time.
			}
			for i := range owner.zones {
				z := &owner.zones[i]
				a.usual[z.id] = add(a.usual[z.id], z.plays())
				if owner.inParty(z) { // Receivers report Main's input in party mode.
					unknown = add(unknown, z.id)
				}
			}
		}
	}
	for _, id := range unknown {
		delete(a.usual, id)
	}
	a.theirs = without(a.theirs, planned)
}

// allow is for what yamusi does itself after a problem: a zone gets another input, or is turned off if that is empty.
func (t *watch) allow(id, input string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if usual, watched := t.usual[id]; watched {
		t.usual[id] = add(usual, input)
	}
}

func (t *watch) watches(id string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.usual[id] != nil
}

// takenIn reports whether somebody turned a zone off or chose something there that isn't from a plan. Zones that follow Main
// are taken with it.
func (t *watch) takenIn(w *world, id string) bool {
	owner, z := w.zone(id)
	if z == nil || slices.Contains(t.selected, id) {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.Contains(t.theirs, id) || slices.ContainsFunc([]*zone{z, owner.decides(z)}, func(z *zone) bool {
		usual, watched := t.usual[z.id]
		return watched && !slices.Contains(usual, z.plays())
	})
}

// notice leaves the zones that somebody took out of what goes back later. What they do now is where the next plan begins.
func (a *action) notice(w *world) {
	taken := w.zoneIDs(func(_ *receiver, z *zone) bool { return a.takenIn(w, z.id) })
	a.mu.Lock()
	for _, id := range taken {
		delete(a.usual, id)
	}
	a.theirs, a.taken = union(a.theirs, taken), union(a.taken, taken)
	a.mu.Unlock()
	if a.before.forget(taken) && a.tell != nil {
		a.tell(a.before)
	}
}

// forgive leaves the zones that somebody took out of a list of problems.
func (t *watch) forgive(problems map[string]string) {
	maps.DeleteFunc(problems, func(id, _ string) bool { return slices.Contains(t.theirs, id) })
}

// takenAlready looks at the zones that the steps will change, right before the first one.
func (r *runner) takenAlready(ctx context.Context, steps []step) bool {
	var taken atomic.Bool
	var running sync.WaitGroup
	for _, s := range steps {
		for _, id := range s.named() {
			running.Go(func() {
				if d, key, err := r.h.findZone(id); err == nil && r.takenNow(ctx, d, key) {
					taken.Store(true)
				}
			})
		}
	}
	running.Wait()
	return taken.Load()
}

// takenNow is takenIn after a look at the zone, and at Main if that shows nothing and the zone still follows it.
func (r *runner) takenNow(ctx context.Context, d *device, key string) bool {
	id := d.id + "." + key
	if owner, z := r.h.snapshot().zone(id); z == nil || !r.watches(id) && !r.watches(owner.decides(z).id) {
		return false
	}
	for i, look := range []string{key, yxc.ZoneMain} {
		if owner, z := r.h.snapshot().zone(id); z == nil || i > 0 && owner.decides(z) == z || r.h.look(ctx, d, look) != nil {
			return false
		}
		if r.takenIn(r.h.snapshot(), id) {
			r.h.log.Info("somebody chose something else in a zone", "receiver", d.id, "zone", key)
			return true
		}
	}
	return false
}

// fine returns the zones without problems so far.
func (r *runner) fine(d *device, keys []string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(keys), func(key string) bool { return r.failed[d.id+"."+key] != "" })
}

// lost reports whether all of the zones have problems.
func (r *runner) lost(zones []string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(zones) > 0 && !slices.ContainsFunc(zones, func(id string) bool { return r.failed[id] == "" })
}

// fail notes a problem. The text follows the zone's name.
func (r *runner) fail(d *device, key string, err error, text string) {
	r.h.log.Warn("a zone "+text, "receiver", d.id, "zone", key, "error", err)
	if errors.Is(err, yxc.ErrUnreachable) {
		text = "doesn't answer"
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.failed[d.id+"."+key] = text
}

// errNotDone means that a receiver accepted a request, but didn't do it in time.
var errNotDone = errors.New("the receiver accepted this, but didn't do it")

// errNoWay means that music can't go on in a zone.
var errNoWay = errors.New("there is no receiver from which it can go on")

// insist repeats a request while the receiver says that it is busy, or once if it didn't answer.
func (h *House) insist(ctx context.Context, limit time.Duration, send func() error) error {
	begin, unanswered := h.now(), 0
	for {
		err := send()
		passed := h.now().Sub(begin)
		switch code := yxc.ErrorCode(err); {
		case err == nil:
			return nil
		case errors.Is(err, yxc.ErrUnreachable) && unanswered == 0:
			unanswered++
		case (code == yxc.CodeLinking || code == yxc.CodeUnlinking) && passed < h.pace.link:
			// It can't be canceled, only waited for.
		case code.Temporary() && passed < limit:
		default:
			return err
		}
		if paused := pause(ctx, h.pace.step); paused != nil {
			return paused
		}
	}
}

// await looks at a zone until ok accepts its state.
func (h *House) await(ctx context.Context, d *device, key string, limit time.Duration, ok func(*yxc.ZoneStatus) bool) error {
	for begin := h.now(); ; {
		err := h.look(ctx, d, key)
		h.mu.Lock()
		status := d.live.zones[key].status
		h.mu.Unlock()
		if err == nil && status != nil && ok(status) {
			return nil
		}
		if h.now().Sub(begin) >= limit {
			if err != nil {
				return err
			}
			return errNotDone
		}
		if err := pause(ctx, h.pace.step); err != nil {
			return err
		}
	}
}

func (r *runner) power(ctx context.Context, d *device, s step) {
	limit, text := r.h.pace.react, "didn't turn off"
	if s.on {
		limit, text = r.h.pace.power, "didn't turn on"
	}
	keys := slices.DeleteFunc(r.fine(d, s.zones), func(key string) bool { return !s.on && r.takenNow(ctx, d, key) })
	for _, key := range keys {
		if err := r.h.setPower(ctx, d, key, s.on); err != nil {
			r.fail(d, key, err, text)
		}
	}
	for _, key := range r.fine(d, keys) {
		err := r.h.await(ctx, d, key, limit, func(z *yxc.ZoneStatus) bool { return z.IsOn() == s.on })
		if err != nil {
			r.fail(d, key, err, text)
		}
	}
}

func (h *House) setPower(ctx context.Context, d *device, key string, on bool) error {
	return h.insist(ctx, h.pace.react, func() error {
		return h.request(ctx, d, func(ctx context.Context, c *yxc.Client) error { return c.SetPower(ctx, key, on) })
	})
}

// input selects an input and checks that it stays, unless somebody chose something else in a zone that nobody selected. If
// it isn't quiet, the receiver may go on with what it last played.
func (r *runner) input(ctx context.Context, d *device, key, input string, quiet bool) error {
	mode := ""
	if quiet || input == yxc.InputServer || input == yxc.InputMCLink || input == r.quiet {
		mode = yxc.ModeNoAutoplay // Yamusi sends the music itself, or chooses what to play next.
	}
	var err error
	for range 2 {
		taken := false
		err = r.h.insist(ctx, r.h.pace.react, func() error {
			if taken = r.takenNow(ctx, d, key); taken { // Also before it tries again, which can be much later.
				return nil
			}
			return r.h.request(ctx, d, func(ctx context.Context, c *yxc.Client) error { return c.SetInput(ctx, key, input, mode) })
		})
		if err != nil || taken {
			return err
		}
		err = r.h.await(ctx, d, key, r.h.pace.react/2, func(z *yxc.ZoneStatus) bool {
			return z.Input == input || r.takenIn(r.h.snapshot(), d.id+"."+key)
		})
		if !errors.Is(err, errNotDone) {
			return err
		}
	}
	return err
}

func (r *runner) party(ctx context.Context, d *device, on, ours bool) error {
	r.h.remember(ctx, func(m *memory) {
		m.Party = remove(m.Party, d.id)
		if on && ours {
			m.Party = add(m.Party, d.id)
		}
	})
	err := r.h.insist(ctx, r.h.pace.react, func() error {
		return r.h.request(ctx, d, func(ctx context.Context, c *yxc.Client) error { return c.SetPartyMode(ctx, on) })
	})
	if err != nil {
		return err
	}
	for begin := r.h.now(); ; {
		funcs, err := ask(ctx, r.h, d, (*yxc.Client).GetFuncStatus)
		if err == nil && partyOn(funcs) == on {
			break
		}
		if r.h.now().Sub(begin) > r.h.pace.react {
			return errors.Join(errNotDone, err)
		}
		if err := pause(ctx, r.h.pace.step); err != nil {
			return err
		}
	}
	// The power and inputs of several zones may be different now.
	return r.h.read(ctx, d)
}

// stopMusic stops the network player, whoever started it.
func (r *runner) stopMusic(ctx context.Context, d *device) error {
	r.h.mu.Lock()
	play := d.live.play
	r.h.mu.Unlock()
	if play != nil && play.Input == yxc.InputServer {
		err := r.h.push(ctx, d, func(ctx context.Context, t *upnp.Transport) error { return t.Stop(ctx) })
		if err != nil {
			r.h.log.Debug("a receiver didn't take the usual way to stop", "receiver", d.id, "error", err)
		}
	}
	for begin := r.h.now(); ; {
		play, err := ask(ctx, r.h, d, (*yxc.Client).GetPlayInfo)
		if err != nil {
			return err
		}
		if play.Playback == yxc.PlaybackStop {
			return nil
		}
		if r.h.now().Sub(begin) > r.h.pace.react {
			return errNotDone
		}
		err = r.h.request(ctx, d, func(ctx context.Context, c *yxc.Client) error { return c.SetPlayback(ctx, yxc.PlaybackStop) })
		if err != nil && yxc.ErrorCode(err) == 0 {
			return err
		}
		if err := pause(ctx, r.h.pace.step); err != nil {
			return err
		}
	}
}
