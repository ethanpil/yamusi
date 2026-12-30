package media

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Ways to send something.
const (
	// modeOriginal is the file as it is.
	modeOriginal = "original"
	// modeCut is the original's data from a position on, without encoding it again.
	modeCut = "cut"
	// modeConvert is encoded by FFmpeg.
	modeConvert = "convert"
	// modeLive has no end.
	modeLive = "live"
	// modeArt is a picture.
	modeArt = "cover"
)

// rendition is the last part of an address. It holds everything that decides which bytes are sent, so
// an address always gives the same ones, even after the listeners change.
type rendition struct {
	mode string
	// extension has no dot. Receivers may choose a decoder by it.
	extension string
	rate      int
	depth     int
	// start is the position in the source at which it begins.
	start time.Duration
	// leadIn is silence before the sound.
	leadIn time.Duration
}

// String writes the rendition as a file name, such as original.flac or
// convert-48000-24-61500-0.flac. The times are milliseconds.
func (r rendition) String() string {
	switch r.mode {
	case modeCut, modeConvert:
		return fmt.Sprintf("%s-%d-%d-%d-%d.%s", r.mode, r.rate, r.depth,
			r.start.Milliseconds(), r.leadIn.Milliseconds(), r.extension)
	default:
		return r.mode + "." + r.extension
	}
}

// parseRendition is the reverse of String.
func parseRendition(name string) (r rendition, ok bool) {
	name, extension, _ := strings.Cut(name, ".")
	parts := strings.Split(name, "-")
	r = rendition{mode: parts[0], extension: extension}
	if len(parts) == 1 {
		return r, extension != ""
	}
	if len(parts) != 5 {
		return rendition{}, false
	}
	var numbers [4]int64
	for i, part := range parts[1:] {
		n, err := strconv.ParseInt(part, 10, 48)
		if err != nil || n < 0 {
			return rendition{}, false
		}
		numbers[i] = n
	}
	r.rate, r.depth = int(numbers[0]), int(numbers[1])
	r.start = time.Duration(numbers[2]) * time.Millisecond
	r.leadIn = time.Duration(numbers[3]) * time.Millisecond
	return r, extension != ""
}

// mimeTypes are the types that Yamaha receivers accept, by extension.
var mimeTypes = map[string]string{
	"flac": "audio/flac",
	"wav":  "audio/wav",
	"aiff": "audio/aiff",
	"mp3":  "audio/mpeg",
	"m4a":  "audio/mp4",
	"aac":  "audio/aac",
	"wma":  "audio/x-ms-wma",
	"dsf":  "audio/x-dsf",
	"dff":  "audio/x-dff",
	"jpg":  "image/jpeg",
}
