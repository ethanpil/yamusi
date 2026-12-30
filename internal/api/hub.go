package api

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/ethanpil/yamusi/internal/model"
)

const (
	// sendInterval allows at most 5 updates per second.
	sendInterval = 200 * time.Millisecond
	// snapshotRetry is the wait after the state couldn't be read.
	snapshotRetry   = 2 * time.Second
	snapshotTimeout = 5 * time.Second
)

// StateFunc returns the live picture of the house. Its lists must not be nil.
type StateFunc func(ctx context.Context) (model.State, error)

// Hub passes live updates to every connected client.
//
// Reporting a change is cheap and never blocks, so any package can do it at any time. Changes that
// come faster than clients need them are merged. Each client has a mailbox that holds only the
// newest state, so a slow client skips states instead of making the server queue them.
type Hub struct {
	state StateFunc
	log   *slog.Logger
	wake  chan struct{}
	done  chan struct{}

	mu      sync.Mutex
	pending updates
	// scan is the latest progress report, which new clients need too.
	scan    *model.ScanProgress
	clients map[*client]struct{}
}

// updates are what is waiting to be sent.
type updates struct {
	// stateDue asks for a new state. The hub reads it when it is ready to send.
	stateDue bool
	state    *model.State
	scan     *model.ScanProgress
	topics   []string
}

// merge adds newer updates.
func (u *updates) merge(newer updates) {
	u.stateDue = u.stateDue || newer.stateDue
	if newer.state != nil {
		u.state = newer.state
	}
	if newer.scan != nil {
		u.scan = newer.scan
	}
	for _, topic := range newer.topics {
		if !slices.Contains(u.topics, topic) {
			u.topics = append(u.topics, topic)
		}
	}
}

// client is one connection's mailbox. The hub's lock guards it.
type client struct {
	box updates
	// started is true once there was a state to send, which must come first.
	started bool
	wake    chan struct{}
}

// NewHub returns a hub that reads the state from the given function. It sends nothing until Run.
func NewHub(state StateFunc, log *slog.Logger) *Hub {
	return &Hub{
		state:   state,
		log:     log,
		wake:    make(chan struct{}, 1),
		done:    make(chan struct{}),
		clients: map[*client]struct{}{},
	}
}

// StateChanged tells clients about a change to anything in model.State.
func (h *Hub) StateChanged() { h.add(updates{stateDue: true}) }

// Scan tells clients how a library check is going.
func (h *Hub) Scan(progress model.ScanProgress) { h.add(updates{scan: &progress}) }

// Changed tells clients to fetch a topic again, such as model.TopicSettings.
func (h *Hub) Changed(topic string) { h.add(updates{topics: []string{topic}}) }

func (h *Hub) add(u updates) {
	h.mu.Lock()
	h.pending.merge(u)
	if u.scan != nil {
		h.scan = u.scan
	}
	h.mu.Unlock()
	signal(h.wake)
}

// Run sends updates until ctx ends. Then it ends every client's stream, which lets the HTTP server
// shut down.
func (h *Hub) Run(ctx context.Context) {
	defer close(h.done)
	for {
		select {
		case <-ctx.Done():
			return
		case <-h.wake:
		}
		pause := h.flush(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
	}
}

// flush sends what is pending and returns how long to wait before the next time.
func (h *Hub) flush(ctx context.Context) time.Duration {
	h.mu.Lock()
	batch := h.pending
	h.pending = updates{}
	idle := len(h.clients) == 0
	h.mu.Unlock()
	if idle {
		return 0 // New clients start with everything that is current.
	}

	pause := sendInterval
	if batch.stateDue {
		batch.stateDue = false
		state, err := h.snapshot(ctx)
		if ctx.Err() != nil {
			return 0 // Stopping interrupted it, so there is nothing to report.
		}
		if err != nil {
			h.log.Error("can't read the state for live updates", "error", err)
			h.StateChanged()
			pause = snapshotRetry
		} else {
			batch.state = &state
		}
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.clients {
		c.box.merge(batch)
		if c.started = c.started || batch.state != nil; c.started {
			signal(c.wake)
		}
	}
	return pause
}

func (h *Hub) snapshot(ctx context.Context) (model.State, error) {
	ctx, cancel := context.WithTimeout(ctx, snapshotTimeout)
	defer cancel()
	return h.state(ctx)
}

// subscribe adds a client, whose first updates are the current state and scan progress.
func (h *Hub) subscribe() *client {
	c := &client{wake: make(chan struct{}, 1)}
	h.mu.Lock()
	h.clients[c] = struct{}{}
	if h.scan != nil {
		c.box.scan = h.scan
	}
	h.mu.Unlock()
	// The hub alone reads states, so a client can't get an older one after a newer one.
	h.StateChanged()
	return c
}

func (h *Hub) unsubscribe(c *client) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.clients, c)
}

// take empties a client's mailbox.
func (h *Hub) take(c *client) updates {
	h.mu.Lock()
	defer h.mu.Unlock()
	box := c.box
	c.box = updates{}
	return box
}

// signal wakes a receiver up, unless a wake-up is already waiting for it.
func signal(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}
