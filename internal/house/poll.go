package house

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"strconv"
	"time"

	"github.com/ethanpil/yamusi/internal/musiccast/upnp"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
	"github.com/ethanpil/yamusi/internal/store"
)

// recheck is how often a receiver's names and firmware are read again.
const recheck = 10 * time.Minute

// start keeps the state of a device up to date until it is forgotten.
func (h *House) start(d *device) {
	h.running.Go(func() {
		timer := time.NewTimer(0)
		defer timer.Stop()
		var greeted time.Time
		var greetedAt string
		wait := h.pace.retry
		for {
			select {
			case <-d.ctx.Done():
				return
			case <-timer.C:
				h.mu.Lock()
				d.due.all = true
				h.mu.Unlock()
			case <-d.kick:
			}
			if h.awaitOpen(d.ctx) != nil {
				return
			}
			h.mu.Lock()
			online, host, lost := d.online, d.host, d.lost
			d.lost = false
			h.mu.Unlock()
			var err error
			if !online || lost || host != greetedAt || h.now().Sub(greeted) > recheck {
				if err = h.greet(d.ctx, d); err == nil {
					greeted, greetedAt = h.now(), host
				} else {
					greetedAt = ""
				}
			}
			if err == nil {
				err = h.readDue(d.ctx, d)
			}
			if err == nil {
				wait = h.pace.retry
				timer.Reset(h.interval(d))
				continue
			}
			h.fail(d, err)
			timer.Reset(wait)
			wait = min(2*wait, h.pace.retryMax)
		}
	})
}

// interval is the time until the next poll.
func (h *House) interval(d *device) time.Duration {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, state := range d.live.zones {
		if state.status != nil && state.status.IsOn() {
			return h.pace.active
		}
	}
	return h.pace.idle
}

// readDue reads what an event named, or everything.
func (h *House) readDue(ctx context.Context, d *device) error {
	h.mu.Lock()
	next, polled, online := d.due, d.polled, d.online
	d.due = due{}
	withMedia := d.transport != nil
	h.mu.Unlock()
	if next.all || polled.IsZero() || !online { // Only a full look shows that it is back.
		return h.read(ctx, d)
	}
	for _, key := range next.zones {
		if err := h.look(ctx, d, key); err != nil {
			return err
		}
	}
	if next.tuner {
		if err := h.readTuner(ctx, d); err != nil {
			return err
		}
	}
	if next.play {
		var player live
		if err := h.readPlayer(ctx, d, &player, withMedia); err != nil {
			return err
		}
		h.keepPlayer(d, player)
	}
	return nil
}

// look reads one zone.
func (h *House) look(ctx context.Context, d *device, key string) error {
	return h.request(ctx, d, func(ctx context.Context, c *yxc.Client) error {
		status, err := c.GetStatus(ctx, key)
		if err == nil {
			h.keepZone(d, key, status) // Before the next request can change it.
		}
		return err
	})
}

func (h *House) keepPlayer(d *device, next live) {
	h.mu.Lock()
	defer h.mu.Unlock()
	old := d.live
	next.keepError(old)
	d.live.play, d.live.playAt, d.live.playAsked, d.live.media = next.play, next.playAt, next.playAsked, next.media
	d.live.playError, d.live.playErrorAt = next.playError, next.playErrorAt
	if !d.live.like(old) {
		h.changed()
	}
}

// fail notes why a receiver can't be used. note already took care of missing answers while it was online.
func (h *House) fail(d *device, err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if d.ctx.Err() != nil || d.online || errors.Is(err, ErrTesting) {
		return
	}
	problem := problemSilent
	switch {
	case err == errOtherReceiver: //nolint:errorlint // greet returns it as it is.
		problem = problemOther
	case yxc.ErrorCode(err) == yxc.CodeUpdating:
		problem = problemUpdating
	}
	if d.problem != problem {
		h.log.Info("a receiver can't be used", "receiver", d.id, "problem", problem, "error", err)
		d.problem = problem
		h.changed()
	}
}

// greet checks who answers, and reads what rarely changes.
func (h *House) greet(ctx context.Context, d *device) error {
	info, err := ask(ctx, h, d, (*yxc.Client).GetDeviceInfo)
	if err != nil {
		return err
	}
	if info.DeviceID != d.id {
		h.mu.Lock()
		d.online = false
		h.moveKnown(info.DeviceID, d.host)
		h.mu.Unlock()
		return errOtherReceiver
	}
	h.mu.Lock()
	saved, features, host := d.saved, d.features, d.host
	wasOnline := d.online
	h.mu.Unlock()
	report := store.ReceiverReport{ID: d.id, Model: info.Model, Host: host, Firmware: firmware(info.Firmware)}
	if features == nil || saved.Firmware != report.Firmware {
		if features, err = ask(ctx, h, d, (*yxc.Client).GetFeatures); err != nil {
			return err
		}
		report.Features = string(features.Raw)
	}
	names, err := ask(ctx, h, d, (*yxc.Client).GetNames)
	if err != nil {
		if yxc.ErrorCode(err) == 0 {
			return err
		}
		names = &yxc.Names{} // Not every model has them.
	}
	report.Zones = zoneReports(features, names)
	if err := h.saveReport(ctx, d, report); err != nil {
		return err
	}
	h.mu.Lock()
	d.features, d.names = features, *names
	if (d.transport == nil || !wasOnline) && d.locating != host {
		d.locating = host
		h.running.Go(func() { h.locate(d, host) })
	}
	h.mu.Unlock()
	if err := h.reload(ctx); err != nil {
		return err
	}
	h.changed()
	return nil
}

// saveReport saves what a receiver says about itself, unless somebody removed it meanwhile.
func (h *House) saveReport(ctx context.Context, d *device, report store.ReceiverReport) error {
	if err := h.reporting.take(ctx); err != nil {
		return err
	}
	defer h.reporting.release()
	if err := d.ctx.Err(); err != nil {
		return err
	}
	return h.store.SaveReport(ctx, report)
}

func firmware(version float64) string { return strconv.FormatFloat(version, 'f', 2, 64) }

func zoneReports(f *yxc.Features, names *yxc.Names) []store.ZoneReport {
	var zones []store.ZoneReport
	for i := range f.Zones {
		key := f.Zones[i].ID
		name := names.Zone(key)
		if name == "" {
			name = usualName(key)
		}
		zones = append(zones, store.ZoneReport{Key: key, Name: name})
	}
	return zones
}

// reload reads the names and settings of all receivers from the database.
func (h *House) reload(ctx context.Context) error {
	// One at a time, or a slow old answer replaces a newer one.
	if err := h.reloading.take(ctx); err != nil {
		return err
	}
	defer h.reloading.release()
	saved, err := h.store.Receivers(ctx)
	if err != nil {
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, r := range saved {
		for _, d := range h.devices {
			if d.id == r.ID {
				d.saved = r
			}
		}
	}
	h.changed()
	return nil
}

// locate looks for the UPnP service of a receiver, without which it can't be sent music. Its address can
// change when the receiver restarts. Until the new one is found, the old one stays, because it may still be right.
func (h *House) locate(d *device, host string) {
	for {
		if d.turn.take(d.ctx) != nil {
			return
		}
		leave, err := h.enter()
		if err != nil {
			d.turn.release()
			if h.awaitOpen(d.ctx) != nil {
				return
			}
			continue
		}
		found, err := h.finder.Describe(d.ctx, host)
		leave()
		d.turn.release()
		if d.ctx.Err() != nil {
			return
		}
		h.mu.Lock()
		if d.host != host {
			h.mu.Unlock()
			return
		}
		d.looked = true
		done := err == nil && found.AVTransport.URL != ""
		if done {
			h.setService(d, found.AVTransport)
			d.locating = ""
		} else if d.transport == nil && d.online {
			d.problem = problemNoMusic
		}
		h.changed()
		h.mu.Unlock()
		if done || pause(d.ctx, h.pace.locate) != nil {
			return
		}
	}
}

// setService is called with mu held, or with the only reference.
func (h *House) setService(d *device, service upnp.Service) {
	if service.URL == "" || service == d.service {
		return
	}
	d.service, d.transport, d.looked = service, upnp.NewTransport(service), true
	if d.problem == problemNoMusic {
		d.problem = ""
	}
	h.changed()
}

// handleEvent notes what an event says has changed. The values in it aren't used: anyone on the network
// can send some.
func (h *House) handleEvent(from netip.Addr, event *yxc.Event) {
	h.mu.Lock()
	loan := h.gate.loan
	h.mu.Unlock()
	if loan != nil {
		loan.pass(from, event)
		return
	}
	if event.Tuner != nil && event.Tuner.PresetInfoUpdated || event.NetUSB != nil && event.NetUSB.PresetInfoUpdated {
		h.presetsChanged()
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	i := slices.IndexFunc(h.devices, func(d *device) bool {
		return d.id == event.DeviceID || (event.DeviceID == "" && d.ip == from.String())
	})
	if i < 0 {
		return
	}
	d := h.devices[i]
	if !d.online {
		signal(d.kick) // It is back.
		return
	}
	before := d.due
	for _, key := range []string{yxc.ZoneMain, yxc.Zone2, yxc.Zone3, yxc.Zone4} {
		switch zone := event.Zone(key); {
		case zone == nil:
		case zone.Power != nil || zone.Input != nil:
			// What others hear may depend on it.
			d.due.all = true
		case zone.Volume != nil || zone.Mute != nil || zone.StatusUpdated:
			d.due.zones = add(d.due.zones, key)
		}
	}
	if event.System != nil && event.System.FuncStatusUpdated || event.Dist != nil && event.Dist.InfoUpdated {
		d.due.all = true
	}
	d.due.tuner = d.due.tuner || event.Tuner != nil && event.Tuner.PlayInfoUpdated
	if n := event.NetUSB; n != nil {
		d.due.play = d.due.play || n.PlayInfoUpdated
		if n.PlayError != nil && *n.PlayError != yxc.PlayErrorNone {
			d.live.playError, d.live.playErrorAt = n.PlayError.String(), h.now()
			d.due.play = true
			h.changed()
		}
		if n.PresetControl != nil {
			d.presetResult = n.PresetControl
		}
	}
	if d.due.all != before.all || d.due.play != before.play || d.due.tuner != before.tuner || len(d.due.zones) != len(before.zones) {
		signal(d.kick)
	}
}
