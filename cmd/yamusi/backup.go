package main

import (
	"context"
	"log/slog"
	"path/filepath"

	"github.com/ethanpil/yamusi/internal/announce"
	"github.com/ethanpil/yamusi/internal/api"
	"github.com/ethanpil/yamusi/internal/backup"
	"github.com/ethanpil/yamusi/internal/config"
	"github.com/ethanpil/yamusi/internal/house"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/playlist"
	"github.com/ethanpil/yamusi/internal/radio"
	"github.com/ethanpil/yamusi/internal/receivertest"
	"github.com/ethanpil/yamusi/internal/scene"
	"github.com/ethanpil/yamusi/internal/schedule"
	"github.com/ethanpil/yamusi/internal/store"
)

// backupSources are what backups have a share of.
type backupSources struct {
	store     *store.Store
	hub       *api.Hub
	house     *house.House
	library   api.LibraryServices
	playlists *playlist.Service
	stations  *radio.Service
	scenes    *scene.Service
	schedules *schedule.Service

	announcements *announce.Service
	tests         *receivertest.Service
}

// newBackup lists everything that is in a backup. Parts come after those that they need.
func newBackup(ctx context.Context, cfg *config.Config, log *slog.Logger, from backupSources) *backup.Service {
	background := context.WithoutCancel(ctx)
	service := backup.New(backup.Options{
		Store: from.store, Dir: filepath.Join(cfg.DataDir, "backups"), Version: version, Log: log, Hold: from.tests.Block,
		FindSongs: from.playlists.FindSongs,
		Parts: []backup.Part{
			backup.Settings(from.store, func() { from.hub.Changed(model.TopicSettings) }),
			backup.Folders(from.store, func(ctx context.Context, path, name string) error {
				_, err := from.library.Library.AddFolder(ctx, path, name)
				if err != nil {
					log.Info("couldn't add a music folder from a backup", "error", err)
					return err
				}
				from.hub.Changed(model.TopicLibrary)
				return nil
			}),
			backup.Receivers(from.store, func() {
				if err := from.house.Reload(background); err != nil {
					log.Warn("couldn't read the restored receivers", "error", err)
				}
			}),
			backup.Groups(from.store, from.hub.StateChanged),
			from.stations.Backup(),
			backup.Library(from.store, func() {
				from.hub.Changed(model.TopicPlaylists)
				from.hub.Changed(model.TopicFavorites)
				from.hub.Changed(model.TopicLibrary)
			}),
			from.announcements.Backup(),
			from.scenes.Backup(),
			from.schedules.Backup(),
		},
	})
	service.Tidy()
	return service
}
