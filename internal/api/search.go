package api

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ethanpil/yamusi/internal/library/artwork"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/store"
)

// Searcher returns the best matches of one kind, up to limit, and how many there are. A nil one finds nothing.
type Searcher[T any] func(ctx context.Context, text string, limit int) (model.Page[T], error)

// SearchServices are what the search asks. None of them may contact the internet, because people don't expect it while
// they type.
type SearchServices struct {
	Store         *store.Store
	Artwork       *artwork.Service
	Playlists     Searcher[model.Playlist]
	Stations      Searcher[model.Station]
	Inputs        Searcher[model.FoundInput]
	Scenes        Searcher[model.Scene]
	Schedules     Searcher[model.Schedule]
	Announcements Searcher[model.Announcement]
	// Now is the time in the time zone of the schedules.
	Now func() time.Time
}

// SearchInput is what people look for.
type SearchInput struct {
	Text  string `query:"q" required:"true" maxLength:"200" doc:"Words to find. The last one may be unfinished"`
	Limit int    `query:"limit" minimum:"1" maximum:"100" default:"20" doc:"The most results of each kind"`
}

// Search registers the search. It has no choice of kinds: everything together takes a few milliseconds, and clients can
// show what else there is.
func Search(s SearchServices) Feature {
	return func(api huma.API) {
		op := houseOp("Search", http.MethodGet, "/search", "search", "Search the library, playlists, saved stations, inputs, scenes, schedules, and announcements")
		op.Description = "Case, accents, and vowel points don't matter. Yamusi doesn't contact the internet for this."
		huma.Register(api, op, func(ctx context.Context, in *SearchInput) (*body[model.SearchResult], error) {
			return answer(s.search(ctx, in))
		})
	}
}

func (s SearchServices) search(ctx context.Context, in *SearchInput) (model.SearchResult, error) {
	found, err := s.Store.SearchLibrary(ctx, in.Text, in.Limit)
	if err != nil {
		return found, err
	}
	s.Artwork.LinkArtists(found.Artists)
	s.Artwork.LinkAlbums(found.Albums)
	s.Artwork.LinkTracks(found.Tracks)
	for i := range found.Folders {
		found.Folders[i].ArtURL = s.Artwork.URL(artwork.Folder, found.Folders[i].ID)
	}
	for _, add := range []func() error{
		func() error { return s.Playlists.add(ctx, in, &found.Playlists, &found.Counts.Playlists) },
		func() error { return s.Stations.add(ctx, in, &found.Stations, &found.Counts.Stations) },
		func() error { return s.Inputs.add(ctx, in, &found.Inputs, &found.Counts.Inputs) },
		func() error { return s.Scenes.add(ctx, in, &found.Scenes, &found.Counts.Scenes) },
		func() error { return s.Schedules.add(ctx, in, &found.Schedules, &found.Counts.Schedules) },
		func() error { return s.Announcements.add(ctx, in, &found.Announcements, &found.Counts.Announcements) },
	} {
		if err := add(); err != nil {
			return found, err
		}
	}
	for i := range found.Announcements {
		found.Announcements[i] = audioURL(found.Announcements[i])
	}
	if s.Now != nil {
		found.Now = s.Now()
	}
	return found, nil
}

func (find Searcher[T]) add(ctx context.Context, in *SearchInput, list *[]T, count *model.Count) error {
	*list = []T{}
	if find == nil {
		return nil
	}
	page, err := find(ctx, in.Text, in.Limit)
	if err != nil {
		return err
	}
	*list, count.Total = page.Items, page.Total
	return nil
}
