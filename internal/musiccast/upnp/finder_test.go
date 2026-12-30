package upnp

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

const quickSearch = 300 * time.Millisecond

func TestSearch(t *testing.T) {
	receiver := serveText(t, musicCastXML)
	tv := serveText(t, strings.ReplaceAll(musicCastXML, "Yamaha Corporation", "Example Inc."))
	location := receiver.URL + descriptionPath
	group := newResponder(t,
		"\xff\xfe junk",
		"NOTIFY * HTTP/1.1\r\nLOCATION: "+location+"\r\n\r\n",
		searchAnswer("http://192.0.2.99/desc.xml"),
		searchAnswer(tv.URL),
		searchAnswer(location),
		// Without the empty line at the end, and the same receiver under another address.
		strings.TrimSuffix(searchAnswer(location+"?again"), "\r\n"),
	)
	f, _ := testFinder(t)
	f.group = group.addr()

	devices, err := f.Search(t.Context(), quickSearch)
	if err != nil {
		t.Fatal(err)
	}
	if len(devices) != 1 || devices[0].Name != "Den & Kitchen" ||
		devices[0].AVTransport.URL != receiver.URL+"/AVTransport/ctrl" {
		t.Errorf("got %+v", devices)
	}

	searches := group.received()
	if want := searchRounds * len(searchTargets); len(searches) != want {
		t.Errorf("got %d searches, want %d", len(searches), want)
	}
	want := "M-SEARCH * HTTP/1.1\r\nHOST: " + f.group.String() + "\r\nMAN: \"ssdp:discover\"\r\nMX: 1\r\n" +
		"ST: urn:schemas-upnp-org:device:MediaRenderer:1\r\n\r\n"
	if len(searches) == 0 || searches[0] != want {
		t.Errorf("got %q, want %q", searches, want)
	}
}

func TestSearchReadsADescriptionAgainAfterAFailure(t *testing.T) {
	var requests atomic.Int32
	receiver := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		if requests.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = io.WriteString(w, musicCastXML)
	})
	f, _ := testFinder(t)
	f.group = newResponder(t, searchAnswer(receiver.URL)).addr()
	devices, err := f.Search(t.Context(), quickSearch)
	if err != nil || len(devices) != 1 {
		t.Errorf("got %+v, error %v", devices, err)
	}
	if n := requests.Load(); n != 2 {
		t.Errorf("got %d requests, want 2", n)
	}
}

func TestSearchSortsByName(t *testing.T) {
	named := func(name, id string) string {
		xml := strings.Replace(musicCastXML, "Den &amp; Kitchen", name, 1)
		return strings.Replace(xml, "00a0de0000a6", id, 1)
	}
	b, a := serveText(t, named("B", "00a0de00000b")), serveText(t, named("A", "00a0de00000a"))
	f, _ := testFinder(t)
	f.group = newResponder(t, searchAnswer(b.URL), searchAnswer(a.URL)).addr()
	devices, err := f.Search(t.Context(), quickSearch)
	if err != nil || len(devices) != 2 || devices[0].Name != "A" {
		t.Errorf("got %+v, error %v", devices, err)
	}
}

func TestSearchFailures(t *testing.T) {
	broken := errors.New("broken")
	t.Run("no interface", func(t *testing.T) {
		f, _ := testFinder(t)
		f.interfaces = func() ([]networkInterface, error) { return nil, nil }
		if _, err := f.Search(t.Context(), quickSearch); !errors.Is(err, ErrNoNetwork) {
			t.Errorf("got error %v", err)
		}
		if err := f.Watch(t.Context(), nil); !errors.Is(err, ErrNoNetwork) {
			t.Errorf("got error %v", err)
		}
	})
	t.Run("interfaces unknown", func(t *testing.T) {
		f, _ := testFinder(t)
		f.interfaces = func() ([]networkInterface, error) { return nil, broken }
		if _, err := f.Search(t.Context(), quickSearch); !errors.Is(err, broken) {
			t.Errorf("got error %v", err)
		}
		if err := f.Watch(t.Context(), nil); !errors.Is(err, broken) {
			t.Errorf("got error %v", err)
		}
	})
	t.Run("nothing can be sent", func(t *testing.T) {
		f, _ := testFinder(t)
		f.group = &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)} // Port 0 can't be sent to.
		if _, err := f.Search(t.Context(), quickSearch); err == nil {
			t.Error("got no error")
		}
	})
	t.Run("canceled", func(t *testing.T) {
		f, _ := testFinder(t)
		f.group = newResponder(t).addr()
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()
		start := time.Now()
		if _, err := f.Search(ctx, time.Minute); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("got error %v", err)
		}
		if took := time.Since(start); took > 5*time.Second {
			t.Errorf("took %s to give up", took)
		}
	})
}

func announcement(nts, kind, location string) string {
	return "NOTIFY * HTTP/1.1\r\nHOST: 239.255.255.250:1900\r\nNT: urn:schemas-upnp-org:device:" + kind +
		":1\r\nNTS: " + nts + "\r\nLOCATION: " + location + "\r\n\r\n"
}

func TestWatch(t *testing.T) {
	receiver := serveText(t, musicCastXML)
	last := serveText(t, strings.Replace(musicCastXML, "Den &amp; Kitchen", "Last", 1))
	f, _ := testFinder(t)
	conn, sender := loopbackUDP(t), loopbackUDP(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	found, done := make(chan Device, 10), make(chan error, 1)
	go func() { done <- f.watch(ctx, conn, func(d Device) { found <- d }) }()

	for _, packet := range []string{
		"junk",
		announcement("ssdp:byebye", "MediaRenderer", receiver.URL),
		announcement("ssdp:alive", "MediaServer", receiver.URL),
		announcement("ssdp:alive", "MediaRenderer", "http://192.0.2.99/"),
		announcement("ssdp:alive", "MediaRenderer", serve(t, http.NotFound).URL),
		announcement("ssdp:alive", "MediaRenderer", serveText(t, "<root><device/></root>").URL),
		announcement("ssdp:alive", "MediaRenderer", receiver.URL),
		announcement("ssdp:alive", "MediaRenderer", receiver.URL),
		announcement("ssdp:alive", "MediaRenderer", last.URL),
	} {
		if _, err := sender.WriteTo([]byte(packet), conn.LocalAddr()); err != nil {
			t.Fatal(err)
		}
	}
	for _, want := range []string{"Den & Kitchen", "Last"} {
		select {
		case d := <-found:
			if d.Name != want {
				t.Errorf("got %q, want %q", d.Name, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("didn't find %q", want)
		}
	}
	cancel()
	if err := <-done; err != nil {
		t.Errorf("got error %v", err)
	}
}

// TestMulticast sends a real announcement if this computer has a suitable interface.
func TestMulticast(t *testing.T) {
	interfaces, err := homeInterfaces()
	if err != nil {
		t.Fatal(err)
	}
	if len(interfaces) == 0 {
		t.Skip("no interface with multicast")
	}
	f, _ := testFinder(t)
	probe := loopbackUDP(t) // Only to find a free port, so real devices don't disturb the test.
	f.group = &net.UDPAddr{IP: ssdpGroup.IP, Port: probe.LocalAddr().(*net.UDPAddr).Port}
	_ = probe.Close()
	conn, err := f.join(interfaces)
	if err != nil {
		t.Skipf("multicast isn't possible here: %v", err)
	}
	defer func() { _ = conn.Close() }()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	sender, err := listenUDP(ctx, net.JoinHostPort(interfaces[0].addr.String(), "0"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sender.Close() }()
	if err := sendRound(sender, f.group); err != nil {
		t.Skipf("multicast isn't possible here: %v", err)
	}
	if err := conn.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := conn.ReadFromUDP(make([]byte, maxPacket)); err != nil {
		t.Errorf("the group got nothing: %v", err)
	}
}

// yxcServer answers like a receiver's API, and serves descriptions on the same port if there are any.
func yxcServer(t *testing.T, description func(port int) string) (host string, port int) {
	t.Helper()
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/YamahaExtendedControl/v1/system/getDeviceInfo":
			_, _ = io.WriteString(w, `{"response_code":0,"model_name":"RX-S602","device_id":"00A0DE000602"}`)
		case r.URL.Path == descriptionPath && description != nil:
			_, _ = io.WriteString(w, description(portOf(t, server)))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return strings.TrimPrefix(server.URL, "http://"), portOf(t, server)
}

func TestDescribe(t *testing.T) {
	t.Run("on the same port", func(t *testing.T) {
		host, port := yxcServer(t, withYXCPort)
		f, _ := testFinder(t)
		checkDescribed(t, f, host, port)
	})
	t.Run("by name", func(t *testing.T) {
		host, port := yxcServer(t, withYXCPort)
		f, _ := testFinder(t)
		checkDescribed(t, f, strings.Replace(host, "127.0.0.1", "localhost", 1), port)
	})
	t.Run("on the usual port", func(t *testing.T) {
		host, port := yxcServer(t, nil)
		f, _ := testFinder(t)
		f.descriptionPort = portOf(t, serveText(t, withYXCPort(port)))
		checkDescribed(t, f, host, port)
	})
	t.Run("by asking", func(t *testing.T) {
		host, port := yxcServer(t, nil)
		f, _ := testFinder(t)
		// Another receiver on the same address has to be passed over.
		other := serveText(t, musicCastXML)
		f.descriptionPort = portOf(t, other)
		right := serveText(t, withYXCPort(port))
		f.ssdpPort = newResponder(t, searchAnswer(other.URL), searchAnswer(right.URL)).addr().Port
		checkDescribed(t, f, host, port)
	})
}

func checkDescribed(t *testing.T, f *Finder, host string, port int) {
	t.Helper()
	d, err := f.Describe(t.Context(), host)
	if err != nil {
		t.Fatal(err)
	}
	if d.Host != "127.0.0.1" || d.Port != port || d.Name != "Den & Kitchen" || d.AVTransport.URL == "" {
		t.Errorf("got %+v", d)
	}
}

func TestDescribeWithoutDescription(t *testing.T) {
	host, port := yxcServer(t, nil)
	f, logs := testFinder(t)
	f.descriptionPort = portOf(t, serve(t, http.NotFound))
	f.ssdpPort = newResponder(t).addr().Port
	d, err := f.Describe(t.Context(), host)
	want := Device{Host: "127.0.0.1", Port: port, Name: "RX-S602", Model: "RX-S602"}
	if err != nil || d != want {
		t.Errorf("got %+v, error %v, want %+v", d, err, want)
	}
	if !strings.Contains(logs.String(), "level=WARN") {
		t.Errorf("logged %q", logs)
	}
}

func TestDescribeFailures(t *testing.T) {
	f, _ := testFinder(t)
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	other := serveText(t, "<html></html>")
	for host, want := range map[string]error{
		strings.TrimPrefix(closed.URL, "http://"): yxc.ErrUnreachable,
		strings.TrimPrefix(other.URL, "http://"):  yxc.ErrBadAnswer,
		"receiver.invalid":                        yxc.ErrUnreachable,
		"127.0.0.1:0":                             nil,
		"127.0.0.1:99999":                         nil,
		"2001:db8::1":                             nil,
	} {
		_, err := f.Describe(t.Context(), host)
		if err == nil || (want != nil && !errors.Is(err, want)) {
			t.Errorf("%s: got error %v, want %v", host, err, want)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, host := range []string{"127.0.0.1", "receiver.invalid"} {
		if _, err := f.Describe(ctx, host); !errors.Is(err, context.Canceled) || errors.Is(err, yxc.ErrUnreachable) {
			t.Errorf("%s: got error %v after canceling", host, err)
		}
	}
}
