package api

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"net/http/httptest"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ethanpil/yamusi/internal/announce"
	"github.com/ethanpil/yamusi/internal/house"
	"github.com/ethanpil/yamusi/internal/library/artwork"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/events"
	"github.com/ethanpil/yamusi/internal/musiccast/sim"
	"github.com/ethanpil/yamusi/internal/musiccast/upnp"
	"github.com/ethanpil/yamusi/internal/player"
	"github.com/ethanpil/yamusi/internal/playlist"
	"github.com/ethanpil/yamusi/internal/scene"
	"github.com/ethanpil/yamusi/internal/schedule"
	"github.com/ethanpil/yamusi/internal/store"
)

// houseHarness is the API with a house that runs, and two simulated receivers: a is an RX-A6A with four zones,
// and b an RX-S602 with two.
type houseHarness struct {
	*harness
	house     *house.House
	player    *player.Player
	media     *fakeMedia
	schedules *schedule.Service
	scenes    *scene.Service
	// announcements has none yet.
	announcements *announce.Service
	// found is what a search finds.
	found []upnp.Device
	a, b  *sim.Receiver
}

// labFinder finds what a test wants. Tests must not find what is on the real network.
type labFinder struct {
	*upnp.Finder
	h *houseHarness
}

func (f labFinder) Search(context.Context, time.Duration) ([]upnp.Device, error) {
	return f.h.found, nil
}

func newHouseHarness(t *testing.T) *houseHarness {
	t.Helper()
	h := newEmptyHouse(t, 0)
	h.a = h.receiver(2, sim.RXA6A, "00a0de0000aa")
	h.b = h.receiver(3, sim.RXS602, "00a0de0000bb")
	return h
}

// newEmptyHouse has no receivers yet. speed is that of house.Options.
func newEmptyHouse(t *testing.T, speed float64) *houseHarness {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("only Linux has all of 127.0.0.0/8, and linked receivers need different addresses")
	}
	h := &houseHarness{}
	h.harness = newHarnessWith(t, func(base *harness) []Feature {
		log := slog.New(slog.NewTextHandler(base.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
		var err error
		h.house, err = house.New(t.Context(), house.Options{
			Store: base.store, Finder: labFinder{upnp.NewFinder(log), h}, Log: log,
			Events: events.Listen(t.Context(), 0, log), OnChange: base.hub.StateChanged,
			Speed: speed,
		})
		if err != nil {
			t.Fatal(err)
		}
		h.media = newFakeMedia(t, base.store)
		h.player, err = player.New(t.Context(), player.Options{
			Store: base.store, House: h.house, Media: h.media, Log: log, SourceArt: SourceArtURL, OnChange: base.hub.StateChanged,
			Resolvers: map[string]player.Resolver{
				"station":  player.ResolverFunc(h.media.station),
				"playlist": playlist.New(playlist.Options{Store: base.store}),
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		h.scenes = scene.New(scene.Options{
			Store: base.store, House: h.house, Player: h.player, OnChange: func() { base.hub.Changed(model.TopicScenes) },
		})
		h.announcements = announce.New(t.Context(), announce.Options{
			Store: base.store, Player: h.player, House: h.house, Media: h.media, DataDir: t.TempDir(), Log: log,
			OnChange: func() { base.hub.Changed(model.TopicAnnouncements) },
		})
		h.schedules, err = schedule.New(t.Context(), schedule.Options{
			Store: base.store, Player: h.player, House: h.house, Scenes: h.scenes, Announcements: h.announcements, Log: log,
			OnChange: func() { base.hub.Changed(model.TopicSchedules) },
			State: func(ctx context.Context) (model.State, error) {
				state := model.State{Receivers: h.house.Receivers()}
				return state, h.player.Describe(ctx, &state)
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		return []Feature{
			Playback(h.player),
			House(HouseServices{Store: base.store, House: h.house, Player: h.player}),
			Sound(h.house), Tuner(h.house, h.player), Presets(h.house),
			Groups(GroupServices{Store: base.store, House: h.house, Hub: base.hub}),
			Scenes(h.scenes), Schedules(h.schedules), Announcements(h.announcements),
			Search(SearchServices{
				Store: base.store, Artwork: artwork.New(artwork.Options{Store: base.store, Dir: t.TempDir()}),
				Inputs: h.house.SearchInputs, Scenes: h.scenes.Search, Schedules: h.schedules.Search, Announcements: h.announcements.Search,
				Now: h.schedules.Now,
			}),
		}
	})
	ctx, stop := context.WithCancel(context.Background())
	var running sync.WaitGroup
	running.Go(func() { h.house.Run(ctx) })
	running.Go(func() { h.player.Run(ctx) })
	running.Go(func() { h.schedules.Run(ctx) })
	running.Go(func() { h.announcements.Run(ctx) })
	t.Cleanup(func() { stop(); running.Wait() })
	return h
}

// receiver starts a simulated receiver and adds it by address.
func (h *houseHarness) receiver(host int, fixture, id string) *sim.Receiver {
	h.t.Helper()
	r, err := sim.New(sim.Options{Fixture: fixture, DeviceID: id, Addr: fmt.Sprintf("127.0.0.%d:0", host)})
	if err != nil {
		h.t.Fatal(err)
	}
	h.t.Cleanup(r.Close)
	added := decode[model.Receiver](h.t, h.want(201, h.send("POST", "receivers", map[string]any{"host": r.Addr()})))
	if added.ID != id || !added.Online || added.Icon != model.IconReceiver {
		h.t.Fatalf("added %+v", added)
	}
	return r
}

func (h *houseHarness) send(method, path string, content any) *httptest.ResponseRecorder {
	h.t.Helper()
	text := ""
	if content != nil {
		encoded, err := json.Marshal(content)
		if err != nil {
			h.t.Fatal(err)
		}
		text = string(encoded)
	}
	return h.do(method, BasePath+"/"+path, text)
}

// act sends a request for zones, which must succeed without any problem.
func (h *houseHarness) act(method, path string, content any) {
	h.t.Helper()
	out := decode[Outcome](h.t, h.want(200, h.send(method, path, content)))
	if len(out.Failed)+len(out.Late) > 0 || out.Superseded {
		h.t.Errorf("%s: %+v", path, out)
	}
}

func (h *houseHarness) wantProblem(want string, w *httptest.ResponseRecorder) {
	h.t.Helper()
	if got := decode[huma.ErrorModel](h.t, h.want(422, w)).Detail; got != want {
		h.t.Errorf("got %q, want %q", got, want)
	}
}

func (h *houseHarness) zone(id string) model.Zone {
	h.t.Helper()
	return decode[model.Zone](h.t, h.want(200, h.send("GET", "zones/"+id, nil)))
}

// on returns the zones of a receiver that are on.
func on(r *sim.Receiver) string {
	var zones []string
	for _, z := range r.State().Zones {
		if z.On {
			zones = append(zones, z.ID)
		}
	}
	return strings.Join(zones, " ")
}

func TestReceivers(t *testing.T) {
	h := newHouseHarness(t)
	list := decode[ReceiverList](t, h.want(200, h.send("GET", "receivers", nil)))
	if len(list.Items) != 2 || list.Items[0].ID != h.a.DeviceID() || len(list.Items[0].Zones) != 4 {
		t.Fatalf("receivers = %+v", list)
	}
	path := "receivers/" + h.a.DeviceID()
	usual := list.Items[0].Name

	// Each setting changes alone, and an empty name is the default.
	for _, step := range []struct{ patch, name, icon string }{
		{`{"name":" Den "}`, "Den", "Receiver"},
		{`{"icon":"TV room"}`, "Den", "TV room"},
		{`{"name":""}`, usual, "TV room"},
		{`{}`, usual, "TV room"},
	} {
		h.want(200, h.do("PATCH", BasePath+"/"+path, step.patch))
		if got := decode[model.Receiver](t, h.send("GET", path, nil)); got.Name != step.name || got.Icon != step.icon {
			t.Errorf("after %s: %q with icon %q", step.patch, got.Name, got.Icon)
		}
	}
	h.want(422, h.do("PATCH", BasePath+"/"+path, `{"icon":"Home"}`))
	h.want(404, h.do("PATCH", BasePath+"/receivers/nope", `{"name":"x"}`))
	h.wantProblem("No MusicCast receiver answers there. Check the address and its power.",
		h.send("POST", "receivers", map[string]any{"host": "127.0.0.9:1"}))

	h.want(204, h.send("DELETE", path, nil))
	h.want(404, h.send("GET", path, nil))
	h.want(404, h.send("DELETE", path, nil))
}

func TestSearch(t *testing.T) {
	h := newHouseHarness(t)
	third, err := sim.New(sim.Options{Fixture: sim.RXS602, DeviceID: "00a0de0000cc", Addr: "127.0.0.4:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(third.Close)
	for _, r := range []*sim.Receiver{h.a, third} {
		device, err := upnp.NewFinder(slog.New(slog.DiscardHandler)).Describe(t.Context(), r.Addr())
		if err != nil {
			t.Fatal(err)
		}
		h.found = append(h.found, device)
	}
	report := decode[SearchReport](t, h.want(200, h.send("POST", "receivers/search", nil)))
	if len(report.Items) != 3 || !slices.Equal(report.Added, []string{third.DeviceID()}) {
		t.Errorf("found %d, added %v", len(report.Items), report.Added)
	}

	// A receiver that was removed comes back only by its address.
	h.want(204, h.send("DELETE", "receivers/"+third.DeviceID(), nil))
	report = decode[SearchReport](t, h.want(200, h.send("POST", "receivers/search", nil)))
	if len(report.Items) != 2 || report.Added == nil || len(report.Added) > 0 {
		t.Errorf("after the removal: %d receivers, added %v", len(report.Items), report.Added)
	}
	h.want(201, h.send("POST", "receivers", map[string]any{"host": third.Addr()}))
}

func TestZoneSettings(t *testing.T) {
	h := newHouseHarness(t)
	main := h.a.DeviceID() + ".main"
	before := h.zone(main)
	h.want(200, h.do("PATCH", BasePath+"/zones/"+main, `{"maxVolume":40,"doNotDisturb":true}`))
	h.want(200, h.do("PATCH", BasePath+"/zones/"+main, `{"name":"Sofa"}`))
	got := h.zone(main)
	if got.Name != "Sofa" || got.MaxVolume != 40 || !got.DoNotDisturb || got.AnnounceVolume != before.AnnounceVolume {
		t.Errorf("zone = %+v", got)
	}
	h.want(422, h.do("PATCH", BasePath+"/zones/"+main, `{"maxVolume":0}`))
	h.want(404, h.do("PATCH", BasePath+"/zones/"+main+"9", `{"maxVolume":50}`))
	h.want(404, h.do("GET", BasePath+"/zones/nope", ""))

	h.act("PUT", "zones/"+main+"/power", map[string]any{"on": true})
	h.want(204, h.send("PUT", "zones/"+main+"/volume", map[string]any{"volume": 90}))
	if got := h.zone(main).Volume; got != 40 {
		t.Errorf("the volume is %d, above the maximum of 40", got)
	}
}

func TestPowerVolumeMuteAndSleep(t *testing.T) {
	h := newHouseHarness(t)
	main, zone2, other := h.a.DeviceID()+".main", h.a.DeviceID()+".zone2", h.b.DeviceID()+".main"
	both := []string{main, other}

	h.wantProblem("Turn on the zone first.", h.send("PUT", "zones/"+main+"/volume", map[string]any{"volume": 20}))
	h.wantProblem("Turn on a zone first.", h.send("PUT", "zones/volume", map[string]any{"zoneIds": both, "volume": 20}))

	h.act("PUT", "zones/power", map[string]any{"zoneIds": both, "on": true})
	if on(h.a) != "main" || on(h.b) != "main" {
		t.Errorf("on: %s and %s", on(h.a), on(h.b))
	}

	h.want(204, h.send("PUT", "zones/"+main+"/volume", map[string]any{"volume": 40}))
	h.want(204, h.send("PUT", "zones/"+other+"/volume", map[string]any{"volume": 20}))
	h.want(204, h.send("PUT", "zones/volume", map[string]any{"zoneIds": both, "volume": 60}))
	if a, b := h.zone(main).Volume, h.zone(other).Volume; a < 59 || a > 61 || b < 29 || b > 31 {
		t.Errorf("the volumes are %d and %d, want 60 and 30", a, b)
	}
	h.want(422, h.send("PUT", "zones/volume", map[string]any{"zoneIds": both, "volume": 101}))
	h.want(422, h.send("PUT", "zones/volume", map[string]any{"zoneIds": []string{}, "volume": 10}))

	h.want(204, h.send("PUT", "zones/mute", map[string]any{"zoneIds": both, "muted": true}))
	h.want(204, h.send("PUT", "zones/"+other+"/mute", map[string]any{"muted": false}))
	if !h.zone(main).Muted || h.zone(other).Muted {
		t.Error("mute went to the wrong zones")
	}

	h.want(204, h.send("PUT", "zones/sleep", map[string]any{"zoneIds": both, "minutes": 45}))
	h.want(204, h.send("PUT", "zones/"+other+"/sleep", map[string]any{"minutes": 0}))
	if at := h.zone(main).SleepAt; at == nil || time.Until(*at) > 45*time.Minute || time.Until(*at) < 40*time.Minute {
		t.Errorf("the sleep timer ends at %v", at)
	}
	if h.zone(other).SleepAt != nil {
		t.Error("the sleep timer didn't end")
	}
	h.want(422, h.send("PUT", "zones/sleep", map[string]any{"zoneIds": both, "minutes": 721}))
	if h.zone(main).SleepAfterSong {
		t.Error("the timer waits for a song without being asked")
	}
	h.want(204, h.send("PUT", "zones/sleep", map[string]any{"zoneIds": both, "minutes": 45, "finishSong": true}))
	h.want(204, h.send("PUT", "zones/"+other+"/sleep", map[string]any{"minutes": 45}))
	if !h.zone(main).SleepAfterSong || h.zone(other).SleepAfterSong {
		t.Error("the wrong timers wait for a song")
	}

	h.act("PUT", "zones/"+zone2+"/power", map[string]any{"on": true})
	h.act("PUT", "zones/"+main+"/power", map[string]any{"on": false})
	if on(h.a) != "zone2" {
		t.Errorf("on: %s", on(h.a))
	}
	h.act("POST", "zones/all-off", nil)
	if on(h.a)+on(h.b) != "" {
		t.Errorf("still on: %s, %s", on(h.a), on(h.b))
	}
	h.want(404, h.send("PUT", "zones/nope.main/power", map[string]any{"on": true}))
}

func TestInputs(t *testing.T) {
	h := newHouseHarness(t)
	main, zone2, other := h.a.DeviceID()+".main", h.a.DeviceID()+".zone2", h.b.DeviceID()+".main"

	h.act("PUT", "zones/"+main+"/input", map[string]any{"input": "hdmi1"})
	if got := h.a.State().Zone("main").Hears; got != "input:hdmi1" {
		t.Errorf("main hears %q", got)
	}
	h.wantProblem("Choose music to play instead.", h.send("PUT", "zones/"+main+"/input", map[string]any{"input": "server"}))
	h.wantProblem("Choose another source.", h.send("PUT", "zones/"+main+"/input", map[string]any{"input": "mc_link"}))
	h.wantProblem("The selected zones can't play this. Choose another source.",
		h.send("PUT", "zones/"+main+"/input", map[string]any{"input": "nope"}))

	// Zone 2 plays something that Main's choice would replace.
	h.act("PUT", "zones/"+zone2+"/input", map[string]any{"input": "net_radio"})
	choice := map[string]any{"input": "spotify"}
	conflict := decode[model.Conflict](t, h.want(409, h.send("PUT", "zones/"+main+"/input", choice)))
	if conflict.Kind != model.ConflictShared || len(conflict.Options) != 2 {
		t.Fatalf("conflict = %+v", conflict)
	}
	if got := h.zone(main).Input; got != "hdmi1" {
		t.Errorf("the conflict changed the input to %s", got)
	}
	choice["resolve"] = house.ResolveAuto
	h.wantProblem("Choose one of the options in the conflict.", h.send("PUT", "zones/"+main+"/input", choice))
	choice["resolve"] = conflict.Options[0].ID
	h.act("PUT", "zones/"+main+"/input", choice)
	if a, b := h.zone(main).Input, h.zone(zone2).Input; a != "spotify" || b != "spotify" {
		t.Errorf("main is on %s, zone 2 on %s", a, b)
	}

	// Another receiver joins, which links the two.
	h.act("PUT", "zones/input", map[string]any{"zoneIds": []string{main, zone2, other}, "input": "net_radio", "receiverId": h.a.DeviceID()})
	if link := h.b.State().Link; !link.Working {
		t.Errorf("not linked: %+v", link)
	}
	h.act("POST", "zones/stop", map[string]any{"zoneIds": []string{other}})
	if link := h.b.State().Link; link.Group != "" {
		t.Errorf("still linked: %+v", link)
	}
}

func TestCoverOfAReceiver(t *testing.T) {
	h := newHouseHarness(t)
	h.want(404, h.send("GET", "receivers/"+h.a.DeviceID()+"/art", nil))
	h.a.PlayByOtherApp("main", "spotify", "Paper Moons", time.Hour)
	address := ""
	for deadline := time.Now().Add(20 * time.Second); address == ""; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the music never got a cover")
		}
		for _, source := range h.house.Sources() {
			address = SourceArtURL(source)
		}
	}
	w := h.want(200, h.do("GET", address, ""))
	if w.Header().Get("Content-Type") != "image/png" || !strings.Contains(w.Header().Get("Cache-Control"), "immutable") || w.Body.Len() == 0 {
		t.Errorf("%d bytes with %v", w.Body.Len(), w.Header())
	}
	w = h.want(200, h.do("GET", address+"9", ""))
	if got := w.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("an address of another cover can be cached: %q", got)
	}
	h.want(404, h.send("GET", "receivers/nope/art", nil))
}

func TestGroups(t *testing.T) {
	h := newHouseHarness(t)
	main, zone2, other := h.a.DeviceID()+".main", h.a.DeviceID()+".zone2", h.b.DeviceID()+".main"
	list := func() []model.Group {
		return decode[groupList](t, h.want(200, h.send("GET", "groups", nil))).Items
	}
	if got := h.send("GET", "groups", nil).Body.String(); strings.TrimSpace(got) != `{"items":[]}` {
		t.Errorf("without groups: %s", got)
	}
	input := map[string]any{"name": " Downstairs ", "icon": "Party", "zoneIds": []string{main, other}}
	group := decode[model.Group](t, h.want(201, h.send("POST", "groups", input)))
	if group.ID == "" || group.Name != "Downstairs" || group.Icon != "Party" || len(group.ZoneIDs) != 2 {
		t.Fatalf("group = %+v", group)
	}

	changed := maps.Clone(input)
	for _, tt := range []struct {
		field string
		value any
		want  string
	}{
		{"zoneIds", []string{h.a.DeviceID() + ".zone4"}, h.zone(h.a.DeviceID()+".zone4").Name + " can't play music. Choose another zone."},
		{"zoneIds", []string{main, "nope.main"}, "A zone in this group was deleted. Reload the page."},
		{"name", "  ", "Enter a group name."},
		{"icon", "Rocket", "validation failed"},
		{"zoneIds", []string{}, "validation failed"},
	} {
		changed[tt.field] = tt.value
		h.wantProblem(tt.want, h.send("POST", "groups", changed))
		h.wantProblem(tt.want, h.send("PUT", "groups/"+group.ID, changed))
		changed[tt.field] = input[tt.field]
	}

	changed["zoneIds"], changed["name"] = []string{zone2}, "Desk"
	h.want(200, h.send("PUT", "groups/"+group.ID, changed))
	if got := list(); len(got) != 1 || got[0].Name != "Desk" || !slices.Equal(got[0].ZoneIDs, []string{zone2}) {
		t.Errorf("groups = %+v", got)
	}
	h.want(404, h.send("PUT", "groups/nope", changed))

	// A zone that its receiver doesn't report anymore can stay, but not come anew.
	hidden := h.a.DeviceID() + ".zone9"
	err := h.store.SaveReport(t.Context(), store.ReceiverReport{ID: h.a.DeviceID(), Host: h.a.Addr(), Zones: []store.ZoneReport{{Key: "zone9"}}})
	if err != nil {
		t.Fatal(err)
	}
	changed["zoneIds"] = []string{zone2, hidden}
	h.want(422, h.send("PUT", "groups/"+group.ID, changed))
	if _, err := h.store.UpdateGroup(t.Context(), model.Group{ID: group.ID, Name: "Desk", ZoneIDs: []string{hidden}}); err != nil {
		t.Fatal(err)
	}
	h.want(200, h.send("PUT", "groups/"+group.ID, changed))
	h.want(422, h.send("POST", "groups", changed))

	// Removing the receiver takes the group along.
	h.want(204, h.send("DELETE", "receivers/"+h.a.DeviceID(), nil))
	if got := list(); len(got) != 0 {
		t.Errorf("groups without zones: %+v", got)
	}
	h.want(404, h.send("DELETE", "groups/"+group.ID, nil))
	changed["zoneIds"] = []string{other}
	group = decode[model.Group](t, h.want(201, h.send("POST", "groups", changed)))
	h.want(204, h.send("DELETE", "groups/"+group.ID, nil))
}

func TestOutcomes(t *testing.T) {
	for name, tt := range map[string]struct {
		result *player.Outcome
		err    error
		want   string
	}{
		"nothing to say": {result: &player.Outcome{}, want: `{"failed":[],"late":[]}`},
		"problems": {
			result: &player.Outcome{
				StreamID: "s", UndoID: "u",
				Failed: []house.ZoneProblem{{ZoneID: "a.main", Text: "Kitchen couldn't join."}},
				Late:   []string{"b.main"},
			},
			want: `{"streamId":"s","undoId":"u","failed":[{"zoneId":"a.main","text":"Kitchen couldn't join."}],"late":["b.main"]}`,
		},
		"superseded": {err: fmt.Errorf("turn off: %w", player.ErrSuperseded), want: `{"failed":[],"late":[],"superseded":true}`},
	} {
		out, err := outcome(tt.result, tt.err)
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := json.Marshal(out.Body); string(got) != tt.want {
			t.Errorf("%s: %s", name, got)
		}
	}
}
