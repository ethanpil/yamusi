package house

import (
	"context"
	"slices"
	"strconv"
	"time"

	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

const (
	// maxSleep is the longest sleep timer in minutes.
	maxSleep = 12 * 60
	// sleepGrace is how late a timer may still turn a zone off, such as after a restart.
	sleepGrace = 30 * time.Minute
)

// SetSleep turns zones off after a number of minutes. 0 ends the timer.
//
// The timer is yamusi's own. Receivers have one, too, but it takes only 30, 60, 90, or 120 minutes, doesn't tell the
// time that is left, turns off Main together with Zone B, and ends a group when it turns off the leader. If yamusi
// isn't running when the time is up, the zones go off when it starts, but not after half an hour.
func (h *House) SetSleep(ctx context.Context, zoneIDs []string, minutes int) error {
	if minutes < 0 || minutes > maxSleep {
		return invalid("choose at most %s hours", strconv.Itoa(maxSleep/60))
	}
	zones := union(zoneIDs)
	if len(zones) == 0 {
		return invalid("choose a zone")
	}
	for _, id := range zones {
		if _, _, err := h.findZone(id); err != nil {
			return err
		}
	}
	at := h.now().Add(time.Duration(minutes) * time.Minute)
	h.remember(ctx, func(m *memory) {
		for _, id := range zones {
			delete(m.Sleep, id)
			if minutes > 0 {
				m.Sleep[id] = at
			}
		}
	})
	signal(h.sleepers)
	h.changed()
	h.clearOwnTimers(ctx, zones)
	return nil
}

// clearOwnTimers ends timers that were set with the remote control, so that there is only one.
func (h *House) clearOwnTimers(ctx context.Context, zones []string) {
	for _, id := range zones {
		d, key, err := h.findZone(id)
		if err != nil {
			continue
		}
		h.mu.Lock()
		status := d.live.zones[key].status
		set := d.online && status != nil && status.Sleep > 0
		h.mu.Unlock()
		if !set {
			continue
		}
		err = h.request(ctx, d, func(ctx context.Context, c *yxc.Client) error {
			err := c.SetSleep(ctx, key, 0)
			if err == nil {
				h.changeZone(d, key, func(z *yxc.ZoneStatus) { z.Sleep = 0 })
			}
			return err
		})
		if err != nil {
			h.log.Warn("couldn't end a receiver's own sleep timer", "zone", id, "error", err)
		}
	}
}

// runSleepTimers turns zones off when their time is up. Zones with the same time go off together.
func (h *House) runSleepTimers(ctx context.Context) {
	for {
		now := h.now()
		var next time.Time
		var up []string
		h.mu.Lock()
		for id, at := range h.memory.Sleep {
			if !at.After(now) {
				up = append(up, id)
			} else if next.IsZero() || at.Before(next) {
				next = at
			}
		}
		late := slices.DeleteFunc(slices.Clone(up), func(id string) bool { return now.Sub(h.memory.Sleep[id]) <= sleepGrace })
		h.mu.Unlock()
		if len(up) > 0 {
			slices.Sort(up)
			h.remember(ctx, func(m *memory) {
				for _, id := range up {
					delete(m.Sleep, id)
				}
			})
			h.changed()
			if zones := without(up, late); len(zones) > 0 {
				h.goRun(func(ctx context.Context) { h.fallAsleep(ctx, zones) })
			}
			continue
		}
		wait := time.Hour
		if !next.IsZero() {
			wait = min(wait, next.Sub(now))
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-h.sleepers:
			timer.Stop()
		case <-timer.C:
		}
	}
}

// forgetTimers ends the timers of zones that somebody turned off. Otherwise, a zone that is on again by then would go
// off. on holds the zones that were on the last time.
func (h *House) forgetTimers(ctx context.Context, on map[string]bool) {
	var off []string
	for _, r := range h.snapshot().receivers {
		for _, z := range r.zones {
			if !r.online {
				continue
			}
			if on[z.id] && !z.on {
				off = append(off, z.id)
			}
			on[z.id] = z.on
		}
	}
	h.mu.Lock()
	off = slices.DeleteFunc(off, func(id string) bool { return h.memory.Sleep[id].IsZero() })
	h.mu.Unlock()
	if len(off) == 0 {
		return
	}
	h.remember(ctx, func(m *memory) {
		for _, id := range off {
			delete(m.Sleep, id)
		}
	})
	h.changed()
}

func (h *House) fallAsleep(ctx context.Context, zones []string) {
	// After a start, the receivers may not have answered yet.
	for begin := h.now(); h.now().Sub(begin) < h.pace.power; {
		if _, _, err := h.snapshot().available(zones); err == nil {
			break
		}
		if pause(ctx, h.pace.step) != nil {
			return
		}
	}
	if h.options.OnSleep != nil {
		h.options.OnSleep(ctx, zones)
		return
	}
	if _, err := h.Release(ctx, ReleaseRequest{ZoneIDs: zones, Off: true, Resolve: ResolveAuto}); err != nil {
		h.log.Warn("the sleep timer couldn't turn off zones", "zones", zones, "error", err)
	}
}
