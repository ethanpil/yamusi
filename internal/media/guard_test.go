package media

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
)

func TestPublicAddresses(t *testing.T) {
	for text, want := range map[string]bool{
		"93.184.215.14": true, "2606:2800:220:1::1": true, "64:ff9b::5db8:d70e": true,
		"192.168.1.1": false, "10.0.0.1": false, "172.16.3.4": false, "100.64.0.1": false, "fd12::1": false,
		"::ffff:192.168.1.1": false, "64:ff9b::c0a8:101": false, "2002:c0a8:101::1": false,
		"127.0.0.1": false, "169.254.169.254": false, "::1": false, "fe80::1": false,
	} {
		if got := publicAddress(netip.MustParseAddr(text), false); got != want {
			t.Errorf("%s: public = %v, want %v", text, got, want)
		}
	}
}

func TestPublicClientStaysAwayFromThisMachine(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	if _, err := PublicClient(false).Get(server.URL); !errors.Is(err, ErrStationAddress) {
		t.Errorf("got %v", err)
	}
	response, err := PublicClient(true).Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
}

// A server on the internet must not redirect to devices at home. Here, this computer counts as the internet.
func TestClientForStaysOutOfTheHome(t *testing.T) {
	const home = "http://192.168.1.50/setPower"
	server := httptest.NewServer(http.RedirectHandler(home, http.StatusFound))
	defer server.Close()
	if _, err := ClientFor(false, true).Get(server.URL); !errors.Is(err, ErrStationAddress) {
		t.Errorf("after a redirect, got %v", err)
	}
	if _, err := ClientFor(true, true).Get(home); !errors.Is(err, ErrStationAddress) {
		t.Errorf("with an address from strangers, got %v", err)
	}
}
