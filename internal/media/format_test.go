package media

import (
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/store"
)

func song(path, format string, rate, depth int) store.TrackFile {
	return store.TrackFile{Path: "/music/" + path, Format: format, SampleRate: rate, BitDepth: depth, Channels: 2, Bitrate: 256}
}

func TestChoose(t *testing.T) {
	a6a := Listener{ReceiverID: "a", Model: "RX-A6A", Zone: "main"}
	a6aZone2 := Listener{ReceiverID: "a", Model: "RX-A6A", Zone: "zone2"}
	a6aSynced := Listener{ReceiverID: "a", Model: "RX-A6A", Zone: "zone2", FollowsMain: true}
	s602 := Listener{ReceiverID: "b", Model: "RX-S602", Zone: "main"}
	s602Party := Listener{ReceiverID: "b", Model: "RX-S602", Zone: "zone2", FollowsMain: true}
	other := Listener{ReceiverID: "c", Model: "WX-030", Zone: "main"}

	original := func(extension string) Format { return Format{Original: true, Extension: extension} }
	flac := func(rate, depth int) Format { return Format{Extension: "flac", SampleRate: rate, BitDepth: depth} }
	surround := song("x.flac", "flac", 96_000, 24)
	surround.Channels = 6
	slow := song("x.m4a", "aac", 44_100, 0)
	slow.Bitrate = 64

	tests := []struct {
		name      string
		track     store.TrackFile
		listeners []Listener
		want      Format
	}{
		{"flac", song("x.flac", "flac", 44_100, 16), []Listener{s602}, original("flac")},
		{"upper case", song("X.FLAC", "FLAC", 96_000, 24), []Listener{s602}, original("flac")},
		{"flac 192", song("x.flac", "flac", 192_000, 24), []Listener{s602, a6a}, original("flac")},
		{"flac 384 alone", song("x.flac", "flac", 384_000, 24), []Listener{a6a}, original("flac")},
		{"flac 384 synced", song("x.flac", "flac", 384_000, 24), []Listener{a6a, a6aSynced}, original("flac")},
		{"flac 384 zone 2", song("x.flac", "flac", 384_000, 24), []Listener{a6aZone2}, flac(48_000, 24)},
		{"flac 384 small receiver", song("x.flac", "flac", 384_000, 24), []Listener{s602}, flac(48_000, 24)},
		{"flac 352.8 linked", song("x.flac", "flac", 352_800, 24), []Listener{a6a, s602}, flac(44_100, 24)},
		{"flac in ogg", song("x.ogg", "flac", 44_100, 16), []Listener{s602}, flac(44_100, 16)},
		{"surround", surround, []Listener{a6a}, flac(96_000, 24)},
		{"no listeners", song("x.flac", "flac", 48_000, 24), nil, original("flac")},
		{"unknown rate", song("x.flac", "flac", 0, 16), []Listener{a6a}, flac(48_000, 24)},
		{"wav", song("x.wav", "pcm_s16le", 44_100, 16), []Listener{other}, original("wav")},
		{"wav 32", song("x.wav", "wav", 96_000, 32), []Listener{a6a}, flac(96_000, 24)},
		{"aiff", song("x.aif", "aiff", 48_000, 24), []Listener{s602}, original("aiff")},
		{"alac 96", song("x.m4a", "alac", 96_000, 24), []Listener{a6a}, original("m4a")},
		{"alac 192", song("x.m4a", "alac", 192_000, 24), []Listener{a6a}, flac(192_000, 24)},
		{"mp3", song("x.mp3", "mp3", 44_100, 0), []Listener{s602, a6a}, original("mp3")},
		{"mp3 at 22 kHz", song("x.mp3", "mp3", 22_050, 0), []Listener{s602}, flac(44_100, 16)},
		{"aac", song("x.m4a", "aac", 44_100, 0), []Listener{s602}, original("m4a")},
		{"perhaps he-aac", slow, []Listener{s602}, flac(44_100, 16)},
		{"wma", song("x.wma", "wmav2", 44_100, 0), []Listener{s602}, original("wma")},
		{"wma pro", song("x.wma", "wmapro", 48_000, 0), []Listener{s602}, flac(48_000, 16)},
		{"opus", song("x.opus", "opus", 48_000, 0), []Listener{s602}, flac(48_000, 16)},
		{"vorbis", song("x.ogg", "vorbis", 44_100, 0), []Listener{s602}, flac(44_100, 16)},
		{"ape", song("x.ape", "ape", 44_100, 16), []Listener{s602}, flac(44_100, 16)},
		{"dsd", song("x.dsf", "dsd", 2_822_400, 1), []Listener{s602, s602Party}, original("dsf")},
		{"dsd as ffmpeg says", song("x.dff", "dsd_msbf", 352_800, 8), []Listener{a6a}, original("dff")},
		{"dsd linked", song("x.dsf", "dsd", 2_822_400, 1), []Listener{s602, a6a}, flac(44_100, 24)},
		{"dsd zone 2", song("x.dsf", "dsd", 2_822_400, 1), []Listener{a6a, a6aZone2}, flac(44_100, 24)},
		{"dsd unknown model", song("x.dsf", "dsd", 2_822_400, 1), []Listener{other}, flac(44_100, 24)},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := Choose(test.track, test.listeners)
			if got.Original {
				got.SampleRate, got.BitDepth = 0, 0
			}
			if got != test.want {
				t.Errorf("got %+v, want %+v", got, test.want)
			}
			if got.MIME() == "" {
				t.Error("no MIME type")
			}
		})
	}
}

func TestRenditionFromPosition(t *testing.T) {
	const start = 90 * time.Second
	for _, test := range []struct {
		track store.TrackFile
		want  string
	}{
		{song("x.mp3", "mp3", 44_100, 0), "cut-0-0-90000-0.mp3"},
		{song("x.flac", "flac", 96_000, 24), "convert-96000-24-90000-0.flac"},
		{song("x.m4a", "aac", 44_100, 0), "convert-44100-16-90000-0.flac"},
		{song("x.dsf", "dsd", 2_822_400, 1), "convert-44100-24-90000-0.flac"},
	} {
		r, format := renditionOf(test.track, []Listener{{ReceiverID: "a", Model: "RX-A6A", Zone: "main"}}, start)
		if r.String() != test.want || format.Original {
			t.Errorf("%s: got %s, %+v, want %s", test.track.Path, r, format, test.want)
		}
		if parsed, ok := parseRendition(r.String()); !ok || parsed != r {
			t.Errorf("%s reads as %+v", r, parsed)
		}
	}
}
