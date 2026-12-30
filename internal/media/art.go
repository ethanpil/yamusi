package media

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// receiverArtSize is enough for a receiver's display and on-screen menu. Large pictures are slow to
// load there, or don't show at all.
const receiverArtSize = 480

// ArtURL returns the address of a small JPEG for a receiver to show. kind is one of the Art
// constants. It doesn't check that there is art: receivers show nothing if there isn't.
func (s *Server) ArtURL(ctx context.Context, receiverHost, kind, id string) (string, error) {
	return s.address(ctx, receiverHost, target{
		kind: KindArt,
		// The tag has no use here, so the kind of thing takes its place in the ID.
		id:        kind + "." + id,
		rendition: rendition{mode: modeArt, extension: "jpg"},
	})
}

func (s *Server) serveArt(w *response, r *http.Request, t target) error {
	if s.options.Art == nil {
		http.NotFound(w, r)
		return nil
	}
	kind, id, _ := strings.Cut(t.id, ".")
	picture, err := s.options.Art.Art(r.Context(), kind, id, receiverArtSize)
	if err != nil {
		return fmt.Errorf("find art: %w", err)
	}
	w.Header().Set("Content-Type", mimeTypes[t.rendition.extension])
	w.Header().Set("Cache-Control", "max-age=3600")
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(picture))
	return nil
}
