package house

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

// ErrSuperseded means that a newer action for the same zones took over. What the newer one asked for is what
// happens, so there is nothing to report to people.
var ErrSuperseded = errors.New("a newer action took over")

// action is one change of power, inputs, or links. It claims the receivers that it changes, so that others
// wait for it. A newer action for all of the same zones ends an older one.
type action struct {
	h      *House
	zones  []string
	ctx    context.Context
	cancel context.CancelCauseFunc
	stop   func() bool
	// hurry is closed when a newer action needs some of the zones. It ends only the wait for links.
	hurry func()
	rush  chan struct{}
	// claimed is sorted, so that two actions never wait for each other.
	claimed []*device
	// silent are the claimed receivers that gave no answer in time. The action goes on without them.
	silent []string
	// ours says that the music is yamusi's. Otherwise, it only lets more zones hear what another app plays.
	ours bool
	// exact lets it look at the receivers again even if they answered a moment ago.
	exact bool
	*watch
	// moves is the music of others that went on from another receiver in the attempts so far.
	moves []move
	// before is what the zones that were part of this did before, without what somebody took. tell gets it when it changes.
	before Saved
	tell   func(Saved)
}

// awake returns the claimed receivers that answer.
func (a *action) awake() []*device {
	return slices.DeleteFunc(slices.Clone(a.claimed), func(d *device) bool { return slices.Contains(a.silent, d.id) })
}

// begin ends older actions for the same zones, unless the new one is polite.
func (h *House) begin(ctx context.Context, zones []string, polite bool) *action {
	a := &action{h: h, zones: zones, rush: make(chan struct{}), watch: &watch{}}
	a.hurry = sync.OnceFunc(func() { close(a.rush) })
	a.ctx, a.cancel = context.WithCancelCause(ctx)
	a.stop = context.AfterFunc(h.base, func() { a.cancel(context.Canceled) }) //nolint:contextcheck // Run ends it, too.
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.gate.phase != phaseOpen || h.gate.held {
		a.cancel(ErrTesting) // survey returns it.
		return a
	}
	for other := range h.actions {
		if overlap(other.zones, zones) {
			other.hurry()
		}
		if !polite && len(without(other.zones, zones)) == 0 {
			other.cancel(ErrSuperseded)
		}
	}
	h.actions[a] = struct{}{}
	return a
}

// Hurry ends the wait for links in actions that change some of the zones. The links are still made. A caller that waits
// for its turn before it starts an action uses it. Otherwise, the action itself does this.
func (h *House) Hurry(zoneIDs []string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for a := range h.actions {
		if overlap(a.zones, zoneIDs) {
			a.hurry()
		}
	}
}

// steady makes sure that an action completes once it has begun to change receivers so that zones that nobody selected
// go on. Halfway, those can be silent or off.
func (a *action) steady() (stop func()) {
	a.ctx, stop = a.h.whole(a.ctx)
	return stop
}

func (a *action) finish() {
	a.letGo()
	a.stop()
	a.cancel(nil)
	a.h.mu.Lock()
	delete(a.h.actions, a)
	a.h.mu.Unlock()
}

func (a *action) letGo() {
	a.h.mu.Lock()
	for _, d := range a.claimed {
		d.busy = false
	}
	a.h.mu.Unlock()
	for _, d := range a.claimed {
		d.claim.release()
	}
	if len(a.claimed) > 0 {
		a.claimed = nil
		a.h.changed()
	}
}

// claim gets hold of more receivers. It has to let go of the others for a moment to keep the order, and
// returns true if that happened, because then what is known about them may be out of date.
func (a *action) claim(ids []string) (grew bool, err error) {
	var want []*device
	a.h.mu.Lock()
	for _, d := range a.h.devices {
		if slices.Contains(ids, d.id) || slices.Contains(a.claimed, d) {
			want = append(want, d)
		}
	}
	a.h.mu.Unlock()
	if len(want) == len(a.claimed) {
		return false, nil
	}
	a.notice(a.h.snapshot())
	a.letGo()
	if !a.lasts {
		a.usual = nil // From now on, a change can also come from another action.
	}
	slices.SortFunc(want, func(x, y *device) int { return cmp.Compare(x.id, y.id) })
	for _, d := range want {
		if err := d.claim.take(a.ctx); err != nil {
			return false, err
		}
		a.claimed = append(a.claimed, d)
	}
	a.h.mu.Lock()
	for _, d := range want {
		d.busy = true
	}
	a.h.mu.Unlock()
	return true, nil
}

// has reports whether an action has claimed all of the receivers.
func (a *action) has(ids []string) bool {
	return !slices.ContainsFunc(ids, func(id string) bool {
		return !slices.ContainsFunc(a.claimed, func(d *device) bool { return d.id == id })
	})
}

// survey claims the receivers of the zones, with all that are linked to them, and returns a current picture.
func (a *action) survey(zones []string) (*world, error) {
	var ids []string
	w := a.h.snapshot()
	for _, r := range w.receivers {
		if slices.ContainsFunc(r.zones, func(z zone) bool { return slices.Contains(zones, z.id) }) {
			ids = append(ids, r.id)
		}
	}
	for {
		if a.ctx.Err() != nil {
			return nil, context.Cause(a.ctx)
		}
		ids = w.withPartners(ids)
		if _, err := a.claim(ids); err != nil {
			return nil, err
		}
		// A newer action must not cut a request off, because the receiver still works on it.
		age := a.h.pace.fresh
		if a.exact {
			age = 0
		}
		a.silent = a.h.refresh(context.WithoutCancel(a.ctx), a.claimed, age, a.h.pace.look)
		if a.ctx.Err() != nil {
			return nil, context.Cause(a.ctx)
		}
		w = a.h.snapshot()
		for _, id := range a.silent {
			// It may only be busy, but this action can't wait for it.
			if r := w.receiver(id); r != nil {
				r.busy, r.online = r.online, false
			}
		}
		if len(w.withPartners(ids)) == len(ids) {
			return w, nil
		}
	}
}

// sleepAgain turns off the zones that an action woke, but left with their old input, because it was canceled in between.
// Nobody wants to hear that, such as the TV. before is how everything was, and input what the action was about to select.
func (a *action) sleepAgain(ctx context.Context, before *world, input string) {
	w := a.h.snapshot()
	for _, d := range a.awake() {
		r, old := w.receiver(d.id), before.receiver(d.id)
		if r == nil || old == nil {
			continue
		}
		for i := range r.zones {
			z := &r.zones[i]
			was := old.zone(z.key)
			if was == nil || was.on || !z.on || r.follows(z) || z.input != was.input || z.input == input {
				continue
			}
			if err := a.h.setPower(ctx, d, z.key, false); err != nil {
				a.h.log.Warn("couldn't turn a zone off again", "receiver", d.id, "zone", z.key, "error", err)
			}
		}
	}
	a.h.refresh(ctx, a.awake(), 0, a.h.pace.look)
}

// withPartners adds the receivers that are linked with the given ones.
func (w *world) withPartners(ids []string) []string {
	ids = slices.Clone(ids)
	for i := 0; i < len(ids); i++ {
		r := w.receiver(ids[i])
		if r == nil {
			continue
		}
		if leader, _ := w.leader(r); leader != nil {
			ids = add(ids, leader.id)
		}
		for _, ip := range r.link.clients {
			if c := w.at(ip); c != nil {
				ids = add(ids, c.id)
			}
		}
	}
	return ids
}

// Refresh reads a receiver and those linked with it, unless that was a moment ago. Whoever asks people about zones that
// hear the same needs it: somebody can have used a remote control, and the event about that can be lost.
func (h *House) Refresh(ctx context.Context, receiverID string) {
	d, err := h.find(receiverID)
	if err != nil {
		return
	}
	h.refresh(ctx, []*device{d}, h.pace.fresh, h.pace.look)
	var partners []*device
	for _, id := range h.snapshot().withPartners([]string{receiverID}) {
		if partner, err := h.find(id); err == nil && partner != d {
			partners = append(partners, partner)
		}
	}
	h.refresh(ctx, partners, h.pace.fresh, h.pace.look)
}

// LookAgain reads the receivers of zones now. Whoever puts zones back needs it, or would undo what somebody did with the
// remote a moment ago: events come late, and can be lost.
func (h *House) LookAgain(ctx context.Context, zoneIDs []string) {
	var devices []*device
	h.mu.Lock()
	for _, d := range h.devices {
		if slices.ContainsFunc(zoneIDs, func(id string) bool { return strings.HasPrefix(id, d.id+".") }) {
			devices = append(devices, d)
		}
	}
	h.mu.Unlock()
	h.refresh(context.WithoutCancel(ctx), devices, 0, h.pace.look)
}

// refresh reads receivers whose state is older than the given age. It doesn't wait longer than limit for one that is
// slow: what is known about it has to do then, and its answer comes later. It returns the ones that gave no answer at all.
func (h *House) refresh(ctx context.Context, devices []*device, age, limit time.Duration) (silent []string) {
	limited, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	begin := h.now()
	var reads sync.WaitGroup
	var asked []*device
	for _, d := range devices {
		h.mu.Lock()
		due := d.online && d.features != nil && (h.now().Sub(d.polled) > age || age == 0)
		h.mu.Unlock()
		if !due {
			continue
		}
		asked = append(asked, d)
		reads.Go(func() {
			err := h.read(limited, d)
			if errors.Is(err, yxc.ErrUnreachable) {
				// Once more, because a second failure tells whether it is gone.
				err = h.read(limited, d)
			}
			if err != nil && ctx.Err() == nil && h.base.Err() == nil {
				h.log.Debug("couldn't read a receiver around a change", "receiver", d.id, "error", err)
				signal(d.kick)
			}
		})
	}
	done := make(chan struct{})
	go func() {
		reads.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-limited.Done():
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, d := range asked {
		if d.lastAnswer.Before(begin) {
			silent = append(silent, d.id)
		}
	}
	return silent
}
