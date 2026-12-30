package playlist

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/ethanpil/yamusi/internal/store"
)

func TestParse(t *testing.T) {
	name, entries := parse([]byte("\xef\xbb\xbf#EXTM3U\r\n#PLAYLIST: Road trip \r\n\r\n" +
		"#EXTINF:123,Ash - Ember\r\n#EXTGRP:x\r\nMusic\\Ash\\Ember.mp3\r\n" +
		`#EXTINF:-1 tvg-name="a,b" x=1,Radio, live` + "\r\nhttp://radio.example/stream\r\n" +
		"#extinf:12.5\r\nplain.mp3"))
	want := []entry{
		{6, `Music\Ash\Ember.mp3`, "Ash - Ember", 123},
		{8, "http://radio.example/stream", "Radio, live", 0},
		{10, "plain.mp3", "", 12.5},
	}
	if name != "Road trip" || !reflect.DeepEqual(entries, want) {
		t.Errorf("got %q and %+v", name, entries)
	}
}

func TestDecode(t *testing.T) {
	utf16le := []byte{0xff, 0xfe}
	utf16be := []byte{0xfe, 0xff}
	for _, unit := range utf16.Encode([]rune("Café 猫")) {
		utf16le = binary.LittleEndian.AppendUint16(utf16le, unit)
		utf16be = binary.BigEndian.AppendUint16(utf16be, unit)
	}
	for want, data := range map[string][]byte{
		"Café":      []byte("Caf\xe9"),
		"“Söhne” –": []byte("\x93S\xf6hne\x94 \x96"),
		"Søren 猫":   []byte("Søren 猫"),
	} {
		if got := decode(data); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	if a, b := decode(utf16le), decode(utf16be); a != "Café 猫" || b != a {
		t.Errorf("UTF-16 gives %q and %q", a, b)
	}
}

func TestIsAddress(t *testing.T) {
	for location, want := range map[string]bool{
		"http://a.example/x": true, "HTTPS://a.example": true, "mms://a.example": true,
		"file:///music/a.mp3": false, "C://Music/a.mp3": false, `C:\Music\a.mp3`: false, "a/b://c.mp3": false, "a.mp3": false,
	} {
		if got := isAddress(location); got != want {
			t.Errorf("%s: got %v", location, got)
		}
	}
}

func song(id, path, artist, title string, duration float64) store.SongFile {
	return store.SongFile{TrackID: id, MusicFolder: "/srv/music", Path: path, Artist: artist, Title: title, Duration: duration}
}

func TestMatch(t *testing.T) {
	library := []store.SongFile{
		song("ember", "Ash/Embers/01 Ember.flac", "Ash", "Ember", 200),
		song("cafe", "Birch/Café Noir/02 Söhne.mp3", "Birch", "Söhne", 100),
		song("intro-ash", "Ash/Embers/Intro.flac", "Ash", "Intro", 30),
		song("intro-birch", "Birch/Bark/Intro.flac", "Birch", "Intro", 60),
		song("one-a", "Cedar/Hits/01.mp3", "Cedar", "First", 111),
		song("one-b", "Dogwood/Hits/01.mp3", "Dogwood", "Start", 222),
		song("top", "Lonely.ogg", "Elm", "Lonely", 50),
		song("top-01", "01.ogg", "Elm", "Untitled", 77),
		song("lower", "Fir/Twins/song.mp3", "Fir", "Song", 10),
		song("upper", "Fir/Twins/SONG.mp3", "Fir", "Song", 10),
		song("abba", "ABBA/Greatest Hits/01.flac", "ABBA", "SOS", 200),
		song("short", "Best/01.mp3", "Hazel", "Nut", 200),
		song("retitled", "Best/01 Kernel.mp3", "Hazel", "Kernel (Live)", 200),
		song("short-other", "Hazel/Best/01.flac", "Iris", "Bloom", 300),
		song("percent", "Gum/100% Gum.mp3", "Gum", "100% Gum", 10),
		{TrackID: "copy", MusicFolder: "/srv/more", Path: "Ash/Embers/01 Ember.flac", Artist: "Ash", Title: "Ember", Duration: 200, Missing: true},
	}
	for _, tt := range []struct {
		name, location, title string
		duration              float64
		want                  string
	}{
		{"full path", "/srv/music/Ash/Embers/01 Ember.flac", "", 0, "ember"},
		{"relative path", "Ash/Embers/01 Ember.flac", "", 0, "ember"},
		{"other music folder", "/srv/more/Ash/Embers/01 Ember.flac", "", 0, "copy"},
		{"Windows path", `D:\Old PC\Ash\Embers\01 Ember.flac`, "", 0, "ember"},
		{"Windows relative path", `..\..\ash\EMBERS\01 ember.FLAC`, "", 0, "ember"},
		{"converted", "/x/Ash/Embers/01 Ember.mp3", "", 0, "ember"},
		{"accents of a Mac", "Birch/Cafe\u0301 Noir/02 So\u0308hne.mp3", "", 0, "cafe"},
		{"file address", "file:///old/Birch/Caf%C3%A9%20Noir/02%20S%C3%B6hne.mp3", "", 0, "cafe"},
		{"address without a scheme", "Birch/Caf%C3%A9%20Noir/02%20S%C3%B6hne.mp3", "", 0, "cafe"},
		{"percent sign", "Gum/100% Gum.mp3", "", 0, "percent"},
		{"album folder only", "Embers/01 Ember.flac", "", 0, "ember"},
		{"letter case decides", "Twins/SONG.mp3", "", 0, "upper"},
		{"letter case decides again", "Twins/song.mp3", "", 0, "lower"},

		{"name and length", "/elsewhere/intro.mp3", "", 31, "intro-ash"},
		{"name and title", "/elsewhere/intro.mp3", "Birch - Intro", 0, "intro-birch"},
		{"name and title of iTunes", "/elsewhere/intro.mp3", "Intro - Ash", 0, "intro-ash"},
		{"name and other length", "/elsewhere/intro.mp3", "", 300, ""},
		{"name and nothing", "/elsewhere/intro.mp3", "", 0, ""},
		{"two with one name", "Intro.flac", "", 0, ""},
		{"one with this name", "lonely.mp3", "", 0, "top"},
		{"song at the top", "01.ogg", "Elm - Untitled", 77, "top-01"},
		{"plain name and length", "01.mp3", "", 77, ""},
		{"plain name in two albums", "Hits/01.mp3", "", 0, ""},
		{"length decides between albums", "Hits/01.mp3", "", 222, "one-b"},
		{"title decides between albums", "Hits/01.mp3", "Cedar - First", 0, "one-a"},
		{"title that the album doesn't have", "/x/Wrong/Hits/02.mp3", "Cedar - First", 0, ""},
		{"only the end of the path fits", "Greatest Hits/01.mp3", "Queen - Bohemian Rhapsody", 215, ""},
		{"only the end and no length", "Greatest Hits/01.mp3", "Queen - Bohemian Rhapsody", 0, ""},
		{"only the end and no title", "Greatest Hits/01.mp3", "", 355, ""},
		{"the end and the length", "Greatest Hits/01.mp3", "SOS (Remastered)", 201, "abba"},
		{"longer path of another song", "/home/me/music/Best/01.wma", "Queen - Bohemian Rhapsody", 215, ""},
		{"file name as title", "/home/me/Best/01 Kernel.mp3", "01 Kernel", 0, "retitled"},
		{"file name with extension as title", "/home/me/Best/01 Kernel.mp3", "01 Kernel.mp3", 0, "retitled"},
		{"file name as title, but another length", "/home/me/Best/01 Kernel.mp3", "01 Kernel", 100, ""},
		{"other title at the same path", "Best/01.mp3", "Hazel - Shell", 100, "short"},
		{"other title at the same full path", "/srv/music/Best/01.mp3", "Hazel - Shell", 100, "short"},
		{"other title in another music folder", "/mnt/Ash/Embers/01 Ember.flac", "Ash - Glow", 100, "ember"},
		{"what fits is better than the path", "Best/01.mp3", "Iris - Bloom", 300, "short-other"},
		{"unknown", "Ash/Embers/09 Nothing.flac", "Ash - Nothing", 5, ""},
		{"nothing at all", "/", "", 0, ""},
	} {
		m := newMatcher([]entry{{1, tt.location, tt.title, tt.duration}})
		for _, f := range library {
			m.offer(f)
		}
		if got, _ := m.find(m.wanted[0]); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

// What yamusi exports, it finds again, with and without the full paths.
func TestExportAndImportAgain(t *testing.T) {
	var files []store.SongFile
	for i, path := range []string{
		"#1 Hits/#1.mp3", "Ash/Embers/01.flac", "Birch/Embers/01.flac", "01.flac", " spaces /a.flac", "x://odd.mp3", `back\slash/a.mp3`,
		"100%25/a.mp3", "Café/ß.mp3", "file:/b.mp3",
	} {
		files = append(files, song(fmt.Sprint(i), path, "Artist", fmt.Sprintf("Line\nbreak %d", i), float64(100+10*i)))
	}
	for _, full := range []bool{false, true} {
		data := format("My\nlist", files, full)
		name, entries := parse(data)
		if name != "My list" || len(entries) != len(files) {
			t.Fatalf("full %v: got %q with %d entries from %s", full, name, len(entries), data)
		}
		m := newMatcher(entries)
		for _, f := range files {
			m.offer(f)
		}
		for i, w := range m.wanted {
			if got, _ := m.find(w); got != files[i].TrackID || isAddress(w.location) {
				t.Errorf("full %v: %q finds %q, want %s", full, w.location, got, files[i].TrackID)
			}
		}

		// Also if the songs have other tags and lengths since. A name without a folder isn't enough then.
		m = newMatcher(entries)
		for _, f := range files {
			f.Artist, f.Title, f.Duration = "Somebody", "New "+f.TrackID, f.Duration+500
			m.offer(f)
		}
		for i, w := range m.wanted {
			want := files[i].TrackID
			if !full && !strings.Contains(files[i].Path, "/") {
				want = ""
			}
			if got, _ := m.find(w); got != want {
				t.Errorf("full %v, after changes: %q finds %q, want %s", full, w.location, got, want)
			}
		}
	}
}

// A file of 16 MiB can have millions of lines.
func TestParseStopsEarly(t *testing.T) {
	if _, entries := parse(bytes.Repeat([]byte("a\n"), 200_000)); len(entries) != store.MaxPlaylistSongs+1 {
		t.Errorf("%d entries", len(entries))
	}
}

func TestDeepPath(t *testing.T) {
	place := placeOf(strings.Repeat("a/", 1_000_000) + "Hits/01.mp3")
	if len(place.names) != maxDepth || place.inFolder() != "hits/01" {
		t.Errorf("%d names, and the last are %s", len(place.names), place.inFolder())
	}
}

func FuzzParse(f *testing.F) {
	f.Add([]byte("#EXTM3U\n#EXTINF:1,a\nb.mp3\nhttp://x"))
	f.Add([]byte("\xff\xfe#\x00"))
	f.Fuzz(func(t *testing.T, data []byte) {
		_, entries := parse(data)
		m := newMatcher(entries)
		m.offer(song("1", "a/b.mp3", "x", "a", 1))
		for _, w := range m.wanted {
			if w.location == "" || strings.ContainsAny(w.location, "\r\n") {
				t.Errorf("location %q", w.location)
			}
			m.find(w)
		}
	})
}

// Imports must stay fast in libraries where every album has the same file names.
func TestMatchManyAlike(t *testing.T) {
	const albums, tracks = 1000, 10
	var library []store.SongFile
	for i := range albums * tracks {
		library = append(library, song(fmt.Sprint(i), fmt.Sprintf("Artist %d/Album %d/%02d.flac", i/tracks%50, i/tracks, i%tracks+1), "Artist", fmt.Sprint("Song ", i), 100))
	}
	name := func(path string) string { return strings.TrimPrefix(path, "Artist") }
	for what, location := range map[string]func(string) string{
		"with folders": func(path string) string { return path }, "without folders": func(path string) string { return path[strings.LastIndex(path, "/")+1:] },
		"in other folders": func(path string) string { return "Other/" + name(path) + "/x/" + path[strings.LastIndex(path, "/")+1:] },
	} {
		start := time.Now()
		var entries []entry
		for i, f := range library {
			entries = append(entries, entry{i, location(f.Path), "Artist - " + f.Title, 100})
		}
		m := newMatcher(entries)
		for _, f := range library {
			m.offer(f)
		}
		for i, w := range m.wanted {
			if got, _ := m.find(w); got != library[i].TrackID {
				t.Fatalf("%s: %q finds %q", what, w.location, got)
			}
		}
		took := time.Since(start)
		t.Logf("%s: %v", what, took)
		if took > 5*time.Second {
			t.Errorf("%s took %v", what, took)
		}
	}
}
