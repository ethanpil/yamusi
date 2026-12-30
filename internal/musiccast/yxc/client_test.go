package yxc

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

const success = `{"response_code":0}`

// receiver answers every request with the same text and remembers the last request.
type receiver struct {
	*Client
	mu     sync.Mutex
	answer string
	uri    string
	method string
	body   string
	header http.Header
}

func newReceiver(t *testing.T, answer string, options ...Option) *receiver {
	t.Helper()
	r := &receiver{answer: answer}
	server := httptest.NewServer(r)
	t.Cleanup(server.Close)
	r.Client = New(server.Listener.Addr().String(), options...)
	return r
}

func (r *receiver) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	body, _ := io.ReadAll(req.Body)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.uri = strings.TrimPrefix(req.RequestURI, basePath)
	r.method, r.body, r.header = req.Method, string(body), req.Header
	_, _ = io.WriteString(w, r.answer)
}

func TestSettersSendWhatTheSpecificationSays(t *testing.T) {
	five, minusTwo := 5, -2
	tests := map[string]func(context.Context, *Client) error{
		"system/setPartyMode?enable=true":                func(ctx context.Context, c *Client) error { return c.SetPartyMode(ctx, true) },
		"system/setPartyVolume?volume=up":                func(ctx context.Context, c *Client) error { return c.StepPartyVolume(ctx, true) },
		"system/setPartyVolume?volume=down":              func(ctx context.Context, c *Client) error { return c.StepPartyVolume(ctx, false) },
		"system/setPartyMute?enable=true":                func(ctx context.Context, c *Client) error { return c.SetPartyMute(ctx, true) },
		"zone3/setPower?power=on":                        func(ctx context.Context, c *Client) error { return c.SetPower(ctx, Zone3, true) },
		"main/setPower?power=standby":                    func(ctx context.Context, c *Client) error { return c.SetPower(ctx, ZoneMain, false) },
		"main/setSleep?sleep=120":                        func(ctx context.Context, c *Client) error { return c.SetSleep(ctx, ZoneMain, 120) },
		"main/setVolume?volume=50":                       func(ctx context.Context, c *Client) error { return c.SetVolume(ctx, ZoneMain, 50) },
		"main/setVolume?volume=0":                        func(ctx context.Context, c *Client) error { return c.SetVolume(ctx, ZoneMain, 0) },
		"main/setMute?enable=false":                      func(ctx context.Context, c *Client) error { return c.SetMute(ctx, ZoneMain, false) },
		"main/setInput?input=tuner":                      func(ctx context.Context, c *Client) error { return c.SetInput(ctx, ZoneMain, InputTuner, "") },
		"main/setSoundProgram?program=sci-fi":            func(ctx context.Context, c *Client) error { return c.SetSoundProgram(ctx, ZoneMain, "sci-fi") },
		"main/prepareInputChange?input=usb":              func(ctx context.Context, c *Client) error { return c.PrepareInputChange(ctx, ZoneMain, "usb") },
		"main/setSurroundDecoderType?type=auto":          func(ctx context.Context, c *Client) error { return c.SetSurroundDecoderType(ctx, ZoneMain, "auto") },
		"main/setSurroundAI?enable=true":                 func(ctx context.Context, c *Client) error { return c.SetSurroundAI(ctx, ZoneMain, true) },
		"main/setDirect?enable=true":                     func(ctx context.Context, c *Client) error { return c.SetDirect(ctx, ZoneMain, true) },
		"main/setPureDirect?enable=true":                 func(ctx context.Context, c *Client) error { return c.SetPureDirect(ctx, ZoneMain, true) },
		"main/setEnhancer?enable=true":                   func(ctx context.Context, c *Client) error { return c.SetEnhancer(ctx, ZoneMain, true) },
		"main/setExtraBass?enable=true":                  func(ctx context.Context, c *Client) error { return c.SetExtraBass(ctx, ZoneMain, true) },
		"main/setAdaptiveDrc?enable=true":                func(ctx context.Context, c *Client) error { return c.SetAdaptiveDRC(ctx, ZoneMain, true) },
		"zone2/setMono?enable=true":                      func(ctx context.Context, c *Client) error { return c.SetMono(ctx, Zone2, true) },
		"zone2/setBalance?value=-5":                      func(ctx context.Context, c *Client) error { return c.SetBalance(ctx, Zone2, -5) },
		"main/setDialogueLevel?value=2":                  func(ctx context.Context, c *Client) error { return c.SetDialogueLevel(ctx, ZoneMain, 2) },
		"main/setDialogueLift?value=3":                   func(ctx context.Context, c *Client) error { return c.SetDialogueLift(ctx, ZoneMain, 3) },
		"main/setSubwooferVolume?volume=3":               func(ctx context.Context, c *Client) error { return c.SetSubwooferVolume(ctx, ZoneMain, 3) },
		"main/setLinkControl?control=speed":              func(ctx context.Context, c *Client) error { return c.SetLinkControl(ctx, ZoneMain, "speed") },
		"main/setLinkAudioDelay?delay=lip_sync":          func(ctx context.Context, c *Client) error { return c.SetLinkAudioDelay(ctx, ZoneMain, "lip_sync") },
		"main/recallScene?num=1":                         func(ctx context.Context, c *Client) error { return c.RecallScene(ctx, ZoneMain, 1) },
		"main/controlCursor?cursor=up":                   func(ctx context.Context, c *Client) error { return c.ControlCursor(ctx, ZoneMain, "up") },
		"main/controlMenu?menu=top_menu":                 func(ctx context.Context, c *Client) error { return c.ControlMenu(ctx, ZoneMain, "top_menu") },
		"tuner/setBand?band=fm":                          func(ctx context.Context, c *Client) error { return c.SetTunerBand(ctx, BandFM) },
		"tuner/setFreq?band=fm&tuning=auto_up":           func(ctx context.Context, c *Client) error { return c.StepTuner(ctx, BandFM, TuneSearchUp) },
		"tuner/switchPreset?dir=next":                    func(ctx context.Context, c *Client) error { return c.SwitchTunerPreset(ctx, true) },
		"tuner/switchPreset?dir=previous":                func(ctx context.Context, c *Client) error { return c.SwitchTunerPreset(ctx, false) },
		"tuner/setDabService?dir=next":                   func(ctx context.Context, c *Client) error { return c.SwitchDABService(ctx, true) },
		"tuner/storePreset?num=10":                       func(ctx context.Context, c *Client) error { return c.StoreTunerPreset(ctx, 10) },
		"netusb/setPlayback?playback=stop":               func(ctx context.Context, c *Client) error { return c.SetPlayback(ctx, PlaybackStop) },
		"netusb/toggleRepeat":                            func(ctx context.Context, c *Client) error { return c.ToggleRepeat(ctx) },
		"netusb/toggleShuffle":                           func(ctx context.Context, c *Client) error { return c.ToggleShuffle(ctx) },
		"netusb/recallPreset?zone=main&num=13":           func(ctx context.Context, c *Client) error { return c.RecallPreset(ctx, ZoneMain, 13) },
		"netusb/storePreset?num=10":                      func(ctx context.Context, c *Client) error { return c.StorePreset(ctx, 10) },
		"dist/startDistribution?num=0":                   func(ctx context.Context, c *Client) error { return c.StartDistribution(ctx, 0) },
		"dist/stopDistribution":                          func(ctx context.Context, c *Client) error { return c.StopDistribution(ctx) },
		"netusb/setListControl?list_id=main&type=return": func(ctx context.Context, c *Client) error { return c.CloseList(ctx) },
		"netusb/recallRecentItem?zone=main&num=13": func(ctx context.Context, c *Client) error {
			return c.RecallRecentItem(ctx, ZoneMain, 13)
		},
		"main/setInput?input=server&mode=autoplay_disabled": func(ctx context.Context, c *Client) error {
			return c.SetInput(ctx, ZoneMain, InputServer, ModeNoAutoplay)
		},
		"main/setToneControl?mode=manual&bass=5&treble=-2": func(ctx context.Context, c *Client) error {
			return c.SetToneControl(ctx, ZoneMain, ToneControl{Mode: "manual", Bass: &five, Treble: &minusTwo})
		},
		"main/setToneControl?treble=-2": func(ctx context.Context, c *Client) error {
			return c.SetToneControl(ctx, ZoneMain, ToneControl{Treble: &minusTwo})
		},
		"tuner/setFreq?band=fm&tuning=direct&num=87500": func(ctx context.Context, c *Client) error {
			return c.SetTunerFrequency(ctx, BandFM, 87500)
		},
		"tuner/recallPreset?zone=main&band=common&num=13": func(ctx context.Context, c *Client) error {
			return c.RecallTunerPreset(ctx, ZoneMain, BandCommon, 13)
		},
		"netusb/setListControl?list_id=main&type=select&index=3": func(ctx context.Context, c *Client) error {
			return c.OpenListItem(ctx, 3)
		},
		"netusb/setListControl?list_id=main&type=play&index=50&zone=zone2": func(ctx context.Context, c *Client) error {
			return c.PlayListItem(ctx, Zone2, 50)
		},
		"netusb/manageMcPlaylist?bank=2&type=play&index=0&zone=main": func(ctx context.Context, c *Client) error {
			return c.PlayMCPlaylist(ctx, ZoneMain, 2, 0)
		},
	}
	r := newReceiver(t, success)
	for want, call := range tests {
		if err := call(t.Context(), r.Client); err != nil {
			t.Errorf("%s: %v", want, err)
		}
		if r.uri != want || r.method != http.MethodGet {
			t.Errorf("sent %s %s, want GET %s", r.method, r.uri, want)
		}
	}
}

func TestPosts(t *testing.T) {
	longName := strings.Repeat("a", maxGroupName-1) + "ä"
	tests := map[string]struct {
		call func(context.Context, *Client) error
		uri  string
		body string
	}{
		"lead": {
			func(ctx context.Context, c *Client) error {
				return c.SetServerInfo(ctx, ServerInfo{
					GroupID: "AB", Zone: ZoneMain, Change: AddClients, Clients: []string{"192.0.2.5"},
				})
			},
			"dist/setServerInfo", `{"group_id":"AB","zone":"main","type":"add","client_list":["192.0.2.5"]}`,
		},
		"stop leading": {
			func(ctx context.Context, c *Client) error { return c.ClearServerInfo(ctx) },
			"dist/setServerInfo", `{"group_id":""}`,
		},
		"follow": {
			func(ctx context.Context, c *Client) error {
				return c.SetClientInfo(ctx, ClientInfo{
					GroupID: "AB", Zones: []string{ZoneMain, Zone2}, ServerIP: "192.0.2.1",
				})
			},
			"dist/setClientInfo", `{"group_id":"AB","zone":["main","zone2"],"server_ip_address":"192.0.2.1"}`,
		},
		"stop following": {
			func(ctx context.Context, c *Client) error { return c.ClearClientInfo(ctx) },
			"dist/setClientInfo", `{"group_id":""}`,
		},
		"name": {
			func(ctx context.Context, c *Client) error { return c.SetGroupName(ctx, "Küche & Bad") },
			"dist/setGroupName", `{"name":"Küche & Bad"}`,
		},
		"name that is too long": {
			func(ctx context.Context, c *Client) error { return c.SetGroupName(ctx, longName) },
			"dist/setGroupName", `{"name":"` + strings.Repeat("a", maxGroupName-1) + `"}`,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			r := newReceiver(t, success)
			if err := tt.call(t.Context(), r.Client); err != nil {
				t.Fatal(err)
			}
			if r.method != http.MethodPost || r.uri != tt.uri || r.body != tt.body {
				t.Errorf("sent %s %s %s", r.method, r.uri, r.body)
			}
			if got := r.header.Get("Content-Type"); got != "application/json" {
				t.Errorf("Content-Type = %q", got)
			}
		})
	}
}

func TestEventHeaders(t *testing.T) {
	r := newReceiver(t, success)
	if err := r.ToggleRepeat(t.Context()); err != nil {
		t.Fatal(err)
	}
	if r.header.Get("X-AppPort") != "" {
		t.Error("subscribed to events without being asked")
	}
	r = newReceiver(t, success, WithEventPort(41100))
	if err := r.ToggleRepeat(t.Context()); err != nil {
		t.Fatal(err)
	}
	if name, port := r.header.Get("X-AppName"), r.header.Get("X-AppPort"); name != appName || port != "41100" {
		t.Errorf("X-AppName = %q, X-AppPort = %q", name, port)
	}
}

func TestRefusals(t *testing.T) {
	r := newReceiver(t, `{"response_code":5}`)
	err := r.SetVolume(t.Context(), ZoneMain, 10)
	if ErrorCode(err) != CodeGuarded || !ErrorCode(err).Temporary() {
		t.Errorf("error = %v", err)
	}
	if want := "main/setVolume: the receiver can't do this right now (code 5)"; err.Error() != want {
		t.Errorf("error = %q, want %q", err, want)
	}
	if ErrorCode(nil) != 0 || ErrorCode(ErrUnreachable) != 0 {
		t.Error("found a code where there is none")
	}
	if CodeInvalidRequest.Temporary() {
		t.Error("an unsupported request can't succeed later")
	}
	if Code(4711).String() == "" {
		t.Error("an unknown code has no text")
	}
}

func TestBadAnswers(t *testing.T) {
	answers := map[string]string{
		"empty":            "",
		"HTML":             "<html></html>",
		"cut off":          `{"response_code":0,"power":"o`,
		"list":             `[]`,
		"no response_code": `{"power":"on"}`,
		"huge":             `{"response_code":0,"power":"` + strings.Repeat("x", maxAnswer) + `"}`,
	}
	for name, answer := range answers {
		t.Run(name, func(t *testing.T) {
			_, err := newReceiver(t, answer).GetStatus(t.Context(), ZoneMain)
			if !errors.Is(err, ErrBadAnswer) {
				t.Errorf("error = %v, want ErrBadAnswer", err)
			}
		})
	}
}

func TestHTTPStatus(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusFound} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", "/elsewhere")
			w.WriteHeader(status)
		}))
		defer server.Close()
		_, err := New(server.Listener.Addr().String()).GetPlayInfo(t.Context())
		if !errors.Is(err, ErrBadAnswer) {
			t.Errorf("status %d: error = %v, want ErrBadAnswer", status, err)
		}
	}
}

func TestUnknownZone(t *testing.T) {
	r := newReceiver(t, success)
	ctx := t.Context()
	_, statusErr := r.GetStatus(ctx, "../system")
	for _, err := range []error{
		statusErr,
		r.SetPower(ctx, "", true),
		r.RecallPreset(ctx, "zone9", 1),
		r.PlayListItem(ctx, "zone9", 1),
		r.PlayMCPlaylist(ctx, "zone9", 1, 0),
	} {
		if !errors.Is(err, ErrUnknownZone) {
			t.Errorf("error = %v, want ErrUnknownZone", err)
		}
	}
	if r.uri != "" {
		t.Errorf("sent %s", r.uri)
	}
}

func TestUnreachable(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	host := server.Listener.Addr().String()
	server.Close()
	if _, err := New(host).GetFeatures(t.Context()); !errors.Is(err, ErrUnreachable) {
		t.Errorf("error = %v, want ErrUnreachable", err)
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestTimeouts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hang := roundTrip(func(r *http.Request) (*http.Response, error) {
			<-r.Context().Done()
			return nil, r.Context().Err()
		})
		c := New("192.0.2.1", WithTransport(hang), WithTimeout(2*time.Second))
		start := time.Now()
		if err := c.ToggleRepeat(t.Context()); !errors.Is(err, ErrUnreachable) {
			t.Errorf("error = %v, want ErrUnreachable", err)
		}
		if took := time.Since(start); took != 2*time.Second {
			t.Errorf("gave up after %v", took)
		}
		start = time.Now()
		if err := c.StopDistribution(t.Context()); !errors.Is(err, ErrUnreachable) {
			t.Errorf("error = %v, want ErrUnreachable", err)
		}
		if took := time.Since(start); took != 6*time.Second {
			t.Errorf("gave up on a slow request after %v", took)
		}
	})
}

func TestListsMayTakeHalfAMinute(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := New("192.0.2.1", WithTransport(roundTrip(func(r *http.Request) (*http.Response, error) {
			select {
			case <-time.After(30 * time.Second):
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(success))}, nil
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
		})))
		if _, err := c.GetList(t.Context(), "server", 0); err != nil {
			t.Errorf("gave up too early: %v", err)
		}
	})
}

func TestCancelingIsNotTheReceiversFault(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		c := New("192.0.2.1", WithTimeout(time.Hour), WithTransport(roundTrip(
			func(r *http.Request) (*http.Response, error) {
				select {
				case <-release:
				case <-r.Context().Done():
				}
				return nil, errors.New("gone")
			})))
		var running sync.WaitGroup
		for range 2 { // One runs, one waits for its turn.
			running.Go(func() {
				ctx, cancel := context.WithTimeout(t.Context(), time.Second)
				defer cancel()
				err := c.ToggleRepeat(ctx)
				if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrUnreachable) {
					t.Errorf("error = %v, want only the context's", err)
				}
			})
		}
		running.Wait()
		close(release)
		if err := c.ToggleRepeat(t.Context()); !errors.Is(err, ErrUnreachable) {
			t.Errorf("the turn wasn't given back: %v", err)
		}
	})
}

func TestOneRequestAtATime(t *testing.T) {
	var running, total atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if running.Add(1) > 1 {
			t.Error("two requests at once")
		}
		time.Sleep(time.Millisecond)
		running.Add(-1)
		total.Add(1)
		_, _ = io.WriteString(w, success)
	}))
	defer server.Close()
	c := New(server.Listener.Addr().String())
	var calls sync.WaitGroup
	for range 20 {
		calls.Go(func() {
			if err := c.ToggleShuffle(t.Context()); err != nil {
				t.Error(err)
			}
		})
	}
	calls.Wait()
	if total.Load() != 20 {
		t.Errorf("%d requests arrived", total.Load())
	}
}

func TestArtURL(t *testing.T) {
	tests := map[string]string{
		"/YamahaRemoteControl/AlbumART/AlbumART.jpg": "http://192.0.2.1/YamahaRemoteControl/AlbumART/AlbumART.jpg",
		"a.jpg":                     "http://192.0.2.1/a.jpg",
		"https://art.example/1.jpg": "https://art.example/1.jpg",
		"file:///etc/passwd":        "",
		"http://[broken":            "",
		"":                          "",
	}
	c := New("192.0.2.1")
	for ref, want := range tests {
		if got := c.ArtURL(ref); got != want {
			t.Errorf("ArtURL(%q) = %q, want %q", ref, got, want)
		}
	}
	if got := New("2001:db8::1").ArtURL("/a"); got != "http://[2001:db8::1]/a" {
		t.Errorf("IPv6: %q", got)
	}
}

func TestGroupIDs(t *testing.T) {
	a, b := NewGroupID(), NewGroupID()
	if len(a) != 32 || strings.Trim(a, "0123456789ABCDEF") != "" || a == b {
		t.Errorf("IDs = %q, %q", a, b)
	}
}

// mustJSON keeps expectations about nested values short.
func mustJSON(t *testing.T, v any) string {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
