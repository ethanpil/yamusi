package media

import (
	"bufio"
	"bytes"
	"errors"
)

// Codecs that radio is sent in.
const (
	codecMP3 = "mp3"
	codecAAC = "aac"
)

// frame is the header of one MP3 or AAC (ADTS) frame. Streams of both are frames without anything
// around them, so they can be cut and joined between any two.
type frame struct {
	codec string
	rate  int
	mono  bool
	// size includes the header.
	size int
	// plain is true if every receiver decodes it.
	plain bool
}

// sameStream reports whether two frames can follow each other.
func (f frame) sameStream(other frame) bool {
	return f.codec == other.codec && f.rate == other.rate && f.mono == other.mono
}

const (
	frameHeaderSize = 7
	maxFrameSize    = 1<<13 - 1
)

// parseFrame reads a header of frameHeaderSize bytes.
func parseFrame(h []byte) (frame, bool) {
	if len(h) < frameHeaderSize || h[0] != 0xFF {
		return frame{}, false
	}
	if h[1]&0xF6 == 0xF0 {
		return parseADTS(h)
	}
	if h[1]&0xE0 == 0xE0 {
		return parseMP3(h)
	}
	return frame{}, false
}

var (
	// mp3Bitrates are in kbit/s, for MPEG-1 and for the lower sample rates of MPEG-2 and 2.5.
	mp3Bitrates = [2][16]int{
		{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 0},
		{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160, 0},
	}
	mp3Rates  = [4]int{44_100, 48_000, 32_000, 0}
	adtsRates = [16]int{96_000, 88_200, 64_000, 48_000, 44_100, 32_000, 24_000, 22_050, 16_000, 12_000, 11_025, 8_000, 7_350}
)

func parseMP3(h []byte) (frame, bool) {
	version, layer := h[1]>>3&3, h[1]>>1&3
	// Layer 3 has the number 1, and version 1 is reserved.
	if layer != 1 || version == 1 {
		return frame{}, false
	}
	f := frame{codec: codecMP3, rate: mp3Rates[h[2]>>2&3], mono: h[3]>>6 == 3, plain: version == 3}
	bitrates, samplesPerBit := mp3Bitrates[0], 144
	if version != 3 {
		bitrates, samplesPerBit = mp3Bitrates[1], 72
		f.rate /= 2
		if version == 0 {
			f.rate /= 2
		}
	}
	bitrate := bitrates[h[2]>>4]
	if bitrate == 0 || f.rate == 0 {
		return frame{}, false
	}
	padding := int(h[2] >> 1 & 1)
	f.size = samplesPerBit*bitrate*1000/f.rate + padding
	return f, true
}

func parseADTS(h []byte) (frame, bool) {
	const lowComplexity = 1
	channels := int(h[2]&1)<<2 | int(h[3]>>6)
	f := frame{
		codec: codecAAC,
		rate:  adtsRates[h[2]>>2&15],
		mono:  channels == 1,
		size:  int(h[3]&3)<<11 | int(h[4])<<3 | int(h[5]>>5),
	}
	if f.rate == 0 || f.size <= frameHeaderSize {
		return frame{}, false
	}
	// HE-AAC calls itself LC with half its real sample rate. So LC at 32 kHz or more is plain AAC.
	f.plain = h[2]>>6 == lowComplexity && f.rate >= 32_000 && f.rate <= maxLossyRate && (channels == 1 || channels == 2)
	return f, true
}

// frameReader reads whole frames and skips everything between them.
type frameReader struct {
	source *bufio.Reader
	// synced is true if the last frame ended where the next should begin.
	synced bool
}

// errNotFrames means that a stream isn't MP3 or AAC, or changed to something else.
var errNotFrames = errors.New("the station doesn't send MP3 or AAC")

// next returns the next frame. The data is valid until the next call.
func (r *frameReader) next() (frame, []byte, error) {
	for skipped := 0; skipped < sniffLimit; skipped++ {
		head, err := r.source.Peek(frameHeaderSize)
		if err != nil {
			return frame{}, nil, err
		}
		f, ok := parseFrame(head)
		if ok && !r.synced {
			// Sound can look like a header. Two in the right distance are no accident.
			ok = r.confirmed(f)
		}
		if !ok {
			r.synced = false
			_, _ = r.source.Discard(1) // Peek has read it already.
			continue
		}
		data, err := r.source.Peek(f.size)
		if err != nil {
			return frame{}, nil, err
		}
		data = bytes.Clone(data)
		_, _ = r.source.Discard(f.size) // Peek has read it already.
		r.synced = true
		return f, data, nil
	}
	return frame{}, nil, errNotFrames
}

func (r *frameReader) confirmed(f frame) bool {
	data, err := r.source.Peek(f.size + frameHeaderSize)
	if err != nil {
		return false
	}
	following, ok := parseFrame(data[f.size:])
	return ok && following.sameStream(f)
}

// sniff looks for MP3 or AAC at the start of a stream, without consuming anything.
func sniff(source *bufio.Reader) (frame, bool) {
	for size := 2 << 10; size <= source.Size(); size *= 2 {
		data, err := source.Peek(size)
		if bytes.HasPrefix(data, []byte("OggS")) || bytes.HasPrefix(data, []byte("fLaC")) {
			return frame{}, false
		}
		if f, ok := findFrame(data); ok {
			return f, true
		}
		if err != nil {
			return frame{}, false
		}
	}
	return frame{}, false
}

func findFrame(data []byte) (frame, bool) {
	for i := range data {
		f, ok := parseFrame(data[i:])
		if !ok || i+f.size >= len(data) {
			continue
		}
		if following, ok := parseFrame(data[i+f.size:]); ok && following.sameStream(f) {
			return f, true
		}
	}
	return frame{}, false
}
