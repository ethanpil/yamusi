package api

import (
	"cmp"
	"context"
	"mime"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ethanpil/yamusi/internal/charset"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/playlist"
)

const (
	playlistType = "audio/x-mpegurl"
	// uploadTimeout is for a slow Wi-Fi connection.
	uploadTimeout = time.Minute
)

type playlistRoutes struct{ *playlist.Service }

// Playlists registers the routes for playlists. To play one, use the play route.
func Playlists(p *playlist.Service) Feature {
	return func(api huma.API) {
		r := playlistRoutes{p}
		r.listRoutes(api)
		r.songRoutes(api)
		r.fileRoutes(api)
	}
}

type playlistList struct {
	Items []model.Playlist `json:"items"`
}

// SongsInput names songs. It belongs in a body.
type SongsInput struct {
	Items    []model.PlayItem `json:"items,omitempty" maxItems:"10000" doc:"Songs, albums, artists, genres, folders, or playlists. Their startTrackId and shuffle don't count"`
	StreamID string           `json:"streamId,omitempty" doc:"Takes the queue of this stream, played songs included"`
}

// AddSongsInput names songs for a playlist that may have some of them.
type AddSongsInput struct {
	SongsInput
	Repeats string `json:"repeats,omitempty" enum:"add,skip,ask" default:"add" doc:"What to do with songs that the playlist has already: add them again, skip them, or ask. With ask, nothing is added if there are any, and the answer is a conflict of kind repeated. Its options are values for this field"`
}

func (in SongsInput) songs() playlist.Songs {
	return playlist.Songs{Items: in.Items, StreamID: in.StreamID}
}

// NewPlaylistInput describes a new playlist.
type NewPlaylistInput struct {
	Name string `json:"name" minLength:"1" maxLength:"100"`
	SongsInput
}

// PlaylistNameInput renames a playlist.
type PlaylistNameInput struct {
	Name string `json:"name" minLength:"1" maxLength:"100"`
}

// DuplicateInput names the copy of a playlist.
type DuplicateInput struct {
	Name string `json:"name,omitempty" maxLength:"100" doc:"The old name with a number if empty"`
}

// EntriesInput names songs of a playlist.
type EntriesInput struct {
	EntryIDs []string `json:"entryIds" minItems:"1" maxItems:"50000"`
}

// MoveEntriesInput moves songs of a playlist.
type MoveEntriesInput struct {
	EntriesInput
	Before string `json:"before,omitempty" doc:"The entry to put them in front of. Empty for the end"`
}

// playlistInput is a request with a body about the playlist in the path.
type playlistInput[T any] struct {
	ItemInput
	Body T
}

func playlistOp(method, path, id, summary string) huma.Operation {
	return houseOp("Playlists", method, "/playlists"+path, id, summary)
}

func (p playlistRoutes) listRoutes(api huma.API) {
	list := playlistOp(http.MethodGet, "", "list-playlists", "List the automatic playlists, and then the others by name")
	list.Description = "Automatic playlists have fixed IDs: favorites, recently-added, recently-played, and most-played. " +
		"They can be read, played, copied, and exported, but not changed."
	huma.Register(api, list, func(ctx context.Context, _ *struct{}) (*body[playlistList], error) {
		playlists, err := p.List(ctx)
		return answer(playlistList{playlists}, err)
	})
	huma.Register(api, playlistOp(http.MethodGet, "/{id}", "get-playlist", "Get a playlist without its songs"),
		func(ctx context.Context, in *ItemInput) (*body[model.Playlist], error) {
			return answer(p.Get(ctx, in.ID))
		})

	create := playlistOp(http.MethodPost, "", "create-playlist", "Make a playlist, empty or with songs")
	create.DefaultStatus = http.StatusCreated
	huma.Register(api, create, func(ctx context.Context, in *body[NewPlaylistInput]) (*body[model.Playlist], error) {
		return answer(p.Create(ctx, in.Body.Name, in.Body.songs()))
	})
	duplicate := playlistOp(http.MethodPost, "/{id}/duplicate", "duplicate-playlist", "Copy a playlist")
	duplicate.Description = "The copy of an automatic playlist keeps the songs that are in it now, and can be changed."
	duplicate.DefaultStatus = http.StatusCreated
	huma.Register(api, duplicate, func(ctx context.Context, in *playlistInput[DuplicateInput]) (*body[model.Playlist], error) {
		return answer(p.Duplicate(ctx, in.ID, in.Body.Name))
	})
	huma.Register(api, playlistOp(http.MethodPatch, "/{id}", "rename-playlist", "Rename a playlist. Its ID stays"),
		func(ctx context.Context, in *playlistInput[PlaylistNameInput]) (*body[model.Playlist], error) {
			return answer(p.Rename(ctx, in.ID, in.Body.Name))
		})
	huma.Register(api, playlistOp(http.MethodDelete, "/{id}", "delete-playlist", "Delete a playlist. Its songs stay in the library"),
		func(ctx context.Context, in *ItemInput) (*struct{}, error) { return nil, p.Delete(ctx, in.ID) })
}

func (p playlistRoutes) songRoutes(api huma.API) {
	const path = "/{id}/tracks"
	songs := playlistOp(http.MethodGet, path, "list-playlist-tracks", "List the songs of a playlist in order")
	songs.Description = "The same song can be there twice, so changes name entries. Songs whose files are gone stay, with missing set. " +
		"Those of a music folder that was removed come back if it is added again."
	huma.Register(api, songs, func(ctx context.Context, in *ItemPageInput) (*body[model.Page[model.PlaylistEntry]], error) {
		return answer(p.Entries(ctx, in.ID, in.in()))
	})
	add := playlistOp(http.MethodPost, path, "add-to-playlist", "Add songs at the end of a playlist")
	add.Description = "A playlist can have 50,000 songs. If there are too many, none is added."
	add = WithConflict(api, add)
	add.Responses["409"].Description = "The playlist has some of these songs already. Repeat the request with a choice in repeats"
	huma.Register(api, add, func(ctx context.Context, in *playlistInput[AddSongsInput]) (*body[model.PlaylistAddition], error) {
		return answer(p.Add(ctx, in.ID, in.Body.songs(), in.Body.Repeats))
	})

	move := playlistOp(http.MethodPost, "/{id}/move", "move-in-playlist", "Move songs in a playlist")
	move.Description = "They end up next to each other, in the order of entryIds."
	huma.Register(api, move, func(ctx context.Context, in *playlistInput[MoveEntriesInput]) (*struct{}, error) {
		return nil, p.Move(ctx, in.ID, in.Body.EntryIDs, in.Body.Before)
	})
	huma.Register(api, playlistOp(http.MethodPost, "/{id}/remove", "remove-from-playlist", "Remove songs from a playlist"),
		func(ctx context.Context, in *playlistInput[EntriesInput]) (*struct{}, error) {
			return nil, p.Remove(ctx, in.ID, in.Body.EntryIDs)
		})
	missing := playlistOp(http.MethodPost, "/{id}/remove-missing", "remove-missing-from-playlist", "Remove the songs that missingCount counts")
	missing.Description = "Songs on a share that is only disconnected stay."
	huma.Register(api, missing,
		func(ctx context.Context, in *ItemInput) (*body[model.Playlist], error) {
			return answer(p.RemoveMissing(ctx, in.ID))
		})
}

// ImportInput is an M3U file as the whole body.
type ImportInput struct {
	FileName string `query:"fileName" maxLength:"1000" doc:"Names the playlist, unless the file has a name in it"`
	RawBody  []byte `contentType:"application/octet-stream"`
}

// ExportInput asks for a playlist as a file.
type ExportInput struct {
	ItemInput
	Paths string `query:"paths" enum:"relative,full" default:"relative" doc:"relative paths start in the music folder. full ones are those on this server"`
}

type exportOutput struct {
	ContentType        string `header:"Content-Type"`
	ContentDisposition string `header:"Content-Disposition"`
	Body               []byte
}

func (p playlistRoutes) fileRoutes(api huma.API) {
	load := playlistOp(http.MethodPost, "/import", "import-playlist", "Make a playlist from an M3U or M3U8 file")
	load.Description = "The body is the file, 16 MiB at most. Songs are found by the end of their path, or by their file name " +
		"with the title or length. If none is found, there is no new playlist."
	load.MaxBodyBytes, load.BodyReadTimeout = playlist.MaxFileSize, uploadTimeout
	huma.Register(api, load, func(ctx context.Context, in *ImportInput) (*body[model.PlaylistImport], error) {
		return answer(p.Import(ctx, in.FileName, in.RawBody))
	})

	export := playlistOp(http.MethodGet, "/{id}/export", "export-playlist", "Download a playlist as an M3U8 file")
	export.Responses = map[string]*huma.Response{
		"200": {Description: "The file", Content: map[string]*huma.MediaType{
			playlistType: {Schema: &huma.Schema{Type: huma.TypeString, Format: "binary"}},
		}},
		"default": errorResponse(api),
	}
	huma.Register(api, export, func(ctx context.Context, in *ExportInput) (*exportOutput, error) {
		name, data, err := p.Export(ctx, in.ID, in.Paths == "full")
		if err != nil {
			return nil, err
		}
		return &exportOutput{
			ContentType:        playlistType + "; charset=utf-8",
			ContentDisposition: mime.FormatMediaType("attachment", map[string]string{"filename": cmp.Or(fileName(name), "Playlist") + ".m3u8"}),
			Body:               data,
		}, nil
	})
}

// maxFileName leaves room for an extension and a number. File systems allow 255 bytes.
const maxFileName = 240

// fileName replaces what file names can't have on some systems.
func fileName(name string) string {
	for n := utf8.RuneCountInString(name); len(name) > maxFileName; n-- {
		name = charset.Cut(name, n)
	}
	return strings.Trim(strings.Map(func(r rune) rune {
		if strings.ContainsRune(`/\:*?"<>|`, r) {
			return '_'
		}
		return r
	}, name), " .")
}
