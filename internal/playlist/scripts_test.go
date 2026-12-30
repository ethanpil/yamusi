package playlist

import (
	"encoding/binary"
	"testing"
	"unicode/utf16"

	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/unicode/norm"

	"github.com/ethanpil/yamusi/internal/store"
)

// These are made-up songs in several scripts. The last ones have names in old encodings, and odd characters.
var foreignSongs = []store.SongFile{
	song("hebrew", "\u05e0\u05d5\u05e2\u05d4 \u05d1\u05e8\u05e7\u05ea/\u05de\u05db\u05ea\u05d1 \u05de\u05d4\u05d9\u05dd/01 \u05d2\u05dc\u05d9\u05dd.mp3",
		"\u05e0\u05d5\u05e2\u05d4 \u05d1\u05e8\u05e7\u05ea", "\u05d2\u05dc\u05d9\u05dd", 200),
	song("italian", "Caff\u00e8 Lunare/Citt\u00e0 d'acqua/02 Perch\u00e9 no.flac", "Caff\u00e8 Lunare", "Perch\u00e9 no", 180),
	song("russian", "\u0422\u0438\u0445\u0438\u0439 \u0414\u0432\u043e\u0440/\u0401\u043b\u043a\u0438/03 \u0421\u043d\u0435\u0433.mp3", "\u0422\u0438\u0445\u0438\u0439 \u0414\u0432\u043e\u0440", "\u0421\u043d\u0435\u0433", 160),
	song("japanese", "\u591c\u306e\u8239/\u6e7e/04 \u30ac\u30e9\u30b9.flac", "\u591c\u306e\u8239", "\u30ac\u30e9\u30b9", 140),
	song("old-hebrew", "Disk/\xf9\xec\xe5\xed \xf2\xec\xe9\xeb\xed/citt\xe0.mp3", "", "citt\u00e0", 120),
	song("odd", "Odd\\Folder/a\nb \x01 %41 #1 \u202eabc\u200f \u05f4x\u05f4.mp3", "", "odd", 110),
	song("composed", "Twins/Caff\u00e8.mp3", "", "Caff\u00e8", 100), // Two files on a disk that tells them apart.
	song("apart", "Twins/Caffe\u0300.mp3", "", "Caff\u00e8", 100),
	song("hash", "#1/ #2 .mp3", "", "hash", 105),
}

func imported(t *testing.T, data []byte) []string {
	t.Helper()
	_, entries := parse(data)
	if !isText(entries) {
		t.Fatal("refused")
	}
	m := newMatcher(entries)
	for _, f := range foreignSongs {
		m.offer(f)
	}
	var found []string
	for _, w := range m.wanted {
		id, _ := m.find(w)
		found = append(found, id)
	}
	return found
}

func TestExportsComeBack(t *testing.T) {
	for _, full := range []bool{false, true} {
		data := format("\u05d4\u05e8\u05e9\u05d9\u05de\u05d4 \u05e9\u05dc\u05d9", foreignSongs, full)
		if name, _ := parse(data); name != "\u05d4\u05e8\u05e9\u05d9\u05de\u05d4 \u05e9\u05dc\u05d9" {
			t.Errorf("got the name %q", name)
		}
		got := imported(t, data)
		for i, f := range foreignSongs {
			if got[i] != f.TrackID {
				t.Errorf("full %v: %q became %q, want %q", full, f.Path, got[i], f.TrackID)
			}
		}
	}
}

func TestPlaylistsOfOtherPrograms(t *testing.T) {
	lines := func(f store.SongFile) string {
		return "#EXTM3U\r\n#EXTINF:9999," + f.Artist + " - " + f.Title + "\r\nD:\\Music\\" + f.Path + "\r\n"
	}
	utf16File := func(order binary.AppendByteOrder, text string) (data []byte) {
		for _, unit := range utf16.Encode([]rune(text)) {
			data = order.AppendUint16(data, unit)
		}
		return data
	}
	hebrew, italian, russian, japanese := foreignSongs[0], foreignSongs[1], foreignSongs[2], foreignSongs[3]
	for name, c := range map[string]struct {
		data []byte
		want string
	}{
		"UTF-8, apart":               {[]byte(norm.NFD.String(lines(japanese))), "japanese"},
		"UTF-8 with a mark":          {[]byte("\ufeff" + lines(hebrew)), "hebrew"},
		"UTF-16 with a mark":         {utf16File(binary.LittleEndian, "\ufeff"+lines(hebrew)), "hebrew"},
		"UTF-16 without a mark":      {utf16File(binary.LittleEndian, lines(japanese)), "japanese"},
		"UTF-16 of an old Mac":       {utf16File(binary.BigEndian, lines(italian)), "italian"},
		"Hebrew Windows":             {encoded(t, charmap.Windows1255, lines(hebrew)), "hebrew"},
		"Russian Windows":            {encoded(t, charmap.Windows1251, lines(russian)), "russian"},
		"Western Windows":            {encoded(t, charmap.Windows1252, lines(italian)), "italian"},
		"address in an old encoding": {[]byte("file:///D:/%F0%E5%F2%E4%20%E1%F8%F7%FA/%EE%EB%FA%E1%20%EE%E4%E9%ED/01%20%E2%EC%E9%ED.mp3"), "hebrew"},
	} {
		if got := imported(t, c.data); len(got) != 1 || got[0] != c.want {
			t.Errorf("%s: got %q, want %s", name, got, c.want)
		}
	}
}

func encoded(t *testing.T, encoding *charmap.Charmap, text string) []byte {
	t.Helper()
	data, err := encoding.NewEncoder().Bytes([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return data
}
