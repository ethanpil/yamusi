package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/api"
	"github.com/ethanpil/yamusi/internal/config"
	"github.com/ethanpil/yamusi/internal/library/audiotest"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/sim"
)

// silence is a WAV file with the sample rate of a CD, which receivers play as it is.
func silence(length time.Duration) []byte {
	const rate = 44100
	file := audiotest.WAV(int(length.Seconds() * rate))
	binary.LittleEndian.PutUint32(file[24:], rate)
	binary.LittleEndian.PutUint32(file[28:], rate*2)
	return file
}

// listener is what a person with the web app sees and does.
type listener struct {
	t    *testing.T
	base string
}

func (p *listener) state() model.State {
	p.t.Helper()
	status, content := fetch(p.t, p.base+"/api/v1/state")
	var state model.State
	if err := json.Unmarshal(content, &state); status != http.StatusOK || err != nil {
		p.t.Fatalf("status %d: %v", status, err)
	}
	return state
}

func (p *listener) wait(what string, ok func(model.State) bool) model.State {
	p.t.Helper()
	for deadline := time.Now().Add(40 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if state := p.state(); ok(state) {
			return state
		}
	}
	p.t.Fatalf("still waiting until %s: %+v", what, p.state())
	return model.State{}
}

func (p *listener) post(path string, content any) api.Outcome {
	p.t.Helper()
	encoded, err := json.Marshal(content)
	if err != nil {
		p.t.Fatal(err)
	}
	response, err := http.Post(p.base+"/api/v1/"+path, "application/json", bytes.NewReader(encoded))
	if err != nil {
		p.t.Fatal(err)
	}
	defer response.Body.Close()
	answer, _ := io.ReadAll(response.Body)
	var out api.Outcome
	if err := json.Unmarshal(answer, &out); response.StatusCode != http.StatusOK || err != nil || len(out.Failed) > 0 {
		p.t.Fatalf("%s: status %d, %s", path, response.StatusCode, answer)
	}
	return out
}

// TestAlbumInLinkedZones plays an album from real files on two linked receivers, and restarts yamusi in the middle.
func TestAlbumInLinkedZones(t *testing.T) {
	if testing.Short() {
		t.Skip("it plays 18 seconds of music")
	}
	if runtime.GOOS != "linux" {
		t.Skip("only Linux has all of 127.0.0.0/8, and linked receivers need different addresses")
	}
	music := t.TempDir()
	for i, title := range []string{"One", "Two", "Three"} {
		path := filepath.Join(music, "Numbers", fmt.Sprintf("%d.wav", i+1))
		audiotest.File(t, path, silence(6*time.Second))
		audiotest.Tag(t, path, map[string]string{"TITLE": title, "ARTIST": "Paper Moons", "ALBUM": "Numbers", "TRACKNUMBER": fmt.Sprint(i + 1)})
	}
	var receivers []*sim.Receiver
	cfg := &config.Config{DataDir: t.TempDir(), MusicDirs: []string{music}, HTTPAddr: "127.0.0.1:0"}
	for i, fixture := range []string{sim.RXS602, sim.RXA6A} {
		r, err := sim.New(sim.Options{Fixture: fixture, Addr: fmt.Sprintf("127.0.3.%d:0", i+1)})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(r.Close)
		receivers = append(receivers, r)
		cfg.Receivers = append(cfg.Receivers, r.Addr())
	}

	_, base, stop := runApp(t, cfg)
	p := &listener{t, base}
	track := firstTrack(t, base)
	p.wait("the receivers are there", func(s model.State) bool {
		return len(s.Receivers) == 2 && s.Receivers[0].Online && s.Receivers[1].Online
	})
	zones := []string{receivers[0].DeviceID() + ".main", receivers[1].DeviceID() + ".main"}
	id := p.post("play", map[string]any{"zoneIds": zones, "item": model.PlayItem{Kind: "album", ID: track.AlbumID}}).StreamID
	hears := func(title string) {
		t.Helper()
		s := p.wait(title+" plays", func(s model.State) bool {
			return len(s.Streams) == 1 && s.Streams[0].Now.Title == title && s.Streams[0].State == model.StatePlaying
		}).Streams[0]
		if s.ID != id || len(s.ZoneIDs) != 2 || !s.Owned || s.Now.Duration != 6 || !strings.HasPrefix(s.Now.ArtURL, "/api/v1/art/") {
			t.Errorf("stream = %+v", s)
		}
		first, second := receivers[0].State().Zone("main").Hears, receivers[1].State().Zone("main").Hears
		if first != second || !strings.HasPrefix(first, base+"/media/") {
			t.Errorf("the zones hear %q and %q", first, second)
		}
	}
	hears("One")
	hears("Two")

	// Receivers play on while yamusi restarts, and it takes over again.
	stop()
	cfg.HTTPAddr = strings.TrimPrefix(base, "http://") // The receivers know this address.
	_, _, stop = runApp(t, cfg)
	defer stop()
	hears("Two")
	hears("Three")
	state := p.wait("the music is over", func(s model.State) bool { return len(s.Streams) == 0 })
	if len(state.Resumable)+len(state.Notices) > 0 {
		t.Errorf("left: %+v, %+v", state.Resumable, state.Notices)
	}
	starts := 0
	for _, r := range receivers {
		starts += len(r.CallsTo("AVTransport/SetAVTransportURI"))
		if n := r.State().MaxParallel; n > 1 {
			t.Errorf("%s got %d requests at once", r.DeviceID(), n)
		}
	}
	if starts != 1 {
		t.Errorf("yamusi started %d songs, but only the first one needs that", starts)
	}
}
