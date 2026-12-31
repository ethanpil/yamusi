package check

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/musiccast/events"
	"github.com/ethanpil/yamusi/internal/musiccast/sim"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

// server is what the running yamusi lends to the tests.
type server struct {
	t        *testing.T
	mu       sync.Mutex
	began    []Step
	results  []Result
	left     map[string]Before
	refuse   error
	released int
}

func (s *server) Begin(step Step) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.began = append(s.began, step)
}

func (s *server) End(result Result) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.results = append(s.results, result)
}

func (s *server) Saved(b Before) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.left[b.ID] = b
	return s.refuse
}

func (s *server) Restored(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.left, id)
}

func (s *server) wantNothingLeft() {
	s.t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.left) > 0 || s.released != 1 {
		s.t.Errorf("left %+v, released %d times", s.left, s.released)
	}
}

// port hears events.
type port struct{ listener *events.Listener }

func (p *port) Port() int { return p.listener.Port() }

func (p *port) Attach(handle func(netip.Addr, *yxc.Event)) (detach func()) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		p.listener.Run(ctx, handle)
	}()
	return func() {
		cancel()
		<-done
	}
}

func appOptions() Options {
	return Options{Volume: DefaultVolume, Version: "test", Out: io.Discard, Log: slog.New(slog.DiscardHandler), Speed: speed}
}

func partsFor(t *testing.T, receivers ...*sim.Receiver) (*server, Parts) {
	t.Helper()
	s := &server{t: t, left: map[string]Before{}}
	p := Parts{
		Observer: s, Words: commandWords, Hurry: t.Context(),
		Ask:    func(context.Context, string) (Answer, error) { return Yes, nil },
		Events: &port{events.Listen(t.Context(), 0, slog.New(slog.DiscardHandler))},
		Serve: func(sounds func(http.ResponseWriter, *http.Request, string)) (Address, func()) {
			web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				sounds(w, r, strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/"), ".wav"))
			}))
			address := func(_ context.Context, _, key, extension string) (string, error) {
				return web.URL + "/" + key + extension, nil
			}
			return address, func() {
				s.mu.Lock()
				s.released++
				s.mu.Unlock()
				web.Close()
			}
		},
	}
	for _, r := range receivers {
		p.Receivers = append(p.Receivers, Target{ID: r.DeviceID(), Host: r.Addr(), Model: "RX"})
	}
	return s, p
}

func TestRunWith(t *testing.T) {
	a6a, s602 := home(t)
	same := before(t, a6a, s602)
	s, parts := partsFor(t, a6a, s602)
	parts.Receivers = append(parts.Receivers, Target{ID: "00a0de00ffff", Host: "127.0.0.1:1", Model: "RX"})
	report, err := RunWith(t.Context(), appOptions(), parts)
	if err != nil {
		t.Fatal(err)
	}
	same()
	s.wantNothingLeft()
	text := report.String()
	if report.Failed() > 0 || identifying.MatchString(text) || !strings.Contains(text, "RX (3)") {
		t.Errorf("report:\n%s", text)
	}
	if len(s.began) != len(s.results) || !slices.ContainsFunc(s.began, func(step Step) bool { return len(step.Receivers) == 2 }) {
		t.Errorf("began %+v, ended %+v", s.began, s.results)
	}
	for _, r := range s.results {
		if len(r.Receivers) == 0 || r.Name == "" || r.Label == "" || r.Outcome != "passed" && r.Outcome != "skipped" {
			t.Errorf("result %+v", r)
		}
	}
}

// A mistake in a test must not leave the receivers as they are, or end the server.
func TestRunWithAPanic(t *testing.T) {
	a6a, s602 := home(t)
	same := before(t, a6a, s602)
	s, parts := partsFor(t, a6a, s602)
	parts.Ask = func(context.Context, string) (Answer, error) { panic("oh") }
	report, err := RunWith(t.Context(), appOptions(), parts)
	if err == nil || !strings.HasPrefix(err.Error(), "oh") || report == nil {
		t.Errorf("got %v", err)
	}
	same()
	s.wantNothingLeft()
}

// Without a way back, no receiver may change.
func TestRunWithoutSaving(t *testing.T) {
	a6a, s602 := home(t)
	same := before(t, a6a, s602)
	s, parts := partsFor(t, a6a, s602)
	s.refuse = errors.New("the disk is full")
	if _, err := RunWith(t.Context(), appOptions(), parts); err != nil {
		t.Error(err)
	}
	same()
	for _, r := range []*sim.Receiver{a6a, s602} {
		if n := len(r.CallsTo("AVTransport/Play")); n > 0 {
			t.Errorf("%d songs", n)
		}
	}
}

// The end of the server must not wait for long.
func TestRunWithInAHurry(t *testing.T) {
	a6a, s602 := home(t)
	same := before(t, a6a, s602)
	s, parts := partsFor(t, a6a, s602)
	ctx, end := context.WithCancel(t.Context())
	parts.Hurry = ctx
	parts.Ask = func(ctx context.Context, _ string) (Answer, error) {
		end()
		return Unanswered, ctx.Err()
	}
	began := time.Now()
	if _, err := RunWith(ctx, appOptions(), parts); err != nil {
		t.Error(err)
	}
	if d := time.Since(began); d > realPace.hurry+time.Second {
		t.Errorf("it took %v", d)
	}
	same()
	s.wantNothingLeft()
}

func TestRestore(t *testing.T) {
	a6a, s602 := home(t)
	same := before(t, a6a, s602)
	s, parts := partsFor(t, a6a, s602)
	saved := map[string]Before{}
	parts.Ask = func(context.Context, string) (Answer, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		for id, b := range s.left {
			saved[id] = b
		}
		return Yes, nil
	}
	if _, err := RunWith(t.Context(), appOptions(), parts); err != nil || len(saved) != 2 {
		t.Fatalf("%v, saved %+v", err, saved)
	}
	a6a.SetInputByRemote(yxc.ZoneMain, "hdmi2")
	a6a.SetVolumeByRemote(yxc.ZoneMain, 20)
	s602.SetPowerByRemote(yxc.ZoneMain, true)
	list := []Before{saved[a6a.DeviceID()], saved[s602.DeviceID()]}
	parts.Serve = nil
	if err := Restore(t.Context(), list, appOptions(), parts); err != nil {
		t.Error(err)
	}
	same()

	s602.SetOffline(true)
	a6a.SetVolumeByRemote(yxc.ZoneMain, 20)
	if err := Restore(t.Context(), list, appOptions(), parts); err == nil {
		t.Error("a receiver that doesn't answer was restored")
	}
	if v := a6a.State().Zone(yxc.ZoneMain).Volume; v != 90 {
		t.Errorf("volume %d", v)
	}
}

// People can have a limit for a zone, such as in a bedroom.
func TestRunWithALimit(t *testing.T) {
	a6a, _ := home(t)
	_, parts := partsFor(t, a6a)
	parts.Receivers[0].Limits = map[string]int{yxc.ZoneMain: 10, "zone2": 100}
	if _, err := RunWith(t.Context(), appOptions(), parts); err != nil {
		t.Fatal(err)
	}
	loudest := 0
	for _, call := range a6a.CallsTo("main/setVolume") {
		v, _ := strconv.Atoi(call.Query.Get("volume"))
		if v != 90 { // It goes back to that in the end.
			loudest = max(loudest, v)
		}
	}
	if loudest != 16 {
		t.Errorf("raw volume %d, want 16", loudest)
	}
}

// A receiver that wasn't tested counts, although no test failed.
func TestUntested(t *testing.T) {
	a6a, s602 := home(t)
	_, parts := partsFor(t, a6a, s602)
	a6a.SetOffline(true)
	s602.SetOffline(true)
	report, err := RunWith(t.Context(), appOptions(), parts)
	if err != nil || report.Failed() != 0 || report.Untested() != 2 {
		t.Errorf("%v, untested %d:\n%s", err, report.Untested(), report)
	}
}

func TestRestoreLate(t *testing.T) {
	a6a, s602 := home(t)
	same := before(t, a6a, s602)
	s, parts := partsFor(t, a6a)
	var saved Before
	parts.Ask = func(context.Context, string) (Answer, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		saved = s.left[a6a.DeviceID()]
		return Yes, nil
	}
	if _, err := RunWith(t.Context(), appOptions(), parts); err != nil {
		t.Fatal(err)
	}
	parts.Observer, parts.Serve = nil, nil
	late := func() error { return RestoreLate(t.Context(), saved, appOptions(), parts) }
	leave := func() { // As in the middle of a test.
		a6a.SetPowerByRemote(yxc.ZoneMain, true)
		a6a.SetInputByRemote(yxc.ZoneMain, yxc.InputServer)
		a6a.SetVolumeByRemote(yxc.ZoneMain, *saved.Zones[yxc.ZoneMain].Tested)
	}
	leave()
	if err := late(); err != nil {
		t.Error(err)
	}
	same()

	// Two tests change the volume by a step, also in zones that kept their own.
	for _, volume := range []int{*saved.Zones[yxc.ZoneMain].Tested - 1, *saved.Zones[yxc.ZoneMain].Tested + 1, 91} {
		leave()
		a6a.SetVolumeByRemote(yxc.ZoneMain, volume)
		if err := late(); err != nil {
			t.Errorf("volume %d: %v", volume, err)
		}
		same()
	}

	// Somebody listens to something else, or changed the volume.
	leave()
	a6a.SetInputByRemote(yxc.ZoneMain, "hdmi3")
	if err := late(); !errors.Is(err, ErrInUse) {
		t.Errorf("another input: %v", err)
	}
	leave()
	a6a.SetVolumeByRemote(yxc.ZoneMain, 71)
	if err := late(); !errors.Is(err, ErrInUse) {
		t.Errorf("another volume: %v", err)
	}
	if z := a6a.State().Zone(yxc.ZoneMain); z.Input != yxc.InputServer || z.Volume != 71 {
		t.Errorf("zone %+v", z)
	}

	// What somebody turned off stays off.
	leave()
	a6a.SetPowerByRemote(yxc.ZoneMain, false)
	if err := late(); err != nil {
		t.Error(err)
	}
	if z := a6a.State().Zone(yxc.ZoneMain); z.On || z.Volume != 90 {
		t.Errorf("zone %+v", z)
	}
	a6a.SetOffline(true)
	if late() == nil {
		t.Error("a receiver that doesn't answer was restored")
	}
}
