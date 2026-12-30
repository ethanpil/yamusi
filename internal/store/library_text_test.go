package store

import (
	"slices"
	"strings"
	"testing"
)

func TestFold(t *testing.T) {
	for in, want := range map[string]string{
		"  Sigur   Rós\t": "sigur ros",
		"Bjo\u0308rk":     "bjork", // As macOS writes it.
		"Straße Æon Øre":  "strasse aeon ore",
		"Дай Ёлка":        "даи елка",
		"Don’t":           "don't",
		"か\u3099":         "か\u3099", // A Japanese mark that changes the letter.
		"a\x01b":          "ab",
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
	} {
		if got := cleanText(in); got != want {
			t.Errorf("cleanText(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestWords(t *testing.T) {
	for in, want := range map[string][]string{
		"Don't Stop!":  {"dont", "stop"},
		"真夜中の灯台 Live2": {"真", "夜", "中", "の", "灯", "台", "live2"},
		"か\u3099ラー2nd": {"か\u3099", "ラ", "ー", "2nd"},
		"हिन्दी":       {"हिन्दी"},
		"?!":           nil,
	} {
		if got := words(in); !slices.Equal(got, want) {
			t.Errorf("words(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSortKeyOrder(t *testing.T) {
	want := []string{"!!!", "2 Unlimited", "10cc", "1999", "A", "ABBA", "The Beatles", "A Perfect Circle", "...The Who", "Zoé", "東京", ""}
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
