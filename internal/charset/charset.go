// Package charset makes text readable whose encoding nobody noted down: file names from old disks,
// playlists, stations, and tags of old MP3s.
//
// It knows UTF-8, the Hebrew, the Cyrillic, and the Western encoding of Windows. Hebrew and Cyrillic
// count only if the text can't be anything else, because most accented letters are the same bytes.
package charset

import (
	"math"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"
)

// Decode returns text as UTF-8. Text that is UTF-8 already stays as it is.
func Decode(text string) string {
	if utf8.ValidString(text) {
		return text
	}
	if encoding := guess(text); encoding != nil {
		return decode(encoding, text)
	}
	return decode(charmap.Windows1252, text)
}

// DecodeLines decodes the lines of one file, which are all in the same encoding.
func DecodeLines(lines []string) {
	encoding := guess(lines...)
	if encoding != nil {
		fits := 0
		for _, line := range lines {
			if words, ok := foreignWords(line, encoding); !ok {
				fits--
			} else if len(words) > 0 {
				fits++
			}
		}
		if fits <= 0 {
			encoding = nil
		}
	}
	if encoding == nil {
		encoding = charmap.Windows1252
	}
	for i, line := range lines {
		lines[i] = decode(encoding, line)
	}
}

// Repair corrects tags that were written in one encoding and read as Latin-1, such as "ùìåí" for
// Hebrew and "Ã¨" for "è". The texts must come from one file, because they are judged together.
// Whatever could be right stays, so some short texts stay garbled.
func Repair(texts ...*string) {
	var foreign []string
	for _, text := range texts {
		*text = withWindowsSigns(*text)
		raw, ok := bytesOf(*text)
		if !ok {
			continue
		}
		if strings.HasSuffix(raw, "\xc3") {
			raw += "\xa0" // "à" ends with a space that doesn't break, and somebody trimmed it.
		}
		if fixed, ok := misreadUTF8(raw); ok {
			*text = fixed
			continue
		}
		foreign = append(foreign, raw)
	}
	encoding := guess(foreign...)
	if encoding == nil {
		return
	}
	for _, text := range texts {
		// Another field of the same file can be right, or hold only a word such as "à".
		if raw, ok := bytesOf(*text); ok {
			if words, ok := foreignWords(raw, encoding); ok && longest(words) > 1 {
				*text = decode(encoding, raw)
			}
		}
	}
}

// withWindowsSigns replaces invisible characters of Latin-1. Windows has signs in their place, such as "’",
// and many programs wrote those into tags that say Latin-1.
func withWindowsSigns(text string) string {
	return strings.Map(func(r rune) rune {
		if r >= 0x80 && r < 0xa0 {
			if sign := charmap.Windows1252.DecodeByte(byte(r)); sign != utf8.RuneError {
				return sign
			}
		}
		return r
	}, text)
}

// bytesOf returns the bytes that were read as Latin-1, or as its variant of Windows. It reports false
// for text with only ASCII, or with letters that Latin-1 doesn't have.
func bytesOf(text string) (string, bool) {
	raw := make([]byte, 0, len(text))
	high := false
	for _, r := range text {
		b := byte(r)
		if r > 0xff {
			var ok bool
			if b, ok = charmap.Windows1252.EncodeRune(r); !ok {
				return "", false
			}
		}
		high = high || b >= 0x80
		raw = append(raw, b)
	}
	return string(raw), high
}

func decode(encoding *charmap.Charmap, raw string) string {
	var b strings.Builder
	b.Grow(len(raw) * 2)
	for i := range len(raw) {
		r := encoding.DecodeByte(raw[i])
		if r == utf8.RuneError {
			r = rune(raw[i])
		}
		b.WriteRune(r)
	}
	return b.String()
}

// latin are letters that alphabets and very short names in Western languages are made of, such as
// "ÆØÅ" and "äöü". Words with nothing else prove nothing.
const latin = "\xe4\xf6\xfc\xdf\xe5\xe6\xf8\xf5\xc4\xd6\xdc\xc5\xc6\xd8\xd5"

// guess returns the Hebrew or Cyrillic encoding if it is unmistakable in all texts together. In
// Hebrew and Russian, whole words are made of letters that Western languages only use one at a time.
func guess(texts ...string) *charmap.Charmap {
	hebrew, cyrillic := collect(texts, charmap.Windows1255), collect(texts, charmap.Windows1251)
	// Russian in small letters uses the same bytes as Hebrew, so the letters must be the usual ones.
	hebrewOnly := cyrillic.letters < hebrew.letters
	switch {
	case hebrew.telling && hebrew.letters >= 4 && hebrew.distinct() >= 4 && (hebrewOnly || hebrew.likelihood() > 0):
		return charmap.Windows1255
	// Icelandic has words such as "óþýð".
	case cyrillic.telling && cyrillic.letters >= 6 && cyrillic.distinct() >= 5 && (hebrew.letters < cyrillic.letters || hebrew.likelihood() < 0):
		return charmap.Windows1251
	}
	return nil
}

// evidence counts the letters in the words that fit an encoding.
type evidence struct {
	letters int
	count   [256]int
	// pairs counts neighbors by whether they are vowels in Russian: the first one, and the second.
	pairs   [2][2]int
	words   int  // Those with more than 2 letters.
	telling bool // One word is more than an alphabet or a name such as "ÆØÅ".
}

func collect(texts []string, encoding *charmap.Charmap) (e evidence) {
	for _, text := range texts {
		words, ok := foreignWords(text, encoding)
		if !ok {
			continue
		}
		for _, word := range words {
			e.letters += len(word)
			if len(word) > 2 {
				e.words++
			}
			for i := range len(word) {
				e.count[word[i]]++
				if i > 0 {
					e.pairs[russianVowel(word[i-1])][russianVowel(word[i])]++
				}
			}
			e.telling = e.telling || len(word) > 2 && !isAlphabet(word) && !isLatin(word)
		}
	}
	return e
}

func (e evidence) distinct() (n int) {
	for _, count := range e.count {
		n += min(count, 1)
	}
	return n
}

// How often letters occur in 1,000 letters of Hebrew and of Russian, for the bytes that both use: "א" and
// "а" to "ת" and "ъ".
var (
	hebrewUse   = [27]float64{63, 47, 13, 26, 109, 104, 13, 25, 12, 110, 8, 20, 74, 27, 46, 14, 29, 15, 33, 2, 17, 1, 12, 21, 56, 44, 50}
	cyrillicUse = [27]float64{80, 16, 45, 17, 30, 85, 9, 16, 74, 12, 35, 44, 32, 67, 110, 28, 47, 55, 63, 26, 3, 10, 5, 14, 7, 4, 1}
)

// pairUse is how much more usual such neighbors are in Hebrew, as logarithms. In Russian, vowels and
// other letters take turns.
var pairUse = [2][2]float64{{0.9, -1.1}, {-0.1, 1.1}}

func russianVowel(c byte) int {
	if strings.IndexByte("\xe0\xe5\xe8\xee\xf3", c) >= 0 { // а е и о у
		return 1
	}
	return 0
}

// likelihood is above 0 if the letters are more usual in Hebrew than in Russian, and below 0 if it is
// the other way around. It is 0 if that is too close to tell.
func (e evidence) likelihood() float64 {
	// Only one in five Russian words has final letters of Hebrew at the end alone, and no others there.
	sum := 1.6 * float64(e.words)
	for i := range hebrewUse {
		sum += float64(e.count[0xe0+i]) * math.Log(hebrewUse[i]/cyrillicUse[i])
	}
	for i, row := range pairUse {
		for k, use := range row {
			sum += float64(e.pairs[i][k]) * use
		}
	}
	if math.Abs(sum) < 1.5 {
		return 0
	}
	return sum
}

func isLatin(word string) bool {
	for i := range len(word) {
		if strings.IndexByte(latin, word[i]) < 0 {
			return false
		}
	}
	return true
}

// isAlphabet reports whether a word lists vowels, such as "àèìòù" and "éèçàù".
func isAlphabet(word string) bool {
	ascending, italian := true, true
	for i := range len(word) {
		ascending = ascending && (i == 0 || word[i] > word[i-1])
		italian = italian && strings.IndexByte("\xe0\xe7\xe8\xe9\xec\xf2\xf9", word[i]) >= 0 && strings.IndexByte(word[:i], word[i]) < 0
	}
	return ascending || italian && len(word) > 4
}

func longest(words []string) int {
	n := 0
	for _, word := range words {
		n = max(n, len(word))
	}
	return n
}

// foreignWords returns the words that aren't in ASCII. It reports false if one can't be a word in
// this encoding.
func foreignWords(text string, encoding *charmap.Charmap) (words []string, ok bool) {
	check := isCyrillic
	if encoding == charmap.Windows1255 {
		check = isHebrew
	}
	for start := 0; start < len(text); {
		if !isLetter(text[start]) {
			start++
			continue
		}
		end := start
		high, low := false, false
		for end < len(text) && isLetter(text[end]) {
			high = high || text[end] >= 0x80
			low = low || text[end] < 0x80
			end++
		}
		word := text[start:end]
		// Old tags cut text after 30 characters.
		abbreviated := end == len(text) && end >= 28 || end < len(text) && (text[end] == '"' || text[end] == '\'')
		if high {
			if low || !check(word, abbreviated) {
				return nil, false
			}
			words = append(words, word)
		}
		start = end
	}
	return words, true
}

// isLetter reports whether a byte is a letter in ASCII or in any of the encodings.
func isLetter(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0xc0 || strings.IndexByte("\xa5\xa8\xaa\xaf\xb2\xb3\xb4\xb8\xba\xbf", c) >= 0
}

// isHebrew checks where vowel points and the final forms of letters are. The final forms are what
// tells Hebrew from Russian in small letters.
func isHebrew(word string, abbreviated bool) bool {
	var letters []byte
	for i := range len(word) {
		switch c := word[i]; {
		case c >= 0xe0 && c <= 0xfa:
			letters = append(letters, c)
		case c >= 0xc0 && c <= 0xd3 && len(letters) > 0: // A vowel point.
		default:
			return false
		}
	}
	for i, c := range letters {
		if i < len(letters)-1 {
			if strings.IndexByte("\xea\xed\xef\xf3\xf5", c) >= 0 { // ך ם ן ף ץ
				return false
			}
		} else if (c == 0xee || c == 0xf0) && len(letters) > 1 && !abbreviated { // מ נ
			return false
		}
	}
	return true
}

// isCyrillic checks that capital letters are at the start or everywhere.
func isCyrillic(word string, _ bool) bool {
	upper, lower := 0, 0
	for i, r := range []rune(decode(charmap.Windows1251, word)) {
		switch {
		case !unicode.Is(unicode.Cyrillic, r):
			return false
		case unicode.IsUpper(r):
			if upper < i {
				return false
			}
			upper++
		default:
			lower++
		}
	}
	return lower == 0 || upper < 2
}
