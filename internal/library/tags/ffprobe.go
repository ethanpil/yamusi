package tags

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/ethanpil/yamusi/internal/command"
	"github.com/ethanpil/yamusi/internal/library/deadline"
)

// probeResult is the part of FFprobe's JSON that is used. It writes most numbers as text.
type probeResult struct {
	Streams []struct {
		Codec      string            `json:"codec_name"`
		SampleRate string            `json:"sample_rate"`
		Channels   int               `json:"channels"`
		RawBits    string            `json:"bits_per_raw_sample"`
		Bits       int               `json:"bits_per_sample"`
		Duration   string            `json:"duration"`
		Tags       map[string]string `json:"tags"`
	} `json:"streams"`
	Format struct {
		Duration string            `json:"duration"`
		Bitrate  string            `json:"bit_rate"`
		Tags     map[string]string `json:"tags"`
	} `json:"format"`
}

// probeTags maps FFprobe's tag names, in upper case, to those that TagLib uses.
var probeTags = map[string]string{"TRACK": "TRACKNUMBER", "DISC": "DISCNUMBER", "ALBUM_ARTIST": "ALBUMARTIST"}

// probe asks FFprobe about a file.
func (r *Reader) probe(ctx context.Context, path string) (Info, error) {
	ctx, cancel := context.WithTimeoutCause(ctx, r.limit, deadline.ErrExceeded)
	defer cancel()
	cmd := command.New(ctx, r.ffprobe, "-v", "error",
		// The file's name and content must not make FFprobe open anything else.
		"-protocol_whitelist", "file",
		"-select_streams", "a:0",
		"-show_entries", "format=duration,bit_rate:format_tags:"+
			"stream=codec_name,sample_rate,channels,bits_per_raw_sample,bits_per_sample,duration:stream_tags",
		"-of", "json", "file:"+path)
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil && ctx.Err() != nil {
		// The error would only say that the process was killed.
		return Info{}, fmt.Errorf("run ffprobe: %w", context.Cause(ctx))
	}
	if err != nil {
		if exit, ok := errors.AsType[*exec.ExitError](err); ok {
			err = fmt.Errorf("%w: %s", err, strings.TrimSpace(shorten(string(exit.Stderr))))
		}
		return Info{}, fmt.Errorf("run ffprobe: %w", err)
	}
	var result probeResult
	if err := json.Unmarshal(out, &result); err != nil {
		return Info{}, fmt.Errorf("read ffprobe's answer: %w", err)
	}
	if len(result.Streams) == 0 {
		return Info{}, errors.New("ffprobe found no audio")
	}
	return result.info(path), nil
}

func (p probeResult) info(path string) Info {
	stream := p.Streams[0]
	info := fromTags(p.tags())
	info.Format = probedCodec(stream.Codec, path)
	info.SampleRate = int(decimal(stream.SampleRate))
	info.Channels = stream.Channels
	info.Bitrate = int(decimal(p.Format.Bitrate) / 1000)
	info.Duration = decimal(p.Format.Duration)
	if info.Duration == 0 {
		info.Duration = decimal(stream.Duration)
	}
	if info.BitDepth = int(decimal(stream.RawBits)); info.BitDepth == 0 {
		info.BitDepth = stream.Bits
	}
	return info
}

// tags merges the tags of the stream, where Ogg has them, with those of the file.
func (p probeResult) tags() map[string][]string {
	all := maps.Clone(p.Streams[0].Tags)
	if all == nil {
		all = map[string]string{}
	}
	maps.Copy(all, p.Format.Tags)
	out := make(map[string][]string, len(all))
	for name, value := range all {
		name = strings.ToUpper(name)
		if known, ok := probeTags[name]; ok {
			name = known
		}
		out[name] = []string{value}
	}
	return out
}

// probedCodec turns FFmpeg's codec names into those of Info.Format.
func probedCodec(codec, path string) string {
	switch {
	case strings.HasPrefix(codec, "pcm_"):
		if ext := strings.ToLower(filepath.Ext(path)); ext == ".aif" || ext == ".aiff" {
			return "aiff"
		}
		return "wav"
	case strings.HasPrefix(codec, "dsd_"):
		return "dsd"
	case codec == "wmav1", codec == "wmav2":
		return "wma"
	default:
		return codec
	}
}

// decimal reads a number, or returns 0 for "N/A" and nonsense.
func decimal(s string) float64 {
	n, err := strconv.ParseFloat(s, 64)
	if err != nil || !(n >= 0 && n < 1e12) { // Written so that NaN fails too.
		return 0
	}
	return n
}
