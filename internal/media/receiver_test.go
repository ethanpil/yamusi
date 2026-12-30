package media

import (
	"strings"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/musiccast/sim"
	"github.com/ethanpil/yamusi/internal/musiccast/upnp"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
	"github.com/ethanpil/yamusi/internal/store"
)

// playOn pushes media to a simulated receiver, as the player does, and returns what it requested.
func playOn(t *testing.T, fixture string, item Item) (*sim.Receiver, sim.MediaRequest) {
	t.Helper()
	r, err := sim.New(sim.Options{Fixture: fixture, Speed: 20})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	r.SetPowerByRemote(yxc.ZoneMain, true)
	r.SetInputByRemote(yxc.ZoneMain, yxc.InputServer)
	device, err := upnp.NewFinder(nil).Describe(t.Context(), r.Addr())
	if err != nil {
		t.Fatal(err)
	}
	transport := upnp.NewTransport(device.AVTransport)
	if err := transport.SetURI(t.Context(), upnp.Media{
		URL: item.URL, MIME: item.MIME, Title: "x", Duration: item.Duration, Size: item.Size, Seekable: item.Seekable,
	}); err != nil {
		t.Fatal(err)
	}
	if err := transport.Play(t.Context()); err != nil {
		t.Fatal(err)
	}
	var last sim.MediaRequest
	eventually(t, "the receiver read something", func() bool {
		all := r.MediaRequests()
		if len(all) == 0 {
			return false
		}
		last = all[len(all)-1]
		return last.Done || item.Duration == 0 && last.BytesRead > 50_000
	})
	return r, last
}

func TestReceiversPlayEveryFormat(t *testing.T) {
	for name, test := range map[string]struct {
		track store.TrackFile
		args  []string
	}{
		"cd.flac":      {store.TrackFile{Format: "flac", SampleRate: 44_100, BitDepth: 16}, []string{"-ar", "44100", "-sample_fmt", "s16"}},
		"high.flac":    {store.TrackFile{Format: "flac", SampleRate: 192_000, BitDepth: 24}, []string{"-ar", "192000", "-sample_fmt", "s32"}},
		"highest.wav":  {store.TrackFile{Format: "wav", SampleRate: 352_800, BitDepth: 24}, []string{"-ar", "352800", "-c:a", "pcm_s24le"}},
		"cd.wav":       {store.TrackFile{Format: "wav", SampleRate: 44_100, BitDepth: 16}, []string{"-ar", "44100"}},
		"float.wav":    {store.TrackFile{Format: "wav", SampleRate: 48_000, BitDepth: 32}, []string{"-c:a", "pcm_f32le"}},
		"a.aiff":       {store.TrackFile{Format: "aiff", SampleRate: 48_000, BitDepth: 16}, nil},
		"a.mp3":        {store.TrackFile{Format: "mp3", SampleRate: 48_000, Bitrate: 192}, []string{"-b:a", "192k"}},
		"low.mp3":      {store.TrackFile{Format: "mp3", SampleRate: 22_050, Bitrate: 64}, []string{"-ar", "22050", "-b:a", "64k"}},
		"aac.m4a":      {store.TrackFile{Format: "aac", SampleRate: 48_000, Bitrate: 192}, []string{"-c:a", "aac", "-b:a", "192k"}},
		"alac.m4a":     {store.TrackFile{Format: "alac", SampleRate: 48_000, BitDepth: 16}, []string{"-c:a", "alac", "-sample_fmt", "s16p"}},
		"a.wma":        {store.TrackFile{Format: "wma", SampleRate: 48_000, Bitrate: 128}, []string{"-c:a", "wmav2", "-b:a", "128k"}},
		"a.ogg":        {store.TrackFile{Format: "vorbis", SampleRate: 48_000}, []string{"-c:a", "libvorbis"}},
		"a.opus":       {store.TrackFile{Format: "opus", SampleRate: 48_000}, []string{"-c:a", "libopus"}},
		"a.wv":         {store.TrackFile{Format: "wavpack", SampleRate: 48_000, BitDepth: 16}, []string{"-sample_fmt", "s16p"}},
		"surround.m4a": {store.TrackFile{Format: "aac", SampleRate: 48_000, Bitrate: 384, Channels: 6}, []string{"-ac", "6", "-c:a", "aac"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newSetup(t)
			test.track.Duration = 6
			if test.track.Channels == 0 {
				test.track.Channels = 2
			}
			s.addTrack(t, name, test.track, test.args...)
			for _, start := range []time.Duration{0, 2500 * time.Millisecond} {
				_, got := playOn(t, sim.RXS602, s.track(t, name, start))
				if got.Err != "" || got.Status != 200 || got.BytesRead < 10_000 {
					t.Errorf("from %s: got %+v", start, got)
				}
			}
		})
	}
}

func TestReceiverPlaysRadio(t *testing.T) {
	origin := newStation(t)
	origin.play("/mp3", "audio/mpeg", mp3Stream(t), false)
	origin.play("/opus", "application/ogg", readFile(t, makeAudio(t, "s.ogg", 4, "-c:a", "libopus")), false)
	s := newSetup(t)
	for _, path := range []string{"/mp3", "/opus"} {
		r, got := playOn(t, sim.RXA6A, s.station(t, origin.URL+path))
		if got.Err != "" || got.Status != 200 {
			t.Errorf("%s: got %+v", path, got)
		}
		if state := r.State(); !strings.HasSuffix(got.URL, "/live.mp3") || state.Player.Playback != "play" {
			t.Errorf("%s: got %+v from %s", path, state.Player, got.URL)
		}
	}
}
