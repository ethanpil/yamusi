package upnp

import (
	"bytes"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// musicCastXML is laid out like the example in Yamaha's specification.
const musicCastXML = `<?xml version="1.0" encoding="utf-8" ?>
<root xmlns="urn:schemas-upnp-org:device-1-0" xmlns:yamaha="urn:schemas-yamaha-com:device-1-0">
 <specVersion><major>1</major><minor>0</minor></specVersion>
 <device>
  <dlna:X_DLNADOC xmlns:dlna="urn:schemas-dlna-org:device-1-0">DMR-1.50</dlna:X_DLNADOC>
  <deviceType>urn:schemas-upnp-org:device:MediaRenderer:1</deviceType>
  <friendlyName>Den &amp; Kitchen</friendlyName>
  <manufacturer>Yamaha Corporation</manufacturer>
  <modelName>RX-A6A</modelName>
  <UDN>uuid:00000000-0000-0000-0000-00a0de0000a6</UDN>
  <serviceList>
   <service>
    <serviceType>urn:schemas-upnp-org:service:RenderingControl:1</serviceType>
    <controlURL>/RenderingControl/ctrl</controlURL>
   </service>
   <service>
    <serviceType>urn:schemas-upnp-org:service:AVTransport:1</serviceType>
    <controlURL>/AVTransport/ctrl</controlURL>
   </service>
  </serviceList>
 </device>
 <yamaha:X_device>
  <yamaha:X_URLBase>http://127.0.0.1:80/</yamaha:X_URLBase>
  <yamaha:X_serviceList>
   <yamaha:X_service><yamaha:X_controlURL>/YamahaRemoteControl/ctrl</yamaha:X_controlURL></yamaha:X_service>
   <yamaha:X_service><yamaha:X_yxcControlURL>/YamahaExtendedControl/v1/</yamaha:X_yxcControlURL></yamaha:X_service>
  </yamaha:X_serviceList>
 </yamaha:X_device>
</root>`

// withYXCPort returns a description that claims another port for its API.
func withYXCPort(port int) string {
	return strings.Replace(musicCastXML, "127.0.0.1:80/", "127.0.0.1:"+strconv.Itoa(port)+"/", 1)
}

func portOf(t *testing.T, server *httptest.Server) int {
	t.Helper()
	u, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}
	return port
}

func serve(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return server
}

func serveText(t *testing.T, text string) *httptest.Server {
	t.Helper()
	return serve(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, text) })
}

// responder answers SSDP searches on loopback, which stands in for the multicast group.
type responder struct {
	conn *net.UDPConn

	mu       sync.Mutex
	searches []string
}

func newResponder(t *testing.T, answers ...string) *responder {
	t.Helper()
	r := &responder{conn: loopbackUDP(t)}
	var done sync.WaitGroup
	done.Go(func() { r.run(answers) })
	t.Cleanup(func() {
		_ = r.conn.Close()
		done.Wait()
	})
	return r
}

func (r *responder) run(answers []string) {
	buffer := make([]byte, 2048)
	for {
		n, from, err := r.conn.ReadFromUDP(buffer)
		if err != nil {
			return
		}
		r.mu.Lock()
		r.searches = append(r.searches, string(buffer[:n]))
		r.mu.Unlock()
		for _, answer := range answers {
			_, _ = r.conn.WriteToUDP([]byte(answer), from)
		}
	}
}

func (r *responder) received() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.searches...)
}

func (r *responder) addr() *net.UDPAddr { return r.conn.LocalAddr().(*net.UDPAddr) }

func loopbackUDP(t *testing.T) *net.UDPConn {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func searchAnswer(location string) string {
	return "HTTP/1.1 200 OK\r\nCACHE-CONTROL: max-age=1800\r\nLOCATION: " + location +
		"\r\nST: urn:schemas-upnp-org:device:MediaRenderer:1\r\n\r\n"
}

func loopbackInterfaces(t *testing.T) func() ([]networkInterface, error) {
	t.Helper()
	all, err := net.Interfaces()
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range all {
		if i.Flags&net.FlagLoopback != 0 {
			return func() ([]networkInterface, error) {
				return []networkInterface{{i, netip.MustParseAddr("127.0.0.1")}}, nil
			}
		}
	}
	t.Skip("no loopback interface")
	return nil
}

// testFinder returns a Finder that never leaves loopback, and what it logs.
func testFinder(t *testing.T) (*Finder, *syncBuffer) {
	t.Helper()
	logs := &syncBuffer{}
	f := NewFinder(slog.New(slog.NewTextHandler(logs, nil)))
	f.interfaces = loopbackInterfaces(t)
	return f, logs
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}
