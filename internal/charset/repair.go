package charset

import (
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/encoding/charmap"
)

// RepairText corrects one tag that a program read as Latin-1, if that is certain without the others: UTF-8,
// such as "Ã¨" for "è", and the signs of Windows. See Repair for other encodings.
func RepairText(text string) string {
	text = withWindowsSigns(text)
	raw, ok := bytesOf(text)
	if !ok {
		return text
	}
	if strings.HasSuffix(raw, "\xc3") {
		raw += "\xa0" // "à" ends with a space that doesn't break, and somebody trimmed it.
	}
	if fixed, ok := misreadUTF8(raw); ok {
		return fixed
	}
	return text
}

// Repair corrects tags in Hebrew and Russian that were read as Latin-1, such as "ùìåí". It gets the songs
// that are in one directory, each as its texts after RepairText, and changes them.
//
// Songs that share a garbled word, such as one of their artist, are judged together. So the same word always becomes
// the same name, also beside "feat.", in whatever order the songs come. A song where it is right also tells what it means.
// Whatever could be right stays, so some short texts stay garbled.
func Repair(songs [][]string) {
	groups := make([]int, len(songs)) // The first song of the group that each song belongs to, by steps.
	first := func(i int) int {
		for groups[i] != i {
			groups[i] = groups[groups[i]]
			i = groups[i]
		}
		return i
	}
	holder := map[string]int{} // Songs by the bytes of the words in their telling texts.
	for i, texts := range songs {
		groups[i] = i
		for _, text := range texts {
			words, _ := wordsBehind(text)
			for _, word := range words {
				if other, ok := holder[word]; ok {
					groups[first(i)] = first(other)
				} else if len(word) > 1 {
					holder[word] = i
				}
			}
		}
	}
	members := map[int][][]string{}
	for i, texts := range songs {
		members[first(i)] = append(members[first(i)], texts)
	}
	for _, group := range members {
		if encoding := judge(group); encoding != nil {
			for _, texts := range group {
				decodeAll(texts, encoding)
			}
		}
	}
}

// IsTelling reports whether a song has texts that matter to Repair: garbled ones, or right ones that others may
// have garbled.
func IsTelling(texts []string) bool {
	return slices.ContainsFunc(texts, func(text string) bool {
		words, _ := wordsBehind(text)
		return words != nil
	})
}

// wordsBehind returns the bytes of the words of a text in Hebrew or Russian, garbled or not, and the encoding if it
// isn't garbled. It returns nil for all others.
func wordsBehind(text string) (words []string, encoding *charmap.Charmap) {
	raw, ok := bytesOf(text)
	if !ok {
		switch {
		case strings.ContainsFunc(text, func(r rune) bool { return unicode.Is(unicode.Hebrew, r) }):
			encoding = charmap.Windows1255
		case strings.ContainsFunc(text, func(r rune) bool { return unicode.Is(unicode.Cyrillic, r) }):
			encoding = charmap.Windows1251
		default:
			return nil, nil
		}
		var err error
		if raw, err = encoding.NewEncoder().String(text); err != nil {
			return nil, nil
		}
	}
	for _, try := range []*charmap.Charmap{charmap.Windows1255, charmap.Windows1251} {
		if words, fits := foreignWords(raw, try); fits && longest(words) > 1 {
			return words, encoding
		}
	}
	return nil, nil
}

// judge returns the encoding of the garbled texts in a group of songs, or nil if there is none or it isn't clear.
// It must be clear from one song alone, because many songs together have enough odd words by chance.
func judge(songs [][]string) *charmap.Charmap {
	right, evident := map[*charmap.Charmap]int{}, map[*charmap.Charmap]int{} // How many songs say so.
	western := 0
	most := map[string]int{} // Texts that all songs of an album repeat prove nothing more.
	for _, texts := range songs {
		var garbled []string
		here := map[string]int{}
		for _, text := range texts {
			if _, encoding := wordsBehind(text); encoding != nil {
				right[encoding]++
			} else if raw, ok := bytesOf(text); ok {
				garbled = append(garbled, raw)
				here[raw]++
				most[raw] = max(most[raw], here[raw])
				if _, fits := foreignWords(raw, charmap.Windows1251); !fits {
					western++
				}
			} else if strings.ContainsFunc(text, func(r rune) bool { return r > 0xff && unicode.Is(unicode.Latin, r) }) {
				western++ // Such as "ş", which is right and not in Latin-1.
			}
		}
		if encoding := guess(garbled...); encoding != nil {
			evident[encoding]++
		}
	}
	if only := single(right); only != nil {
		return only
	}
	// Icelandic and Turkish have a few words that look like Russian, but many more with accents among other letters.
	if evident[charmap.Windows1251] < western {
		delete(evident, charmap.Windows1251)
	}
	if len(evident) == 0 {
		return nil
	}
	var garbled []string
	for raw, n := range most {
		garbled = append(garbled, slices.Repeat([]string{raw}, n)...)
	}
	if encoding := guess(garbled...); encoding != nil {
		return encoding
	}
	return single(evident)
}

// single returns the only encoding in a set, or nil.
func single(set map[*charmap.Charmap]int) *charmap.Charmap {
	if len(set) == 1 {
		for encoding := range set {
			return encoding
		}
	}
	return nil
}

func decodeAll(texts []string, encoding *charmap.Charmap) {
	for i, text := range texts {
		// Another text of the same song can be right, or hold only a word such as "à".
		if raw, ok := bytesOf(text); ok {
			if words, ok := foreignWords(raw, encoding); ok && longest(words) > 1 {
				texts[i] = decode(encoding, raw)
			}
		}
	}
}
