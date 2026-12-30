package charset

import "unicode"

const zeroWidthJoiner = '\u200d'

// Cut returns at most limit characters of text. It doesn't take a letter from its accents and vowel
// points, and doesn't split a picture that is made of several.
func Cut(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	letters := []rune(text)
	if len(letters) <= limit {
		return text
	}
	end := limit
	for end > 0 && (belongs(letters[end]) || letters[end-1] == zeroWidthJoiner) {
		end--
	}
	if end == 0 { // Only accents. Nobody can read that anyway.
		end = limit
	}
	return string(letters[:end])
}

// belongs reports whether a character changes the one before it: a mark, a joiner, or a skin color.
func belongs(r rune) bool {
	return unicode.IsMark(r) || r == zeroWidthJoiner || r >= 0x1f3fb && r <= 0x1f3ff
}
