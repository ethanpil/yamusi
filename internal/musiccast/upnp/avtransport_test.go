package upnp

import (
	"context"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

const avTransport = "urn:schemas-upnp-org:service:AVTransport:1"

func answerXML(name, values string) string {
	return `<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:` +
		name + `Response xmlns:u="` + avTransport + `">` + values + `</u:` + name + `Response></s:Body></s:Envelope>`
}

func faultXML(code, description string) string {
	return `<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><s:Fault>` +
		`<faultcode>s:Client</faultcode><faultstring>UPnPError</faultstring><detail>` +
		`<UPnPError xmlns="urn:schemas-upnp-org:control-1-0"><errorCode>` + code + `</errorCode><errorDescription>` +
		description + `</errorDescription></UPnPError></detail></s:Fault></s:Body></s:Envelope>`
}

// requestXML is what a receiver reads from a request.
type requestXML struct {
	Body struct {
		Action struct {
			XMLName xml.Name
			Args    []struct {
				XMLName xml.Name
				Value   string `xml:",chardata"`
			} `xml:",any"`
		} `xml:",any"`
	} `xml:"http://schemas.xmlsoap.org/soap/envelope/ Body"`
}

type received struct {
	header http.Header
	name   xml.Name
	args   [][2]string
}

// player is a receiver that gives the same answer to everything.
func player(t *testing.T, status int, answer string) (*Transport, *received) {
	t.Helper()
	got := &received{}
	server := serve(t, func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		var request requestXML
		if err := xml.Unmarshal(body, &request); err != nil {
			t.Errorf("read the request: %v\n%s", err, body)
		}
		if r.Method != http.MethodPost || r.URL.Path != "/AVTransport/ctrl" {
			t.Errorf("got %s %s", r.Method, r.URL)
		}
		got.header, got.name = r.Header, request.Body.Action.XMLName
		for _, arg := range request.Body.Action.Args {
			got.args = append(got.args, [2]string{arg.XMLName.Local, arg.Value})
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, answer)
	})
	return NewTransport(Service{Type: avTransport, URL: server.URL + "/AVTransport/ctrl"}), got
}

func TestCommands(t *testing.T) {
	song := Media{URL: "http://192.0.2.1/a?b=1&c=2", MIME: "audio/flac", Title: "T"}
	tests := []struct {
		name string
		run  func(context.Context, *Transport) error
		args [][2]string
	}{
		{"SetAVTransportURI", func(ctx context.Context, tr *Transport) error { return tr.SetURI(ctx, song) },
			[][2]string{{"CurrentURI", song.URL}, {"CurrentURIMetaData", song.didl()}}},
		{"SetNextAVTransportURI", func(ctx context.Context, tr *Transport) error { return tr.SetNextURI(ctx, song) },
			[][2]string{{"NextURI", song.URL}, {"NextURIMetaData", song.didl()}}},
		{"SetNextAVTransportURI", func(ctx context.Context, tr *Transport) error { return tr.ClearNextURI(ctx) },
			[][2]string{{"NextURI", ""}, {"NextURIMetaData", ""}}},
		{"Play", func(ctx context.Context, tr *Transport) error { return tr.Play(ctx) }, [][2]string{{"Speed", "1"}}},
		{"Stop", func(ctx context.Context, tr *Transport) error { return tr.Stop(ctx) }, nil},
		{"Pause", func(ctx context.Context, tr *Transport) error { return tr.Pause(ctx) }, nil},
		{"Seek", func(ctx context.Context, tr *Transport) error { return tr.Seek(ctx, 3725900*time.Millisecond) },
			[][2]string{{"Unit", "REL_TIME"}, {"Target", "1:02:05"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tr, got := player(t, http.StatusOK, answerXML(tt.name, ""))
			if err := tt.run(t.Context(), tr); err != nil {
				t.Fatal(err)
			}
			if got.name.Local != tt.name || got.name.Space != avTransport {
				t.Errorf("got action %v", got.name)
			}
			if want := append([][2]string{{"InstanceID", "0"}}, tt.args...); !slices.Equal(got.args, want) {
				t.Errorf("got  %q\nwant %q", got.args, want)
			}
			// Go's server rewrites header names, so this can't show how it was spelled.
			if want := `"` + avTransport + "#" + tt.name + `"`; got.header.Get("SOAPACTION") != want {
				t.Errorf("got SOAPACTION %s, want %s", got.header.Get("SOAPACTION"), want)
			}
			if got.header.Get("User-Agent") != userAgent || got.header.Get("Content-Type") != `text/xml; charset="utf-8"` {
				t.Errorf("got headers %v", got.header)
			}
		})
	}
}

func TestEmptyConfirmation(t *testing.T) {
	tr, _ := player(t, http.StatusOK, "")
	if err := tr.Stop(t.Context()); err != nil {
		t.Error(err)
	}
	if _, err := tr.GetMediaInfo(t.Context()); !errors.Is(err, yxc.ErrBadAnswer) {
		t.Errorf("got error %v", err)
	}
}

func TestGetTransportInfo(t *testing.T) {
	for status, ok := range map[string]bool{"OK": true, "ERROR_OCCURRED": false} {
		tr, _ := player(t, http.StatusOK, answerXML("GetTransportInfo",
			"<CurrentTransportState>PLAYING</CurrentTransportState><CurrentTransportStatus>"+status+
				"</CurrentTransportStatus><CurrentSpeed>1</CurrentSpeed>"))
		info, err := tr.GetTransportInfo(t.Context())
		if err != nil || *info != (TransportInfo{State: StatePlaying, OK: ok}) {
			t.Errorf("got %+v, error %v", info, err)
		}
	}
}

func TestGetPositionInfo(t *testing.T) {
	tr, _ := player(t, http.StatusOK, answerXML("GetPositionInfo",
		"<Track>1</Track><TrackDuration>0:05:00</TrackDuration><TrackMetaData>&lt;DIDL-Lite/&gt;</TrackMetaData>"+
			"<TrackURI>http://192.0.2.1/a?b=1&amp;c=2</TrackURI><RelTime>0:00:03</RelTime>"))
	info, err := tr.GetPositionInfo(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if info.URI != "http://192.0.2.1/a?b=1&c=2" || info.Duration != 5*time.Minute ||
		info.Position == nil || *info.Position != 3*time.Second {
		t.Errorf("got %+v", info)
	}

	tr, _ = player(t, http.StatusOK, answerXML("GetPositionInfo",
		"<TrackDuration/><TrackURI/><RelTime>NOT_IMPLEMENTED</RelTime>"))
	if info, err := tr.GetPositionInfo(t.Context()); err != nil || *info != (PositionInfo{}) {
		t.Errorf("got %+v, error %v", info, err)
	}
}

func TestGetMediaInfo(t *testing.T) {
	tr, _ := player(t, http.StatusOK, answerXML("GetMediaInfo",
		"<NrTracks>1</NrTracks><MediaDuration>0:05:00.500</MediaDuration><CurrentURI>http://192.0.2.1/a</CurrentURI>"+
			"<NextURI>NOT_IMPLEMENTED</NextURI>"))
	info, err := tr.GetMediaInfo(t.Context())
	want := MediaInfo{URI: "http://192.0.2.1/a", Duration: 5*time.Minute + 500*time.Millisecond}
	if err != nil || *info != want {
		t.Errorf("got %+v, error %v, want %+v", info, err, want)
	}
}

func TestRefusals(t *testing.T) {
	// 200 breaks the standard, but a refusal is a refusal.
	for _, status := range []int{http.StatusInternalServerError, http.StatusOK} {
		tr, _ := player(t, status, faultXML("716", "Resource not found"))
		err := tr.Play(t.Context())
		if ErrorCode(err) != CodeResourceNotFound {
			t.Errorf("got error %v", err)
		}
		if want := "Play: the receiver can't find the music (UPnP error 716: Resource not found)"; err.Error() != want {
			t.Errorf("got  %s\nwant %s", err, want)
		}
	}
	unknown := &ActionError{Code: 899}
	if want := "the receiver reported an unknown problem (UPnP error 899)"; unknown.Error() != want {
		t.Errorf("got %q", unknown.Error())
	}
	if ErrorCode(errors.New("other")) != 0 {
		t.Error("another error has a code")
	}
}

func TestBadAnswers(t *testing.T) {
	tests := []struct {
		name   string
		status int
		answer string
	}{
		{"web page", http.StatusOK, "<html></html>"},
		{"cut off", http.StatusOK, "<s:Envelope"},
		{"not found", http.StatusNotFound, "no"},
		{"failure without a reason", http.StatusInternalServerError, ""},
		{"too large", http.StatusOK, strings.Repeat(" ", maxAnswer+1)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tr, _ := player(t, tt.status, tt.answer)
			if err := tr.Stop(t.Context()); !errors.Is(err, yxc.ErrBadAnswer) {
				t.Errorf("got error %v", err)
			}
		})
	}
	tr, _ := player(t, http.StatusOK, answerXML("GetTransportInfo", "<Other/>"))
	if _, err := tr.GetTransportInfo(t.Context()); !errors.Is(err, yxc.ErrBadAnswer) {
		t.Errorf("got error %v", err)
	}
}

func TestNoTransport(t *testing.T) {
	if err := NewTransport(Service{}).Play(t.Context()); !errors.Is(err, ErrNoTransport) {
		t.Errorf("got error %v", err)
	}
}

func TestTransportUnreachable(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()
	tr := NewTransport(Service{Type: avTransport, URL: server.URL})
	if err := tr.Play(t.Context()); !errors.Is(err, yxc.ErrUnreachable) {
		t.Errorf("got error %v", err)
	}
}

// slowPlayer answers when the request ends.
func slowPlayer(t *testing.T, started chan<- struct{}) *Transport {
	t.Helper()
	server := serve(t, func(_ http.ResponseWriter, r *http.Request) {
		// The server notices that the client left only after the body is read.
		_, _ = io.Copy(io.Discard, r.Body)
		started <- struct{}{}
		<-r.Context().Done()
	})
	return NewTransport(Service{Type: avTransport, URL: server.URL})
}

func TestTransportTimeout(t *testing.T) {
	tr := slowPlayer(t, make(chan struct{}, 1))
	tr.timeout = 50 * time.Millisecond
	if err := tr.Stop(t.Context()); !errors.Is(err, yxc.ErrUnreachable) {
		t.Errorf("got error %v", err)
	}
}

func TestTransportCanceled(t *testing.T) {
	started := make(chan struct{}, 1)
	tr := slowPlayer(t, started)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	first := make(chan error, 1)
	go func() { first <- tr.Play(ctx) }()
	<-started

	// The second request waits for its turn, and can give up too.
	waiting, stopWaiting := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer stopWaiting()
	if err := tr.Stop(waiting); !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, yxc.ErrUnreachable) {
		t.Errorf("got error %v while waiting", err)
	}
	cancel()
	if err := <-first; !errors.Is(err, context.Canceled) || errors.Is(err, yxc.ErrUnreachable) {
		t.Errorf("got error %v after canceling", err)
	}
}

func TestOneRequestAtATime(t *testing.T) {
	var running atomic.Int32
	server := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		if running.Add(1) > 1 {
			t.Error("two requests at once")
		}
		time.Sleep(5 * time.Millisecond)
		running.Add(-1)
		_, _ = io.WriteString(w, answerXML("Stop", ""))
	})
	tr := NewTransport(Service{Type: avTransport, URL: server.URL})
	errs := make(chan error)
	for range 5 {
		go func() { errs <- tr.Stop(t.Context()) }()
	}
	for range 5 {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
}
