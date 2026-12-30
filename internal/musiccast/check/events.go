package check

import (
	"context"
	"fmt"
	"net/netip"
	"slices"
	"sync"
	"time"

	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

// maxEvents is more than all receivers of a home send during one test.
const maxEvents = 500

// eventLog keeps what receivers announced.
type eventLog struct {
	// port is 0 if events can't be received.
	port int

	mu      sync.Mutex
	entries []loggedEvent
}

type loggedEvent struct {
	at    time.Time
	from  string
	event *yxc.Event
}

func (l *eventLog) add(from netip.Addr, event *yxc.Event) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.entries = append(l.entries, loggedEvent{time.Now(), from.String(), event})
	if len(l.entries) > maxEvents {
		l.entries = slices.Delete(l.entries, 0, maxEvents/2)
	}
}

// find returns the first event of a receiver since a time that ok accepts.
func (l *eventLog) find(d *device, since time.Time, ok func(*yxc.Event) bool) (loggedEvent, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, e := range l.entries {
		theirs := e.event.DeviceID == d.info.DeviceID || (e.event.DeviceID == "" && e.from == d.Host)
		if theirs && !e.at.Before(since) && ok(e.event) {
			return e, true
		}
	}
	return loggedEvent{}, false
}

// playError returns why a receiver said it couldn't play.
func (l *eventLog) playError(d *device, since time.Time) yxc.PlayError {
	hasError := func(e *yxc.Event) bool {
		return e.NetUSB != nil && e.NetUSB.PlayError != nil && *e.NetUSB.PlayError != yxc.PlayErrorNone
	}
	if e, ok := l.find(d, since, hasError); ok {
		return *e.event.NetUSB.PlayError
	}
	return yxc.PlayErrorNone
}

// testEvents changes the volume a little and looks how the change arrives.
func (c *checker) testEvents(ctx context.Context, d *device) {
	zone, ok := d.zoneWith(func(*yxc.ZoneFeatures) bool { return true })
	if !ok {
		return
	}
	var began time.Time
	polled := c.test(ctx, about(d), "See a change by asking", func(ctx context.Context) (string, error) {
		if err := c.prepare(ctx, d, zone, ""); err != nil {
			return "", err
		}
		volume := c.testVolume(d, zone)
		if volume > 0 {
			volume--
		}
		began = time.Now()
		return "", c.setVolume(ctx, d, zone, volume)
	})
	if !polled {
		return
	}
	c.test(ctx, about(d), "Get an event about it", func(ctx context.Context) (string, error) {
		if c.events.port == 0 {
			return "", skipError(c.words.EventPort)
		}
		var event loggedEvent
		err := c.await(ctx, c.pace.react, func(context.Context) (ok bool, _ error) {
			event, ok = c.events.find(d, began, func(e *yxc.Event) bool { return e.Zone(zone) != nil })
			return ok, nil
		})
		if err != nil {
			return "", problem{text: "none came, so yamusi can only ask. A firewall blocks them, or another program " +
				"on this computer takes them, such as Home Assistant"}
		}
		return fmt.Sprintf("after %d ms", event.at.Sub(began).Milliseconds()), nil
	})
}
