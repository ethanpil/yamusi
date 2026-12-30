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
	"github.com/ethanpil/yamusi/internal/library"
	"github.com/ethanpil/yamusi/internal/library/artwork"
	"github.com/ethanpil/yamusi/internal/library/tags"
	"github.com/ethanpil/yamusi/internal/media"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/store"
	"github.com/ethanpil/yamusi/internal/web"
)

// services are the packages behind the API's features. In the zero value they are all nil, which
// is enough to describe the API.
type services struct {
	library api.LibraryServices
}

// features lists the API's feature routes. The server and the OpenAPI document both use it, so
// they can't disagree.
func (s services) features() []api.Feature {
	return []api.Feature{api.Library(s.library)}
}

// app is the assembled server.
type app struct {
	handler http.Handler
	store   *store.Store
	media   *media.Server
	// background are jobs that run until their context ends.
	background []func(context.Context)
}

// newApp opens the database and connects the packages. The caller must close the app, after telling
// media where the server listens.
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
	songs, err := newLibrary(ctx, cfg, db, hub, log)
	if err != nil {
		return nil, err
	}
	mediaServer, err := newMedia(ctx, cfg, db, songs.Artwork, log)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, mediaServer.Close())
		}
	}()
	handler, err := api.New(api.Options{
		Store:    db,
		Log:      log,
		Hub:      hub,
		Version:  version,
		Web:      webApp,
		Media:    mediaServer,
		Features: services{library: songs}.features(),

		AllowedHosts:   cfg.AllowedHosts,
		TrustedProxies: cfg.TrustedProxies,
	})
	if err != nil {
		return nil, fmt.Errorf("prepare the API: %w", err)
	}
	return &app{handler: handler, store: db, media: mediaServer, background: []func(context.Context){
		hub.Run, songs.Library.Run, songs.Artwork.Run,
		func(ctx context.Context) {
			// Radio streams never end by themselves, and would hold up the shutdown.
			<-ctx.Done()
			if err := mediaServer.Close(); err != nil {
				log.Warn("couldn't stop media cleanly", "error", err)
			}
		},
	}}, nil
}

// newLibrary connects the scanner and the pictures with each other and with the clients.
func newLibrary(ctx context.Context, cfg *config.Config, db *store.Store, hub *api.Hub, log *slog.Logger) (api.LibraryServices, error) {
	reader := tags.NewReader(cfg.FFprobe, log)
	changed := func() { hub.Changed(model.TopicLibrary) }
	pictures := artwork.New(artwork.Options{
		Store: db, Reader: reader, Dir: filepath.Join(cfg.DataDir, "cache", "art"), Log: log, Version: version,
		OnFound: func(string) { changed() },
	})
	scanner, err := library.New(ctx, library.Options{
		Store: db, Reader: reader, DataDir: cfg.DataDir, Log: log, MusicDirs: cfg.MusicDirs,
		OnProgress: hub.Scan,
		OnPictures: pictures.Renew,
		OnChanged: func() {
			pictures.Invalidate()
			changed()
		},
	})
	if err != nil {
		return api.LibraryServices{}, err
	}
	return api.LibraryServices{Store: db, Library: scanner, Artwork: pictures, Hub: hub}, nil
}

func newMedia(ctx context.Context, cfg *config.Config, db *store.Store, pictures *artwork.Service, log *slog.Logger) (*media.Server, error) {
	secret, err := media.LoadSecret(ctx, db)
	if err != nil {
		return nil, err
	}
	return media.New(media.Options{
		Secret: secret, DataDir: cfg.DataDir, MediaURL: cfg.MediaURL, HTTPAddr: cfg.HTTPAddr, FFmpeg: cfg.FFmpeg,
		Tracks: db, Art: receiverArt{pictures}, Log: log,
	})
}

// receiverArt gives receivers the same pictures that the web app shows.
type receiverArt struct{ pictures *artwork.Service }

func (a receiverArt) Art(ctx context.Context, kind, id string, maxSize int) ([]byte, error) {
	kinds := map[string]artwork.Kind{media.ArtTrack: artwork.Track, media.ArtAlbum: artwork.Album}
	of, ok := kinds[kind]
	if !ok {
		return nil, fmt.Errorf("find art of a %s: %w", kind, store.ErrNotFound)
	}
	picture, err := a.pictures.Get(ctx, of, id, maxSize)
	return picture.Data, err
}

// start runs the background jobs. The returned function waits for them to end.
func (a *app) start(ctx context.Context) (wait func()) {
	var jobs sync.WaitGroup
	for _, job := range a.background {
		jobs.Go(func() { job(ctx) })
	}
	return jobs.Wait
}

func (a *app) close() error { return errors.Join(a.media.Close(), a.store.Close()) }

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
