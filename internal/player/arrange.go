package player

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/ethanpil/yamusi/internal/house"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/store"
)

// ArrangeRequest asks to turn off zones and to set volumes, and leaves the music in the others alone.
type ArrangeRequest struct {
	Off []string
	// Volumes are percentages by zone. Zones that are off keep theirs, and stay off.
	Volumes map[string]int
	Resolve string
}

// Arrange is for scenes that play nothing. Play does the same for those that do.
func (p *Player) Arrange(ctx context.Context, req ArrangeRequest) (*Outcome, error) {
	if err := p.available(); err != nil {
		return nil, err
	}
	volumes := p.withoutOff(req.Volumes)
	if len(req.Off) == 0 {
		out := &Outcome{}
		levels := p.setLevels(ctx, volumes, out)
		switch {
		case levels != nil:
			out.UndoID = p.remember(&Moment{levels: levels}, &house.Result{})
		case len(out.Failed) > 0:
			return nil, invalid("these zones don't work now. Check their power and network")
		case len(volumes) == 0:
			return nil, invalid("turn on a zone first")
		}
		return out, nil
	}
	a, err := p.begin(ctx, req.Off, claim{resolve: req.Resolve})
	if err != nil {
		return nil, err
	}
	defer a.end()
	before := a.moment(req.Off)
	result, err := p.house.Release(a.ctx, house.ReleaseRequest{ //nolint:contextcheck // a.ctx comes from ctx.
		ZoneIDs: req.Off, Off: true, Resolve: req.Resolve,
	})
	a.settleOrLeave(result, err, chosen(req.Off, req.Resolve))
	if err != nil {
		return nil, err
	}
	out := newOutcome(result)
	before.levels = p.setLevels(a.ctx, p.withoutOff(volumes), out) //nolint:contextcheck // As above. An answer can turn off more.
	out.UndoID = p.remember(before, result)
	return out, nil
}

// withoutOff leaves out zones that are off. Those that don't answer stay in, to be reported.
func (p *Player) withoutOff(volumes map[string]int) map[string]int {
	volumes = maps.Clone(volumes)
	maps.DeleteFunc(volumes, func(id string, _ int) bool {
		z, err := p.house.Zone(id)
		if err != nil {
			return true
		}
		r, err := p.house.Receiver(z.ReceiverID)
		return err != nil || r.Online && !z.Power
	})
	return volumes
}

// levels are the volumes that an action changed, before and after it.
type levels struct{ before, since house.Saved }

// setLevels sets volumes. It leaves out zones that failed already, and adds those that fail now. Without any change, it
// returns nil.
func (p *Player) setLevels(ctx context.Context, volumes map[string]int, out *Outcome) *levels {
	zones := slices.Sorted(maps.Keys(volumes))
	zones = slices.DeleteFunc(zones, func(id string) bool {
		if z, err := p.house.Zone(id); err != nil || !slices.Contains(z.Features, model.FeatureVolume) {
			return true
		}
		return slices.ContainsFunc(out.Failed, func(z house.ZoneProblem) bool { return z.ZoneID == id })
	})
	if len(zones) == 0 {
		return nil
	}
	before := p.house.Save(zones)
	errs := make([]error, len(zones))
	done := make(chan struct{})
	for i, id := range zones {
		go func() {
			errs[i] = p.house.SetVolume(ctx, id, volumes[id])
			done <- struct{}{}
		}()
	}
	for range zones {
		<-done
	}
	changed := map[string]bool{}
	for i, id := range zones {
		if errs[i] == nil {
			changed[id] = true
			continue
		}
		text := "couldn't change the volume"
		if errors.Is(errs[i], store.ErrInvalid) {
			_, text, _ = strings.Cut(errs[i].Error(), store.ErrInvalid.Error()+": ")
		}
		out.Failed = append(out.Failed, house.ZoneProblem{ZoneID: id, Text: model.Sentence(text)})
	}
	before.Zones = slices.DeleteFunc(before.Zones, func(z house.SavedZone) bool { return !changed[z.ID] })
	if len(before.Zones) == 0 {
		return nil
	}
	return &levels{before, p.house.Save(zones)}
}

// oldLevels are the volumes to bring back. woken are zones that were off, so they have to change before they go off again.
type oldLevels struct{ woken, others []house.SavedZone }

// oldLevels returns the volumes to go back to, without those that someone changed since.
func (p *Player) oldLevels(m *Moment) (back oldLevels) {
	l := m.levels
	if l == nil {
		return back
	}
	for _, was := range l.before.Zones {
		now := p.house.Save([]string{was.ID}).Zones
		i := slices.IndexFunc(l.since.Zones, func(z house.SavedZone) bool { return z.ID == was.ID })
		if i < 0 || len(now) == 0 || was.Volume == nil || now[0].Volume == nil || l.since.Zones[i].Volume == nil ||
			*now[0].Volume != *l.since.Zones[i].Volume {
			continue
		}
		was.Muted = now[0].Muted
		if slices.ContainsFunc(m.saved.Zones, func(z house.SavedZone) bool { return z.ID == was.ID && !z.On }) {
			back.woken = append(back.woken, was)
		} else {
			back.others = append(back.others, was)
		}
	}
	return back
}
