package house

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFetchArt(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/picture":
			_, _ = io.WriteString(w, "\x89PNG\r\n\x1a\n")
		case "/script":
			w.Header().Set("Content-Type", "image/svg+xml")
			_, _ = io.WriteString(w, "<svg xmlns='http://www.w3.org/2000/svg'/>")
		case "/large":
			_, _ = io.WriteString(w, "\x89PNG\r\n\x1a\n"+strings.Repeat("x", maxArt))
		default:
			http.Redirect(w, r, "/picture", http.StatusFound)
		}
	}))
	defer server.Close()
	if picture, err := fetchArt(t.Context(), server.URL+"/picture", true); err != nil || picture.Type != "image/png" {
		t.Errorf("got %+v, %v", picture, err)
	}
	for _, path := range []string{"/script", "/large", "/elsewhere"} {
		if _, err := fetchArt(t.Context(), server.URL+path, true); err == nil {
			t.Errorf("%s counts as a picture", path)
		}
	}
	// A receiver must not lead yamusi to services on yamusi's own computer.
	if _, err := fetchArt(t.Context(), server.URL+"/picture", false); err == nil {
		t.Error("yamusi asked itself for a cover")
	}
}
