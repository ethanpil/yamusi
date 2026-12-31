package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
	_ "time/tzdata" // Schedules need the time zone in TZ, also on computers without a list of them.

	"github.com/ethanpil/yamusi/internal/announce"
	"github.com/ethanpil/yamusi/internal/api"
	"github.com/ethanpil/yamusi/internal/backup"
	"github.com/ethanpil/yamusi/internal/config"
	"github.com/ethanpil/yamusi/internal/house"
	"github.com/ethanpil/yamusi/internal/library"
	"github.com/ethanpil/yamusi/internal/library/artwork"
	"github.com/ethanpil/yamusi/internal/library/tags"
	"github.com/ethanpil/yamusi/internal/media"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/events"
	"github.com/ethanpil/yamusi/internal/musiccast/upnp"
	"github.com/ethanpil/yamusi/internal/player"
	"github.com/ethanpil/yamusi/internal/playlist"
	"github.com/ethanpil/yamusi/internal/radio"
	"github.com/ethanpil/yamusi/internal/receivertest"
	"github.com/ethanpil/yamusi/internal/scene"
	"github.com/ethanpil/yamusi/internal/schedule"
	"github.com/ethanpil/yamusi/internal/store"
	"github.com/ethanpil/yamusi/internal/web"
)

// services are the packages behind the API's features. In the zero value they are all nil, which
// is enough to describe the API.
type services struct {
	library   api.LibraryServices
	house     api.HouseServices
	groups    api.GroupServices
	player    *player.Player
	radio     *radio.Service
	playlists *playlist.Service
	scenes    *scene.Service
	schedules *schedule.Service
	backup    *backup.Service
	search    api.SearchServices

	announcements *announce.Service
	tests         *receivertest.Service
}

// features lists the API's feature routes. The server and the OpenAPI document both use it, so
// they can't disagree.
func (s services) features() []api.Feature {
	return []api.Feature{
		api.Library(s.library), api.House(s.house), api.Sound(s.house.House),
		api.Tuner(s.house.House, s.player), api.Presets(s.house.House), api.Groups(s.groups),
		api.Playback(s.player), api.Stations(s.radio), api.Playlists(s.playlists),
		api.Scenes(s.scenes), api.Schedules(s.schedules), api.Backup(s.backup), api.Announcements(s.announcements),
		api.Search(s.search),
		api.ReceiverTest(s.tests),
	}
}

// app is the assembled server.
type app struct {
	handler http.Handler
	store   *store.Store
	media   *media.Server
	tests   *receivertest.Service
	// background are jobs that run until their context ends.
	background []func(context.Context)
}

// explainNoAccess adds what to do when yamusi may not use the data directory. In containers, that is
// the most common reason why it doesn't start. The IDs are -1 on Windows, which has none.
func explainNoAccess(err error, dir string, user, group int) error {
	switch {
	case !errors.Is(err, fs.ErrPermission):
		return err
	case user < 0:
		return fmt.Errorf("%w. Let your user read and write everything in %s", err, dir)
	default:
		return fmt.Errorf("%w. Let user ID %d (group ID %d) read and write everything in %s", err, user, group, dir)
	}
}

// newApp opens the database and connects the packages. The caller must close the app, after telling
// media where the server listens.
func newApp(ctx context.Context, cfg *config.Config, log *slog.Logger) (_ *app, err error) {
	db, err := store.Open(ctx, filepath.Join(cfg.DataDir, store.FileName), store.WithLog(log))
	if err != nil {
		return nil, explainNoAccess(err, cfg.DataDir, os.Getuid(), os.Getgid())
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

	state := &liveState{store: db}
	hub := api.NewHub(state.read, log)
	songs, err := newLibrary(ctx, cfg, db, state, hub, log)
	if err != nil {
		return nil, err
	}
	stations := radio.New(radio.Options{
		Store: db, Pictures: songs.Artwork, Log: log, Version: version,
		OnChange: func() { hub.Changed(model.TopicStations) },
	})
	playlists := playlist.New(playlist.Options{
		Store: db, Pictures: songs.Artwork,
		Queue:    func(streamID string) ([]string, error) { return state.player.TrackIDs(streamID) },
		OnChange: func() { hub.Changed(model.TopicPlaylists) },
	})
	mediaServer, err := newMedia(ctx, cfg, db, receiverArt{songs.Artwork, stations}, state, log)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, mediaServer.Close())
		}
	}()
	stations.SetMedia(mediaServer)
	if state.house, err = newHouse(ctx, cfg, db, state, hub, log); err != nil {
		return nil, err
	}
	state.player, err = player.New(ctx, player.Options{
		Store: db, House: state.house, Media: mediaServer, Log: log,
		LinkTracks: songs.Artwork.LinkTracks, SourceArt: api.SourceArtURL, OnChange: hub.StateChanged,
		Resolvers: map[string]player.Resolver{"station": stations, "playlist": playlists, "announcement": announce.Resolver(db, mediaServer)},
	})
	if err != nil {
		return nil, err
	}
	announcements := announce.New(ctx, announce.Options{
		Store: db, Player: state.player, House: state.house, Media: mediaServer, DataDir: cfg.DataDir, FFmpeg: cfg.FFmpeg, Log: log,
		OnChange: func() { hub.Changed(model.TopicAnnouncements) },
	})
	scenes := scene.New(scene.Options{
		Store: db, House: state.house, Player: state.player,
		OnChange: func() { hub.Changed(model.TopicScenes) },
	})
	schedules, err := schedule.New(ctx, schedule.Options{
		Store: db, Player: state.player, House: state.house, Scenes: scenes, Announcements: announcements, State: state.read, Log: log,
		OnChange: func() { hub.Changed(model.TopicSchedules) },
	})
	if err != nil {
		return nil, err
	}
	state.tests = receivertest.New(ctx, receivertest.Options{
		Store: db, House: state.house, Player: state.player, Schedules: schedules, Media: mediaServer, Log: log, Version: version,
		OnChange: func() { hub.Changed(model.TopicReceiverTest) }, OnState: hub.StateChanged,
	})
	handler, err := api.New(api.Options{
		Store:   db,
		Log:     log,
		Hub:     hub,
		Version: version,
		Web:     webApp,
		Media:   mediaServer,
		Features: services{
			library: songs,
			house:   api.HouseServices{Store: db, House: state.house, Player: state.player},
			groups:  api.GroupServices{Store: db, House: state.house, Hub: hub},
			player:  state.player,
			radio:   stations,

			playlists: playlists,
			scenes:    scenes,
			schedules: schedules,

			announcements: announcements,
			search: api.SearchServices{
				Store: db, Artwork: songs.Artwork, Playlists: playlists.Search, Stations: stations.SearchStations,
				Inputs: state.house.SearchInputs, Scenes: scenes.Search, Schedules: schedules.Search, Announcements: announcements.Search,
				Now: schedules.Now,
			},
			tests: state.tests,
			backup: newBackup(ctx, cfg, log, backupSources{
				store: db, hub: hub, house: state.house, library: songs, playlists: playlists, stations: stations, scenes: scenes, schedules: schedules,
				announcements: announcements, tests: state.tests,
			}),
		}.features(),

		AllowedHosts:   cfg.AllowedHosts,
		TrustedProxies: cfg.TrustedProxies,
	})
	if err != nil {
		return nil, fmt.Errorf("prepare the API: %w", err)
	}
	return &app{handler: handler, store: db, media: mediaServer, tests: state.tests, background: []func(context.Context){
		hub.Run, songs.Library.Run, songs.Artwork.Run, announcements.Run,
		func(ctx context.Context) { runMusic(ctx, state, schedules, mediaServer, log) },
	}}, nil
}

// runMusic runs everything that plays, until ctx ends. Then the player goes first, and saves what plays. Otherwise, it
// would take the end of the others for a problem with the music. Receivers play on, and the next start takes over
// again.
func runMusic(ctx context.Context, state *liveState, schedules *schedule.Service, mediaServer *media.Server, log *slog.Logger) {
	houseCtx, stopHouse := context.WithCancel(context.WithoutCancel(ctx))
	defer stopHouse()
	var running sync.WaitGroup
	running.Go(func() { state.house.Run(houseCtx) })
	running.Go(func() { schedules.Run(ctx) })
	var testing sync.WaitGroup
	testing.Go(func() { state.tests.Run(ctx) })
	state.player.Run(ctx)
	testing.Wait() // A test still needs the house, to restore the receivers.
	// Radio streams never end by themselves, and would hold up the shutdown.
	if err := mediaServer.Close(); err != nil {
		log.Warn("couldn't stop media cleanly", "error", err)
	}
	stopHouse()
	running.Wait()
}

// newHouse opens the port for events and loads the known receivers. Nothing contacts them until House.Run, and
// state must have a player by then.
func newHouse(ctx context.Context, cfg *config.Config, db *store.Store, state *liveState, hub *api.Hub, log *slog.Logger) (*house.House, error) {
	return house.New(ctx, house.Options{
		Store: db, Finder: upnp.NewFinder(log), Log: log,
		Receivers: cfg.Receivers, Discovery: cfg.Discovery,
		Events:    events.Listen(ctx, cfg.EventPort, log),
		OnChange:  hub.StateChanged,
		OnPresets: func() { hub.Changed(model.TopicPresets) },
		OnSleep:   func(ctx context.Context, zoneIDs []string) []string { return state.player.Sleep(ctx, zoneIDs) },
		SongEnds:  func(zoneIDs []string) map[string]time.Time { return state.player.SongEnds(zoneIDs) },
		OnTimers:  func() { state.player.TimersChanged() },
	})
}

// newLibrary connects the scanner and the pictures with each other and with the clients. Before the scanner runs, state must
// have a player.
func newLibrary(ctx context.Context, cfg *config.Config, db *store.Store, state *liveState, hub *api.Hub, log *slog.Logger) (api.LibraryServices, error) {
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
			state.player.LibraryChanged()
			changed()
		},
	})
	if err != nil {
		return api.LibraryServices{}, err
	}
	return api.LibraryServices{Store: db, Library: scanner, Artwork: pictures, Hub: hub}, nil
}

// newMedia prepares the server for receivers. Before it gets requests, state must have a player.
func newMedia(ctx context.Context, cfg *config.Config, db *store.Store, art receiverArt, state *liveState, log *slog.Logger) (*media.Server, error) {
	secret, err := media.LoadSecret(ctx, db)
	if err != nil {
		return nil, err
	}
	return media.New(media.Options{
		Secret: secret, DataDir: cfg.DataDir, MediaURL: cfg.MediaURL, HTTPAddr: cfg.HTTPAddr, FFmpeg: cfg.FFmpeg,
		Tracks: db, Stations: art.stations, Clips: announce.Files{Store: db}, Art: art, Log: log,
		OnFetch:    func(f media.Fetch) { state.player.Fetched(f) },
		OnFetchEnd: func(f media.Fetch, result media.FetchResult) { state.player.FetchEnded(f, result) },
		OnTitle:    func(f media.Fetch, title string) { state.player.SetTitle(f, title) },
	})
}

// receiverArt gives receivers the same pictures that the web app shows.
type receiverArt struct {
	pictures *artwork.Service
	stations *radio.Service
}

func (a receiverArt) Art(ctx context.Context, kind, id string, maxSize int) ([]byte, error) {
	if kind == media.ArtStation {
		picture, err := a.stations.Art(ctx, id, maxSize)
		return picture.Data, err
	}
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
