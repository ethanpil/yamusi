package api

import (
	"net/netip"
	"sync"
	"time"
)

// Guessing a password gets a few quick tries, then one try per interval.
const (
	guessBurst    = 5
	guessInterval = 15 * time.Second
)

// limiter slows down password guessing, separately for each client address.
type limiter struct {
	now func() time.Time

	mu sync.Mutex
	// paidOff is when a client's past tries stop counting. Each try moves it by one interval.
	paidOff map[string]time.Time
}

func newLimiter(now func() time.Time) *limiter {
	return &limiter{now: now, paidOff: map[string]time.Time{}}
}

// try counts one try. If there were too many, it returns how long to wait instead. Counting
// before the password is checked keeps parallel requests from getting extra tries.
func (l *limiter) try(client string) (wait time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	for key, at := range l.paidOff {
		if !at.After(now) {
			delete(l.paidOff, key)
		}
	}
	at, ok := l.paidOff[client]
	if !ok {
		at = now
	}
	at = at.Add(guessInterval)
	if wait := at.Sub(now) - guessBurst*guessInterval; wait > 0 {
		return wait
	}
	l.paidOff[client] = at
	return 0
}

// forgive forgets a client's tries after a correct password.
func (l *limiter) forgive(client string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.paidOff, client)
}

// clientOf returns the address to limit by. One IPv6 device has a whole /64 network to pick
// addresses from, so the network counts as one client.
func clientOf(remoteAddr string) string {
	addrPort, err := netip.ParseAddrPort(remoteAddr)
	if err != nil {
		return remoteAddr
	}
	addr := addrPort.Addr().Unmap().WithZone("")
	if addr.Is4() {
		return addr.String()
	}
	network, err := addr.Prefix(64)
	if err != nil {
		return addr.String()
	}
	return network.String()
}
