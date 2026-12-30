package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image/color"
	"image/jpeg"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/config"
	"github.com/ethanpil/yamusi/internal/library/audiotest"
	"github.com/ethanpil/yamusi/internal/media"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/sim"
	"github.com/ethanpil/yamusi/internal/store"
)

// startApp runs the whole server on a free port until the test ends, and returns its address.
func startApp(t *testing.T, cfg *config.Config) (*app, string) {
	t.Helper()
	cfg.HTTPAddr = "127.0.0.1:0"
	a, base, stop := runApp(t, cfg)
	t.Cleanup(stop)
	return a, base
}

// runApp runs the whole server until the caller stops it.
func runApp(t *testing.T, cfg *config.Config) (a *app, base string, stop func()) {
	t.Helper()
	cfg.FFmpeg, cfg.FFprobe = "ffmpeg", "ffprobe"
	log := slog.New(slog.DiscardHandler)
	a, err := newApp(t.Context(), cfg, log)
	if err != nil {
		t.Fatal(err)
	}
	listeners, err := listen(cfg, log)
	if err != nil {
		t.Fatal(errors.Join(err, a.close()))
	}
	ctx, cancel := context.WithCancel(t.Context())
	stopped := make(chan error, 1)
	go func() { stopped <- runServer(ctx, a, listeners, log) }()
	return a, "http://" + listeners[0].Addr().String(), func() {
		cancel()
		if err := errors.Join(<-stopped, a.close()); err != nil {
			t.Error(err)
		}
	}
}

func fetch(t *testing.T, url string) (int, []byte) {
	t.Helper()
	response, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	content, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response.StatusCode, content
}

// firstTrack waits for the first scan and returns a song.
func firstTrack(t *testing.T, base string) model.Track {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		var page model.Page[model.Track]
		if _, content := fetch(t, base+"/api/v1/library/tracks"); json.Unmarshal(content, &page) == nil && len(page.Items) > 0 {
			return page.Items[0]
		}
	}
	t.Fatal("the first scan found nothing")
	return model.Track{}
}

// TestLibraryReachesClientsAndReceivers starts with a configured music folder and follows a song to
// the web app and to a receiver.
func TestLibraryReachesClientsAndReceivers(t *testing.T) {
	music := t.TempDir()
	song := filepath.Join(music, "Embers", "1.wav")
	audiotest.Song(t, song, map[string]string{"TITLE": "Ember", "ARTIST": "Ash", "ALBUM": "Embers"})
	audiotest.File(t, filepath.Join(music, "Embers", "cover.jpg"), audiotest.JPEG(t, 900, 900, color.RGBA{200, 0, 0, 255}))
	a, base := startApp(t, &config.Config{DataDir: t.TempDir(), MusicDirs: []string{music}})

	track := firstTrack(t, base)
	if status, content := fetch(t, base+track.ArtURL+"&size=640"); status != http.StatusOK || longerSide(t, content) != 640 {
		t.Errorf("the web app's picture: status %d", status)
	}

	art, err := a.media.ArtURL(t.Context(), "127.0.0.1", media.ArtAlbum, track.AlbumID)
	if err != nil {
		t.Fatal(err)
	}
	if status, content := fetch(t, art); status != http.StatusOK || longerSide(t, content) != 480 {
		t.Errorf("the receiver's picture: status %d", status)
	}
	item, err := a.media.Track(t.Context(), media.TrackRequest{ReceiverHost: "127.0.0.1", TrackID: track.ID})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(item.URL, base) {
		t.Errorf("receivers get %s, but the server is at %s", item.URL, base)
	}
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("the test song has an unusual sample rate, which only FFmpeg can convert, and it isn't installed")
	}
	if status, content := fetch(t, item.URL); status != http.StatusOK || !bytes.HasPrefix(content, []byte("fLaC")) {
		t.Errorf("the receiver's song: status %d, %d bytes", status, len(content))
	}
}

// TestReceiversReachClients starts with a configured receiver, and follows music from another app into the live
// updates.
func TestReceiversReachClients(t *testing.T) {
	r, err := sim.New(sim.Options{Fixture: sim.RXA6A})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	_, base := startApp(t, &config.Config{DataDir: t.TempDir(), Receivers: []string{r.Addr()}})
	response, err := http.Get(base + "/api/v1/events")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	giveUp := time.AfterFunc(30*time.Second, func() { _ = response.Body.Close() })
	defer giveUp.Stop()
	lines := bufio.NewScanner(response.Body)
	lines.Buffer(nil, 1<<20)
	next := func(what string, ready func(model.State) bool) model.State {
		t.Helper()
		for lines.Scan() {
			var state model.State
			data, isData := strings.CutPrefix(lines.Text(), "data: ")
			if isData && json.Unmarshal([]byte(data), &state) == nil && ready(state) {
				return state
			}
		}
		t.Fatalf("the live updates ended before %s", what)
		return model.State{}
	}

	next("the receiver was there", func(s model.State) bool { return len(s.Receivers) == 1 && s.Receivers[0].Online })
	r.PlayByOtherApp("main", "spotify", "Paper Moons", time.Hour)
	state := next("the music was there", func(s model.State) bool {
		return len(s.Streams) == 1 && s.Streams[0].State == model.StatePlaying && s.Streams[0].Now.ArtURL != ""
	})
	stream, zone := state.Streams[0], state.Receivers[0].Zones[0]
	if stream.Now.Title != "Paper Moons" || stream.Owned || zone.StreamID != stream.ID || !slices.Equal(stream.ZoneIDs, []string{zone.ID}) {
		t.Errorf("stream = %+v in zone %+v", stream, zone)
	}
	if status, _ := fetch(t, base+stream.Now.ArtURL); status != http.StatusOK {
		t.Errorf("the cover: status %d", status)
	}
}

func longerSide(t *testing.T, picture []byte) int {
	t.Helper()
	size, err := jpeg.DecodeConfig(bytes.NewReader(picture))
	if err != nil {
		t.Fatal(err)
	}
	return max(size.Width, size.Height)
}

func TestReceiverArtForUnknownKinds(t *testing.T) {
	if _, err := (receiverArt{}).Art(t.Context(), "podcast", "1", 480); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("got %v", err)
	}
}

func TestExplainNoAccess(t *testing.T) {
	denied := &fs.PathError{Op: "open", Path: "/data/yamusi.db", Err: fs.ErrPermission}
	for _, test := range []struct {
		err  error
		user int
		want string
	}{
		{denied, 1000, "open /data/yamusi.db: permission denied. Let user ID 1000 (group ID 100) read and write everything in /data"},
		{denied, -1, "open /data/yamusi.db: permission denied. Let your user read and write everything in /data"},
		{store.ErrNewerSchema, 1000, store.ErrNewerSchema.Error()},
	} {
		if got := explainNoAccess(test.err, "/data", test.user, 100); got.Error() != test.want || !errors.Is(got, test.err) {
			t.Errorf("got %q, want %q", got, test.want)
		}
	}
}
