package media

import (
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/ethanpil/yamusi/internal/store"
)

// Listener is a zone that will hear a song.
type Listener struct {
	ReceiverID string
	// Model is the receiver's own model name, such as RX-A6A.
	Model string
	// Zone is the receiver's own name for the zone, such as main or zone2.
	Zone string
	// FollowsMain is true if the zone gets Main's sound inside the receiver (party mode or main
	// sync), and not from the network player itself.
	FollowsMain bool
}

// Format is how a song is sent to receivers.
type Format struct {
	// Original is true if the file is sent as it is.
	Original bool
	// Extension is the type of the file, without a dot.
	Extension string
	// SampleRate and BitDepth are 0 if they are unknown or don't apply.
	SampleRate int
	BitDepth   int
}

// MIME is the format's media type.
func (f Format) MIME() string { return mimeTypes[f.Extension] }

const (
	maxLossyRate = 48_000
	maxALACRate  = 96_000
	// maxSharedRate is the highest rate that reaches linked receivers and an RX-A6A's other zones.
	maxSharedRate = 192_000
	// minAACBitrate is the slowest AAC that is sent untouched, in kbit/s. Below it, the file may be
	// HE-AAC, which not every receiver decodes, and the library doesn't tell the two apart.
	minAACBitrate = 96
)

// limits are what one receiver, or a set of them, can play. What all models have in common isn't in
// here: ALAC to 96 kHz, and MP3, AAC, and WMA to 48 kHz.
type limits struct {
	// lossless is the highest sample rate of WAV, AIFF, and FLAC.
	lossless int
	dsd      bool
}

// models holds the receivers we know, by the start of the model name, because some regions add a
// letter. See docs/musiccast-notes.md for the sources.
var models = map[string]limits{
	"RX-S602": {lossless: 192_000, dsd: true},
	"RX-A6A":  {lossless: 384_000, dsd: true},
}

// unknownModel fits every MusicCast device that we know of.
var unknownModel = limits{lossless: 192_000}

func limitsOf(model string) limits {
	for prefix, l := range models {
		if strings.HasPrefix(strings.ToUpper(model), prefix) {
			return l
		}
	}
	return unknownModel
}

// commonLimits returns what all listeners can hear.
func commonLimits(listeners []Listener) limits {
	if len(listeners) == 0 {
		return unknownModel
	}
	common := limits{lossless: 384_000, dsd: true}
	shared := false
	for _, l := range listeners {
		own := limitsOf(l.Model)
		common.lossless = min(common.lossless, own.lossless)
		common.dsd = common.dsd && own.dsd
		otherZone := l.Zone != "main" && !l.FollowsMain
		shared = shared || otherZone || l.ReceiverID != listeners[0].ReceiverID
	}
	if shared {
		// DSD and the highest rates play only in the Main zone of the receiver that fetches them.
		common.lossless = min(common.lossless, maxSharedRate)
		common.dsd = false
	}
	return common
}

// pcmRates are the sample rates that receivers list in their manuals.
var pcmRates = []int{32_000, 44_100, 48_000, 88_200, 96_000, 176_400, 192_000, 352_800, 384_000}

// dsdRates are DSD64, 128, and 256. FFmpeg counts in bytes instead of bits, so some tools report an
// eighth.
var dsdRates = []int{2_822_400, 5_644_800, 11_289_600, 352_800, 705_600, 1_411_200}

// Choose decides how to send a song so that every listener can play it. It prefers the original file.
// When something about the file is unknown or unusual, it converts, because a receiver that fails
// stays silent. The result of a conversion is always FLAC with two channels.
func Choose(track store.TrackFile, listeners []Listener) Format {
	l := commonLimits(listeners)
	extension := originalType(track)
	if playable(extension, track, l) {
		return Format{Original: true, Extension: extension, SampleRate: track.SampleRate, BitDepth: track.BitDepth}
	}
	return converted(track, l)
}

// originalType returns the extension to send the file under, or "" if no receiver plays such files.
// It needs both the codec and the container: FLAC inside Ogg, for example, doesn't play.
func originalType(track store.TrackFile) string {
	codec := strings.ToLower(track.Format)
	pcm := strings.HasPrefix(codec, "pcm")
	aac := codec == "aac" || codec == "aac-lc" || codec == "aac_lc"
	extension := strings.TrimPrefix(strings.ToLower(filepath.Ext(track.Path)), ".")
	switch extension {
	case "flac", "mp3":
		if codec == extension {
			return extension
		}
	case "wav", "wave":
		if pcm || codec == "wav" {
			return "wav"
		}
	case "aif", "aiff":
		if pcm || codec == "aiff" {
			return "aiff"
		}
	case "m4a", "m4b", "mp4":
		if aac || codec == "alac" {
			return "m4a"
		}
	case "aac":
		if aac {
			return "aac"
		}
	case "wma":
		// Not the Pro, Lossless, and Voice variants.
		if slices.Contains([]string{"wma", "wma1", "wma2", "wmav1", "wmav2"}, codec) {
			return "wma"
		}
	case "dsf", "dff":
		if codec == extension || strings.HasPrefix(codec, "dsd") {
			return extension
		}
	}
	return ""
}

func playable(extension string, track store.TrackFile, l limits) bool {
	// The network player has two channels.
	if extension == "" || track.Channels < 1 || track.Channels > 2 {
		return false
	}
	if extension == "dsf" || extension == "dff" {
		return l.dsd && slices.Contains(dsdRates, track.SampleRate)
	}
	if !slices.Contains(pcmRates, track.SampleRate) {
		return false
	}
	switch {
	case extension == "flac", extension == "wav", extension == "aiff":
		// 32 bits can also mean floating point, which receivers don't play. The library doesn't tell
		// the two apart, and nobody hears the difference to 24.
		return track.SampleRate <= l.lossless && (track.BitDepth == 16 || track.BitDepth == 24)
	case strings.EqualFold(track.Format, "alac"):
		return track.SampleRate <= maxALACRate && (track.BitDepth == 16 || track.BitDepth == 24)
	case extension == "m4a", extension == "aac":
		return track.SampleRate <= maxLossyRate && track.Bitrate >= minAACBitrate
	default:
		return track.SampleRate <= maxLossyRate
	}
}

// converted returns the best FLAC for the listeners. It keeps the sample rate if it can, which makes
// converting from a lossless format lossless too.
func converted(track store.TrackFile, l limits) Format {
	f := Format{Extension: "flac", SampleRate: track.SampleRate, BitDepth: 24}
	dsd := originalType(track) == "dsf" || originalType(track) == "dff" || track.BitDepth == 1
	keep := !dsd && slices.Contains(pcmRates, track.SampleRate) && track.SampleRate <= l.lossless
	if !keep {
		f.SampleRate = baseRate(track.SampleRate)
	}
	// Lossy formats have no bit depth, and gain nothing from 24 bits.
	if !dsd && (track.BitDepth == 0 || track.BitDepth == 16 && keep) {
		f.BitDepth = 16
	}
	return f
}

// baseRate returns the rate that every receiver plays, in the same family: 44.1 kHz for its multiples
// and 48 kHz for everything else.
func baseRate(rate int) int {
	if rate > 0 && rate%11_025 == 0 {
		return 44_100
	}
	return 48_000
}

// renditionOf returns how to send a song from a position on.
//
// Receivers can't seek in what they are pushed, so seeking and resuming use an address that starts
// later. MP3 can be cut between its frames, which is fast and leaves the sound as it is. Everything
// else becomes FLAC. From a lossless file, that loses nothing.
func renditionOf(track store.TrackFile, listeners []Listener, start time.Duration) (rendition, Format) {
	f := Choose(track, listeners)
	switch {
	case f.Original && start == 0:
		return rendition{mode: modeOriginal, extension: f.Extension}, f
	case f.Original && f.Extension == "mp3":
		f.Original = false
		return rendition{mode: modeCut, extension: f.Extension, start: start}, f
	case f.Original:
		f = converted(track, commonLimits(listeners))
	}
	return rendition{mode: modeConvert, extension: f.Extension, rate: f.SampleRate, depth: f.BitDepth, start: start}, f
}
