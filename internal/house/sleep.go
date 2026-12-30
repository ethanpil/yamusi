package house

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"time"

	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

const (
	// maxSleep is the longest sleep timer in minutes.
	maxSleep = 12 * 60
	// sleepGrace is how late a timer may still turn a zone off, such as after a restart or when its receiver
	// didn't answer.
	sleepGrace = 30 * time.Minute
)

// SetSleep turns zones off after a number of minutes. 0 ends the timer.
//
// The timer is yamusi's own. Receivers have one, too, but it takes only 30, 60, 90, or 120 minutes, doesn't tell the
// time that is left, turns off Main together with Zone B, and ends a group when it turns off the leader. If yamusi
// isn't running or a receiver doesn't answer when the time is up, the zones go off later, but not after half an hour.
// Playing something there or turning them on in the meantime ends that.
func (h *House) SetSleep(ctx context.Context, zoneIDs []string, minutes int) error {
	done, err := h.command()
	if err != nil {
		return err
	}
	defer done()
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
	for h.awaitOpen(ctx) == nil {
		now := h.now()
		var next time.Time
		up := map[string]time.Time{}
		h.mu.Lock()
		for id, at := range h.memory.Sleep {
			switch {
			case at.After(now):
				if next.IsZero() || at.Before(next) {
					next = at
				}
			case !h.drowsy[id].Equal(at):
				up[id], h.drowsy[id] = at, at
			}
		}
		h.mu.Unlock()
		if len(up) > 0 {
			h.goRun(func(ctx context.Context) { h.fallAsleep(ctx, up) })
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

// fallAsleep turns off zones whose timers ended at the given times, and tries again with those that don't do it. A timer
// stays until its zone is off, so that a restart in between doesn't lose it.
func (h *House) fallAsleep(ctx context.Context, timers map[string]time.Time) {
	begin, wait, again := h.now(), h.pace.retry, false
	for h.awaitOpen(ctx) == nil {
		ready, silent := h.drowsyZones(ctx, timers, again)
		switch {
		case len(ready)+len(silent) == 0:
			return
		case len(silent) > 0 && h.now().Sub(begin) < h.pace.power:
			// After a start, the receivers may not have answered yet. Zones that hear the same should go off together.
			if pause(ctx, h.pace.step) != nil {
				return
			}
			continue
		}
		if len(ready) > 0 {
			failed := h.turnOff(ctx, ready)
			if ctx.Err() != nil {
				return // The next start goes on with it.
			}
			h.endTimers(ctx, timers, without(ready, failed))
			if len(failed)+len(silent) == 0 {
				return
			}
			h.log.Info("some zones didn't go off, trying again", "zones", union(failed, silent))
		}
		if pause(ctx, wait) != nil {
			return
		}
		again, wait = true, min(2*wait, h.pace.retryMax)
	}
}

// drowsyZones returns the zones that still have to go off: those that can be reached, and the others. It ends the timers
// of zones that are off already, and of those that it is too late for. Another try waits for actions that are going on,
// because they can be for somebody who is awake.
func (h *House) drowsyZones(ctx context.Context, timers map[string]time.Time, again bool) (ready, silent []string) {
	w := h.snapshot()
	var off, late []string
	h.mu.Lock()
	for id, at := range timers {
		if now, ok := h.memory.Sleep[id]; !ok || !now.Equal(at) {
			delete(timers, id) // Someone ended or changed it.
			continue
		}
		d, _ := h.zoneState(id)
		switch r, z := w.zone(id); {
		case z != nil && r.online && !z.on:
			off = append(off, id)
		case h.now().Sub(at) > sleepGrace:
			late = append(late, id)
		case z == nil || !r.online, again && d != nil && d.busy:
			silent = append(silent, id)
		default:
			ready = append(ready, id)
		}
	}
	h.mu.Unlock()
	if len(late) > 0 {
		h.log.Warn("the sleep timer couldn't turn off zones in time", "zones", late)
	}
	h.endTimers(ctx, timers, union(off, late))
	slices.Sort(ready)
	return ready, silent
}

// stayAwake ends the timers of zones that should have gone off, but didn't yet, because somebody plays something there now.
func (h *House) stayAwake(ctx context.Context, zones []string) {
	now, ended := h.now(), false
	h.remember(ctx, func(m *memory) {
		for _, id := range zones {
			if at, ok := m.Sleep[id]; ok && !at.After(now) {
				delete(m.Sleep, id)
				ended = true
			}
		}
	})
	if ended {
		h.changed()
	}
}

// endTimers forgets timers that did their job, unless someone set new ones meanwhile.
func (h *House) endTimers(ctx context.Context, timers map[string]time.Time, zones []string) {
	if len(zones) == 0 {
		return
	}
	h.remember(ctx, func(m *memory) {
		for _, id := range zones {
			if m.Sleep[id].Equal(timers[id]) {
				delete(m.Sleep, id)
			}
		}
	})
	for _, id := range zones {
		delete(timers, id)
	}
	h.changed()
}

// turnOff returns the zones that didn't go off.
func (h *House) turnOff(ctx context.Context, zones []string) (failed []string) {
	if h.options.OnSleep != nil {
		return h.options.OnSleep(ctx, zones)
	}
	result, err := h.Release(ctx, ReleaseRequest{ZoneIDs: zones, Off: true, Resolve: ResolveAuto})
	switch {
	case errors.Is(err, ErrSuperseded):
		return nil // Somebody wants something else there now.
	case err != nil:
		h.log.Warn("the sleep timer couldn't turn off zones", "zones", zones, "error", err)
		return zones
	}
	for _, z := range result.Failed {
		failed = append(failed, z.ZoneID)
	}
	return failed
}
