package media

import (
	"bytes"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestClip(t *testing.T) {
	s := newSetup(t)
	recording, err := os.ReadFile(makeAudio(t, "clip.webm", 2, "-ac", "1", "-c:a", "libopus"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.dir, "clip.webm"), recording, 0o600); err != nil {
		t.Fatal(err)
	}
	s.lib.clips["door"] = ClipFile{Name: "clip.webm", Duration: 2 * time.Second}
	item, err := s.Clip(t.Context(), ClipRequest{ReceiverHost: "127.0.0.1", ClipID: "door", LeadIn: 700 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if item.MIME != "audio/mpeg" || item.Duration != 2700*time.Millisecond {
		t.Errorf("got %+v", item)
	}
	if err := s.Prepare(t.Context(), item); err != nil {
		t.Fatal(err)
	}
	response, data := get(t, item.URL)
	if response.ContentLength != int64(len(data)) {
		t.Errorf("got length %d", response.ContentLength)
	}
	if got := probeData(t, data); got.Codec != "mp3" || got.Rate != "48000" || got.Channels != 2 || math.Abs(got.Duration-2.7) > 0.1 {
		t.Errorf("got %+v", got)
	}
	path := filepath.Join(t.TempDir(), "clip.mp3")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	sound := samples(t, path)
	// Bytes of 16-bit stereo at 48 kHz.
	const perSecond = 48_000 * 4
	if quiet, loud := loudest(sound[:perSecond*6/10]), loudest(sound[perSecond:perSecond*2]); quiet > 100 || loud < 5000 {
		t.Errorf("the start is %d loud, the recording %d", quiet, loud)
	}
}

func loudest(sound []byte) int {
	peak := 0
	for i := 0; i+1 < len(sound); i += 2 {
		level := int(int16(uint16(sound[i]) | uint16(sound[i+1])<<8))
		peak = max(peak, level, -level)
	}
	return peak
}

func TestClipOutsideDataDir(t *testing.T) {
	s := newSetup(t)
	for _, name := range []string{"../secret", "/etc/passwd", ""} {
		s.lib.clips["x"] = ClipFile{Name: name}
		if _, err := s.Clip(t.Context(), ClipRequest{ReceiverHost: "127.0.0.1", ClipID: "x"}); err == nil {
			t.Errorf("%q was accepted", name)
		}
	}
}

func TestArt(t *testing.T) {
	s := newSetup(t)
	picture := []byte("\xff\xd8\xff picture")
	s.lib.art[ArtAlbum+"/7"] = picture
	link, err := s.ArtURL(t.Context(), "127.0.0.1", ArtAlbum, "7")
	if err != nil {
		t.Fatal(err)
	}
	response, data := get(t, link)
	if response.Header.Get("Content-Type") != "image/jpeg" || !bytes.Equal(data, picture) {
		t.Errorf("got %q, %v", data, response.Header)
	}
	link, err = s.ArtURL(t.Context(), "127.0.0.1", ArtTrack, "7")
	if err != nil {
		t.Fatal(err)
	}
	if response, _ := get(t, link); response.StatusCode != http.StatusNotFound {
		t.Errorf("got %s", response.Status)
	}
}
