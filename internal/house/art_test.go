package house

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ethanpil/yamusi/internal/media"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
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
	if picture, err := fetchArt(t.Context(), server.URL+"/picture", artOnReceiver); err != nil || picture.Type != "image/png" {
		t.Errorf("got %+v, %v", picture, err)
	}
	for _, path := range []string{"/script", "/large", "/elsewhere"} {
		if _, err := fetchArt(t.Context(), server.URL+path, artOnReceiver); err == nil {
			t.Errorf("%s counts as a picture", path)
		}
	}
	// A receiver must not lead yamusi to services on yamusi's own computer.
	for _, from := range []artSource{artAtHome, artFromStrangers} {
		if _, err := fetchArt(t.Context(), server.URL+"/picture", from); !errors.Is(err, media.ErrStationAddress) {
			t.Errorf("yamusi asked itself for a cover: %v", err)
		}
	}
	// A station must not press buttons on devices at home.
	if _, err := fetchArt(t.Context(), "http://192.168.1.50/setPower", artFromStrangers); !errors.Is(err, media.ErrStationAddress) {
		t.Errorf("a station led yamusi to a device at home: %v", err)
	}
}

func TestWhoChoseACover(t *testing.T) {
	const receiver = "192.0.2.20"
	for _, tt := range []struct {
		input, address string
		want           artSource
	}{
		{yxc.InputServer, "http://" + receiver + "/art.jpg", artOnReceiver},
		{yxc.InputServer, "http://192.0.2.30:9000/art.jpg", artAtHome},
		{inputNetRadio, "http://" + receiver + ":80/art.jpg", artOnReceiver},
		{inputNetRadio, "http://192.0.2.30:9000/art.jpg", artFromStrangers},
		{inputNetRadio, "http://" + receiver + "/YamahaExtendedControl/v1/main/setPower?power=on", artFromStrangers},
		{yxc.InputServer, "http://" + receiver + "//%59amahaextendedControl/v1/netusb/toggleShuffle", artFromStrangers},
	} {
		if got := sourceOfArt(tt.input, tt.address, receiver); got != tt.want {
			t.Errorf("%s with %s: got %d, want %d", tt.input, tt.address, got, tt.want)
		}
	}
}
