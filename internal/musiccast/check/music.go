package check

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ethanpil/yamusi/internal/musiccast/upnp"
)

// fileTypes holds the formats that receivers play, by the file's extension.
var fileTypes = map[string]string{
	".flac": "audio/flac", ".wav": "audio/wav", ".mp3": "audio/mpeg", ".m4a": "audio/mp4", ".aac": "audio/aac",
	".aif": "audio/aiff", ".aiff": "audio/aiff", ".wma": "audio/x-ms-wma",
}

// source is something to play. It must allow parallel reads, because receivers can open a file twice.
type source struct {
	io.ReaderAt
	mime   string
	size   int64
	length time.Duration // 0 if unknown.
}

// Address returns where a receiver fetches a sound. The extension begins with a dot. Not all servers need it.
type Address = func(ctx context.Context, host, key, extension string) (string, error)

// sounds is the music for the tests, and what receivers asked for.
type sounds struct {
	address Address
	file    *os.File

	mu      sync.Mutex
	sources map[string]source
	fetched map[string]bool
}

func newSounds() *sounds { return &sounds{sources: map[string]source{}, fetched: map[string]bool{}} }

// serve answers a receiver.
func (s *sounds) serve(w http.ResponseWriter, r *http.Request, key string) {
	s.mu.Lock()
	src, ok := s.sources[key]
	if ok {
		s.fetched[key] = true
	}
	s.mu.Unlock()
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", src.mime)
	http.ServeContent(w, r, "", time.Time{}, io.NewSectionReader(src, 0, src.size))
}

// musicServer is where receivers fetch the music for "yamusi check".
type musicServer struct {
	*sounds
	server *http.Server
	addr   *net.TCPAddr
	// secret keeps others on the network from guessing the address of the person's file.
	secret string
	done   chan struct{}
}

func newMusicServer(ctx context.Context, address, file string) (*musicServer, error) {
	s := &musicServer{sounds: newSounds(), secret: rand.Text(), done: make(chan struct{})}
	s.address = s.addressFor
	if file != "" {
		if err := s.open(file); err != nil {
			return nil, err
		}
	}
	listener, err := new(net.ListenConfig).Listen(ctx, "tcp4", address)
	if err != nil {
		s.closeFile()
		return nil, fmt.Errorf("open the address for the test music. Stop yamusi if it runs, or choose another with --listen: %w", err)
	}
	s.addr = listener.Addr().(*net.TCPAddr)
	s.server = &http.Server{Handler: s, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		defer close(s.done)
		_ = s.server.Serve(listener) // It ends with close. A receiver that can't fetch music fails its test.
	}()
	return s, nil
}

const fileKey = "file"

func (s *sounds) open(name string) error {
	mime, ok := fileTypes[strings.ToLower(filepath.Ext(name))]
	if !ok {
		return errors.New("receivers don't play this type of file. Use FLAC, WAV, AIFF, MP3, M4A, AAC, or WMA")
	}
	file, err := os.Open(name)
	if err != nil {
		return fmt.Errorf("open the music file: %w", err)
	}
	info, err := file.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = errors.New("it isn't a file")
	}
	if err != nil {
		return errors.Join(fmt.Errorf("read the music file: %w", err), file.Close())
	}
	s.file = file
	s.sources[fileKey] = source{ReaderAt: file, mime: mime, size: info.Size()}
	return nil
}

func (s *musicServer) close() {
	_ = s.server.Close() // Receivers have been stopped by now.
	<-s.done
	s.closeFile()
}

func (s *sounds) closeFile() {
	if s.file != nil {
		_ = s.file.Close() // It was only read.
	}
}

func (s *musicServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	secret, rest, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	key, _, _ := strings.Cut(rest, ".")
	if secret != s.secret {
		http.NotFound(w, r)
		return
	}
	s.serve(w, r, key)
}

func (s *musicServer) addressFor(ctx context.Context, host, key, extension string) (string, error) {
	local := s.addr.IP.String()
	if s.addr.IP.IsUnspecified() {
		var err error
		if local, err = routeTo(ctx, host); err != nil {
			return "", err
		}
	}
	return "http://" + net.JoinHostPort(local, strconv.Itoa(s.addr.Port)) + "/" + s.secret + "/" + key + strings.ToLower(extension), nil
}

// track is music with an address for one receiver.
type track struct {
	upnp.Media
	key string
}

// song returns the person's file, or a long tone.
func (s *sounds) song(ctx context.Context, host string) (track, error) {
	if s.file == nil {
		return s.tone(ctx, host, lowPitch, 0, longTone)
	}
	s.mu.Lock()
	src := s.sources[fileKey]
	s.mu.Unlock()
	return s.track(ctx, host, fileKey, filepath.Ext(s.file.Name()), "Test file", src)
}

const (
	lowPitch  = 440
	highPitch = 660
	// longTone outlasts linking and the questions.
	longTone = 15 * time.Minute
)

// tone returns beeps that begin at an offset, the way yamusi seeks in music that it converts.
func (s *sounds) tone(ctx context.Context, host string, pitch int, from, length time.Duration) (track, error) {
	key := fmt.Sprintf("tone-%d-%d-%d", pitch, int(from.Seconds()), int(length.Seconds()))
	src := newTone(pitch, length-from)
	s.mu.Lock()
	s.sources[key] = src
	s.mu.Unlock()
	return s.track(ctx, host, key, ".wav", "Test "+key, src)
}

// ours reports whether an address is one of tone, also from before a restart.
func ours(address string) bool { return strings.Contains(address, "/tone-") }

func (s *sounds) track(ctx context.Context, host, key, extension, title string, src source) (track, error) {
	address, err := s.address(ctx, host, key, extension)
	if err != nil {
		return track{}, err
	}
	return track{key: key, Media: upnp.Media{
		URL: address, MIME: src.mime, Title: title, Artist: "yamusi", Duration: src.length, Size: src.size, Seekable: true,
	}}, nil
}

// wasFetched reports whether any receiver asked for the track.
func (s *sounds) wasFetched(t track) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.fetched[t.key]
}

func (s *sounds) forgetFetch(t track) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.fetched, t.key)
}

const (
	sampleRate = 48_000
	channels   = 2
	frameSize  = channels * 2
	headerSize = 44
	byteRate   = sampleRate * frameSize
	// loudness is about 12 dB below full scale.
	loudness = 0.25
	// beepLength is short, so that receivers that aren't in sync sound like an echo.
	beepLength = sampleRate / 5
	fade       = sampleRate / 100
)

// tone is a WAV file with one beep per second. Only the first second is in memory, because all are the
// same.
type tone struct {
	header []byte
	second []byte
	size   int64
}

func newTone(pitch int, length time.Duration) source {
	size := int64(length.Seconds()) * byteRate
	header := make([]byte, 0, headerSize)
	header = append(header, "RIFF"...)
	header = binary.LittleEndian.AppendUint32(header, uint32(headerSize-8+size))
	header = append(header, "WAVEfmt "...)
	header = binary.LittleEndian.AppendUint32(header, 16)
	header = binary.LittleEndian.AppendUint16(header, 1) // PCM.
	header = binary.LittleEndian.AppendUint16(header, channels)
	header = binary.LittleEndian.AppendUint32(header, sampleRate)
	header = binary.LittleEndian.AppendUint32(header, byteRate)
	header = binary.LittleEndian.AppendUint16(header, frameSize)
	header = binary.LittleEndian.AppendUint16(header, 16)
	header = append(header, "data"...)
	header = binary.LittleEndian.AppendUint32(header, uint32(size))
	t := &tone{header: header, second: beep(pitch), size: headerSize + size}
	return source{ReaderAt: t, mime: "audio/wav", size: t.size, length: length}
}

// beep returns one second of sound.
func beep(pitch int) []byte {
	out := make([]byte, 0, byteRate)
	for i := range sampleRate {
		var level float64
		if i < beepLength {
			// Without fading, the beep would click.
			edge := min(1, float64(min(i, beepLength-i))/fade)
			level = loudness * edge * math.Sin(2*math.Pi*float64(pitch)*float64(i)/sampleRate)
		}
		sample := uint16(int16(level * math.MaxInt16))
		for range channels {
			out = binary.LittleEndian.AppendUint16(out, sample)
		}
	}
	return out
}

func (t *tone) ReadAt(p []byte, offset int64) (int, error) {
	n := 0
	for n < len(p) && offset < t.size {
		part := t.header
		at := offset
		if offset >= headerSize {
			part, at = t.second, (offset-headerSize)%byteRate
		}
		copied := copy(p[n:min(int64(len(p)), int64(n)+t.size-offset)], part[at:])
		n += copied
		offset += int64(copied)
	}
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}
