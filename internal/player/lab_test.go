package player

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/house"
	"github.com/ethanpil/yamusi/internal/media"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/events"
	"github.com/ethanpil/yamusi/internal/musiccast/sim"
	"github.com/ethanpil/yamusi/internal/musiccast/upnp"
	"github.com/ethanpil/yamusi/internal/store"
)

const (
	// patience is for things that normally take a moment, on a computer that is very busy.
	patience = 30 * time.Second
	// speed is how fast the music plays in tests.
	speed = 20
)

// lab is a player with simulated receivers named a, b, c, and so on, and an album of songs named one, two, three, and so
// on.
type lab struct {
	*Player
	t     *testing.T
	house *house.House
	sims  map[string]*sim.Receiver
	path  string
	media *fakeMedia
	songs map[string]string // Track IDs by title.
	stop  func()
}

type labOptions struct {
	// change changes the simulated receivers.
	change func(name string, o *sim.Options)
	// songs are the lengths in seconds. The default is six of 40.
	songs []float64
	// speed replaces the usual one.
	speed float64
	// pace changes the pace of the player.
	pace func(*pace)
	// deaf turns events off.
	deaf      bool
	resolvers map[string]Resolver
}

var storeAll store.Range

// networks gives every lab addresses of its own, so that tests can run at the same time.
var networks atomic.Int32

var numbers = []string{"one", "two", "three", "four", "five", "six", "seven", "eight"}

func newLab(t *testing.T, o labOptions, fixtures ...string) *lab {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("only Linux has all of 127.0.0.0/8, and linked receivers need different addresses")
	}
	t.Parallel()
	network := networks.Add(1)
	if o.speed == 0 {
		o.speed = speed
	}
	if o.songs == nil {
		o.songs = []float64{40, 40, 40, 40, 40, 40}
	}
	l := &lab{t: t, sims: map[string]*sim.Receiver{}, path: filepath.Join(t.TempDir(), "yamusi.db"), songs: map[string]string{}}
	l.media = newFakeMedia(t)
	for i, fixture := range fixtures {
		name := string(rune('a' + i))
		options := sim.Options{
			Fixture: fixture, Name: "Receiver " + name, DeviceID: fmt.Sprintf("00A0DE0000%[1]x%[1]x", i%6+10),
			Addr: fmt.Sprintf("127.%d.%d.%d:0", network/256, network%256, i+2), Speed: o.speed,
		}
		if i >= 6 { // There are no more letters for an ID.
			options.DeviceID = fmt.Sprintf("00A0DE0001%02x", i)
		}
		if o.change != nil {
			o.change(name, &options)
		}
		r, err := sim.New(options)
		must(t, err)
		t.Cleanup(r.Close)
		l.sims[name] = r
	}
	db, err := store.Open(t.Context(), l.path)
	must(t, err)
	folder, err := db.AddMusicFolder(t.Context(), "/music", "Music")
	must(t, err)
	var files []store.AudioFile
	for i, length := range o.songs {
		files = append(files, store.AudioFile{
			Path: fmt.Sprintf("album/%02d.wav", i+1), Size: int64(1000 + i), ModTime: time.Unix(1, 0),
			Title: numbers[i], Artist: "Paper Moons", Album: "Numbers", Number: i + 1, Duration: length, Format: "wav",
		})
	}
	_, err = db.SaveTracks(t.Context(), folder.ID, files)
	must(t, err)
	for i := range o.songs {
		id, err := db.TrackIDByPath(t.Context(), fmt.Sprintf("/music/album/%02d.wav", i+1))
		must(t, err)
		l.songs[numbers[i]] = id
	}
	must(t, db.Close())
	l.open(o)
	t.Cleanup(func() { l.stop() })
	return l
}

// open starts yamusi, also a second time.
func (l *lab) open(o labOptions) {
	l.t.Helper()
	if o.speed == 0 {
		o.speed = speed
	}
	db, err := store.Open(l.t.Context(), l.path)
	must(l.t, err)
	l.media.db = db
	log := slog.New(slog.NewTextHandler(l.t.Output(), &slog.HandlerOptions{Level: slog.LevelDebug}))
	ctx, cancel := context.WithCancel(context.Background())
	options := house.Options{Store: db, Finder: quietFinder{upnp.NewFinder(log)}, Log: log, Speed: 20}
	options.OnSleep = func(ctx context.Context, zones []string) []string { return l.Sleep(ctx, zones) }
	options.SongEnds = func(zones []string) map[string]time.Time { return l.SongEnds(zones) }
	options.OnTimers = func() { l.TimersChanged() }
	if !o.deaf {
		options.Events = events.Listen(ctx, 0, log)
	}
	for _, name := range slices.Sorted(maps.Keys(l.sims)) {
		options.Receivers = append(options.Receivers, l.sims[name].Addr())
	}
	h, err := house.New(l.t.Context(), options)
	must(l.t, err)
	p, err := New(l.t.Context(), Options{Store: db, House: h, Media: l.media, Log: log, Speed: o.speed, Resolvers: o.resolvers})
	must(l.t, err)
	p.pace.loading, p.pace.tick, p.pace.retry = 50*time.Millisecond, 250*time.Millisecond, 100*time.Millisecond
	p.pace.save, p.pace.merge, p.pace.grace = 200*time.Millisecond, 10*time.Millisecond, 3*time.Second
	p.pace.begin, p.pace.stall, p.pace.recover = 5*time.Second, 2*time.Second, 4*time.Second
	if o.pace != nil {
		o.pace(&p.pace)
	}
	l.house, l.Player = h, p
	l.media.player.Store(p)
	var running sync.WaitGroup
	houseCtx, stopHouse := context.WithCancel(context.Background())
	running.Go(func() { h.Run(houseCtx) })
	running.Go(func() { // The house outlives the player, as in the real program.
		defer stopHouse()
		p.Run(ctx)
	})
	l.stop = func() {
		cancel()
		running.Wait()
		_ = db.Close()
		l.stop = func() {}
	}
	l.eventually("all receivers are there", func() bool {
		receivers := h.Receivers()
		online := 0
		for _, r := range receivers {
			if r.Online && r.Problem == "" {
				online++
			}
		}
		away := 0
		for _, r := range l.sims {
			if r.State().Offline {
				away++
			}
		}
		if online != len(l.sims)-away {
			return false
		}
		// The address of the service for music comes last.
		for name, r := range l.sims {
			if !r.State().Offline && errors.Is(h.CheckConnect(house.ConnectRequest{ZoneIDs: l.ids(name + ".main"), Resolve: house.ResolveAuto}), store.ErrInvalid) {
				return false
			}
		}
		return true
	})
}

// quietFinder only describes addresses. Tests must not find what is on the real network.
type quietFinder struct{ *upnp.Finder }

func (quietFinder) Search(context.Context, time.Duration) ([]upnp.Device, error) { return nil, nil }
func (quietFinder) Watch(ctx context.Context, _ func(upnp.Device)) error {
	<-ctx.Done()
	return ctx.Err()
}

func (l *lab) ids(short ...string) []string {
	ids := make([]string, len(short))
	for i, s := range short {
		name, key, isZone := strings.Cut(s, ".")
		ids[i] = l.sims[name].DeviceID()
		if isZone {
			ids[i] = store.ZoneID(ids[i], key)
		}
	}
	return ids
}

func (l *lab) id(short string) string { return l.ids(short)[0] }

func (l *lab) zone(short string) sim.ZoneState {
	name, key, _ := strings.Cut(short, ".")
	return l.sims[name].State().Zone(key)
}

func (l *lab) album(start string) model.PlayItem {
	track, err := l.store.Track(l.t.Context(), l.songs["one"])
	must(l.t, err)
	return model.PlayItem{Kind: "album", ID: track.AlbumID, StartTrackID: l.songs[start]}
}

// play plays the album from a song on.
func (l *lab) play(start string, zones ...string) *Outcome {
	l.t.Helper()
	out, err := l.Play(l.t.Context(), PlayRequest{ZoneIDs: l.ids(zones...), Item: l.album(start)})
	must(l.t, err)
	if len(out.Failed) > 0 {
		l.t.Errorf("failed: %+v", out.Failed)
	}
	return out
}

func (l *lab) edit(streamID string) Edit { return Edit{StreamID: streamID, Resolve: house.ResolveAuto} }

func (l *lab) control(command string, zones ...string) {
	l.t.Helper()
	_, err := l.Control(l.t.Context(), ControlRequest{ZoneIDs: l.ids(zones...), Command: command})
	must(l.t, err)
}

// song returns the title of an address.
func (l *lab) song(url string) string {
	for title, id := range l.songs {
		if strings.Contains(url, "/media/"+id+"/") {
			return title
		}
	}
	return url
}

// wantHears checks what zones really hear: a song, something else such as "input:hdmi1", or "" for silence.
func (l *lab) wantHears(want string, zones ...string) {
	l.t.Helper()
	for _, zone := range zones {
		got := ""
		for deadline := time.Now().Add(patience); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
			if got = l.song(l.zone(zone).Hears); got == want {
				break
			}
		}
		if got != want {
			l.show()
			l.t.Fatalf("%s hears %q, want %q", zone, got, want)
		}
	}
}

func (l *lab) streams() []model.Stream {
	l.t.Helper()
	streams, err := l.Streams(l.t.Context())
	must(l.t, err)
	return streams
}

// owned counts yamusi's own streams.
func (l *lab) owned() int {
	l.t.Helper()
	return len(slices.DeleteFunc(l.streams(), func(s model.Stream) bool { return !s.Owned }))
}

func (l *lab) stream(id string) model.Stream {
	l.t.Helper()
	for _, s := range l.streams() {
		if s.ID == id {
			return s
		}
	}
	return model.Stream{}
}

// wantState waits until a stream is in a state.
func (l *lab) wantState(id string, state model.PlayState, title string) model.Stream {
	l.t.Helper()
	l.eventually(fmt.Sprintf("the stream is %s at %s", state, title), func() bool {
		s := l.stream(id)
		return s.State == state && s.Now.Title == title
	})
	return l.stream(id)
}

func (l *lab) resumables() []model.Resumable {
	l.t.Helper()
	list, err := l.Resumables(l.t.Context())
	must(l.t, err)
	return list
}

// wantParked waits until there is one thing to resume.
func (l *lab) wantParked(title, reason string) model.Resumable {
	l.t.Helper()
	l.eventually("the stream gives way", func() bool { return len(l.resumables()) == 1 })
	r := l.resumables()[0]
	if r.Now.Title != title || r.Reason != reason {
		l.t.Errorf("resumable %q because %q, want %q because %q", r.Now.Title, r.Reason, title, reason)
	}
	return r
}

func (l *lab) eventually(what string, ok func() bool) {
	l.t.Helper()
	for deadline := time.Now().Add(patience); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	l.show()
	l.t.Fatalf("still waiting until %s", what)
}

func (l *lab) show() {
	l.t.Helper()
	for _, s := range l.streams() {
		l.t.Logf("stream: %+v", s)
	}
	for name, r := range l.sims {
		l.t.Logf("receiver %s: %+v", name, r.State())
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, s := range l.Player.streams {
		l.t.Logf("inside %s: goal %+v, done %+v, status %s, held %d, busy %d, working %v, recovering %v, now %+v, sent %+v, problem %q, retried %v, failures %d, route %+v",
			s.id, s.goal, s.done, s.status, s.held, s.busy, s.working, s.recovering, s.now, s.sent, s.problem, s.retried, s.failures, s.route)
		if r, err := l.house.Player(s.route.ReceiverID); err == nil {
			l.t.Logf("its receiver, %v after the last command: %+v", r.Last().At.Sub(s.settled), r.Last())
		}
	}
}

// settled waits until the receiver did what the stream wants.
func (l *lab) settled(id string) {
	l.t.Helper()
	l.eventually("the stream rests", func() bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		s := l.find(id)
		return s != nil && !s.working && s.goal.playing == s.done.playing && (!s.goal.playing || s.goal == s.done)
	})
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

// starts lists the songs that a receiver fetched, in order.
func (l *lab) starts(name string) []string {
	var songs []string
	for _, r := range l.sims[name].MediaRequests() {
		songs = append(songs, l.song(r.URL))
	}
	return songs
}

func wantConflict(t *testing.T, err error, kind string) *model.Conflict {
	t.Helper()
	conflict, ok := errors.AsType[*model.Conflict](err)
	if !ok || conflict.Kind != kind || len(conflict.Options) == 0 {
		t.Fatalf("got %v, want a conflict of kind %s", err, kind)
	}
	return conflict
}

// fakeMedia serves silence of the right length instead of real files.
type fakeMedia struct {
	db     *store.Store
	server *httptest.Server
	player atomic.Pointer[Player]
	mu     sync.Mutex
	// broken songs give an error on fetch, and strange ones something that no receiver plays.
	broken, strange map[string]bool
	prepared        int
}

func newFakeMedia(t *testing.T) *fakeMedia {
	m := &fakeMedia{broken: map[string]bool{}, strange: map[string]bool{}}
	m.server = httptest.NewServer(m)
	t.Cleanup(m.server.Close)
	return m
}

func (m *fakeMedia) Track(ctx context.Context, q media.TrackRequest) (media.Item, error) {
	file, err := m.db.TrackFile(ctx, q.TrackID)
	if err != nil {
		return media.Item{}, err
	}
	if file.Missing {
		return media.Item{}, media.ErrUnavailable
	}
	length := time.Duration(file.Duration*float64(time.Second)) - q.Start
	if length <= 0 {
		return media.Item{}, errors.New("the position is after the end")
	}
	format := media.Format{Original: q.Start == 0, Extension: "wav"}
	for _, l := range q.Listeners {
		// Pretend that zones that follow Main need another format.
		if l.FollowsMain {
			format.SampleRate = 48000
		}
	}
	return media.Item{
		URL:  fmt.Sprintf("%s/media/%s/%s/%d-%d.wav", m.server.URL, q.TrackID, q.Tag, q.Start.Milliseconds(), length.Milliseconds()),
		MIME: "audio/wav", Duration: length, Format: format,
	}, nil
}

func (m *fakeMedia) Prepare(context.Context, media.Item) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.prepared++
	return nil
}

func (m *fakeMedia) ArtURL(_ context.Context, _, kind, id string) (string, error) {
	return m.server.URL + "/art/" + kind + "/" + id, nil
}

func (m *fakeMedia) spoil(list map[string]bool, id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	list[id] = true
}

func (m *fakeMedia) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(r.URL.Path, "/")
	id, tag := parts[2], parts[3]
	_, millis, _ := strings.Cut(strings.TrimSuffix(parts[4], ".wav"), "-")
	length, _ := strconv.Atoi(millis)
	m.mu.Lock()
	broken, strange := m.broken[id], m.strange[id]
	m.mu.Unlock()
	p, f := m.player.Load(), media.Fetch{Kind: media.KindTrack, ID: id, Tag: tag}
	p.Fetched(f)
	switch {
	case broken:
		http.Error(w, "gone", http.StatusNotFound)
		p.FetchEnded(f, media.FetchResult{})
	case strange:
		_, _ = w.Write([]byte("this is no music"))
		p.FetchEnded(f, media.FetchResult{Bytes: 16, Complete: true})
	default:
		http.ServeContent(w, r, "music.wav", time.Time{}, bytes.NewReader(silence(time.Duration(length)*time.Millisecond)))
		p.FetchEnded(f, media.FetchResult{Bytes: 1, Complete: true})
	}
}

// silence is a WAV file at 8 kHz, 8 bits, mono.
func silence(length time.Duration) []byte {
	const rate = 8000
	size := int(length.Seconds() * rate)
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
}
