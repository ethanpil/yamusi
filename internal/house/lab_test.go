package house

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/musiccast/sim"
	"github.com/ethanpil/yamusi/internal/musiccast/upnp"
	"github.com/ethanpil/yamusi/internal/store"
)

// patience is for things that normally take a moment, on a computer that is very busy.
const patience = 20 * time.Second

// quick is for simulated receivers without delays of their own.
var quick = pace{
	active: 100 * time.Millisecond, idle: 100 * time.Millisecond,
	retry: 50 * time.Millisecond, retryMax: 200 * time.Millisecond, silence: 10 * time.Second,
	fresh: 0, look: 5 * time.Second, step: 10 * time.Millisecond,
	react: 3 * time.Second, power: 5 * time.Second, link: 5 * time.Second,
	search: time.Second, searchIdle: time.Second, locate: 100 * time.Millisecond, oldGroup: time.Second,
}

// lab is a house with simulated receivers named a, b, c, and so on.
type lab struct {
	*House
	t     *testing.T
	sims  map[string]*sim.Receiver
	path  string
	media *httptest.Server
	stop  func()
}

type labOptions struct {
	pace    *pace
	options Options
	change  func(name string, o *sim.Options)
	// wait is false if some receivers can't be reached at the start.
	noWait bool
	// now replaces the clock.
	now func() time.Time
	// onLog is called with each message of the log, in the middle of what yamusi does.
	onLog func(message string)
}

// logHook passes the messages of a log on.
type logHook struct {
	slog.Handler
	onLog func(message string)
}

func (h logHook) Handle(ctx context.Context, r slog.Record) error {
	h.onLog(r.Message)
	return h.Handler.Handle(ctx, r)
}

func newLab(t *testing.T, o labOptions, fixtures ...string) *lab {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("only Linux has all of 127.0.0.0/8, and linked receivers need different addresses")
	}
	l := &lab{t: t, sims: map[string]*sim.Receiver{}, path: filepath.Join(t.TempDir(), "yamusi.db")}
	l.media = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "music.wav", time.Time{}, bytes.NewReader(silence))
	}))
	t.Cleanup(l.media.Close)
	for i, fixture := range fixtures {
		name := string(rune('a' + i))
		options := sim.Options{Fixture: fixture, Name: "Receiver " + name, DeviceID: labID(name), Addr: fmt.Sprintf("127.0.0.%d:0", i+2)}
		if o.change != nil {
			o.change(name, &options)
		}
		r, err := sim.New(options)
		must(t, err)
		t.Cleanup(r.Close)
		l.sims[name] = r
	}
	first := o
	first.noWait = true
	l.open(first)
	for _, name := range slices.Sorted(maps.Keys(l.sims)) { // One by one, for a fixed order.
		if l.sims[name].State().Offline {
			continue
		}
		l.eventually("receiver "+name+" answers", func() bool { // It can take long on a busy computer.
			_, err := l.Add(t.Context(), l.sims[name].Addr())
			return err == nil
		})
	}
	if !o.noWait {
		l.ready()
	}
	t.Cleanup(func() { l.stop() })
	return l
}

// open starts the house, also a second time.
func (l *lab) open(o labOptions) {
	l.t.Helper()
	db, err := store.Open(l.t.Context(), l.path)
	must(l.t, err)
	log := slog.New(slog.NewTextHandler(l.t.Output(), &slog.HandlerOptions{Level: slog.LevelDebug}))
	if o.onLog != nil {
		log = slog.New(logHook{log.Handler(), o.onLog})
	}
	o.options.Store, o.options.Log = db, log
	if o.options.Finder == nil {
		o.options.Finder = quietFinder{upnp.NewFinder(log)}
	}
	h, err := New(l.t.Context(), o.options)
	must(l.t, err)
	h.pace = quick
	if o.pace != nil {
		h.pace = *o.pace
	}
	if o.now != nil {
		h.now = o.now
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		h.Run(ctx)
		close(done)
	}()
	l.House = h
	l.stop = func() {
		cancel()
		<-done
		_ = db.Close()
		l.stop = func() {}
	}
	if !o.noWait {
		l.ready()
	}
}

func (l *lab) ready() {
	l.t.Helper()
	l.eventually("all receivers are there", func() bool {
		w := l.snapshot()
		return len(w.receivers) == len(l.sims) &&
			!slices.ContainsFunc(w.receivers, func(r *receiver) bool { return !r.online || !r.playable })
	})
}

// quietFinder only describes addresses. Tests must not find what is on the real network.
type quietFinder struct{ *upnp.Finder }

func (quietFinder) Search(context.Context, time.Duration) ([]upnp.Device, error) { return nil, nil }
func (quietFinder) Watch(ctx context.Context, _ func(upnp.Device)) error {
	<-ctx.Done()
	return ctx.Err()
}

func labID(name string) string { return "00A0DE0000" + strings.Repeat(name, 2) }

// id turns a.main into a zone ID, and a into a receiver ID.
func (l *lab) id(short string) string {
	name, key, isZone := strings.Cut(short, ".")
	id := l.sims[name].DeviceID()
	if !isZone {
		return id
	}
	return store.ZoneID(id, key)
}

func (l *lab) ids(short ...string) []string {
	ids := make([]string, len(short))
	for i, s := range short {
		ids[i] = l.id(s)
	}
	return ids
}

func (l *lab) short(ids []string) []string {
	var names []string
	for _, id := range ids {
		receiver, key, _ := strings.Cut(id, ".")
		for name := range l.sims {
			if l.id(name) == receiver {
				names = append(names, name+"."+key)
			}
		}
	}
	slices.Sort(names)
	return names
}

func (l *lab) zone(short string) sim.ZoneState {
	name, key, _ := strings.Cut(short, ".")
	return l.sims[name].State().Zone(key)
}

func (l *lab) url(song string) string { return l.media.URL + "/" + song }

// play connects zones to new music and starts it.
func (l *lab) play(song string, req ConnectRequest) *Result {
	l.t.Helper()
	result, err := l.Connect(l.t.Context(), req)
	must(l.t, err)
	l.start(song, result)
	return result
}

func (l *lab) start(song string, result *Result) {
	l.t.Helper()
	if result.Route == nil || !result.Route.Restart {
		return
	}
	player, err := l.Player(result.Route.ReceiverID)
	must(l.t, err)
	must(l.t, player.Start(l.t.Context(), upnp.Media{URL: l.url(song), MIME: "audio/wav", Title: song, Duration: time.Hour}))
}

// wantHears checks what zones really hear: a song, "input:hdmi1", or "" for silence.
func (l *lab) wantHears(want string, zones ...string) {
	l.t.Helper()
	if want != "" && !strings.Contains(want, ":") {
		want = l.url(want)
	}
	for _, zone := range zones {
		got := ""
		for deadline := time.Now().Add(patience); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
			if got = l.zone(zone).Hears; got == want {
				break
			}
		}
		if got != want {
			l.t.Errorf("%s hears %q, want %q", zone, got, want)
		}
	}
}

func (l *lab) wantOn(on bool, zones ...string) {
	l.t.Helper()
	for _, zone := range zones {
		if l.zone(zone).On != on {
			l.t.Errorf("%s: on is %v", zone, !on)
		}
	}
}

// wantPolite checks that nobody ever got two requests at once.
func (l *lab) wantPolite() {
	l.t.Helper()
	for name, r := range l.sims {
		if n := r.State().MaxParallel; n > 1 {
			l.t.Errorf("%s got %d requests at once", name, n)
		}
	}
}

func (l *lab) eventually(what string, ok func() bool) {
	l.t.Helper()
	for deadline := time.Now().Add(patience); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	l.t.Fatalf("still waiting until %s", what)
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func wantIDs(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// silence is an hour of it at 8 kHz, 8 bits, mono.
var silence = func() []byte {
	const rate, size = 8000, 8000 * 3600
	var b bytes.Buffer
	b.WriteString("RIFF")
	write := func(v any) { _ = binary.Write(&b, binary.LittleEndian, v) }
	write(uint32(36 + size))
	b.WriteString("WAVEfmt ")
	write(uint32(16))
	write([]uint16{1, 1})
	write([]uint32{rate, rate})
	write([]uint16{1, 8})
	b.WriteString("data")
	write(uint32(size))
	b.Write(bytes.Repeat([]byte{0x80}, size))
	return b.Bytes()
}()
