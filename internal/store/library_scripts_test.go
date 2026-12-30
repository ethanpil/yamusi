package store

import (
	"fmt"
	"strings"
	"testing"

	"golang.org/x/text/unicode/norm"
)

// scriptTitles are songs in many languages. The names are made up.
var scriptTitles = map[string]string{
	"estate":  "L'estate \u00e8 gi\u00e0 finita",
	"perche":  "Perch\u00e9 no",
	"shalom":  "\u05e9\u05c1\u05b8\u05dc\u05d5\u05b9\u05dd \u05dc\u05b7\u05d9\u05b8\u05bc\u05dd", // שָׁלוֹם לַיָּם
	"melech":  "\u05de\u05dc\u05da \u05d4\u05d7\u05d5\u05dc",                                     // מלך החול
	"idf":     "\u05e6\u05d4\"\u05dc \u05d1\u05d9\u05ea\u05be\u05e1\u05e4\u05e8",                 // צה"ל בית־ספר
	"chips":   "\u05e6'\u05d9\u05e4\u05e1",                                                       // צ'יפס
	"arabic":  "\u0623\u064e\u063a\u0652\u0646\u0650\u064a\u0651\u0629",                          // أَغْنِيّة
	"russian": "\u0401\u043b\u043a\u0430 \u0438 \u0447\u0430\u0439",                              // Ёлка и чай
	"greek":   "\u039f\u03b9 \u03bd\u03cd\u03c7\u03c4\u03b5\u03c2",                               // Οι νύχτες
	"turkish": "\u0130\u011fde I\u015f\u0131\u011f\u0131",                                        // İğde Işığı
	"german":  "Der Stra\u00dfengru\u00df",                                                       // Der Straßengruß
	"polish":  "\u017b\u00f3\u0142ta \u0141\u00f3dka",                                            // Żółta Łódka
	"nordic":  "Gr\u00f8nne \u00d8yne",                                                           // Grønne Øyne
	"viet":    "\u0110\u00eam tr\u00ean \u0111\u01b0\u1eddng ph\u1ed1",                           // Đêm trên đường phố
	"kana":    "\u771f\u591c\u4e2d\u306e\u30ac\u30e9\u30b9",                                      // 真夜中のガラス
	"chinese": "\u5c71\u4e0a\u7684\u5c0f\u8239",                                                  // 山上的小船
	"korean":  "\ubd04\ub0a0\uc758\uc815\uac70\uc7a5",                                            // 봄날의정거장
	"thai":    "\u0e17\u0e35\u0e48\u0e23\u0e31\u0e01\u0e02\u0e2d\u0e07\u0e17\u0e30\u0e40\u0e25",  // ที่รักของทะเล
	"hindi":   "\u0928\u0940\u0932\u0940 \u0928\u0926\u0940",                                     // नीली नदी
	"wide":    "\uff28\uff25\uff2c\uff2c\uff2f \ufb01n",                                          // ＨＥＬＬＯ ﬁn
	"syntax":  `NOT "x" OR (y*) NEAR title:z -a ^b {c} + AND`,
	"signs":   "!!!",
	"rocket":  "\U0001f680\U0001f680",
}

func openScripts(t *testing.T) (*library, map[string]string) {
	t.Helper()
	l := openLibrary(t)
	names := map[string]string{} // By title, as shown.
	for name, title := range scriptTitles {
		l.save(file(name+"/1", "Somebody", "Album", title, 1))
		names[norm.NFC.String(title)] = name
	}
	return l, names
}

func TestSearchInManyScripts(t *testing.T) {
	l, names := openScripts(t)
	for name, queries := range map[string][]string{
		"estate":  {"estate", "l'estate", "l\u2019estate", "LESTATE", "est", "gia finita", "gia'", "e gia", "l'est"},
		"perche":  {"perche", "perch\u00e9", "PERCH\u00c9", "perche\u0301", "perche'", "perch\u00e8 no", "perch"},
		"shalom":  {"\u05e9\u05dc\u05d5\u05dd", "\u05e9\u05dc\u05d5\u05de", "\u05e9\u05dc", "\u05e9\u05c1\u05b8\u05dc\u05d5\u05b9\u05dd", "\u05dc\u05d9\u05dd", "\ufb2a\u05b8\u05dc\u05d5\u05dd"},
		"melech":  {"\u05de\u05dc\u05db", "\u05de\u05dc\u05da", "\u05de\u05dc", "\u05d4\u05d7\u05d5\u05dc", "\u200f\u05de\u05dc\u05da\u200f"},
		"idf":     {"\u05e6\u05d4\"\u05dc", "\u05e6\u05d4\u05f4\u05dc", "\u05e6\u05d4\u05dc", "\u05e6\u05d4\u201d\u05dc", "\u05e6\u05d4''\u05dc", "\u05e6\u05d4\"", "\u05d1\u05d9\u05ea \u05e1\u05e4\u05e8", "\u05d1\u05d9\u05ea-\u05e1\u05e4\u05e8", "\u05e1\u05e4\u05e8"},
		"chips":   {"\u05e6'\u05d9\u05e4\u05e1", "\u05e6\u05f3\u05d9\u05e4\u05e1", "\u05e6\u05d9\u05e4\u05e1"},
		"arabic":  {"\u0623\u063a\u0646\u064a\u0629", "\u0627\u063a\u0646\u064a\u0647", "\u0627\u063a\u0646\u064a"},
		"russian": {"\u0451\u043b\u043a\u0430", "\u0435\u043b\u043a\u0430", "\u0427\u0410\u0419", "\u0447\u0430"},
		"greek":   {"\u03bd\u03c5\u03c7\u03c4\u03b5\u03c2", "\u039d\u03a5\u03a7\u03a4\u0395\u03a3", "\u03bd\u03cd\u03c7"},
		"turkish": {"i\u011fde", "igde", "I\u011eDE", "\u0131\u015f\u0131\u011f\u0131", "isigi", "ISIGI"},
		"german":  {"stra\u00dfengru\u00df", "strassengruss", "STRASSE", "der strass"},
		"polish":  {"zolta lodka", "\u017c\u00f3\u0142ta", "lodk", "\u0141\u00d3DKA"},
		"nordic":  {"gronne oyne", "gr\u00f8nne", "\u00d8YNE", "oyn"},
		"viet":    {"dem tren", "\u0111\u01b0\u1eddng", "duong pho", norm.NFD.String("\u0111\u01b0\u1eddng ph\u1ed1")},
		"kana":    {"\u591c\u4e2d", "\u30ac\u30e9\u30b9", "\u30ab\u3099\u30e9", "\u771f", "\uff76\uff9e\uff97\uff7d", "\u591c\u4e2d\u306e\u30ac"},
		"chinese": {"\u5c0f\u8239", "\u5c71\u4e0a", "\u4e0a\u7684\u5c0f"},
		"korean":  {"\uc815\uac70\uc7a5", "\ubd04", norm.NFD.String("\ub0a0\uc758")},
		"thai":    {"\u0e17\u0e30\u0e40\u0e25", "\u0e23\u0e31\u0e01", "\u0e17\u0e35\u0e48"},
		"hindi":   {"\u0928\u0926\u0940", "\u0928\u0940\u0932"},
		"wide":    {"hello", "fin", "\uff28\uff25"},
		"syntax":  {`"x"`, `NOT "x" OR (y*)`, "near", "title:z", `y*`, "^b", "{c}", "-a"},
		"signs":   {"!!!", "!"},
		"rocket":  {"\U0001f680"},
	} {
		for _, text := range queries {
			found, err := l.SearchLibrary(t.Context(), text, 20)
			must(t, err)
			var got []string
			for _, track := range found.Tracks {
				got = append(got, names[track.Title])
			}
			if len(got) == 0 || got[0] != name {
				t.Errorf("%q (%+q) finds %q, want %s first", text, text, got, name)
			}
		}
	}
	for _, text := range []string{
		"\u4e2d\u591c", "\u8239\u5c0f", "\uac70\uc815", // Characters in another order aren't the same word.
		`"`, `*`, "'", "\u05f4", "\u200f", " ", "zzz",
	} {
		found, err := l.SearchLibrary(t.Context(), text, 20)
		must(t, err)
		if len(found.Tracks) > 0 {
			t.Errorf("%q finds %q", text, found.Tracks[0].Title)
		}
	}
}

func TestOrderOfScripts(t *testing.T) {
	l, _ := openScripts(t)
	page, err := l.Tracks(t.Context(), SortTitle, Range{Limit: 100})
	must(t, err)
	letters, err := l.Letters(t.Context(), ListTracks, SortTitle)
	must(t, err)
	var got strings.Builder
	for _, letter := range letters {
		fmt.Fprintf(&got, "%s%d ", letter.Letter, letter.Offset)
	}
	want := "#0 "
	for i, name := range []string{
		"signs", "rocket", "viet", "estate", "nordic", "wide", "turkish", "syntax", "perche", "german", "polish",
		"greek", "russian", "melech", "chips", "idf", "shalom", "arabic", "hindi", "thai", "chinese", "kana", "korean",
	} {
		if title := norm.NFC.String(scriptTitles[name]); page.Items[i].Title != title {
			t.Errorf("song %d is %q, want %q", i, page.Items[i].Title, title)
		}
		if letter := map[string]string{
			"viet": "D", "estate": "E", "nordic": "G", "wide": "H", "turkish": "I", "syntax": "N", "perche": "P", "german": "S",
			"polish": "Z", "greek": "\u039f", "russian": "\u0415", "melech": "\u05de", "chips": "\u05e6", "shalom": "\u05e9",
			"arabic": "\u0627", "hindi": "\u0905", "thai": "\u0e01", "chinese": "\u6f22", "korean": "\ubc14",
		}[name]; letter != "" {
			want += fmt.Sprint(letter, i, " ")
		}
	}
	equal(t, "letters", got.String(), want)
}
