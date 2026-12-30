package sim

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"net/http"
	"time"

	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

// The content of the built-in sources is made up.

const inputNetRadio = "net_radio"

func station(name string) item {
	return item{input: inputNetRadio, title: name, artist: name, art: artPath, format: mediaFormat{name: "MP3", sampleRate: 44_100}}
}

func track(input, title string, seconds int) item {
	return item{
		input: input, title: title, artist: "The Simulators", album: "Fake Album", art: artPath,
		duration: time.Duration(seconds) * time.Second,
		format:   mediaFormat{name: "FLAC", sampleRate: 48_000},
	}
}

func programOf(items ...item) *program { return &program{items: items} }

// folder is an entry of a menu: a folder with entries, or something to play.
type folder struct {
	name    string
	entries []folder
	plays   *item
}

func playable(items ...item) []folder {
	var entries []folder
	for i := range items {
		entries = append(entries, folder{name: items[i].title, plays: &items[i]})
	}
	return entries
}

func stations() []item {
	return []item{station("Harbor FM"), station("Night Jazz"), station("Quiet Classics")}
}

func albumTracks(input string) []item {
	return []item{
		track(input, "First Light", 184), track(input, "Second Wind", 215), track(input, "Third Rail", 199),
		track(input, "Fourth Wall", 241), track(input, "Fifth Season", 176), track(input, "Sixth Sense", 262),
		track(input, "Seventh Wave", 203), track(input, "Eighth Note", 158), track(input, "Ninth Hour", 227),
		track(input, "Tenth Floor", 190),
	}
}

// menuOf returns the menu of an input. Inputs without one have an empty menu.
func menuOf(input string) folder {
	top := folder{name: inputName(input)}
	switch input {
	case inputNetRadio:
		top.entries = []folder{
			{name: "Favorites", entries: playable(stations()[:2]...)},
			{name: "All stations", entries: playable(stations()...)},
		}
	case yxc.InputServer, "usb":
		top.entries = []folder{{name: "Fake Album", entries: playable(albumTracks(input)...)}}
	}
	return top
}

// playlist is one of the playlists that Yamaha's app stores in the receiver.
type playlist struct {
	name   string
	tracks []item
}

// stored is what the receiver remembers of the network player: presets, recent items, and playlists.
// Unused numbers are nil.
type stored struct {
	presets   []*item
	recent    []*item
	playCount map[string]int
	playlists []playlist
}

func newStored(f *yxc.Features) stored {
	s := stored{
		presets:   make([]*item, f.NetUSB.Preset.Count),
		recent:    make([]*item, f.NetUSB.Recent.Count),
		playCount: map[string]int{},
	}
	for i, it := range stations()[:2] {
		s.presets[i] = &it
	}
	for i := range f.NetUSB.MCPlaylist.Count {
		s.playlists = append(s.playlists, playlist{name: "Playlist " + string(rune('1'+i))})
	}
	if len(s.playlists) > 0 {
		s.playlists[0].tracks = albumTracks("usb")
	}
	return s
}

// remember puts an item at the top of the recent ones.
func (s *stored) remember(it *item) {
	key := it.input + "/" + it.title
	s.playCount[key]++
	at := len(s.recent) - 1
	for i, old := range s.recent {
		if old == nil || (old.input == it.input && old.title == it.title) {
			at = i
			break
		}
	}
	copy(s.recent[1:at+1], s.recent[:at])
	s.recent[0] = it
}

// writeArt sends a square of one color, which is the cover of everything built in.
func writeArt(w http.ResponseWriter) {
	const side = 240
	picture := image.NewRGBA(image.Rect(0, 0, side, side))
	draw.Draw(picture, picture.Bounds(), image.NewUniform(color.RGBA{R: 0x3B, G: 0x6E, B: 0x8F, A: 0xFF}), image.Point{}, draw.Src)
	var b bytes.Buffer
	if err := png.Encode(&b, picture); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	_, _ = w.Write(b.Bytes())
}
