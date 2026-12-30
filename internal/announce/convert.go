package announce

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/ethanpil/yamusi/internal/command"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/store"
)

const (
	// MaxSize is how many bytes an upload can have, and maxLength how long it can be.
	MaxSize   = 50 << 20
	maxLength = 10 * time.Minute

	extension = ".flac"
	// maxStored is more than a recording of maxLength can have after the conversion.
	maxStored = 160 << 20
	rate      = 48_000
	// convertTime is how long one recording may take. A small computer needs a few seconds.
	convertTime = 3 * time.Minute

	// loudness is the target in LUFS. It is that of streaming services, so an announcement is about as loud as music.
	loudness = -16.0
	// maxGain is how much quieter recordings are raised, in dB. More would raise mostly noise.
	maxGain = 30.0
	// silent is the loudness of silence.
	silent = -69.0
	// noSpace is what FFmpeg says about a full disk.
	noSpace = "No space left on device"
)

// inputs are the formats that FFmpeg may read. Playlists aren't among them, because they can name other files.
const inputs = "matroska,webm,mov,mp4,m4a,3gp,3g2,mj2,mp3,wav,flac,ogg,aac,aiff"

var (
	errUnreadable = invalid("this isn't a recording that yamusi can read. Choose another file")
	errTooBig     = invalid("this is too big. Choose a smaller file")
	errTooLong    = invalid("this is too long. Announcements can be 10 minutes long")
	errSilent     = invalid("this recording is silent. Check your microphone")
)

// ErrCutOff means that an upload didn't arrive completely. The file is fine, so sending it again can work.
var ErrCutOff = errors.New("the upload stopped halfway")

// Add converts a recording and keeps it. Without a name, it is deleted later, unless someone gives it one.
func (s *Service) Add(ctx context.Context, name string, audio io.Reader) (model.Announcement, error) {
	name, err := store.CheckAnnouncementName(name)
	if err != nil {
		return model.Announcement{}, err
	}
	a, err := s.convert(ctx, audio, MaxSize, true)
	if err != nil {
		return model.Announcement{}, err
	}
	a.Name = name
	file := a.File
	if a, err = s.Store.AddAnnouncement(ctx, a); err != nil {
		s.remove(file)
		return model.Announcement{}, err
	}
	if name != "" {
		s.OnChange()
	}
	return view(a), nil
}

// convert reads a recording of at most limit bytes, and writes it into the directory. With level, it changes how loud it
// is.
func (s *Service) convert(ctx context.Context, audio io.Reader, limit int64, level bool) (a store.Announcement, err error) {
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return a, fmt.Errorf("save an announcement: %w", err)
	}
	upload, err := os.CreateTemp(s.dir, "upload-*")
	if err != nil {
		return a, fmt.Errorf("save an announcement: %w", err)
	}
	defer func() { _ = os.Remove(upload.Name()) }() // Otherwise, a later start deletes it.
	size, err := io.Copy(upload, io.LimitReader(audio, limit+1))
	err = errors.Join(err, upload.Close())
	if _, disk := errors.AsType[*os.PathError](err); err != nil && !disk {
		return a, ErrCutOff
	}
	switch {
	case err != nil:
		return a, fmt.Errorf("save an announcement: %w", err)
	case size > limit:
		return a, errTooBig
	}
	select {
	case s.converting <- struct{}{}:
		defer func() { <-s.converting }()
	case <-ctx.Done():
		return a, ctx.Err()
	}
	ctx, cancel := context.WithTimeout(ctx, convertTime)
	defer cancel()
	gain := 0.0
	if level {
		if gain, err = s.gain(ctx, upload.Name()); err != nil {
			return a, err
		}
	}
	a.File = newFileName()
	path := filepath.Join(s.dir, a.File)
	// The limiter keeps peaks from clipping after the gain.
	filter := "volume=" + strconv.FormatFloat(gain, 'f', 2, 64) + "dB,alimiter=limit=0.9:level=false"
	if !level {
		filter = "anull"
	}
	_, err = s.ffmpeg(ctx, upload.Name(), filter, "-c:a", "flac", "-sample_fmt", "s16", "-f", "flac", "-y", "file:"+path)
	if err == nil {
		a.Duration, err = flacLength(path)
	}
	if err == nil && a.Duration > maxLength {
		err = errTooLong
	}
	if err != nil {
		s.remove(a.File)
		return store.Announcement{}, err
	}
	return a, nil
}

// gain measures how loud a recording is, and returns by how many dB to change that.
func (s *Service) gain(ctx context.Context, path string) (float64, error) {
	// The measurement needs some length. Its last value is about everything.
	out, err := s.ffmpeg(ctx, path, "apad=whole_dur=1,ebur128=metadata=1,ametadata=mode=print:key=lavfi.r128.I:file=-", "-f", "null", "-")
	if err != nil {
		return 0, err
	}
	const key = "lavfi.r128.I="
	i := bytes.LastIndex(out, []byte(key))
	if i < 0 {
		return 0, errUnreadable // There is no sound in it.
	}
	text, _, _ := strings.Cut(string(out[i+len(key):]), "\n")
	loud, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
	if err != nil {
		return 0, fmt.Errorf("measure an announcement: %w", err)
	}
	if math.IsNaN(loud) || loud < silent {
		return 0, errSilent
	}
	return min(loudness-loud, maxGain), nil
}

// ffmpeg reads the first audio stream of a file, a second more than allowed, and returns what FFmpeg prints.
func (s *Service) ffmpeg(ctx context.Context, path, filter string, output ...string) ([]byte, error) {
	// Two channels from the start, because mixing others down changes how loud it is.
	filter = "aformat=channel_layouts=stereo," + filter
	args := []string{
		"-hide_banner", "-nostdin", "-loglevel", "error", "-protocol_whitelist", "file", "-format_whitelist", inputs,
		"-i", "file:" + path, "-map", "0:a:0", "-map_metadata", "-1", "-map_chapters", "-1",
		"-t", strconv.Itoa(int(maxLength.Seconds()) + 1), "-af", filter, "-ar", strconv.Itoa(rate),
	}
	cmd := command.New(ctx, s.FFmpeg, append(args, output...)...)
	cmd.WaitDelay = 2 * time.Second
	var messages bytes.Buffer
	cmd.Stderr = &messages
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, fmt.Errorf("convert an announcement: %w", ctx.Err())
	}
	if _, refused := errors.AsType[*exec.ExitError](err); refused {
		text := messages.String()
		if strings.Contains(text, noSpace) { // The recording is fine. Without this, a restore would say that the backup is damaged.
			return nil, fmt.Errorf("convert an announcement: %w", syscall.ENOSPC)
		}
		s.Log.Info("FFmpeg can't read a recording", "messages", text[:min(len(text), 2000)])
		return nil, errUnreadable
	}
	if err != nil {
		return nil, fmt.Errorf("start FFmpeg: %w", err)
	}
	return out, nil
}

// flacLength reads the length from the start of a file that FFmpeg wrote. Recordings of browsers don't say theirs.
func flacLength(path string) (time.Duration, error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, fmt.Errorf("read an announcement: %w", err)
	}
	defer file.Close()
	// "fLaC", the head of the first block, and 10 bytes about its frames come before the rate and the length.
	head := make([]byte, 26)
	if _, err := io.ReadFull(file, head); err != nil || string(head[:4]) != "fLaC" {
		return 0, errUnreadable
	}
	bits := binary.BigEndian.Uint64(head[18:])
	hz, samples := bits>>44, bits&(1<<36-1)
	if hz == 0 || samples == 0 {
		return 0, errUnreadable
	}
	return time.Duration(float64(samples) / float64(hz) * float64(time.Second)), nil
}
