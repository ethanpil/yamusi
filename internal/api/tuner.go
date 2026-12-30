package api

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ethanpil/yamusi/internal/house"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/player"
)

// TuneInput chooses a station. It takes a preset, a step, or a band with or without a frequency.
type TuneInput struct {
	ZonesInput
	ResolveInput
	Band      string `json:"band,omitempty" enum:"am,fm,dab" doc:"Alone, it goes to the last station of the band"`
	Frequency int    `json:"frequency,omitempty" minimum:"0" doc:"kHz, together with band"`
	Preset    int    `json:"preset,omitempty" minimum:"0" doc:"Number of a tuner preset. Send its band, too"`
	Step      string `json:"step,omitempty" enum:"up,down,search_up,search_down,stop" doc:"Moves from the current station. stop ends a search"`
}

// PresetInput is the number of a preset of a receiver, in the path.
type PresetInput struct {
	ItemInput
	Number int `path:"number" minimum:"1" maximum:"1000"`
}

// Tuner registers the routes for the radio tuners of receivers.
func Tuner(h *house.House, p *player.Player) Feature {
	return func(api huma.API) {
		get := receiverOp(http.MethodGet, "/{id}/tuner", "get-tuner", "Get the bands and presets of a receiver's tuner")
		get.Description = "What it plays now is in the state, in tuner of the stream. The answer is 404 if the receiver has no tuner. " +
			"A changed event with the topic presets says that the presets changed."
		huma.Register(api, get, func(ctx context.Context, in *ItemInput) (*body[model.Tuner], error) {
			return answer(h.Tuner(ctx, in.ID))
		})

		tune := receiverOp(http.MethodPost, "/{id}/tuner/tune", "tune", "Play a station of a receiver's tuner in zones")
		tune.Description = "Zones that aren't on the tuner yet switch to it, except with step. " +
			"For the next and the previous preset, use next and previous of the control route."
		huma.Register(api, WithConflict(api, tune), func(ctx context.Context, in *struct {
			ItemInput
			Body TuneInput
		}) (*body[Outcome], error) {
			if err := in.Body.check(); err != nil {
				return nil, err
			}
			return outcome(p.Tune(context.WithoutCancel(ctx), player.TuneRequest{
				ReceiverID: in.ID, ZoneIDs: in.Body.ZoneIDs, Resolve: in.Body.Resolve,
				Tuning: house.Tuning{Band: in.Body.Band, Frequency: in.Body.Frequency, Preset: in.Body.Preset, Step: in.Body.Step},
			}))
		})

		store := receiverOp(http.MethodPut, "/{id}/tuner/presets/{number}", "store-tuner-preset", "Store the current station of a receiver's tuner")
		store.Description = "This replaces what was stored under the number."
		huma.Register(api, store, func(ctx context.Context, in *PresetInput) (*struct{}, error) {
			return nil, h.StoreTunerPreset(context.WithoutCancel(ctx), in.ID, in.Number)
		})
	}
}
