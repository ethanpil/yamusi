package store

import (
	"cmp"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/ethanpil/yamusi/internal/charset"
)

// lookAlikes maps lowercase letters and signs to what people type for them, where Unicode doesn't take
// them apart. It takes apart "é" and wide letters, for example.
var lookAlikes = lookAlikeTable([][2]string{
	{"ae", "æ"}, {"oe", "œ"}, {"ss", "ß"}, {"th", "þ"},
	{"d", "đð"}, {"h", "ħ"}, {"i", "ı"}, {"k", "ĸ"}, {"l", "ł"}, {"n", "ŋ"}, {"o", "ø"}, {"t", "ŧ"},
	{"σ", "ς"},
	{"г", "ґ"},
	// Final forms of Hebrew letters, and those that Yiddish writes together.
	{"\u05db", "\u05da"}, {"\u05de", "\u05dd"}, {"\u05e0", "\u05df"}, {"\u05e4", "\u05e3"}, {"\u05e6", "\u05e5"},
	{"\u05d5\u05d5", "\u05f0"}, {"\u05d5\u05d9", "\u05f1"}, {"\u05d9\u05d9", "\u05f2"},
	// Arabic letters that keyboards and habits mix up: alef, ta marbuta, and Persian yeh and kaf.
	{"\u0627", "\u0671"}, {"\u0647", "\u0629"}, {"\u064a", "\u0649\u06cc"}, {"\u0643", "\u06a9"},
	// Quotes, also geresh and gershayim, and hyphens, also maqaf.
	{"'", "‘’‛ʼʻ´`′\u05f3"},
	{`"`, "“”„‟\u05f4"},
	{"-", "‐‑‒–—―−\u05be"},
})

// last sorts after every name, for songs without an artist or album.
const last = "\U0010FFFF"

// Separators inside sort keys. They sort before everything that a folded text can contain, so that
// "Rock" and all it holds come before "Rock 2".
const (
	sepPart = "\x01"
	// sepTwin tells apart directories whose names differ only in case or accents.
	sepTwin = "\x02"
)

var (
	guestArtist = regexp.MustCompile(`(?i)\s+[(\[]?(?:feat\.?|ft\.?|featuring)\s+\S.*$`)
	// discTitle finds the disc in album titles such as "The Wall (Disc 2)" and "The Wall, CD 2".
	discTitle = regexp.MustCompile(`(?i)\s*(?:[(\[](?:disc|disk|cd)\s*(\d{1,2})[)\]]|,\s*(?:disc|disk|cd)\s*(\d{1,2}))\s*$`)
	// discFolder matches directories that hold one disc of an album.
	discFolder = regexp.MustCompile(`(?i)^(?:disc|disk|cd)[\s_.-]*(\d{1,2})$`)
)

func lookAlikeTable(rows [][2]string) map[rune]string {
	table := make(map[rune]string)
	for _, row := range rows {
		for _, r := range row[1] {
			table[r] = row[0]
		}
	}
	return table
}

// cleanText makes text from a tag or file name safe to show in one line. Line breaks and other
// control characters become a space. Characters that change the writing direction go away, because
// one without its counterpart turns around what the page shows after it. The browser finds the
// direction of Arabic and Hebrew without them. The byte order mark is what some taggers leave at
// the start. Accents become part of their letters, because macOS and some programs write them apart.
// Text that would show nothing is empty.
func cleanText(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	gap, visible, before := false, false, ' '
	for _, r := range strings.ToValidUTF8(s, "\uFFFD") {
		switch {
		case unicode.In(r, unicode.Cc, unicode.Zl, unicode.Zp):
			gap = true
			continue
		case r >= 0x202a && r <= 0x202e, r >= 0x2066 && r <= 0x2069, r == 0xfeff:
			continue
		}
		if gap && before != ' ' && r != ' ' {
			b.WriteByte(' ')
		}
		gap, before = false, r
		visible = visible || !unicode.IsSpace(r) && !unicode.Is(unicode.Cf, r)
		b.WriteRune(r)
	}
	if !visible {
		return ""
	}
	return strings.TrimSpace(norm.NFC.String(b.String()))
}

// ReadableName returns the name of a file or directory to show. Names on old disks can be in another
// encoding, and there is always something to show.
func ReadableName(name string) string {
	return cmp.Or(cleanText(charset.Decode(name)), "?")
}

// ReadablePath returns the path of a directory to show. Only names that aren't UTF-8 change.
func ReadablePath(path string) string {
	if utf8.ValidString(path) {
		return path
	}
	names := strings.Split(path, string(filepath.Separator))
	for i, name := range names {
		if !utf8.ValidString(name) {
			names[i] = ReadableName(name)
		}
	}
	return strings.Join(names, string(filepath.Separator))
}

// fold returns s in lower case, without accents, vowel points, control characters, and repeated spaces.
// Two spellings of a name that fold alike count as the same name.
func fold(s string) string {
	if isPlain(s) {
		return strings.ToLower(s)
	}
	var b strings.Builder
	b.Grow(len(s))
	space := false
	// This sign would become a space with an accent.
	for _, r := range norm.NFKD.String(strings.ReplaceAll(s, "´", "'")) {
		if unicode.IsSpace(r) {
			space = b.Len() > 0
			continue
		}
		if isIgnored(r) {
			continue
		}
		if space {
			b.WriteByte(' ')
			space = false
		}
		r = unicode.ToLower(r)
		if plain, ok := lookAlikes[r]; ok {
			b.WriteString(plain)
		} else {
			b.WriteRune(r)
		}
	}
	// Puts together what must not be apart, such as Korean syllables.
	return norm.NFC.String(b.String())
}

// isPlain reports whether folding only has to change the case, which is quick.
func isPlain(s string) bool {
	for i := range len(s) {
		if c := s[i]; c < ' ' || c >= 0x7f || c == '`' || c == ' ' && (i == 0 || i == len(s)-1 || s[i+1] == ' ') {
			return false
		}
	}
	return true
}

// isIgnored reports whether a character makes no difference to a name: control and direction
// characters, accents, and the vowels that Hebrew and Arabic write only sometimes. Other marks matter,
// such as Hindi vowels and the Japanese ones that change a letter.
func isIgnored(r rune) bool {
	switch {
	case r < 0x300:
		return unicode.IsControl(r) || r == 0xad
	case r <= 0x36f, // Latin, Greek, and Cyrillic accents
		r >= 0x591 && r <= 0x5bd, r == 0x5bf, r == 0x5c1, r == 0x5c2, r == 0x5c4, r == 0x5c5, r == 0x5c7, // Hebrew
		r >= 0x610 && r <= 0x61a, r == 0x640, r >= 0x64b && r <= 0x65f, r == 0x670, r >= 0x6d6 && r <= 0x6dc, // Arabic
		r >= 0xfe00 && r <= 0xfe0f: // Signs that choose between a colorful picture and a plain one.
		return true
	}
	return unicode.Is(unicode.Cf, r)
}

// sortKey returns the text that puts names in the order people expect: without case, accents,
// opening punctuation, and a leading article, and with "2" before "10". Numbers and symbols come
// before letters, and an empty name comes last.
func sortKey(name string) string {
	folded := fold(name)
	if folded == "" {
		return last
	}
	key := trimPunctuation(folded)
	if key == "" {
		return "!" + folded
	}
	if rest := trimPunctuation(withoutArticle(key)); rest != "" {
		key = rest
	}
	return padNumbers(key)
}

func trimPunctuation(s string) string {
	return strings.TrimLeftFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) })
}

// articles are those that hardly ever begin a name in another language. "Die" and "i" aren't here because
// of "Die Another Day" and "I Will Survive", and "los" because of "Los Angeles".
var articles = []string{"the ", "a ", "an ", "il ", "lo ", "la ", "gli ", "le ", "l'", "les ", "der ", "das ", "el "}

func withoutArticle(folded string) string {
	for _, article := range articles {
		if rest, ok := strings.CutPrefix(folded, article); ok && rest != "" {
			return rest
		}
	}
	return folded
}

// fileKey orders file and directory names as file managers do, with "2" before "10".
func fileKey(name string) string { return padNumbers(fold(charset.Decode(name))) }

// padNumbers puts each number's length before it, so that comparing text also compares numbers.
func padNumbers(s string) string {
	if !strings.ContainsAny(s, "0123456789") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		end := i
		for end < len(s) && s[end] >= '0' && s[end] <= '9' {
			end++
		}
		if end == i {
			b.WriteByte(s[i])
			i++
			continue
		}
		digits := strings.TrimLeft(s[i:end-1], "0") + s[end-1:end]
		b.WriteString(strconv.Itoa(min(len(digits), 9)))
		b.WriteString(digits)
		i = end
	}
	return b.String()
}

// directoryKey extends the parent's key, so that sorting by key walks the tree from the top.
func directoryKey(parentKey, name string) string {
	key := fileKey(name)
	if key != name {
		key += sepTwin + strings.NewReplacer(sepPart, "", sepTwin, "").Replace(name)
	}
	return parentKey + sepPart + key
}

// mainArtist drops guests: "A feat. B" is by A.
func mainArtist(name string) string {
	if at := guestArtist.FindStringIndex(name); at != nil && at[0] > 0 {
		return name[:at[0]]
	}
	return name
}

// splitDisc takes the disc number off an album title. The number is 0 if there is none.
func splitDisc(album string) (title string, disc int) {
	m := discTitle.FindStringSubmatchIndex(album)
	if m == nil || m[0] == 0 {
		return album, 0
	}
	digits := discTitle.FindStringSubmatch(album)
	disc, _ = strconv.Atoi(digits[1] + digits[2]) // Only one of them matched, and only digits.
	return album[:m[0]], disc
}

// folderDisc returns the disc number of a directory such as "CD 2", or 0.
func folderDisc(dir string) int {
	m := discFolder.FindStringSubmatch(path.Base(dir))
	if m == nil {
		return 0
	}
	disc, _ := strconv.Atoi(m[1]) // The pattern allows only digits.
	return disc
}

// words splits text into the words that search compares. Apostrophes don't split, so that "dont"
// finds "Don't", and neither do quotes in Hebrew abbreviations.
//
// Some languages don't put spaces between words, or not between all. Their characters count one by one, or
// only the start of a name would be found. Such a run is one word here, with a space after each character.
func words(s string) []string { return split(fold(s), "") }

// split is words for folded text. Each apostrophe becomes the given text first.
func split(folded, apostrophe string) []string {
	var (
		out   []string
		word  strings.Builder
		alone bool // The last character in word is one that counts by itself.
	)
	flush := func() {
		if word.Len() > 0 {
			out = append(out, word.String())
			word.Reset()
		}
	}
	text := strings.ReplaceAll(withoutHebrewQuotes(folded), "'", apostrophe)
	for _, r := range text {
		switch {
		case unicode.IsMark(r):
			word.WriteRune(r)
		case !unicode.IsLetter(r) && !unicode.IsNumber(r):
			flush()
		default:
			spaceless := isSpaceless(r)
			if alone != spaceless {
				flush()
			} else if spaceless && word.Len() > 0 {
				word.WriteByte(' ')
			}
			alone = spaceless
			word.WriteRune(r)
		}
	}
	flush()
	return out
}

// withoutHebrewQuotes writes abbreviations in one piece. They have a quote before the last letter.
func withoutHebrewQuotes(folded string) string {
	if !strings.Contains(folded, `"`) {
		return folded
	}
	letters := []rune(folded)
	out := make([]rune, 0, len(letters))
	for i, r := range letters {
		if r == '"' && i > 0 && i < len(letters)-1 && isHebrewLetter(letters[i-1]) && isHebrewLetter(letters[i+1]) {
			continue
		}
		out = append(out, r)
	}
	return string(out)
}

func isHebrewLetter(r rune) bool { return r >= 0x5d0 && r <= 0x5ea }

// isSpaceless reports whether a character is from a script without spaces between words, or with so
// few that people look for parts, as in Korean. The last one makes Japanese vowels long.
func isSpaceless(r rune) bool {
	return r >= 0xe00 && unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul,
		unicode.Thai, unicode.Lao, unicode.Khmer, unicode.Myanmar) || r == 'ー'
}

// searchText returns what the search index stores for s. Names such as "AC/DC" and "R.E.M." are
// also stored in one piece, and names such as "L'estate" also in two. Words with a prefix in Hebrew are also
// stored without it, but with a sign that keeps them apart from words that are really there.
func searchText(s string) string {
	var out []string
	for field := range strings.FieldsSeq(fold(s)) {
		parts := split(field, "")
		out = append(out, parts...)
		if len(parts) > 1 {
			out = append(out, strings.ReplaceAll(strings.Join(parts, ""), " ", ""))
		}
		if apart := split(field, " "); len(apart) > len(parts) {
			out = append(out, apart...)
		}
		for _, part := range parts {
			likely, doubtful := withoutPrefix(part)
			for _, word := range likely {
				out = append(out, likelyWord+word)
			}
			for _, word := range doubtful {
				out = append(out, doubtfulWord+word)
			}
		}
	}
	return strings.Join(out, " ")
}

// Signs before words in the search index that the text only has with a prefix. No name can contain them.
const (
	likelyWord   = "\ue000"
	doubtfulWord = "\ue001"
)

// wordPrefix is what Hebrew and Arabic write in one piece with the next word.
type wordPrefix struct {
	letters string
	// shortest is how many letters must follow. Two after some letters are nearly always another word, as in
	// "מלך" (king), which isn't "from" and "you".
	shortest int
	likely   bool
}

var wordPrefixes = map[rune][]wordPrefix{
	'\u05d4': {{"\u05d4", 2, true}},                                                                                                                                                                   // the
	'\u05d1': {{"\u05d1", 2, true}},                                                                                                                                                                   // in
	'\u05dc': {{"\u05dc", 2, true}},                                                                                                                                                                   // to
	'\u05de': {{"\u05de", 3, false}, {"\u05de\u05d4", 2, true}},                                                                                                                                       // from, from the
	'\u05db': {{"\u05db", 3, false}, {"\u05db\u05e9", 3, false}},                                                                                                                                      // like, when
	'\u05e9': {{"\u05e9", 3, false}, {"\u05e9\u05d4", 2, true}, {"\u05e9\u05d1", 3, false}, {"\u05e9\u05dc", 3, false}, {"\u05e9\u05de", 3, false}},                                                   // that, and before the others
	'\u05d5': {{"\u05d5", 2, true}, {"\u05d5\u05d4", 2, true}, {"\u05d5\u05d1", 2, true}, {"\u05d5\u05dc", 2, true}, {"\u05d5\u05de", 2, true}, {"\u05d5\u05db", 2, true}, {"\u05d5\u05e9", 2, true}}, // and, and before the others
	// The article of Arabic, also after "and" and "in".
	'\u0627': {{"\u0627\u0644", 2, true}},
	'\u0648': {{"\u0648\u0627\u0644", 2, true}},
	'\u0628': {{"\u0628\u0627\u0644", 2, true}},
}

// withoutPrefix returns what a folded word in Hebrew or Arabic can be without its prefixes, such as "רומא"
// (Rome) for "לרומא" (to Rome). doubtful are words whose first letters more often belong to them.
func withoutPrefix(word string) (likely, doubtful []string) {
	first, _ := utf8.DecodeRuneInString(word)
	for _, p := range wordPrefixes[first] {
		rest, ok := strings.CutPrefix(word, p.letters)
		if !ok || utf8.RuneCountInString(rest) < p.shortest {
			continue
		}
		if p.likely {
			likely = append(likely, rest)
		} else {
			doubtful = append(doubtful, rest)
		}
	}
	return likely, doubtful
}

// canHavePrefix reports whether a word that someone looks for can be in names with a prefix.
func canHavePrefix(word string) bool {
	first, _ := utf8.DecodeRuneInString(word)
	return (isHebrewLetter(first) || first >= 0x620 && first <= 0x64a) && utf8.RuneCountInString(word) > 1
}
