package model

import "strings"

// Isolated prepares a name for a sentence. A name in Hebrew or Arabic would otherwise pull the numbers,
// brackets, and names beside it to its other side. Other names stay as they are.
func Isolated(name string) string {
	if !strings.ContainsFunc(name, isRightToLeft) {
		return name
	}
	return "\u2068" + name + "\u2069" // First strong isolate, and its end.
}

// isRightToLeft knows the blocks of Unicode for Hebrew, Arabic, and their relatives.
func isRightToLeft(r rune) bool {
	return r >= 0x590 && r <= 0x8ff || r >= 0xfb1d && r <= 0xfdff || r >= 0xfe70 && r <= 0xfefe || r >= 0x10800 && r <= 0x10fff || r >= 0x1e800 && r <= 0x1efff
}
