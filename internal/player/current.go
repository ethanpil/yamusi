package player

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/ethanpil/yamusi/internal/house"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
	"github.com/ethanpil/yamusi/internal/store"
)

// Playing is something that zones hear together.
type Playing struct {
	ZoneIDs []string
	// Item starts it again from the beginning. It is nil if yamusi can't do that, such as for Spotify.
	Item *model.PlayItem
	// Name is that of the item, or of the source.
	Name string
}

// Current returns what the zones play now, for scenes and schedules. Silence is left out.
func (p *Player) Current(ctx context.Context, zoneIDs []string) ([]Playing, error) {
	p.mu.Lock()
	streams, others, err := p.playing(ctx, zoneIDs)
	var list []Playing
	for _, s := range streams {
		one := Playing{ZoneIDs: slices.Clone(s.route.ZoneIDs), Name: cmp.Or(s.from, s.show.Title)}
		if s.item.Kind != "" && s.item.Kind != "announcement" {
			item := s.item
			item.StartTrackID, item.StartEntryID = "", ""
			item.Shuffle = s.queue != nil && s.queue.shuffle
			one.Item = &item
		}
		list = append(list, one)
	}
	p.mu.Unlock()
	if err != nil {
		return nil, err
	}
	for _, o := range others {
		list = append(list, p.foreignItem(ctx, o))
	}
	for i := range list {
		if item := list[i].Item; item != nil && list[i].Name == "" {
			if list[i].Name, err = p.store.ItemName(ctx, *item); err != nil {
				list[i].Item = nil // Its song is gone.
			}
		}
	}
	return list, nil
}

// foreignItem describes what a receiver plays by itself.
func (p *Player) foreignItem(ctx context.Context, o house.Source) Playing {
	one := Playing{ZoneIDs: o.ZoneIDs, Name: p.inputName(o.ReceiverID, o.Input)}
	switch t := o.Stream.Tuner; {
	case o.Input == yxc.InputTuner:
		// Only a preset leads back to a station of DAB.
		if t != nil && (t.Band != yxc.BandDAB || t.Preset > 0) {
			id, tuning := o.ReceiverID+":"+t.Band+":"+strconv.Itoa(t.Frequency), house.Tuning{Band: t.Band, Frequency: t.Frequency}
			if t.Band == yxc.BandDAB {
				id, tuning = o.ReceiverID+":preset:"+strconv.Itoa(t.Preset)+":"+t.Band, house.Tuning{Band: t.Band, Preset: t.Preset}
			}
			one.Item, one.Name = &model.PlayItem{Kind: "tuner", ID: id}, p.house.TuningName(ctx, o.ReceiverID, tuning)
		}
	case !o.Network:
		one.Item = &model.PlayItem{Kind: "input", ID: o.ReceiverID + "." + o.Input}
	}
	return one
}

// inputName is the name of an input, or its ID if no zone has it. An empty receiverID means any.
func (p *Player) inputName(receiverID, input string) string {
	for _, r := range p.house.Receivers() {
		if receiverID != "" && r.ID != receiverID {
			continue
		}
		for _, z := range r.Zones {
			for _, in := range z.Inputs {
				if in.ID == input {
					return in.Name
				}
			}
		}
	}
	return input
}

// CheckZones returns store.ErrInvalid, with a reason for people, if zones can never hear an item because it doesn't leave
// its receiver, or because none of its receiver's zones is there to send it. name is what the item is called. What isn't
// known, such as a preset of a receiver that is away, is no error.
func (p *Player) CheckZones(ctx context.Context, item model.PlayItem, name string, zoneIDs []string) error {
	var receiverID, input string
	switch item.Kind {
	case "input":
		// Without a receiver, it is the input of any.
		receiverID, input, _ = strings.Cut(item.ID, ".")
	case "tuner":
		receiverID, _, _ = strings.Cut(item.ID, ":")
		input = yxc.InputTuner
	case "preset":
		receiverID, _, _ = strings.Cut(item.ID, ":")
	default:
		return nil
	}
	receiver, err := p.house.Receiver(receiverID)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return nil
	case err != nil:
		return err
	}
	if !slices.ContainsFunc(zoneIDs, func(id string) bool {
		zone, err := p.house.Zone(id)
		return err == nil && zone.ReceiverID != receiverID
	}) {
		return nil
	}
	if item.Kind == "preset" { // Only the receiver knows its input.
		_, preset, err := p.house.Preset(ctx, item.ID)
		if err != nil {
			return ctx.Err()
		}
		input = preset.Input
	}
	plays := slices.ContainsFunc(zoneIDs, func(id string) bool { return receiverOf(id) == receiverID })
	for _, zone := range receiver.Zones {
		for _, in := range zone.Inputs {
			switch name := model.Isolated(cmp.Or(name, in.Name)); {
			case in.ID != input:
			case !in.Linkable:
				return invalid(name + " only plays on " + model.Isolated(receiver.Name) + ". Choose other zones")
			case !plays:
				return invalid(name + " needs a zone of " + model.Isolated(receiver.Name) + ". Choose one, too")
			}
		}
	}
	return nil
}

// Name checks that an item can be played, and returns what it is called. It is store.ErrNotFound if it is gone, and
// store.ErrInvalid with a reason for people if it makes no sense. It can ask receivers and Radio Browser.
func (p *Player) Name(ctx context.Context, item model.PlayItem) (string, error) {
	switch item.Kind {
	case "input":
		receiverID, input, ok := strings.Cut(item.ID, ".")
		if !ok {
			receiverID, input = "", item.ID
		}
		if input == yxc.InputServer {
			return "", invalid("choose music to play instead")
		}
		for _, r := range p.house.Receivers() {
			known := func(z model.Zone) bool {
				return slices.ContainsFunc(z.Inputs, func(in model.Input) bool { return in.ID == input })
			}
			if (receiverID == "" || r.ID == receiverID) && slices.ContainsFunc(r.Zones, known) {
				return p.inputName(receiverID, input), nil
			}
		}
		return "", gone("find an input")
	case "tuner":
		receiverID, tuning, err := house.ParseTuning(item.ID)
		if err != nil {
			return "", err
		}
		if err := p.house.CheckTuning(ctx, receiverID, tuning); err != nil {
			return "", err
		}
		return p.house.TuningName(ctx, receiverID, tuning), nil
	case "preset", "station":
		program, err := p.resolve(ctx, item)
		if err != nil {
			return "", err
		}
		return program.From, nil
	case "announcement":
		return "", invalid("choose something else to play")
	}
	if _, ok := p.resolvers[item.Kind]; !ok {
		return "", invalid("choose something to play")
	}
	return p.store.ItemName(ctx, item)
}
