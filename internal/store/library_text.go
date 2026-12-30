package store

import (
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// accents maps letters to what people type for them. Combining marks are handled separately. The
// table is written out because Go's standard library can't take letters apart.
var accents = accentTable([][2]string{
	{"a", "àáâãäåāăąǎǟǡǻȁȃȧḁạảấầẩẫậắằẳẵặ"},
	{"ae", "æǣǽ"},
	{"b", "ḃḅḇ"},
	{"c", "çćĉċčḉ"},
	{"d", "ðďđḋḍḏḑḓ"},
	{"e", "èéêëēĕėęěȅȇȩḕḗḙḛḝẹẻẽếềểễệ"},
	{"f", "ḟ"},
	{"g", "ĝğġģǧǵḡ"},
	{"h", "ĥħȟḣḥḧḩḫẖ"},
	{"i", "ìíîïĩīĭįıǐȉȋḭḯỉị"},
	{"j", "ĵǰ"},
	{"k", "ķĸǩḱḳḵ"},
	{"l", "ĺļľłḷḹḻḽ"},
	{"m", "ḿṁṃ"},
	{"n", "ñńņňŋǹṅṇṉṋ"},
	{"o", "òóôõöøōŏőơǒǫǭǿȍȏȫȭȯȱṍṏṑṓọỏốồổỗộớờởỡợ"},
	{"oe", "œ"},
	{"p", "ṕṗ"},
	{"r", "ŕŗřȑȓṙṛṝṟ"},
	{"s", "śŝşšſșṡṣṥṧṩ"},
	{"ss", "ßẞ"},
	{"t", "ţťŧțṫṭṯṱẗ"},
	{"th", "þ"},
	{"u", "ùúûüũūŭůűųưǔǖǘǚǜȕȗṳṵṷṹṻụủứừửữự"},
	{"v", "ṽṿ"},
	{"w", "ŵẁẃẅẇẉẘ"},
	{"x", "ẋẍ"},
	{"y", "ýÿŷȳẏẙỳỵỷỹ"},
	{"z", "źżžẑẓẕ"},
	{"α", "άἀἁἂἃἄἅἆἇὰάᾀᾁᾂᾃᾄᾅᾆᾇᾰᾱᾲᾳᾴᾶᾷ"},
	{"ε", "έἐἑἒἓἔἕὲέ"},
	{"η", "ήἠἡἢἣἤἥἦἧὴήᾐᾑᾒᾓᾔᾕᾖᾗῂῃῄῆῇ"},
	{"ι", "ΐίϊἰἱἲἳἴἵἶἷὶίιῐῑῒΐῖῗ"},
	{"ο", "όὀὁὂὃὄὅὸό"},
	{"ρ", "ῤῥ"},
	{"σ", "ς"},
	{"υ", "ΰϋύὐὑὒὓὔὕὖὗὺύῠῡῢΰῦῧ"},
	{"ω", "ώὠὡὢὣὤὥὦὧὼώᾠᾡᾢᾣᾤᾥᾦᾧῲῳῴῶῷ"},
	{"а", "ӑӓ"},
	{"г", "ѓ"},
	{"е", "ѐёӗ"},
	{"ж", "ӂӝ"},
	{"з", "ӟ"},
	{"и", "йѝӣӥ"},
	{"к", "ќ"},
	{"о", "ӧ"},
	{"у", "ўӯӱӳ"},
	{"ч", "ӵ"},
	{"ы", "ӹ"},
	{"э", "ӭ"},
	{"і", "ї"},
	{"ә", "ӛ"},
	{"ө", "ӫ"},
	{"'", "‘’‛ʼ´`"},
	{`"`, "“”„"},
	{"-", "‐‑‒–—―−"},
	{"...", "…"},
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

func accentTable(rows [][2]string) map[rune]string {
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
// the start.
func cleanText(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	gap := false
	for _, r := range strings.ToValidUTF8(s, "\uFFFD") {
		switch {
		case unicode.IsControl(r):
			gap = true
			continue
		case r >= 0x202a && r <= 0x202e, r >= 0x2066 && r <= 0x2069, r == 0xfeff:
			continue
		}
		if gap {
			b.WriteByte(' ')
			gap = false
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

// fold returns s in lower case, without accents, control characters, and repeated spaces. Two
// spellings of a name that fold alike count as the same name.
func fold(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	space := false
	for _, r := range s {
		if unicode.IsSpace(r) {
			space = b.Len() > 0
			continue
		}
		// U+0300 to U+036F are the combining accents that macOS writes in file names. Other marks,
		// such as Hindi vowels, matter.
		if unicode.IsControl(r) || r >= 0x300 && r <= 0x36f {
			continue
		}
		if space {
			b.WriteByte(' ')
			space = false
		}
		r = unicode.ToLower(r)
		if plain, ok := accents[r]; ok {
			b.WriteString(plain)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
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

func withoutArticle(folded string) string {
	for _, article := range []string{"the ", "a ", "an "} {
		if rest, ok := strings.CutPrefix(folded, article); ok && rest != "" {
			return rest
		}
	}
	return folded
}

// fileKey orders file and directory names as file managers do, with "2" before "10".
func fileKey(name string) string { return padNumbers(fold(name)) }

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
// finds "Don't". Chinese and Japanese don't put spaces between words, so each character counts as
// one, or only the start of a name would be found.
func words(s string) []string {
	var (
		out   []string
		word  strings.Builder
		alone bool // word is a character that others don't join.
	)
	flush := func() {
		if word.Len() > 0 {
			out = append(out, word.String())
			word.Reset()
		}
	}
	for _, r := range strings.ReplaceAll(fold(s), "'", "") {
		switch {
		case unicode.IsMark(r):
			word.WriteRune(r)
		case !unicode.IsLetter(r) && !unicode.IsNumber(r):
			flush()
		default:
			spaceless := isSpaceless(r)
			if alone || spaceless {
				flush()
			}
			alone = spaceless
			word.WriteRune(r)
		}
	}
	flush()
	return out
}

// isSpaceless reports whether a character is Chinese or Japanese. The last one makes vowels long.
func isSpaceless(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana) || r == 'ー'
}

// searchText returns what the search index stores for s. Names such as "AC/DC" and "R.E.M." are
// also stored in one piece.
func searchText(s string) string {
	var out []string
	for field := range strings.FieldsSeq(s) {
		parts := words(field)
		out = append(out, parts...)
		if len(parts) > 1 {
			out = append(out, strings.Join(parts, ""))
		}
	}
	return strings.Join(out, " ")
}
