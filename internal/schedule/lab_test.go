package schedule

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/house"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/player"
	"github.com/ethanpil/yamusi/internal/store"
)

// lab is a small house with a clock that only tests move.
//
// Receiver a has main and zone2, which follows it. b and c have main only, and tv is an HDMI-only zone of c.
type lab struct {
	*Service
	t    *testing.T
	db   *store.Store
	path string
	loc  *time.Location

	mu      sync.Mutex
	at      time.Time
	zones   map[string]*model.Zone
	offline map[string]bool
	// streams has what plays, and all of it also what ended.
	streams, all map[string]*music
	last         int
	notices      []string
	log          []string
	// refuse is what Play and Stop return, and late are zones that join later.
	refuse error
	late   []string
	// slow means that zones have no source for a moment after Play.
	slow bool
	// stays is an item that only plays in zones of receiver a.
	stays string
	// announcing are zones with an announcement, chosen is when people chose something for zones, and reserved counts the
	// starts that keep new announcements waiting.
	announcing []string
	chosen     map[string]time.Time
	reserved   int
	// queue lets announcements wait until it is closed.
	queue  chan struct{}
	scenes map[string]*labScene
}

type music struct {
	kind   string
	repeat string
	end    chan struct{}
	err    error
}

type labScene struct {
	item  *model.PlayItem
	zones []string
}

const (
	aMain, aZone2, bMain, cMain, cTV = "a.main", "a.zone2", "b.main", "c.main", "c.tv"
	station                          = "station-1"
)

func newLab(t *testing.T, zone, now string) *lab {
	t.Helper()
	l := &lab{
		t: t, path: filepath.Join(t.TempDir(), "yamusi.db"), loc: location(t, zone), zones: map[string]*model.Zone{},
		offline: map[string]bool{}, streams: map[string]*music{}, all: map[string]*music{}, scenes: map[string]*labScene{}, chosen: map[string]time.Time{},
	}
	l.at = l.clock(now)
	for _, id := range []string{aMain, aZone2, bMain, cMain, cTV} {
		receiver, _, _ := strings.Cut(id, ".")
		l.zones[id] = &model.Zone{
			ID: id, ReceiverID: receiver, Name: "Zone " + id, Music: id != cTV, FollowsMain: id == aZone2, Volume: 30, MaxVolume: 80,
			Features: []string{model.FeatureVolume}, Input: "server",
		}
	}
	db, err := store.Open(t.Context(), l.path)
	if err != nil {
		t.Fatal(err)
	}
	l.db = db
	l.restart()
	t.Cleanup(func() {
		l.stop()
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	return l
}

// stop ends the service like the end of the program does.
func (l *lab) stop() {
	l.end()
	l.jobs.Wait()
	l.watchers.Wait()
}

func (l *lab) restart() {
	l.t.Helper()
	if l.Service != nil {
		l.stop()
	}
	s, err := New(l.t.Context(), Options{
		Store: l.db, Player: l, House: l, Scenes: labScenes{l}, Announcements: l, State: l.state, Log: slog.New(slog.DiscardHandler), Location: l.loc,
	})
	if err != nil {
		l.t.Fatal(err)
	}
	s.now = l.time
	l.Service = s
}

func (l *lab) clock(text string) time.Time {
	l.t.Helper()
	at, err := time.ParseInLocation("2006-01-02 15:04", text, l.loc)
	if err != nil {
		l.t.Fatal(err)
	}
	return at
}

func (l *lab) time() time.Time {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.at
}

// look moves the clock and lets the service look at it until nothing is left to do.
func (l *lab) look(at time.Time) {
	l.t.Helper()
	l.mu.Lock()
	l.at = at
	l.mu.Unlock()
	for range 4 {
		l.tick(l.t.Context())
		l.jobs.Wait()
	}
}

func (l *lab) lookAt(text string) {
	l.t.Helper()
	l.look(l.clock(text))
}

// pass lets time go by in steps.
func (l *lab) pass(d, step time.Duration) {
	l.t.Helper()
	for until := l.time().Add(d); l.time().Before(until); {
		l.look(earlier(l.time().Add(step), until))
	}
}

func (l *lab) change(f func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	f()
}

func (l *lab) state(context.Context) (model.State, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	receivers := map[string]*model.Receiver{}
	for _, id := range slices.Sorted(maps.Keys(l.zones)) {
		z := *l.zones[id]
		r := receivers[z.ReceiverID]
		if r == nil {
			r = &model.Receiver{ID: z.ReceiverID, Online: !l.offline[z.ReceiverID]}
			receivers[z.ReceiverID] = r
		}
		if !z.Power {
			z.StreamID = ""
		}
		r.Zones = append(r.Zones, z)
	}
	var state model.State
	for _, r := range receivers {
		state.Receivers = append(state.Receivers, *r)
	}
	for id, m := range l.streams {
		state.Streams = append(state.Streams, model.Stream{ID: id, Now: model.NowPlaying{Kind: m.kind}})
	}
	return state, nil
}

func (l *lab) logf(format string, args ...any) { l.log = append(l.log, fmt.Sprintf(format, args...)) }

func (l *lab) Play(_ context.Context, req player.PlayRequest) (*player.Outcome, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.refuse != nil {
		return nil, l.refuse
	}
	l.logf("play %s in %s", req.Item.ID, strings.Join(req.ZoneIDs, " "))
	out := &player.Outcome{}
	id := req.Item.ID
	if req.Item.Kind == kindInput {
		out.SourceID = id
	} else {
		l.last++
		id = fmt.Sprintf("stream%d", l.last)
		out.StreamID = id
	}
	l.streams[id] = &music{kind: req.Item.Kind, end: make(chan struct{})}
	l.all[id] = l.streams[id]
	for _, zone := range req.ZoneIDs {
		z := l.zones[zone]
		if l.offline[z.ReceiverID] {
			out.Failed = append(out.Failed, house.ZoneProblem{ZoneID: zone, Text: z.Name + " doesn't answer."})
			continue
		}
		if slices.Contains(l.late, zone) {
			out.Late = append(out.Late, zone)
			continue
		}
		z.Power, z.StreamID = true, id
		if l.slow {
			z.StreamID = ""
		}
		if v, ok := req.Volumes[zone]; ok {
			z.Volume = v
		}
	}
	if len(out.Failed) == len(req.ZoneIDs) {
		return nil, fmt.Errorf("%w: these zones don't work now. Check their power and network", store.ErrInvalid)
	}
	return out, nil
}

func (l *lab) Stop(_ context.Context, req player.StopRequest) (*player.Outcome, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.refuse != nil {
		return nil, l.refuse
	}
	l.logf("stop %s off=%v", strings.Join(req.ZoneIDs, " "), req.Off)
	for _, zone := range req.ZoneIDs {
		l.zones[zone].StreamID = ""
		l.zones[zone].Power = l.zones[zone].Power && !req.Off
	}
	return &player.Outcome{}, nil
}

func (l *lab) SetRepeat(e player.Edit, mode string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.streams[e.StreamID].repeat = mode
	return nil
}

func (l *lab) Wait(ctx context.Context, id string) error {
	l.mu.Lock()
	m := l.all[id]
	l.mu.Unlock()
	select {
	case <-ctx.Done():
		return context.Cause(ctx)
	case <-m.end:
		return m.err
	}
}

func (l *lab) Reserve(zones []string, since time.Time) (chosen []string, free func(), ok bool) {
	l.mu.Lock()
	announcing := l.announcing
	l.mu.Unlock()
	if share(l.players(zones), l.players(announcing)) {
		return nil, nil, false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for id, at := range l.chosen {
		if at.After(since) {
			chosen = append(chosen, id)
		}
	}
	l.reserved++
	return chosen, func() { l.change(func() { l.reserved-- }) }, true
}

// choose plays something for a person.
func (l *lab) choose(zone string) {
	l.t.Helper()
	if _, err := l.Play(l.t.Context(), player.PlayRequest{ZoneIDs: []string{zone}, Item: model.PlayItem{Kind: "album", ID: "jazz"}}); err != nil {
		l.t.Fatal(err)
	}
	l.change(func() { l.chosen[zone] = l.at })
}

// announceAtSeven lets an announcement play at 7:00 on the first day until over is called, and looks at the clock. The
// announcement has turned on b.main, and is louder.
func (l *lab) announceAtSeven() (over func()) {
	l.t.Helper()
	quiet := 0
	l.change(func() {
		l.announcing, quiet = []string{bMain}, l.zones[bMain].Volume
		l.zones[bMain].Power, l.zones[bMain].Volume, l.zones[bMain].StreamID = true, 70, "clip"
		l.streams["clip"] = &music{kind: kindAnnouncement, end: make(chan struct{})}
	})
	l.lookAt("2026-03-02 07:00")
	return func() {
		l.t.Helper()
		l.change(func() {
			l.announcing = nil
			if l.zones[bMain].StreamID == "clip" {
				l.zones[bMain].Power, l.zones[bMain].StreamID = false, ""
			}
			l.zones[bMain].Volume = quiet
			delete(l.streams, "clip")
		})
		l.look(l.time())
	}
}

// ends ends music, by itself if err is nil.
func (l *lab) ends(id string, err error) {
	l.t.Helper()
	l.change(func() {
		m := l.streams[id]
		m.err = err
		close(m.end)
		delete(l.streams, id)
		for _, z := range l.zones {
			if z.StreamID == id {
				z.StreamID = ""
			}
		}
	})
	l.watchers.Wait()
}

func (l *lab) Name(_ context.Context, item model.PlayItem) (string, error) {
	return "Name of " + item.ID, nil
}

func (l *lab) CheckZones(_ context.Context, item model.PlayItem, name string, zones []string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if item.ID == l.stays && slices.ContainsFunc(zones, func(id string) bool { return !strings.HasPrefix(id, "a.") }) {
		return invalid("%s only plays on a. Choose other zones", name)
	}
	return nil
}

func (l *lab) Notify(_, text string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.notices = append(l.notices, text)
}

func (l *lab) Zone(id string) (model.Zone, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if z := l.zones[id]; z != nil {
		return *z, nil
	}
	return model.Zone{}, store.ErrNotFound
}

func (l *lab) SetVolume(_ context.Context, id string, percent int) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.zones[id].Volume = percent / 2 * 2 // Like a receiver with rough steps.
	return nil
}

func (l *lab) SetMute(_ context.Context, ids []string, on bool) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, id := range ids {
		l.zones[id].Muted = on
	}
	return nil
}

func (l *lab) Announce(_ context.Context, id string, zones []string, _ string) (*player.Outcome, error) {
	l.mu.Lock()
	l.logf("announce %s in %s", id, strings.Join(zones, " "))
	queue := l.queue
	l.mu.Unlock()
	if queue != nil {
		<-queue
	}
	return &player.Outcome{}, nil
}

type labScenes struct{ *lab }

func (l labScenes) find(id string) (*labScene, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if s := l.scenes[id]; s != nil {
		return s, nil
	}
	return nil, store.ErrNotFound
}

func (l labScenes) Run(ctx context.Context, id, resolve string, without ...string) (*player.Outcome, error) {
	s, err := l.find(id)
	if err != nil {
		return nil, err
	}
	if s.item == nil {
		l.change(func() { l.logf("scene %s", id) })
		return &player.Outcome{}, nil
	}
	zones := slices.DeleteFunc(slices.Clone(s.zones), func(id string) bool { return slices.Contains(without, id) })
	return l.Play(ctx, player.PlayRequest{ZoneIDs: zones, Item: *s.item, Resolve: resolve})
}

func (l labScenes) Zones(_ context.Context, id string) ([]string, error) {
	s, err := l.find(id)
	if err != nil {
		return nil, err
	}
	return s.zones, nil
}

func (l labScenes) Content(_ context.Context, id string) (*model.PlayItem, error) {
	s, err := l.find(id)
	if err != nil {
		return nil, err
	}
	return s.item, nil
}

// add saves a schedule. The default is a found station every day at 7:00 until 8:00 in b.main.
func (l *lab) add(name string, change func(*model.SchedulePlan)) model.Schedule {
	l.t.Helper()
	one, err := l.Create(l.t.Context(), radioPlan(name, change))
	if err != nil {
		l.t.Fatalf("save %s: %v", name, err)
	}
	return one
}

func radioPlan(name string, change func(*model.SchedulePlan)) model.SchedulePlan {
	p := model.SchedulePlan{
		Name: name, Enabled: true, Weekdays: slices.Clone(weekdays), Start: "07:00", End: "08:00",
		Item: &model.PlayItem{Kind: "station", ID: foundStation + "1"}, ZoneIDs: []string{bMain},
	}
	if change != nil {
		change(&p)
	}
	return p
}

// wantLog compares everything that happened since the last time. Schedules that don't share a player start in any order.
func (l *lab) wantLog(want ...string) {
	l.t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	if scenes := func(text string) bool { return strings.HasPrefix(text, "scene ") }; slices.ContainsFunc(want, scenes) {
		slices.Sort(l.log)
		slices.Sort(want)
	}
	if !slices.Equal(l.log, want) {
		l.t.Errorf("got  %q\nwant %q", l.log, want)
	}
	l.log = nil
}

func (l *lab) wantNotices(want ...string) {
	l.t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	if !slices.Equal(l.notices, want) {
		l.t.Errorf("got notices  %q\nwant         %q", l.notices, want)
	}
	l.notices = nil
}

func (l *lab) wantRuns(n int) {
	l.t.Helper()
	runs, err := l.db.ScheduleRuns(l.t.Context())
	l.Service.mu.Lock()
	defer l.Service.mu.Unlock()
	if err != nil || len(l.runs) != n || len(runs) != n {
		l.t.Errorf("%d runs, %d saved, and %v. Want %d", len(l.runs), len(runs), err, n)
	}
}

func (l *lab) wantZone(id string, power bool, volume int) {
	l.t.Helper()
	z, _ := l.Zone(id)
	if z.Power != power || z.Volume != volume {
		l.t.Errorf("%s: power %v, volume %d. Want %v and %d", id, z.Power, z.Volume, power, volume)
	}
}

func wantInvalid(t *testing.T, err error, text string) {
	t.Helper()
	if !errors.Is(err, store.ErrInvalid) || !strings.Contains(cmp.Or(err, errors.New("")).Error(), text) {
		t.Errorf("got %v, want %q", err, text)
	}
}

// scene saves a scene for one zone.
func (l *lab) scene(name string, item *model.PlayItem, zone string) string {
	l.t.Helper()
	receiver, key, _ := strings.Cut(zone, ".")
	err := l.db.SaveReport(l.t.Context(), store.ReceiverReport{
		ID: receiver, Model: "RX-A6A", Host: "192.0.2.5", Firmware: "1.0", Features: `{"zone":[]}`, Zones: []store.ZoneReport{{Key: key, Name: key}},
	})
	if err != nil {
		l.t.Fatal(err)
	}
	volume := 20
	scene, err := l.db.CreateScene(l.t.Context(), model.Scene{
		Name: name, Icon: model.IconReceiver, Item: item, ItemName: "Item", Zones: []model.SceneZone{{ZoneID: zone, Volume: &volume}},
	})
	if err != nil {
		l.t.Fatal(err)
	}
	l.scenes[scene.ID] = &labScene{item, []string{zone}}
	return scene.ID
}

// sceneOnly makes a plan play a scene.
func sceneOnly(id string) func(*model.SchedulePlan) {
	return func(p *model.SchedulePlan) { p.SceneID, p.Item, p.ZoneIDs = id, nil, nil }
}
