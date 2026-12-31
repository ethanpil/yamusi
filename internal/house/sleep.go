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
	// maxSongWait is how much later a zone may go off because of its song. Whoever chose the end of this song means it,
	// so then it is maxSleep.
	maxSongWait = 30 * time.Minute
	// songDrift is how far off the saved end of a song may be, to spare the database.
	songDrift = 10 * time.Second
	// SongSoon is how much later than a song a timer may end and still go with it. The end isn't known exactly, and
	// nobody wants a moment of the next song.
	SongSoon = 3 * time.Second
)

// songWait belongs to a timer that waits for the end of a song.
type songWait struct {
	// Latest is when the zone goes off in any case.
	Latest time.Time `json:"latest"`
	// Ends is when the song should end. After a restart, it says how late the timer is.
	Ends time.Time `json:"ends"`
}

func (w songWait) equal(o songWait) bool { return w.Latest.Equal(o.Latest) && w.Ends.Equal(o.Ends) }

// endSleep forgets the timer of a zone.
func (m *memory) endSleep(zone string) {
	delete(m.Sleep, zone)
	delete(m.SleepSongs, zone)
}

// SetSleep turns zones off after a number of minutes. 0 ends the timer.
//
// The timer is yamusi's own. Receivers have one, too, but it takes only 30, 60, 90, or 120 minutes, doesn't tell the
// time that is left, turns off Main together with Zone B, and ends a group when it turns off the leader. If yamusi
// isn't running or a receiver doesn't answer when the time is up, the zones go off later, but not after half an hour.
// Playing something there or turning them on in the meantime ends that.
func (h *House) SetSleep(ctx context.Context, zoneIDs []string, minutes int) error {
	return h.setSleep(ctx, zoneIDs, minutes, false)
}

// SleepAfterSong is SetSleep for zones that hear the song to the end that plays when the time is up, but for no more than
// maxSongWait. 0 minutes mean the song that plays now, however long it is. Zones that hear nothing with an end, such as a
// station or an input, go off when the time is up.
func (h *House) SleepAfterSong(ctx context.Context, zoneIDs []string, minutes int) error {
	return h.setSleep(ctx, zoneIDs, minutes, true)
}

func (h *House) setSleep(ctx context.Context, zoneIDs []string, minutes int, afterSong bool) error {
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
	latest := at.Add(maxSongWait)
	if minutes == 0 {
		latest = at.Add(maxSleep * time.Minute)
	}
	h.remember(ctx, func(m *memory) {
		for _, id := range zones {
			m.endSleep(id)
			if minutes > 0 || afterSong {
				m.Sleep[id] = at
			}
			if afterSong {
				m.SleepSongs[id] = songWait{Latest: latest}
			}
		}
	})
	h.timersChanged()
	signal(h.sleepers)
	h.changed()
	h.clearOwnTimers(ctx, zones)
	return nil
}

func (h *House) timersChanged() {
	if h.options.OnTimers != nil {
		h.options.OnTimers()
	}
}

// SleepsAfterSong returns the zones that go off with a song that ends at a time.
func (h *House) SleepsAfterSong(zoneIDs []string, end time.Time) []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(zoneIDs), func(id string) bool {
		_, waits := h.memory.SleepSongs[id]
		return !waits || h.memory.Sleep[id].After(end.Add(SongSoon))
	})
}

// Sleepy returns the zones whose sleep timers are up, or will be in a moment, whether they wait for a song or not.
func (h *House) Sleepy(zoneIDs []string) []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	soon := h.now().Add(SongSoon)
	return slices.DeleteFunc(slices.Clone(zoneIDs), func(id string) bool {
		at, ok := h.memory.Sleep[id]
		return !ok || at.After(soon)
	})
}

// SongOver turns off zones whose timers waited for a song that ended now. It returns at once.
func (h *House) SongOver(zoneIDs []string) {
	if len(zoneIDs) == 0 {
		return
	}
	h.goRun(func(ctx context.Context) {
		now := h.now()
		h.remember(ctx, func(m *memory) {
			for _, id := range zoneIDs {
				if _, waits := m.SleepSongs[id]; waits && !m.Sleep[id].After(now.Add(SongSoon)) {
					m.Sleep[id] = now
					delete(m.SleepSongs, id)
				}
			}
		})
		signal(h.sleepers)
		h.changed()
	})
}

// stopWaiting makes ordinary timers of those that wait for a song in vain: because it is over, was paused, or takes too
// long. It reports whether there were any.
func (h *House) stopWaiting(ctx context.Context, zones []string) bool {
	var ends map[string]time.Time
	if h.options.SongEnds != nil {
		ends = h.options.SongEnds(zones)
	}
	now, stopped := h.now(), false
	h.remember(ctx, func(m *memory) {
		for _, id := range zones {
			wait, waits := m.SleepSongs[id]
			at := m.Sleep[id]
			if !waits || at.After(now) {
				continue // Someone ended or changed it.
			}
			if end, plays := ends[id]; plays && now.Before(wait.Latest) {
				if end.After(wait.Latest) {
					end = wait.Latest
				}
				if end.Sub(wait.Ends).Abs() > songDrift {
					wait.Ends = end
					m.SleepSongs[id] = wait
				}
				continue
			}
			// If the song ended long ago, while yamusi was off, it is too late to turn off the zone.
			if wait.Ends.After(at) {
				at = wait.Ends
			}
			if at.After(now) {
				at = now
			}
			m.Sleep[id], stopped = at, true
			delete(m.SleepSongs, id)
		}
	})
	if stopped {
		h.changed()
	}
	return stopped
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
		var waiting []string
		h.mu.Lock()
		for id, at := range h.memory.Sleep {
			switch {
			case at.After(now):
				if next.IsZero() || at.Before(next) {
					next = at
				}
			case h.waitsForSong(id):
				waiting = append(waiting, id)
			case !h.drowsy[id].Equal(at):
				up[id], h.drowsy[id] = at, at
			}
		}
		h.mu.Unlock()
		if len(up) > 0 {
			h.goRun(func(ctx context.Context) { h.fallAsleep(ctx, up) })
		}
		if len(waiting) > 0 && h.stopWaiting(ctx, waiting) {
			continue
		}
		wait := time.Hour
		if len(waiting) > 0 {
			wait = h.pace.active // The song can be paused, or make room for something else.
		}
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

// waitsForSong is called with mu held.
func (h *House) waitsForSong(zone string) bool {
	_, waits := h.memory.SleepSongs[zone]
	return waits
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
			m.endSleep(id)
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
// If that is brief, timers that wait for the end of a song stay, because the song goes on afterward.
func (h *House) stayAwake(ctx context.Context, zones []string, brief bool) {
	now, ended := h.now(), false
	h.remember(ctx, func(m *memory) {
		for _, id := range zones {
			_, waits := m.SleepSongs[id]
			if at, ok := m.Sleep[id]; ok && !at.After(now) && !(waits && brief) {
				m.endSleep(id)
				ended = true
			}
		}
	})
	if ended {
		h.timersChanged()
		h.changed()
	}
}

// StayAwake is stayAwake for zones that somebody switched without yamusi while their timers waited for a song. It returns at once.
func (h *House) StayAwake(zones []string) {
	if len(zones) > 0 {
		h.goRun(func(ctx context.Context) { h.stayAwake(ctx, zones, false) })
	}
}

// Resumed is StayAwake for zones where somebody lets paused music go on. Timers that wait for the end of the song still do.
func (h *House) Resumed(zones []string) {
	h.goRun(func(ctx context.Context) { h.stayAwake(ctx, zones, true) })
}

// endTimers forgets timers that did their job, unless someone set new ones meanwhile.
func (h *House) endTimers(ctx context.Context, timers map[string]time.Time, zones []string) {
	if len(zones) == 0 {
		return
	}
	h.remember(ctx, func(m *memory) {
		for _, id := range zones {
			if m.Sleep[id].Equal(timers[id]) {
				m.endSleep(id)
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
