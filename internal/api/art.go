package api

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"

	"github.com/ethanpil/yamusi/internal/library/artwork"
)

// artCaching lets browsers show a picture again without asking, and look for a new one in the
// background after 10 minutes. A picture that is known to be new has another address, so the wait
// matters only for changes that yamusi doesn't notice, such as a new cover on a share.
const artCaching = "private, max-age=600, stale-while-revalidate=2592000"

// ArtInput names a picture.
type ArtInput struct {
	Kind string `path:"kind" enum:"album,track,artist,folder"`
	ID   string `path:"id"`
	Size int    `query:"size" minimum:"1" maximum:"1200" default:"320" doc:"Pixels that the longer side should have. The picture can be a little larger, and is smaller if the original is"`
	// Version is only here to be documented.
	Version string `query:"v" doc:"Part of the addresses in artUrl, which changes when the picture does. It selects nothing"`
}

func (s LibraryServices) artRoutes(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "get-art", Method: http.MethodGet, Path: "/art/{kind}/{id}",
		Summary: "Get the picture of an album, song, artist, or folder",
		Description: "Add `&size=` to the `artUrl` of an item. The answer is 404 if there is no picture, " +
			"which is only known by asking.",
		Tags:      []string{"Library"},
		Responses: pictureResponses(api, "image/jpeg"),
	}, func(ctx context.Context, in *ArtInput) (*huma.StreamResponse, error) {
		picture, err := s.Artwork.Get(ctx, artwork.Kind(in.Kind), in.ID, in.Size)
		if errors.Is(err, artwork.ErrNone) {
			return nil, huma.Error404NotFound("There is no picture.")
		}
		if err != nil {
			return nil, err
		}
		return &huma.StreamResponse{Body: func(ctx huma.Context) { sendPicture(ctx, picture) }}, nil
	})
}

// pictureResponses documents an operation that answers with a picture.
func pictureResponses(api huma.API, types ...string) map[string]*huma.Response {
	content := map[string]*huma.MediaType{}
	for _, name := range types {
		content[name] = &huma.MediaType{Schema: &huma.Schema{Type: huma.TypeString, Format: "binary"}}
	}
	return map[string]*huma.Response{
		"200":     {Description: "The picture", Content: content},
		"304":     {Description: "The picture is still the one in If-None-Match"},
		"default": errorResponse(api),
	}
}

func sendPicture(ctx huma.Context, picture artwork.Image) {
	r, w := humago.Unwrap(ctx)
	header := w.Header()
	header.Set("Content-Type", picture.Type)
	header.Set("ETag", `"`+picture.ETag+`"`)
	header.Set("Cache-Control", artCaching)
	// It compares the ETag with what the client has, and answers HEAD requests.
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(picture.Data))
}
