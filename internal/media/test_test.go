package media

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestLendTest(t *testing.T) {
	s := newSetup(t)
	var keys []string
	serve := func(w http.ResponseWriter, _ *http.Request, key string) {
		keys = append(keys, key)
		_, _ = io.WriteString(w, "beep")
	}
	address, release := s.LendTest(serve)
	url, err := address(t.Context(), "127.0.0.1", "tone-440-0-900", "wav")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(url, "/media/") || !strings.HasSuffix(url, ".wav") {
		t.Errorf("address %s", url)
	}
	if response, content := get(t, url); response.StatusCode != http.StatusOK || string(content) != "beep" || len(keys) != 1 || keys[0] != "tone-440-0-900" {
		t.Errorf("status %d, %q, keys %q", response.StatusCode, content, keys)
	}
	if response, _ := get(t, strings.Replace(url, "440", "441", 1)); response.StatusCode != http.StatusNotFound {
		t.Errorf("a changed address: status %d", response.StatusCode)
	}
	s.mu.Lock()
	if len(s.fetches)+len(s.results) > 0 {
		t.Errorf("the player hears of %+v", s.fetches)
	}
	s.mu.Unlock()

	// The next test has other addresses, and the end of the last one doesn't end it.
	second, releaseSecond := s.LendTest(serve)
	release()
	if response, _ := get(t, url); response.StatusCode != http.StatusNotFound {
		t.Errorf("an old address: status %d", response.StatusCode)
	}
	url, err = second(t.Context(), "127.0.0.1", "track", "wav")
	if err != nil {
		t.Fatal(err)
	}
	if response, _ := get(t, url); response.StatusCode != http.StatusOK {
		t.Errorf("the second test: status %d", response.StatusCode)
	}
	releaseSecond()
	if response, _ := get(t, url); response.StatusCode != http.StatusNotFound {
		t.Errorf("after the test: status %d", response.StatusCode)
	}
}
