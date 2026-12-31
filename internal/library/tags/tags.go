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
	"sync"
	"time"
	"unicode/utf8"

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

var (
	// ErrStuck means that nothing is known about the file, because others are the problem.
	ErrStuck = errors.New("too many files keep TagLib busy")
	// ErrBusy means that an earlier try to read the file still runs.
	ErrBusy = errors.New("TagLib is still busy with this file")
)

// Info is what a file says about itself. Empty and zero values mean "not known". Texts in old encodings can be
// garbled, which the store repairs, because it takes all songs of a directory.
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

	mu      sync.Mutex
	running map[*call]bool
}

// file tells one content of a file from another.
type file struct {
	path    string
	size    int64
	modTime int64 // In nanoseconds.
}

// call is one of TagLib.
type call struct {
	file  file
	start time.Time
	// left means that nobody waits for it anymore. Reader.mu guards it.
	left bool
}

// NewReader returns a reader. ffprobe is a program name or path.
func NewReader(ffprobe string, log *slog.Logger) *Reader {
	return &Reader{ffprobe: ffprobe, log: log, limit: readLimit, running: map[*call]bool{}}
}

// Read returns a file's tags and properties. The error is ErrUnreadable if the file is damaged or
// holds no audio. Other errors may go away, such as deadline.ErrExceeded if reading took too long.
func (r *Reader) Read(ctx context.Context, path string) (Info, error) {
	opened, err := r.checkOpens(ctx, path)
	if err != nil {
		return Info{}, fmt.Errorf("read %s: %w", path, err)
	}
	info, tagErr := guarded(ctx, r, opened, func() (Info, error) { return readTagLib(path) })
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
		if unfinished(tagErr) || unfinished(probeErr) {
			return Info{}, fmt.Errorf("read %s: %w", path, errors.Join(tagErr, probeErr))
		}
		// A share that disconnects meanwhile looks like damage to both programs.
		if _, err := r.checkOpens(ctx, path); err != nil {
			return Info{}, fmt.Errorf("read %s: %w", path, err)
		}
		// Neither program may have complained: noise can pass for audio without a sample rate.
		return Info{}, fmt.Errorf("read %s: %w", path, errors.Join(ErrUnreadable, tagErr, probeErr))
	}
	if tagErr != nil || probeErr != nil {
		r.log.Debug("read a song only partly", "file", path, "error", errors.Join(tagErr, probeErr))
	}
	return info, nil
}

// unfinished reports whether an error means that a program didn't get to judge the file. A missing
// FFprobe doesn't count, or every damaged file would be read again in each scan.
func unfinished(err error) bool {
	return errors.Is(err, deadline.ErrExceeded) || errors.Is(err, ErrStuck) || errors.Is(err, ErrBusy)
}

// Picture returns the picture inside a file, as it was embedded. It prefers the front cover. The
// result is empty if there is none.
func (r *Reader) Picture(ctx context.Context, path string) ([]byte, error) {
	opened, err := r.checkOpens(ctx, path)
	if err != nil {
		return nil, fmt.Errorf("read the picture in %s: %w", path, err)
	}
	picture, err := guarded(ctx, r, opened, func() ([]byte, error) {
		path, done, err := utf8Path(path)
		if err != nil {
			return nil, err
		}
		defer done()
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
func (r *Reader) checkOpens(ctx context.Context, path string) (file, error) {
	return deadline.Do(ctx, r.limit, func() (file, error) {
		f, err := os.Open(path)
		if err != nil {
			return file{}, err
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			return file{}, err
		}
		_, err = f.Read(make([]byte, 1))
		if errors.Is(err, io.EOF) {
			err = fmt.Errorf("%w: empty file", ErrUnreadable)
		}
		return file{path, info.Size(), info.ModTime().UnixNano()}, err
	})
}

// guarded runs a TagLib call with a time limit, and remembers the calls that were left behind. It
// refuses a file that one of them still works on. Otherwise a single file could use up maxStuck, a
// call in each scan.
func guarded[T any](ctx context.Context, r *Reader, f file, fn func() (T, error)) (T, error) {
	if err := r.refuse(f); err != nil {
		var none T
		return none, err
	}
	c := &call{file: f, start: time.Now()}
	value, err := deadline.Do(ctx, r.limit, func() (T, error) {
		r.mu.Lock()
		r.running[c] = true
		r.mu.Unlock()
		defer func() {
			r.mu.Lock()
			defer r.mu.Unlock()
			delete(r.running, c)
		}()
		return fn()
	})
	r.mu.Lock()
	defer r.mu.Unlock()
	c.left = true // It still runs if it took too long, or if ctx ended because someone stopped the scan.
	return value, err
}

// Busy reports whether TagLib still works on this content of a file, although nobody waits for it anymore.
func (r *Reader) Busy(path string, size int64, modTime time.Time) bool {
	f := file{path, size, modTime.UnixNano()}
	r.mu.Lock()
	defer r.mu.Unlock()
	for c := range r.running {
		if c.left && c.file == f {
			return true
		}
	}
	return false
}

func (r *Reader) refuse(f file) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	stuck := 0
	for c := range r.running {
		if c.left && c.file == f {
			return ErrBusy
		}
		if c.left && time.Since(c.start) >= r.limit { // The others may only need a moment.
			stuck++
		}
	}
	if stuck >= maxStuck {
		return ErrStuck
	}
	return nil
}

// utf8Path returns a path that TagLib can open. Its file system refuses names that aren't UTF-8, which
// old disks have, so those get a link with another name. done removes it.
func utf8Path(path string) (usable string, done func(), err error) {
	path, err = filepath.Abs(path)
	if err != nil || utf8.ValidString(path) {
		return path, func() {}, err
	}
	dir, err := os.MkdirTemp("", "yamusi-tags-")
	if err != nil {
		return "", nil, err
	}
	link := filepath.Join(dir, "song"+strings.ToValidUTF8(filepath.Ext(path), ""))
	if err := os.Symlink(path, link); err != nil {
		return "", nil, errors.Join(err, os.RemoveAll(dir))
	}
	return link, func() { _ = os.RemoveAll(dir) }, nil // The system cleans up what stays.
}

func readTagLib(path string) (Info, error) {
	path, done, err := utf8Path(path)
	if err != nil {
		return Info{}, err
	}
	defer done()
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
