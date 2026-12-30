package media

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"
)

// StationRequest asks for the address of a station.
type StationRequest struct {
	// ReceiverHost is the receiver that will fetch it. It may include a port.
	ReceiverHost string
	StationID    string
	// Tag comes back in Fetch.
	Tag string
}

// StationInfo is what a station's server tells about it.
type StationInfo struct {
	// Name may be empty.
	Name string
	// Codec is what receivers will get: mp3 or aac.
	Codec string
	// Original is true if the sound is passed on as it is.
	Original bool
}

// Station returns a station as a stream without an end. The first time, it connects to the station to
// find out what it sends, which can fail with one of the ErrStation errors or ErrNotStation.
func (s *Server) Station(ctx context.Context, q StationRequest) (Item, error) {
	address, foreign, err := s.options.Stations.StationURL(ctx, q.StationID)
	if err != nil {
		return Item{}, fmt.Errorf("prepare a station: %w", err)
	}
	codec, ok := s.codecs.get(address)
	if !ok {
		info, err := s.probe(ctx, address, foreign)
		if err != nil {
			return Item{}, err
		}
		codec = info.Codec
	}
	r := rendition{mode: modeLive, extension: codec}
	link, err := s.address(ctx, q.ReceiverHost, target{kind: KindStation, id: q.StationID, tag: q.Tag, rendition: r})
	if err != nil {
		return Item{}, err
	}
	return Item{URL: link, MIME: mimeTypes[codec], Format: Format{Extension: codec}}, nil
}

// probeTimeout covers a playlist with a few dead servers in it.
const probeTimeout = 30 * time.Second

// ProbeStation connects to an address and finds out whether a station is there, such as when somebody
// adds one. For HLS, it checks only that there is a playlist.
func (s *Server) ProbeStation(ctx context.Context, address string) (StationInfo, error) {
	return s.probe(ctx, address, false)
}

func (s *Server) probe(ctx context.Context, address string, foreign bool) (StationInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	st, err := s.upstream.open(ctx, address, foreign, nil)
	if err != nil {
		return StationInfo{}, err
	}
	defer st.close()
	info := StationInfo{Name: st.name, Codec: codecMP3}
	if st.body != nil {
		if _, err := st.body.Peek(1); errors.Is(err, io.EOF) {
			return StationInfo{}, fmt.Errorf("open a station: %w: it sends nothing", ErrNotStation)
		} else if err != nil {
			return StationInfo{}, fmt.Errorf("open a station: %w: %w", ErrStationUnreachable, err)
		}
		if f, ok := sniff(st.body); ok && f.plain {
			info.Codec, info.Original = f.codec, true
		}
	}
	s.codecs.set(address, info.Codec)
	return info, nil
}

// codecMemory remembers what stations send, so that a known one starts without connecting twice. A
// station that changed still plays: serving converts to what the address promised.
type codecMemory struct {
	mu    sync.Mutex
	known map[string]string
}

// maxCodecs is more than a household listens to. Reaching it only costs a few probes.
const maxCodecs = 1000

func (m *codecMemory) get(address string) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	codec, ok := m.known[address]
	return codec, ok
}

func (m *codecMemory) set(address, codec string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.known == nil || len(m.known) >= maxCodecs {
		m.known = map[string]string{}
	}
	m.known[address] = codec
}

const (
	// maxOutage is how long a station may be gone before the receiver's stream ends.
	maxOutage = 2 * time.Minute
	// steadyTime is how long a connection must last to count as good. Without it, a server that
	// drops everyone at once would be asked again without a pause.
	steadyTime    = 10 * time.Second
	firstRetry    = 250 * time.Millisecond
	slowestRetry  = 8 * time.Second
	radioRate     = 48_000
	radioBitrate  = 320
	writeTimeout  = time.Minute
	outputTimeout = 30 * time.Second
)

func (s *Server) serveStation(w *response, r *http.Request, t target, f Fetch) error {
	address, foreign, err := s.options.Stations.StationURL(r.Context(), t.id)
	if err != nil {
		return err
	}
	codec := t.rendition.extension
	h := w.Header()
	h.Set("Content-Type", mimeTypes[codec])
	h.Set("Accept-Ranges", "none")
	h.Set("Cache-Control", "no-store")
	setDLNA(h, dlnaLive)
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return nil
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	// Radio never ends by itself, so it would hold up the end of the program.
	defer context.AfterFunc(s.ctx, cancel)() //nolint:contextcheck // The server's own context, on purpose.
	relay := &relay{
		server: s, address: address, foreign: foreign, codec: codec,
		out: &receiverWriter{response: w, control: http.NewResponseController(w)},
	}
	if s.options.OnTitle != nil {
		relay.onTitle = func(title string) { s.options.OnTitle(f, title) }
	}
	return relay.run(ctx)
}

// relay sends one station to one receiver. The receiver sees a single stream, however often the
// station's server drops the connection.
type relay struct {
	server  *Server
	address string
	foreign bool // as in StationSource
	codec   string
	out     *receiverWriter

	onTitle func(string)
	// titles guards title. A connection that is ending may still report one while the next begins.
	titles sync.Mutex
	title  string
	// sent describes the frames that the receiver got first. What follows must fit to it, because
	// receivers don't expect a stream to change.
	sent *frame
}

func (r *relay) run(ctx context.Context) error {
	lastSound := time.Now()
	retry := firstRetry
	for {
		connected, before := time.Now(), r.out.bytes
		err := r.connect(ctx)
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case errors.Is(err, errReceiverGone):
			return err
		case !r.out.started:
			// The receiver can still be told that this doesn't work.
			return err
		}
		if r.out.bytes > before {
			lastSound = time.Now()
		}
		if time.Since(connected) > steadyTime {
			retry = firstRetry
		}
		if time.Since(lastSound) > maxOutage {
			return fmt.Errorf("the station was gone for too long: %w", err)
		}
		r.server.log.Info("a station dropped the connection, trying again", "error", err)
		if err := pause(ctx, retry); err != nil {
			return err
		}
		retry = min(retry*2, slowestRetry)
	}
}

func pause(ctx context.Context, d time.Duration) error {
	select {
	case <-time.After(d):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// connect sends what one connection gives, and returns when it ends. The error is never nil.
func (r *relay) connect(ctx context.Context) error {
	st, err := r.server.upstream.open(ctx, r.address, r.foreign, r.changeTitle)
	if err != nil {
		return err
	}
	defer st.close()
	if st.hls != "" {
		return r.convertHLS(ctx, st)
	}
	if f, ok := sniff(st.body); ok && r.canPass(f) {
		return r.pass(st.body)
	}
	return r.convert(ctx, st.body, nil, []string{"-protocol_whitelist", "pipe", "-i", "pipe:0"})
}

// changeTitle reports a title once. Stations repeat it all the time.
func (r *relay) changeTitle(title string) {
	r.titles.Lock()
	defer r.titles.Unlock()
	if title != r.title && r.onTitle != nil {
		r.title = title
		r.onTitle(title)
	}
}

func (r *relay) canPass(f frame) bool {
	return f.plain && f.codec == r.codec && (r.sent == nil || r.sent.sameStream(f))
}

// pass sends the station's own frames.
func (r *relay) pass(body *bufio.Reader) error {
	frames := frameReader{source: body}
	for {
		f, data, err := frames.next()
		if err != nil {
			return err
		}
		if !r.canPass(f) {
			return errors.New("the station changed its format")
		}
		if r.sent == nil {
			r.sent = &f
		}
		if _, err := r.out.Write(data); err != nil {
			return err
		}
	}
}

func (r *relay) convertHLS(ctx context.Context, st *stream) error {
	p, err := r.server.hlsProxy()
	if err != nil {
		return err
	}
	// Everything goes through the proxy, which checks the addresses. FFmpeg opens tcp addresses only to
	// reach it: its HLS reader refuses them in playlists.
	args := append(r.server.ffmpeg.hlsArgs(ctx), "-protocol_whitelist", "http,tcp,crypto",
		"-user_agent", "yamusi", "-i", plainAddress(st.hls))
	env, end := p.begin(st.foreign)
	defer end()
	return r.convert(ctx, nil, env, args)
}

// convert sends what FFmpeg makes of an input.
func (r *relay) convert(ctx context.Context, input io.Reader, env, inputArgs []string) error {
	// Radio has to start fast, so FFmpeg may look at only a little before it begins.
	if r.sent == nil {
		r.sent = &frame{codec: r.codec, rate: radioRate}
	}
	args := append([]string{"-probesize", "64k", "-analyzeduration", "2M"}, inputArgs...)
	args = append(args, "-map", "0:a:0", "-map_metadata", "-1")
	args = append(args, r.outputArgs()...)
	args = append(args, "-flush_packets", "1", "pipe:1")
	p, err := r.server.ffmpeg.pipe(ctx, input, env, args)
	if err != nil {
		return err
	}
	// For HLS, no other timeout notices a station that stands still.
	watchdog := time.AfterFunc(outputTimeout, p.cancel)
	defer watchdog.Stop()
	copyErr := r.copy(p, watchdog)
	if err := p.close(errors.Is(copyErr, io.EOF)); err != nil && errors.Is(copyErr, io.EOF) {
		return err
	}
	return copyErr
}

// copy sends everything from source, and feeds the watchdog. The error is never nil: at the end it is
// io.EOF.
func (r *relay) copy(source io.Reader, watchdog *time.Timer) error {
	buffer := make([]byte, copySize)
	for {
		n, err := source.Read(buffer)
		if n > 0 {
			// A receiver that reads slowly isn't the station's fault.
			watchdog.Stop()
			if _, err := r.out.Write(buffer[:n]); err != nil {
				return err
			}
			watchdog.Reset(outputTimeout)
		}
		if err != nil {
			return err
		}
	}
}

// outputArgs encodes in the codec that the address promised, and like what was sent before.
func (r *relay) outputArgs() []string {
	channels := 2
	if r.sent.mono {
		channels = 1
	}
	if r.codec == codecAAC {
		return []string{
			"-ac", strconv.Itoa(channels), "-ar", strconv.Itoa(r.sent.rate), "-c:a", "aac", "-b:a", "256k", "-f", "adts",
		}
	}
	args := mp3Args(r.sent.rate, channels, radioBitrate)
	// The header with the length makes no sense without an end.
	return append(args, "-write_xing", "0")
}

// hlsProxy starts the proxy when the first HLS station plays.
func (s *Server) hlsProxy() (*proxy, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.proxy != nil {
		return s.proxy, nil
	}
	if err := s.ctx.Err(); err != nil {
		return nil, err
	}
	p, err := newProxy(s.ctx, s.upstream, s.log)
	if err == nil {
		s.proxy = p
	}
	return p, err
}

// receiverWriter sends at once, and gives up on a receiver that stopped reading.
type receiverWriter struct {
	*response
	control *http.ResponseController
}

func (w *receiverWriter) Write(p []byte) (int, error) {
	// Without support for deadlines, only the connection's own timeout is left.
	_ = w.control.SetWriteDeadline(time.Now().Add(writeTimeout))
	n, err := w.response.Write(p)
	if err == nil {
		err = w.control.Flush()
	}
	if err != nil {
		return n, errReceiverGone
	}
	return n, nil
}
