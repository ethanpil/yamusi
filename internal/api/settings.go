package api

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/store"
)

type settingsBody struct{ Body model.Settings }

func settingsRoutes(s *store.Store, hub *Hub) Feature {
	return func(api huma.API) {
		huma.Register(api, huma.Operation{
			OperationID: "get-settings", Method: http.MethodGet, Path: "/settings",
			Summary: "Get the general settings", Tags: []string{"Settings"},
		}, func(ctx context.Context, _ *struct{}) (*settingsBody, error) {
			settings, err := store.GeneralSettings.Get(ctx, s)
			if err != nil {
				return nil, err
			}
			return &settingsBody{settings}, nil
		})

		huma.Register(api, huma.Operation{
			OperationID: "set-settings", Method: http.MethodPut, Path: "/settings",
			Summary: "Replace the general settings", Tags: []string{"Settings"},
		}, func(ctx context.Context, in *settingsBody) (*settingsBody, error) {
			if err := store.GeneralSettings.Set(ctx, s, in.Body); err != nil {
				return nil, err
			}
			hub.Changed(model.TopicSettings)
			return in, nil
		})
	}
}
