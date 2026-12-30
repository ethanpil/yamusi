package check

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/ethanpil/yamusi/internal/musiccast/upnp"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

func TestExplainHidesAddresses(t *testing.T) {
	secret := &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("192.0.2.20 refused")}
	tests := map[string]error{
		"the receiver doesn't answer":                                  fmt.Errorf("%w: %w", yxc.ErrUnreachable, secret),
		"start: the receiver doesn't answer":                           during("start", fmt.Errorf("%w: %w", yxc.ErrUnreachable, secret)),
		"the receiver can't do this right now (code 5)":                fmt.Errorf("get http://192.0.2.20: %w", &yxc.CodeError{Code: yxc.CodeGuarded}),
		"unexpected problem. Add --verbose for details":                secret,
		upnp.CodeTransitionNotAvailable.String() + " (UPnP error 701)": &upnp.ActionError{Code: 701, Description: "at 192.0.2.20"},
	}
	for want, err := range tests {
		if got := (&checker{}).explain(err); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
		if got := (&checker{options: Options{Verbose: true}}).explain(err); !strings.Contains(got, "192.0.2.20") {
			t.Errorf("verbose leaves out details: %q", got)
		}
	}
}

func TestToneIsAGoodFile(t *testing.T) {
	src := newTone(lowPitch, 3*time.Second)
	data, err := io.ReadAll(io.NewSectionReader(src, 0, src.size))
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != headerSize+3*byteRate || int64(len(data)) != src.size {
		t.Fatalf("%d bytes, announced %d", len(data), src.size)
	}
	if riff, size := binary.LittleEndian.Uint32(data[4:]), binary.LittleEndian.Uint32(data[40:]); int(riff) != len(data)-8 || int(size) != 3*byteRate {
		t.Errorf("the header says %d and %d", riff, size)
	}
	loudest := 0
	for at := headerSize; at < len(data); at += 2 {
		loudest = max(loudest, int(int16(binary.LittleEndian.Uint16(data[at:]))))
	}
	if loudest < 8000 || loudest > 8192 {
		t.Errorf("the loudest sample is %d", loudest)
	}
	if err := iotest.TestReader(io.NewSectionReader(src, 0, src.size), data); err != nil {
		t.Error(err)
	}
}

func TestMusicServer(t *testing.T) {
	s, err := newMusicServer(t.Context(), "0.0.0.0:0", "")
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	song, err := s.song(t.Context(), "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(song.URL, "http://127.0.0.1:") {
		t.Fatalf("the receiver can't reach %s", song.URL)
	}
	get := func(url, part string) (int, []byte) {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, url, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Range", part)
		response, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		if err != nil {
			t.Fatal(err)
		}
		return response.StatusCode, body
	}
	if code, _ := get(strings.Replace(song.URL, s.secret, "guess", 1), ""); code != http.StatusNotFound || s.wasFetched(song) {
		t.Errorf("without the secret: status %d", code)
	}
	if code, body := get(song.URL, "bytes=0-3"); code != http.StatusPartialContent || !bytes.Equal(body, []byte("RIFF")) || !s.wasFetched(song) {
		t.Errorf("status %d, body %q", code, body)
	}
}

func TestMusicServerRefusals(t *testing.T) {
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	folder := filepath.Join(t.TempDir(), "x.flac")
	for name, test := range map[string]struct{ address, file, want string }{
		"busy":    {busy.Addr().String(), "", "--listen"},
		"format":  {"127.0.0.1:0", "x.ogg", "Use FLAC"},
		"missing": {"127.0.0.1:0", folder, "open the music file"},
	} {
		if s, err := newMusicServer(t.Context(), test.address, test.file); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: got %v", name, err)
			if s != nil {
				s.close()
			}
		}
	}
}

// typist answers each question as soon as it shows up, and leaves after the last answer.
type typist struct {
	keyboard  *io.PipeWriter
	answers   []string
	questions int
}

func (p *typist) Write(text []byte) (int, error) {
	if bytes.Contains(text, []byte("[y/n]")) {
		p.questions++
		if len(p.answers) == 0 {
			_ = p.keyboard.Close()
			return len(text), nil
		}
		_, _ = io.WriteString(p.keyboard, p.answers[0]+"\n")
		p.answers = p.answers[1:]
	}
	return len(text), nil
}

func TestConsole(t *testing.T) {
	in, keyboard := io.Pipe()
	person := &typist{keyboard: keyboard, answers: []string{"maybe", " YES ", "n"}}
	c := newConsole(in, person)
	for _, want := range []Answer{Yes, No, Unanswered, Unanswered} {
		if got, err := c.ask(t.Context(), "Well?"); got != want || err != nil {
			t.Errorf("got %v, %v; want %v", got, err, want)
		}
	}
	if person.questions != 5 {
		t.Errorf("asked %d times, want 5", person.questions)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	in, _ = io.Pipe()
	if _, err := newConsole(in, io.Discard).ask(ctx, "Well?"); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v after the end", err)
	}
}

func TestConsoleIgnoresWhatWasTypedEarlier(t *testing.T) {
	in, keyboard := io.Pipe()
	person := &typist{keyboard: keyboard, answers: []string{"n", "n"}}
	c := newConsole(in, person)
	for range 2 {
		typed := make(chan struct{})
		go func() {
			defer close(typed)
			_, _ = io.WriteString(keyboard, "y\ny\n")
			// Somebody reads this only after the lines before it.
			_, _ = io.WriteString(keyboard, " ")
		}()
		select {
		case <-typed:
		case <-time.After(time.Second):
			t.Error("nobody reads what is typed before a question")
		}
		if got, err := c.ask(t.Context(), "Well?"); got != No || err != nil {
			t.Errorf("got %v, %v; want the answer to this question", got, err)
		}
	}
}
