package api

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ethanpil/yamusi/internal/library"
	"github.com/ethanpil/yamusi/internal/library/artwork"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/playlist"
	"github.com/ethanpil/yamusi/internal/store"
)

// LibraryServices are what the library's routes call.
type LibraryServices struct {
	Store   *store.Store
	Library *library.Service
	Artwork *artwork.Service
	Hub     *Hub
	// Playlists adds playlists to searches.
	Playlists *playlist.Service
	// Stations adds the saved stations to searches.
	Stations StationSearcher
}

// StationSearcher finds saved stations by name. *radio.Service is one.
type StationSearcher interface {
	SearchStations(ctx context.Context, text string, limit int) ([]model.Station, error)
}

// Library registers the routes for browsing and searching the library, for favorites, for scans,
// for the music folders, and for pictures.
func Library(s LibraryServices) Feature {
	return func(api huma.API) {
		s.browseRoutes(api)
		s.folderRoutes(api)
		s.favoriteRoutes(api)
		s.scanRoutes(api)
		s.sourceRoutes(api)
		s.artRoutes(api)
	}
}

// body is a response with nothing but a JSON body.
type body[T any] struct{ Body T }

// Huma ignores embedded structs that aren't exported, so these inputs are.

// PageInput selects a part of a list.
type PageInput struct {
	Offset int `query:"offset" minimum:"0" doc:"How many items to skip"`
	Limit  int `query:"limit" minimum:"1" maximum:"1000" default:"100" doc:"The most items to return"`
}

func (p PageInput) in() store.Range { return store.Range{Offset: p.Offset, Limit: p.Limit} }

// ItemInput names one thing.
type ItemInput struct {
	ID string `path:"id"`
}

// ItemPageInput selects a part of a list that belongs to one thing.
type ItemPageInput struct {
	ItemInput
	PageInput
}

type letterList struct {
	Items []model.Letter `json:"items"`
}

// AlbumSort is the order of a list of albums.
type AlbumSort struct {
	Sort string `query:"sort" enum:"title,artist,year,added" default:"title" doc:"Order. With added, the newest come first"`
}

func libraryOp(method, id, path, summary string) huma.Operation {
	return huma.Operation{
		OperationID: id, Method: method, Path: "/library/" + path, Summary: summary, Tags: []string{"Library"},
	}
}

func (s LibraryServices) browseRoutes(api huma.API) {
	huma.Register(api, libraryOp(http.MethodGet, "list-artists", "artists", "List the artists by name"),
		func(ctx context.Context, in *struct {
			PageInput
			Guests bool `query:"guests" doc:"Include artists who appear only on other artists' albums"`
		}) (*body[model.Page[model.Artist]], error) {
			page, err := s.Store.Artists(ctx, in.Guests, in.in())
			return linked(page, err, s.Artwork.LinkArtists)
		})
	huma.Register(api, libraryOp(http.MethodGet, "get-artist", "artists/{id}", "Get an artist with their albums, oldest first"),
		func(ctx context.Context, in *ItemInput) (*body[model.ArtistDetail], error) {
			detail, err := s.Store.Artist(ctx, in.ID)
			if err != nil {
				return nil, err
			}
			detail.Artist.ArtURL = s.Artwork.URL(artwork.Artist, detail.Artist.ID)
			s.Artwork.LinkAlbums(detail.Albums)
			return &body[model.ArtistDetail]{detail}, nil
		})
	huma.Register(api, libraryOp(http.MethodGet, "list-artist-tracks", "artists/{id}/tracks", "List an artist's songs in play order"),
		func(ctx context.Context, in *ItemPageInput) (*body[model.Page[model.Track]], error) {
			return s.tracks(s.Store.ArtistTracks(ctx, in.ID, in.in()))
		})

	huma.Register(api, libraryOp(http.MethodGet, "list-albums", "albums", "List the albums"),
		func(ctx context.Context, in *struct {
			PageInput
			AlbumSort
		}) (*body[model.Page[model.Album]], error) {
			return s.albums(s.Store.Albums(ctx, in.Sort, in.in()))
		})
	huma.Register(api, libraryOp(http.MethodGet, "get-album", "albums/{id}", "Get an album with its songs in order"),
		func(ctx context.Context, in *ItemInput) (*body[model.AlbumDetail], error) {
			detail, err := s.Store.Album(ctx, in.ID)
			if err != nil {
				return nil, err
			}
			detail.Album.ArtURL = s.Artwork.URL(artwork.Album, detail.Album.ID)
			s.Artwork.LinkTracks(detail.Tracks)
			return &body[model.AlbumDetail]{detail}, nil
		})
	huma.Register(api, libraryOp(http.MethodGet, "list-recent-albums", "recent", "List the albums that were added last"),
		func(ctx context.Context, in *PageInput) (*body[model.Page[model.Album]], error) {
			return s.albums(s.Store.Albums(ctx, store.SortAdded, in.in()))
		})

	huma.Register(api, libraryOp(http.MethodGet, "list-tracks", "tracks", "List the songs"),
		func(ctx context.Context, in *struct {
			PageInput
			Sort string `query:"sort" enum:"title,artist,album,added" default:"title" doc:"Order. With added, the newest come first"`
		}) (*body[model.Page[model.Track]], error) {
			return s.tracks(s.Store.Tracks(ctx, in.Sort, in.in()))
		})
	huma.Register(api, libraryOp(http.MethodGet, "get-track", "tracks/{id}", "Get a song"),
		func(ctx context.Context, in *ItemInput) (*body[model.Track], error) {
			track, err := s.Store.Track(ctx, in.ID)
			if err != nil {
				return nil, err
			}
			track.ArtURL = s.Artwork.TrackURL(track)
			return &body[model.Track]{track}, nil
		})

	huma.Register(api, libraryOp(http.MethodGet, "list-letters", "letters", "List where each first letter begins in a sorted list"),
		func(ctx context.Context, in *struct {
			List string `query:"list" required:"true" enum:"artists,albums,tracks"`
			Sort string `query:"sort" enum:"title,artist,album" default:"title" doc:"The order of the list. Artists have only title, and albums title and artist"`
		}) (*body[letterList], error) {
			letters, err := s.Store.Letters(ctx, in.List, in.Sort)
			if err != nil {
				return nil, err
			}
			return &body[letterList]{letterList{letters}}, nil
		})

	huma.Register(api, libraryOp(http.MethodGet, "list-genres", "genres", "List the genres by name"),
		func(ctx context.Context, in *PageInput) (*body[model.Page[model.Genre]], error) {
			page, err := s.Store.Genres(ctx, in.in())
			return linked(page, err, nil)
		})
	huma.Register(api, libraryOp(http.MethodGet, "get-genre", "genres/{id}", "Get a genre"),
		func(ctx context.Context, in *ItemInput) (*body[model.Genre], error) {
			genre, err := s.Store.Genre(ctx, in.ID)
			if err != nil {
				return nil, err
			}
			return &body[model.Genre]{genre}, nil
		})
	huma.Register(api, libraryOp(http.MethodGet, "list-genre-albums", "genres/{id}/albums", "List the albums with songs of a genre"),
		func(ctx context.Context, in *struct {
			ItemInput
			PageInput
			AlbumSort
		}) (*body[model.Page[model.Album]], error) {
			return s.albums(s.Store.GenreAlbums(ctx, in.ID, in.Sort, in.in()))
		})
	huma.Register(api, libraryOp(http.MethodGet, "list-genre-tracks", "genres/{id}/tracks", "List a genre's songs in play order"),
		func(ctx context.Context, in *ItemPageInput) (*body[model.Page[model.Track]], error) {
			return s.tracks(s.Store.GenreTracks(ctx, in.ID, in.in()))
		})

	huma.Register(api, libraryOp(http.MethodGet, "search-library", "search", "Search artists, albums, songs, playlists, and saved stations"),
		func(ctx context.Context, in *struct {
			Text  string `query:"q" required:"true" maxLength:"200" doc:"Words to find. The last one may be unfinished"`
			Limit int    `query:"limit" minimum:"1" maximum:"100" default:"20" doc:"The most results of each kind"`
		}) (*body[model.SearchResult], error) {
			result, err := s.Store.SearchLibrary(ctx, in.Text, in.Limit)
			if err != nil {
				return nil, err
			}
			s.Artwork.LinkArtists(result.Artists)
			s.Artwork.LinkAlbums(result.Albums)
			s.Artwork.LinkTracks(result.Tracks)
			result.Playlists, result.Stations = []model.Playlist{}, []model.Station{}
			if s.Playlists != nil {
				if result.Playlists, err = s.Playlists.Search(ctx, in.Text, in.Limit); err != nil {
					return nil, err
				}
			}
			if s.Stations != nil {
				if result.Stations, err = s.Stations.SearchStations(ctx, in.Text, in.Limit); err != nil {
					return nil, err
				}
			}
			return &body[model.SearchResult]{result}, nil
		})
}

func (s LibraryServices) folderRoutes(api huma.API) {
	huma.Register(api, libraryOp(http.MethodGet, "list-root-folders", "folders", "List the top folders, which are the music folders"),
		func(ctx context.Context, in *PageInput) (*body[model.Page[model.Folder]], error) {
			page, err := s.Store.Folders(ctx, "", in.in())
			return linked(page, err, s.Artwork.LinkFolders)
		})
	huma.Register(api, libraryOp(http.MethodGet, "get-folder", "folders/{id}", "Get a folder and those that contain it"),
		func(ctx context.Context, in *ItemInput) (*body[model.FolderDetail], error) {
			detail, err := s.Store.Folder(ctx, in.ID)
			if err != nil {
				return nil, err
			}
			detail.Folder.ArtURL = s.Artwork.URL(artwork.Folder, detail.Folder.ID)
			s.Artwork.LinkFolders(detail.Parents)
			return &body[model.FolderDetail]{detail}, nil
		})
	huma.Register(api, libraryOp(http.MethodGet, "list-folders", "folders/{id}/folders", "List the folders in a folder"),
		func(ctx context.Context, in *ItemPageInput) (*body[model.Page[model.Folder]], error) {
			page, err := s.Store.Folders(ctx, in.ID, in.in())
			return linked(page, err, s.Artwork.LinkFolders)
		})
	huma.Register(api, libraryOp(http.MethodGet, "list-folder-tracks", "folders/{id}/tracks", "List the songs in a folder by file name"),
		func(ctx context.Context, in *struct {
			ItemInput
			PageInput
			Recursive bool `query:"recursive" doc:"Include the songs of subfolders"`
		}) (*body[model.Page[model.Track]], error) {
			return s.tracks(s.Store.FolderTracks(ctx, in.ID, in.Recursive, in.in()))
		})
}

func (s LibraryServices) favoriteRoutes(api huma.API) {
	huma.Register(api, libraryOp(http.MethodGet, "list-favorites", "favorites", "List the favorite songs, those added last first"),
		func(ctx context.Context, in *PageInput) (*body[model.Page[model.Track]], error) {
			return s.tracks(s.Store.Favorites(ctx, in.in()))
		})
	huma.Register(api, libraryOp(http.MethodPut, "add-favorite", "tracks/{id}/favorite", "Add a song to the favorites"),
		func(ctx context.Context, in *ItemInput) (*struct{}, error) {
			return nil, s.setFavorite(ctx, in.ID, true)
		})
	huma.Register(api, libraryOp(http.MethodDelete, "remove-favorite", "tracks/{id}/favorite", "Remove a song from the favorites"),
		func(ctx context.Context, in *ItemInput) (*struct{}, error) {
			return nil, s.setFavorite(ctx, in.ID, false)
		})
}

func (s LibraryServices) setFavorite(ctx context.Context, trackID string, favorite bool) error {
	if err := s.Store.SetFavorite(ctx, trackID, favorite); err != nil {
		return err
	}
	s.Hub.Changed(model.TopicFavorites)
	return nil
}

func (s LibraryServices) scanRoutes(api huma.API) {
	huma.Register(api, libraryOp(http.MethodGet, "get-scan", "scan", "Get how the current scan is going, or how the last one went"),
		func(context.Context, *struct{}) (*body[model.ScanProgress], error) {
			return &body[model.ScanProgress]{s.Library.Progress()}, nil
		})
	huma.Register(api, libraryOp(http.MethodPost, "start-scan", "scan", "Check all music folders for changes, unless that is happening already"),
		func(context.Context, *struct{}) (*struct{}, error) {
			s.Library.Scan()
			return nil, nil
		})
	huma.Register(api, libraryOp(http.MethodDelete, "stop-scan", "scan", "Stop the current scan. What it found is kept"),
		func(context.Context, *struct{}) (*struct{}, error) {
			s.Library.StopScan()
			return nil, nil
		})
}

func (s LibraryServices) tracks(page model.Page[model.Track], err error) (*body[model.Page[model.Track]], error) {
	return linked(page, err, s.Artwork.LinkTracks)
}

func (s LibraryServices) albums(page model.Page[model.Album], err error) (*body[model.Page[model.Album]], error) {
	return linked(page, err, s.Artwork.LinkAlbums)
}

// linked wraps the result of a list, after link has added the addresses of its pictures.
func linked[T any](page model.Page[T], err error, link func([]T)) (*body[model.Page[T]], error) {
	if err != nil {
		return nil, err
	}
	if link != nil {
		link(page.Items)
	}
	return &body[model.Page[T]]{page}, nil
}
