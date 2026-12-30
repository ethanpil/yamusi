package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/library/audiotest"
	"github.com/ethanpil/yamusi/internal/store"
)

var mainZone = []Listener{{ReceiverID: "b", Model: "RX-S602", Zone: "main"}}

func (s *setup) track(t *testing.T, id string, start time.Duration) Item {
	t.Helper()
	item, err := s.Track(t.Context(), TrackRequest{
		ReceiverHost: "127.0.0.1", TrackID: id, Listeners: mainZone, Start: start, Tag: "item1",
	})
	if err != nil {
		t.Fatal(err)
	}
	return item
}

func TestOriginal(t *testing.T) {
	s := newSetup(t)
	track := s.addTrack(t, "a.flac", store.TrackFile{Format: "flac", SampleRate: 48_000, BitDepth: 16, Channels: 2, Duration: 2})
	want, err := os.ReadFile(track.Path)
	if err != nil {
		t.Fatal(err)
	}
	item := s.track(t, "a.flac", 0)
	if !item.Seekable || item.Size != track.Size || item.Duration != 2*time.Second || item.MIME != "audio/flac" ||
		!strings.HasSuffix(item.URL, "/original.flac") {
		t.Errorf("got %+v", item)
	}

	response, data := get(t, item.URL)
	if !bytes.Equal(data, want) {
		t.Error("the file was changed")
	}
	for name, value := range map[string]string{
		"Content-Type": "audio/flac", "X-Content-Duration": "2.000", "Accept-Ranges": "bytes",
		"transferMode.dlna.org": "Streaming", "contentFeatures.dlna.org": dlnaOriginal,
	} {
		if got := response.Header.Get(name); got != value {
			t.Errorf("%s: got %q", name, got)
		}
	}
	response, data = get(t, item.URL, "Range", "bytes=100-199")
	if response.StatusCode != http.StatusPartialContent || !bytes.Equal(data, want[100:200]) {
		t.Errorf("range: got %s with %d bytes", response.Status, len(data))
	}
	response, _ = get(t, item.URL, "Range", fmt.Sprintf("bytes=%d-", track.Size))
	if response.StatusCode != http.StatusRequestedRangeNotSatisfiable {
		t.Errorf("range after the end: got %s", response.Status)
	}
	response = request(t, http.MethodHead, item.URL)
	_ = response.Body.Close()
	if response.ContentLength != track.Size {
		t.Errorf("HEAD: got length %d", response.ContentLength)
	}

	eventually(t, "all fetches ended", func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.results) == 3
	})
	f := s.fetches[1]
	if len(s.fetches) != 3 || f.Kind != KindTrack || f.ID != "a.flac" || f.Tag != "item1" || f.Range != "bytes=100-199" ||
		!f.Remote.IsLoopback() || f.At.IsZero() {
		t.Errorf("reported %+v", s.fetches)
	}
	if s.results[0] != (FetchResult{Bytes: track.Size, Complete: true}) || s.results[1] != (FetchResult{Bytes: 100, Complete: true}) ||
		s.results[2].Complete {
		t.Errorf("reported %+v", s.results)
	}
}

func TestTrackThatIsGone(t *testing.T) {
	s := newSetup(t)
	track := song("gone.flac", "flac", 44_100, 16)
	track.Path = t.TempDir() + "/gone.flac"
	s.lib.tracks["1"] = track
	if response, _ := get(t, s.track(t, "1", 0).URL); response.StatusCode != http.StatusNotFound {
		t.Errorf("original: got %s", response.Status)
	}
	if response, _ := get(t, s.track(t, "1", time.Second).URL); response.StatusCode != http.StatusNotFound {
		t.Errorf("converted: got %s", response.Status)
	}
	track.Missing = true
	s.lib.tracks["1"] = track
	if _, err := s.Track(t.Context(), TrackRequest{TrackID: "1"}); !errors.Is(err, ErrUnavailable) {
		t.Errorf("got %v", err)
	}
	if _, err := s.Track(t.Context(), TrackRequest{TrackID: "2"}); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("got %v", err)
	}
}

func TestConversions(t *testing.T) {
	for _, test := range []struct {
		name  string
		track store.TrackFile
		args  []string
		start time.Duration
		want  probe
	}{
		{
			"a.opus", store.TrackFile{Format: "opus", SampleRate: 48_000, Channels: 2},
			[]string{"-c:a", "libopus"}, 0,
			probe{Codec: "flac", Rate: "48000", Channels: 2, Bits: "16", Duration: 6},
		},
		{
			"surround.flac", store.TrackFile{Format: "flac", SampleRate: 96_000, BitDepth: 24, Channels: 6},
			[]string{"-ac", "6", "-ar", "96000", "-sample_fmt", "s32"}, 0,
			probe{Codec: "flac", Rate: "96000", Channels: 2, Bits: "24", Duration: 6},
		},
		{
			"high.wav", store.TrackFile{Format: "wav", SampleRate: 352_800, BitDepth: 24, Channels: 2},
			[]string{"-ar", "352800", "-c:a", "pcm_s24le"}, 1500 * time.Millisecond,
			probe{Codec: "flac", Rate: "44100", Channels: 2, Bits: "24", Duration: 4.5},
		},
		{
			"b.mp3", store.TrackFile{Format: "mp3", SampleRate: 44_100, Channels: 2},
			[]string{"-ar", "44100", "-q:a", "4"}, 2 * time.Second,
			probe{Codec: "mp3", Rate: "44100", Channels: 2, Duration: 4},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			s := newSetup(t)
			test.track.Duration = 6
			s.addTrack(t, test.name, test.track, test.args...)
			item := s.track(t, test.name, test.start)
			if item.Seekable || item.Size != 0 || item.Duration != 6*time.Second-test.start || item.MIME != "audio/"+strings.Replace(test.want.Codec, "mp3", "mpeg", 1) {
				t.Errorf("got %+v", item)
			}
			response, _ := get(t, item.URL)
			if response.StatusCode != http.StatusOK || response.Header.Get("X-Content-Duration") != seconds(item.Duration) {
				t.Errorf("got %s, %v", response.Status, response.Header)
			}
			// While it was converted, the header couldn't tell the length yet.
			_, data := get(t, item.URL)
			if got := probeData(t, data); math.Abs(got.Duration-test.want.Duration) > 0.1 {
				t.Errorf("it lasts %.2f s", got.Duration)
			} else if got.Duration = test.want.Duration; got != test.want {
				t.Errorf("got %+v, want %+v", got, test.want)
			}
			// Now it is complete, so any part can be read, such as after a lost connection.
			response, part := get(t, item.URL, "Range", "bytes=5000-")
			if response.StatusCode != http.StatusPartialContent || !bytes.Equal(part, data[5000:]) {
				t.Errorf("range: got %s with %d bytes", response.Status, len(part))
			}
		})
	}
}

func TestSeekingInLosslessKeepsEverySample(t *testing.T) {
	s := newSetup(t)
	track := s.addTrack(t, "a.flac", store.TrackFile{Format: "flac", SampleRate: 48_000, BitDepth: 16, Channels: 2, Duration: 5},
		"-sample_fmt", "s16")
	_, data := get(t, s.track(t, "a.flac", 1250*time.Millisecond).URL)
	path := t.TempDir() + "/part.flac"
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	whole := samples(t, track.Path)
	const skipped = 48_000 * 4 * 5 / 4
	if !bytes.Equal(samples(t, path), whole[skipped:]) {
		t.Error("the sound isn't the same")
	}
}

// slowServer has conversions that go on only when the test lets them.
func slowServer(t *testing.T) (s *setup, steps chan string) {
	t.Helper()
	s = newSetup(t, func(o *Options) { o.Conversions = 1 })
	steps = make(chan string)
	s.cache.run = func(ctx context.Context, args []string) error {
		file, err := os.OpenFile(strings.TrimPrefix(args[len(args)-1], "file:"), os.O_WRONLY|os.O_APPEND, 0)
		if err != nil {
			return err
		}
		defer func() { _ = file.Close() }()
		for {
			select {
			case text, ok := <-steps:
				if !ok {
					return nil
				}
				if text == "fail" {
					return errors.New("broken file")
				}
				if _, err := file.WriteString(text); err != nil {
					return err
				}
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
	return s, steps
}

func (s *setup) addFake(t *testing.T, id string) string {
	t.Helper()
	track := song(id+".opus", "opus", 48_000, 0)
	track.Path, track.Duration = t.TempDir()+"/"+id+".opus", 60
	if err := os.WriteFile(track.Path, []byte(id), 0o600); err != nil {
		t.Fatal(err)
	}
	s.lib.tracks[id] = track
	return s.track(t, id, 0).URL
}

func readString(t *testing.T, r io.Reader, want string) {
	t.Helper()
	got := make([]byte, len(want))
	if _, err := io.ReadFull(r, got); err != nil || string(got) != want {
		t.Fatalf("got %q, %v, want %q", got, err, want)
	}
}

func TestReceiverGetsSongWhileItIsConverted(t *testing.T) {
	s, steps := slowServer(t)
	url := s.addFake(t, "1")
	go func() { steps <- "first " }()
	first := request(t, http.MethodGet, url)
	readString(t, first.Body, "first ")
	_ = first.Body.Close()

	// The receiver comes back. The conversion went on.
	second := request(t, http.MethodGet, url, "Range", "bytes=0-")
	defer func() { _ = second.Body.Close() }()
	if second.StatusCode != http.StatusOK || second.ContentLength != -1 {
		t.Errorf("got %s, length %d", second.Status, second.ContentLength)
	}
	readString(t, second.Body, "first ")
	steps <- "second"
	readString(t, second.Body, "second")

	// A range from the middle has to wait for the size.
	part := make(chan string)
	r, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Range", "bytes=6-")
	go func() {
		response, err := http.DefaultClient.Do(r)
		if err != nil {
			part <- err.Error()
			return
		}
		defer func() { _ = response.Body.Close() }()
		data, _ := io.ReadAll(response.Body)
		part <- fmt.Sprint(response.StatusCode, " ", response.Header.Get("Content-Range"), " ", string(data))
	}()
	select {
	case got := <-part:
		t.Fatalf("answered too early: %s", got)
	case <-time.After(100 * time.Millisecond):
	}
	close(steps)
	if got := <-part; got != "206 bytes 6-11/12 second" {
		t.Errorf("got %s", got)
	}
	if rest, err := io.ReadAll(second.Body); err != nil || len(rest) != 0 {
		t.Errorf("got %q, %v after the end", rest, err)
	}
}

func TestFailedConversion(t *testing.T) {
	s, steps := slowServer(t)
	url := s.addFake(t, "1")
	go func() { steps <- "fail" }()
	if response, _ := get(t, url); response.StatusCode != http.StatusInternalServerError {
		t.Errorf("got %s", response.Status)
	}
	// The next attempt starts anew, and fails in the middle. The receiver has to notice.
	go func() { steps <- "sound" }()
	response := request(t, http.MethodGet, url)
	defer func() { _ = response.Body.Close() }()
	readString(t, response.Body, "sound")
	steps <- "fail" // Not before the receiver has the sound, or it would get an error from the start.
	if data, err := io.ReadAll(response.Body); err == nil || len(data) > 0 {
		t.Errorf("got %q, %v", data, err)
	}
	eventually(t, "the files are gone", func() bool {
		files, err := os.ReadDir(s.cache.dir)
		return err == nil && len(files) == 0
	})
	eventually(t, "both fetches are over", func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.results) == 2
	})
	if s.results[0].Complete || s.results[1].Complete {
		t.Error("a failed fetch counts as complete")
	}
}

func TestSkippedSongsMakeRoom(t *testing.T) {
	s, steps := slowServer(t)
	go func() { steps <- "skipped" }()
	skipped := request(t, http.MethodGet, s.addFake(t, "1"))
	_ = skipped.Body.Close()
	eventually(t, "the server noticed that the receiver left", func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.results) == 1
	})
	url := s.addFake(t, "2")
	go func() {
		eventually(t, "the skipped song's file is gone", func() bool {
			files, err := os.ReadDir(s.cache.dir)
			return err == nil && len(files) == 1 && files[0].Name() == "2"
		})
		steps <- "wanted"
	}()
	response := request(t, http.MethodGet, url)
	defer func() { _ = response.Body.Close() }()
	readString(t, response.Body, "wanted")
}

// makeDSF returns a DSD64 file with silence.
func makeDSF(t *testing.T, seconds int) string {
	t.Helper()
	const (
		rate, channels, block = 2_822_400, 2, 4096
		headerSize            = 28 + 52 + 12
	)
	blocks := (seconds*rate/8 + block - 1) / block
	sound := bytes.Repeat([]byte{0x69}, blocks*block*channels)
	le := binary.LittleEndian
	out := le.AppendUint64([]byte("DSD "), 28)
	out = le.AppendUint64(out, uint64(headerSize+len(sound)))
	out = le.AppendUint64(out, 0)
	out = le.AppendUint64(append(out, "fmt "...), 52)
	for _, field := range []uint32{1, 0, 2, channels, rate, 1} {
		out = le.AppendUint32(out, field)
	}
	out = le.AppendUint64(out, uint64(seconds*rate))
	out = le.AppendUint32(le.AppendUint32(out, block), 0)
	out = le.AppendUint64(append(out, "data"...), uint64(12+len(sound)))
	path := filepath.Join(t.TempDir(), "a.dsf")
	if err := os.WriteFile(path, append(out, sound...), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestDSD(t *testing.T) {
	needFFmpeg(t)
	s := newSetup(t)
	s.lib.tracks["1"] = store.TrackFile{
		Path: makeDSF(t, 3), Format: "dsd", SampleRate: 2_822_400, BitDepth: 1, Channels: 2, Duration: 3,
	}
	if item := s.track(t, "1", 0); !item.Format.Original || item.MIME != "audio/x-dsf" {
		t.Errorf("got %+v", item)
	}
	item := s.track(t, "1", time.Second)
	if err := s.Prepare(t.Context(), item); err != nil {
		t.Fatal(err)
	}
	_, data := get(t, item.URL)
	if got := probeData(t, data); got.Codec != "flac" || got.Rate != "44100" || got.Bits != "24" || math.Abs(got.Duration-2) > 0.1 {
		t.Errorf("got %+v", got)
	}
}

// FFmpeg gives a meaning to some characters in names: "-" at the start, "%d", and "protocol:".
func TestConvertsFilesWithAnyName(t *testing.T) {
	made := makeAudio(t, "a.wav", 1)
	data, err := os.ReadFile(made)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{
		"-y.wav", "%03d 100%.wav", "concat:a|b.wav", "http:x?y#z&'\"\\.wav", "a\nb\t.wav",
		"\u05d2\u05dc\u05d9\u05dd \u05e6\u05d4\"\u05dc.wav", "Perche\u0301 \u6d77 \U0001f469\u200d\U0001f680 \u202e.wav",
		"\xf9\xec\xe5\xed citt\xe0.wav",
	} {
		path := filepath.Join(t.TempDir(), name, name)
		if err := audiotest.TryFile(path, data); err != nil {
			t.Logf("this file system has no %q: %v", name, err)
			continue
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		s := newSetup(t)
		s.lib.tracks["1"] = store.TrackFile{
			TrackID: "1", Path: path, Size: info.Size(), ModTime: info.ModTime(),
			Format: "wav", SampleRate: 48_000, BitDepth: 16, Channels: 2, Duration: 1,
		}
		if _, got := get(t, s.track(t, "1", 0).URL); !bytes.Equal(got, data) {
			t.Errorf("%q: the original has %d bytes, want %d", name, len(got), len(data))
		}
		item := s.track(t, "1", 500*time.Millisecond) // This needs FFmpeg.
		if _, got := get(t, item.URL); len(got) == 0 || math.Abs(probeData(t, got).Duration-0.5) > 0.1 {
			t.Errorf("%q: got %d bytes", name, len(got))
		}
	}
}
