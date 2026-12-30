package charset

import (
	"slices"
	"testing"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"
)

const (
	shalom = "\u05e9\u05dc\u05d5\u05dd \u05e2\u05dc\u05d9\u05db\u05dd"                              // שלום עליכם
	idf    = "\u05e6\u05d4\"\u05dc \u05d5\u05ea\u05e0\"\u05da \u05d5\u05d0\u05de\u05e0\u05d5\u05ea" // צה"ל ותנ"ך ואמנות
	night  = "\u0422\u0438\u0445\u0430\u044f \u043d\u043e\u0447\u044c"                              // Тихая ночь
	lower  = "\u043f\u043e\u0434 \u0434\u043e\u0436\u0434\u0451\u043c"                              // под дождём
)

// misread returns text as it looks in tags that say Latin-1.
func misread(t *testing.T, encoding *charmap.Charmap, text string) string {
	t.Helper()
	raw, err := encoding.NewEncoder().String(text)
	if err != nil {
		t.Fatal(err)
	}
	return latin1(raw)
}

func latin1(raw string) string {
	runes := make([]rune, len(raw))
	for i := range len(raw) {
		runes[i] = rune(raw[i])
	}
	return string(runes)
}

func TestDecode(t *testing.T) {
	for _, text := range []struct {
		encoding *charmap.Charmap
		want     string
	}{
		{charmap.Windows1255, shalom},
		{charmap.Windows1255, idf},
		{charmap.Windows1255, "02 - " + shalom + " (live).mp3"},
		{charmap.Windows1255, "\u05e9\u05b8\u05c1\u05dc\u05d5\u05b9\u05dd \u05e2\u05d5\u05dc\u05dd"}, // With niqqud.
		{charmap.Windows1251, night},
		{charmap.Windows1251, lower},
		{charmap.Windows1251, "\u0407\u0436\u0430\u043a \u0456 \u0454\u043d\u043e\u0442"}, // Їжак і єнот
		{charmap.Windows1252, "Perch\u00e9 cos\u00ec, citt\u00e0"},
		{charmap.Windows1252, "\u201cD\u00e9j\u00e0 vu\u201d \u2013 \u00c7a va"},
	} {
		raw, err := text.encoding.NewEncoder().String(text.want)
		if err != nil {
			t.Fatal(err)
		}
		if got := Decode(raw); got != text.want {
			t.Errorf("Decode(%q) = %q, want %q", raw, got, text.want)
		}
		if got := Decode(text.want); got != text.want {
			t.Errorf("Decode changed %q to %q", text.want, got)
		}
	}
	if got := Decode("\x81\xff"); got != "\u0081\u00ff" {
		t.Errorf("got %q", got)
	}
}

// repairSong repairs the texts of a song that is alone in its directory.
func repairSong(texts ...*string) {
	song := make([]string, len(texts))
	for i, text := range texts {
		song[i] = RepairText(*text)
	}
	Repair([][]string{song})
	for i, text := range texts {
		*text = song[i]
	}
}

func TestRepair(t *testing.T) {
	for _, want := range [][3]string{
		{shalom, "\u05e9\u05dc", idf}, // The word in the middle is too short on its own.
		{shalom, "Caff\u00e8 Nero", "\u00c0 la carte"},
	} {
		got := want
		for i, text := range want {
			if raw, err := charmap.Windows1255.NewEncoder().String(text); err == nil {
				got[i] = latin1(raw)
			}
		}
		if repairSong(&got[0], &got[1], &got[2]); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	title, artist := misread(t, charmap.Windows1251, night), misread(t, charmap.Windows1251, "\u041a\u0438\u0442") // Кит
	if repairSong(&title, &artist); title != night || artist != "\u041a\u0438\u0442" {
		t.Errorf("got %q by %q", title, artist)
	}
	// Alone, the first word looks like Hebrew. The second can only be Russian.
	storm := "\u0448\u0442\u043e\u0440\u043c" // шторм
	title, artist = misread(t, charmap.Windows1251, storm), misread(t, charmap.Windows1251, night)
	if repairSong(&title, &artist); title != storm || artist != night {
		t.Errorf("got %q by %q", title, artist)
	}
	for _, want := range []string{
		"\u00c8", "citt\u00e0", "La citt\u00e0 \u00e8 qui", "perch\u00e9", shalom, "\u201cS\u00ec\u201d", "\u00c0", "\u6771\u4eac",
		"K\u00d6LN", "ESPA\u00d1A", "\u015awiat", "Mod\u00e8 \U0001f384", "Don\u2019t", "\u0e44\u0e17\u0e22", "\u05d0\u05d1", "Vi\u1ec7t", "\u0645\u0635\u0631", "\u00a9 1999",
	} {
		got := latin1(want)
		if repairSong(&got); got != want {
			t.Errorf("UTF-8 read as Latin-1: got %q, want %q", got, want)
		}
	}
}

func TestRepairOfDetails(t *testing.T) {
	for text, want := range map[string]string{
		"Pi\u00c3\u00b9 di l\u00c3":          "Pi\u00f9 di l\u00e0", // The end was trimmed.
		"Don\u0092t \u0096 CAF\u00c9\u0092S": "Don\u2019t \u2013 CAF\u00c9\u2019S",
		"\u0081":                             "\u0081",
	} {
		got := text
		if repairSong(&got); got != want {
			t.Errorf("%q became %q, want %q", text, got, want)
		}
	}
}

// In small letters, Russian uses the same bytes as Hebrew.
func TestHebrewOrRussian(t *testing.T) {
	for _, want := range []string{
		"\u0437\u043e\u043b\u043e\u0442\u043e\u0439", "\u0442\u0435\u043b\u0435\u0448\u043e\u0443", "\u0432\u0441\u043b\u0435\u0434\u0441\u0442\u0432\u0438\u0435", // золотой, телешоу, вследствие
		"\u0441\u0432\u043e\u0431\u043e\u0434\u0430", "\u0432\u0430\u043b\u0435\u0440\u0438\u0442", // свобода, валерит
		"\u05e9\u05dc\u05d5\u05dd \u05e2\u05d5\u05dc\u05dd",                                                              // שלום עולם
		"\u05e9\u05dc\u05d5\u05dd", "\u05d9\u05e8\u05d5\u05e9\u05dc\u05d9\u05dd", "\u05ea\u05e4\u05d5\u05d7\u05d9\u05dd", // שלום, ירושלים, תפוחים
		"\u05e9\u05d9\u05e8\u05d9\u05dd", "\u05d7\u05dc\u05d5\u05de\u05d5\u05ea", // שירים, חלומות
	} {
		encoding := charmap.Windows1255
		if want[0] < 0xd4 {
			encoding = charmap.Windows1251
		}
		got := misread(t, encoding, want)
		raw, _ := bytesOf(got)
		if repairSong(&got); got != want {
			t.Errorf("Repair gave %q, want %q", got, want)
		}
		if name := Decode(raw); name != want {
			t.Errorf("Decode gave %q, want %q", name, want)
		}
	}
}

// Text that is right must never change, however unusual it is.
func TestRepairKeepsWesternText(t *testing.T) {
	for _, text := range []string{
		"Perch\u00e9 \u00e8 cos\u00ec? Virt\u00f9, citt\u00e0, per\u00f2", "\u00c8 gi\u00e0 l\u00ec", "\u00e0\u00e8\u00ec\u00f2\u00f9", "\u00c0\u00c8\u00c9\u00cc\u00d2\u00d9",
		"\u00c0 l\u2019\u00e9t\u00e9, o\u00f9 \u00e7a", "D\u00e9j\u00e0 cr\u00e9\u00e9e", "\u00c9T\u00c9 \u00c0 N\u00ceMES", "NO\u00cbL \u00c0 L\u00c0-BAS",
		"\u00c6\u00d8\u00c5", "\u00e5\u00e4\u00f6", "\u00c4\u00d6\u00dc\u00df", "\u00f6\u00f6 \u00e4\u00e4res", "\u00d3\u00fe\u00fd\u00f0", "\u00c1 \u00e1 \u00fe\u00fa \u00f3",
		"MANH\u00c3\u00a0", "ROS\u00c9\u00ae", "LIBERT\u00c9\u00a0!", "\u00ab\u00a0\u00c0 bient\u00f4t\u00a0\u00bb", "\u00bfQu\u00e9? \u00a1Ol\u00e9!", "S\u00e3o Jo\u00e3o, a\u00e7\u00e3o",
		// Letters before a sign that together are valid UTF-8.
		"CAF\u00c9\u2019S", "PERCH\u00c9\u2026", "Spa\u00df\u2026", "\u00bbViel Spa\u00df\u00ab", "REN\u00c9\u2122", "\u00c9\u2026 \u00c9\u2026", "MANH\u00c3\u2026",
		"Cos'\u00e8\u2026\u00bb", "perch\u00e9\u2026\u201d", "PI\u00d9\u2026", "COS\u00cc\u2026", "\u017d\u00cd\u017dALA", "ROS\u00c9\u00ae CAF\u00c9\u00ae", "IRM\u00c3\u2019S",
		"SM\u00c5\u2026", "\u00e9\u00e8\u00e7\u00e0\u00f9", "\u00f9\u00f2\u00ec\u00e8\u00e0", "5 \u00d7 5 \u00f7 5", "Mot\u00f6rhead \u00b7 \u00b120\u00b0", "\u00dfberg\u00e4nge", "\u00dd\u00f0\u00f1",
	} {
		got := text
		if repairSong(&got); got != text {
			t.Errorf("Repair damaged %q: %q", text, got)
		}
		raw, ok := bytesOf(text)
		if ok && !utf8.ValidString(raw) && Decode(raw) != text {
			t.Errorf("Decode(%q) = %q, want %q", raw, Decode(raw), text)
		}
	}
}

// The texts of a directory are judged together, in any order.
func TestRepairOfDirectory(t *testing.T) {
	hebrew := func(text string) string { return misread(t, charmap.Windows1255, text) }
	const (
		artist = "\u05e0\u05d5\u05d9" // נוי, which is too short on its own.
		short  = "\u05d2\u05e9"       // גש
		where  = "\u043f\u043e\u0434" // под, which has the same bytes as נמג.
	)
	for name, c := range map[string]struct{ songs, want [][]string }{
		"a song that is clear": {
			[][]string{{"One", hebrew(artist)}, {hebrew(shalom), hebrew(artist)}, {hebrew(short), hebrew(artist)}, {"Two", "Perch\u00e9 \u00c8"}},
			[][]string{{"One", artist}, {shalom, artist}, {short, artist}, {"Two", "Perch\u00e9 \u00c8"}},
		},
		"a guest beside the artist": {
			[][]string{{"One", hebrew(artist) + " feat. " + hebrew(short)}, {hebrew(shalom), hebrew(artist)}, {"Two", hebrew(short)}},
			[][]string{{"One", artist + " feat. " + short}, {shalom, artist}, {"Two", short}},
		},
		"a song that is right": {
			[][]string{{"One", hebrew(artist)}, {"Two", artist}, {hebrew(short), hebrew(artist)}},
			[][]string{{"One", artist}, {"Two", artist}, {short, artist}},
		},
		"nothing that is clear": {
			[][]string{{"One", hebrew(artist)}, {"Two", hebrew(artist)}},
			[][]string{{"One", hebrew(artist)}, {"Two", hebrew(artist)}},
		},
		"songs that have nothing to do with it": {
			[][]string{{hebrew(shalom)}, {misread(t, charmap.Windows1251, night)}, {"\u00f6\u00f6"}, {"\u00d3\u00fe\u00fd\u00f0"}, {"\u00deo \u00fe\u00fd\u00f0"}},
			[][]string{{shalom}, {night}, {"\u00f6\u00f6"}, {"\u00d3\u00fe\u00fd\u00f0"}, {"\u00deo \u00fe\u00fd\u00f0"}},
		},
		"Icelandic, with a title that looks like Russian": {
			[][]string{{"\u00d3\u00fe\u00fd\u00f0 \u00c6 \u00e1", "\u00c1\u00f0"}, {"\u00dea\u00f0 b\u00fd\u00f0", "\u00c1\u00f0"}, {"\u00c1 m\u00f3ti", "\u00c1\u00f0"}},
			[][]string{{"\u00d3\u00fe\u00fd\u00f0 \u00c6 \u00e1", "\u00c1\u00f0"}, {"\u00dea\u00f0 b\u00fd\u00f0", "\u00c1\u00f0"}, {"\u00c1 m\u00f3ti", "\u00c1\u00f0"}},
		},
		"Russian": {
			[][]string{{misread(t, charmap.Windows1251, where), "a"}, {misread(t, charmap.Windows1251, where), misread(t, charmap.Windows1251, night)}},
			[][]string{{where, "a"}, {where, night}},
		},
	} {
		for turn := range len(c.songs) {
			for _, backward := range []bool{false, true} {
				songs, want := make([][]string, 0, len(c.songs)), make([][]string, 0, len(c.songs))
				for i := range c.songs {
					i = (i + turn) % len(c.songs)
					songs, want = append(songs, slices.Clone(c.songs[i])), append(want, c.want[i])
				}
				if backward {
					slices.Reverse(songs)
					slices.Reverse(want)
				}
				if Repair(songs); !slices.EqualFunc(songs, want, slices.Equal) {
					t.Errorf("%s: got %q, want %q", name, songs, want)
				}
			}
		}
	}
}
