package house

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/upnp"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

// ErrNotStarted means that the receiver accepted music, but doesn't play it.
var ErrNotStarted = errors.New("the receiver accepted the music, but doesn't play it")

// Player is the network player of one receiver. All zones that hear it get the same. Its requests wait for their
// turn like all others. It checks no conflicts: whoever uses it knows whose music plays.
type Player struct {
	h *House
	d *device
}

// Player returns the network player of a receiver, or store.ErrNotFound.
func (h *House) Player(receiverID string) (*Player, error) {
	d, err := h.find(receiverID)
	if err != nil {
		return nil, err
	}
	return &Player{h, d}, nil
}

// maxStarts is how often Start tries.
const maxStarts = 3

// Start replaces what the player plays. It returns once the receiver loads or plays the music, and asks again if the
// receiver ignores it, which happens after standby. The zones must be ready: see House.Connect. If caller ends, it stops
// between two requests. A request that is canceled halfway would overlap with the next one.
func (p *Player) Start(caller context.Context, m upnp.Media) error {
	ctx, cancel := context.WithCancel(context.WithoutCancel(caller))
	defer cancel()
	defer context.AfterFunc(p.h.base, cancel)() //nolint:contextcheck // Only the end of Run ends a request.
	p.h.mu.Lock()
	p.d.live.playError = ""
	p.h.mu.Unlock()
	if err := p.Stop(ctx); err != nil && !isAction(err) {
		return err // Nothing to stop is fine.
	}
	set := func() error {
		return p.push(ctx, func(ctx context.Context, t *upnp.Transport) error { return t.SetURI(ctx, m) })
	}
	if caller.Err() != nil {
		return context.Cause(caller)
	}
	if err := set(); err != nil {
		// Some receivers need a moment after a change of the input.
		if pause(caller, p.h.pace.step) != nil || !isAction(err) {
			return err
		}
		if err := set(); err != nil {
			return err
		}
	}
	var refused error
	for range maxStarts {
		if caller.Err() != nil {
			return context.Cause(caller)
		}
		refused = p.Play(ctx)
		if refused != nil && !isAction(refused) && !errors.Is(refused, yxc.ErrUnreachable) {
			return refused
		}
		started, err := p.awaitStart(caller, ctx, m.URL)
		if started || err != nil {
			if started {
				p.h.Own(p.d.id, true)
			}
			signal(p.d.kick)
			return err
		}
	}
	return errors.Join(ErrNotStarted, refused)
}

// awaitStart watches for a moment whether the music begins. The caller can end the wait, but not a request.
func (p *Player) awaitStart(caller, ctx context.Context, url string) (bool, error) {
	for begin := p.h.now(); p.h.now().Sub(begin) < p.h.pace.react/2; {
		seen, err := p.Look(ctx)
		if caller.Err() != nil {
			return false, context.Cause(caller)
		}
		if err == nil && (seen.URL == url || seen.URL == "") &&
			(seen.Transport == upnp.StatePlaying || seen.Transport == upnp.StateTransitioning) {
			return true, nil
		}
		if err == nil && seen.State == model.StateStopped && seen.Error != "" {
			return false, fmt.Errorf("%w: %s", ErrNotStarted, seen.Error)
		}
		if err == nil && !seen.Changing && (seen.Input != yxc.InputServer || len(seen.ZoneIDs) == 0) {
			return false, fmt.Errorf("%w: nobody listens anymore", ErrNotStarted)
		}
		if err := pause(caller, p.h.pace.step); err != nil {
			return false, err
		}
	}
	return false, nil
}

func isAction(err error) bool {
	_, ok := errors.AsType[*upnp.ActionError](err)
	return ok
}

func (p *Player) push(ctx context.Context, send func(context.Context, *upnp.Transport) error) error {
	return p.h.push(ctx, p.d, send)
}

// Play starts what was sent, or goes on after a pause.
func (p *Player) Play(ctx context.Context) error {
	return p.push(ctx, func(ctx context.Context, t *upnp.Transport) error { return t.Play(ctx) })
}

// Stop stops music that was sent.
func (p *Player) Stop(ctx context.Context) error {
	return p.push(ctx, func(ctx context.Context, t *upnp.Transport) error { return t.Stop(ctx) })
}

// Pause pauses music that was sent. Receivers can refuse it. Stop, and a new Start at the position, always works.
func (p *Player) Pause(ctx context.Context) error {
	return p.push(ctx, func(ctx context.Context, t *upnp.Transport) error { return t.Pause(ctx) })
}

// Seek goes to a position in music that was sent. Receivers can ignore it, so check where they go on.
func (p *Player) Seek(ctx context.Context, position time.Duration) error {
	return p.push(ctx, func(ctx context.Context, t *upnp.Transport) error { return t.Seek(ctx, position) })
}

// SetNext gives the receiver what to play after the current music without a gap. Receivers can drop it.
func (p *Player) SetNext(ctx context.Context, m upnp.Media) error {
	return p.push(ctx, func(ctx context.Context, t *upnp.Transport) error { return t.SetNextURI(ctx, m) })
}

// ClearNext makes the receiver stop after the current music.
func (p *Player) ClearNext(ctx context.Context) error {
	return p.push(ctx, func(ctx context.Context, t *upnp.Transport) error { return t.ClearNextURI(ctx) })
}

// Press sends a key such as yxc.PlaybackNext to whatever plays, for sources that yamusi doesn't own.
func (p *Player) Press(ctx context.Context, key string) error {
	err := p.h.request(ctx, p.d, func(ctx context.Context, c *yxc.Client) error { return c.SetPlayback(ctx, key) })
	return p.pressed(err)
}

// pressed looks at the player soon after a key was sent, or explains why it wasn't.
func (p *Player) pressed(err error) error {
	if yxc.ErrorCode(err) != 0 {
		return invalid("this source doesn't allow that now")
	}
	p.h.mu.Lock()
	p.d.due.play = true
	p.h.mu.Unlock()
	signal(p.d.kick)
	return err
}

// NextMode goes to the next shuffle mode of a source that yamusi doesn't own, or to its next repeat mode.
func (p *Player) NextMode(ctx context.Context, shuffle bool) error {
	toggle := (*yxc.Client).ToggleRepeat
	if shuffle {
		toggle = (*yxc.Client).ToggleShuffle
	}
	err := p.h.request(ctx, p.d, func(ctx context.Context, c *yxc.Client) error { return toggle(c, ctx) })
	return p.pressed(err)
}

// Look asks the receiver what it plays now. The live state learns it, too.
func (p *Player) Look(ctx context.Context) (Observation, error) {
	var seen live
	if err := p.h.readPlayer(ctx, p.d, &seen, true); err != nil {
		return Observation{}, err
	}
	p.h.keepPlayer(p.d, seen)
	return p.Last(), nil
}

// Last returns what is known without asking.
func (p *Player) Last() Observation {
	p.h.mu.Lock()
	defer p.h.mu.Unlock()
	return p.h.observe(p.d, p.h.world())
}

// Observation is what a receiver's network player does, and who hears it.
type Observation struct {
	ReceiverID string
	// Online is false while the receiver doesn't answer. The rest is then what was known last.
	Online bool
	// Changing is true while an action of the house changes the receiver. What an observation shows in the
	// meantime isn't somebody else's doing. Another one follows when the action is done.
	Changing bool
	// Input is what the network player is on.
	Input string
	State model.PlayState
	// Transport is the state of music that was sent, and URL its address. They are empty if nobody listens to the
	// server input, or if the receiver doesn't tell.
	Transport upnp.TransportState
	URL       string
	// Position is nil if the receiver doesn't know it. It counts from where the address starts.
	Position *time.Duration
	Duration time.Duration
	// At is when the receiver said this.
	At time.Time
	// Error is why it couldn't play, as a sentence, until it plays again.
	Error string
	// ZoneIDs are the zones on this player, in all receivers, even while it is stopped.
	ZoneIDs []string
}

// observe is called with mu held.
func (h *House) observe(d *device, w *world) Observation {
	o := Observation{
		ReceiverID: d.id, Online: d.online, Changing: d.busy, State: model.StateStopped,
		Transport: d.live.media.state, URL: d.live.media.uri, Position: d.live.media.position, Duration: d.live.media.duration,
		At: d.live.playAt, Error: model.Sentence(d.live.playError), ZoneIDs: []string{},
	}
	if r := w.receiver(d.id); r != nil {
		o.Input = r.player
		s := source{r.id, r.player}
		o.ZoneIDs = append(o.ZoneIDs, w.zoneIDs(func(r *receiver, z *zone) bool { return w.source(r, z) == s })...)
	}
	if play := d.live.play; play != nil && play.Input == o.Input {
		o.State = playState(play.Playback)
		if at, ok := play.Position(); ok && o.Position == nil {
			o.Position = &at
		}
		if length, ok := play.Duration(); ok && o.Duration == 0 {
			o.Duration = length
		}
	}
	if o.Transport == upnp.StateTransitioning && o.State != model.StateStopped {
		o.State = model.StateLoading
	}
	return o
}

// Why says in a few words what a zone does instead of playing along, for model.Resumable.Reason. It is empty if the
// zone still hears the receiver's network player.
func (h *House) Why(zoneID, receiverID string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	w := h.world()
	r, z := w.zone(zoneID)
	if z == nil {
		return "Zone removed"
	}
	name := namer{w}.name(zoneID)
	s := w.source(r, z)
	switch {
	case !r.online:
		return name + " doesn't answer"
	case !z.on:
		return name + " was turned off"
	case s == source{}:
		return name + " left the group"
	}
	if s.receiver == receiverID && w.receiver(receiverID).player == s.input {
		return ""
	}
	for _, d := range h.devices {
		if d.id == s.receiver {
			return name + " switched to " + model.Isolated(d.inputName(s.input))
		}
	}
	return ""
}

// ZoneName names a zone so that it can't be mistaken for one of another receiver, such as "Main (Den)".
func (h *House) ZoneName(zoneID string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return namer{h.world()}.name(zoneID)
}

// watcher is a mailbox that holds the latest observation of each receiver.
type watcher struct {
	wake chan struct{}
	// The rest is guarded by House.mu.
	last    map[string]Observation
	waiting []string
}

// Watch reports what the network players do, first as it is now and then each time something changes, until ctx ends
// and the channel closes. That a position moved on is no change. A reader that is slow gets only the latest
// observation of each receiver, and holds up nobody.
func (h *House) Watch(ctx context.Context) <-chan Observation {
	w := &watcher{wake: make(chan struct{}, 1), last: map[string]Observation{}}
	h.mu.Lock()
	h.watchers[w] = struct{}{}
	h.mu.Unlock()
	h.notifyWatchers()
	out := make(chan Observation)
	go func() {
		defer close(out)
		defer func() {
			h.mu.Lock()
			delete(h.watchers, w)
			h.mu.Unlock()
		}()
		for {
			select {
			case <-ctx.Done():
				return
			case <-w.wake:
			}
			for {
				h.mu.Lock()
				if len(w.waiting) == 0 {
					h.mu.Unlock()
					break
				}
				next := w.last[w.waiting[0]]
				w.waiting = w.waiting[1:]
				h.mu.Unlock()
				select {
				case <-ctx.Done():
					return
				case out <- next:
				}
			}
		}
	}()
	return out
}

func (h *House) notifyWatchers() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.watchers) == 0 {
		return
	}
	world := h.world()
	for _, d := range h.devices {
		o := h.observe(d, world)
		for w := range h.watchers {
			if last, known := w.last[d.id]; known && last.like(o) {
				continue
			}
			w.last[d.id] = o
			w.waiting = add(w.waiting, d.id)
			signal(w.wake)
		}
	}
}

// like reports whether two observations differ only by the time that passed.
func (o Observation) like(n Observation) bool {
	if (o.Position == nil) != (n.Position == nil) {
		return false
	}
	if o.Position != nil {
		moved := *n.Position - *o.Position
		if o.State == model.StatePlaying {
			moved -= n.At.Sub(o.At)
		}
		if moved.Abs() > playDrift {
			return false
		}
	}
	return o.Online == n.Online && o.Changing == n.Changing && o.Input == n.Input && o.State == n.State &&
		o.Transport == n.Transport && o.URL == n.URL && o.Duration == n.Duration && o.Error == n.Error &&
		len(o.ZoneIDs) == len(n.ZoneIDs) && len(without(o.ZoneIDs, n.ZoneIDs)) == 0
}
