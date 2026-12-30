package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image/color"
	"image/jpeg"
	"io"
	"log/slog"
	"net/http"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/config"
	"github.com/ethanpil/yamusi/internal/library/audiotest"
	"github.com/ethanpil/yamusi/internal/media"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/store"
)

// startApp runs the whole server on a free port until the test ends, and returns its address.
func startApp(t *testing.T, cfg *config.Config) (*app, string) {
	t.Helper()
	cfg.HTTPAddr, cfg.FFmpeg, cfg.FFprobe = "127.0.0.1:0", "ffmpeg", "ffprobe"
	log := slog.New(slog.DiscardHandler)
	a, err := newApp(t.Context(), cfg, log)
	if err != nil {
		t.Fatal(err)
	}
	listeners, err := listen(cfg, log)
	if err != nil {
		t.Fatal(errors.Join(err, a.close()))
	}
	ctx, stop := context.WithCancel(t.Context())
	stopped := make(chan error, 1)
	go func() { stopped <- runServer(ctx, a, listeners, log) }()
	t.Cleanup(func() {
		stop()
		if err := errors.Join(<-stopped, a.close()); err != nil {
			t.Error(err)
		}
	})
	return a, "http://" + listeners[0].Addr().String()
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

func longerSide(t *testing.T, picture []byte) int {
	t.Helper()
	size, err := jpeg.DecodeConfig(bytes.NewReader(picture))
	if err != nil {
		t.Fatal(err)
	}
	return max(size.Width, size.Height)
}

func TestReceiverArtForUnknownKinds(t *testing.T) {
	if _, err := (receiverArt{}).Art(t.Context(), media.ArtStation, "1", 480); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("got %v", err)
	}
}
