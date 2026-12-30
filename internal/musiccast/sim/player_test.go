package sim

import (
	"bytes"
	"fmt"
	"image/png"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

func TestPushedMediaPlays(t *testing.T) {
	media := serveMedia(t)
	r, c := start(t, Options{Fixture: RXA6A, Speed: 20})
	onServer(t, r, c, yxc.ZoneMain, yxc.Zone2)
	url := media + "/600s?a=1&b=2"
	push(t, r, url, metadata(url, "Rock & Roll", "0:09:59.000"))
	eventually(t, "it plays", func() bool { return r.State().Player.Transport == "PLAYING" })
	wantHears(t, r, yxc.ZoneMain, url)
	wantHears(t, r, yxc.Zone2, url)
	wantHears(t, r, yxc.Zone3, "")
	eventually(t, "time passes", func() bool { return r.State().Player.Position > 2*time.Second })

	info, err := c.GetPlayInfo(t.Context())
	must(t, err)
	if info.Input != yxc.InputServer || info.Playback != "play" || info.Track != "Rock & Roll" || info.Artist != "Somebody" ||
		info.Album != "Some Album" || info.TotalTime != 600 || info.PlayTime < 2 || !info.Can(yxc.IsPushed|yxc.CanLink|yxc.CanPause) ||
		info.ArtRef != "http://art.example/1.jpg" {
		t.Errorf("play info: %+v", info)
	}
	position := mustSOAP(t, r, "GetPositionInfo")
	if position["TrackURI"] != url || position["TrackDuration"] != "0:10:00" || position["RelTime"] == "0:00:00" ||
		!strings.Contains(position["TrackMetaData"], "Rock &amp; Roll") {
		t.Errorf("position info: %v", position)
	}
	signal, err := c.GetSignalInfo(t.Context(), yxc.ZoneMain)
	must(t, err)
	if signal.Audio.Format != "WAV" || signal.Audio.SampleRate != "8 kHz" {
		t.Errorf("signal: %+v", signal)
	}
	request := r.MediaRequests()[0]
	if request.URL != url || request.Status != 200 || request.Range != "" {
		t.Errorf("media request: %+v", request)
	}
	if request.BytesRead > 300*testRate {
		t.Errorf("%d bytes were loaded far too early", request.BytesRead)
	}
	mustSOAP(t, r, "Stop")
	if s := r.State(); s.Player.Transport != "STOPPED" || s.Zone(yxc.ZoneMain).Hears != "" || s.Player.Position != 0 {
		t.Errorf("after Stop: %+v", s.Player)
	}
	eventually(t, "the download ends", func() bool { return r.MediaRequests()[0].Done })
}

func TestTransportAdvances(t *testing.T) {
	media := serveMedia(t)
	r, c := start(t, Options{Fixture: RXS602, Speed: 100})
	onServer(t, r, c, yxc.ZoneMain)
	push(t, r, media+"/50s", "")
	next := media + "/3000s"
	mustSOAP(t, r, "SetNextAVTransportURI", "NextURI", next, "NextURIMetaData", metadata(next, "Second", "0:50:00"))
	if info := mustSOAP(t, r, "GetMediaInfo"); info["NextURI"] != next || info["CurrentURI"] != media+"/50s" {
		t.Errorf("media info: %v", info)
	}
	eventually(t, "the next one plays", func() bool { return r.State().Zone(yxc.ZoneMain).Hears == next })
	if s := r.State().Player; s.Title != "Second" || s.NextURL != "" {
		t.Errorf("player: %+v", s)
	}
	if info := mustSOAP(t, r, "GetMediaInfo"); info["CurrentURI"] != next || info["NextURI"] != "" {
		t.Errorf("media info: %v", info)
	}
	first := r.MediaRequests()[0]
	if !first.Done || first.BytesRead != int64(len(wav(50*time.Second))) || first.Err != "" {
		t.Errorf("first request: %+v", first)
	}
}

func TestTransportStopsAtTheEnd(t *testing.T) {
	media := serveMedia(t)
	r, c := start(t, Options{Fixture: RXS602, Speed: 100, Quirks: Quirks{DropNext: 1}})
	onServer(t, r, c, yxc.ZoneMain)
	push(t, r, media+"/50s", "")
	mustSOAP(t, r, "SetNextAVTransportURI", "NextURI", media+"/50s?b", "NextURIMetaData", "")
	eventually(t, "it stops", func() bool { return r.State().Player.Transport == "STOPPED" })
	if got := len(r.MediaRequests()); got != 1 {
		t.Errorf("%d requests, although the next item was dropped", got)
	}
	// The quirk is used up.
	push(t, r, media+"/50s", "")
	mustSOAP(t, r, "SetNextAVTransportURI", "NextURI", media+"/50s?b", "NextURIMetaData", "")
	eventually(t, "the next item was loaded", func() bool { return len(r.MediaRequests()) == 3 })
}

func TestIgnoredPlay(t *testing.T) {
	media := serveMedia(t)
	r, c := start(t, Options{Fixture: RXS602, Quirks: Quirks{IgnorePlay: 1}})
	onServer(t, r, c, yxc.ZoneMain)
	push(t, r, media+"/100s", "")
	if s := r.State().Player; s.Transport != "STOPPED" || len(r.MediaRequests()) != 0 {
		t.Errorf("after an ignored Play: %+v", s)
	}
	mustSOAP(t, r, "Play", "Speed", "1")
	eventually(t, "the second try works", func() bool { return r.State().Player.Transport == "PLAYING" })
}

func TestTransportPauseAndSeek(t *testing.T) {
	media := serveMedia(t)
	r, c := start(t, Options{Fixture: RXS602, Speed: 10})
	onServer(t, r, c, yxc.ZoneMain)
	push(t, r, media+"/1000s", "")
	eventually(t, "it plays", func() bool { return r.State().Player.Transport == "PLAYING" })
	mustSOAP(t, r, "Pause")
	before := r.State().Player
	time.Sleep(30 * time.Millisecond)
	if after := r.State().Player; after.Transport != "PAUSED_PLAYBACK" || after.Position != before.Position {
		t.Errorf("paused: %+v, then %+v", before, after)
	}
	mustSOAP(t, r, "Play", "Speed", "1")
	eventually(t, "it goes on", func() bool { return r.State().Player.Position > before.Position })

	mustSOAP(t, r, "Seek", "Unit", "REL_TIME", "Target", "0:08:20")
	eventually(t, "it plays again", func() bool { return r.State().Player.Transport == "PLAYING" })
	if got := r.State().Player.Position; got < 500*time.Second || got > 600*time.Second {
		t.Errorf("position after Seek: %v", got)
	}
	requests := r.MediaRequests()
	if last := requests[len(requests)-1]; last.Range != "bytes=4000022-" || last.Status != http.StatusPartialContent {
		t.Errorf("request after Seek: %+v", last)
	}
	for unit, target := range map[string]string{"REL_TIME": "1:00:00", "TRACK_NR": "1"} {
		if _, code := soap(t, r, "Seek", "Unit", unit, "Target", target); code == 0 {
			t.Errorf("Seek to %s %s worked", unit, target)
		}
	}

	r.ChangeQuirks(func(q *Quirks) { q.RefusePause = true })
	if _, code := soap(t, r, "Pause"); code != int(upnpWrongTransition) {
		t.Errorf("Pause answered %d", code)
	}
	wantCode(t, c.SetPlayback(t.Context(), yxc.PlaybackPause), yxc.CodeGuarded)
	must(t, c.SetPlayback(t.Context(), yxc.PlaybackStop))
	if got := r.State().Player.Transport; got != "STOPPED" {
		t.Errorf("transport after stop: %s", got)
	}
}

func TestSeekNeedsRanges(t *testing.T) {
	url := serve(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(wav(100 * time.Second)) })
	r, c := start(t, Options{Fixture: RXS602})
	onServer(t, r, c, yxc.ZoneMain)
	push(t, r, url, "")
	eventually(t, "it plays", func() bool { return r.State().Player.Transport == "PLAYING" })
	if _, code := soap(t, r, "Seek", "Unit", "REL_TIME", "Target", "0:00:10"); code != int(upnpUnknownSeekMode) {
		t.Errorf("Seek answered %d", code)
	}
}

func TestTransportNeedsAListeningZone(t *testing.T) {
	media := serveMedia(t)
	r, c := start(t, Options{Fixture: RXA6A})
	play := func(agent string) int {
		t.Helper()
		mustSOAP(t, r, "SetAVTransportURI", "CurrentURI", media+"/100s", "CurrentURIMetaData", "")
		_, code := soapAs(t, r, agent, "Play", "Speed", "1")
		return code
	}
	if code := play("MusicCast/1"); code != int(upnpWrongTransition) {
		t.Errorf("Play on another input answered %d", code)
	}
	wantInput(t, r, yxc.ZoneMain, "hdmi1")
	if code := play("Other/1"); code != 0 {
		t.Errorf("Play of another program answered %d", code)
	}
	wantInput(t, r, yxc.ZoneMain, yxc.InputServer)
	must(t, c.SetPower(t.Context(), yxc.ZoneMain, false))
	if code := play("MusicCast/1"); code != int(upnpWrongTransition) {
		t.Errorf("Play in standby answered %d", code)
	}
}

func TestTransportErrors(t *testing.T) {
	r, _ := start(t, Options{Fixture: RXA6A})
	for _, test := range []struct {
		action string
		args   []string
		code   upnpError
	}{
		{"Rewind", nil, upnpInvalidAction},
		{"Play", []string{"Speed", "1"}, upnpWrongTransition},
		{"Play", []string{"Speed", "2"}, upnpUnknownSpeed},
		{"Pause", nil, upnpWrongTransition},
		{"Seek", []string{"Unit", "REL_TIME", "Target", "0:00:01"}, upnpWrongTransition},
		{"SetNextAVTransportURI", []string{"NextURI", "http://a.example"}, upnpWrongTransition},
		{"SetAVTransportURI", []string{"CurrentURI", "http://a.example", "CurrentURIMetaData", "<broken"}, upnpInvalidArgs},
		{"SetAVTransportURI", []string{"CurrentURI", "http://a.example", "CurrentURIMetaData", "<DIDL-Lite/>"}, upnpInvalidArgs},
		{"SetAVTransportURI", []string{"CurrentURI", "http://a.example", "CurrentURIMetaData", metadata("http://a.example", "", "soon")}, upnpInvalidArgs},
	} {
		if _, code := soap(t, r, test.action, test.args...); code != int(test.code) {
			t.Errorf("%s %v answered %d, want %d", test.action, test.args, code, test.code)
		}
	}
	r.Refuse("AVTransport/Stop", yxc.CodeInternalError, -1)
	for range 2 {
		if _, code := soap(t, r, "Stop"); code != int(upnpActionFailed) {
			t.Errorf("refused Stop answered %d", code)
		}
	}
	if state := mustSOAP(t, r, "GetTransportInfo")["CurrentTransportState"]; state != "NO_MEDIA_PRESENT" {
		t.Errorf("state %s", state)
	}
	mustSOAP(t, r, "SetAVTransportURI", "CurrentURI", "http://a.example", "CurrentURIMetaData", "")
	mustSOAP(t, r, "SetNextAVTransportURI", "NextURI", "http://b.example", "NextURIMetaData", "")
	mustSOAP(t, r, "SetNextAVTransportURI", "NextURI", "", "NextURIMetaData", "")
	if got := r.State().Player.NextURL; got != "" {
		t.Errorf("the next item is still %q", got)
	}
	mustSOAP(t, r, "SetAVTransportURI", "CurrentURI", "", "CurrentURIMetaData", "")
	if state := mustSOAP(t, r, "GetTransportInfo")["CurrentTransportState"]; state != "NO_MEDIA_PRESENT" {
		t.Errorf("state %s", state)
	}
	res, err := http.Post("http://"+r.Addr()+transportPath, "text/xml", strings.NewReader("nonsense"))
	must(t, err)
	must(t, res.Body.Close())
	if res.StatusCode != http.StatusBadRequest {
		t.Errorf("nonsense answered %d", res.StatusCode)
	}
}

func TestMediaThatDoesntPlay(t *testing.T) {
	url := serve(t, func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/text":
			_, _ = w.Write([]byte("<html>"))
		case "/ogg":
			_, _ = w.Write([]byte("OggS and more"))
		case "/fast":
			_, _ = w.Write(flac(384_000, 0))
		case "/broken":
			w.Header().Set("Content-Length", "1000000")
			_, _ = w.Write(wav(5 * time.Second))
		default:
			http.NotFound(w, req)
		}
	})
	r, c := start(t, Options{Fixture: RXS602, Speed: 10})
	onServer(t, r, c, yxc.ZoneMain)
	received := listenForEvents(t)
	_, err := yxc.New(r.Addr(), yxc.WithEventPort(received.port)).GetPlayInfo(t.Context())
	must(t, err)
	for address, code := range map[string]yxc.PlayError{
		url + "/text":             yxc.PlayErrorUnavailable,
		url + "/ogg":              yxc.PlayErrorUnavailable,
		url + "/fast":             yxc.PlayErrorUnavailable,
		url + "/missing":          yxc.PlayErrorAccess,
		url + "/broken":           yxc.PlayErrorAccess,
		"https://music.example/a": yxc.PlayErrorAccess,
	} {
		push(t, r, address, "")
		event := received.next(t, func(e *yxc.Event) bool { return e.NetUSB != nil && e.NetUSB.PlayError != nil })
		if *event.NetUSB.PlayError != code {
			t.Errorf("%s: play error %d, want %d", address, *event.NetUSB.PlayError, code)
		}
		if s := r.State().Player; s.Playback != "stop" {
			t.Errorf("%s: %s", address, s.Playback)
		}
		requests := r.MediaRequests()
		if last := requests[len(requests)-1]; last.Err == "" || !last.Done {
			t.Errorf("%s: request %+v", address, last)
		}
	}
}

// flac returns the start of a file.
func flac(rate, samples uint64) []byte {
	info := rate<<44 | 1<<41 | 15<<36 | samples
	head := append([]byte("fLaC"), make([]byte, 600)...)
	for i := range 8 {
		head[18+i] = byte(info >> (56 - 8*i))
	}
	return head
}

func TestIdentify(t *testing.T) {
	long := append([]byte{}, wav(10*time.Second)...)
	placeholder := bytes.Clone(long)
	copy(placeholder[40:], []byte{0xFF, 0xFF, 0xFF, 0xFF})
	float := bytes.Clone(long)
	float[20] = 3
	tagged := append(append(bytes.Clone(long[:36]), "LIST\x03\x00\x00\x00abc\x00"...), long[36:]...)
	bigTag := append(append(bytes.Clone(long[:36]), "LIST\x00\x00\x01\x00"...), long[36:]...)
	for name, test := range map[string]struct {
		head     []byte
		size     int
		format   string
		duration time.Duration
	}{
		"WAV":                  {long, len(long), "WAV", 10 * time.Second},
		"WAV of unknown size":  {long, 0, "WAV", 10 * time.Second},
		"WAV placeholder":      {placeholder, 0, "WAV", 0},
		"WAV placeholder size": {placeholder, len(long), "WAV", 10 * time.Second},
		"WAV with tags":        {tagged, 0, "WAV", 10 * time.Second},
		"WAV with a big tag":   {bigTag, 0, "WAV", 0},
		"WAV with floats":      {float, 0, "", 0},
		"FLAC":                 {flac(48_000, 480_000), 0, "FLAC", 10 * time.Second},
		"FLAC stream":          {flac(48_000, 0), 0, "FLAC", 0},
		"FLAC cut off":         {[]byte("fLaC"), 0, "FLAC", 0},
		"MP3 with tags":        {[]byte("ID3\x04"), 0, "MP3", 0},
		"MP3":                  {[]byte{0xFF, 0xFB, 0x90}, 0, "MP3", 0},
		"AAC":                  {[]byte{0xFF, 0xF1, 0x50}, 0, "AAC", 0},
		"M4A":                  {[]byte("\x00\x00\x00\x20ftypM4A "), 0, "AAC", 0},
		"AIFF":                 {[]byte("FORM\x00\x00\x00\x00AIFFCOMM"), 0, "AIFF", 0},
		"DSF":                  {[]byte("DSD \x1c"), 0, "DSD", 0},
		"WMA":                  {[]byte{0x30, 0x26, 0xB2, 0x75}, 0, "WMA", 0},
		"nothing":              {nil, 0, "", 0},
	} {
		got := identify(test.head[:min(len(test.head), sniffSize)], int64(test.size))
		if got.name != test.format || got.duration != test.duration {
			t.Errorf("%s: %+v", name, got)
		}
	}
	if got := (mediaFormat{sampleRate: 44_100}).rateText(); got != "44.1 kHz" {
		t.Error(got)
	}
}

func TestDurationFromElsewhere(t *testing.T) {
	url := serve(t, func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/header" {
			w.Header().Set("X-Content-Duration", "12.5")
		}
		_, _ = w.Write(append([]byte("ID3\x04"), make([]byte, 100_000)...))
	})
	r, c := start(t, Options{Fixture: RXS602})
	onServer(t, r, c, yxc.ZoneMain)
	for _, test := range []struct {
		url, meta string
		want      time.Duration
	}{
		{url + "/header", metadata(url+"/header", "", "0:00:07"), 12500 * time.Millisecond},
		{url + "/didl", metadata(url+"/didl", "", "0:01:01.500"), 61500 * time.Millisecond},
		{url + "/none", metadata("http://somewhere.example/", "", "0:00:07"), 0},
	} {
		push(t, r, test.url, test.meta)
		eventually(t, "it plays or has played", func() bool {
			requests := r.MediaRequests()
			return requests[len(requests)-1].BytesRead > 0
		})
		if got := r.State().Player.Duration; got != test.want {
			t.Errorf("%s: %v, want %v", test.url, got, test.want)
		}
	}
	// Without a length, the end of the data is the end of the music.
	eventually(t, "it stops", func() bool { return r.State().Player.Transport == "STOPPED" })
	if last := r.MediaRequests()[2]; last.Err != "" {
		t.Errorf("request: %+v", last)
	}
}

// The data can end while the music is paused. What was loaded is still to be heard.
func TestPausedMusicOfUnknownLengthDoesntFinish(t *testing.T) {
	end := make(chan struct{})
	url := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(append([]byte("ID3\x04"), make([]byte, 10_000)...))
		_ = http.NewResponseController(w).Flush()
		<-end
	})
	r, c := start(t, Options{Fixture: RXS602})
	onServer(t, r, c, yxc.ZoneMain)
	push(t, r, url, "")
	mustSOAP(t, r, "SetNextAVTransportURI", "NextURI", serveMedia(t)+"/90s", "NextURIMetaData", "")
	eventually(t, "it plays", func() bool { return r.State().Player.Transport == "PLAYING" })
	mustSOAP(t, r, "Pause")
	close(end)
	eventually(t, "the data ends", func() bool { return r.MediaRequests()[0].Done })
	time.Sleep(20 * time.Millisecond)
	if s := r.State().Player; s.Transport != "PAUSED_PLAYBACK" || s.URL != url {
		t.Errorf("paused: %+v", s)
	}
	mustSOAP(t, r, "Play", "Speed", "1")
	eventually(t, "the next item plays", func() bool {
		s := r.State().Player
		return s.Transport == "PLAYING" && s.URL != url
	})
}

func TestLiveStreamKeepsPlaying(t *testing.T) {
	url := serve(t, func(w http.ResponseWriter, req *http.Request) {
		_, _ = w.Write([]byte{0xFF, 0xFB, 0x90, 0})
		for req.Context().Err() == nil {
			if _, err := w.Write(make([]byte, 4000)); err != nil {
				return
			}
			_ = http.NewResponseController(w).Flush()
			time.Sleep(time.Millisecond)
		}
	})
	r, c := start(t, Options{Fixture: RXS602, Speed: 100})
	onServer(t, r, c, yxc.ZoneMain)
	push(t, r, url, "")
	eventually(t, "it has played for a while", func() bool { return r.State().Player.Position > 10*time.Second })
	info, err := c.GetPlayInfo(t.Context())
	must(t, err)
	if _, known := info.Duration(); known || info.PlayTime < 10 {
		t.Errorf("play info: %+v", info)
	}
	// Changing the input ends the download.
	must(t, c.SetInput(t.Context(), yxc.ZoneMain, "hdmi1", ""))
	eventually(t, "the download ends", func() bool { return r.MediaRequests()[0].Done })
	if got := r.State().Player.Transport; got != "STOPPED" {
		t.Errorf("transport: %s", got)
	}
}

func TestStartDelayAndReplacement(t *testing.T) {
	media := serveMedia(t)
	r, c := start(t, Options{Fixture: RXS602, StartDelay: time.Hour})
	onServer(t, r, c, yxc.ZoneMain)
	push(t, r, media+"/10s", "")
	eventually(t, "it is loaded", func() bool { return r.State().Player.Duration > 0 })
	if got := r.State().Player; got.Transport != "TRANSITIONING" || got.Playback != "loading" {
		t.Errorf("while loading: %+v", got)
	}
	info, err := c.GetPlayInfo(t.Context())
	must(t, err)
	if info.Playback != "play" {
		t.Errorf("playback %q", info.Playback)
	}
	// Setting another address stops what loads.
	mustSOAP(t, r, "SetAVTransportURI", "CurrentURI", media+"/20s", "CurrentURIMetaData", "")
	eventually(t, "the first download ends", func() bool { return r.MediaRequests()[0].Done })
	if got := r.State().Player.Transport; got != "STOPPED" {
		t.Errorf("transport: %s", got)
	}
}

func TestBuiltInSources(t *testing.T) {
	r, _ := start(t, Options{Fixture: RXA6A, Speed: 10})
	ctx, zone := t.Context(), yxc.ZoneMain
	r.SetPowerByRemote(yxc.Zone2, true)
	received := listenForEvents(t)
	c := yxc.New(r.Addr(), yxc.WithEventPort(received.port))
	presets, err := c.GetPresets(ctx)
	must(t, err)
	if len(presets) != 2 || presets[1].Num != 2 || presets[1].Text != "Night Jazz" {
		t.Fatalf("presets: %+v", presets)
	}
	must(t, c.RecallPreset(ctx, yxc.Zone2, 2))
	wantHears(t, r, yxc.Zone2, "Night Jazz")
	wantInput(t, r, zone, "hdmi1")
	wantCode(t, c.SetPlayback(ctx, yxc.PlaybackPause), yxc.CodeGuarded)
	wantCode(t, c.SetPlayback(ctx, yxc.PlaybackNext), yxc.CodeGuarded)
	wantCode(t, c.ToggleRepeat(ctx), yxc.CodeGuarded)
	wantCode(t, c.RecallPreset(ctx, yxc.Zone4, 1), yxc.CodeInvalidParameter)
	wantCode(t, c.RecallPreset(ctx, zone, 41), yxc.CodeInvalidParameter)
	wantCode(t, c.RecallPreset(ctx, yxc.Zone3, 1), yxc.CodeGuarded)

	must(t, c.StorePreset(ctx, 40))
	stored := func(e *yxc.Event) bool {
		return e.NetUSB != nil && e.NetUSB.PresetControl != nil && e.NetUSB.PresetControl.Type == "store"
	}
	if got := received.next(t, stored).NetUSB.PresetControl; got.Num != 40 || got.Result != "success" {
		t.Errorf("storing: %+v", got)
	}
	must(t, c.RecallPreset(ctx, zone, 39))
	if got := received.next(t, func(e *yxc.Event) bool { return e.NetUSB != nil && e.NetUSB.PresetControl != nil }); got.NetUSB.PresetControl.Result != "empty" {
		t.Errorf("empty preset: %+v", got.NetUSB.PresetControl)
	}

	must(t, c.PlayMCPlaylist(ctx, zone, 1, 2))
	wantHears(t, r, zone, "Third Rail")
	must(t, c.SetPlayback(ctx, yxc.PlaybackNext))
	wantHears(t, r, zone, "Fourth Wall")
	must(t, c.SetPlayback(ctx, yxc.PlaybackPrevious))
	must(t, c.SetPlayback(ctx, yxc.PlaybackToggle))
	if got := r.State().Player; got.Playback != "pause" || got.Title != "Third Rail" {
		t.Errorf("player: %+v", got)
	}
	must(t, c.SetPlayback(ctx, yxc.PlaybackToggle))
	must(t, c.ToggleRepeat(ctx))
	must(t, c.ToggleShuffle(ctx))
	info, err := c.GetPlayInfo(ctx)
	must(t, err)
	if info.Repeat != "one" || info.Shuffle != "on" || info.Input != "usb" || info.TotalTime != 199 {
		t.Errorf("play info: %+v", info)
	}

	recent, err := c.GetRecentItems(ctx)
	must(t, err)
	if len(recent) != 3 || recent[0].Text != "Third Rail" || recent[0].PlayCount != 2 || recent[2].Text != "Night Jazz" {
		t.Errorf("recent items: %+v", recent)
	}
	must(t, c.RecallRecentItem(ctx, zone, 3))
	wantHears(t, r, zone, "Night Jazz")
	wantHears(t, r, yxc.Zone2, "Night Jazz")
	wantCode(t, c.RecallRecentItem(ctx, zone, 30), yxc.CodeInvalidParameter)

	playlists, err := c.GetMCPlaylists(ctx)
	must(t, err)
	tracks, err := c.GetMCPlaylist(ctx, 1)
	must(t, err)
	if len(playlists) != 5 || playlists[4].Name != "Playlist 5" || len(tracks) != 10 || tracks[9].Text != "Tenth Floor" {
		t.Errorf("playlists: %+v, tracks: %+v", playlists, tracks)
	}
	wantCode(t, c.PlayMCPlaylist(ctx, zone, 2, 0), yxc.CodeInvalidParameter)

	res, err := http.Get(c.ArtURL(info.ArtRef))
	must(t, err)
	defer res.Body.Close()
	if _, err := png.Decode(res.Body); err != nil {
		t.Errorf("album art: %v", err)
	}
}

func TestBuiltInTracksGoOn(t *testing.T) {
	r, c := start(t, Options{Fixture: RXA6A, Speed: 20_000})
	ctx := t.Context()
	must(t, c.PlayMCPlaylist(ctx, yxc.ZoneMain, 1, 8))
	eventually(t, "the playlist ends", func() bool { return r.State().Player.Playback == "stop" })
	recent, err := c.GetRecentItems(ctx)
	must(t, err)
	if len(recent) != 2 || recent[0].Text != "Tenth Floor" {
		t.Errorf("recent items: %+v", recent)
	}
	must(t, c.ToggleRepeat(ctx))
	must(t, c.SetPlayback(ctx, yxc.PlaybackPlay))
	eventually(t, "a track repeats", func() bool {
		recent, err := c.GetRecentItems(ctx)
		must(t, err)
		return recent[0].Text == "Tenth Floor" && recent[0].PlayCount > 3
	})
	must(t, c.ToggleRepeat(ctx))
	eventually(t, "the playlist starts over", func() bool { return r.State().Player.Title == "First Light" })
}

func TestAutoplay(t *testing.T) {
	r, c := start(t, Options{Fixture: RXA6A})
	ctx, zone := t.Context(), yxc.ZoneMain
	must(t, c.RecallPreset(ctx, zone, 1))
	must(t, c.SetInput(ctx, zone, "hdmi1", ""))
	must(t, c.SetInput(ctx, zone, inputNetRadio, yxc.ModeNoAutoplay))
	wantHears(t, r, zone, "")
	must(t, c.SetInput(ctx, zone, "hdmi1", ""))
	must(t, c.SetInput(ctx, zone, inputNetRadio, ""))
	wantHears(t, r, zone, "Harbor FM")
	r.PressByRemote(yxc.PlaybackStop)
	wantHears(t, r, zone, "")
}

func TestMenus(t *testing.T) {
	r, c := start(t, Options{Fixture: RXA6A})
	ctx := t.Context()
	wantCode(t, c.OpenListItem(ctx, 0), yxc.CodeGuarded)
	_, err := c.GetList(ctx, "hdmi1", 0)
	wantCode(t, err, yxc.CodeInvalidParameter)
	list, err := c.GetList(ctx, "usb", 0)
	must(t, err)
	if list.Total != 1 || list.Layer != 0 || list.Name != "USB" || !list.Items[0].CanOpen() || list.Items[0].CanPlay() {
		t.Fatalf("top of the menu: %+v", list)
	}
	wantCode(t, c.CloseList(ctx), yxc.CodeGuarded)
	wantCode(t, c.PlayListItem(ctx, yxc.ZoneMain, 0), yxc.CodeGuarded)
	wantCode(t, c.OpenListItem(ctx, 1), yxc.CodeInvalidParameter)
	must(t, c.OpenListItem(ctx, 0))
	list, err = c.GetList(ctx, "usb", 9)
	must(t, err)
	if list.Total != 10 || list.Layer != 1 || list.Index != 8 || len(list.Items) != 2 || !list.Items[1].CanPlay() {
		t.Fatalf("second page: %+v", list)
	}
	wantCode(t, c.OpenListItem(ctx, 9), yxc.CodeGuarded)
	must(t, c.PlayListItem(ctx, yxc.ZoneMain, 9))
	wantHears(t, r, yxc.ZoneMain, "Tenth Floor")
	list, err = c.GetList(ctx, "usb", 0)
	must(t, err)
	if list.PlayingIndex != 9 {
		t.Errorf("playing index %d", list.PlayingIndex)
	}
	must(t, c.CloseList(ctx))
}

func TestTuner(t *testing.T) {
	r, c := start(t, Options{Fixture: RXS602})
	ctx := t.Context()
	r.SetPowerByRemote(yxc.Zone2, true)
	presets, err := c.GetTunerPresets(ctx, yxc.BandCommon)
	must(t, err)
	if len(presets) != 3 || presets[2].Band != yxc.BandAM {
		t.Errorf("presets: %+v", presets)
	}
	wantCode(t, c.SwitchTunerPreset(ctx, true), yxc.CodeGuarded)
	must(t, c.RecallTunerPreset(ctx, yxc.Zone2, yxc.BandCommon, 2))
	wantHears(t, r, yxc.Zone2, "input:tuner")
	want := func(band string, kHz, preset int) {
		t.Helper()
		info, err := c.GetTunerPlayInfo(ctx)
		must(t, err)
		state := map[string]*yxc.TunerBand{yxc.BandAM: info.AM, yxc.BandFM: info.FM}[band]
		if info.Band != band || state.Frequency != kHz || state.Preset != preset {
			t.Errorf("tuner: %s %+v, want %s %d, preset %d", info.Band, state, band, kHz, preset)
		}
	}
	want(yxc.BandFM, 101_100, 2)
	must(t, c.SwitchTunerPreset(ctx, true))
	want(yxc.BandAM, 1010, 3)
	must(t, c.SwitchTunerPreset(ctx, true))
	want(yxc.BandFM, 93_900, 1)
	must(t, c.SwitchTunerPreset(ctx, false))
	want(yxc.BandAM, 1010, 3)
	must(t, c.SetTunerBand(ctx, yxc.BandFM))
	must(t, c.StepTuner(ctx, yxc.BandFM, yxc.TuneUp))
	want(yxc.BandFM, 94_100, 0)
	must(t, c.StepTuner(ctx, yxc.BandFM, yxc.TuneSearchUp))
	want(yxc.BandFM, 101_100, 2)
	must(t, c.StepTuner(ctx, yxc.BandFM, yxc.TuneSearchDown))
	want(yxc.BandFM, 93_900, 1)
	must(t, c.SetTunerFrequency(ctx, yxc.BandFM, 87_500))
	must(t, c.StepTuner(ctx, yxc.BandFM, yxc.TuneSearchDown))
	want(yxc.BandFM, 106_700, 0)
	must(t, c.StepTuner(ctx, yxc.BandFM, yxc.TuneSearchUp))
	want(yxc.BandFM, 88_500, 0)
	must(t, c.SetTunerFrequency(ctx, yxc.BandFM, 87_500))
	must(t, c.StepTuner(ctx, yxc.BandFM, yxc.TuneDown))
	want(yxc.BandFM, 107_900, 0)
	must(t, c.StoreTunerPreset(ctx, 40))
	want(yxc.BandFM, 107_900, 40)
	for _, kHz := range []int{87_600, 87_300, 200_000} {
		wantCode(t, c.SetTunerFrequency(ctx, yxc.BandFM, kHz), yxc.CodeInvalidParameter)
	}
	wantCode(t, c.SetTunerBand(ctx, yxc.BandDAB), yxc.CodeInvalidParameter)
	wantCode(t, c.RecallTunerPreset(ctx, yxc.Zone2, yxc.BandCommon, 10), yxc.CodeInvalidParameter)
}

func TestClock(t *testing.T) {
	for text, want := range map[string]time.Duration{
		"0:00:00": 0, "1:02:03.500": time.Hour + 2*time.Minute + 3500*time.Millisecond,
	} {
		if got, err := parseClock(text); err != nil || got != want {
			t.Errorf("%s: %v, %v", text, got, err)
		}
	}
	for _, text := range []string{"", "5", "0:60:00", "0:00:60", "0:0:-1", "a:b:c"} {
		if _, err := parseClock(text); err == nil {
			t.Errorf("%q was accepted", text)
		}
	}
	if got := formatClock(3723 * time.Second); got != "1:02:03" {
		t.Error(got)
	}
}

func ExampleReceiver() {
	r, err := New(Options{Fixture: RXS602, Name: "Kitchen"})
	if err != nil {
		panic(err)
	}
	defer r.Close()
	r.SetInputByRemote("main", "tuner")
	fmt.Println(r.State().Zone("main").Hears)
	// Output: input:tuner
}
