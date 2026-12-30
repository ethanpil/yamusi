package house

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

// SetVolume sets the volume of one zone in percent. It never goes above the zone's maximum.
//
// People drag sliders, so calls can come fast. Live state shows the new volume at once. While a request is on its
// way, only the latest call counts, and all of them return together.
func (h *House) SetVolume(ctx context.Context, zoneID string, percent int) error {
	done, err := h.command()
	if err != nil {
		return err
	}
	defer done()
	return h.setVolume(ctx, zoneID, float64(percent))
}

// SetVolumes moves the volume of a selection to a level and keeps the balance between its zones. The level of a
// selection is the volume of its loudest zone. Zones that are off are left alone.
//
// Each zone gets level × share, up to its own maximum. Its share is its volume divided by the loudest one, taken
// when the drag begins. The house keeps the shares as long as the volumes are the ones it set last, so a drag to 0
// or beyond a maximum and back restores the balance. Any other change of one of the volumes makes new shares.
func (h *House) SetVolumes(ctx context.Context, zoneIDs []string, level int) error {
	done, err := h.command()
	if err != nil {
		return err
	}
	defer done()
	targets, err := h.balance(union(zoneIDs), float64(level))
	if err != nil {
		return err
	}
	errs := make(chan error, len(targets))
	for id, percent := range targets {
		go func() { errs <- h.setVolume(ctx, id, percent) }()
	}
	var problems []error
	for range targets {
		if err := <-errs; err != nil {
			problems = append(problems, err)
		}
	}
	if len(problems) < len(targets) {
		// The others changed. The live state shows which ones didn't.
		for _, err := range problems {
			h.log.Warn("couldn't change the volume of a zone", "error", err)
		}
		return nil
	}
	return problems[0]
}

// balance is what the house keeps about a selection between two calls.
type balance struct {
	shares map[string]float64
	// raw are the volumes that it set last.
	raw map[string]int
}

// maxBalances limits how many selections are remembered.
const maxBalances = 32

func (h *House) balance(zones []string, level float64) (map[string]float64, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	raw, percent := map[string]int{}, map[string]float64{}
	for _, id := range zones {
		d, z := h.zoneState(id)
		if d == nil {
			return nil, unknownZone(id)
		}
		if z.status == nil || !d.online || !z.status.IsOn() || z.status.Volume == nil || z.status.VolumeDisabled() {
			continue
		}
		_, key, _ := strings.Cut(id, ".")
		features, _ := d.features.Zone(key)
		s := volumeRange(features)
		raw[id] = *z.status.Volume
		if z.wanted != nil {
			raw[id] = *z.wanted
		}
		percent[id] = float64(raw[id]-s.min) * 100 / float64(s.max-s.min)
	}
	if len(raw) == 0 {
		return nil, invalid("turn on a zone first")
	}
	ids := make([]string, 0, len(raw))
	loudest := 0.0
	for id := range raw {
		ids = append(ids, id)
		loudest = max(loudest, percent[id])
	}
	slices.Sort(ids)
	key := strings.Join(ids, " ")
	b := h.balances[key]
	if b == nil || !b.holds(raw) {
		b = &balance{shares: map[string]float64{}}
		for id := range raw {
			b.shares[id] = 1 // Without any sound there is no balance to keep.
			if loudest > 0 {
				b.shares[id] = percent[id] / loudest
			}
		}
	}
	if len(h.balances) >= maxBalances {
		clear(h.balances)
	}
	h.balances[key] = b
	targets := map[string]float64{}
	b.raw = map[string]int{}
	for id, share := range b.shares {
		targets[id] = min(max(level, 0), 100) * share
		d, _ := h.zoneState(id)
		_, key, _ := strings.Cut(id, ".")
		b.raw[id] = d.rawVolume(key, targets[id])
	}
	return targets, nil
}

func (b *balance) holds(raw map[string]int) bool {
	for id, now := range raw {
		if b.raw[id] != now {
			return false
		}
	}
	return true
}

// zoneState is called with mu held. It returns nil if the zone is unknown.
func (h *House) zoneState(id string) (*device, zoneState) {
	receiverID, key, _ := strings.Cut(id, ".")
	for _, d := range h.devices {
		if d.id != receiverID || d.features == nil {
			continue
		}
		if _, ok := d.features.Zone(key); ok {
			return d, d.live.zones[key]
		}
	}
	return nil, zoneState{}
}

// rawVolume converts a volume and applies both maximums, the one in yamusi and the one in the receiver. It is
// called with mu held.
func (d *device) rawVolume(key string, percent float64) int {
	features, _ := d.features.Zone(key)
	s := volumeRange(features)
	raw := s.raw(min(percent, float64(d.savedZone(key).MaxVolume)))
	if status := d.live.zones[key].status; status != nil && status.MaxVolume != nil && *status.MaxVolume > s.min {
		raw = min(raw, *status.MaxVolume)
	}
	return raw
}

func (h *House) setVolume(ctx context.Context, zoneID string, percent float64) error {
	d, key, err := h.findZone(zoneID)
	if err != nil {
		return err
	}
	h.mu.Lock()
	state := d.live.zones[key]
	switch features, _ := d.features.Zone(key); {
	case h.base.Err() != nil:
		err = context.Canceled
	case !features.HasFunc(yxc.FuncVolume):
		err = invalid("this zone has no volume")
	case !d.online || state.status == nil:
		err = invalid("the receiver doesn't answer. Check its power and network")
	case !state.status.IsOn():
		err = invalid("turn on the zone first")
	case state.status.VolumeDisabled():
		err = invalid("the volume is fixed in the receiver's own menu")
	}
	if err != nil {
		h.mu.Unlock()
		return err
	}
	raw := d.rawVolume(key, percent)
	first := state.wanted == nil
	h.want(d, key, &raw)
	sending := d.sending[key]
	if first {
		sending = make(chan struct{})
		d.sending[key] = sending
		h.running.Go(func() { h.sendVolume(d, key, sending) })
	}
	h.mu.Unlock()
	select {
	case <-sending:
	case <-ctx.Done():
		return ctx.Err()
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if d.volumeError[key] != nil {
		return invalid("couldn't change the volume. Check the receiver and try again")
	}
	return nil
}

// want is called with mu held.
func (h *House) want(d *device, key string, raw *int) {
	zones := map[string]zoneState{}
	for k, state := range d.live.zones {
		if k == key {
			state.wanted = raw
		}
		zones[k] = state
	}
	d.live.zones = zones
	h.changed()
}

// sendVolume sends the wanted volume until nobody wants another one.
func (h *House) sendVolume(d *device, key string, done chan struct{}) {
	defer close(done)
	sent, err := -1, error(nil)
	for {
		h.mu.Lock()
		next := d.live.zones[key].wanted
		if next == nil { // New firmware can come without the zone.
			h.mu.Unlock()
			return
		}
		wanted := *next
		if wanted == sent || err != nil {
			h.want(d, key, nil)
			d.volumeError[key] = err
			h.mu.Unlock()
			if err != nil {
				h.log.Warn("couldn't change a volume", "receiver", d.id, "zone", key, "error", err)
			}
			return
		}
		h.mu.Unlock()
		err = h.request(d.ctx, d, func(ctx context.Context, c *yxc.Client) error {
			err := c.SetVolume(ctx, key, wanted)
			if err == nil {
				// While the turn is still held, so that no older answer can come after it.
				h.changeZone(d, key, func(z *yxc.ZoneStatus) { z.Volume = &wanted })
			}
			return err
		})
		sent = wanted
	}
}

// capVolumes lowers zones that are louder than their maximum, which someone can have done with the remote.
func (h *House) capVolumes(ctx context.Context, zones []string) {
	h.mu.Lock()
	loud := map[string]float64{}
	for _, id := range zones {
		_, key, _ := strings.Cut(id, ".")
		d, z := h.zoneState(id)
		if d != nil && z.status != nil && z.status.Volume != nil && *z.status.Volume > d.rawVolume(key, 100) {
			loud[id] = 100
		}
	}
	h.mu.Unlock()
	for id, percent := range loud {
		if err := h.setVolume(ctx, id, percent); err != nil {
			h.log.Warn("couldn't lower a zone to its maximum volume", "zone", id, "error", err)
		}
	}
}

// SetMute mutes zones or ends that. Zones that are off or can't mute are left alone. It fails only if no zone
// changed.
func (h *House) SetMute(ctx context.Context, zoneIDs []string, on bool) error {
	done, err := h.command()
	if err != nil {
		return err
	}
	defer done()
	return h.setMute(ctx, zoneIDs, on)
}

func (h *House) setMute(ctx context.Context, zoneIDs []string, on bool) error {
	type target struct {
		d   *device
		key string
	}
	var targets []target
	for _, id := range union(zoneIDs) {
		d, key, err := h.findZone(id)
		if err != nil {
			return err
		}
		h.mu.Lock()
		status := d.live.zones[key].status
		if d.online && status != nil && status.IsOn() && status.Mute != nil && !status.MuteDisabled() {
			targets = append(targets, target{d, key})
		}
		h.mu.Unlock()
	}
	if len(targets) == 0 {
		return invalid("turn on a zone first")
	}
	errs := make(chan error, len(targets))
	for _, t := range targets {
		go func() {
			errs <- h.request(ctx, t.d, func(ctx context.Context, c *yxc.Client) error {
				err := c.SetMute(ctx, t.key, on)
				if err == nil {
					h.changeZone(t.d, t.key, func(z *yxc.ZoneStatus) { z.Mute = &on })
				}
				return err
			})
		}()
	}
	var problems []error
	for range targets {
		if err := <-errs; err != nil {
			problems = append(problems, err)
		}
	}
	if len(problems) < len(targets) {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	h.log.Warn("couldn't change mute", "error", errors.Join(problems...))
	return invalid("couldn't change this. Check the receiver and try again")
}
