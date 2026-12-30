package sim

import (
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

const patience = 10 * time.Second

// start runs a receiver with Main on.
func start(t *testing.T, options Options) (*Receiver, *yxc.Client) {
	t.Helper()
	r, err := New(options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	r.SetPowerByRemote(yxc.ZoneMain, true)
	return r, yxc.New(r.Addr())
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func wantCode(t *testing.T, err error, code yxc.Code) {
	t.Helper()
	if got := yxc.ErrorCode(err); got != code {
		t.Fatalf("got error %v, want code %d", err, code)
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(patience); time.Now().Before(deadline); time.Sleep(2 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("still waiting until %s", what)
}

func wantInput(t *testing.T, r *Receiver, zone, input string) {
	t.Helper()
	if got := r.State().Zone(zone).Input; got != input {
		t.Errorf("%s is on %q, want %q", zone, got, input)
	}
}

func wantHears(t *testing.T, r *Receiver, zone, sound string) {
	t.Helper()
	if got := r.State().Zone(zone).Hears; got != sound {
		t.Errorf("%s hears %q, want %q", zone, got, sound)
	}
}

// soap sends an AVTransport action like a MusicCast app does. It returns the values of the answer, or the
// error code.
func soap(t *testing.T, r *Receiver, action string, args ...string) (map[string]string, int) {
	t.Helper()
	return soapAs(t, r, "MusicCast/1 (test)", action, args...)
}

func soapAs(t *testing.T, r *Receiver, agent, action string, args ...string) (map[string]string, int) {
	t.Helper()
	inner := output{{"InstanceID", "0"}}
	for i := 0; i < len(args); i += 2 {
		inner = append(inner, [2]string{args[i], args[i+1]})
	}
	body := fmt.Sprintf(`<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/">`+
		`<s:Body><u:%s xmlns:u="%s">%s</u:%[1]s></s:Body></s:Envelope>`, action, transportService, inner.xml())
	req, err := http.NewRequest(http.MethodPost, "http://"+r.Addr()+transportPath, strings.NewReader(body))
	must(t, err)
	req.Header.Set("SOAPACTION", `"`+transportService+"#"+action+`"`)
	req.Header.Set("User-Agent", agent)
	res, err := http.DefaultClient.Do(req)
	must(t, err)
	defer res.Body.Close()
	answer, err := io.ReadAll(res.Body)
	must(t, err)
	values := map[string]string{}
	decoder := xml.NewDecoder(bytes.NewReader(answer))
	for name := ""; ; {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		must(t, err)
		switch token := token.(type) {
		case xml.StartElement:
			name = token.Name.Local
		case xml.CharData:
			values[name] += string(token)
		}
	}
	code := 0
	if res.StatusCode != http.StatusOK {
		_, err := fmt.Sscan(values["errorCode"], &code)
		must(t, err)
	}
	return values, code
}

func mustSOAP(t *testing.T, r *Receiver, action string, args ...string) map[string]string {
	t.Helper()
	values, code := soap(t, r, action, args...)
	if code != 0 {
		t.Fatalf("%s failed with UPnP error %d", action, code)
	}
	return values
}

// push plays an address the documented way in zones that are on.
func push(t *testing.T, r *Receiver, url, meta string) {
	t.Helper()
	mustSOAP(t, r, "Stop")
	mustSOAP(t, r, "SetAVTransportURI", "CurrentURI", url, "CurrentURIMetaData", meta)
	mustSOAP(t, r, "Play", "Speed", "1")
}

func metadata(url, title, duration string) string {
	return `<DIDL-Lite xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/" xmlns:dc="http://purl.org/dc/elements/1.1/" ` +
		`xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/"><item id="0" parentID="-1" restricted="1"><dc:title>` +
		escapeXML(title) + `</dc:title><dc:creator>Somebody</dc:creator><upnp:album>Some Album</upnp:album>` +
		`<upnp:albumArtURI>http://art.example/1.jpg</upnp:albumArtURI><res protocolInfo="http-get:*:audio/wav:*" duration="` +
		duration + `">` + escapeXML(url) + `</res></item></DIDL-Lite>`
}

const testRate = 8000

// wav returns silence in 8 kHz, 8 bits, mono.
func wav(length time.Duration) []byte {
	size := int(length.Seconds() * testRate)
	var b bytes.Buffer
	b.WriteString("RIFF")
	_ = binary.Write(&b, binary.LittleEndian, uint32(36+size))
	b.WriteString("WAVEfmt ")
	for _, field := range []any{uint32(16), uint16(wavPCM), uint16(1), uint32(testRate), uint32(testRate), uint16(1), uint16(8)} {
		_ = binary.Write(&b, binary.LittleEndian, field)
	}
	b.WriteString("data")
	_ = binary.Write(&b, binary.LittleEndian, uint32(size))
	b.Write(make([]byte, size))
	return b.Bytes()
}

// serveMedia serves WAV files, whose paths are their lengths, such as /90s and /90s?b.
func serveMedia(t *testing.T) string {
	t.Helper()
	return serve(t, func(w http.ResponseWriter, req *http.Request) {
		length, err := time.ParseDuration(strings.Trim(req.URL.Path, "/"))
		if err != nil {
			http.NotFound(w, req)
			return
		}
		http.ServeContent(w, req, "silence.wav", time.Time{}, bytes.NewReader(wav(length)))
	})
}

func serve(t *testing.T, handler http.HandlerFunc) string {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return server.URL
}

// onServer puts zones on the server input.
func onServer(t *testing.T, r *Receiver, c *yxc.Client, zones ...string) {
	t.Helper()
	for _, zone := range zones {
		r.SetPowerByRemote(zone, true)
		must(t, c.SetInput(t.Context(), zone, yxc.InputServer, yxc.ModeNoAutoplay))
	}
}

// events collects what a receiver sends.
type events struct {
	conn *net.UDPConn
	port int
}

func listenForEvents(t *testing.T) *events {
	t.Helper()
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	must(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	return &events{conn: conn, port: conn.LocalAddr().(*net.UDPAddr).Port}
}

// next returns the next event for which ok is true.
func (e *events) next(t *testing.T, ok func(*yxc.Event) bool) *yxc.Event {
	t.Helper()
	must(t, e.conn.SetReadDeadline(time.Now().Add(patience)))
	packet := make([]byte, 4096)
	for {
		n, err := e.conn.Read(packet)
		if err != nil {
			t.Fatal("the event didn't come:", err)
		}
		event, err := yxc.ParseEvent(packet[:n])
		must(t, err)
		if ok(event) {
			return event
		}
	}
}

// none checks that nothing arrives for a moment.
func (e *events) none(t *testing.T) {
	t.Helper()
	must(t, e.conn.SetReadDeadline(time.Now().Add(100*time.Millisecond)))
	packet := make([]byte, 4096)
	if n, err := e.conn.Read(packet); err == nil {
		t.Errorf("unexpected event: %s", packet[:n])
	}
}
