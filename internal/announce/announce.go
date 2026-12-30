// Package announce records what people want to say in zones, and says it there.
//
// Recordings are converted once, when they arrive: to FLAC, all equally loud. The media server makes the MP3 for
// receivers from that. The player interrupts the music, and puts the zones back afterward.
package announce

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ethanpil/yamusi/internal/house"
	"github.com/ethanpil/yamusi/internal/media"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/player"
	"github.com/ethanpil/yamusi/internal/store"
)

const (
	// Kind is that of a model.PlayItem and of model.NowPlaying.
	Kind = "announcement"

	// directory is where the recordings are, in the data directory.
	directory = "announcements"
	// keepUnsaved is how long a recording stays that nobody saved.
	keepUnsaved = time.Hour
	// maxQueue is how many announcements can wait for the one that plays.
	maxQueue = 20
)

// Player is the part of player.Player that this package needs.
type Player interface {
	Interrupt(ctx context.Context, req player.InterruptRequest) (*player.Outcome, error)
	Notify(level, text string)
}

// House is the part of house.House that this package needs.
type House interface {
	Receivers() []model.Receiver
	Zone(id string) (model.Zone, error)
	CheckConnect(req house.ConnectRequest) error
}

// Media is the part of media.Server that this package needs.
type Media interface {
	Clip(ctx context.Context, q media.ClipRequest) (media.Item, error)
	Prepare(ctx context.Context, item media.Item) error
}

// Options are what a Service needs.
type Options struct {
	Store  *store.Store
	Player Player
	House  House
	Media  Media
	// DataDir is yamusi's data directory, and FFmpeg the program.
	DataDir, FFmpeg string
	Log             *slog.Logger
	// OnChange is called when the list of saved announcements changed.
	OnChange func()
}

// Service is safe for concurrent use.
type Service struct {
	Options
	dir string
	now func() time.Time
	// converting lets only one conversion run at a time, and turn only one announcement.
	converting, turn chan struct{}
	// base ends with Run, and jobs are those that wait for their turn.
	base context.Context
	end  context.CancelFunc
	jobs sync.WaitGroup

	mu sync.Mutex
	// used counts the announcements that play or wait, by ID, and waiting those that wait.
	used    map[string]int
	waiting int
}

// New prepares a Service. Run must be called, too.
func New(ctx context.Context, o Options) *Service {
	s := &Service{
		Options: o, dir: filepath.Join(o.DataDir, directory), now: time.Now,
		converting: make(chan struct{}, 1), turn: make(chan struct{}, 1), used: map[string]int{},
	}
	s.base, s.end = context.WithCancel(context.WithoutCancel(ctx))
	return s
}

// Run deletes recordings that nobody saved, until ctx ends. Announcements that wait for their turn don't play then.
func (s *Service) Run(ctx context.Context) {
	defer s.jobs.Wait()
	defer func() {
		s.mu.Lock() // So that enqueue doesn't add another one.
		defer s.mu.Unlock()
		s.end()
	}()
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for {
		s.tidy(ctx)
		s.tidyFiles(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// tidy deletes old recordings that nobody saved.
func (s *Service) tidy(ctx context.Context) {
	all, err := s.Store.Announcements(ctx)
	if err != nil {
		s.Log.Warn("couldn't look for old announcements", "error", err)
	}
	for _, a := range all {
		s.mu.Lock()
		used := s.used[a.ID] > 0
		s.mu.Unlock()
		if a.Name != "" || used || s.now().Sub(a.CreatedAt) < keepUnsaved {
			continue
		}
		deleted, err := s.Store.DeleteUnsavedAnnouncement(ctx, a.ID)
		if err != nil {
			s.Log.Warn("couldn't delete an old announcement", "error", err)
		}
		if deleted {
			s.remove(a.File)
		}
	}
}

// tidyFiles deletes old files that don't belong to any recording, such as after a crash. New ones may just be arriving.
func (s *Service) tidyFiles(ctx context.Context) {
	all, err := s.Store.Announcements(ctx)
	files, errDir := os.ReadDir(s.dir)
	if err != nil || errDir != nil {
		return // It isn't there before the first announcement.
	}
	for _, file := range files {
		known := slices.ContainsFunc(all, func(a store.Announcement) bool { return a.File == file.Name() })
		info, err := file.Info()
		if !known && err == nil && info.Mode().IsRegular() && s.now().Sub(info.ModTime()) > keepUnsaved {
			s.remove(file.Name())
		}
	}
}

func (s *Service) remove(file string) {
	if err := os.Remove(filepath.Join(s.dir, file)); err != nil && !errors.Is(err, os.ErrNotExist) {
		s.Log.Warn("couldn't delete the file of an announcement", "error", err)
	}
}

// List returns the saved announcements by name.
func (s *Service) List(ctx context.Context) ([]model.Announcement, error) {
	all, err := s.Store.Announcements(ctx)
	if err != nil {
		return nil, err
	}
	list := []model.Announcement{}
	for _, a := range all {
		if a.Name != "" {
			list = append(list, view(a))
		}
	}
	return list, nil
}

// Search returns the saved announcements whose names match a text, the best first and up to limit, and how many match.
func (s *Service) Search(ctx context.Context, text string, limit int) (model.Page[model.Announcement], error) {
	list, err := s.List(ctx)
	return store.Named(list, text, limit, func(a model.Announcement) string { return a.Name }), err
}

func view(a store.Announcement) model.Announcement {
	return model.Announcement{
		ID: a.ID, Name: a.Name, Saved: a.Name != "", Duration: a.Duration.Seconds(), CreatedAt: a.CreatedAt,
	}
}

// Get returns an announcement, saved or not.
func (s *Service) Get(ctx context.Context, id string) (model.Announcement, error) {
	a, err := s.Store.Announcement(ctx, id)
	return view(a), err
}

// Duration returns how long an announcement is.
func (s *Service) Duration(ctx context.Context, id string) (time.Duration, error) {
	a, err := s.Store.Announcement(ctx, id)
	return a.Duration, err
}

// Open returns the recording as FLAC, and its version. The caller closes the file.
func (s *Service) Open(ctx context.Context, id string) (file *os.File, version string, err error) {
	a, err := s.Store.Announcement(ctx, id)
	if err != nil {
		return nil, "", err
	}
	file, err = os.Open(filepath.Join(s.dir, a.File))
	if err != nil {
		return nil, "", fmt.Errorf("open an announcement: %w", err)
	}
	return file, strings.TrimSuffix(a.File, extension), nil
}

// Rename gives an announcement a name. That also saves one that wasn't saved.
func (s *Service) Rename(ctx context.Context, id, name string) (model.Announcement, error) {
	if err := s.Store.RenameAnnouncement(ctx, id, name); err != nil {
		return model.Announcement{}, err
	}
	s.OnChange()
	return s.Get(ctx, id)
}

// Delete deletes an announcement. If it plays, it goes on to its end.
func (s *Service) Delete(ctx context.Context, id string) error {
	a, err := s.Store.Announcement(ctx, id)
	if err != nil {
		return err
	}
	if err := s.Store.DeleteAnnouncement(ctx, id); err != nil {
		return err
	}
	s.remove(a.File)
	s.OnChange()
	return nil
}

// newFileName returns a name that was never used. The media server relies on it: it keeps what it made from a file.
func newFileName() string { return strings.ToLower(rand.Text()) + extension }

func invalid(text string) error { return fmt.Errorf("%w: %s", store.ErrInvalid, text) }
