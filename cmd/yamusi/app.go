package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"
	"sync"

	"github.com/ethanpil/yamusi/internal/api"
	"github.com/ethanpil/yamusi/internal/config"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/store"
	"github.com/ethanpil/yamusi/internal/web"
)

// services are the packages behind the API's features. In the zero value they are all nil, which
// is enough to describe the API.
type services struct{}

// features lists the API's feature routes. The server and the OpenAPI document both use it, so
// they can't disagree.
func (services) features() []api.Feature {
	return nil
}

// app is the assembled server.
type app struct {
	handler http.Handler
	store   *store.Store
	// background are jobs that run until their context ends.
	background []func(context.Context)
}

// newApp opens the database and connects the packages. The caller must close the app.
func newApp(ctx context.Context, cfg *config.Config, log *slog.Logger) (_ *app, err error) {
	db, err := store.Open(ctx, filepath.Join(cfg.DataDir, store.FileName), store.WithLog(log))
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, db.Close())
		}
	}()
	if err := api.SeedPassword(ctx, db, string(cfg.AdminPassword)); err != nil {
		return nil, err
	}
	webApp, err := web.New()
	if err != nil {
		return nil, err
	}

	hub := api.NewHub(currentState(db), log)
	handler, err := api.New(api.Options{
		Store:    db,
		Log:      log,
		Hub:      hub,
		Version:  version,
		Web:      webApp,
		Features: services{}.features(),

		AllowedHosts:   cfg.AllowedHosts,
		TrustedProxies: cfg.TrustedProxies,
	})
	if err != nil {
		return nil, fmt.Errorf("prepare the API: %w", err)
	}
	return &app{handler: handler, store: db, background: []func(context.Context){hub.Run}}, nil
}

// start runs the background jobs. The returned function waits for them to end.
func (a *app) start(ctx context.Context) (wait func()) {
	var jobs sync.WaitGroup
	for _, job := range a.background {
		jobs.Go(func() { job(ctx) })
	}
	return jobs.Wait
}

func (a *app) close() error { return a.store.Close() }

// currentState describes the house from the database alone.
func currentState(db *store.Store) api.StateFunc {
	return func(ctx context.Context) (model.State, error) {
		groups, err := db.Groups(ctx)
		if err != nil {
			return model.State{}, err
		}
		return model.State{
			Receivers: []model.Receiver{},
			Groups:    groups,
			Streams:   []model.Stream{},
			Resumable: []model.Resumable{},
			Notices:   []model.Notice{},
		}, nil
	}
}
