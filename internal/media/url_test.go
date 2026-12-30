package media

import (
	"bytes"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/store"
)

func TestLoadSecret(t *testing.T) {
	db, err := store.Open(t.Context(), filepath.Join(t.TempDir(), store.FileName))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	first, err := LoadSecret(t.Context(), db)
	if err != nil || len(first) != secretSize {
		t.Fatalf("got %d bytes, %v", len(first), err)
	}
	if again, err := LoadSecret(t.Context(), db); err != nil || !bytes.Equal(first, again) {
		t.Errorf("the secret changed: %v", err)
	}
}

func TestAddresses(t *testing.T) {
	s := newSetup(t)
	want := target{kind: KindTrack, id: "42", tag: "q-7", rendition: rendition{
		mode: modeConvert, extension: "flac", rate: 48_000, depth: 24, start: 1500 * time.Millisecond,
	}}
	address, err := s.address(t.Context(), "192.0.2.1", want)
	if err != nil {
		t.Fatal(err)
	}
	_, rest, _ := strings.Cut(address, pathPrefix)
	path := pathPrefix + rest
	if got, ok := s.verify(path); !ok || got != want {
		t.Errorf("%s reads as %+v", path, got)
	}
	for _, broken := range []string{
		"", "/", "/media/", "/other", path + "x", strings.Replace(path, "/42/", "/43/", 1),
		strings.Replace(path, "-1500-", "-2500-", 1), strings.Replace(path, "/track/", "/clip/", 1),
	} {
		if _, ok := s.verify(broken); ok {
			t.Errorf("%q was accepted", broken)
		}
	}
	for _, id := range []string{"", "a/b", "..", ".x", "a b", "ä", strings.Repeat("a", 200)} {
		if _, err := s.address(t.Context(), "192.0.2.1", target{kind: KindTrack, id: id}); err == nil {
			t.Errorf("the ID %q was accepted", id)
		}
	}
}

func TestBaseURL(t *testing.T) {
	for _, test := range []struct{ mediaURL, listen, receiver, want string }{
		{"http://media.example:1234", ":8480", "192.0.2.1", "http://media.example:1234"},
		{"", ":8480", "127.0.0.1", "http://127.0.0.1:8480"},
		{"", "0.0.0.0:8480", "127.0.0.1:49154", "http://127.0.0.1:8480"},
		{"", "192.0.2.9:80", "192.0.2.1", "http://192.0.2.9:80"},
	} {
		s := newSetup(t, func(o *Options) { o.MediaURL = test.mediaURL })
		s.SetHTTPAddr(test.listen)
		if got, err := s.baseURL(t.Context(), test.receiver); err != nil || got != test.want {
			t.Errorf("%+v: got %s, %v", test, got, err)
		}
	}
}

func TestUnsignedRequests(t *testing.T) {
	s := newSetup(t)
	base := "http://" + *s.httpAddr.Load()
	if response, _ := get(t, base+"/media/x/track/1/-/original.flac"); response.StatusCode != http.StatusNotFound {
		t.Errorf("got %s", response.Status)
	}
	response := request(t, http.MethodPost, base+"/media/x")
	_ = response.Body.Close()
	if response.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("got %s", response.Status)
	}
	if len(s.fetches) != 0 {
		t.Error("unsigned requests were reported")
	}
}
