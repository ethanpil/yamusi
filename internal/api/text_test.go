package api

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"golang.org/x/crypto/bcrypt"

	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/store"
)

// These are the exact texts that people see, as docs/ui-text.md asks for them.
func TestInvalidInputTexts(t *testing.T) {
	h := newHarness(t)
	ctx := t.Context()
	_, longPassword := hashPassword(strings.Repeat("é", 37), bcrypt.MinCost)
	_, unknownZone := h.store.CreateGroup(ctx, model.Group{Name: "Party", ZoneIDs: []string{"a.main"}})
	for want, err := range map[string]error{
		"Choose a shorter password.":                         longPassword,
		"A zone in this group was deleted. Reload the page.": unknownZone,
		"The receiver's answer was incomplete. Try again.":   h.store.SaveReport(ctx, store.ReceiverReport{}),
		"Choose another file name for the backup.":           h.store.BackupTo(ctx, filepath.Clean(h.path)),
	} {
		if !errors.Is(err, store.ErrInvalid) {
			t.Errorf("got error %v, want one that says %q", err, want)
			continue
		}
		if got := invalidReason(err); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestRefusalTexts(t *testing.T) {
	h := newHarness(t)
	for _, tt := range []struct {
		path   string
		option requestOption
		status int
		want   string
	}{
		{"nothing", withHost("nas"), 404, "Yamusi doesn't know this request. Reload the page."},
		{"tokens", withHeader("Sec-Fetch-Site", "cross-site"), 403, "Yamusi blocked a request from another website. Open yamusi directly."},
		{"session", withHost("evil.example"), 403, "Yamusi doesn't know this address. Open its IP address instead, or set YAMUSI_ALLOWED_HOSTS."},
	} {
		w := h.want(tt.status, h.do("POST", "/api/v1/"+tt.path, "", tt.option))
		if got := decode[huma.ErrorModel](t, w).Detail; got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.path, got, tt.want)
		}
	}
}

// The web app asks again every few seconds, which must not fill the log.
func TestRefusedHostIsLoggedOnce(t *testing.T) {
	h := newHarness(t)
	for range 3 {
		h.want(403, h.do("GET", "/api/v1/session", "", withHost("music.example.org")))
	}
	if n := strings.Count(h.logs.String(), "host=music.example.org"); n != 1 {
		t.Errorf("logged %d times, want once", n)
	}
}
