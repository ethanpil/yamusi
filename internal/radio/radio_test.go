package radio

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image/color"
	"image/jpeg"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/library/artwork"
	"github.com/ethanpil/yamusi/internal/library/audiotest"
	"github.com/ethanpil/yamusi/internal/media"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/player"
	"github.com/ethanpil/yamusi/internal/store"
)

const (
	jazzID = "00000000-0000-4000-8000-000000000001"
	rockID = "00000000-0000-4000-8000-000000000002"
)

// fakeMedia knows stations by their address.
type fakeMedia struct {
	problems map[string]error
	probed   int
}

func (m *fakeMedia) ProbeStation(_ context.Context, address string) (media.StationInfo, error) {
	m.probed++
	return media.StationInfo{Name: "Own Name"}, m.problems[address]
}

func (m *fakeMedia) Station(_ context.Context, q media.StationRequest) (media.Item, error) {
	return media.Item{URL: "http://yamusi/" + q.StationID + "/" + q.Tag}, nil
}

// lab is a Service with a fake Radio Browser.
type lab struct {
	*Service
	t       *testing.T
	db      *store.Store
	media   *fakeMedia
	changes int
	// down makes the server refuse everything.
	down atomic.Bool

	mu       sync.Mutex
	entries  map[string]string // The answers to byuuid.
	requests []string
	clock    atomic.Int64 // Unix milliseconds.
}

func newLab(t *testing.T) *lab {
	t.Helper()
	db, err := store.Open(t.Context(), filepath.Join(t.TempDir(), store.FileName))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	l := &lab{t: t, db: db, media: &fakeMedia{problems: map[string]error{}}}
	l.clock.Store(time.Now().UnixMilli())
	jazz := l.entry(jazzID, "\tNight Jazz\n", "http://jazz.example/live", "MP3", "/jazz.jpg")
	rock := l.entry(rockID, "Rock", "https://rock.example/live.m3u8", "UNKNOWN", "")
	l.entries = map[string]string{jazzID: jazz, rockID: rock}
	server := httptest.NewServer(http.HandlerFunc(l.serve))
	t.Cleanup(server.Close)
	dead := httptest.NewServer(http.NotFoundHandler())
	dead.Close()
	l.restart(dead.URL, server.URL)
	return l
}

// restart forgets everything that isn't saved.
func (l *lab) restart(servers ...string) {
	log := slog.New(slog.DiscardHandler)
	if len(servers) == 0 {
		servers = l.browser.discover(l.t.Context())
	}
	l.Service = New(Options{
		Store: l.db, Pictures: artwork.New(artwork.Options{Store: l.db, Dir: l.t.TempDir(), Log: log}),
		Log: log, Version: "1.2.3", OnChange: func() { l.changes++ },
	})
	l.SetMedia(l.media)
	now := func() time.Time { return time.UnixMilli(l.clock.Load()) }
	l.now, l.browser.now = now, now
	l.browser.discover = func(context.Context) []string { return servers }
	l.pictureClient = media.PublicClient(true)
}

func (l *lab) entry(uuid, name, address, codec, favicon string) string {
	data, _ := json.Marshal(map[string]any{
		"stationuuid": uuid, "name": name, "url": address, "codec": codec, "bitrate": 128,
		"tags": "jazz, , night", "countrycode": "DE", "favicon": favicon, "hls": 0, "geo_lat": nil,
	})
	return string(data)
}

func (l *lab) serve(w http.ResponseWriter, r *http.Request) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if r.UserAgent() != "yamusi/1.2.3" {
		l.t.Errorf("User-Agent = %q", r.UserAgent())
	}
	l.requests = append(l.requests, r.URL.String())
	if l.down.Load() {
		http.Error(w, "busy", http.StatusBadGateway)
		return
	}
	switch path := r.URL.Path; {
	case path == "/json/stations/search" && r.FormValue("name") == "odd":
		_, _ = fmt.Fprintf(w, "[%s,%s,%s]", l.entry(jazzID, "Script", "javascript:alert(1)", "", ""),
			l.entry("../../x", "ID", "http://a.example", "", ""), l.entry(rockID, "Good", "http://a.example", "", "data:image/png,x"))
	case path == "/json/stations/search":
		_, _ = fmt.Fprintf(w, "[%s,%s]", l.entries[jazzID], l.entries[rockID])
	case path == "/json/stations/byuuid":
		_, _ = fmt.Fprintf(w, "[%s]", l.entries[r.FormValue("uuids")])
	case path == "/json/countries":
		_, _ = fmt.Fprint(w, `[{"name":"Germany","iso_3166_1":"DE","stationcount":5},{"name":"Germany ","iso_3166_1":"DE","stationcount":2},{"name":"","iso_3166_1":"","stationcount":1}]`)
	case strings.HasPrefix(path, "/json/tags"):
		_, _ = fmt.Fprint(w, `[{"name":"jazz","stationcount":7},{"name":" jazz ","stationcount":1},{"name":"","stationcount":1}]`)
	case strings.HasPrefix(path, "/json/url/"):
		_, _ = fmt.Fprint(w, `{"ok":true}`)
	default:
		http.NotFound(w, r)
	}
}

// asked returns the requests to Radio Browser since the last call.
func (l *lab) asked() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	list := l.requests
	l.requests = nil
	return list
}

func (l *lab) must(err error) {
	l.t.Helper()
	if err != nil {
		l.t.Fatal(err)
	}
}

func (l *lab) wantErr(err, want error, text string) {
	l.t.Helper()
	if !errors.Is(err, want) || !strings.Contains(err.Error(), text) {
		l.t.Errorf("got error %v, want %v with %q", err, want, text)
	}
}

func (l *lab) turnOff() {
	l.t.Helper()
	l.must(store.GeneralSettings.Set(l.t.Context(), l.db, model.Settings{ScanEvery: "daily"}))
}

func TestAddByAddress(t *testing.T) {
	l := newLab(t)
	ctx := t.Context()
	st, err := l.Add(ctx, Input{URL: " radio.example:8000/live "})
	l.must(err)
	if st.Name != "Own Name" || st.URL != "http://radio.example:8000/live" || st.ArtURL != "" || l.changes != 1 {
		t.Errorf("station = %+v, %d changes", st, l.changes)
	}
	for address, text := range map[string]string{
		"": "enter the station's address", "ftp://x/y": "starts with http", "http://": "starts with http",
		"file:///etc/passwd": "starts with http", "http://a/" + strings.Repeat("x", maxAddress): "too long",
		"radio.example:8000/live": "saved already",
	} {
		_, err := l.Add(ctx, Input{URL: address})
		l.wantErr(err, store.ErrInvalid, text)
	}

	l.media.problems = map[string]error{
		"http://page.example":   fmt.Errorf("x: %w", media.ErrNotStation),
		"http://127.0.0.1":      media.ErrStationAddress,
		"http://silent.example": media.ErrStationUnreachable,
		"http://slow.example":   context.DeadlineExceeded,
	}
	_, err = l.Add(ctx, Input{URL: "http://page.example"})
	l.wantErr(err, store.ErrInvalid, "no station")
	_, err = l.Add(ctx, Input{URL: "http://127.0.0.1"})
	l.wantErr(err, store.ErrInvalid, "can't connect to this address")
	for _, address := range []string{"http://silent.example", "http://slow.example"} {
		_, err = l.Add(ctx, Input{URL: address})
		conflict, ok := errors.AsType[*model.Conflict](err)
		if !ok || conflict.Kind != model.ConflictSilent || conflict.Options[0].ID != SaveAnyway {
			t.Fatalf("%s: got %v", address, err)
		}
	}
	silent, err := l.Add(ctx, Input{URL: "http://silent.example", Resolve: SaveAnyway})
	l.must(err)
	if silent.Name != "silent.example" {
		t.Errorf("station = %+v", silent)
	}

	// Only a new address is checked.
	probed := l.media.probed
	_, err = l.Update(ctx, silent.ID, Input{Name: "Silent", URL: "http://silent.example"})
	l.must(err)
	if l.media.probed != probed {
		t.Error("a new name caused a check")
	}
	if _, err = l.Update(ctx, silent.ID, Input{Name: "Silent", URL: "http://slow.example"}); err == nil {
		t.Error("saved an address that doesn't answer")
	}
	l.must(l.Move(ctx, silent.ID, st.ID))
	l.must(l.Delete(ctx, st.ID))
	list, err := l.Stations(ctx)
	l.must(err)
	if len(list) != 1 || list[0].Name != "Silent" || l.changes != 5 {
		t.Errorf("stations = %+v, %d changes", list, l.changes)
	}
}

func TestSearch(t *testing.T) {
	l := newLab(t)
	ctx := t.Context()
	query := Query{Name: "ni/ght&", Tag: "jazz", Country: "de", Offset: 3, Limit: 1}
	result, err := l.Search(ctx, query)
	l.must(err)
	if len(result.Items) != 1 || !result.More {
		t.Fatalf("result = %+v", result)
	}
	got := result.Items[0]
	if got.ID != "rb-"+jazzID || got.Name != "Night Jazz" || strings.Join(got.Tags, "|") != "jazz|night" ||
		got.Codec != "MP3" || got.CountryCode != "DE" || got.SavedID != "" {
		t.Errorf("station = %+v", got)
	}
	asked := l.asked()
	for _, part := range []string{"name=ni%2Fght%26", "tag=jazz", "countrycode=DE", "offset=3", "limit=2", "hidebroken=true", "order=clickcount", "reverse=true"} {
		if len(asked) != 1 || !strings.Contains(asked[0], part) {
			t.Errorf("asked %v, want one with %s", asked, part)
		}
	}
	saved, err := l.AddFound(ctx, got.ID, "")
	l.must(err)
	if saved.FoundID != got.ID || saved.Name != "Night Jazz" || l.media.probed != 0 {
		t.Errorf("saved = %+v", saved)
	}
	_, err = l.AddFound(ctx, got.ID, "Other name")
	l.wantErr(err, store.ErrInvalid, "saved already")

	// The answer is used again for a while, but what is saved is current.
	result, err = l.Search(ctx, query)
	l.must(err)
	if result.Items[0].SavedID != saved.ID || len(l.asked()) != 0 {
		t.Errorf("result = %+v", result)
	}
	l.clock.Add(cacheAge.Milliseconds())
	_, err = l.Search(ctx, query)
	l.must(err)
	if len(l.asked()) != 1 {
		t.Error("the answer is too old to be used")
	}

	result, err = l.Search(ctx, Query{Name: "odd", Limit: 10})
	l.must(err)
	if len(result.Items) != 1 || result.Items[0].Name != "Good" || result.Items[0].ArtURL != "" {
		t.Errorf("odd entries: %+v", result)
	}
	countries, err := l.Countries(ctx)
	l.must(err)
	tags, errTags := l.Tags(ctx, " Ja", 5)
	l.must(errTags)
	if len(countries) != 1 || countries[0].Code != "DE" || len(tags) != 1 || tags[0].StationCount != 7 {
		t.Errorf("countries = %+v, tags = %+v", countries, tags)
	}
}

func TestRadioBrowserCantLeadElsewhere(t *testing.T) {
	l := newLab(t)
	home := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("a device at home got a request") }))
	defer home.Close()
	server := httptest.NewServer(http.RedirectHandler(home.URL+"/setPower", http.StatusFound))
	defer server.Close()
	l.browser.discover = func(context.Context) []string { return []string{server.URL} }
	_, err := l.Search(t.Context(), Query{Limit: 1})
	l.wantErr(err, ErrUnavailable, "isn't allowed")
}

func TestSearchWithoutRadioBrowser(t *testing.T) {
	l := newLab(t)
	ctx := t.Context()
	l.down.Store(true)
	_, err := l.Search(ctx, Query{Limit: 1})
	l.wantErr(err, ErrUnavailable, "502")
	l.down.Store(false)
	_, err = l.Search(ctx, Query{Limit: 1})
	l.must(err)
	l.asked()

	l.turnOff()
	_, err = l.Search(ctx, Query{Limit: 1})
	l.wantErr(err, store.ErrInvalid, "station search is off")
	_, err = l.Countries(ctx)
	l.wantErr(err, store.ErrInvalid, "")
	_, err = l.Tags(ctx, "", 1)
	l.wantErr(err, store.ErrInvalid, "")
	_, err = l.Resolve(ctx, model.PlayItem{Kind: "station", ID: "rb-" + rockID[:35] + "9"})
	l.wantErr(err, store.ErrInvalid, "")
	if asked := l.asked(); len(asked) > 0 {
		t.Errorf("asked %v although it is off", asked)
	}
}

func (l *lab) start(id string) *player.Program {
	l.t.Helper()
	program, err := l.Resolve(l.t.Context(), model.PlayItem{Kind: "station", ID: id})
	l.must(err)
	item, err := program.Live.Media(l.t.Context(), player.LiveRequest{Tag: "tag"})
	l.must(err)
	if item.URL != "http://yamusi/"+id+"/tag" {
		l.t.Errorf("address = %s", item.URL)
	}
	return program
}

func TestPlayWithoutSaving(t *testing.T) {
	l := newLab(t)
	id := "rb-" + jazzID
	program := l.start(id)
	if now := program.Live.Now; now.Kind != "station" || now.Title != "Night Jazz" || now.StationID != id || program.Live.Duration != 0 {
		t.Errorf("now = %+v", now)
	}
	// Radio Browser is told once that it plays.
	l.start(id)
	var asked []string
	for deadline := time.Now().Add(5 * time.Second); len(asked) < 2 && time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		asked = append(asked, l.asked()...)
	}
	if strings.Join(asked, " ") != "/json/stations/byuuid?uuids="+jazzID+" /json/url/"+jazzID {
		t.Errorf("asked %v", asked)
	}

	// After a restart it plays without Radio Browser, also if the search is off.
	l.restart()
	l.down.Store(true)
	l.start(id)
	l.clock.Add((2 * foundAge).Milliseconds())
	l.start(id)
	l.turnOff()
	l.start(id)
	if address, foreign, err := l.StationURL(t.Context(), id); err != nil || !foreign || address != "http://jazz.example/live" {
		t.Errorf("address = %s, %v", address, err)
	}

	for _, id := range []string{"rb-x", "rb-" + strings.ToUpper("abcdef00-0000-4000-8000-000000000001"), "unknown", "rb-../1"} {
		_, err := l.Resolve(t.Context(), model.PlayItem{Kind: "station", ID: id})
		l.wantErr(err, store.ErrNotFound, "")
	}
}

func TestPlaySaved(t *testing.T) {
	l := newLab(t)
	ctx := t.Context()
	st, err := l.Add(ctx, Input{Name: "Mine", URL: "http://mine.example/live"})
	l.must(err)
	if now := l.start(st.ID).Live.Now; now.Title != "Mine" || now.StationID != st.ID {
		t.Errorf("now = %+v", now)
	}
	if address, foreign, err := l.StationURL(ctx, st.ID); err != nil || foreign || address != st.URL {
		t.Errorf("address = %s, %v", address, err)
	}
	if asked := l.asked(); len(asked) > 0 {
		t.Errorf("asked %v about a station with an address of its own", asked)
	}
	l.must(l.Delete(ctx, st.ID))
	_, err = l.Resolve(ctx, model.PlayItem{Kind: "station", ID: st.ID})
	l.wantErr(err, store.ErrNotFound, "")
}

func TestNewAddressFromRadioBrowser(t *testing.T) {
	l := newLab(t)
	id := "rb-" + jazzID
	l.start(id)
	l.mu.Lock()
	l.entries[jazzID] = l.entry(jazzID, "Night Jazz", "http://moved.example/live", "MP3", "")
	l.mu.Unlock()
	l.clock.Add(foundAge.Milliseconds())
	if address, _, err := l.StationURL(t.Context(), id); err != nil || address != "http://moved.example/live" {
		t.Errorf("address = %s, %v", address, err)
	}
}

// Playing a station says nothing about whether its address is still right.
func TestNewAddressAlthoughItPlaysDaily(t *testing.T) {
	l := newLab(t)
	id := "rb-" + jazzID
	l.start(id)
	l.mu.Lock()
	l.entries[jazzID] = l.entry(jazzID, "Night Jazz", "http://moved.example/live", "MP3", "")
	l.mu.Unlock()
	wantAddress := func(want string) {
		t.Helper()
		if address, _, err := l.StationURL(t.Context(), id); err != nil || address != want {
			t.Errorf("address = %s, %v, want %s", address, err, want)
		}
	}

	// Yamusi restarts and plays it while Radio Browser is down, and asks only once.
	l.clock.Add((foundAge - time.Hour).Milliseconds())
	l.restart()
	l.start(id)
	l.clock.Add(time.Hour.Milliseconds())
	l.restart()
	l.down.Store(true)
	l.asked()
	l.start(id)
	l.start(id)
	lookUps := 0
	for _, path := range l.asked() {
		if strings.HasPrefix(path, "/json/stations/byuuid") {
			lookUps++
		}
	}
	if lookUps != 1 {
		t.Errorf("asked %d times", lookUps)
	}
	wantAddress("http://jazz.example/live")

	l.down.Store(false)
	l.clock.Add(retryAge.Milliseconds())
	wantAddress("http://moved.example/live")

	// The same if it is off when Radio Browser is back.
	l.restart()
	wantAddress("http://moved.example/live")
}

func TestArt(t *testing.T) {
	l := newLab(t)
	ctx := t.Context()
	var fetched atomic.Int32
	pictures := http.NewServeMux()
	serve := func(path string, data []byte) {
		pictures.HandleFunc(path, func(w http.ResponseWriter, _ *http.Request) { fetched.Add(1); _, _ = w.Write(data) })
	}
	serve("/good", audiotest.JPEG(t, 900, 600, color.Black))
	serve("/svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`))
	serve("/big", append(audiotest.JPEG(t, 9, 9, color.Black), make([]byte, maxPicture)...))
	server := httptest.NewServer(pictures)
	defer server.Close()

	art := func(path string, size int) (artwork.Image, error) {
		t.Helper()
		uuid := fmt.Sprintf("%08x-0000-4000-8000-000000000000", len(path))
		st := store.Station{Name: path, URL: "http://x.example" + path, Favicon: server.URL + path, RadioBrowserID: uuid}
		l.remember(st)
		if !strings.HasPrefix(artURL(st), "/api/v1/stations/rb-"+uuid+"/art?v=") {
			t.Errorf("artUrl = %s", artURL(st))
		}
		return l.Art(ctx, "rb-"+uuid, size)
	}
	for _, size := range []int{160, 480, 160} {
		picture, err := art("/good", size)
		l.must(err)
		config, err := jpeg.DecodeConfig(bytes.NewReader(picture.Data))
		if err != nil || config.Width != size || picture.Type != "image/jpeg" || picture.ETag == "" {
			t.Errorf("size %d: %+v, %v", size, config, err)
		}
	}
	if n := fetched.Load(); n != 1 {
		t.Errorf("fetched the picture %d times", n)
	}
	for _, path := range []string{"/svg", "/big", "/missing", "/svg", "/big"} {
		if _, err := art(path, 160); !errors.Is(err, artwork.ErrNone) {
			t.Errorf("%s: got %v", path, err)
		}
	}
	if n := fetched.Load(); n != 3 {
		t.Errorf("fetched %d times, want once for each", n)
	}
	// Pictures at home are out of reach, and unknown stations don't cause questions.
	l.pictureClient = media.PublicClient(false)
	if _, err := art("/good?home", 160); !errors.Is(err, artwork.ErrNone) || fetched.Load() != 3 {
		t.Errorf("got %v", err)
	}
	l.asked()
	if _, err := l.Art(ctx, "rb-"+rockID, 160); !errors.Is(err, artwork.ErrNone) || len(l.asked()) > 0 {
		t.Errorf("got %v", err)
	}
	saved, err := l.Add(ctx, Input{URL: "http://plain.example"})
	l.must(err)
	if _, err := l.Art(ctx, saved.ID, 160); !errors.Is(err, artwork.ErrNone) {
		t.Errorf("got %v", err)
	}
}

// A restore checks saved addresses again, so none may be longer than what it accepts.
func TestLongAddresses(t *testing.T) {
	for _, text := range []string{
		"a.example/" + strings.Repeat("x", maxAddress-10),
		"http://a.example/" + strings.Repeat("\u05d0", maxAddress/4),
	} {
		if len(text) > maxAddress {
			t.Fatalf("%d characters are too long already", len(text))
		}
		if address, err := cleanAddress(text); !errors.Is(err, store.ErrInvalid) {
			t.Errorf("accepted %d characters, %v", len(address), err)
		}
	}
	longest := "a.example/" + strings.Repeat("x", maxAddress-len("http://a.example/"))
	address, err := cleanAddress(longest)
	if again, errAgain := cleanAddress(address); err != nil || errAgain != nil || again != address || len(address) != maxAddress {
		t.Errorf("%d characters, %v, and then %v", len(address), err, errAgain)
	}
}
