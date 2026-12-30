package media

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
)

// Errors about stations. The messages of wrapped ones are for logs.
var (
	// ErrStationUnreachable means that the station's server didn't answer, or refused.
	ErrStationUnreachable = errors.New("the station can't be reached")
	// ErrNotStation means that the address leads to something without sound.
	ErrNotStation = errors.New("there is no station at this address")
)

const (
	// maxPlaylistDepth limits playlists in playlists, which could be endless.
	maxPlaylistDepth = 4
	// maxAttempts is how many addresses are tried for one station. A playlist can name thousands, each with a playlist
	// that names more, and yamusi would flood somebody's server.
	maxAttempts     = 20
	maxPlaylistSize = 256 << 10
	maxRedirects    = 10
	// sniffLimit must hold two frames of any codec, and is also the buffer for parsing frames.
	sniffLimit = 16 << 10
)

// upstream connects to stations.
type upstream struct {
	client *http.Client
}

func newUpstream(allowLoopback bool) *upstream {
	dial := stationDialer(allowLoopback)
	transport := &http.Transport{
		// The address check only works for direct connections.
		Proxy: nil,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			conn, err := dial(ctx, network, address)
			if err != nil {
				return nil, err
			}
			return &shoutcastConn{Conn: conn}, nil
		},
		// A HTTPS connection starts with the server's bytes too, and they never look like SHOUTcast.
		TLSHandshakeTimeout:    dialTimeout,
		ResponseHeaderTimeout:  silenceTimeout,
		MaxResponseHeaderBytes: maxHeaderSize,
		// Streams never end, so their connections can't be used again.
		DisableKeepAlives:  true,
		DisableCompression: true,
	}
	return &upstream{client: &http.Client{Transport: transport, CheckRedirect: checkRedirect}}
}

func checkRedirect(r *http.Request, via []*http.Request) error {
	if len(via) >= maxRedirects {
		return errors.New("too many redirects")
	}
	return checkURL(r.URL)
}

func checkURL(u *url.URL) error {
	if u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "" {
		return fmt.Errorf("%w: only http and https work", ErrStationAddress)
	}
	return nil
}

// stream is an open connection to a station.
type stream struct {
	// hls is set for HTTP Live Streaming, which FFmpeg reads by itself. body is nil then.
	hls string
	// foreign is true if hls may only lead to the internet.
	foreign bool
	// body is the sound alone.
	body  *bufio.Reader
	close func()
	name  string
}

// search is the way to a station's sound, through playlists.
type search struct {
	*upstream
	onTitle func(string)
	// attempts is how many more addresses may be tried.
	attempts int
}

// open follows redirects and playlists until it finds sound. foreign is as in StationSource. onTitle gets the titles
// inside the stream. The caller must close the stream.
func (u *upstream) open(ctx context.Context, address string, foreign bool, onTitle func(string)) (*stream, error) {
	way := newTrail(foreign)
	ctx = withTrail(ctx, way)
	s := search{upstream: u, onTitle: onTitle, attempts: maxAttempts}
	st, err := s.follow(ctx, address, maxPlaylistDepth)
	if err != nil {
		return nil, fmt.Errorf("open a station: %w", err)
	}
	st.foreign = way.foreign.Load()
	return st, nil
}

func (s *search) follow(ctx context.Context, address string, depth int) (*stream, error) {
	s.attempts--
	response, err := s.get(ctx, address)
	if err != nil {
		return nil, err
	}
	body := bufio.NewReaderSize(response.Body, sniffLimit)
	closeBody := func() { _ = response.Body.Close() } // Ending a stream early isn't a failure.
	if !isPlaylist(response, body) {
		if err := checkSound(response, body); err != nil {
			closeBody()
			return nil, err
		}
		return newStream(response, body, closeBody, s.onTitle), nil
	}
	text, err := io.ReadAll(io.LimitReader(body, maxPlaylistSize))
	closeBody()
	if err != nil {
		return nil, fmt.Errorf("%w: read the playlist: %w", ErrStationUnreachable, err)
	}
	// Relative addresses count from where redirects ended.
	base := response.Request.URL
	if bytes.Contains(text, []byte("#EXT-X-")) {
		return &stream{hls: base.String(), close: func() {}}, nil
	}
	if depth == 0 {
		return nil, fmt.Errorf("%w: too many playlists in playlists", ErrNotStation)
	}
	return s.firstOf(ctx, playlistEntries(base, string(text)), depth-1)
}

// firstOf opens the first address that works. Playlists often list several servers of one station.
func (s *search) firstOf(ctx context.Context, addresses []string, depth int) (*stream, error) {
	err := fmt.Errorf("%w: the playlist is empty", ErrNotStation)
	for _, address := range addresses {
		if s.attempts <= 0 {
			break
		}
		var st *stream
		if st, err = s.follow(ctx, address, depth); err == nil {
			return st, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	return nil, err
}

func (u *upstream) get(ctx context.Context, address string) (*http.Response, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrStationAddress, err)
	}
	if err := checkURL(request.URL); err != nil {
		return nil, err
	}
	// SHOUTcast sends a web page to programs that look like browsers.
	request.Header.Set("User-Agent", "yamusi")
	request.Header.Set("Icy-MetaData", "1")
	response, err := u.client.Do(request)
	if errors.Is(err, ErrStationAddress) {
		return nil, err
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrStationUnreachable, err)
	}
	if response.StatusCode != http.StatusOK {
		_ = response.Body.Close()
		return nil, fmt.Errorf("%w: it answered %s", ErrStationUnreachable, response.Status)
	}
	return response, nil
}

func newStream(response *http.Response, body *bufio.Reader, closeBody func(), onTitle func(string)) *stream {
	st := &stream{body: body, close: closeBody, name: cleanTitle(response.Header.Get("Icy-Name"))}
	if interval, err := strconv.Atoi(response.Header.Get("Icy-Metaint")); err == nil && interval > 0 {
		icy := &icyReader{source: body, interval: interval, left: interval, onTitle: onTitle}
		st.body = bufio.NewReaderSize(icy, sniffLimit)
	}
	return st
}

func contentType(response *http.Response) string {
	value, _, err := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if err != nil {
		return ""
	}
	return value
}

var playlistTypes = []string{
	"audio/x-mpegurl", "audio/mpegurl", "application/x-mpegurl", "application/mpegurl",
	"application/vnd.apple.mpegurl", "application/vnd.apple.mpegurl.audio",
	"audio/x-scpls", "audio/scpls", "application/pls+xml",
}

func isPlaylist(response *http.Response, body *bufio.Reader) bool {
	kind := contentType(response)
	if slices.Contains(playlistTypes, kind) {
		return true
	}
	// A few bytes are enough, and come at once even from a slow station. An error shows up again when
	// the body is read.
	head, _ := body.Peek(len("[playlist]"))
	head = bytes.ToLower(bytes.TrimPrefix(head, []byte("\ufeff")))
	if bytes.HasPrefix(head, []byte("#extm3u")) || bytes.HasPrefix(head, []byte("[playlist")) {
		return true
	}
	// Some servers send playlists as plain text or as nothing in particular.
	if strings.HasPrefix(kind, "audio/") {
		return false
	}
	extension := strings.ToLower(path.Ext(response.Request.URL.Path))
	return slices.Contains([]string{".m3u", ".m3u8", ".pls"}, extension) && bytes.HasPrefix(head, []byte("http"))
}

// checkSound refuses web pages and pictures. Anything else might be sound, whatever its server says.
func checkSound(response *http.Response, body *bufio.Reader) error {
	kind := contentType(response)
	major, _, _ := strings.Cut(kind, "/")
	if major == "text" || major == "image" || kind == "application/json" || kind == "application/xhtml+xml" {
		return fmt.Errorf("%w: it sends %s", ErrNotStation, kind)
	}
	// Some servers call their error pages sound.
	head, _ := body.Peek(min(body.Buffered(), sniffLimit)) // isPlaylist waited for the first bytes.
	head = bytes.ToLower(bytes.TrimLeft(head, "\ufeff \t\r\n"))
	for _, start := range []string{"<!doc", "<html", "<?xml"} {
		if bytes.HasPrefix(head, []byte(start)) {
			return fmt.Errorf("%w: it sends a web page", ErrNotStation)
		}
	}
	return nil
}

// playlistEntries reads the addresses from an M3U or PLS file.
func playlistEntries(base *url.URL, text string) []string {
	var out []string
	pls := strings.HasPrefix(strings.ToLower(strings.TrimLeft(text, "\ufeff \t\r\n")), "[playlist")
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(strings.TrimPrefix(line, "\ufeff"))
		if pls {
			key, value, _ := strings.Cut(line, "=")
			if !strings.HasPrefix(strings.ToLower(key), "file") {
				continue
			}
			line = strings.TrimSpace(value)
		}
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if u, err := base.Parse(line); err == nil {
			out = append(out, u.String())
		}
	}
	return out
}
