package api

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ethanpil/yamusi/internal/house"
	"github.com/ethanpil/yamusi/internal/model"
)

// SoundValue is the value of a sound setting: true or false, a whole number, or the ID of an option.
type SoundValue struct{ value any }

// Schema implements huma.SchemaProvider.
func (SoundValue) Schema(huma.Registry) *huma.Schema {
	schema := &huma.Schema{
		OneOf:       []*huma.Schema{{Type: huma.TypeBoolean}, {Type: huma.TypeInteger}, {Type: huma.TypeString}},
		Description: "true or false for a switch, a number for a slider, and the ID of an option for a choice",
	}
	schema.PrecomputeMessages()
	return schema
}

// MarshalJSON implements json.Marshaler.
func (v SoundValue) MarshalJSON() ([]byte, error) { return json.Marshal(v.value) }

// UnmarshalJSON implements json.Unmarshaler.
func (v *SoundValue) UnmarshalJSON(data []byte) error { return json.Unmarshal(data, &v.value) }

// SoundControl is one sound setting, described so that clients can show it without knowing it.
type SoundControl struct {
	ID       string              `json:"id"`
	Name     string              `json:"name"`
	Kind     string              `json:"kind" enum:"switch,slider,choice"`
	Value    SoundValue          `json:"value"`
	Min      int                 `json:"min" doc:"For sliders. Values below 0 are possible"`
	Max      int                 `json:"max"`
	Step     int                 `json:"step"`
	Options  []model.SoundOption `json:"options" doc:"For choices"`
	Disabled bool                `json:"disabled" doc:"The receiver takes no change now, such as while the zone is off"`
}

// SoundSettings are the sound settings of a zone.
type SoundSettings struct {
	Controls []SoundControl `json:"controls" doc:"What the zone has, in the order to show it"`
}

// SoundInput changes a sound setting.
type SoundInput struct {
	Value SoundValue `json:"value"`
}

// Sound registers the routes for the sound settings of zones.
func Sound(h *house.House) Feature {
	return func(api huma.API) {
		get := zoneOp(http.MethodGet, "/{id}/sound", "get-zone-sound", "Get the sound settings that a zone has")
		get.Description = "Fetch them again when soundVersion of the zone changes, such as after somebody used the remote control."
		huma.Register(api, get, func(_ context.Context, in *ItemInput) (*body[SoundSettings], error) {
			controls, err := h.Sound(in.ID)
			if err != nil {
				return nil, err
			}
			out := SoundSettings{Controls: []SoundControl{}}
			for _, c := range controls {
				out.Controls = append(out.Controls, SoundControl{
					ID: c.ID, Name: c.Name, Kind: c.Kind, Value: SoundValue{c.Value}, Min: c.Min, Max: c.Max, Step: c.Step,
					Options: append([]model.SoundOption{}, c.Options...), Disabled: c.Disabled,
				})
			}
			return &body[SoundSettings]{out}, nil
		})

		set := zoneOp(http.MethodPut, "/{id}/sound/{control}", "set-zone-sound", "Change a sound setting of a zone")
		set.Description = "Sliders can send every step without waiting for the answer. The latest one counts."
		huma.Register(api, set, func(ctx context.Context, in *struct {
			ItemInput
			Control string `path:"control" maxLength:"100" doc:"ID of the control"`
			Body    SoundInput
		}) (*struct{}, error) {
			return nil, h.SetSound(ctx, in.ID, in.Control, in.Body.Value.value)
		})
	}
}
