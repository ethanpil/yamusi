package upnp

import (
	"errors"
	"net/http"
	"net/netip"
	"net/textproto"
	"net/url"
	"strings"
	"testing"

	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

var testLocation = &url.URL{Scheme: "http", Host: "192.0.2.6:49154", Path: descriptionPath}

func TestParseDescription(t *testing.T) {
	want := Device{
		Host: "192.0.2.6", Port: 80, Name: "Den & Kitchen", Model: "RX-A6A",
		UDN: "uuid:00000000-0000-0000-0000-00a0de0000a6",
		AVTransport: Service{
			Type: "urn:schemas-upnp-org:service:AVTransport:1",
			URL:  "http://192.0.2.6:49154/AVTransport/ctrl",
		},
	}
	replace := func(old, replacement string) string {
		if !strings.Contains(musicCastXML, old) {
			t.Fatalf("the example has no %q", old)
		}
		return strings.ReplaceAll(musicCastXML, old, replacement)
	}
	inner := musicCastXML[strings.Index(musicCastXML, "<device>"):strings.Index(musicCastXML, "<yamaha:X_device>")]
	tests := []struct {
		name   string
		xml    string
		change func(*Device)
	}{
		{"as documented", musicCastXML, func(*Device) {}},
		{"other port", withYXCPort(8080), func(d *Device) { d.Port = 8080 }},
		{"no port", replace(":80/", "/"), func(*Device) {}},
		{"version 2", replace("AVTransport:1", "AVTransport:2"), func(d *Device) {
			d.AVTransport.Type = "urn:schemas-upnp-org:service:AVTransport:2"
		}},
		{"full control URL", replace("/AVTransport/ctrl", "http://192.0.2.6:5000/c"), func(d *Device) {
			d.AVTransport.URL = "http://192.0.2.6:5000/c"
		}},
		{"control URL on another host", replace("/AVTransport/ctrl", "http://192.0.2.99/c"), func(d *Device) {
			d.AVTransport = Service{}
		}},
		{"control URL that isn't HTTP", replace("/AVTransport/ctrl", "file:///etc/passwd"), func(d *Device) {
			d.AVTransport = Service{}
		}},
		{"no AVTransport", replace("service:AVTransport:1", "service:Other:1"), func(d *Device) {
			d.AVTransport = Service{}
		}},
		{"cut-off name", replace("Den &amp; Kitchen", "K\xc3"), func(d *Device) { d.Name = "K\uFFFD" }},
		{"control character in the name", replace("Den &amp; Kitchen", "A\x01B"), func(d *Device) { d.Name = "A B" }},
		{"other encoding", replace(`encoding="utf-8"`, `encoding="us-ascii"`), func(*Device) {}},
		{"renderer inside another device", replace(inner,
			"<device><deviceType>urn:schemas-upnp-org:device:Basic:1</deviceType><deviceList>"+inner+"</deviceList></device>"),
			func(*Device) {}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			expected := want
			tt.change(&expected)
			got, err := parseDescription([]byte(tt.xml), testLocation)
			if err != nil {
				t.Fatal(err)
			}
			if got != expected {
				t.Errorf("got  %+v\nwant %+v", got, expected)
			}
		})
	}
}

func TestOtherDescriptions(t *testing.T) {
	tests := []struct {
		name string
		xml  string
		want error
	}{
		{"other brand", strings.ReplaceAll(musicCastXML, "Yamaha Corporation", "Example Inc."), errNotMusicCast},
		{"Yamaha without MusicCast", strings.ReplaceAll(musicCastXML, "X_yxcControlURL", "X_other"), errNotMusicCast},
		{"unknown API version", strings.ReplaceAll(musicCastXML, "Control/v1/", "Control/v9/"), errNotMusicCast},
		{"media server", strings.ReplaceAll(musicCastXML, "MediaRenderer", "MediaServer"), errNotMusicCast},
		{"web page", "<html><body><p>Hello</body></html>", yxc.ErrBadAnswer},
		{"empty", " \x00 ", yxc.ErrBadAnswer},
		{"cut off", musicCastXML[:900], yxc.ErrBadAnswer},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got, err := parseDescription([]byte(tt.xml), testLocation); !errors.Is(err, tt.want) {
				t.Errorf("got %+v, error %v, want %v", got, err, tt.want)
			}
		})
	}
}

func TestFetchDeviceLimits(t *testing.T) {
	tests := []struct {
		name    string
		handler http.HandlerFunc
	}{
		{"too large", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(strings.Repeat(" ", maxAnswer) + musicCastXML))
		}},
		{"missing", http.NotFound},
		{"redirect", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/elsewhere" {
				t.Error("followed a redirect")
			}
			http.Redirect(w, r, "/elsewhere", http.StatusFound)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, _ := testFinder(t)
			location, err := url.Parse(serve(t, tt.handler).URL)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.fetchDevice(t.Context(), location); !errors.Is(err, yxc.ErrBadAnswer) {
				t.Errorf("got error %v, want %v", err, yxc.ErrBadAnswer)
			}
		})
	}
}

func TestLocationFrom(t *testing.T) {
	from := netip.MustParseAddr("192.0.2.6")
	for location, ok := range map[string]bool{
		"http://192.0.2.6:49154/MediaRenderer/desc.xml": true,
		"http://192.0.2.7/":                             false,
		"http://receiver.example/":                      false,
		"https://192.0.2.6/":                            false,
		"http://user@192.0.2.6/":                        false,
		"://":                                           false,
		"":                                              false,
	} {
		_, err := locationFrom(textproto.MIMEHeader{"Location": {location}}, from)
		if (err == nil) != ok {
			t.Errorf("%q: got error %v, want ok %v", location, err, ok)
		}
	}
}

func TestAddress(t *testing.T) {
	if got := (Device{Host: "192.0.2.6", Port: 80}).Address(); got != "192.0.2.6" {
		t.Errorf("got %q", got)
	}
	if got := (Device{Host: "192.0.2.6", Port: 8080}).Address(); got != "192.0.2.6:8080" {
		t.Errorf("got %q", got)
	}
}

func FuzzDescription(f *testing.F) {
	f.Add([]byte(musicCastXML))
	f.Fuzz(func(t *testing.T, data []byte) {
		device, err := parseDescription(data, testLocation)
		if err != nil {
			return
		}
		if device.Host != "192.0.2.6" || device.Port < 1 || device.Port > 65535 {
			t.Errorf("unusable device %+v", device)
		}
	})
}

func FuzzSSDP(f *testing.F) {
	f.Add([]byte(searchAnswer("http://192.0.2.6/")))
	f.Add([]byte("NOTIFY * HTTP/1.1\r\nNTS: ssdp:alive\r\n"))
	from := netip.MustParseAddr("192.0.2.6")
	f.Fuzz(func(t *testing.T, packet []byte) {
		if location, ok := announcedLocation(packet, from); ok && location.Hostname() != "192.0.2.6" {
			t.Errorf("accepted %s", location)
		}
	})
}
