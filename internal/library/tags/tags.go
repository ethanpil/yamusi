// Package tags reads tags, audio properties, and pictures from audio files. It never writes.
//
// TagLib does the work, compiled to WebAssembly, so a damaged file can't harm the program. FFprobe
// fills in what TagLib can't tell. It is optional.
package tags

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"go.senan.xyz/taglib"

	"github.com/ethanpil/yamusi/internal/library/deadline"
)

const (
	// readLimit is generous, because sleeping disks and slow shares take a while to answer.
	readLimit = 30 * time.Second
	// maxStuck is how many files TagLib may be stuck on. It can't be interrupted, so each keeps a
	// processor core busy. Beyond that, only FFprobe is used until one of them ends.
	maxStuck = 3
)

// ErrUnreadable means that a file could be opened, but holds no audio that anything here
// understands. Trying again only helps once the file changes.
var ErrUnreadable = errors.New("not a readable audio file")

var errStuck = errors.New("too many damaged files keep TagLib busy")

// Info is what a file says about itself. Empty and zero values mean "not known".
type Info struct {
	Title       string
	Artist      string
	AlbumArtist string
	Album       string
	Genres      []string
	Compilation bool
	Year        int
	Disc        int
	Number      int

	Duration float64 // seconds
	// Format is the lowercase name of the codec: flac, mp3, aac, alac, wav, aiff, wma, wmapro,
	// wmalossless, vorbis, opus, dsd, ape, wavpack, or FFprobe's name for a rarer one. It doesn't
	// tell the container: FLAC inside Ogg is also "flac".
	Format     string
	SampleRate int
	BitDepth   int
	Channels   int
	Bitrate    int // kbit/s
	HasArt     bool
}

// complete reports whether nothing important is left to ask FFprobe.
func (i Info) complete() bool { return i.Format != "" && i.SampleRate > 0 && i.Duration > 0 }

// playable reports whether the file seems to hold audio at all.
func (i Info) playable() bool { return i.Format != "" && i.SampleRate > 0 }

// Reader reads audio files. It is safe for concurrent use.
type Reader struct {
	ffprobe string
	log     *slog.Logger
	limit   time.Duration
	stuck   atomic.Int32
}

// NewReader returns a reader. ffprobe is a program name or path.
func NewReader(ffprobe string, log *slog.Logger) *Reader {
	return &Reader{ffprobe: ffprobe, log: log, limit: readLimit}
}

// Read returns a file's tags and properties. The error is ErrUnreadable if the file is damaged or
// holds no audio. Other errors are about reaching the file, and may go away.
func (r *Reader) Read(ctx context.Context, path string) (Info, error) {
	if err := r.checkOpens(ctx, path); err != nil {
		return Info{}, fmt.Errorf("read %s: %w", path, err)
	}
	info, tagErr := guarded(ctx, r, func() (Info, error) { return readTagLib(path) })
	if ctx.Err() != nil {
		return Info{}, context.Cause(ctx)
	}
	if tagErr == nil && info.complete() {
		return info, nil
	}
	probed, probeErr := r.probe(ctx, path)
	if ctx.Err() != nil {
		return Info{}, context.Cause(ctx)
	}
	if probeErr == nil {
		info = info.filledFrom(probed)
	}
	if !info.playable() {
		// Neither program may have complained: noise can pass for audio without a sample rate.
		return Info{}, fmt.Errorf("read %s: %w", path, errors.Join(ErrUnreadable, tagErr, probeErr))
	}
	if tagErr != nil || probeErr != nil {
		r.log.Debug("read a song only partly", "file", path, "error", errors.Join(tagErr, probeErr))
	}
	return info, nil
}

// Picture returns the picture inside a file, as it was embedded. It prefers the front cover. The
// result is empty if there is none.
func (r *Reader) Picture(ctx context.Context, path string) ([]byte, error) {
	if err := r.checkOpens(ctx, path); err != nil {
		return nil, fmt.Errorf("read the picture in %s: %w", path, err)
	}
	picture, err := guarded(ctx, r, func() ([]byte, error) {
		props, err := taglib.ReadProperties(path)
		if err != nil || len(props.Images) == 0 {
			return nil, err
		}
		return taglib.ReadImageOptions(path, frontCover(props.Images))
	})
	if err != nil {
		return nil, fmt.Errorf("read the picture in %s: %w", path, err)
	}
	return picture, nil
}

func frontCover(images []taglib.ImageDesc) int {
	for i, image := range images {
		if strings.EqualFold(image.Type, "Front Cover") {
			return i
		}
	}
	return 0
}

// checkOpens tells files that can't be reached from damaged ones, which TagLib doesn't.
func (r *Reader) checkOpens(ctx context.Context, path string) error {
	_, err := deadline.Do(ctx, r.limit, func() (struct{}, error) {
		f, err := os.Open(path)
		if err != nil {
			return struct{}{}, err
		}
		defer f.Close()
		_, err = f.Read(make([]byte, 1))
		if errors.Is(err, io.EOF) {
			err = fmt.Errorf("%w: empty file", ErrUnreadable)
		}
		return struct{}{}, err
	})
	return err
}

// guarded runs a TagLib call with a time limit, and counts the calls that were left behind.
func guarded[T any](ctx context.Context, r *Reader, fn func() (T, error)) (T, error) {
	var none T
	if r.stuck.Load() >= maxStuck {
		return none, errStuck
	}
	// The call and the one waiting for it agree here on whether it was left behind.
	const running, finished, abandoned = 0, 1, 2
	var state atomic.Int32
	value, err := deadline.Do(ctx, r.limit, func() (T, error) {
		defer func() {
			if !state.CompareAndSwap(running, finished) {
				r.stuck.Add(-1)
			}
		}()
		return fn()
	})
	if errors.Is(err, deadline.ErrExceeded) {
		// Counted first, so that the call can't take itself off before.
		r.stuck.Add(1)
		if !state.CompareAndSwap(running, abandoned) {
			r.stuck.Add(-1)
		}
	}
	return value, err
}

func readTagLib(path string) (Info, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return Info{}, err
	}
	tags, err := taglib.ReadTags(path)
	if err != nil {
		return Info{}, err
	}
	props, err := taglib.ReadProperties(path)
	if err != nil {
		return Info{}, err
	}
	info := fromTags(tags)
	info.Format = codecName(props.Format, props.InnerCodec)
	info.Duration = props.Length.Seconds()
	info.SampleRate = int(props.SampleRate)
	info.BitDepth = int(props.BitDepth)
	info.Channels = int(props.Channels)
	info.Bitrate = int(props.BitRate)
	info.HasArt = len(props.Images) > 0
	return info, nil
}

// codecName turns TagLib's names into those of Info.Format. It returns nothing for a container
// whose content TagLib doesn't know, so that FFprobe is asked.
func codecName(format, inner string) string {
	switch format {
	case "mpeg":
		return "mp3"
	case "mp4", "ogg":
		return inner
	case "asf":
		switch inner {
		case "wma1", "wma2":
			return "wma"
		case "wma9pro":
			return "wmapro"
		case "wma9lossless":
			return "wmalossless"
		}
		return ""
	case "wav", "aiff":
		if inner == "pcm" {
			return format
		}
		return ""
	case "dsf", "dsdiff":
		return "dsd"
	default:
		return format
	}
}

// filledFrom adds what i lacks from another reading of the same file.
func (i Info) filledFrom(other Info) Info {
	art := i.HasArt || other.HasArt
	fill(&i.Title, other.Title)
	fill(&i.Artist, other.Artist)
	fill(&i.AlbumArtist, other.AlbumArtist)
	fill(&i.Album, other.Album)
	if len(i.Genres) == 0 {
		i.Genres = other.Genres
	}
	fill(&i.Compilation, other.Compilation)
	fill(&i.Year, other.Year)
	fill(&i.Disc, other.Disc)
	fill(&i.Number, other.Number)
	fill(&i.Duration, other.Duration)
	fill(&i.Format, other.Format)
	fill(&i.SampleRate, other.SampleRate)
	fill(&i.BitDepth, other.BitDepth)
	fill(&i.Channels, other.Channels)
	fill(&i.Bitrate, other.Bitrate)
	i.HasArt = art
	return i
}

func fill[T comparable](field *T, value T) {
	var zero T
	if *field == zero {
		*field = value
	}
}
