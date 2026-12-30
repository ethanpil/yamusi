package tags

import (
	"bytes"
	"encoding/binary"
	"image/color"
	"log/slog"
	"path/filepath"
	"slices"
	"testing"
	"unicode/utf16"

	"golang.org/x/text/encoding/charmap"

	"github.com/ethanpil/yamusi/internal/charset"
	"github.com/ethanpil/yamusi/internal/library/audiotest"
)

const (
	hebrewTitle  = "\u05de\u05db\u05ea\u05d1 \u05de\u05d4\u05d9\u05dd"              // מכתב מהים
	hebrewArtist = "\u05e0\u05d5\u05e2\u05d4 \u05d1\u05e8\u05e7\u05ea"              // נועה ברקת
	russianTitle = "\u0414\u043e\u0436\u0434\u044c \u0438 \u043d\u043e\u0447\u044c" // Дождь и ночь
)

// mp3 returns a silent MP3 with an ID3v2.3 tag in front and an ID3v1 tag at the end, if they aren't nil.
func mp3(v2, v1 []byte) []byte {
	var b bytes.Buffer
	if v2 != nil {
		b.WriteString("ID3\x03\x00\x00")
		n := len(v2)
		b.Write([]byte{byte(n >> 21 & 0x7f), byte(n >> 14 & 0x7f), byte(n >> 7 & 0x7f), byte(n & 0x7f)})
		b.Write(v2)
	}
	for range 40 {
		b.Write([]byte{0xff, 0xfb, 0x90, 0x00})
		b.Write(make([]byte, 413))
	}
	b.Write(v1)
	return b.Bytes()
}

// frame is a text of an ID3v2.3 tag: 0 says Latin-1, and 1 UTF-16.
func frame(id string, encoding byte, text []byte) []byte {
	var b bytes.Buffer
	b.WriteString(id)
	_ = binary.Write(&b, binary.BigEndian, uint32(len(text)+1)) //nolint:gosec // Short texts.
	b.Write([]byte{0, 0, encoding})
	b.Write(text)
	return b.Bytes()
}

func id3v1(title, artist, album string) []byte {
	tag := make([]byte, 128)
	copy(tag, "TAG")
	copy(tag[3:33], title)
	copy(tag[33:63], artist)
	copy(tag[63:93], album)
	return tag
}

func utf16Bytes(order binary.ByteOrder, mark bool, text string) []byte {
	units := utf16.Encode([]rune(text))
	if mark {
		units = append([]uint16{0xfeff}, units...)
	}
	out := make([]byte, 0, len(units)*2)
	for _, unit := range units {
		pair := make([]byte, 2)
		order.PutUint16(pair, unit)
		out = append(out, pair...)
	}
	return out
}

func TestEncodingsOfTags(t *testing.T) {
	in := func(encoding *charmap.Charmap, text string) string {
		raw, err := encoding.NewEncoder().String(text)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	hebrew, russian, western := charmap.Windows1255, charmap.Windows1251, charmap.Windows1252
	for name, c := range map[string]struct {
		file                 []byte
		title, artist, album string
	}{
		"Hebrew in ID3v1": {
			mp3(nil, id3v1(in(hebrew, hebrewTitle), in(hebrew, hebrewArtist), "Live")), hebrewTitle, hebrewArtist, "Live",
		},
		"Hebrew that says it is Latin-1": {
			mp3(append(frame("TIT2", 0, []byte(in(hebrew, hebrewTitle))), frame("TPE1", 0, []byte(in(hebrew, hebrewArtist)))...), nil),
			hebrewTitle, hebrewArtist, "",
		},
		"Russian in ID3v1": {mp3(nil, id3v1(in(russian, russianTitle), "", "")), russianTitle, "", ""},
		"UTF-8 that says it is Latin-1": {
			mp3(append(frame("TIT2", 0, []byte(hebrewTitle)), frame("TPE1", 0, []byte("Citt\u00e0 Alta"))...), nil), hebrewTitle, "Citt\u00e0 Alta", "",
		},
		"Italian in Latin-1": {
			mp3(append(frame("TIT2", 0, []byte(in(western, "Perch\u00e9 \u00e8 cos\u00ec"))), frame("TALB", 0, []byte(in(western, "\u00c8 gi\u00e0 l\u00ec")))...),
				id3v1("x", "y", "z")), "Perch\u00e9 \u00e8 cos\u00ec", "", "\u00c8 gi\u00e0 l\u00ec",
		},
		"UTF-16, Intel": {mp3(frame("TIT2", 1, utf16Bytes(binary.LittleEndian, true, hebrewTitle)), nil), hebrewTitle, "", ""},
		"UTF-16, Motorola": {
			mp3(frame("TIT2", 1, utf16Bytes(binary.BigEndian, true, "\u6d77\U0001f30a")), nil), "\u6d77\U0001f30a", "", "",
		},
		"UTF-16 of ID3v2.4, which has no mark": {
			bytes.Replace(mp3(frame("TIT2", 2, utf16Bytes(binary.BigEndian, false, hebrewTitle)), nil), []byte("ID3\x03"), []byte("ID3\x04"), 1), hebrewTitle, "", "",
		},
		// TagLib can't read that, so the song gets the name of its file.
		"UTF-16 that lacks its mark": {mp3(frame("TIT2", 1, utf16Bytes(binary.LittleEndian, false, hebrewTitle)), nil), "", "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "a.mp3")
			audiotest.File(t, path, c.file)
			got, err := NewReader("no-ffprobe", slog.New(slog.DiscardHandler)).Read(t.Context(), path)
			if err != nil {
				t.Fatal(err)
			}
			texts := []string{got.Title, got.Artist, got.Album}
			charset.Repair([][]string{texts}) // As the store does.
			if want := []string{c.title, c.artist, c.album}; !slices.Equal(texts, want) {
				t.Errorf("got %q, want %q", texts, want)
			}
		})
	}
}

// Old disks have names in other encodings. TagLib refuses those paths.
func TestNamesThatAreNotUTF8(t *testing.T) {
	path := filepath.Join(t.TempDir(), "citt\xe0", "\xf9\xec\xe5\xed.wav")
	if err := audiotest.TryFile(path, audiotest.WAV(800)); err != nil {
		t.Skip("this file system only has UTF-8:", err)
	}
	plain := filepath.Join(t.TempDir(), "a.wav")
	audiotest.Song(t, plain, map[string]string{"TITLE": hebrewTitle})
	audiotest.Embed(t, plain, audiotest.JPEG(t, 8, 8, color.White))
	audiotest.Copy(t, plain, path)
	r := NewReader("no-ffprobe", slog.New(slog.DiscardHandler))
	info, err := r.Read(t.Context(), path)
	if err != nil || info.Title != hebrewTitle || !info.HasArt {
		t.Errorf("got %+v, %v", info, err)
	}
	if picture, err := r.Picture(t.Context(), path); err != nil || len(picture) == 0 {
		t.Errorf("got %d bytes, %v", len(picture), err)
	}
}
