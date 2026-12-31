package tags

import (
	"bytes"
	"context"
	"errors"
	"image/color"
	"io/fs"
	"log/slog"
	"math"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.senan.xyz/taglib"

	"github.com/ethanpil/yamusi/internal/library/audiotest"
	"github.com/ethanpil/yamusi/internal/library/deadline"
)

func newReader() *Reader { return NewReader("ffprobe", slog.New(slog.DiscardHandler)) }

func TestReadCodecs(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg isn't installed, and this test makes its files with it")
	}
	tests := []struct {
		file, codec, format string
		rate, bits          int
		untagged            bool // FFmpeg can't write tags to this format.
	}{
		{file: "a.flac", codec: "flac", format: "flac", rate: 44100, bits: 16},
		{file: "a.mp3", codec: "libmp3lame", format: "mp3", rate: 44100},
		{file: "a.m4a", codec: "aac", format: "aac", rate: 44100},
		{file: "b.m4a", codec: "alac", format: "alac", rate: 44100, bits: 16},
		{file: "a.m4b", codec: "aac", format: "aac", rate: 44100},
		{file: "a.aac", codec: "aac", format: "aac", rate: 44100, untagged: true},
		{file: "a.ogg", codec: "libvorbis", format: "vorbis", rate: 44100},
		{file: "a.opus", codec: "libopus", format: "opus", rate: 48000},
		{file: "a.oga", codec: "flac", format: "flac", rate: 44100, bits: 16}, // TagLib gives no length.
		{file: "a.wma", codec: "wmav2", format: "wma", rate: 44100},
		{file: "a.wav", codec: "pcm_s24le", format: "wav", rate: 44100, bits: 24},
		{file: "b.wav", codec: "adpcm_ms", format: "adpcm_ms", rate: 44100, bits: 4}, // FFprobe names it.
		{file: "a.aiff", codec: "pcm_s16be", format: "aiff", rate: 44100, bits: 16, untagged: true},
		{file: "a.wv", codec: "wavpack", format: "wavpack", rate: 44100, bits: 16},
	}
	for _, tt := range tests {
		t.Run(tt.file, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), tt.file)
			args := []string{
				"-v", "error", "-f", "lavfi", "-i", "sine=440:duration=1:sample_rate=44100", "-c:a", tt.codec,
				"-metadata", "title=Song", "-metadata", "artist=Someone", "-metadata", "album=Record",
				"-metadata", "genre=Rock", "-metadata", "track=3/9", path,
			}
			if out, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
				t.Skipf("this ffmpeg can't write %s: %s", tt.codec, out)
			}
			got, err := newReader().Read(context.Background(), path)
			if err != nil {
				t.Fatal(err)
			}
			if got.Format != tt.format || got.SampleRate != tt.rate || got.BitDepth != tt.bits || got.Channels != 1 {
				t.Errorf("wrong properties: %+v", got)
			}
			if math.Abs(got.Duration-1) > 0.1 || got.Bitrate == 0 {
				t.Errorf("wrong length or bitrate: %+v", got)
			}
			if !tt.untagged && (got.Title != "Song" || got.Artist != "Someone" || got.Album != "Record" ||
				got.Number != 3 || !reflect.DeepEqual(got.Genres, []string{"Rock"})) {
				t.Errorf("wrong tags: %+v", got)
			}
		})
	}
}

// dsf returns a minimal DSD file: a tenth of a second of DSD64 in one channel.
func dsf() []byte {
	const rate, samples = 2822400, 282240
	data := make([]byte, 4096*9)
	var b bytes.Buffer
	le := func(size int, v uint64) {
		for i := range size {
			b.WriteByte(byte(v >> (8 * i)))
		}
	}
	b.WriteString("DSD ")
	le(8, 28)
	le(8, uint64(28+52+12+len(data)))
	le(8, 0)
	b.WriteString("fmt ")
	le(8, 52)
	for _, v := range []uint64{1, 0, 1, 1, rate, 1} {
		le(4, v)
	}
	le(8, samples)
	le(4, 4096)
	le(4, 0)
	b.WriteString("data")
	le(8, uint64(12+len(data)))
	b.Write(data)
	return b.Bytes()
}

func TestReadDSD(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.dsf")
	audiotest.File(t, path, dsf())
	got, err := newReader().Read(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	if got.Format != "dsd" || got.SampleRate != 2822400 || got.BitDepth != 1 || math.Abs(got.Duration-0.1) > 0.01 {
		t.Errorf("got %+v", got)
	}
}

func TestDamagedFilesAreErrorsAndNothingWorse(t *testing.T) {
	dir := t.TempDir()
	noise := make([]byte, 50_000)
	random := rand.New(rand.NewPCG(1, 2))
	for i := range noise {
		noise[i] = byte(random.Uint32())
	}
	for _, ext := range []string{"flac", "mp3", "m4a", "wma", "ogg", "opus", "wav", "aiff", "dsf", "dff", "ape", "wv", "aac"} {
		t.Run(ext, func(t *testing.T) {
			t.Parallel()
			for name, content := range map[string][]byte{"noise": noise, "zeros": make([]byte, 500_000), "text": []byte("not music"), "empty": nil} {
				path := filepath.Join(dir, name+"."+ext)
				audiotest.File(t, path, content)
				if info, err := newReader().Read(context.Background(), path); !errors.Is(err, ErrUnreadable) || strings.Contains(err.Error(), "%!") {
					t.Errorf("%s gave %+v, %v", name, info, err)
				}
			}
		})
	}
}

// Damage inside a file must never crash or hang the reader, whatever it makes of it.
func TestBitErrors(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "good.wav")
	audiotest.Song(t, good, map[string]string{"TITLE": "Song", "ARTIST": "Someone"})
	audiotest.Embed(t, good, audiotest.JPEG(t, 50, 50, color.White))
	content, err := os.ReadFile(good)
	if err != nil {
		t.Fatal(err)
	}
	random := rand.New(rand.NewPCG(3, 4))
	reader := newReader()
	reader.ffprobe = "none" // Starting a program for each would take long.
	for i := range 100 {
		bad := bytes.Clone(content)
		for range 20 {
			bad[random.IntN(len(bad))] = byte(random.Uint32())
		}
		path := filepath.Join(dir, "bad.wav")
		audiotest.File(t, path, bad[:random.IntN(len(bad))+1])
		start := time.Now()
		_, _ = reader.Read(context.Background(), path)
		_, _ = reader.Picture(context.Background(), path)
		if took := time.Since(start); took > 5*time.Second {
			t.Errorf("variant %d took %v", i, took)
		}
	}
}

func TestUnreachableIsNotDamaged(t *testing.T) {
	_, err := newReader().Read(context.Background(), filepath.Join(t.TempDir(), "gone.flac"))
	if !errors.Is(err, fs.ErrNotExist) || errors.Is(err, ErrUnreadable) {
		t.Errorf("got %v", err)
	}
}

func TestWorksWithoutFFprobe(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.wav")
	audiotest.Song(t, path, map[string]string{"TITLE": "Song"})
	info, err := NewReader("no-such-program", slog.New(slog.DiscardHandler)).Read(context.Background(), path)
	if err != nil || info.Title != "Song" || info.Format != "wav" {
		t.Errorf("got %+v, %v", info, err)
	}
}

// A file that takes too long may only be on a busy disk, so it must not count as damaged.
func TestTimeoutIsNotDamage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "damaged.flac")
	audiotest.File(t, path, []byte("not music"))
	hang := func(r *Reader) {
		opened, err := r.checkOpens(t.Context(), path)
		if err != nil {
			t.Fatal(err)
		}
		release := make(chan struct{})
		t.Cleanup(func() { close(release) })
		r.limit = time.Millisecond
		if _, err := guarded(t.Context(), r, opened, func() (int, error) { <-release; return 0, nil }); !errors.Is(err, deadline.ErrExceeded) {
			t.Fatalf("a hanging call gave %v", err)
		}
		r.limit = readLimit
	}
	t.Run("TagLib still busy", func(t *testing.T) {
		r := newReader()
		r.ffprobe = "no-such-program"
		hang(r)
		if _, err := r.Read(t.Context(), path); !errors.Is(err, ErrBusy) || errors.Is(err, ErrUnreadable) {
			t.Errorf("got %v", err)
		}
		// Another content at the same place is another file.
		audiotest.File(t, path, []byte("still not music"))
		if _, err := r.Read(t.Context(), path); !errors.Is(err, ErrUnreadable) {
			t.Errorf("after a change, got %v", err)
		}
	})
	t.Run("TagLib too slow", func(t *testing.T) {
		big := filepath.Join(t.TempDir(), "big.mp3")
		audiotest.File(t, big, make([]byte, 20<<20))
		r := newReader()
		r.ffprobe, r.limit = "no-such-program", 2*time.Millisecond
		if _, err := r.Read(t.Context(), big); !errors.Is(err, deadline.ErrExceeded) || errors.Is(err, ErrUnreadable) {
			t.Errorf("got %v", err)
		}
	})
	t.Run("FFprobe too slow", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("needs a shell script")
		}
		r := newReader()
		r.ffprobe = filepath.Join(t.TempDir(), "ffprobe")
		if err := os.WriteFile(r.ffprobe, []byte("#!/bin/sh\nexec sleep 60\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := readTagLib(path); err == nil { // Also starts TagLib, which takes a moment.
			t.Fatal("TagLib reads the file")
		}
		r.limit = time.Second
		if _, err := r.Read(t.Context(), path); !errors.Is(err, deadline.ErrExceeded) || errors.Is(err, ErrUnreadable) {
			t.Errorf("got %v", err)
		}
	})
}

func TestStuckFilesDontPileUp(t *testing.T) {
	r := newReader()
	r.limit = time.Millisecond
	release := make(chan struct{})
	hang := func() (int, error) { <-release; return 0, nil }
	for i := range maxStuck {
		f := file{path: strconv.Itoa(i)}
		if _, err := guarded(context.Background(), r, f, hang); !errors.Is(err, deadline.ErrExceeded) {
			t.Fatalf("a hanging call gave %v", err)
		}
		if _, err := guarded(context.Background(), r, f, hang); !errors.Is(err, ErrBusy) {
			t.Fatalf("the same file again gave %v", err)
		}
		if !r.Busy(f.path, 0, time.Unix(0, 0)) || r.Busy(f.path, 1, time.Unix(0, 0)) {
			t.Error("Busy doesn't know the file, or takes another content for it")
		}
	}
	if _, err := guarded(context.Background(), r, file{path: "other"}, hang); !errors.Is(err, ErrStuck) {
		t.Errorf("one more gave %v", err)
	}
	close(release)
	stuck := func() int {
		r.mu.Lock()
		defer r.mu.Unlock()
		return len(r.running)
	}
	for deadline := time.Now().Add(5 * time.Second); stuck() != 0; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("ended calls still count as stuck")
		}
	}
}

// Stopping a scan leaves the call behind that hangs. The next scan must not start another one for the file.
func TestStoppedCallsAreRemembered(t *testing.T) {
	r := newReader()
	release := make(chan struct{})
	defer close(release)
	for i := range maxStuck + 1 { // Such a call may only be slow, so it doesn't keep TagLib from other files.
		ctx, stop := context.WithCancel(t.Context())
		f := file{path: strconv.Itoa(i)}
		_, err := guarded(ctx, r, f, func() (int, error) { stop(); <-release; return 0, nil })
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("a stopped call gave %v", err)
		}
		if _, err := guarded(t.Context(), r, f, func() (int, error) { return 0, nil }); !errors.Is(err, ErrBusy) {
			t.Errorf("the same file again gave %v", err)
		}
	}
}

func TestPicturePrefersTheFrontCover(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.wav")
	audiotest.Song(t, path, nil)
	if picture, err := newReader().Picture(context.Background(), path); err != nil || len(picture) != 0 {
		t.Errorf("a file without pictures gave %d bytes, %v", len(picture), err)
	}
	back, front := audiotest.JPEG(t, 10, 10, color.Black), audiotest.JPEG(t, 20, 20, color.White)
	for i, picture := range []struct {
		kind string
		data []byte
	}{{"Back Cover", back}, {"Front Cover", front}} {
		if err := taglib.WriteImageOptions(path, picture.data, i, picture.kind, "", "image/jpeg"); err != nil {
			t.Fatal(err)
		}
	}
	got, err := newReader().Picture(context.Background(), path)
	if err != nil || !bytes.Equal(got, front) {
		t.Errorf("got %d bytes, %v", len(got), err)
	}
}

func TestFromTags(t *testing.T) {
	got := fromTags(map[string][]string{
		"TITLE": {" Song "}, "ARTIST": {"One", " ", "Two"}, "ALBUM ARTIST": {"Both"},
		"GENRE": {"Rock", "", "Pop"}, "COMPILATION": {"1"}, "DATE": {"0000"}, "ORIGINALDATE": {"1999-05-01"},
		"TRACKNUMBER": {"03/12"}, "DISCNUMBER": {"A"}, "ALBUM": {strings.Repeat("é", maxText)},
	})
	want := Info{
		Title: "Song", Artist: "One, Two", AlbumArtist: "Both", Album: strings.Repeat("é", maxText/2),
		Genres: []string{"Rock", "Pop"}, Compilation: true, Year: 1999, Number: 3,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v", got)
	}
}
