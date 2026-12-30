package charset

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// closing are signs that people write right after a word: ‚ „ … ‹ ‘ ’ “ ” • – — ™ ›, a space that
// doesn't break, and ¨ © ª « ® ° ² ³ ´ · ¹ º ».
const closing = "\x82\x84\x85\x8b\x91\x92\x93\x94\x95\x96\x97\x99\x9b\xa0\xa8\xa9\xaa\xab\xae\xb0\xb2\xb3\xb4\xb7\xb9\xba\xbb"

// lateLetters are Š Œ Ž š œ ž Ÿ, which Windows puts where Latin-1 has invisible characters.
const lateLetters = "\x8a\x8c\x8e\x9a\x9c\x9e\x9f"

// misreadUTF8 returns raw if it is UTF-8 that someone read as Latin-1. A letter before a sign can look
// like UTF-8 too, as in "CAFÉ…" and "Spaß«". So at least one character must make no sense in a
// Western language, and none may be so unusual that it only is there by chance.
func misreadUTF8(raw string) (string, bool) {
	if !utf8.ValidString(raw) {
		return "", false
	}
	certain, before := false, rune(0)
	for i, r := range raw {
		if r >= utf8.RuneSelf {
			if !isUsual(r) {
				return "", false
			}
			certain = certain || isMisread(raw, i, r, before)
		}
		before = r
	}
	return raw, certain
}

// isMisread reports whether the bytes of the character at i make no sense as Western text.
func isMisread(raw string, i int, r, before rune) bool {
	size := utf8.RuneLen(r)
	lead, signs, next := raw[i], raw[i+1:i+size], byte(' ')
	if i+size < len(raw) {
		next = raw[i+size]
	}
	last := byte(' ')
	if i > 0 {
		last = raw[i-1]
	}
	switch {
	case size > 3 && lead == 0xf0: // Emoji.
		return true
	case size > 2: // "perché…»", but not "â€™". Asian names rarely have only such characters.
		for k := range len(signs) {
			if strings.IndexByte(closing+lateLetters, signs[k]) < 0 {
				return true
			}
		}
		return utf8.RuneLen(before) > 2
	case r >= 0x370: // Every second character of a word would be a sign. "PIÙ…" has only one.
		return before >= 0x370 && utf8.RuneLen(before) == 2
	case lead == 0xdf: // ß
		return false
	case last >= 'a' && last <= 'z': // A capital letter after a small one.
		return true
	}
	sign := signs[0]
	switch {
	case strings.IndexByte(lateLetters, sign) >= 0: // Czech has "ŽÍŽALA", but nobody has "Ã" or "Å" there.
		return lead == 0xc3 || lead == 0xc5
	case strings.IndexByte(closing, sign) < 0:
		return true
	case last >= 'A' && last <= 'Z' || last >= 0x80: // "MANHÃ…" is right, and so is "IRMÃ’S".
		return lead == 0xc3 && isASCIILetter(next) && sign != 0x85 && sign != 0x92
	}
	// "Ã" and "Â" aren't words. "Ä" and "Å" are, at least in an alphabet.
	return lead == 0xc2 || lead == 0xc3 || isASCIILetter(next)
}

func isASCIILetter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

// isUsual reports whether a character is one that names are made of.
func isUsual(r rune) bool {
	switch {
	case r < 0xa0:
		return false
	case r < 0x180, r >= 0x218 && r <= 0x21b, r == 0x1a0, r == 0x1a1, r == 0x1af, r == 0x1b0: // With Romanian and Vietnamese.
		return true
	case r < 0x300:
		return false
	case r < 0x370: // Accents, if they are apart from their letters.
		return r <= 0x304 || r >= 0x306 && r <= 0x30c || r == 0x31b || r == 0x323 || r == 0x327 || r == 0x328
	case r >= 0x600 && r < 0x700: // Arabic without the letters of rare languages.
		return r <= 0x669 || strings.ContainsRune("\u0670\u067e\u0686\u0688\u0691\u0698\u06a9\u06af\u06ba\u06be\u06c1\u06cc\u06d2", r)
	case r < 0x600:
		return !unicode.Is(unicode.Cyrillic, r) || r <= 0x491
	case r < 0x900, r >= 0x1200 && r < 0x1780, r >= 0x1800 && r < 0x1e00, r >= 0xa000 && r < 0xac00, r >= 0xe000 && r < 0xfb00, r >= 0x40000:
		return false
	}
	return true
}
