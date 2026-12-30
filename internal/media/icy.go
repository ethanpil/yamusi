package media

import (
	"io"
	"strings"
	"unicode"
	"unicode/utf8"
)

// icyReader removes the titles that Icecast and SHOUTcast mix into the sound: after every interval
// bytes comes one byte with the length of a text, in units of 16 bytes, and the text.
type icyReader struct {
	source   io.Reader
	interval int
	// left is how much sound comes before the next text.
	left    int
	onTitle func(string)
}

func (r *icyReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if r.left == 0 {
		if err := r.readText(); err != nil {
			return 0, err
		}
		r.left = r.interval
	}
	n, err := r.source.Read(p[:min(len(p), r.left)])
	r.left -= n
	return n, err
}

func (r *icyReader) readText() error {
	var units [1]byte
	if _, err := io.ReadFull(r.source, units[:]); err != nil {
		return err
	}
	text := make([]byte, int(units[0])*16)
	if _, err := io.ReadFull(r.source, text); err != nil {
		return err
	}
	if title, ok := streamTitle(string(text)); ok && r.onTitle != nil {
		r.onTitle(title)
	}
	return nil
}

// streamTitle reads the title from a text such as StreamTitle='Artist - Title';StreamUrl=”;. The
// title may contain quotes.
func streamTitle(text string) (title string, ok bool) {
	_, rest, ok := strings.Cut(text, "StreamTitle='")
	if !ok {
		return "", false
	}
	title, _, found := strings.Cut(rest, "';")
	if !found {
		title = strings.TrimSuffix(strings.TrimRight(rest, "\x00"), "'")
	}
	return cleanTitle(title), true
}

// maxTitle is the most characters of a title. A text can have 4,080, and every client gets it with every change.
const maxTitle = 300

// cleanTitle makes text from a station fit to show. Old servers send Latin-1.
func cleanTitle(text string) string {
	if !utf8.ValidString(text) {
		runes := make([]rune, 0, len(text))
		for _, b := range []byte(text) {
			runes = append(runes, rune(b))
		}
		text = string(runes)
	}
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, text)
	if letters := []rune(text); len(letters) > maxTitle {
		text = string(letters[:maxTitle])
	}
	return strings.TrimSpace(text)
}
