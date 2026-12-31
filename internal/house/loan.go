package house

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

// ErrTesting means that a receiver test has the receivers now, so nothing else may use them.
var ErrTesting = errors.New("a receiver test is running")

const (
	// lendWait is how long Lend waits for actions, and lendRequests for the last requests after that.
	lendWait, lendRequests = 30 * time.Second, 20 * time.Second
	// returnWait limits the look at all receivers after a test.
	returnWait = 10 * time.Second
	lendStep   = 20 * time.Millisecond
)

// phase says who may use the receivers.
type phase int

const (
	phaseOpen phase = iota
	// phaseClosing lets what began earlier finish, and refuses the rest.
	phaseClosing
	// phaseLent refuses every request. The live state stays as it was before. Otherwise, what the test does would end sleep
	// timers, and the house would forget what zones go back to.
	phaseLent
	// phaseReading lets the house read everything before others may use the receivers again.
	phaseReading
)

// gate keeps the house away from the receivers during a test. House.mu guards it.
type gate struct {
	phase phase
	// opened is a channel that ends when the gate opens again, and closed one that ends when it begins to close.
	opened, closed chan struct{}
	// jobs counts what needs several requests, except actions, and requests what is on its way.
	jobs, requests int
	loan           *Loan
	// held refuses commands, but lets the house look for receivers.
	held bool
}

func newGate() gate { return gate{closed: make(chan struct{})} }

// Hold is for the start of the program, before Run, if a test was cut off. Until release, commands get ErrTesting, but the
// house finds its receivers. Lend works only after that.
func (h *House) Hold() (release func()) {
	set := func(held bool) {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.gate.held = held
	}
	set(true)
	return func() { set(false) }
}

// command is job for what people ask.
func (h *House) command() (done func(), err error) {
	h.mu.Lock()
	held := h.gate.held
	h.mu.Unlock()
	if held {
		return nil, ErrTesting
	}
	return h.job()
}

// Loan are the receivers in the hands of a test.
type Loan struct {
	h      *House
	since  time.Time
	giving sync.Once

	mu     sync.Mutex // It is held during the call, so that none is left after detaching.
	handle func(netip.Addr, *yxc.Event)
}

// Lend keeps yamusi away from all receivers until Loan.Return. It waits for changes that are going on.
func (h *House) Lend(ctx context.Context) (*Loan, error) {
	h.mu.Lock()
	if h.gate.phase != phaseOpen {
		h.mu.Unlock()
		return nil, ErrTesting
	}
	h.gate.phase, h.gate.opened = phaseClosing, make(chan struct{})
	close(h.gate.closed)
	h.mu.Unlock()

	l := &Loan{h: h, since: h.now()}
	err := h.awaitQuiet(ctx, lendWait, func() bool { return len(h.actions)+h.gate.jobs == 0 && !h.changesVolume() })
	if err == nil {
		h.mu.Lock()
		h.gate.phase, h.gate.loan = phaseLent, l
		h.mu.Unlock()
		err = h.awaitQuiet(ctx, lendRequests, func() bool { return h.gate.requests == 0 })
	}
	if err != nil {
		h.open()
		return nil, err
	}
	return l, nil
}

// awaitQuiet waits until quiet is true. It calls quiet with mu held.
func (h *House) awaitQuiet(ctx context.Context, limit time.Duration, quiet func() bool) error {
	for begin := time.Now(); ; {
		h.mu.Lock()
		done := quiet()
		h.mu.Unlock()
		if done {
			return ctx.Err()
		}
		if time.Since(begin) > limit {
			return invalid("zones are still changing. Try again in a minute")
		}
		if err := pause(ctx, lendStep); err != nil {
			return err
		}
	}
}

// changesVolume is called with mu held.
func (h *House) changesVolume() bool {
	for _, d := range h.devices {
		for _, z := range d.live.zones {
			if z.wanted != nil {
				return true
			}
		}
	}
	return false
}

// open lets everybody use the receivers again.
func (h *House) open() {
	h.mu.Lock()
	h.gate.phase, h.gate.loan, h.gate.closed = phaseOpen, nil, make(chan struct{})
	close(h.gate.opened)
	for _, d := range h.devices {
		d.due.all = true
		signal(d.kick)
	}
	h.mu.Unlock()
	signal(h.sleepers)
	h.changed()
}

// Port is where receivers send events to, or 0.
func (l *Loan) Port() int {
	if l.h.options.Events == nil {
		return 0
	}
	return l.h.options.Events.Port()
}

// Attach passes the events of receivers to handle until detach returns.
func (l *Loan) Attach(handle func(netip.Addr, *yxc.Event)) (detach func()) {
	set := func(f func(netip.Addr, *yxc.Event)) {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.handle = f
	}
	set(handle)
	return func() { set(nil) }
}

func (l *Loan) pass(from netip.Addr, event *yxc.Event) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.handle != nil {
		l.handle(from, event)
	}
}

// Return reads all receivers, and then lets everybody use them again. If ctx has ended, it leaves out the reading. A
// second call does nothing.
func (l *Loan) Return(ctx context.Context) {
	l.giving.Do(func() {
		h := l.h
		defer h.open()
		l.Attach(nil)
		h.mu.Lock()
		h.gate.phase = phaseReading
		devices := slices.DeleteFunc(slices.Clone(h.devices), func(d *device) bool { return !d.online || d.features == nil })
		h.mu.Unlock()
		h.postponeTimers(ctx, l.since)
		if ctx.Err() != nil || h.base.Err() != nil {
			return
		}
		h.refresh(ctx, devices, 0, returnWait)
	})
}

// postponeTimers gives sleep timers whose time was up during a test a new one, now. A long test must not make them too late.
func (h *House) postponeTimers(ctx context.Context, since time.Time) {
	now := h.now()
	h.remember(ctx, func(m *memory) {
		for id, at := range m.Sleep {
			if !at.Before(now) {
				continue
			}
			// The test ended the song that a timer waited for, which can have been up for long.
			if ends := m.SleepSongs[id].Ends; ends.After(at) {
				at = ends
			}
			if at.After(since.Add(-sleepGrace)) {
				m.Sleep[id] = now
				delete(m.SleepSongs, id)
			}
		}
	})
}

// job begins something that needs several requests and isn't an action. Lend waits until done is called.
func (h *House) job() (done func(), err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.gate.phase != phaseOpen {
		return nil, ErrTesting
	}
	return h.count(&h.gate.jobs), nil
}

// enter is for each request to a receiver, right before it is sent.
func (h *House) enter() (leave func(), err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.gate.phase == phaseLent {
		return nil, ErrTesting
	}
	return h.count(&h.gate.requests), nil
}

// count is called with mu held.
func (h *House) count(what *int) (done func()) {
	*what++
	return sync.OnceFunc(func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		*what--
	})
}

// awaitOpen is for everything that yamusi does by itself again and again.
func (h *House) awaitOpen(ctx context.Context) error {
	for {
		h.mu.Lock()
		isOpen, opened := h.gate.phase == phaseOpen, h.gate.opened
		h.mu.Unlock()
		if isOpen {
			return ctx.Err()
		}
		select {
		case <-opened:
		case <-ctx.Done():
			return context.Cause(ctx)
		}
	}
}

// whileOpen returns a context that ends when a test begins, or when ctx ends.
func (h *House) whileOpen(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)
	h.mu.Lock()
	closed := h.gate.closed
	h.mu.Unlock()
	go func() {
		select {
		case <-closed:
			cancel()
		case <-ctx.Done():
		}
	}()
	return ctx, cancel
}

var (
	// ErrInUse means that yamusi itself uses a receiver.
	ErrInUse = errors.New("yamusi uses the receiver")
	// ErrChanging means that yamusi changes a receiver at this moment.
	ErrChanging = errors.New("yamusi changes the receiver")
)

// Borrow is Lend for a single receiver, a short one that nobody notices: requests to it only wait until giveBack, which
// also reads it again. It fails with ErrInUse if yamusi plays there, and with
// ErrChanging during an action.
func (h *House) Borrow(ctx context.Context, id string) (_ Lent, giveBack func(), err error) {
	done, err := h.job()
	if err != nil {
		return Lent{}, nil, err
	}
	defer func() {
		if err != nil {
			done()
		}
	}()
	d, err := h.find(id)
	if err != nil {
		return Lent{}, nil, err
	}
	if err := d.claim.take(ctx); err != nil {
		return Lent{}, nil, err
	}
	if err := d.turn.take(ctx); err != nil {
		d.claim.release()
		return Lent{}, nil, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	switch {
	case h.isChanging(d):
		err = ErrChanging
	case h.uses(d):
		err = ErrInUse
	}
	if err != nil {
		d.turn.release()
		d.claim.release()
		return Lent{}, nil, err
	}
	return Lent{d.id, d.saved.Model, d.host}, func() {
		d.turn.release()
		h.refresh(context.WithoutCancel(ctx), []*device{d}, 0, returnWait)
		d.claim.release()
		done()
		h.changed()
	}, nil
}

// isChanging reports whether an action has zones of a receiver. mu is held.
func (h *House) isChanging(d *device) bool {
	for a := range h.actions {
		if slices.ContainsFunc(a.zones, func(zone string) bool { return strings.HasPrefix(zone, d.id+".") }) {
			return true
		}
	}
	return false
}

// uses reports whether yamusi plays on a receiver or links it. mu is held.
func (h *House) uses(d *device) bool {
	if h.owned[d.id] {
		return true
	}
	w := h.world()
	return len(w.zoneIDs(func(r *receiver, z *zone) bool {
		s := w.source(r, z)
		return h.linked(w, r, z) && (r.id == d.id || s.receiver == d.id)
	})) > 0
}

// linked reports whether a zone hears another receiver through a link that yamusi made. mu is held.
func (h *House) linked(w *world, r *receiver, z *zone) bool {
	s := w.source(r, z)
	return z.on && s.receiver != "" && s.receiver != r.id && slices.Contains(h.memory.Groups, r.link.group)
}

// LinkedZones returns the zones that hear another receiver through a link that yamusi made.
func (h *House) LinkedZones() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	w := h.world()
	return w.zoneIDs(func(r *receiver, z *zone) bool { return h.linked(w, r, z) })
}

// Lent is a receiver that answered when the test began.
type Lent struct{ ID, Model, Host string }

// Receivers lists the receivers that answer.
func (l *Loan) Receivers() []Lent {
	l.h.mu.Lock()
	defer l.h.mu.Unlock()
	var list []Lent
	for _, d := range l.h.devices {
		if d.online {
			list = append(list, Lent{d.id, d.saved.Model, d.host})
		}
	}
	return list
}
