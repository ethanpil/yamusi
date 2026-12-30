package media

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

// TrackRequest asks for the address of a song.
type TrackRequest struct {
	// ReceiverHost is the receiver that will fetch it. It may include a port.
	ReceiverHost string
	TrackID      string
	// Listeners are all the zones that will hear it, on every linked receiver.
	Listeners []Listener
	// Start is where to begin.
	Start time.Duration
	// Tag comes back in Fetch, to tell apart the same song at two places of a queue. It may hold
	// letters, digits, hyphens, and underscores.
	Tag string
}

// source is a file and what to make of it.
type source struct {
	path      string
	rendition rendition
	// duration is the length of the whole file, or 0.
	duration time.Duration
}

// Track returns a song in the best format that all listeners can play. It returns ErrUnavailable if
// the file is known to be out of reach.
func (s *Server) Track(ctx context.Context, q TrackRequest) (Item, error) {
	track, err := s.options.Tracks.TrackFile(ctx, q.TrackID)
	if err != nil {
		return Item{}, fmt.Errorf("prepare a song: %w", err)
	}
	if track.Missing {
		return Item{}, fmt.Errorf("prepare a song: %w", ErrUnavailable)
	}
	duration := time.Duration(track.Duration * float64(time.Second))
	start := max(q.Start, 0).Truncate(time.Millisecond)
	if duration > 0 && start >= duration {
		return Item{}, errors.New("prepare a song: the position is after its end")
	}
	r, format := renditionOf(track, q.Listeners, start)
	item, err := s.fileItem(ctx, q.ReceiverHost, target{kind: KindTrack, id: q.TrackID, tag: q.Tag, rendition: r},
		source{path: track.Path, rendition: r, duration: duration})
	if err != nil {
		return Item{}, err
	}
	item.Format = format
	if r.mode == modeOriginal {
		item.Size, item.Seekable = track.Size, true
	}
	return item, nil
}

// fileItem describes something with an end.
func (s *Server) fileItem(ctx context.Context, receiverHost string, t target, src source) (Item, error) {
	address, err := s.address(ctx, receiverHost, t)
	if err != nil {
		return Item{}, err
	}
	return Item{URL: address, MIME: mimeTypes[t.rendition.extension], Duration: src.length(), source: src}, nil
}

// length is how long the rendition plays, or 0 if that is unknown.
func (src source) length() time.Duration {
	if src.duration == 0 {
		return 0
	}
	return max(src.duration-src.rendition.start, 0) + src.rendition.leadIn
}

func (s *Server) serveTrack(w *response, r *http.Request, t target) error {
	track, err := s.options.Tracks.TrackFile(r.Context(), t.id)
	if err != nil {
		return err
	}
	src := source{
		path: track.Path, rendition: t.rendition,
		duration: time.Duration(track.Duration * float64(time.Second)),
	}
	if t.rendition.mode == modeOriginal {
		return serveOriginal(w, r, src)
	}
	return s.serveConverted(w, r, src)
}

// DLNA flags. OP says whether range requests work at once, and CI that the sound was converted. The
// long number means: streamed as fast as the receiver reads, in the background too, by DLNA 1.5. The 8
// in front says that the server sets the pace, so the receiver doesn't wait for a large buffer to fill.
const (
	dlnaOriginal  = "DLNA.ORG_OP=01;DLNA.ORG_CI=0;DLNA.ORG_FLAGS=01700000000000000000000000000000"
	dlnaConverted = "DLNA.ORG_OP=00;DLNA.ORG_CI=1;DLNA.ORG_FLAGS=01700000000000000000000000000000"
	dlnaLive      = "DLNA.ORG_OP=00;DLNA.ORG_CI=1;DLNA.ORG_FLAGS=81700000000000000000000000000000"
)

// describe sets the headers that tell receivers what they get.
func describe(w http.ResponseWriter, src source, dlna string) {
	h := w.Header()
	h.Set("Content-Type", mimeTypes[src.rendition.extension])
	setDLNA(h, dlna)
	if length := src.length(); length > 0 {
		h.Set("X-Content-Duration", strconv.FormatFloat(length.Seconds(), 'f', 3, 64))
	}
}

// setDLNA writes the names as the standard does and not as Go would, in case a receiver compares
// them exactly.
func setDLNA(h http.Header, features string) {
	h["transferMode.dlna.org"] = []string{"Streaming"}
	h["contentFeatures.dlna.org"] = []string{features}
}

func serveOriginal(w *response, r *http.Request, src source) error {
	describe(w, src, dlnaOriginal)
	return serveFile(w, r, src.path)
}

// serveFile sends a finished file, or the parts of it that were asked for.
func serveFile(w *response, r *http.Request, path string) error {
	file, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	defer func() { _ = file.Close() }() // It was only read.
	info, err := file.Stat()
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%w: %s isn't a file", ErrUnavailable, path)
	}
	http.ServeContent(w, r, "", info.ModTime(), file)
	return nil
}

// convert starts to convert a source, or finds an earlier conversion. The caller must release the job.
func (s *Server) convert(src source) (*job, error) {
	info, err := os.Stat(src.path)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	// A file that changed must be converted again.
	key := fmt.Sprintf("%s|%d|%d|%s", src.path, info.Size(), info.ModTime().UnixNano(), src.rendition)
	return s.cache.acquire(key, func(out string) []string { return fileArgs(src, out) })
}

func (s *Server) serveConverted(w *response, r *http.Request, src source) error {
	if r.Method == http.MethodHead {
		describe(w, src, dlnaConverted)
		w.WriteHeader(http.StatusOK)
		return nil
	}
	j, err := s.convert(src) //nolint:contextcheck // A conversion outlives the request that started it.
	if err != nil {
		return err
	}
	defer s.cache.release(j)
	if !j.ended() && canFollow(r, src.rendition) {
		describe(w, src, dlnaConverted)
		// A partial answer needs the size. The standard allows to ignore the range instead.
		w.Header().Set("Accept-Ranges", "none")
		return j.follow(r.Context(), w, flusher(w))
	}
	if err := j.wait(r.Context()); err != nil {
		return err
	}
	describe(w, src, dlnaConverted)
	return serveFile(w, r, j.path)
}

// canFollow reports whether the file can be sent while it is written. If not, the receiver waits for
// the end of the conversion, which takes seconds.
func canFollow(r *http.Request, rendition rendition) bool {
	// An MP3 gets its length written to the front at the end. Without it, receivers show a wrong one.
	if rendition.extension == "mp3" {
		return false
	}
	requested := strings.ReplaceAll(r.Header.Get("Range"), " ", "")
	return requested == "" || requested == "bytes=0-"
}

func flusher(w http.ResponseWriter) func() {
	control := http.NewResponseController(w)
	return func() {
		_ = control.Flush() // If the receiver is gone, the next write fails.
	}
}
