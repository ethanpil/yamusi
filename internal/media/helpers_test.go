package media

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/store"
)

// fakeLibrary holds the tracks, stations, clips, and art of a test.
type fakeLibrary struct {
	tracks   map[string]store.TrackFile
	stations map[string]string
	foreign  bool // for all stations
	clips    map[string]ClipFile
	art      map[string][]byte
}

func (l *fakeLibrary) TrackFile(_ context.Context, id string) (store.TrackFile, error) {
	return find(l.tracks, id)
}

func (l *fakeLibrary) StationURL(_ context.Context, id string) (string, bool, error) {
	address, err := find(l.stations, id)
	return address, l.foreign, err
}

func (l *fakeLibrary) ClipFile(_ context.Context, id string) (ClipFile, error) {
	return find(l.clips, id)
}

func (l *fakeLibrary) Art(_ context.Context, kind, id string, _ int) ([]byte, error) {
	return find(l.art, kind+"/"+id)
}

func find[T any](m map[string]T, id string) (T, error) {
	v, ok := m[id]
	if !ok {
		return v, store.ErrNotFound
	}
	return v, nil
}

// setup is a media server on a real port, with an empty library.
type setup struct {
	*Server
	lib *fakeLibrary
	dir string

	mu      sync.Mutex
	fetches []Fetch
	results []FetchResult
	titles  []string
}

func newSetup(t *testing.T, change ...func(*Options)) *setup {
	t.Helper()
	s := &setup{dir: t.TempDir(), lib: &fakeLibrary{
		tracks: map[string]store.TrackFile{}, stations: map[string]string{},
		clips: map[string]ClipFile{}, art: map[string][]byte{},
	}}
	o := Options{
		Secret: bytes.Repeat([]byte{7}, secretSize), DataDir: s.dir, HTTPAddr: "127.0.0.1:0", FFmpeg: "ffmpeg",
		Tracks: s.lib, Stations: s.lib, Clips: s.lib, Art: s.lib, AllowLoopback: true,
		Log: slog.New(slog.NewTextHandler(testWriter{t}, &slog.HandlerOptions{Level: slog.LevelDebug})),
		OnFetch: func(f Fetch) {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.fetches = append(s.fetches, f)
		},
		OnFetchEnd: func(_ Fetch, r FetchResult) {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.results = append(s.results, r)
		},
		OnTitle: func(_ Fetch, title string) {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.titles = append(s.titles, title)
		},
	}
	for _, f := range change {
		f(&o)
	}
	server, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	s.Server = server
	web := httptest.NewServer(server)
	server.SetHTTPAddr(web.Listener.Addr().String())
	t.Cleanup(func() {
		web.CloseClientConnections()
		if err := server.Close(); err != nil {
			t.Error(err)
		}
		web.Close()
	})
	return s
}

// testWriter sends logs to the test.
type testWriter struct{ t *testing.T }

func (w testWriter) Write(p []byte) (int, error) {
	w.t.Log(strings.TrimSpace(string(p)))
	return len(p), nil
}

func (s *setup) seenTitles() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.titles)
}

// addTrack makes a file with FFmpeg and adds it to the library under its name.
func (s *setup) addTrack(t *testing.T, name string, track store.TrackFile, args ...string) store.TrackFile {
	t.Helper()
	track.Path = makeAudio(t, name, track.Duration, args...)
	info, err := os.Stat(track.Path)
	if err != nil {
		t.Fatal(err)
	}
	track.TrackID, track.Size, track.ModTime = name, info.Size(), info.ModTime()
	s.lib.tracks[name] = track
	return track
}

func needFFmpeg(t *testing.T) {
	t.Helper()
	for _, program := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(program); err != nil {
			t.Skipf("%s isn't installed", program)
		}
	}
}

// makeAudio returns a file with a stereo sweep of a length in seconds.
func makeAudio(t *testing.T, name string, length float64, args ...string) string {
	t.Helper()
	needFFmpeg(t)
	path := filepath.Join(t.TempDir(), name)
	all := []string{
		"-loglevel", "error", "-f", "lavfi",
		"-i", "aevalsrc=0.3*sin(2*PI*(300+20*t)*t)|0.3*sin(2*PI*500*t):s=48000:d=" + strconv.FormatFloat(length, 'f', -1, 64),
	}
	out, err := exec.CommandContext(t.Context(), "ffmpeg", append(append(all, args...), path)...).CombinedOutput()
	if err != nil {
		t.Fatalf("make %s: %v: %s", name, err, out)
	}
	return path
}

// probe is what ffprobe finds out.
type probe struct {
	Codec    string  `json:"codec_name"`
	Rate     string  `json:"sample_rate"`
	Channels int     `json:"channels"`
	Bits     string  `json:"bits_per_raw_sample"`
	Duration float64 `json:"-"`
}

func probeData(t *testing.T, data []byte) probe {
	t.Helper()
	path := filepath.Join(t.TempDir(), "probed")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	text, err := exec.CommandContext(t.Context(), "ffprobe", "-v", "error", "-of", "json",
		"-show_streams", "-show_format", path).Output()
	if err != nil {
		t.Fatalf("ffprobe: %v", err)
	}
	var result struct {
		Streams []probe
		Format  struct{ Duration string }
	}
	if err := json.Unmarshal(text, &result); err != nil || len(result.Streams) != 1 {
		t.Fatalf("ffprobe found %d streams: %v: %s", len(result.Streams), err, text)
	}
	p := result.Streams[0]
	p.Duration, _ = strconv.ParseFloat(result.Format.Duration, 64)
	return p
}

// samples decodes to raw 16-bit samples.
func samples(t *testing.T, path string, args ...string) []byte {
	t.Helper()
	all := append(append([]string{"-loglevel", "error"}, args...), "-i", path, "-f", "s16le", "-c:a", "pcm_s16le", "-")
	out, err := exec.CommandContext(t.Context(), "ffmpeg", all...).Output()
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	return out
}

func get(t *testing.T, url string, header ...string) (*http.Response, []byte) {
	t.Helper()
	response := request(t, http.MethodGet, url, header...)
	defer func() { _ = response.Body.Close() }()
	data, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read %s: %v", url, err)
	}
	return response, data
}

func request(t *testing.T, method, url string, header ...string) *http.Response {
	t.Helper()
	r, err := http.NewRequestWithContext(t.Context(), method, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	response, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	return response
}

// eventually waits for something that happens in the background.
func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Errorf("this didn't happen: %s", what)
			return
		}
	}
}
