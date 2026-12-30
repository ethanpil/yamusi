package house

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

// Saved is what zones did at one moment. It can be kept as JSON.
type Saved struct {
	At    time.Time   `json:"at"`
	Zones []SavedZone `json:"zones"`
	// Tuners are the stations of the tuners that the zones heard.
	Tuners []SavedTuner `json:"tuners,omitempty"`
}

// SavedTuner is what the tuner of a receiver played.
type SavedTuner struct {
	ReceiverID string `json:"receiverId"`
	Tuning
}

// SavedZone is what one zone did.
type SavedZone struct {
	ID string `json:"id"`
	On bool   `json:"on"`
	// Input is the zone's own input, also if it follows Main or another receiver.
	Input string `json:"input"`
	// ReceiverID and Source are the receiver and the input that the zone hears, through links, too. They are
	// empty in silence.
	ReceiverID string `json:"receiverId,omitempty"`
	Source     string `json:"source,omitempty"`
	// Theirs is true while another app plays on the server input, which yamusi's own music uses, too.
	Theirs bool `json:"theirs,omitempty"`
	// Volume is the receiver's own value. It is nil if the zone has none.
	Volume *int `json:"volume,omitempty"`
	Muted  bool `json:"muted,omitempty"`
}

// Save returns what zones do now, as far as it is known. Zones of receivers that are offline are left out.
func (h *House) Save(zoneIDs []string) Saved {
	h.mu.Lock()
	defer h.mu.Unlock()
	w := h.world()
	saved := Saved{At: h.now(), Zones: []SavedZone{}}
	for _, id := range union(zoneIDs) {
		r, z := w.zone(id)
		_, state := h.zoneState(id)
		if z == nil || !r.online || state.status == nil {
			continue
		}
		// The source counts even while nothing plays there: yamusi's music can be paused.
		heard := w.source(r, z)
		one := SavedZone{ID: id, On: z.on, Input: z.input, ReceiverID: heard.receiver, Source: heard.input, Volume: state.status.Volume}
		one.Theirs = heard.input == yxc.InputServer && !w.owned[heard.receiver] && !w.silent(heard)
		one.Muted = state.status.Mute != nil && *state.status.Mute
		if slices.Contains(hidden, one.Input) && z.earlier != "" {
			one.Input = z.earlier
		}
		saved.Zones = append(saved.Zones, one)
		known := slices.ContainsFunc(saved.Tuners, func(t SavedTuner) bool { return t.ReceiverID == heard.receiver })
		if tuning := h.tuning(heard); tuning != (Tuning{}) && !known {
			saved.Tuners = append(saved.Tuners, SavedTuner{heard.receiver, tuning})
		}
	}
	return saved
}

// tuning returns how to get back to what a source plays, or nothing if it isn't a tuner. mu is held.
func (h *House) tuning(s source) Tuning {
	i := slices.IndexFunc(h.devices, func(d *device) bool { return d.id == s.receiver })
	if s.input != yxc.InputTuner || i < 0 {
		return Tuning{}
	}
	now := tunerState(h.devices[i].live.tuner)
	switch {
	case now == nil:
		return Tuning{}
	case now.Band != yxc.BandDAB:
		return Tuning{Band: now.Band, Frequency: now.Frequency}
	case now.Preset > 0: // Other stations of DAB have no address.
		return Tuning{Band: now.Band, Preset: now.Preset}
	}
	return Tuning{}
}

// RestoreRequest asks to put zones back.
type RestoreRequest struct {
	To Saved
	// Since is what the action that is undone left behind. Zones that changed since then are left alone. Nil
	// restores all of them.
	Since *Saved
	// Volumes also restores volume and mute.
	Volumes bool
	// Music lists the receivers in To whose music from yamusi should go on. Their zones are connected again, and
	// the caller starts the music. Zones that heard the server input of others become silent.
	Music []string
}

// Restored is what Restore did.
type Restored struct {
	// Music has a move for each entry of RestoreRequest.Music that zones can hear again.
	Music []Move
	// Skipped are zones that someone changed in the meantime, or that can't go back without changing others.
	Skipped []string
	Failed  []ZoneProblem
	// Results are what was done, step by step. Their Moves and Ended count like those of any action, in this order. A
	// step that let zones hear yamusi's music again has a Route, which is also in Music.
	Results []*Result
}

// Restore puts zones back: power, input, links, volume, and the station of a tuner. It never changes other zones.
func (h *House) Restore(ctx context.Context, req RestoreRequest) (*Restored, error) {
	out := &Restored{}
	var off, silent []string
	groups := map[source][]string{}
	var order []source
	var zones []SavedZone
	for _, z := range req.To.Zones {
		if !h.stillOurs(z.ID, req.Since) {
			out.Skipped = append(out.Skipped, z.ID)
			continue
		}
		zones = append(zones, z)
		s := source{z.ReceiverID, z.Source}
		switch {
		case !z.On:
			off = append(off, z.ID)
		case s == (source{}), s.input == yxc.InputServer && !slices.Contains(req.Music, s.receiver):
			silent = append(silent, z.ID)
		default:
			if groups[s] == nil {
				order = append(order, s)
			}
			groups[s] = append(groups[s], z.ID)
		}
	}
	w := h.snapshot()
	order = slices.DeleteFunc(order, func(s source) bool {
		// A zone can have heard an input of another receiver, where it doesn't play anymore.
		lost := s.input != yxc.InputServer && len(candidates(w, union(groups[s], w.listeners(s)), s.input, s.receiver)) == 0
		if lost {
			silent = append(silent, groups[s]...)
		}
		return lost
	})
	if req.Volumes {
		// While the zones are on: they take no volume in standby.
		h.restoreVolumes(ctx, zones)
	}
	// First silence, so that these zones aren't in the way of the others.
	var steps []restoreStep
	for _, part := range []ReleaseRequest{{ZoneIDs: off, Off: true}, {ZoneIDs: silent}} {
		if len(part.ZoneIDs) > 0 {
			steps = append(steps, restoreStep{zones: part.ZoneIDs, run: func() (*Result, error) { return h.Release(ctx, part) }})
		}
	}
	for _, s := range order {
		connect := ConnectRequest{ZoneIDs: groups[s], Input: s.input, ReceiverID: s.receiver}
		if s.input == yxc.InputServer {
			connect.ReceiverID = "" // Any receiver can play it, and this one may be in use by now.
		} else {
			connect.Keep = s.receiver // Others may hear it now, too.
		}
		steps = append(steps, restoreStep{zones: groups[s], source: s, run: func() (*Result, error) { return h.Connect(ctx, connect) }})
	}
	if err := out.run(steps); err != nil {
		return out, err
	}
	h.restoreTuners(ctx, req, zones)
	if req.Volumes {
		h.restoreVolumes(ctx, zones)
	}
	return out, nil
}

// restoreStep puts some of the zones back. source is what they heard, if that was something.
type restoreStep struct {
	zones  []string
	source source
	run    func() (*Result, error)
}

// run does all steps. They can be in each other's way: a receiver can't leave an input while zones that belong to
// another step still hear it through a link. So those that don't work yet come again after the others.
func (o *Restored) run(steps []restoreStep) error {
	for {
		var blocked []restoreStep
		for _, step := range steps {
			result, err := step.run()
			if _, isQuestion := errors.AsType[*model.Conflict](err); isQuestion && result == nil {
				blocked = append(blocked, step)
				continue
			}
			if err := o.note(step.zones, result, err); err != nil {
				return err
			}
			if err == nil && step.source.input == yxc.InputServer {
				o.Music = append(o.Music, Move{From: step.source.receiver, Route: *result.Route})
			}
		}
		if len(blocked) == 0 {
			return nil
		}
		if len(blocked) == len(steps) {
			for _, step := range blocked {
				o.Skipped = append(o.Skipped, step.zones...)
			}
			return nil
		}
		steps = blocked
	}
}

// note collects the outcome of one part. Only a problem that ends everything is returned.
func (o *Restored) note(zones []string, result *Result, err error) error {
	if result != nil {
		o.Results = append(o.Results, result)
	}
	if _, ok := errors.AsType[*model.Conflict](err); ok {
		o.Skipped = append(o.Skipped, zones...)
		return nil
	}
	switch {
	case errors.Is(err, ErrSuperseded), errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	case err != nil:
		// Such as a receiver that is off. The others can still go back.
		_, reason, _ := strings.Cut(err.Error(), ": ")
		for _, id := range zones {
			o.Failed = append(o.Failed, ZoneProblem{ZoneID: id, Text: sentence(reason)})
		}
		return nil
	}
	o.Failed = append(o.Failed, result.Failed...)
	return nil
}

// stillOurs reports whether a zone is as an action left it.
func (h *House) stillOurs(id string, since *Saved) bool {
	if since == nil {
		return true
	}
	now := h.Save([]string{id})
	i := slices.IndexFunc(since.Zones, func(z SavedZone) bool { return z.ID == id })
	if i < 0 || len(now.Zones) == 0 {
		return i < 0 // Nothing is known about it, so nobody can have changed it.
	}
	was, is := since.Zones[i], now.Zones[0]
	return was.On == is.On && was.ReceiverID == is.ReceiverID && was.Source == is.Source && (was.Theirs || !is.Theirs)
}

// restoreTuners goes back to the stations that zones heard, unless somebody chose another one since, or other zones hear
// the tuner now.
func (h *House) restoreTuners(ctx context.Context, req RestoreRequest, zones []SavedZone) {
	for _, t := range req.To.Tuners {
		s := source{t.ReceiverID, yxc.InputTuner}
		var back []string
		for _, z := range zones {
			if z.On && (source{z.ReceiverID, z.Source}) == s {
				back = append(back, z.ID)
			}
		}
		hear := h.snapshot().listeners(s)
		if len(hear) == 0 || len(without(hear, back)) > 0 {
			continue
		}
		if d, err := h.find(t.ReceiverID); err != nil || h.readTuner(ctx, d) != nil {
			continue
		}
		h.mu.Lock()
		now := h.tuning(s)
		h.mu.Unlock()
		changed := false
		if req.Since != nil {
			i := slices.IndexFunc(req.Since.Tuners, func(was SavedTuner) bool { return was.ReceiverID == t.ReceiverID })
			changed = i >= 0 && req.Since.Tuners[i].Tuning != now
		}
		if now == t.Tuning || changed {
			continue
		}
		if err := h.Tune(ctx, t.ReceiverID, t.Tuning); err != nil {
			h.log.Warn("couldn't restore the station of a tuner", "receiver", t.ReceiverID, "error", err)
		}
	}
}

func (h *House) restoreVolumes(ctx context.Context, zones []SavedZone) {
	for _, z := range zones {
		h.mu.Lock()
		d, state := h.zoneState(z.ID)
		h.mu.Unlock()
		if d == nil || state.status == nil || !state.status.IsOn() {
			continue
		}
		_, key, _ := strings.Cut(z.ID, ".")
		if z.Volume != nil && state.status.Volume != nil && *state.status.Volume != *z.Volume {
			features, _ := d.features.Zone(key)
			s := volumeRange(features)
			exact := float64(*z.Volume-s.min) * 100 / float64(s.max-s.min)
			if err := h.setVolume(ctx, z.ID, exact); err != nil {
				h.log.Warn("couldn't restore a volume", "zone", z.ID, "error", err)
			}
		}
		if state.status.Mute != nil && *state.status.Mute != z.Muted {
			if err := h.SetMute(ctx, []string{z.ID}, z.Muted); err != nil {
				h.log.Warn("couldn't restore mute", "zone", z.ID, "error", err)
			}
		}
	}
}
