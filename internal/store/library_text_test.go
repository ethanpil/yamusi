package store

import (
	"slices"
	"strings"
	"testing"
)

func TestFold(t *testing.T) {
	for in, want := range map[string]string{
		"  Sigur   Rós\t":          "sigur ros",
		"Bjo\u0308rk":              "bjork", // As macOS writes it.
		"Straße Æon Øre":           "strasse aeon ore",
		"Дай Ёлка":                 "даи елка",
		"Don’t":                    "don't",
		"か\u3099":                  "が", // A Japanese mark that changes the letter.
		"a\x01b":                   "ab",
		"\u0130stanbul Ilık IĞDIR": "istanbul ilik igdir",
		"Łódź, Żółć":               "lodz, zolc",
		"Tiếng Việt Đêm":           "tieng viet dem", "Tie\u0302\u0301ng": "tieng",
		"Νύχτα ΝΎΧΤΑΣ":                         "νυχτα νυχτασ",
		"ＡＢＣ ﬁn":                               "abc fin",
		"\u1112\u1161\u11ab\u1100\u116e\u11a8": "한국",
		"❤\ufe0f 👩\u200d🚀":                     "❤ 👩🚀",
		// Hebrew: with niqqud, final letters, maqaf, gershayim, geresh, and as presentation forms.
		"\u05e9\u05b8\u05c1\u05dc\u05d5\u05b9\u05dd":        "\u05e9\u05dc\u05d5\u05de",
		"\ufb2a\u05b8\u05dc\ufb4b\u05dd":                    "\u05e9\u05dc\u05d5\u05de",
		"\u05d1\u05d9\u05ea\u05be\u05e1\u05e4\u05e8":        "\u05d1\u05d9\u05ea-\u05e1\u05e4\u05e8",
		"\u05e6\u05d4\u05f4\u05dc \u05d2\u05f3\u05d9\u05e8": "\u05e6\u05d4\"\u05dc \u05d2'\u05d9\u05e8",
		"\u05e9\u05dc\u05d5\u05dd\u200f":                    "\u05e9\u05dc\u05d5\u05de",
		// Arabic: with vowels, tatweel, and hamza.
		"\u0623\u064e\u063a\u0652\u0646\u0650\u064a\u0640\u0651\u0629": "\u0627\u063a\u0646\u064a\u0647",
		"हिन्दी": "हिन्दी",
	} {
		if got := fold(in); got != want {
			t.Errorf("fold(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCleanText(t *testing.T) {
	for in, want := range map[string]string{
		" two\r\nlines\x00 ":             "two lines",
		"\x01\x02":                       "",
		"\ufeffTitle":                    "Title",
		"\u202egnp.\u202c \u2067x\u2069": "gnp. x",
		"a  b\u3000c":                    "a  b\u3000c",
		"bad\xff":                        "bad\ufffd",
		"👩\u200d🚀":                       "👩\u200d🚀", // One picture made of two.
		"perche\u0301":                   "perch\u00e9",
		"\u200f\u200b ":                  "",
		"one\u2028two":                   "one two",
	} {
		if got := cleanText(in); got != want {
			t.Errorf("cleanText(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestWords(t *testing.T) {
	for in, want := range map[string][]string{
		"Don't Stop!":                         {"dont", "stop"},
		"真夜中の灯台 Live2":                        {"真 夜 中 の 灯 台", "live2"},
		"か\u3099ラー2nd":                        {"が ラ ー", "2nd"},
		"हिन्दी":                              {"हिन्दी"},
		"?!":                                  nil,
		"봄날의 기억":                              {"봄 날 의", "기 억"},
		"ที่รัก":                              {"ที่ รั ก"},
		"\u05e6\u05d4\"\u05dc, \u05d2'\u05d5": {"\u05e6\u05d4\u05dc", "\u05d2\u05d5"},
		`12" mix`:                             {"12", "mix"},
	} {
		if got := words(in); !slices.Equal(got, want) {
			t.Errorf("words(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSortKeyOrder(t *testing.T) {
	want := []string{"!!!", "2 Unlimited", "10cc", "1999", "A", "ABBA", "The Beatles", "L'\u00c9state", "\u00c9xito", "\u00c9z\u00e9", "Il Gatto", "\u0141\u00f3d\u017a", "Lodz 2", "Der Mond", "A Perfect Circle", "...The Who", "Zoé", "Ωκεανός", "Ёлка", "\u05d0\u05d1", "\u05de\u05dc\u05da", "\u05de\u05dc\u05db\u05d4", "\u0623\u0628", "東京", "한국", ""}
	got := slices.Clone(want)
	slices.Reverse(got)
	slices.SortFunc(got, func(a, b string) int { return strings.Compare(sortKey(a), sortKey(b)) })
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestDirectoryKeyWalksTheTree(t *testing.T) {
	rock := directoryKey("", "Rock")
	lower := directoryKey("", "rock")
	order := []string{lower, directoryKey(lower, "z"), rock, directoryKey(rock, "a"), directoryKey(directoryKey(rock, "a"), "b"), directoryKey(rock, "b"), directoryKey("", "rock 2")}
	if !slices.IsSorted(order) || lower == rock {
		t.Errorf("got %q", order)
	}
}

func TestMainArtist(t *testing.T) {
	for in, want := range map[string]string{
		"A feat. B": "A", "A (ft. B)": "A", "A Featuring B & C": "A", "Little Feat": "Little Feat", "Featuring X": "Featuring X", "Lefty": "Lefty",
	} {
		if got := mainArtist(in); got != want {
			t.Errorf("mainArtist(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSplitDisc(t *testing.T) {
	for in, want := range map[string]struct {
		title string
		disc  int
	}{
		"The Wall (Disc 2)": {"The Wall", 2}, "The Wall [cd1]": {"The Wall", 1}, "The Wall, Disk 3": {"The Wall", 3},
		"Live CD 1": {"Live CD 1", 0}, "(Disc 1)": {"(Disc 1)", 0}, "Blue": {"Blue", 0},
	} {
		if title, disc := splitDisc(in); title != want.title || disc != want.disc {
			t.Errorf("splitDisc(%q) = %q, %d", in, title, disc)
		}
	}
	for in, want := range map[string]int{"a/CD 2": 2, "Disc_01": 1, "cdrom": 0, "a": 0, "": 0} {
		if got := folderDisc(in); got != want {
			t.Errorf("folderDisc(%q) = %d, want %d", in, got, want)
		}
	}
}
