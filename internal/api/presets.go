package api

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ethanpil/yamusi/internal/house"
	"github.com/ethanpil/yamusi/internal/model"
)

// Presets registers the routes for the presets that receivers keep. They are played like everything else.
func Presets(h *house.House) Feature {
	return func(api huma.API) {
		list := receiverOp(http.MethodGet, "/{id}/presets", "list-receiver-presets", "List what is stored in a receiver")
		list.Description = "To play one, use the play route with an item of the kind preset. " +
			"A changed event with the topic presets says that the list changed."
		huma.Register(api, list, func(ctx context.Context, in *ItemInput) (*body[model.ReceiverPresets], error) {
			return answer(h.Presets(ctx, in.ID))
		})

		store := receiverOp(http.MethodPut, "/{id}/presets/{number}", "store-receiver-preset", "Store what a receiver plays by itself")
		store.Description = "This replaces what was stored under the number. Receivers can't store yamusi's own music."
		huma.Register(api, store, func(ctx context.Context, in *PresetInput) (*struct{}, error) {
			return nil, h.StorePreset(context.WithoutCancel(ctx), in.ID, in.Number)
		})
	}
}
