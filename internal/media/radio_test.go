package media

import (
	"bufio"
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// mp3Stream returns MP3 frames without the header that files start with.
func mp3Stream(t *testing.T, args ...string) []byte {
	t.Helper()
	return readFile(t, makeAudio(t, "s.mp3", 4, append(args, "-write_xing", "0", "-id3v2_version", "0")...))
}

// withTitles mixes titles into the sound like Icecast.
func withTitles(sound []byte, interval int, titles ...string) []byte {
	var out []byte
	for i := 0; len(sound) >= interval; i++ {
		out = append(out, sound[:interval]...)
		sound = sound[interval:]
		text := ""
		if i < len(titles) {
			text = "StreamTitle='" + titles[i] + "';StreamUrl='';"
		}
		units := (len(text) + 15) / 16
		out = append(append(out, byte(units)), text...)
		out = append(out, make([]byte, units*16-len(text))...)
	}
	return append(out, sound...)
}

// station is a fake station's server. Each connection gets the sound once, and then an end.
type station struct {
	*httptest.Server
	mux         *http.ServeMux
	connections atomic.Int32
}

func newStation(t *testing.T) *station {
	t.Helper()
	st := &station{mux: http.NewServeMux()}
	st.Server = httptest.NewServer(st.mux)
	t.Cleanup(func() { st.CloseClientConnections(); st.Close() })
	return st
}

// play serves sound at a path. hold keeps the connection open after it.
func (st *station) play(path, contentType string, sound []byte, hold bool, header ...string) {
	st.mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
		st.connections.Add(1)
		w.Header().Set("Content-Type", contentType)
		for i := 0; i < len(header); i += 2 {
			w.Header().Set(header[i], header[i+1])
		}
		_, _ = w.Write(sound)
		_ = http.NewResponseController(w).Flush()
		if hold {
			<-r.Context().Done()
		}
	})
}

func (s *setup) station(t *testing.T, address string) Item {
	t.Helper()
	s.lib.stations["st"] = address
	item, err := s.Station(t.Context(), StationRequest{ReceiverHost: "127.0.0.1", StationID: "st", Tag: "x"})
	if err != nil {
		t.Fatal(err)
	}
	return item
}

// listen reads size bytes of a stream that doesn't end.
func listen(t *testing.T, url string, size int) (*http.Response, []byte) {
	t.Helper()
	response := request(t, http.MethodGet, url, "Icy-MetaData", "1")
	defer func() { _ = response.Body.Close() }()
	data := make([]byte, size)
	if n, err := io.ReadFull(response.Body, data); err != nil {
		t.Fatalf("got %s, and after %d bytes %v", response.Status, n, err)
	}
	return response, data
}

func TestRadioPassesMP3(t *testing.T) {
	sound := mp3Stream(t)
	origin := newStation(t)
	origin.play("/live", "audio/mpeg", withTitles(sound, 1000, "Paper Moons - It's Late", "", "Paper Moons - It's Late", "Caf\xe9"),
		true, "Icy-Metaint", "1000", "Icy-Name", "Test FM")
	origin.mux.HandleFunc("/list.pls", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "audio/x-scpls")
		_, _ = fmt.Fprintf(w, "[playlist]\r\nNumberOfEntries=2\r\nFile1=%s/dead\r\nTitle1=x\r\nFile2=/moved\r\n", origin.URL)
	})
	origin.mux.Handle("/moved", http.RedirectHandler("/live", http.StatusFound))
	origin.mux.HandleFunc("/list.m3u", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "#EXTM3U\n#EXTINF:-1,x\n/list.pls\n")
	})
	s := newSetup(t)

	item := s.station(t, origin.URL+"/list.m3u")
	if item.MIME != "audio/mpeg" || item.Duration != 0 || item.Seekable || !strings.HasSuffix(item.URL, "/live.mp3") {
		t.Errorf("got %+v", item)
	}
	response, data := listen(t, item.URL, len(sound)-2000)
	if !bytes.Equal(data, sound[:len(data)]) {
		t.Error("the sound was changed")
	}
	if got := response.Header.Get("contentFeatures.dlna.org"); got != dlnaLive {
		t.Errorf("got DLNA features %q", got)
	}
	for name := range response.Header {
		if strings.HasPrefix(name, "Icy") {
			t.Errorf("the receiver got %s", name)
		}
	}
	if got := s.seenTitles(); !slices.Equal(got, []string{"Paper Moons - It's Late", "", "Paper Moons - It's Late", "Café"}) {
		t.Errorf("got titles %q", got)
	}
	info, err := s.ProbeStation(t.Context(), origin.URL+"/live")
	if err != nil || info != (StationInfo{Name: "Test FM", Codec: "mp3", Original: true}) {
		t.Errorf("got %+v, %v", info, err)
	}
}

func TestRadioOverHTTPS(t *testing.T) {
	sound := mp3Stream(t)
	secure := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		w.Header().Set("Icy-Metaint", "1000")
		_, _ = w.Write(withTitles(sound, 1000, "A - B"))
		_ = http.NewResponseController(w).Flush()
		<-r.Context().Done()
	}))
	defer secure.Close()
	defer secure.CloseClientConnections()
	origin := newStation(t)
	origin.mux.Handle("/", http.RedirectHandler(secure.URL, http.StatusMovedPermanently))
	s := newSetup(t)
	if _, err := s.ProbeStation(t.Context(), origin.URL); !errors.Is(err, ErrStationUnreachable) {
		t.Errorf("a certificate that nobody trusts: got %v", err)
	}
	s.upstream.client.Transport.(*http.Transport).TLSClientConfig = secure.Client().Transport.(*http.Transport).TLSClientConfig
	if _, data := listen(t, s.station(t, origin.URL).URL, len(sound)-2000); !bytes.Equal(data, sound[:len(data)]) {
		t.Error("the sound was changed")
	}
	if got := s.seenTitles(); !slices.Equal(got, []string{"A - B"}) {
		t.Errorf("got titles %q", got)
	}
}

func TestRadioPassesPlainAAC(t *testing.T) {
	sound := readFile(t, makeAudio(t, "s.aac", 3, "-ar", "44100", "-b:a", "128k"))
	origin := newStation(t)
	origin.play("/", "audio/aac", sound, true)
	s := newSetup(t)
	item := s.station(t, origin.URL)
	if item.MIME != "audio/aac" {
		t.Errorf("got %+v", item)
	}
	if _, data := listen(t, item.URL, len(sound)-3000); !bytes.Equal(data, sound[:len(data)]) {
		t.Error("the sound was changed")
	}
}

func TestRadioConverts(t *testing.T) {
	origin := newStation(t)
	origin.play("/ogg", "application/ogg", readFile(t, makeAudio(t, "s.ogg", 4, "-c:a", "libopus")), true)
	// Like HE-AAC, whose core has a low rate.
	origin.play("/low", "audio/aac", readFile(t, makeAudio(t, "s.aac", 4, "-ar", "22050")), true)
	origin.play("/low.mp3", "audio/mpeg", mp3Stream(t, "-ar", "22050"), true)
	s := newSetup(t)
	for _, path := range []string{"/ogg", "/low", "/low.mp3"} {
		item := s.station(t, origin.URL+path)
		if item.MIME != "audio/mpeg" {
			t.Errorf("%s: got %+v", path, item)
		}
		// Two seconds at 320 kbit/s.
		_, data := listen(t, item.URL, 80_000)
		if got := probeData(t, data); got.Codec != "mp3" || got.Rate != "48000" || got.Channels != 2 {
			t.Errorf("%s: got %+v", path, got)
		}
	}
}

func TestRadioSurvivesDrops(t *testing.T) {
	sound := mp3Stream(t, "-ar", "44100")
	origin := newStation(t)
	origin.play("/drops", "audio/mpeg", sound, false)
	s := newSetup(t)
	item := s.station(t, origin.URL+"/drops")
	before := origin.connections.Load()
	_, data := listen(t, item.URL, len(sound)*5/2)
	if got := origin.connections.Load() - before; got != 3 {
		t.Errorf("it connected %d times", got)
	}
	if got := probeData(t, data); got.Codec != "mp3" || got.Rate != "44100" {
		t.Errorf("got %+v", got)
	}
}

func TestRadioKeepsItsFormat(t *testing.T) {
	first, second := mp3Stream(t, "-ar", "44100"), readFile(t, makeAudio(t, "s.aac", 4, "-ar", "32000"))
	origin := newStation(t)
	origin.mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if origin.connections.Add(1) <= 2 { // The first one is the probe.
			_, _ = w.Write(first)
			return
		}
		_, _ = w.Write(second)
		_ = http.NewResponseController(w).Flush()
		<-r.Context().Done()
	})
	s := newSetup(t)
	_, data := listen(t, s.station(t, origin.URL).URL, len(first)+60_000)
	reader := frameReader{source: bufio.NewReaderSize(bytes.NewReader(data), sniffLimit)}
	count := 0
	for {
		f, _, err := reader.next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil || f.codec != codecMP3 || f.rate != 44_100 {
			t.Fatalf("frame %d: got %+v, %v", count, f, err)
		}
		count++
	}
	if count < 150 {
		t.Errorf("only %d frames", count)
	}
}

func TestStationProblems(t *testing.T) {
	origin := newStation(t)
	origin.play("/page", "text/html; charset=utf-8", []byte("<html>"), false)
	origin.play("/endless.m3u", "audio/x-mpegurl", []byte("/endless.m3u"), false)
	origin.play("/empty.pls", "audio/x-scpls", []byte("[playlist]\n"), false)
	origin.play("/silent", "audio/mpeg", nil, false)
	origin.play("/error", "audio/mpeg", []byte("\r\n<!DOCTYPE html><title>Gone</title>"), false)
	origin.mux.HandleFunc("/boast", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Icy-Name", strings.Repeat("x", 2*maxHeaderSize))
	})
	origin.mux.Handle("/file", http.RedirectHandler("file:///etc/passwd", http.StatusFound))
	s := newSetup(t)
	for address, want := range map[string]error{
		origin.URL + "/page":        ErrNotStation,
		origin.URL + "/endless.m3u": ErrNotStation,
		origin.URL + "/empty.pls":   ErrNotStation,
		origin.URL + "/silent":      ErrNotStation,
		origin.URL + "/error":       ErrNotStation,
		origin.URL + "/boast":       ErrStationUnreachable,
		origin.URL + "/missing":     ErrStationUnreachable,
		origin.URL + "/file":        ErrStationAddress,
		"http://127.0.0.1:1/":       ErrStationUnreachable,
		"file:///etc/passwd":        ErrStationAddress,
		"no address":                ErrStationAddress,
	} {
		if _, err := s.ProbeStation(t.Context(), address); !errors.Is(err, want) {
			t.Errorf("%s: got %v", address, err)
		}
	}

	s.lib.stations["bad"] = origin.URL + "/page"
	s.codecs.set(origin.URL+"/page", codecMP3)
	item, err := s.Station(t.Context(), StationRequest{ReceiverHost: "127.0.0.1", StationID: "bad"})
	if err != nil {
		t.Fatal(err)
	}
	if response, _ := get(t, item.URL); response.StatusCode != http.StatusBadGateway {
		t.Errorf("got %s", response.Status)
	}
}

// A station with playlists that name each other must not make yamusi flood a server.
func TestPlaylistsWithoutEnd(t *testing.T) {
	origin := newStation(t)
	origin.play("/loop.m3u", "audio/x-mpegurl", []byte(strings.Repeat("/loop.m3u\n", 500)), false)
	origin.play("/dead.m3u", "audio/x-mpegurl", []byte(strings.Repeat("/missing\n", 500)), false)
	s := newSetup(t)
	for path, want := range map[string]error{"/loop.m3u": ErrNotStation, "/dead.m3u": ErrStationUnreachable} {
		before := origin.connections.Load()
		if _, err := s.ProbeStation(t.Context(), origin.URL+path); !errors.Is(err, want) {
			t.Errorf("%s: got %v", path, err)
		}
		if n := origin.connections.Load() - before; n > maxAttempts {
			t.Errorf("%s: %d connections", path, n)
		}
	}
}

func TestStrangersCantLeadHome(t *testing.T) {
	needFFmpeg(t)
	const home = "http://10.255.255.1:1/v1/main/setVolume?volume=161" // Nothing has to be there.
	origin := newStation(t)
	origin.mux.Handle("/redirect", http.RedirectHandler(home, http.StatusFound))
	origin.play("/list.m3u", "audio/x-mpegurl", []byte(home), false)
	s := newSetup(t) // Here, this machine counts as the internet.
	for _, path := range []string{"/redirect", "/list.m3u"} {
		if _, err := s.ProbeStation(t.Context(), origin.URL+path); !errors.Is(err, ErrStationAddress) {
			t.Errorf("%s: got %v", path, err)
		}
	}

	// People may enter an address at home, but Radio Browser may not have one.
	s.lib.stations["home"] = home
	for _, foreign := range []bool{true, false} {
		s.lib.foreign = foreign
		ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
		_, err := s.Station(ctx, StationRequest{ReceiverHost: "127.0.0.1", StationID: "home"})
		cancel()
		if errors.Is(err, ErrStationAddress) != foreign {
			t.Errorf("foreign %v: got %v", foreign, err)
		}
	}

	p, err := s.hlsProxy()
	if err != nil {
		t.Fatal(err)
	}
	// A run of FFmpeg may go home until a server on the internet has answered it.
	fetch := func(run *http.Client, address string) string {
		response, err := run.Get(address)
		if err != nil {
			return "" // Nobody is at home.
		}
		defer func() { _ = response.Body.Close() }()
		answer, _ := io.ReadAll(response.Body)
		return string(answer)
	}
	start := func(foreign bool) (run *http.Client, end func()) {
		env, end := p.begin(foreign)
		proxied, _ := url.Parse(strings.TrimPrefix(env[0], "http_proxy="))
		return &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxied)}, Timeout: 200 * time.Millisecond}, end
	}
	refused := func(run *http.Client) bool { return strings.Contains(fetch(run, home), ErrStationAddress.Error()) }
	foreigner, end := start(true)
	defer end()
	one, endOne := start(false)
	other, endOther := start(false)
	defer endOther()
	if !refused(foreigner) || refused(one) || refused(other) {
		t.Error("only the foreign run must be refused")
	}
	if text := fetch(one, origin.URL+"/list.m3u"); text != home {
		t.Errorf("got %q", text)
	}
	if !refused(one) || refused(other) {
		t.Error("only the run that was on the internet must be refused")
	}
	endOne()
	if response, err := one.Get(origin.URL + "/list.m3u"); err != nil || response.StatusCode != http.StatusProxyAuthRequired {
		t.Errorf("after the run: got %v, %v", response, err)
	} else {
		_ = response.Body.Close()
	}
	if len(p.runs) != 2 {
		t.Errorf("%d runs are left", len(p.runs))
	}
}

// atHome starts a server and returns its address, which looks like one in a home network. Not every machine has one.
func (s *setup) atHome(t *testing.T, handler http.Handler) string {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	const home = "10.255.255.1:80"
	transport := s.upstream.client.Transport.(*http.Transport)
	dial := transport.DialContext
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		if address != home {
			return dial(ctx, network, address)
		}
		if ctx.Value(trailKey{}).(*trail).foreign.Load() {
			return nil, ErrStationAddress
		}
		return new(net.Dialer).DialContext(ctx, network, server.Listener.Addr().String())
	}
	return "http://" + home
}

// A station with an address at home moved to the internet, and its new server tries to lead back.
func TestHLSFromHomeCantLeadBackHome(t *testing.T) {
	needFFmpeg(t)
	var commands atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/", func(http.ResponseWriter, *http.Request) { commands.Add(1) })
	s := newSetup(t) // Here, this machine counts as the internet.
	home := s.atHome(t, mux)
	command := home + "/v1/main/setVolume?volume=161"
	internet := newStation(t)
	const head = "#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXTINF:2,\n"
	internet.play("/direct.m3u8", "application/vnd.apple.mpegurl", []byte(head+command+"\n#EXT-X-ENDLIST\n"), false)
	internet.play("/moved.m3u8", "application/vnd.apple.mpegurl", []byte(head+"/redirect\n#EXT-X-ENDLIST\n"), false)
	internet.mux.Handle("/redirect", http.RedirectHandler(command, http.StatusFound))
	r := &relay{server: s.Server, codec: codecMP3, out: &receiverWriter{response: &response{ResponseWriter: httptest.NewRecorder()}}}
	for _, name := range []string{"/direct.m3u8", "/moved.m3u8"} {
		mux.HandleFunc(name, func(w http.ResponseWriter, _ *http.Request) {
			_, _ = fmt.Fprintf(w, "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=128000\n%s\n", internet.URL+name)
		})
		if err := r.convertHLS(t.Context(), &stream{hls: home + name}); err == nil || errors.Is(err, io.EOF) {
			t.Errorf("%s: got %v", name, err)
		}
	}
	if internet.connections.Load() == 0 {
		t.Error("it didn't get as far as the internet")
	}
	if n := commands.Load(); n > 0 {
		t.Errorf("%d commands arrived at home", n)
	}
}

// A station that is only at home plays, also after its connection broke.
func TestHLSAtHome(t *testing.T) {
	files := http.FileServer(http.Dir(makeHLS(t)))
	var playlists atomic.Int32
	s := newSetup(t)
	home := s.atHome(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/main.m3u8" {
			playlists.Add(1)
			_, _ = io.WriteString(w, "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=128000\n/live.m3u8\n")
			return
		}
		files.ServeHTTP(w, r)
	}))
	item := s.station(t, home+"/main.m3u8")
	before := playlists.Load()
	// The playlist ends after 6 seconds, so this takes a second run. Each run also looks at the playlist first.
	_, data := listen(t, item.URL, 9*radioBitrate*1000/8)
	if got := probeData(t, data); got.Codec != "mp3" || playlists.Load()-before < 4 {
		t.Errorf("got %+v after %d playlists", got, playlists.Load()-before)
	}
}

func TestAllowedAddresses(t *testing.T) {
	for address, want := range map[string]bool{
		"192.0.2.1": true, "192.168.1.20": true, "10.0.0.5": true, "172.16.0.1": true, "2001:db8::1": true, "fd12::1": true,
		"127.0.0.1": false, "127.8.8.8": false, "::1": false, "0.0.0.0": false, "::": false, "0.1.2.3": false,
		"169.254.169.254": false, "fe80::1": false, "fe80::1%eth0": false, "fd00:ec2::254": false, "100.100.100.200": false,
		"224.0.0.1": false, "ff02::1": false, "255.255.255.255": false, "::ffff:127.0.0.1": false,
		"::ffff:169.254.169.254": false, "64:ff9b::7f00:1": false, "2002:a9fe:a9fe::1": false, "64:ff9b::808:808": true,
	} {
		if got := allowedAddress(netip.MustParseAddr(address), false); got != want {
			t.Errorf("%s: got %v", address, got)
		}
	}
}

func TestStationsCantReachThisMachine(t *testing.T) {
	origin := newStation(t)
	origin.play("/", "audio/mpeg", []byte("secret"), false)
	s := newSetup(t, func(o *Options) { o.AllowLoopback = false })
	port := origin.Listener.Addr().(*net.TCPAddr).Port
	for _, host := range []string{"127.0.0.1", "localhost", "[::ffff:127.0.0.1]", "0.0.0.0"} {
		if _, err := s.ProbeStation(t.Context(), fmt.Sprintf("http://%s:%d/", host, port)); !errors.Is(err, ErrStationAddress) {
			t.Errorf("%s: got %v", host, err)
		}
	}
	if origin.connections.Load() != 0 {
		t.Error("it connected")
	}
}

// lanAddress returns an address of this machine that stations may have.
func lanAddress(t *testing.T) string {
	t.Helper()
	all, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range all {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && allowedAddress(netip.MustParseAddr(n.IP.String()), false) {
			return n.IP.String()
		}
	}
	t.Skip("this machine has no network address besides loopback")
	return ""
}

// An allowed server leads to this machine in every way it can.
func TestStationsCantLeadToThisMachine(t *testing.T) {
	needFFmpeg(t)
	host := lanAddress(t)
	victim := newStation(t)
	victim.play("/", "audio/mpeg", []byte("secret"), false)
	port := victim.Listener.Addr().(*net.TCPAddr).Port

	listener, err := new(net.ListenConfig).Listen(t.Context(), "tcp", host+":0")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	origin := &httptest.Server{Listener: listener, Config: &http.Server{Handler: mux, ReadHeaderTimeout: time.Second}}
	origin.Start()
	defer origin.Close()
	s := newSetup(t, func(o *Options) { o.AllowLoopback = false })
	r := &relay{server: s.Server, codec: codecMP3, out: &receiverWriter{response: &response{ResponseWriter: httptest.NewRecorder()}}}
	for i, target := range []string{"127.0.0.1", "localhost", "0.0.0.0", "[::ffff:127.0.0.1]"} {
		target = fmt.Sprintf("http://%s:%d/a.mp3", target, port)
		path := "/" + strconv.Itoa(i)
		mux.Handle(path+"/redirect", http.RedirectHandler(target, http.StatusFound))
		mux.HandleFunc(path+"/list.m3u", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = fmt.Fprintf(w, "#EXTM3U\n%s\n", target)
		})
		const head = "#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXTINF:2,\n"
		mux.HandleFunc(path+"/direct.m3u8", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = fmt.Fprintf(w, head+"%s\n#EXT-X-ENDLIST\n", target)
		})
		mux.HandleFunc(path+"/moved.m3u8", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, head+"redirect\n#EXT-X-ENDLIST\n")
		})
		for _, name := range []string{"/redirect", "/list.m3u"} {
			if _, err := s.ProbeStation(t.Context(), origin.URL+path+name); !errors.Is(err, ErrStationAddress) {
				t.Errorf("%s from %s: got %v", target, name, err)
			}
		}
		for _, name := range []string{"/direct.m3u8", "/moved.m3u8"} {
			if err := r.convertHLS(t.Context(), &stream{hls: origin.URL + path + name}); err == nil || errors.Is(err, io.EOF) {
				t.Errorf("%s from %s: got %v", target, name, err)
			}
		}
	}
	if victim.connections.Load() != 0 {
		t.Error("it connected")
	}
}

func TestOldShoutcast(t *testing.T) {
	listener, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		_, _ = http.ReadRequest(bufio.NewReader(conn))
		_, _ = io.WriteString(conn, "ICY 200 OK\r\nicy-name:Old FM\r\ncontent-type:audio/mpeg\r\n\r\nsound")
		_ = conn.Close()
	}()
	st, err := newUpstream(true).open(t.Context(), "http://"+listener.Addr().String(), false, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.close()
	if data, err := io.ReadAll(st.body); err != nil || string(data) != "sound" || st.name != "Old FM" {
		t.Errorf("got %q from %q, %v", data, st.name, err)
	}
}

// makeHLS returns a directory with a playlist that has an end, so that a test needs no live encoder.
func makeHLS(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	out, err := exec.CommandContext(t.Context(), "ffmpeg", "-loglevel", "error", "-i", makeAudio(t, "a.wav", 6),
		"-c:a", "aac", "-f", "hls", "-hls_time", "2", "-hls_list_size", "0", filepath.Join(dir, "live.m3u8")).CombinedOutput()
	if err != nil {
		t.Fatalf("make HLS: %v: %s", err, out)
	}
	return dir
}

func TestHLS(t *testing.T) {
	dir := makeHLS(t)
	for name, start := range map[string]func(http.Handler) *httptest.Server{
		"http": httptest.NewServer, "https": httptest.NewTLSServer,
	} {
		t.Run(name, func(t *testing.T) {
			var segments atomic.Int32
			origin := start(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, ".ts") {
					segments.Add(1)
				}
				http.FileServer(http.Dir(dir)).ServeHTTP(w, r)
			}))
			defer origin.Close()
			s := newSetup(t)
			s.upstream.client.Transport.(*http.Transport).TLSClientConfig = origin.Client().Transport.(*http.Transport).TLSClientConfig
			item := s.station(t, origin.URL+"/live.m3u8")
			_, data := listen(t, item.URL, 5*radioBitrate*1000/8)
			if got := probeData(t, data); got.Codec != "mp3" || segments.Load() < 3 {
				t.Errorf("got %+v from %d segments", got, segments.Load())
			}
		})
	}
}

// Everything in these playlists has a full address, or none but the host.
func TestHLSOverHTTPS(t *testing.T) {
	files := http.FileServer(http.Dir(makeHLS(t)))
	key, plain := bytes.Repeat([]byte{1}, 16), atomic.Int32{}
	encrypted := encryptedHLS(t, key)
	var origin *httptest.Server
	origin = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, password, _ := r.BasicAuth(); r.URL.Path == "/private.m3u8" && (user != "me" || password != "secret") {
			w.Header().Set("WWW-Authenticate", `Basic realm="x"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		host := origin.Listener.Addr().String()
		switch r.URL.Path {
		case "/moved.m3u8":
			http.Redirect(w, r, origin.URL+"/main.m3u8", http.StatusFound)
		case "/main.m3u8", "/private.m3u8":
			_, _ = fmt.Fprintf(w, "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=128000\n%s/list.m3u8\n", origin.URL)
		case "/list.m3u8":
			_, _ = fmt.Fprintf(w, "#EXTM3U\n#EXT-X-TARGETDURATION:3\n#EXTINF:2,\n%s/live0.ts?next=https://x\n"+
				"#EXTINF:2,\n//%s/segment\n#EXT-X-ENDLIST\n", origin.URL, host)
		case "/locked.m3u8":
			_, _ = fmt.Fprintf(w, "#EXTM3U\n#EXT-X-TARGETDURATION:3\n#EXT-X-KEY:METHOD=AES-128,URI=\"%s/key\",IV=0x%032x\n"+
				"#EXTINF:6,\nsecret.ts\n#EXT-X-ENDLIST\n", origin.URL, 0)
		case "/segment":
			http.Redirect(w, r, "https://"+host+"/live1.ts", http.StatusFound)
		case "/key":
			_, _ = w.Write(key)
		case "/secret.ts":
			_, _ = w.Write(encrypted)
		case "/live0.ts":
			if r.URL.RawQuery != "next=https://x" {
				plain.Add(1)
			}
			fallthrough
		default:
			files.ServeHTTP(w, r)
		}
	}))
	defer origin.Close()
	s := newSetup(t)
	s.upstream.client.Transport.(*http.Transport).TLSClientConfig = origin.Client().Transport.(*http.Transport).TLSClientConfig
	private := strings.Replace(origin.URL, "://", "://me:secret@", 1)
	for _, address := range []string{origin.URL + "/moved.m3u8", private + "/private.m3u8", origin.URL + "/locked.m3u8"} {
		// More than one segment, which lasts 2 seconds.
		_, data := listen(t, s.station(t, address).URL, 3*radioBitrate*1000/8)
		if got := probeData(t, data); got.Codec != "mp3" {
			t.Errorf("%s: got %+v", address, got)
		}
	}
	if plain.Load() != 0 {
		t.Error("an address inside a query was changed")
	}
}

// encryptedHLS returns a segment that is encrypted with AES-128 and an IV of zeros.
func encryptedHLS(t *testing.T, key []byte) []byte {
	t.Helper()
	sound := readFile(t, makeAudio(t, "a.ts", 6, "-c:a", "aac"))
	padding := aes.BlockSize - len(sound)%aes.BlockSize
	sound = append(sound, bytes.Repeat([]byte{byte(padding)}, padding)...)
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	cipher.NewCBCEncrypter(block, make([]byte, aes.BlockSize)).CryptBlocks(sound, sound)
	return sound
}

// FFmpeg takes any scheme that starts with "http" for http, and some don't go through the proxy.
func TestHLSCantGoAroundTheProxy(t *testing.T) {
	needFFmpeg(t)
	victim, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = victim.Close() }()
	var reached atomic.Int32
	go func() {
		for {
			conn, err := victim.Accept()
			if err != nil {
				return
			}
			reached.Add(1)
			_ = conn.Close()
		}
	}()
	host := victim.Addr().String()
	const head = "#EXTM3U\n#EXT-X-TARGETDURATION:2\n"
	origin := newStation(t)
	for path, text := range map[string]string{
		"/proxy":  head + "#EXTINF:2,\nhttpproxy://" + host + "/x:1\n#EXT-X-ENDLIST\n",
		"/tcp":    head + "#EXTINF:2,\ntcp://" + host + "\n#EXT-X-ENDLIST\n",
		"/tls":    head + "#EXTINF:2,\ntls://" + host + "\n#EXT-X-ENDLIST\n",
		"/key":    head + "#EXT-X-KEY:METHOD=AES-128,URI=\"httpproxy://" + host + "/x:1\"\n#EXTINF:2,\na.ts\n#EXT-X-ENDLIST\n",
		"/concat": "ffconcat version 1.0\nfile tcp://" + host + "\n",
	} {
		origin.play(path, "application/vnd.apple.mpegurl", []byte(text), false)
	}
	s := newSetup(t)
	r := &relay{server: s.Server, codec: codecMP3, out: &receiverWriter{response: &response{ResponseWriter: httptest.NewRecorder()}}}
	for _, path := range []string{"/proxy", "/tcp", "/tls", "/key", "/concat"} {
		if err := r.convertHLS(t.Context(), &stream{hls: origin.URL + path}); err == nil || errors.Is(err, io.EOF) {
			t.Errorf("%s: got %v", path, err)
		}
	}
	if reached.Load() != 0 {
		t.Error("it connected")
	}
}

func TestHLSCantReachThisMachine(t *testing.T) {
	dir := makeHLS(t)
	var reached atomic.Int32
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached.Add(1)
		http.FileServer(http.Dir(dir)).ServeHTTP(w, r)
	}))
	defer origin.Close()
	s := newSetup(t, func(o *Options) { o.AllowLoopback = false })
	r := &relay{server: s.Server, codec: codecMP3, out: &receiverWriter{response: &response{ResponseWriter: httptest.NewRecorder()}}}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	for _, address := range []string{origin.URL, strings.Replace(origin.URL, "http:", "https:", 1)} {
		if err := r.convertHLS(ctx, &stream{hls: address + "/live.m3u8"}); err == nil || ctx.Err() != nil {
			t.Errorf("%s: got %v", address, err)
		}
	}
	if reached.Load() != 0 {
		t.Error("it connected")
	}
	p, err := s.hlsProxy()
	if err != nil {
		t.Fatal(err)
	}
	if response, _ := get(t, "http://"+p.address+"/"); response.StatusCode != http.StatusProxyAuthRequired {
		t.Errorf("without a password: got %s", response.Status)
	}
}

func TestClosingEndsRadio(t *testing.T) {
	origin := newStation(t)
	origin.play("/", "audio/mpeg", mp3Stream(t), true)
	s := newSetup(t)
	response := request(t, http.MethodGet, s.station(t, origin.URL).URL)
	defer func() { _ = response.Body.Close() }()
	readString(t, io.LimitReader(response.Body, 1), "\xff")
	if err := s.Close(); err != nil {
		t.Error(err)
	}
	ended := make(chan struct{})
	go func() { _, _ = io.Copy(io.Discard, response.Body); close(ended) }()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Error("the stream goes on")
	}
}

func TestStreamTitle(t *testing.T) {
	for text, want := range map[string]string{
		"StreamTitle='A - B';StreamUrl='x';":               "A - B",
		"StreamTitle='It's here';":                         "It's here",
		"StreamTitle='Cut":                                 "Cut",
		"StreamTitle='End'\x00\x00":                        "End",
		"StreamTitle='';":                                  "",
		"StreamTitle='Gr\xfc\xdfe\x01';":                   "Grüße",
		"StreamTitle='\xf0\xe5\xf2\xe4 \xe1\xf8\xf7\xfa';": "\u05e0\u05d5\u05e2\u05d4 \u05d1\u05e8\u05e7\u05ea",
	} {
		if got, ok := streamTitle(text); !ok || got != want {
			t.Errorf("%q: got %q, %v", text, got, ok)
		}
	}
	if _, ok := streamTitle("StreamUrl='x';"); ok {
		t.Error("found a title where there is none")
	}
}

func FuzzFrames(f *testing.F) {
	f.Add([]byte("\xff\xfb\x90\x00" + strings.Repeat("x", 500)))
	f.Add([]byte("\xff\xf1\x50\x80\x02\x1f\xfc" + strconv.Itoa(1)))
	f.Fuzz(func(t *testing.T, data []byte) {
		reader := frameReader{source: bufio.NewReaderSize(bytes.NewReader(data), sniffLimit)}
		total := 0
		for {
			frame, sound, err := reader.next()
			if err != nil {
				break
			}
			if len(sound) != frame.size {
				t.Fatalf("got %d bytes for a frame of %d", len(sound), frame.size)
			}
			total += frame.size
		}
		if total > len(data) {
			t.Fatal("got more than there was")
		}
	})
}
