package upnp

import (
	"encoding/xml"
	"strings"
	"testing"
	"time"
)

type didlXML struct {
	XMLName xml.Name `xml:"urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/ DIDL-Lite"`
	Item    struct {
		Title   string  `xml:"http://purl.org/dc/elements/1.1/ title"`
		Creator *string `xml:"http://purl.org/dc/elements/1.1/ creator"`
		Artist  *string `xml:"urn:schemas-upnp-org:metadata-1-0/upnp/ artist"`
		Album   *string `xml:"urn:schemas-upnp-org:metadata-1-0/upnp/ album"`
		Art     *string `xml:"urn:schemas-upnp-org:metadata-1-0/upnp/ albumArtURI"`
		Class   string  `xml:"urn:schemas-upnp-org:metadata-1-0/upnp/ class"`
		Res     struct {
			ProtocolInfo string  `xml:"protocolInfo,attr"`
			Duration     *string `xml:"duration,attr"`
			Size         *string `xml:"size,attr"`
			URL          string  `xml:",chardata"`
		} `xml:"res"`
	} `xml:"item"`
}

func readDIDL(t *testing.T, m Media) didlXML {
	t.Helper()
	var out didlXML
	if err := xml.Unmarshal([]byte(m.didl()), &out); err != nil {
		t.Fatalf("%v\n%s", err, m.didl())
	}
	return out
}

func text(s *string) string {
	if s == nil {
		return "(missing)"
	}
	return *s
}

func TestDIDL(t *testing.T) {
	item := readDIDL(t, Media{
		URL:      "http://192.0.2.1/media/x?a=1&b=<2>",
		MIME:     "audio/flac",
		Title:    `Rock & "Roll" <'74> Łódź`,
		Artist:   "A&B",
		Album:    "]]>",
		ArtURL:   "http://192.0.2.1/art?a&b",
		Duration: 205*time.Second + 500*time.Millisecond,
		Size:     1234,
		Seekable: true,
	}).Item
	for _, check := range []struct{ name, got, want string }{
		{"title", item.Title, `Rock & "Roll" <'74> Łódź`},
		{"creator", text(item.Creator), "A&B"},
		{"artist", text(item.Artist), "A&B"},
		{"album", text(item.Album), "]]>"},
		{"art", text(item.Art), "http://192.0.2.1/art?a&b"},
		{"class", item.Class, "object.item.audioItem.musicTrack"},
		{"address", item.Res.URL, "http://192.0.2.1/media/x?a=1&b=<2>"},
		{"protocol", item.Res.ProtocolInfo, "http-get:*:audio/flac:" + seekable},
		{"duration", text(item.Res.Duration), "0:03:25.500"},
		{"size", text(item.Res.Size), "1234"},
	} {
		if check.got != check.want {
			t.Errorf("%s: got %q, want %q", check.name, check.got, check.want)
		}
	}
}

// Receivers must get every script as it is, also through the second round of escaping.
func TestScriptsReachTheReceiver(t *testing.T) {
	for _, title := range []string{
		"Perch\u00e9 \u00e8 cos\u00ec & \"gi\u00e0\"", "\u05e6\u05d4\"\u05dc \u05d1\u05d9\u05ea\u05be\u05e1\u05e4\u05e8", "\u05e9\u05c1\u05b8\u05dc\u05d5\u05b9\u05dd \u200f\u202ex",
		"\u0623\u063a\u0646\u064a\u0629", "\u6d77 \ud55c \u0e17\u0e35\u0e48", "\U0001f469\u200d\U0001f680 <\u2764\ufe0f>",
	} {
		m := Media{URL: "http://192.0.2.1/x", MIME: "audio/flac", Title: title, Artist: title, Album: title}
		request := action{name: "SetAVTransportURI", args: []argument{{"CurrentURIMetaData", m.didl()}}}
		var envelope struct {
			Meta string `xml:"Body>SetAVTransportURI>CurrentURIMetaData"`
		}
		if err := xml.Unmarshal([]byte(request.envelope("service")), &envelope); err != nil {
			t.Fatal(err)
		}
		var got didlXML
		if err := xml.Unmarshal([]byte(envelope.Meta), &got); err != nil {
			t.Fatal(err)
		}
		if got.Item.Title != title || text(got.Item.Artist) != title || text(got.Item.Album) != title {
			t.Errorf("got %+v, want %q", got.Item, title)
		}
	}
}

func TestDIDLWithoutDetails(t *testing.T) {
	m := Media{URL: "http://192.0.2.1/radio", MIME: "audio/mpeg", Title: "Jazz\x00 FM\xff"}
	item := readDIDL(t, m).Item
	if item.Title != "Jazz  FM\uFFFD" {
		t.Errorf("got title %q", item.Title)
	}
	if item.Creator != nil || item.Artist != nil || item.Album != nil || item.Art != nil ||
		item.Res.Duration != nil || item.Res.Size != nil {
		t.Errorf("got empty fields: %s", m.didl())
	}
	if item.Res.ProtocolInfo != "http-get:*:audio/mpeg:*" {
		t.Errorf("got %q", item.Res.ProtocolInfo)
	}
	// Numbers instead of names may be too much for a receiver's parser.
	if strings.Contains((Media{Title: `"'&<>`}).didl(), "&#") {
		t.Error("escaped with numbers")
	}
}

func TestTimes(t *testing.T) {
	for text, want := range map[string]time.Duration{
		"0:00:00":       0,
		"00:03:25":      205 * time.Second,
		"1:02:03.5":     time.Hour + 2*time.Minute + 3500*time.Millisecond,
		"0:00:01.":      time.Second,
		"0:00:01.1/2":   time.Second,
		"100:00:00":     100 * time.Hour,
		"0:00:59.12345": 59*time.Second + 123450*time.Microsecond,
	} {
		if got, ok := parseTime(text); !ok || got != want {
			t.Errorf("%q: got %s, %v, want %s", text, got, ok, want)
		}
	}
	for _, text := range []string{"", "NOT_IMPLEMENTED", "3:25", "-0:00:01", "a:b:c", "0:00:x", "99999999999:00:00"} {
		if got, ok := parseTime(text); ok {
			t.Errorf("%q: got %s", text, got)
		}
	}
	if got := formatTime(-time.Second); got != "0:00:00.000" {
		t.Errorf("got %q", got)
	}
	if got := formatTime(26*time.Hour + 61*time.Second); got != "26:01:01.000" {
		t.Errorf("got %q", got)
	}
}
