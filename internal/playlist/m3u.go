package playlist

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/ethanpil/yamusi/internal/store"
)

// entry is a line of an M3U file that names something to play.
type entry struct {
	line     int
	location string
	// title and duration, in seconds, come from the line before. Either may be missing.
	title    string
	duration float64
}

// parse reads an M3U file. The name is empty if the file has none. It stops when there are too many entries for a playlist,
// because millions fit into a file and would need a lot of memory.
func parse(data []byte) (name string, entries []entry) {
	text := strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(decode(data))
	var next entry
	number := 0
	for line := range strings.SplitSeq(text, "\n") {
		if len(entries) > store.MaxPlaylistSongs {
			break
		}
		number++
		line = strings.TrimSpace(line)
		directive, value, _ := strings.Cut(line, ":")
		switch {
		case line == "":
		case strings.EqualFold(directive, "#EXTINF"):
			next.duration, next.title = parseInfo(value)
		case strings.EqualFold(directive, "#PLAYLIST"):
			name = strings.TrimSpace(value)
		case line[0] == '#':
		default:
			next.line, next.location = number, line
			entries = append(entries, next)
			next = entry{}
		}
	}
	return name, entries
}

// parseInfo reads what follows #EXTINF: such as "123,Artist - Title". Some programs put attributes before the comma,
// whose quoted values can have commas of their own.
func parseInfo(value string) (duration float64, title string) {
	quoted := false
	comma := strings.IndexFunc(value, func(r rune) bool {
		if r == '"' {
			quoted = !quoted
		}
		return r == ',' && !quoted
	})
	if comma < 0 {
		comma = strings.IndexByte(value, ',') // The quotes don't match up.
	}
	if comma < 0 {
		comma = len(value)
	} else {
		title = strings.TrimSpace(value[comma+1:])
	}
	length, _, _ := strings.Cut(strings.TrimSpace(value[:comma]), " ")
	duration, err := strconv.ParseFloat(length, 64)
	if err != nil || math.IsNaN(duration) || duration < 0 {
		duration = 0 // -1 means unknown.
	}
	return duration, title
}

// windows1252 has the characters that Windows puts where Latin-1 has invisible ones.
var windows1252 = [32]rune{
	'€', 0x81, '‚', 'ƒ', '„', '…', '†', '‡', 'ˆ', '‰', 'Š', '‹', 'Œ', 0x8d, 'Ž', 0x8f,
	0x90, '‘', '’', '“', '”', '•', '–', '—', '˜', '™', 'š', '›', 'œ', 0x9d, 'ž', 'Ÿ',
}

// decode returns a file's text. Files don't say which encoding they use. Text in another one is hardly ever valid UTF-8.
func decode(data []byte) string {
	if rest, ok := bytes.CutPrefix(data, []byte("\xef\xbb\xbf")); ok {
		data = rest
	} else if len(data) >= 2 && (data[0] == 0xff && data[1] == 0xfe || data[0] == 0xfe && data[1] == 0xff) {
		return decodeUTF16(data)
	}
	if utf8.Valid(data) {
		return string(data)
	}
	var b strings.Builder
	b.Grow(len(data) + len(data)/8)
	for _, c := range data {
		if c >= 0x80 && c < 0xa0 {
			b.WriteRune(windows1252[c-0x80])
		} else {
			b.WriteRune(rune(c))
		}
	}
	return b.String()
}

func decodeUTF16(data []byte) string {
	var order binary.ByteOrder = binary.LittleEndian
	if data[0] == 0xfe {
		order = binary.BigEndian
	}
	units := make([]uint16, 0, len(data)/2)
	for data = data[2:]; len(data) >= 2; data = data[2:] {
		units = append(units, order.Uint16(data))
	}
	return string(utf16.Decode(units))
}

// isAddress reports whether a location is on the internet, and not a file.
func isAddress(location string) bool {
	scheme, _, ok := strings.Cut(location, "://")
	// A letter alone would be a drive, as in C://Music.
	return ok && len(scheme) > 1 && !strings.EqualFold(scheme, "file") && !strings.ContainsAny(scheme, `/\. `)
}

// filePath returns the path in a location, with slashes.
func filePath(location string) string {
	if len(location) > 5 && strings.EqualFold(location[:5], "file:") {
		location = location[5:]
		if decoded, err := url.PathUnescape(location); err == nil {
			location = decoded
		}
	}
	return strings.ReplaceAll(location, `\`, "/")
}

// format writes an M3U file in UTF-8, which is M3U8. With full, it has full paths. Otherwise, they are relative to the
// music folder of each song.
func format(name string, files []store.SongFile, full bool) []byte {
	oneLine := strings.NewReplacer("\r", " ", "\n", " ")
	var b bytes.Buffer
	fmt.Fprintf(&b, "#EXTM3U\n#PLAYLIST:%s\n", oneLine.Replace(name))
	for _, f := range files {
		title := f.Title
		if f.Artist != "" {
			title = f.Artist + " - " + title
		}
		length := -1
		if f.Duration > 0 {
			length = int(math.Round(f.Duration))
		}
		path := f.Path
		if full {
			path = filepath.Join(f.MusicFolder, filepath.FromSlash(f.Path))
		} else if path != strings.TrimSpace(path) || strings.HasPrefix(path, "#") ||
			strings.HasPrefix(strings.ToLower(path), "file:") || strings.Contains(path, "://") {
			// Otherwise, it would be taken for a comment or an address.
			path = "./" + path
		}
		fmt.Fprintf(&b, "#EXTINF:%d,%s\n%s\n", length, oneLine.Replace(title), oneLine.Replace(path))
	}
	return b.Bytes()
}
