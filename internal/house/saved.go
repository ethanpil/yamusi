package house

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
	"github.com/ethanpil/yamusi/internal/store"
)

// Saved is what zones did at one moment. It can be kept as JSON.
type Saved struct {
	At    time.Time   `json:"at"`
	Zones []SavedZone `json:"zones"`
	// Tuners are the stations of the tuners that the zones heard.
	Tuners []SavedTuner `json:"tuners,omitempty"`
	// Parties has the party mode of each receiver of the zones, also if it is off.
	Parties []SavedParty `json:"parties,omitempty"`
}

// SavedParty is the party mode of a receiver. Ours says that yamusi turned it on.
type SavedParty struct {
	ReceiverID string `json:"receiverId"`
	On         bool   `json:"on,omitempty"`
	Ours       bool   `json:"ours,omitempty"`
}

func (s *Saved) party(receiverID string) SavedParty {
	for _, p := range s.Parties {
		if p.ReceiverID == receiverID {
			return p
		}
	}
	return SavedParty{}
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
	// Quiet is true if the source is a network service that didn't play, such as a station that was stopped.
	Quiet bool `json:"quiet,omitempty"`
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
		one.Quiet = h.stopped(r, heard)
		one.Muted = state.status.Mute != nil && *state.status.Mute
		if slices.Contains(hidden, one.Input) && z.earlier != "" {
			one.Input = z.earlier
		}
		saved.Zones = append(saved.Zones, one)
		saved.growParty(SavedParty{r.id, r.party, r.partyIsOurs})
		known := slices.ContainsFunc(saved.Tuners, func(t SavedTuner) bool { return t.ReceiverID == heard.receiver })
		if tuning := h.tuning(heard); tuning != (Tuning{}) && !known {
			saved.Tuners = append(saved.Tuners, SavedTuner{heard.receiver, tuning})
		}
	}
	return saved
}

// stopped reports whether a source is a network service that doesn't play now. listener is a receiver that hears it. mu is
// held.
func (h *House) stopped(listener *receiver, s source) bool {
	i := slices.IndexFunc(h.devices, func(d *device) bool { return d.id == s.receiver })
	if i < 0 || !listener.isNetwork(s.input) || h.owned[s.receiver] && s.input == yxc.InputServer {
		return false
	}
	play := h.devices[i].live.play
	return play != nil && (play.Input != s.input || slices.Contains([]string{yxc.PlaybackStop, yxc.PlaybackPause}, play.Playback))
}

// Grow adds the zones and tuners that s doesn't have yet. It reports whether there were any zones.
func (s *Saved) Grow(more Saved) bool {
	known := len(s.Zones)
	for _, z := range more.Zones {
		if !slices.ContainsFunc(s.Zones, func(old SavedZone) bool { return old.ID == z.ID }) {
			s.Zones = append(s.Zones, z)
		}
	}
	for _, t := range more.Tuners {
		if !slices.ContainsFunc(s.Tuners, func(old SavedTuner) bool { return old.ReceiverID == t.ReceiverID }) {
			s.Tuners = append(s.Tuners, t)
		}
	}
	for _, p := range more.Parties {
		s.growParty(p)
	}
	if s.At.IsZero() {
		s.At = more.At
	}
	return len(s.Zones) > known
}

// forget leaves out zones. It reports whether s had any of them. Others can still use the old list.
func (s *Saved) forget(zones []string) bool {
	known := len(s.Zones)
	s.Zones = slices.DeleteFunc(slices.Clone(s.Zones), func(z SavedZone) bool { return slices.Contains(zones, z.ID) })
	return len(s.Zones) < known
}

func (s *Saved) growParty(p SavedParty) {
	if !slices.ContainsFunc(s.Parties, func(old SavedParty) bool { return old.ReceiverID == p.ReceiverID }) {
		s.Parties = append(s.Parties, p)
	}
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
	// Music lists the receivers in To whose music from yamusi should go on. Their zones are connected again, and
	// the caller starts the music. Zones that heard the server input of others become silent.
	Music []string
	// Over is the receiver that played an announcement which is over, if Joined says that people added zones to it. They
	// follow the others now.
	Over string
	// Return is for callers with several requests for the same zones. Otherwise, it may be nil.
	Return *Return
}

// Joined reports whether zones besides the given ones hear the server input of a receiver.
func (h *House) Joined(receiverID string, zones []string) bool {
	w := h.snapshot()
	return len(w.zoneIDs(func(r *receiver, z *zone) bool {
		return !slices.Contains(zones, z.id) && w.source(r, z) == source{receiverID, yxc.InputServer}
	})) > 0
}

// Return looks after zones that go back to what they did, through all requests that this needs. See NewReturn.
type Return struct{ watch }

// NewReturn notes what zones do before they go back. From now on, somebody can choose something else there, and that counts.
func (h *House) NewReturn(zoneIDs []string) *Return {
	w := h.snapshot()
	usual := map[string][]string{}
	for _, id := range w.zoneIDs(func(r *receiver, z *zone) bool {
		return slices.Contains(zoneIDs, z.id) && r.online && z.input != "" && !z.guessed && !r.inParty(z)
	}) {
		_, z := w.zone(id)
		usual[id] = []string{z.plays()}
	}
	return &Return{watch{lasts: true, usual: usual}}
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
	back    *Return
}

// Restore puts zones back: power, input, links, party mode, and the station of a tuner. It never changes other zones. For volumes, see
// RestoreVolumes.
func (h *House) Restore(ctx context.Context, req RestoreRequest) (*Restored, error) {
	if req.Return == nil {
		var all []string
		for _, z := range req.To.Zones {
			all = append(all, z.ID)
		}
		req.Return = h.NewReturn(all)
	}
	out := &Restored{back: req.Return}
	var off, silent []string
	quiet := map[source]bool{}
	groups := map[source][]string{}
	var order []source
	var zones []SavedZone
	w := h.snapshot()
	for _, z := range req.To.Zones {
		if h.Changed(z.ID, req.Since) != Unchanged || req.partyChanged(w, z.ID) {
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
			quiet[s] = z.Quiet
			if groups[s] == nil {
				order = append(order, s)
			}
			groups[s] = append(groups[s], z.ID)
		}
	}
	wake := slices.Clone(silent)
	parties := req.parties(w, zones)
	var plain []string
	for _, p := range req.To.Parties {
		if !p.On {
			plain = append(plain, p.ReceiverID)
		}
	}
	order = slices.DeleteFunc(order, func(s source) bool {
		// A zone can have heard an input of another receiver, where it doesn't play anymore.
		lost := s.input != yxc.InputServer && len(candidates(w, union(groups[s], w.listeners(s)), s.input, s.receiver)) == 0
		if lost {
			silent = append(silent, groups[s]...)
		}
		return lost
	})
	// First silence, so that these zones aren't in the way of the others, and all at once, so that they aren't in each other's.
	var steps []restoreStep
	release := func(zones []string) restoreStep {
		hush := without(zones, off)
		return restoreStep{zones: zones, run: func() (*Result, error) {
			return h.Release(ctx, ReleaseRequest{ZoneIDs: zones, Off: true, hush: hush, party: parties, over: req.Over, back: req.Return})
		}}
	}
	if all := union(off, silent); len(all) > 0 {
		first := release(all)
		for _, id := range all {
			first.parts = append(first.parts, release([]string{id}))
		}
		steps = append(steps, first)
	}
	for _, s := range order {
		connect := ConnectRequest{
			ZoneIDs: groups[s], Input: s.input, ReceiverID: s.receiver, Quiet: quiet[s], plain: plain, Over: req.Over, Return: req.Return,
		}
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
	if err := h.wakeSilent(ctx, wake, req.Return, out); err != nil {
		return out, err
	}
	if err := h.restoreParties(ctx, req, parties, zones, out); err != nil {
		return out, err
	}
	h.restoreTuners(ctx, req, zones)
	return out, nil
}

// wakeSilent turns on zones that were on, although they played nothing. They can be off because something had to stop them.
// Those whose input could make a sound now stay off.
func (h *House) wakeSilent(ctx context.Context, zones []string, back *Return, out *Restored) error {
	w := h.snapshot()
	zones = slices.DeleteFunc(zones, func(id string) bool {
		awake := w.clone()
		r, z := awake.zone(id)
		if z == nil || !r.online || z.on {
			return true
		}
		z.on = true
		return z.input == "" && !r.inParty(z) || awake.sound(r, z) != source{}
	})
	if len(zones) == 0 {
		return nil
	}
	result, err := h.powerOn(ctx, zones, "", back)
	return out.note(zones, result, err)
}

// parties returns the receivers that were in party mode, unless somebody changed that since. zones are those to put back.
func (req RestoreRequest) parties(w *world, zones []SavedZone) (receivers []string) {
	for _, p := range req.To.Parties {
		r := w.receiver(p.ReceiverID)
		if p.On && r != nil && !req.partyMoved(r) && slices.ContainsFunc(zones, func(z SavedZone) bool { return strings.HasPrefix(z.ID, p.ReceiverID+".") }) {
			receivers = append(receivers, p.ReceiverID)
		}
	}
	return receivers
}

// partyMoved reports whether somebody turned party mode on or off since.
func (req RestoreRequest) partyMoved(r *receiver) bool {
	if req.Since == nil || !r.online || r.partyIsOurs {
		return false
	}
	i := slices.IndexFunc(req.Since.Parties, func(p SavedParty) bool { return p.ReceiverID == r.id })
	return i >= 0 && req.Since.Parties[i].On != r.party
}

// partyChanged reports whether that was a decision about a zone, because it takes part in party mode.
func (req RestoreRequest) partyChanged(w *world, id string) bool {
	r, z := w.zone(id)
	return z != nil && z.key != yxc.ZoneMain && z.party && isMusicZone(z.features) && req.partyMoved(r)
}

// RestoreParties is the last part of Restore, for zones that Restore didn't put back itself, because their music still played.
func (h *House) RestoreParties(ctx context.Context, req RestoreRequest) error {
	return h.restoreParties(ctx, req, req.parties(h.snapshot(), req.To.Zones), req.To.Zones, &Restored{})
}

// restoreParties turns party mode on again where it ended, if nobody hears a difference now. It comes last, because Main
// must be on and do what it did before.
func (h *House) restoreParties(ctx context.Context, req RestoreRequest, receivers []string, zones []SavedZone, out *Restored) error {
	for _, id := range receivers {
		r := h.snapshot().receiver(id)
		if r == nil || r.party {
			continue
		}
		var followers []string
		for _, z := range zones {
			if z.On && strings.HasPrefix(z.ID, id+".") {
				followers = append(followers, z.ID)
			}
		}
		result, err := h.change(ctx, union([]string{zoneID(r, yxc.ZoneMain)}, followers), "", manner{polite: true, back: req.Return}, func(w *world, ready []string) planner {
			back := without(followers, without(followers, ready))
			return func(choices) *draft { return planPartyBack(w, id, back, req.To.party(id).Ours) }
		})
		if errors.Is(err, store.ErrInvalid) {
			h.log.Debug("party mode stays off", "receiver", id, "error", err)
			continue // Somebody would notice.
		}
		if err := out.note(nil, result, err); err != nil {
			return err
		}
	}
	return nil
}

// restoreStep puts some of the zones back. source is what they heard, if that was something.
type restoreStep struct {
	zones  []string
	source source
	run    func() (*Result, error)
	// parts are the same in smaller steps, in case that a few of the zones can't go back.
	parts []restoreStep
}

// run does all steps. They can be in each other's way: a receiver can't leave an input while zones that belong to
// another step still hear it through a link. So those that don't work yet come again after the others, and in the end in parts.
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
			if err == nil && step.source.input == yxc.InputServer && result.Route != nil {
				o.Music = append(o.Music, Move{From: step.source.receiver, Route: *result.Route})
			}
		}
		if len(blocked) == 0 {
			return nil
		}
		if len(blocked) == len(steps) {
			i := slices.IndexFunc(blocked, func(step restoreStep) bool { return len(step.parts) > 1 })
			if i < 0 {
				for _, step := range blocked {
					o.Skipped = append(o.Skipped, step.zones...)
				}
				return nil
			}
			blocked = slices.Replace(blocked, i, i+1, blocked[i].parts...)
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
	case errors.Is(err, ErrSuperseded), errors.Is(err, ErrTesting), errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	case err != nil:
		// Such as a receiver that is off. The others can still go back.
		_, reason, _ := strings.Cut(err.Error(), ": ")
		if o.back != nil {
			zones = without(zones, o.back.taken)
		}
		for _, id := range zones {
			o.Failed = append(o.Failed, ZoneProblem{ZoneID: id, Text: model.Sentence(reason)})
		}
		return nil
	}
	o.Failed = append(o.Failed, result.Failed...)
	return nil
}

// Change says whether people changed a zone.
type Change int

const (
	// Unchanged also means that nothing was known about the zone, so there is nothing to compare.
	Unchanged Change = iota
	// ByPeople means that the zone does something else now.
	ByPeople
	// Unknown means that the receiver is offline now.
	Unknown
)

// Changed compares a zone with since, which is how yamusi left it, or nil.
func (h *House) Changed(id string, since *Saved) Change {
	if since == nil {
		return Unchanged
	}
	i := slices.IndexFunc(since.Zones, func(z SavedZone) bool { return z.ID == id })
	if i < 0 {
		return Unchanged
	}
	now := h.Save([]string{id})
	if len(now.Zones) == 0 {
		return Unknown
	}
	was, is := since.Zones[i], now.Zones[0]
	if was.On == is.On && was.ReceiverID == is.ReceiverID && was.Source == is.Source && (was.Theirs || !is.Theirs) {
		return Unchanged
	}
	return ByPeople
}

// restoreTuners goes back to the stations that zones heard, unless somebody chose another one since, or other zones hear
// the tuner now.
func (h *House) restoreTuners(ctx context.Context, req RestoreRequest, zones []SavedZone) {
	for _, t := range req.To.Tuners {
		s := source{t.ReceiverID, yxc.InputTuner}
		var back []string
		for _, z := range zones {
			if z.On && (source{z.ReceiverID, z.Source}) == s && !slices.Contains(req.Return.taken, z.ID) {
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

// RestoreVolumes gives zones that are on their volume and mute back, and changes nothing else about them.
func (h *House) RestoreVolumes(ctx context.Context, zones []SavedZone) {
	done, err := h.job()
	if err != nil {
		return
	}
	defer done()
	for _, z := range zones {
		h.mu.Lock()
		d, state := h.zoneState(z.ID)
		percent := 0.0
		if d != nil && z.Volume != nil {
			_, key, _ := strings.Cut(z.ID, ".")
			percent = d.percent(key, *z.Volume)
		}
		h.mu.Unlock()
		if d == nil || state.status == nil || !state.status.IsOn() {
			continue
		}
		if z.Volume != nil && state.status.Volume != nil && *state.status.Volume != *z.Volume {
			if err := h.setVolume(ctx, z.ID, percent); err != nil {
				h.log.Warn("couldn't restore a volume", "zone", z.ID, "error", err)
			}
		}
		if state.status.Mute != nil && *state.status.Mute != z.Muted {
			if err := h.setMute(ctx, []string{z.ID}, z.Muted); err != nil {
				h.log.Warn("couldn't restore mute", "zone", z.ID, "error", err)
			}
		}
	}
}

// RestoreVolume sets a zone back to the volume and mute in was, unless they aren't as in set anymore, because then
// somebody else changed them. done is false while the zone is off or offline, because it takes no volume then.
func (h *House) RestoreVolume(ctx context.Context, was, set SavedZone) (done bool, err error) {
	end, err := h.job()
	if err != nil {
		return false, err
	}
	defer end()
	h.mu.Lock()
	d, state := h.zoneState(was.ID)
	if d == nil {
		h.mu.Unlock()
		return true, nil // It was removed.
	}
	ready, percent := d.online && state.status != nil && state.status.IsOn(), 0.0
	if ready && was.Volume != nil {
		_, key, _ := strings.Cut(was.ID, ".")
		percent = d.percent(key, *was.Volume)
	}
	h.mu.Unlock()
	if !ready {
		return false, nil
	}
	now := h.Save([]string{was.ID})
	if len(now.Zones) == 0 {
		return false, nil
	}
	same := func(a, b *int) bool { return a != nil && b != nil && *a == *b }
	if is := now.Zones[0].Volume; was.Volume != nil && same(is, set.Volume) && !same(is, was.Volume) {
		if err := h.setVolume(ctx, was.ID, percent); err != nil {
			return false, err
		}
	}
	if is := now.Zones[0].Muted; is == set.Muted && is != was.Muted {
		return true, h.setMute(ctx, []string{was.ID}, was.Muted)
	}
	return true, nil
}

// percent converts a raw volume of a zone exactly. House.mu is held.
func (d *device) percent(key string, raw int) float64 {
	features, _ := d.features.Zone(key)
	s := volumeRange(features)
	return float64(raw-s.min) * 100 / float64(s.max-s.min)
}
