package media

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"time"
)

// Announcements are always MP3: every model plays it, and it starts sooner than WAV or FLAC.
const (
	clipRate    = 48_000
	clipBitrate = 192
)

// ClipRequest asks for the address of a recording.
type ClipRequest struct {
	// ReceiverHost is the receiver that will fetch it. It may include a port.
	ReceiverHost string
	ClipID       string
	// LeadIn is silence before the recording, for receivers that swallow the first moment.
	LeadIn time.Duration
	// Tag comes back in Fetch.
	Tag string
}

// Clip returns a recording, converted to MP3. Prepare it before the music stops.
func (s *Server) Clip(ctx context.Context, q ClipRequest) (Item, error) {
	r := rendition{
		mode: modeConvert, extension: "mp3", rate: clipRate,
		leadIn: max(q.LeadIn, 0).Truncate(time.Millisecond),
	}
	src, err := s.clipSource(ctx, q.ClipID, r)
	if err != nil {
		return Item{}, fmt.Errorf("prepare a recording: %w", err)
	}
	item, err := s.fileItem(ctx, q.ReceiverHost, target{kind: KindClip, id: q.ClipID, tag: q.Tag, rendition: r}, src)
	if err != nil {
		return Item{}, err
	}
	item.Format = Format{Extension: r.extension, SampleRate: r.rate}
	return item, nil
}

func (s *Server) clipSource(ctx context.Context, id string, r rendition) (source, error) {
	clip, err := s.options.Clips.ClipFile(ctx, id)
	if err != nil {
		return source{}, err
	}
	// Whatever a feature stores as a name, nothing outside the data directory is ever served.
	if !filepath.IsLocal(clip.Name) {
		return source{}, errors.New("the recording isn't in the data directory")
	}
	src := source{path: filepath.Join(s.options.DataDir, clip.Name), rendition: r, duration: clip.Duration}
	return src, nil
}

func (s *Server) serveClip(w *response, r *http.Request, t target) error {
	src, err := s.clipSource(r.Context(), t.id, t.rendition)
	if err != nil {
		return err
	}
	return s.serveConverted(w, r, src)
}
