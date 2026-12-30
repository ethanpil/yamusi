package house

import (
	"context"
	"errors"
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
	// usual are the inputs that zones can have before and during the plan, by zone ID. See watch.
	usual map[string][]string
}

func (a *action) runner() *runner {
	return &runner{action: a, failed: map[string]string{}, missed: map[string]string{}}
}

// run returns an error only if a newer action took over or the caller gave up. That can happen only between
// steps, and each of them leaves links in order.
func (r *runner) run(ctx context.Context, steps []step) error {
	// What has begun is completed.
	doing, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()
	defer context.AfterFunc(r.h.base, cancel)() //nolint:contextcheck // Only the end of Run ends what has begun.

	done := make([]chan struct{}, len(steps))
	var running sync.WaitGroup
	for i, s := range steps {
		done[i] = make(chan struct{})
		running.Go(func() {
			defer close(done[i])
			for j, earlier := range steps[:i] {
				if overlap(earlier.touches(), s.touches()) {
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

// watch looks after the zones that nobody selected, and that the plan changes only so that they go on. Somebody can choose
// something else there after the plan was made, and that counts.
func (r *runner) watch(d *draft, selected []string) {
	r.usual = map[string][]string{}
	w := d.before.clone()
	unknown := w.zoneIDs(func(_ *receiver, z *zone) bool { return z.input == "" || z.guessed })
	note := func() {
		for _, owner := range w.receivers {
			for i := range owner.zones {
				z := &owner.zones[i]
				r.usual[z.id] = add(r.usual[z.id], z.input)
				if !z.on || owner.inParty(z) { // Receivers report Main's input in party mode.
					unknown = add(unknown, z.id)
				}
			}
		}
	}
	note()
	for _, s := range d.steps {
		w.apply(s)
		note()
	}
	for _, id := range union(selected, unknown) {
		delete(r.usual, id)
	}
}

// taken reports whether somebody turned a zone off or chose something else there that isn't from the plan.
func (r *runner) taken(id string, on bool, input string) bool {
	usual, watched := r.usual[id]
	return watched && !(on && slices.Contains(usual, input))
}

func (r *runner) takenIn(w *world, id string) bool {
	_, z := w.zone(id)
	return z != nil && r.taken(id, z.on, z.input)
}

// takenZones lists the zones where that happened. What yamusi did itself after a problem doesn't count.
func (r *runner) takenZones(w *world) []string {
	return w.zoneIDs(func(_ *receiver, z *zone) bool { return r.failed[z.id] == "" && r.taken(z.id, z.on, z.input) })
}

// takenAlready looks at the zones that the steps will change, right before the first one.
func (r *runner) takenAlready(ctx context.Context, steps []step) bool {
	zones := map[string][]string{}
	for _, s := range steps {
		if s.kind == stepInput || s.kind == stepLink {
			zones[s.receiver] = union(zones[s.receiver], s.zones)
		}
		for _, j := range s.joins {
			zones[j.receiver] = union(zones[j.receiver], j.zones)
		}
	}
	var taken atomic.Bool
	var running sync.WaitGroup
	for id, keys := range zones {
		if d, err := r.h.find(id); err == nil {
			running.Go(func() {
				if slices.ContainsFunc(keys, func(key string) bool { return r.takenNow(ctx, d, key) }) {
					taken.Store(true)
				}
			})
		}
	}
	running.Wait()
	return taken.Load()
}

// takenNow is taken after a look at the zone.
func (r *runner) takenNow(ctx context.Context, d *device, key string) bool {
	id := d.id + "." + key
	if _, watched := r.usual[id]; !watched || r.h.look(ctx, d, key) != nil || !r.takenIn(r.h.snapshot(), id) {
		return false
	}
	r.h.log.Info("somebody chose something else in a zone", "receiver", d.id, "zone", key)
	return true
}

// fine returns the zones without problems so far.
func (r *runner) fine(d *device, keys []string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(keys), func(key string) bool { return r.failed[d.id+"."+key] != "" })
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
	limit := r.h.pace.react
	if s.on {
		limit = r.h.pace.power
	}
	text := "didn't turn off"
	if s.on {
		text = "didn't turn on"
	}
	keys := r.fine(d, s.zones)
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
		if r.takenNow(ctx, d, key) {
			return nil
		}
		err = r.h.insist(ctx, r.h.pace.react, func() error {
			return r.h.request(ctx, d, func(ctx context.Context, c *yxc.Client) error { return c.SetInput(ctx, key, input, mode) })
		})
		if err != nil {
			return err
		}
		err = r.h.await(ctx, d, key, r.h.pace.react/2, func(z *yxc.ZoneStatus) bool {
			return z.Input == input || r.taken(d.id+"."+key, z.IsOn(), z.Input)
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
