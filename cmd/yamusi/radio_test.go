package main

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/config"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/sim"
)

// icyStation sends MP3 frames forever, with a title between them, like Icecast.
type icyStation struct {
	*httptest.Server
	sound []byte

	mu          sync.Mutex
	title       string
	connections int
}

const icyInterval = 8000

func newICYStation(t *testing.T) *icyStation {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sound.mp3")
	out, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=duration=2:sample_rate=44100", "-b:a", "64k",
		"-write_xing", "0", "-id3v2_version", "0", path).CombinedOutput()
	if err != nil {
		t.Skipf("ffmpeg can't make a sound: %v, %s", err, out)
	}
	// Stations can't be on loopback addresses.
	listener, err := net.Listen("tcp", net.JoinHostPort(lanAddress(t), "0"))
	if err != nil {
		t.Fatal(err)
	}
	st := &icyStation{sound: readFile(t, path)}
	st.Server = httptest.NewUnstartedServer(http.HandlerFunc(st.serve))
	_ = st.Listener.Close()
	st.Listener = listener
	st.Start()
	t.Cleanup(func() { st.CloseClientConnections(); st.Close() })
	return st
}

func lanAddress(t *testing.T) string {
	t.Helper()
	all, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range all {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && n.IP.IsGlobalUnicast() {
			return n.IP.String()
		}
	}
	t.Skip("this machine has no network address besides loopback")
	return ""
}

func (st *icyStation) play(title string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.title = title
}

func (st *icyStation) serve(w http.ResponseWriter, r *http.Request) {
	st.mu.Lock()
	st.connections++
	st.mu.Unlock()
	w.Header().Set("Content-Type", "audio/mpeg")
	w.Header().Set("Icy-Name", "Harbor FM")
	w.Header().Set("Icy-Metaint", fmt.Sprint(icyInterval))
	for at := 0; ; {
		block := make([]byte, 0, icyInterval+100)
		for len(block) < icyInterval {
			n := min(icyInterval-len(block), len(st.sound)-at)
			block = append(block, st.sound[at:at+n]...)
			at = (at + n) % len(st.sound)
		}
		st.mu.Lock()
		text := "StreamTitle='" + st.title + "';"
		st.mu.Unlock()
		text += strings.Repeat("\x00", (16-len(text)%16)%16)
		block = append(append(block, byte(len(text)/16)), text...)
		if _, err := w.Write(block); err != nil {
			return
		}
		_ = http.NewResponseController(w).Flush()
		select {
		case <-r.Context().Done():
			return
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// TestStationInLinkedZones saves a station, plays it on two linked receivers, and follows its titles while the station
// drops the connection. After a restart, it can be resumed.
func TestStationInLinkedZones(t *testing.T) {
	if testing.Short() {
		t.Skip("it plays for several seconds")
	}
	if runtime.GOOS != "linux" {
		t.Skip("only Linux has all of 127.0.0.0/8, and linked receivers need different addresses")
	}
	st := newICYStation(t)
	st.play("Paper Moons - Tides")
	var receivers []*sim.Receiver
	cfg := &config.Config{DataDir: t.TempDir(), HTTPAddr: "127.0.0.1:0"}
	for i, fixture := range []string{sim.RXS602, sim.RXA6A} {
		r, err := sim.New(sim.Options{Fixture: fixture, Addr: fmt.Sprintf("127.0.4.%d:0", i+1)})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(r.Close)
		receivers = append(receivers, r)
		cfg.Receivers = append(cfg.Receivers, r.Addr())
	}
	_, base, stop := runApp(t, cfg)
	p := &listener{t, base}
	p.wait("the receivers are there", func(s model.State) bool {
		return len(s.Receivers) == 2 && s.Receivers[0].Online && s.Receivers[1].Online
	})

	response, err := http.Post(base+"/api/v1/stations", "application/json", strings.NewReader(fmt.Sprintf(`{"url":%q}`, st.URL+"/live")))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var saved model.Station
	if err := json.NewDecoder(response.Body).Decode(&saved); err != nil || response.StatusCode != http.StatusCreated || saved.Name != "Harbor FM" {
		t.Fatalf("status %d, station %+v, %v", response.StatusCode, saved, err)
	}

	zones := []string{receivers[0].DeviceID() + ".main", receivers[1].DeviceID() + ".main"}
	item := map[string]any{"zoneIds": zones, "item": model.PlayItem{Kind: "station", ID: saved.ID}}
	p.post("play", item)
	hears := func(title string) {
		t.Helper()
		s := p.wait(title+" plays", func(s model.State) bool {
			return len(s.Streams) == 1 && s.Streams[0].Now.Artist == title && s.Streams[0].State == model.StatePlaying
		}).Streams[0]
		if len(s.ZoneIDs) != 2 || s.Now.Title != "Harbor FM" || s.Now.Kind != "station" || s.Now.StationID != saved.ID || s.Queue != nil || s.CanSeek {
			t.Errorf("stream = %+v", s)
		}
		first, second := receivers[0].State().Zone("main").Hears, receivers[1].State().Zone("main").Hears
		if first != second || !strings.HasPrefix(first, base+"/media/") {
			t.Errorf("the zones hear %q and %q", first, second)
		}
	}
	hears("Paper Moons - Tides")
	st.play("Copper Fern - Static")
	hears("Copper Fern - Static")

	starts := func() (n int) {
		for _, r := range receivers {
			n += len(r.CallsTo("AVTransport/SetAVTransportURI"))
		}
		return n
	}
	before := starts()
	st.CloseClientConnections()
	st.play("Ash - Embers")
	hears("Ash - Embers")
	if starts() != before {
		t.Error("the receivers noticed that the station dropped the connection")
	}

	// Pausing ends the station, and resuming starts it again.
	p.post("control", map[string]any{"zoneIds": zones, "command": "pause"})
	p.wait("it is paused", func(s model.State) bool { return len(s.Streams) == 1 && s.Streams[0].State == model.StatePaused })
	st.play("Birch - Bark")
	p.post("control", map[string]any{"zoneIds": zones, "command": "resume"})
	hears("Birch - Bark")

	// The station ends with yamusi, because everything goes through it. People can go on with it.
	stop()
	st.play("Søren - Nordlys")
	cfg.HTTPAddr = strings.TrimPrefix(base, "http://")
	_, _, stop = runApp(t, cfg)
	defer stop()
	left := p.wait("the station can be resumed", func(s model.State) bool { return len(s.Resumable) == 1 }).Resumable[0]
	if left.Now.StationID != saved.ID || left.Now.Title != "Harbor FM" {
		t.Errorf("resumable = %+v", left)
	}
	p.post("resumable/"+left.ID+"/resume", map[string]any{})
	hears("Søren - Nordlys")
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
