package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/api"
	"github.com/ethanpil/yamusi/internal/config"
	"github.com/ethanpil/yamusi/internal/library/audiotest"
	"github.com/ethanpil/yamusi/internal/media"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/sim"
)

// tone is a WAV file that isn't silent.
func tone(length time.Duration) []byte {
	file := silence(length)
	for i := 44; i+1 < len(file); i += 2 {
		file[i+1] = 16
		if i/200%2 == 0 {
			file[i+1] = 0xf0
		}
	}
	return file
}

// send is a request with any answer but an error of the network.
func send(t *testing.T, method, url string, content []byte, header ...string) (int, http.Header, []byte) {
	t.Helper()
	r, err := http.NewRequestWithContext(t.Context(), method, url, bytes.NewReader(content))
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
	defer response.Body.Close()
	answer, _ := io.ReadAll(response.Body)
	return response.StatusCode, response.Header, answer
}

// TestAnnouncements uploads a recording and plays it over music on two linked receivers and on one that is off. Yamusi
// restarts in the middle of the second one.
func TestAnnouncements(t *testing.T) {
	if testing.Short() {
		t.Skip("it plays 15 seconds of sound")
	}
	if runtime.GOOS != "linux" {
		t.Skip("only Linux has all of 127.0.0.0/8, and linked receivers need different addresses")
	}
	music := t.TempDir()
	path := filepath.Join(music, "Numbers", "1.wav")
	audiotest.File(t, path, silence(2*time.Minute))
	audiotest.Tag(t, path, map[string]string{"TITLE": "One", "ARTIST": "Paper Moons", "ALBUM": "Numbers"})
	cfg := &config.Config{DataDir: t.TempDir(), MusicDirs: []string{music}, HTTPAddr: "127.0.0.1:0"}
	var receivers []*sim.Receiver
	var zones []string
	for i, fixture := range []string{sim.RXA6A, sim.RXS602, sim.RXS602} {
		r, err := sim.New(sim.Options{Fixture: fixture, Addr: fmt.Sprintf("127.0.7.%d:0", i+1), DeviceID: fmt.Sprintf("00A0DE00000%d", i+1)})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(r.Close)
		receivers = append(receivers, r)
		zones = append(zones, r.DeviceID()+".main")
		cfg.Receivers = append(cfg.Receivers, r.Addr())
	}
	_, base, stop := runApp(t, cfg)
	defer func() { stop() }()
	p := &listener{t, base}
	track := firstTrack(t, base)
	online := func(s model.State) bool {
		return len(s.Receivers) == 3 && !slices.ContainsFunc(s.Receivers, func(r model.Receiver) bool { return !r.Online })
	}
	p.wait("the receivers are there", online)
	p.post("play", map[string]any{"zoneIds": zones[:2], "item": model.PlayItem{Kind: "album", ID: track.AlbumID}})
	hears := func(kind string, all ...int) func(model.State) bool {
		return func(model.State) bool {
			for _, i := range all {
				h := receivers[i].State().Zone("main").Hears
				if !strings.HasPrefix(h, base+"/media/") || !strings.Contains(h, "/"+kind+"/") {
					return false
				}
			}
			return true
		}
	}
	volumes := func() (list []int) {
		for _, r := range receivers {
			list = append(list, r.State().Zone("main").Volume)
		}
		return list
	}
	p.wait("the song plays", hears(media.KindTrack, 0, 1))
	quiet := volumes()
	time.Sleep(3 * time.Second) // So that the position matters.

	endpoint := base + "/api/v1/announcements"
	status, _, answer := send(t, "POST", endpoint, tone(3*time.Second), "Content-Type", "audio/wav")
	var made model.Announcement
	if err := json.Unmarshal(answer, &made); status != 201 || err != nil || made.Saved || made.Duration != 3 {
		t.Fatalf("status %d, %s", status, answer)
	}
	status, header, content := send(t, "GET", base+made.AudioURL, nil, "Range", "bytes=0-3")
	if status != 206 || string(content) != "fLaC" || header.Get("Content-Type") != "audio/flac" {
		t.Errorf("status %d, %q, %v", status, content, header)
	}
	if status, _, answer = send(t, "PATCH", endpoint+"/"+made.ID, []byte(`{"name":"Dinner"}`), "Content-Type", "application/json"); status != 200 {
		t.Fatalf("status %d, %s", status, answer)
	}
	if status, _, answer = send(t, "GET", endpoint, nil); status != 200 || !strings.Contains(string(answer), `"Dinner"`) {
		t.Errorf("status %d, %s", status, answer)
	}

	announce := func() {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"zoneIds": zones})
		status, _, answer := send(t, "POST", endpoint+"/"+made.ID+"/play", body, "Content-Type", "application/json")
		var out api.AnnounceOutcome
		if err := json.Unmarshal(answer, &out); status != 200 || err != nil || out.StreamID == "" || len(out.Failed) > 0 {
			t.Fatalf("status %d, %s", status, answer)
		}
		p.wait("the announcement plays", hears(media.KindClip, 0, 1, 2))
	}
	back := func() {
		t.Helper()
		p.wait("the song is back", hears(media.KindTrack, 0, 1))
		p.wait("the last zone is off", func(model.State) bool { return !receivers[2].State().Zone("main").On })
		if got := volumes(); !slices.Equal(got, quiet) {
			t.Errorf("volumes %v, want %v", got, quiet)
		}
	}
	announce()
	if slices.Equal(volumes(), quiet) {
		t.Error("no volume changed")
	}
	state := p.state()
	if len(state.Streams) != 1 || state.Streams[0].Now.Kind != "announcement" || state.Streams[0].Now.Title != "Dinner" {
		t.Errorf("streams %+v", state.Streams)
	}
	back()

	announce()
	stop()
	cfg.HTTPAddr = strings.TrimPrefix(base, "http://") // The receivers know this address.
	_, _, stop = runApp(t, cfg)
	back()
	state = p.wait("one stream plays", func(s model.State) bool { return len(s.Streams) == 1 && s.Streams[0].State == model.StatePlaying })
	if s := state.Streams[0]; s.Now.Title != "One" || s.Position < 2 || len(state.Notices)+len(state.Resumable) > 0 {
		t.Errorf("stream %+v, resumable %+v, notices %+v", s, state.Resumable, state.Notices)
	}

	body, _ := json.Marshal(map[string]any{"doNotDisturb": true})
	send(t, "PATCH", base+"/api/v1/zones/"+zones[2], body, "Content-Type", "application/json")
	body, _ = json.Marshal(map[string]any{"zoneIds": zones[2:]})
	if status, _, answer = send(t, "POST", endpoint+"/"+made.ID+"/play", body, "Content-Type", "application/json"); status != 422 || !strings.Contains(string(answer), "Do not disturb is on there. Choose another zone.") {
		t.Errorf("status %d, %s", status, answer)
	}
	if status, _, answer = send(t, "POST", endpoint, []byte("nonsense")); status != 422 {
		t.Errorf("status %d, %s", status, answer)
	}
	if status, _, _ = send(t, "DELETE", endpoint+"/"+made.ID, nil); status != 204 {
		t.Errorf("status %d", status)
	}
	if status, _, _ = send(t, "GET", base+made.AudioURL, nil); status != 404 {
		t.Errorf("status %d", status)
	}
}
