// Package media serves everything that receivers fetch: songs, radio, announcements, and album art,
// over plain HTTP and without a login. Each address carries a signature instead.
//
// Track, Station, Clip, and ArtURL return addresses to hand to a receiver. The Server itself is
// the handler behind them. Song files are sent untouched when every listener can play them, and
// are converted with FFmpeg otherwise. See Choose.
package media

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ethanpil/yamusi/internal/store"
)

// ErrUnavailable means that a song's file can't be reached now, such as on a share that is
// disconnected.
var ErrUnavailable = errors.New("the song's file can't be reached")

// TrackSource finds a song's file. *store.Store is one.
type TrackSource interface {
	TrackFile(ctx context.Context, trackID string) (store.TrackFile, error)
}

// StationSource finds the address of a station.
type StationSource interface {
	// StationURL returns foreign if strangers chose the address, and not somebody in this household. It then has to be
	// on the internet.
	StationURL(ctx context.Context, stationID string) (address string, foreign bool, err error)
}

// ClipFile is a recording to announce.
type ClipFile struct {
	// Name is the file's path inside the data directory. Its content never changes.
	Name string
	// Duration may be 0 if it is unknown.
	Duration time.Duration
}

// ClipSource finds the recording of an announcement.
type ClipSource interface {
	ClipFile(ctx context.Context, clipID string) (ClipFile, error)
}

// Kinds of things that art can belong to.
const (
	ArtTrack   = "track"
	ArtAlbum   = "album"
	ArtStation = "station"
)

// ArtProvider returns art as a JPEG that fits in a square of maxSize pixels, or store.ErrNotFound.
type ArtProvider interface {
	Art(ctx context.Context, kind, id string, maxSize int) ([]byte, error)
}

// Kinds of things that receivers fetch.
const (
	KindTrack   = "track"
	KindStation = "station"
	KindClip    = "clip"
	KindArt     = "art"
)

// Fetch is a receiver's request for something.
type Fetch struct {
	Kind string
	ID   string
	// Tag is what the caller put in the address, such as a queue item's ID.
	Tag string
	// Start is where in the song the address begins.
	Start time.Duration
	// Remote is the address that asked. Zones of one receiver share it.
	Remote netip.Addr
	// Range is the header of the same name. It is empty for a fetch from the start.
	Range string
	At    time.Time
}

// FetchResult is how a Fetch ended.
type FetchResult struct {
	Bytes int64
	// Complete is true if everything that was asked for was sent. Receivers often stop early, so
	// false isn't a failure.
	Complete bool
}

// Options are what a Server needs. The sources may be nil if nothing asks for their kind.
type Options struct {
	// Secret signs the addresses. See LoadSecret.
	Secret []byte
	// DataDir holds recordings and the cache of converted songs.
	DataDir string
	// MediaURL is the base address for receivers, or empty to use the local address that routes to
	// each of them.
	MediaURL string
	// HTTPAddr is where the server listens for plain HTTP, such as ":8480".
	HTTPAddr string
	// FFmpeg is a program name to look up in PATH, or a path.
	FFmpeg string

	Tracks   TrackSource
	Stations StationSource
	Clips    ClipSource
	Art      ArtProvider
	Log      *slog.Logger

	// OnFetch, OnFetchEnd, and OnTitle may be nil. They are called while the receiver waits, so they
	// must return fast, and from many goroutines. Not called for HEAD requests.
	OnFetch    func(Fetch)
	OnFetchEnd func(Fetch, FetchResult)
	// OnTitle reports what a station says it plays, each time that changes.
	OnTitle func(f Fetch, title string)

	// AllowLoopback lets stations be on this machine. Only tests and the simulator need it.
	AllowLoopback bool
	// CacheLimit is how many bytes of converted songs to keep. 0 means the default of 4 GiB. Songs
	// that are being fetched stay, even above the limit.
	CacheLimit int64
	// Conversions is how many songs are converted at the same time. 0 means to choose by the number
	// of processors.
	Conversions int
}

const defaultCacheLimit = 4 << 30

// Server makes media addresses and serves them. It is safe for concurrent use.
type Server struct {
	options  Options
	log      *slog.Logger
	httpAddr atomic.Pointer[string]
	ffmpeg   *ffmpeg
	cache    *cache
	upstream *upstream
	codecs   codecMemory
	test     atomic.Pointer[testSounds]

	// ctx ends when the server closes, and with it every radio stream.
	ctx    context.Context
	cancel context.CancelFunc
	mu     sync.Mutex
	proxy  *proxy
}

// New returns a Server and empties the cache of an earlier run. The caller must close it.
func New(o Options) (*Server, error) {
	if len(o.Secret) < secretSize {
		return nil, errors.New("prepare media: the signing secret is too short")
	}
	if o.Log == nil {
		o.Log = slog.Default()
	}
	if o.CacheLimit <= 0 {
		o.CacheLimit = defaultCacheLimit
	}
	if o.Conversions <= 0 {
		// Leaves room for the rest of the machine. One song needs only a few seconds.
		o.Conversions = min(max(runtime.NumCPU()/2, 1), 4)
	}
	s := &Server{
		options:  o,
		log:      o.Log,
		ffmpeg:   &ffmpeg{program: o.FFmpeg, log: o.Log},
		upstream: newUpstream(o.AllowLoopback),
	}
	s.SetHTTPAddr(o.HTTPAddr)
	var err error
	s.cache, err = newCache(filepath.Join(o.DataDir, "cache", "transcode"), o.CacheLimit, o.Conversions, s.ffmpeg.run, o.Log)
	if err != nil {
		return nil, fmt.Errorf("prepare the cache for converted songs: %w", err)
	}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	return s, nil
}

// Close stops all conversions and radio streams. Requests for files go on.
func (s *Server) Close() error {
	s.cancel()
	s.cache.close()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.proxy == nil {
		return nil
	}
	return s.proxy.close()
}

// SetHTTPAddr changes Options.HTTPAddr, for when the system chose the port.
func (s *Server) SetHTTPAddr(addr string) { s.httpAddr.Store(&addr) }

// Item is something for a receiver to play.
type Item struct {
	URL string
	// MIME is the type, such as audio/flac.
	MIME string
	// Duration counts from where the address starts. It is 0 for radio, or if it is unknown.
	Duration time.Duration
	// Size is the number of bytes, or 0 if it is unknown.
	Size int64
	// Seekable says that range requests are answered at once. For anything else, seek with a new
	// address that has another start.
	Seekable bool
	// Format says how a song is sent.
	Format Format

	source source
}

// Prepare converts a song or recording now, so that a receiver can fetch it without waiting, and
// returns when it is ready. It does nothing for what needs no conversion. If ctx ends first, the
// conversion may be dropped to make room for others.
func (s *Server) Prepare(ctx context.Context, item Item) error {
	if item.source.path == "" || item.source.rendition.mode == modeOriginal {
		return nil
	}
	j, err := s.convert(item.source) //nolint:contextcheck // A conversion outlives the request that started it.
	if err != nil {
		return err
	}
	defer s.cache.release(j)
	return j.wait(ctx)
}

// ServeHTTP serves /media/. Everything that isn't signed looks as if it didn't exist.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	t, ok := s.verify(r.URL.Path)
	if !ok {
		http.NotFound(w, r)
		return
	}
	f := Fetch{
		Kind: t.kind, ID: t.id, Tag: t.tag, Start: t.rendition.start,
		Remote: remoteAddr(r), Range: r.Header.Get("Range"), At: time.Now(),
	}
	out := &response{ResponseWriter: w}
	if r.Method == http.MethodGet && t.kind != kindTest {
		defer s.report(r.Context(), f, out)()
	}
	if err := s.serve(out, r, t, f); err != nil {
		s.fail(out, r, f, err)
	}
}

// report tells the hooks that a fetch began. The returned function tells them that it ended.
func (s *Server) report(ctx context.Context, f Fetch, out *response) (end func()) {
	if s.options.OnFetch != nil {
		s.options.OnFetch(f)
	}
	return func() {
		s.log.Debug("receiver fetched media", "kind", f.Kind, "id", f.ID, "remote", f.Remote,
			"range", f.Range, "bytes", out.bytes, "complete", out.complete(ctx))
		if s.options.OnFetchEnd != nil {
			s.options.OnFetchEnd(f, FetchResult{Bytes: out.bytes, Complete: out.complete(ctx)})
		}
	}
}

func (s *Server) serve(w *response, r *http.Request, t target, f Fetch) error {
	switch t.kind {
	case KindTrack:
		return s.serveTrack(w, r, t)
	case KindClip:
		return s.serveClip(w, r, t)
	case KindStation:
		return s.serveStation(w, r, t, f)
	case KindArt:
		return s.serveArt(w, r, t)
	case kindTest:
		return s.serveTest(w, r, t)
	default:
		return store.ErrNotFound
	}
}

// fail answers with an error, or cuts the connection if the answer has begun. That is the only way to
// say that something is missing at the end.
func (s *Server) fail(w *response, r *http.Request, f Fetch, err error) {
	w.failed = true
	if r.Context().Err() != nil || s.ctx.Err() != nil || errors.Is(err, errReceiverGone) {
		return
	}
	level := slog.LevelWarn
	if f.Kind == KindArt && errors.Is(err, store.ErrNotFound) {
		level = slog.LevelDebug // Many songs have no art.
	}
	s.log.Log(r.Context(), level, "can't send media to a receiver", "kind", f.Kind, "id", f.ID, "remote", f.Remote, "error", err)
	if w.started {
		panic(http.ErrAbortHandler)
	}
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, store.ErrNotFound), errors.Is(err, ErrUnavailable):
		status = http.StatusNotFound
	case f.Kind == KindStation:
		status = http.StatusBadGateway
	}
	clear(w.Header())
	http.Error(w, http.StatusText(status), status)
}

func remoteAddr(r *http.Request) netip.Addr {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}
	}
	return addr.Unmap()
}

// localURL joins the parts of an address that a receiver fetches.
func localURL(base, path string) string {
	return base + (&url.URL{Path: path}).EscapedPath()
}
