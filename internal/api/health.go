package api

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ethanpil/yamusi/internal/store"
)

// HealthPath is where the healthcheck command asks.
const HealthPath = BasePath + "/health"

type healthOutput struct {
	Body struct {
		Status string `json:"status" enum:"ok"`
	}
}

func healthRoutes(s *store.Store) Feature {
	return func(api huma.API) {
		huma.Register(api, huma.Operation{
			OperationID: "get-health", Method: http.MethodGet, Path: "/health",
			Summary: "Check that yamusi works", Tags: []string{"System"},
		}, func(ctx context.Context, _ *struct{}) (*healthOutput, error) {
			if err := s.Ping(ctx); err != nil {
				logFrom(ctx).Error("the database doesn't answer", "error", err)
				return nil, huma.Error503ServiceUnavailable("The database isn't responding. Check the server log.")
			}
			out := &healthOutput{}
			out.Body.Status = "ok"
			return out, nil
		})
	}
}
