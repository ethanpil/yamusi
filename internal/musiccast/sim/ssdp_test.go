package sim

import (
	"bufio"
	"bytes"
	"encoding/xml"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestSearch(t *testing.T) {
	r, _ := start(t, Options{Fixture: RXA6A, SSDP: "127.0.0.1:0"})
	conn := listenForEvents(t).conn
	ask := func(target string, wait time.Duration) *http.Response {
		t.Helper()
		packet := "M-SEARCH * HTTP/1.1\r\nHOST: " + SSDPAddr + "\r\nMAN: \"ssdp:discover\"\r\nMX: 1\r\nST: " + target + "\r\n\r\n"
		_, err := conn.WriteTo([]byte(packet), r.ssdp.LocalAddr())
		must(t, err)
		must(t, conn.SetReadDeadline(time.Now().Add(wait)))
		answer := make([]byte, 2048)
		n, err := conn.Read(answer)
		if err != nil {
			return nil
		}
		res, err := http.ReadResponse(bufio.NewReader(bytes.NewReader(answer[:n])), nil)
		must(t, err)
		return res
	}
	for _, target := range []string{rendererType, "ssdp:all", "upnp:rootdevice", r.uuid()} {
		if res := ask(target, patience); res == nil || res.Header.Get("Location") != r.Location() || !strings.Contains(res.Header.Get("Usn"), r.DeviceID()) {
			t.Errorf("%s: %+v", target, res)
		}
	}
	if ask("urn:schemas-upnp-org:device:MediaServer:1", 100*time.Millisecond) != nil {
		t.Error("the receiver claims to be a media server")
	}
	r.SetOffline(true)
	if ask(rendererType, 100*time.Millisecond) != nil {
		t.Error("an offline receiver answered")
	}
}

func TestSharedMulticast(t *testing.T) {
	// Several receivers have to be able to wait on the same port.
	for range 2 {
		conn, err := listenSSDP("239.255.255.250:1901")
		if err != nil {
			t.Skip("no multicast here:", err)
		}
		defer func(conn *net.UDPConn) { _ = conn.Close() }(conn)
	}
}

func TestDescription(t *testing.T) {
	r, _ := start(t, Options{Fixture: RXA6A, Name: "Den & Bar"})
	res, err := http.Get(r.Location())
	must(t, err)
	defer res.Body.Close()
	var doc struct {
		Name         string `xml:"device>friendlyName"`
		Manufacturer string `xml:"device>manufacturer"`
		UDN          string `xml:"device>UDN"`
		Services     []struct {
			Type    string `xml:"serviceType"`
			Control string `xml:"controlURL"`
		} `xml:"device>serviceList>service"`
		Base    string `xml:"X_device>X_URLBase"`
		Control string `xml:"X_device>X_serviceList>X_service>X_yxcControlURL"`
	}
	must(t, xml.NewDecoder(res.Body).Decode(&doc))
	if doc.Name != "Den & Bar" || doc.Manufacturer != "Yamaha Corporation" || !strings.HasSuffix(doc.UDN, r.DeviceID()) ||
		len(doc.Services) != 1 || doc.Services[0].Type != transportService || doc.Services[0].Control != transportPath ||
		doc.Base != "http://"+r.Addr()+"/" || doc.Control != controlPath {
		t.Errorf("description: %+v", doc)
	}
}
