package sim

import (
	"bytes"
	"encoding/binary"
	"strconv"
	"time"
)

// sniffSize is how much of a file identify gets to see. It is enough for the headers of a WAV file
// with some tags, and comes quickly even from a slow station.
const sniffSize = 512

// mediaFormat is what a receiver finds out about media from its first bytes.
type mediaFormat struct {
	// name is the format in getSignalInfo, or "" if receivers can't play it.
	name       string
	sampleRate int
	// byteRate is known only for WAV.
	byteRate int
	// duration is 0 when the file doesn't tell.
	duration time.Duration
}

// identify recognizes the formats that receivers play. size is the length of the file, or 0.
func identify(head []byte, size int64) mediaFormat {
	switch {
	case bytes.HasPrefix(head, []byte("RIFF")) && len(head) > 12 && string(head[8:12]) == "WAVE":
		return readWAV(head, size)
	case bytes.HasPrefix(head, []byte("fLaC")):
		return readFLAC(head)
	case bytes.HasPrefix(head, []byte("ID3")):
		return mediaFormat{name: "MP3"}
	case len(head) > 1 && head[0] == 0xFF && head[1]&0xF6 == 0xF0:
		return mediaFormat{name: "AAC"}
	case len(head) > 1 && head[0] == 0xFF && head[1]&0xE0 == 0xE0:
		return mediaFormat{name: "MP3"}
	case len(head) > 8 && string(head[4:8]) == "ftyp":
		return mediaFormat{name: "AAC"}
	case bytes.HasPrefix(head, []byte("FORM")) && len(head) > 12 && bytes.HasPrefix(head[8:], []byte("AIF")):
		return mediaFormat{name: "AIFF"}
	case bytes.HasPrefix(head, []byte("DSD ")), bytes.HasPrefix(head, []byte("FRM8")):
		return mediaFormat{name: "DSD"}
	case bytes.HasPrefix(head, []byte{0x30, 0x26, 0xB2, 0x75}):
		return mediaFormat{name: "WMA"}
	default:
		return mediaFormat{}
	}
}

const (
	wavPCM        = 1
	wavExtensible = 0xFFFE
)

// readWAV walks the chunks up to the sound.
func readWAV(head []byte, size int64) mediaFormat {
	var f mediaFormat
	for at := 12; at+8 <= len(head); {
		id, length := string(head[at:at+4]), int64(binary.LittleEndian.Uint32(head[at+4:]))
		body := head[at+8:]
		switch {
		case id == "fmt " && len(body) >= 16:
			if tag := binary.LittleEndian.Uint16(body); tag != wavPCM && tag != wavExtensible {
				return mediaFormat{}
			}
			f.name = "WAV"
			f.sampleRate = int(binary.LittleEndian.Uint32(body[4:]))
			f.byteRate = int(binary.LittleEndian.Uint32(body[8:]))
		case id == "data":
			f.duration = f.lasting(soundLength(length, size, int64(at+8)))
			return f
		}
		if length > int64(len(head)) {
			break
		}
		// Chunks are padded to an even length.
		at += 8 + int(length+length%2)
	}
	return f
}

// soundLength doesn't trust the length in the header if it goes past the end of the file. Programs
// that write to a stream put a placeholder there.
func soundLength(length, size, start int64) int64 {
	if size > start {
		return min(length, size-start)
	}
	if length >= 1<<31-1 {
		return 0
	}
	return length
}

func (f mediaFormat) lasting(length int64) time.Duration {
	if f.byteRate == 0 {
		return 0
	}
	return time.Duration(float64(length) / float64(f.byteRate) * float64(time.Second))
}

// readFLAC reads the STREAMINFO block, which always comes first.
func readFLAC(head []byte) mediaFormat {
	f := mediaFormat{name: "FLAC"}
	if len(head) < 26 {
		return f
	}
	// 20 bits sample rate, 3 bits channels, 5 bits depth, 36 bits number of samples.
	info := binary.BigEndian.Uint64(head[18:26])
	f.sampleRate = int(info >> 44)
	if samples := info & (1<<36 - 1); f.sampleRate > 0 {
		f.duration = time.Duration(float64(samples) / float64(f.sampleRate) * float64(time.Second))
	}
	return f
}

// rateText writes the sample rate like getSignalInfo, such as "44.1 kHz".
func (f mediaFormat) rateText() string {
	if f.sampleRate == 0 {
		return "---"
	}
	return strconv.FormatFloat(float64(f.sampleRate)/1000, 'f', -1, 64) + " kHz"
}
