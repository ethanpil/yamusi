package sim

import (
	"net/netip"
	"slices"
	"sync"
	"time"
)

// lan holds the receivers of this process. One lock covers them all, because linking changes several
// at once. Nothing does network or other slow work while holding it.
var lan network

type network struct {
	mu        sync.Mutex
	receivers []*Receiver
}

func (n *network) join(r *Receiver) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.receivers = append(n.receivers, r)
}

func (n *network) leave(r *Receiver) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.receivers = slices.DeleteFunc(n.receivers, func(other *Receiver) bool { return other == r })
}

// find returns the reachable receivers at an address with or without a port. Without one, there can
// be several.
func (n *network) find(address string) []*Receiver {
	var found []*Receiver
	for _, r := range n.receivers {
		if !r.offline && r.isAt(address) {
			found = append(found, r)
		}
	}
	return found
}

func (r *Receiver) isAt(address string) bool {
	if full, err := netip.ParseAddrPort(address); err == nil {
		return full == r.addr
	}
	host, err := netip.ParseAddr(address)
	return err == nil && host == r.addr.Addr()
}

// do runs f while nothing else changes, and then announces what f changed.
func (r *Receiver) do(f func()) {
	lan.mu.Lock()
	defer lan.mu.Unlock()
	f()
	r.announce()
	for _, other := range lan.receivers {
		other.announce()
	}
}

// alarm runs a function later. The zero value is ready to use.
type alarm struct {
	timer *time.Timer
	// set changes with every start and stop. It tells a function that was too late to be stopped, and
	// waited for the lock, that nobody wants it anymore.
	set uint
	// active is true while the function hasn't run.
	active bool
}

// start replaces what the alarm was set to. Without a delay it runs f right away. The lock is held in
// both cases.
func (a *alarm) start(r *Receiver, delay time.Duration, f func()) {
	a.stop()
	if delay <= 0 {
		f()
		return
	}
	a.active = true
	set := a.set
	a.timer = time.AfterFunc(delay, func() {
		r.do(func() {
			if a.set == set && !r.closed {
				a.active = false
				f()
			}
		})
	})
}

func (a *alarm) stop() {
	a.set++
	a.active = false
	if a.timer != nil {
		a.timer.Stop()
	}
}

// real converts a length of music into the time it takes here.
func (r *Receiver) real(d time.Duration) time.Duration {
	return time.Duration(float64(d) / r.options.Speed)
}
