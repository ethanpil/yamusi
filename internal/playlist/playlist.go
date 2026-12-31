// Package playlist looks after playlists: those that people make, those that yamusi fills by itself, and M3U files.
//
// playlist.go is what the API and the player call, m3u.go reads and writes files, and match.go finds their songs in the
// library.
package playlist

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"sync"

	"github.com/ethanpil/yamusi/internal/charset"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/player"
	"github.com/ethanpil/yamusi/internal/store"
)

// Pictures gives songs the addresses of their covers. It is *artwork.Service.
type Pictures interface {
	TrackURL(track model.Track) string
	LinkTracks(tracks []model.Track)
}

// Options are what the service needs.
type Options struct {
	Store    *store.Store
	Pictures Pictures
	// Queue returns the songs in the queue of a stream.
	Queue func(streamID string) ([]string, error)
	// OnChange is called when any playlist changed, except for automatic ones.
	OnChange func()
}

// Service manages playlists. It is safe for concurrent use.
type Service struct {
	Options
	// importing lets one import run at a time, because each reads the whole library.
	importing sync.Mutex
}

// New returns a service.
func New(o Options) *Service { return &Service{Options: o} }

// Songs names songs to put into a playlist. Items come first.
type Songs struct {
	// Items are songs, albums, artists, genres, folders, and playlists.
	Items []model.PlayItem
	// StreamID stands for the queue of a stream.
	StreamID string
}

// List returns the automatic playlists, and then the others by name.
func (s *Service) List(ctx context.Context) ([]model.Playlist, error) {
	return s.describeAll(s.Store.Playlists(ctx))
}

// Search returns the playlists whose names match a text, the best first and up to limit, and how many match.
func (s *Service) Search(ctx context.Context, text string, limit int) (model.Page[model.Playlist], error) {
	found, err := s.Store.SearchPlaylists(ctx, text, limit)
	list, err := s.describeAll(found.Items, err)
	return model.Page[model.Playlist]{Items: list, Total: found.Total}, err
}

func (s *Service) describeAll(found []store.Playlist, err error) ([]model.Playlist, error) {
	if err != nil {
		return nil, err
	}
	list := make([]model.Playlist, len(found))
	for i, p := range found {
		list[i] = s.describe(p)
	}
	return list, nil
}

func (s *Service) describe(p store.Playlist) model.Playlist {
	p.ArtURLs = make([]string, len(p.Covers))
	for i, track := range p.Covers {
		p.ArtURLs[i] = s.Pictures.TrackURL(track)
	}
	return p.Playlist
}

// Get returns one playlist.
func (s *Service) Get(ctx context.Context, id string) (model.Playlist, error) {
	p, err := s.Store.Playlist(ctx, id)
	if err != nil {
		return model.Playlist{}, err
	}
	return s.describe(p), nil
}

// Entries lists the songs of a playlist in order.
func (s *Service) Entries(ctx context.Context, id string, r store.Range) (model.Page[model.PlaylistEntry], error) {
	page, err := s.Store.PlaylistPage(ctx, id, r)
	for i := range page.Items {
		page.Items[i].Track.ArtURL = s.Pictures.TrackURL(page.Items[i].Track)
	}
	return page, err
}

// Create saves a playlist. It may be empty.
func (s *Service) Create(ctx context.Context, name string, songs Songs) (model.Playlist, error) {
	tracks, err := s.tracks(ctx, songs)
	if err != nil {
		return model.Playlist{}, err
	}
	return s.create(ctx, name, tracks)
}

func (s *Service) create(ctx context.Context, name string, trackIDs []string) (model.Playlist, error) {
	id, err := s.Store.CreatePlaylist(ctx, name, trackIDs)
	return s.changed(ctx, id, err)
}

// changed tells clients about a change that worked, and returns the playlist.
func (s *Service) changed(ctx context.Context, id string, err error) (model.Playlist, error) {
	if err != nil {
		return model.Playlist{}, err
	}
	s.OnChange()
	return s.Get(ctx, id)
}

// Duplicate copies a playlist, missing songs included. A copy of an automatic one keeps what is in it now. Without a name,
// the copy gets the old one with a number.
func (s *Service) Duplicate(ctx context.Context, id, name string) (model.Playlist, error) {
	old, songs, err := s.Store.PlaylistSongs(ctx, id)
	if err != nil {
		return model.Playlist{}, err
	}
	if name == "" {
		taken, err := s.Store.PlaylistNames(ctx)
		if err != nil {
			return model.Playlist{}, err
		}
		name = freeName(old, append(taken, old))
	}
	return s.create(ctx, name, trackIDs(songs))
}

func freeName(name string, taken []string) string {
	for n := 2; ; n++ {
		number := " " + strconv.Itoa(n)
		// A long name makes room for the number.
		try := charset.Cut(name, store.MaxPlaylistName-len(number)) + number
		if !slices.Contains(taken, try) {
			return try
		}
	}
}

// Rename changes the name. The ID stays.
func (s *Service) Rename(ctx context.Context, id, name string) (model.Playlist, error) {
	return s.changed(ctx, id, s.Store.RenamePlaylist(ctx, id, name))
}

// Delete deletes a playlist. Its songs stay in the library.
func (s *Service) Delete(ctx context.Context, id string) error {
	return s.tell(s.Store.DeletePlaylist(ctx, id))
}

// What to do with songs that a playlist has already.
const (
	RepeatsAdd  = "add"  // adds them again
	RepeatsSkip = "skip" // adds only the others
	RepeatsAsk  = "ask"  // adds nothing and gives a model.Conflict, whose options are the other two
)

// Add puts songs at the end. Without a word about repeats, it adds them again.
func (s *Service) Add(ctx context.Context, id string, songs Songs, repeats string) (model.PlaylistAddition, error) {
	tracks, err := s.tracks(ctx, songs)
	if err != nil {
		return model.PlaylistAddition{}, err
	}
	if len(tracks) == 0 {
		return model.PlaylistAddition{}, fmt.Errorf("add to playlist: %w: there are no songs here", store.ErrInvalid)
	}
	var decide func(store.Repeated) (bool, error)
	switch repeats {
	case RepeatsSkip:
		decide = func(store.Repeated) (bool, error) { return true, nil }
	case RepeatsAsk:
		decide = func(found store.Repeated) (bool, error) { return false, askAboutRepeats(found) }
	}
	added, err := s.Store.AddToPlaylist(ctx, id, tracks, decide)
	playlist, err := s.changed(ctx, id, err)
	return model.PlaylistAddition{Playlist: playlist, AddedCount: added}, err
}

func askAboutRepeats(found store.Repeated) error {
	name := model.Isolated(found.Playlist)
	option := func(id, label string) model.ConflictOption {
		return model.ConflictOption{ID: id, Label: label, ZoneIDs: []string{}}
	}
	question := &model.Conflict{Kind: model.ConflictRepeated, Options: []model.ConflictOption{option(RepeatsAdd, "Add all")}}
	switch {
	case found.Songs == 1:
		question.Title = "Already in " + name
		question.Options[0].Label = "Add again"
	case found.Count == found.Songs:
		question.Title = fmt.Sprintf("All %s songs are already in %s", model.Number(found.Songs), name)
	default:
		are := "are"
		if found.Count == 1 {
			are = "is"
		}
		question.Title = fmt.Sprintf("%s of %s songs %s already in %s", model.Number(found.Count), model.Number(found.Songs), are, name)
		question.Options = slices.Insert(question.Options, 0, option(RepeatsSkip, "Add new songs"))
	}
	return question
}

// Remove takes entries off a playlist.
func (s *Service) Remove(ctx context.Context, id string, entryIDs []string) error {
	return s.tell(s.Store.RemoveFromPlaylist(ctx, id, entryIDs))
}

// RemoveMissing takes the songs off whose files are gone.
func (s *Service) RemoveMissing(ctx context.Context, id string) (model.Playlist, error) {
	return s.changed(ctx, id, s.Store.RemoveMissingFromPlaylist(ctx, id))
}

// Move puts entries before another one, or at the end if before is empty.
func (s *Service) Move(ctx context.Context, id string, entryIDs []string, before string) error {
	return s.tell(s.Store.MoveInPlaylist(ctx, id, entryIDs, before))
}

func (s *Service) tell(err error) error {
	if err == nil {
		s.OnChange()
	}
	return err
}

// tracks returns the IDs of songs.
func (s *Service) tracks(ctx context.Context, songs Songs) ([]string, error) {
	var ids []string
	for _, item := range songs.Items {
		found, err := s.itemTracks(ctx, item)
		if err != nil {
			return nil, err
		}
		if ids = append(ids, found...); len(ids) > store.MaxPlaylistSongs {
			return nil, tooMany()
		}
	}
	if songs.StreamID != "" {
		queue, err := s.Queue(songs.StreamID)
		if err != nil {
			return nil, err
		}
		ids = append(ids, queue...)
	}
	return ids, nil
}

func tooMany() error {
	return fmt.Errorf("collect songs: %w: a playlist can have 50,000 songs. Choose fewer songs", store.ErrInvalid)
}

func (s *Service) itemTracks(ctx context.Context, item model.PlayItem) ([]string, error) {
	switch item.Kind {
	case "playlist":
		if item.ID == store.PlaylistSongs {
			return s.Store.TrackIDs(ctx, item)
		}
		_, songs, err := s.Store.PlaylistSongs(ctx, item.ID)
		return trackIDs(songs), err
	case "track":
		return []string{item.ID}, nil // The store leaves out unknown ones. Asking for each would be slow.
	case "album", "artist", "genre", "folder":
		return s.Store.TrackIDs(ctx, item)
	}
	return nil, fmt.Errorf("collect songs: %w: playlists can only have songs from the library", store.ErrInvalid)
}

func trackIDs(songs []store.PlaylistSong) []string {
	ids := make([]string, len(songs))
	for i, song := range songs {
		ids[i] = song.TrackID
	}
	return ids
}

// Resolve finds the songs to play, as a player.Resolver. Missing ones are left out.
func (s *Service) Resolve(ctx context.Context, item model.PlayItem) (*player.Program, error) {
	if item.ID == store.PlaylistSongs {
		ids, err := s.Store.TrackIDs(ctx, item)
		return &player.Program{From: "All songs", TrackIDs: ids}, err
	}
	name, songs, err := s.Store.PlaylistSongs(ctx, item.ID)
	if err != nil {
		return nil, err
	}
	program := &player.Program{From: name}
	found := item.StartEntryID == ""
	for _, song := range songs {
		start := !found && song.EntryID == item.StartEntryID
		if song.Missing {
			if start {
				return nil, fmt.Errorf("play a playlist: %w: this song's file is missing. Choose another song", store.ErrInvalid)
			}
			continue
		}
		if start {
			program.Start, found = len(program.TrackIDs), true
		}
		program.TrackIDs = append(program.TrackIDs, song.TrackID)
	}
	if !found {
		return nil, fmt.Errorf("play a playlist: %w: this song isn't here anymore. Reload the page", store.ErrInvalid)
	}
	if len(program.TrackIDs) == 0 && len(songs) > 0 {
		return nil, fmt.Errorf("play a playlist: %w: these songs' files are missing. Check your music folders", store.ErrInvalid)
	}
	return program, nil
}
