package player

import (
	"context"
	"errors"
	"strings"

	"github.com/ethanpil/yamusi/internal/house"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

// resolvePreset plays a receiver preset. Its ID is <receiver ID>:<number>.
func (p *Player) resolvePreset(ctx context.Context, item model.PlayItem) (*Program, error) {
	receiverID, preset, err := p.house.Preset(ctx, item.ID)
	if err != nil {
		return nil, err
	}
	return &Program{
		From: preset.Name, ReceiverID: receiverID, Input: preset.Input,
		Then: func(ctx context.Context, route house.Route) error {
			return p.house.RecallPreset(ctx, route.LeaderZoneID, preset.Number)
		},
	}, nil
}

// resolveTuner plays a station on a receiver's tuner. house.ParseTuning explains the ID.
func (p *Player) resolveTuner(ctx context.Context, item model.PlayItem) (*Program, error) {
	receiverID, tuning, err := house.ParseTuning(item.ID)
	if err != nil {
		return nil, err
	}
	return p.tuneIn(ctx, receiverID, tuning)
}

func (p *Player) tuneIn(ctx context.Context, receiverID string, tuning house.Tuning) (*Program, error) {
	if err := p.house.CheckTuning(ctx, receiverID, tuning); err != nil {
		return nil, err
	}
	return &Program{
		ReceiverID: receiverID, Input: yxc.InputTuner,
		Then: func(ctx context.Context, _ house.Route) error { return p.house.Tune(ctx, receiverID, tuning) },
	}, nil
}

// TuneRequest asks for a station of a receiver's tuner in the selected zones.
type TuneRequest struct {
	ReceiverID string
	ZoneIDs    []string
	house.Tuning
	// Resolve is the ID of the chosen option of an earlier *model.Conflict, or house.ResolveAuto.
	Resolve string
}

// Tune changes what a tuner plays. All zones that hear it get the same, so if some of them aren't selected, it asks first.
// If a selected zone doesn't hear the tuner yet, this is like Play.
func (p *Player) Tune(ctx context.Context, req TuneRequest) (*Outcome, error) {
	if err := p.available(); err != nil {
		return nil, err
	}
	program, err := p.tuneIn(ctx, req.ReceiverID, req.Tuning)
	if err != nil {
		return nil, err
	}
	// An answer can be older than the choice of the tuner in these zones. Zones that it leaves out would hear the change now.
	skipped := house.Skipped(req.Resolve)
	if req.ZoneIDs = without(req.ZoneIDs, skipped); len(req.ZoneIDs) == 0 {
		return nil, invalid("choose a zone")
	}
	p.house.Refresh(ctx, req.ReceiverID)
	hear, err := p.tuned(ctx, req)
	if conflict, ok := errors.AsType[*model.Conflict](err); ok && len(skipped) > 0 {
		// The next answer keeps this one, or both questions would come again and again.
		for i := range conflict.Options {
			conflict.Options[i].ID += ";skip:" + strings.Join(skipped, ",")
		}
	}
	if err != nil {
		return nil, err
	}
	if len(without(req.ZoneIDs, hear)) == 0 {
		return &Outcome{}, p.house.Tune(ctx, req.ReceiverID, req.Tuning)
	}
	if req.Step != "" {
		return nil, invalid("choose the tuner in this zone first")
	}
	return p.Play(ctx, PlayRequest{ZoneIDs: req.ZoneIDs, Program: program, Resolve: req.Resolve})
}

// tuned returns the zones that hear the tuner. If all selected ones are among them, it asks about the others.
func (p *Player) tuned(ctx context.Context, req TuneRequest) (hear []string, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	_, others, err := p.playing(ctx, req.ZoneIDs)
	if err != nil {
		return nil, err
	}
	for _, o := range others {
		if o.ReceiverID == req.ReceiverID && o.Input == yxc.InputTuner {
			hear = o.ZoneIDs
		}
	}
	if len(without(req.ZoneIDs, hear)) == 0 {
		if conflict := p.together(commandTune, req.ZoneIDs, req.Resolve, hear); conflict != nil {
			return nil, conflict
		}
	}
	return hear, nil
}
