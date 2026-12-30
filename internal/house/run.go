package house

import (
	"context"
	"errors"
	"slices"
	"sync"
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

// input selects an input and checks that it stays. If it isn't quiet, the receiver may go on with what it last played.
func (r *runner) input(ctx context.Context, d *device, key, input string, quiet bool) error {
	mode := ""
	if quiet || input == yxc.InputServer || input == yxc.InputMCLink || input == r.quiet {
		mode = yxc.ModeNoAutoplay // Yamusi sends the music itself, or chooses what to play next.
	}
	var err error
	for range 2 {
		err = r.h.insist(ctx, r.h.pace.react, func() error {
			return r.h.request(ctx, d, func(ctx context.Context, c *yxc.Client) error { return c.SetInput(ctx, key, input, mode) })
		})
		if err != nil {
			return err
		}
		err = r.h.await(ctx, d, key, r.h.pace.react/2, func(z *yxc.ZoneStatus) bool { return z.Input == input })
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
