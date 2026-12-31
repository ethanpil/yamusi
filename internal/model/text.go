package model

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Isolated prepares a name for a sentence. A name in Hebrew or Arabic would otherwise pull the numbers,
// brackets, and names beside it to its other side. Other names stay as they are.
func Isolated(name string) string {
	if !strings.ContainsFunc(name, isRightToLeft) {
		return name
	}
	return "\u2068" + name + "\u2069" // First strong isolate, and its end.
}

// Capitalized returns text with a capital letter at the start, if its script has those.
func Capitalized(text string) string {
	if text == "" {
		return ""
	}
	first, size := utf8.DecodeRuneInString(text)
	return string(unicode.ToTitle(first)) + text[size:] // Georgian stays as it is, unlike with ToUpper.
}

// Sentence turns the text of an error, which has no capital letter and no final period, into one for people.
func Sentence(text string) string {
	if text == "" {
		return ""
	}
	return Capitalized(text) + "."
}

// Number writes a count for people, such as "12,345".
func Number(n int) string {
	text := strconv.Itoa(n)
	for at := len(text) - 3; at > 0; at -= 3 {
		text = text[:at] + "," + text[at:]
	}
	return text
}

// isRightToLeft knows the blocks of Unicode for Hebrew, Arabic, and their relatives.
func isRightToLeft(r rune) bool {
	return r >= 0x590 && r <= 0x8ff || r >= 0xfb1d && r <= 0xfdff || r >= 0xfe70 && r <= 0xfefe || r >= 0x10800 && r <= 0x10fff || r >= 0x1e800 && r <= 0x1efff
}
