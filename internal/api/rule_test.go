package api

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"math/rand/v2"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/announce"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/sim"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
	"github.com/ethanpil/yamusi/internal/store"
)

// TestTheRuleOverHTTP does random things through the API and with remote controls. After each, it asks the simulated
// receivers, and not yamusi, what the zones do. No zone may change that nobody selected, not even for a moment.
//
// The usual seeds are ones that found bugs. YAMUSI_RULE_SEEDS=100-150 tries others, and YAMUSI_RULE_LOG names a file for
// the server's log of a failure.
func TestTheRuleOverHTTP(t *testing.T) {
	testTheRule(t, usualDeeds, []int{335, 451, 590}, 9) // Each bug showed up in one of these steps.
}

// TestTheRuleForEverythingElse is the same with the tuner, presets, stations, playlists, and sound settings.
func TestTheRuleForEverythingElse(t *testing.T) {
	testTheRule(t, moreDeeds, []int{1005, 1009, 1010}, 20) // They notice if the questions for the tuner or presets are left out.
}

// TestTheRuleForScenes is the same with scenes that play, turn off zones, and set volumes in one step.
func TestTheRuleForScenes(t *testing.T) {
	testTheRule(t, sceneDeeds, []int{2001, 2002, 2003}, 20)
}

// TestTheRuleForAnnouncements is the same with announcements, which also put everything back, and schedules.
func TestTheRuleForAnnouncements(t *testing.T) {
	testTheRule(t, announceDeeds, []int{3001, 3037, 3043}, 20)
}

// TestTheRuleForMoves is the same with music that moves to other zones half of the time.
func TestTheRuleForMoves(t *testing.T) {
	testTheRule(t, moveDeeds, []int{4001, 4002, 4003}, 20)
}

// What a ruleVisit tries.
const (
	usualDeeds = iota
	moreDeeds
	sceneDeeds
	announceDeeds
	moveDeeds
)

func testTheRule(t *testing.T, deeds int, seeds []int, steps int) {
	if testing.Short() {
		seeds = seeds[:1]
	}
	if text := os.Getenv("YAMUSI_RULE_SEEDS"); text != "" {
		from, to, _ := strings.Cut(text, "-")
		first, _ := strconv.Atoi(from)
		last, err := strconv.Atoi(cmp.Or(to, from))
		if err != nil || last < first {
			t.Fatalf("YAMUSI_RULE_SEEDS=%q, want a number or a range such as 100-150", text) // Or nothing runs, and it passes.
		}
		seeds, steps = nil, 20
		for seed := first; seed <= last; seed++ {
			seeds = append(seeds, seed)
		}
	}
	for _, seed := range seeds {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			v := newRuleVisit(t, seed)
			v.more, v.scenes, v.moves = deeds != usualDeeds, deeds == sceneDeeds, deeds == moveDeeds
			if deeds == announceDeeds {
				v.prepareAnnouncements()
			}
			for v.step = range steps {
				v.act()
				if t.Failed() {
					for _, line := range v.history {
						t.Log(line)
					}
					if file := os.Getenv("YAMUSI_RULE_LOG"); file != "" {
						_ = os.WriteFile(file, []byte(v.logs.String()), 0o600)
					}
					return
				}
			}
			v.wantLimits()
			for id, r := range v.sims {
				if n := r.State().MaxParallel; n > 1 {
					t.Errorf("%s got %d requests at once", id, n)
				}
			}
		})
	}
}

// ruleVisit is somebody who tries everything.
type ruleVisit struct {
	*houseHarness
	random *rand.Rand
	// more adds what receivers bring themselves, stations, and playlists.
	more bool
	// scenes runs scenes half of the time.
	scenes bool
	// moves does the same with music that moves.
	moves bool
	// announcement is the ID of one, or "" if there is none. undisturbed are the zones that must not hear it.
	announcement string
	undisturbed  map[string]bool
	// waiting are volumes from before an announcement of zones that were turned off during it. They come back with the zone.
	waiting map[string]int
	// unskippable are the zones that the last scene changes even if an answer says to skip them: those that it turns off, or
	// all if it plays nothing. Skipping only leaves zones out of the music.
	unskippable []string
	sims        map[string]*sim.Receiver
	zoneID      []string
	album       string
	// playlist has the songs of the album.
	playlist string
	songs    []string
	step     int
	// away is the receiver that is unplugged, or "".
	away string
	// missed are the zones that lost their music when a receiver was unplugged, and those that were late. They may join
	// by themselves.
	missed map[string]bool
	// answers are options from all questions so far. Clients can send old ones.
	answers []string
	undos   []undoable
	// limits are the highest volumes that receivers may be sent.
	limits  map[string]int
	history []string
}

type undoable struct {
	id    string
	zones []string
}

func newRuleVisit(t *testing.T, seed int) *ruleVisit {
	v := &ruleVisit{houseHarness: newEmptyHouse(t, 20), random: rand.New(rand.NewPCG(uint64(seed), 11)), sims: map[string]*sim.Receiver{}, limits: map[string]int{}, missed: map[string]bool{}}
	models := []string{sim.RXA6A, sim.RXS602, sim.RXS602, sim.RXA6A}
	for i := range 2 + v.random.IntN(3) {
		r, err := sim.New(sim.Options{
			// Linked receivers need different addresses, also between tests that run at the same time.
			Fixture: models[i], DeviceID: fmt.Sprintf("00a0de0000%02x", i+1), Addr: fmt.Sprintf("127.7.%d.%d:0", seed%250, i+1),
			PowerOnDelay: time.Duration(v.random.IntN(30)) * time.Millisecond, BuildDelay: time.Duration(v.random.IntN(60)) * time.Millisecond,
			Quirks: sim.Quirks{
				DropEvents: v.random.IntN(3) == 0, UnlinkOnInputChange: v.random.IntN(2) == 0, IgnorePlay: v.random.IntN(2),
				FailLinks: v.random.IntN(2), HideLeader: v.random.IntN(3), RefusePause: v.random.IntN(2) == 0,
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(r.Close)
		v.want(201, v.send("POST", "receivers", map[string]any{"host": r.Addr()}))
		v.sims[r.DeviceID()] = r
		for _, z := range r.State().Zones {
			id := r.DeviceID() + "." + z.ID
			v.zoneID = append(v.zoneID, id)
			if v.random.IntN(3) == 0 {
				v.want(200, v.send("PATCH", "zones/"+id, map[string]any{"maxVolume": 40}))
				v.limits[id] = z.MaxVolume*40/100 + 1
			}
		}
	}
	v.album, v.songs = v.houseHarness.album("One", "Two", "Three", "Four", "Five", "Six")
	playlist, err := v.store.CreatePlaylist(t.Context(), "Evening", v.songs)
	if err != nil {
		t.Fatal(err)
	}
	v.playlist = playlist
	return v
}

// zoneFact is what somebody in a zone notices.
type zoneFact struct {
	on, mute bool
	volume   int
	hears    string
	input    string
	// sound are the sound settings.
	sound string
	// party is true for Main while its receiver is in party mode.
	party bool
}

func (v *ruleVisit) facts() map[string]zoneFact {
	facts := map[string]zoneFact{}
	for id, r := range v.sims {
		state := r.State()
		for _, z := range state.Zones {
			hears := z.Hears
			if strings.HasPrefix(hears, "http") { // Each start has an address of its own.
				hears = "song " + strings.Split(hears, "/")[3]
			}
			if v.more && z.Station != "" {
				hears += " " + z.Station
			}
			facts[id+"."+z.ID] = zoneFact{on: z.On, mute: z.Mute, volume: z.Volume, hears: hears, input: z.Input, sound: fmt.Sprint(z.Settings), party: state.PartyMode && z.ID == yxc.ZoneMain}
		}
	}
	return facts
}

// settle waits until nothing changes anymore, and yamusi knows what the receivers do.
func (v *ruleVisit) settle() map[string]zoneFact {
	v.t.Helper()
	var last map[string]zoneFact
	since, why := time.Now(), ""
	for begin := time.Now(); time.Since(begin) < 40*time.Second; time.Sleep(10 * time.Millisecond) {
		now := v.facts()
		why = v.differs(now)
		if last == nil || why != "" || !sameFacts(last, now) {
			last, since = now, time.Now()
		}
		if time.Since(since) > 400*time.Millisecond {
			return now
		}
	}
	v.t.Errorf("%d: no rest: %s, %+v", v.step, why, v.state().Streams)
	return last
}

func sameFacts(a, b map[string]zoneFact) bool {
	for id := range a {
		if a[id] != b[id] {
			return false
		}
	}
	return true
}

// wake waits for zones that are about to turn on.
func (v *ruleVisit) wake() {
	wakes := func(z sim.ZoneState) bool { return z.Waking }
	for _, r := range v.sims {
		for begin := time.Now(); slices.ContainsFunc(r.State().Zones, wakes) && time.Since(begin) < 10*time.Second; {
			time.Sleep(time.Millisecond)
		}
	}
}

func (v *ruleVisit) differs(facts map[string]zoneFact) string {
	_, free, ok := v.player.Reserve(v.zoneID, time.Now())
	if !ok {
		return "zones aren't back from an announcement" // Its stream ends before that.
	}
	free()
	state := v.state()
	for _, r := range state.Receivers {
		if r.Online == (r.ID == v.away) {
			return "yamusi doesn't know that " + r.ID + " came or went"
		}
		if !r.Online {
			continue
		}
		for _, z := range r.Zones {
			if f := facts[z.ID]; f.on != z.Power || f.input != z.Input || f.mute != z.Muted {
				return fmt.Sprintf("yamusi thinks of %s: on %v, %s, but it is %+v", z.ID, z.Power, z.Input, f)
			}
		}
	}
	for _, s := range state.Streams {
		if s.Now.Kind == announce.Kind {
			return "an announcement plays"
		}
		if v.away != "" && s.Error != "" {
			continue // It waits for the receiver that is unplugged.
		}
		if s.State == model.StateLoading {
			return "stream " + s.ID + " is loading"
		}
		for _, id := range s.ZoneIDs {
			if playing := s.Now.TrackID + s.Now.StationID; s.Owned && s.State == model.StatePlaying && facts[id].hears != "song "+playing {
				return fmt.Sprintf("%s should hear %s, but hears %s", id, playing, facts[id].hears)
			}
			if v.more && s.Tuner != nil && facts[id].hears != fmt.Sprintf("input:tuner %s %d", s.Tuner.Band, s.Tuner.Frequency) {
				return fmt.Sprintf("yamusi thinks that %s hears %+v, but it hears %s", id, *s.Tuner, facts[id].hears)
			}
		}
	}
	return ""
}

func (v *ruleVisit) some(chance int) []string {
	var zones []string
	for _, id := range v.zoneID {
		if v.random.IntN(chance) == 0 {
			zones = append(zones, id)
		}
	}
	if len(zones) == 0 {
		zones = append(zones, v.zoneID[v.random.IntN(len(v.zoneID))])
	}
	return zones
}

// deed is one request. zones are the ones it may change.
type deed struct {
	method, path string
	content      map[string]any
	zones        []string
}

func (v *ruleVisit) deed() deed {
	zones := v.some(4)
	state := v.state()
	song := v.songs[v.random.IntN(len(v.songs))]
	if v.scenes && v.random.IntN(2) == 0 {
		return v.scene(zones)
	}
	if v.moves && len(state.Streams) > 0 && v.random.IntN(2) == 0 {
		return v.move(state.Streams[v.random.IntN(len(state.Streams))], zones)
	}
	if v.announcement != "" && v.random.IntN(3) == 0 {
		return v.announce(zones)
	}
	if v.announcement != "" && v.random.IntN(6) == 0 {
		return v.schedule(zones)
	}
	if v.more && v.random.IntN(2) == 0 {
		if len(state.Streams) > 0 && v.random.IntN(2) == 0 { // Then, others that aren't selected often hear the same.
			hear := state.Streams[v.random.IntN(len(state.Streams))].ZoneIDs
			zones = hear[v.random.IntN(len(hear)):]
		}
		return v.otherDeed(zones)
	}
	play := deed{"POST", "play", map[string]any{"zoneIds": zones, "item": map[string]any{"kind": "album", "id": v.album, "startTrackId": song}}, zones}
	switch n := v.random.IntN(20); {
	case n < 6:
		return play
	case n == 6:
		play.content["mode"] = []string{"next", "end"}[v.random.IntN(2)]
		return play
	case n < 9 && len(state.Streams) > 0:
		s := state.Streams[v.random.IntN(len(state.Streams))]
		return deed{"POST", "streams/" + s.ID + "/zones", map[string]any{"zoneIds": zones}, zones}
	case n < 11:
		input := []string{"hdmi1", "av3", "tuner", "spotify", "net_radio", "aux"}[v.random.IntN(6)]
		return deed{"PUT", "zones/input", map[string]any{"zoneIds": zones, "input": input}, zones}
	case n < 13:
		return deed{"POST", "zones/stop", map[string]any{"zoneIds": zones}, zones}
	case n < 15:
		return deed{"PUT", "zones/power", map[string]any{"zoneIds": zones, "on": v.random.IntN(2) == 0}, zones}
	case n < 17:
		commands := []string{"pause", "resume", "next", "previous", "seek"}
		return deed{"POST", "control", map[string]any{"zoneIds": zones, "command": commands[v.random.IntN(5)], "position": 20}, zones}
	case n == 17 && len(v.undos) > 0:
		u := v.undos[len(v.undos)-1]
		v.undos = v.undos[:len(v.undos)-1]
		return deed{"POST", "undo/" + u.id, nil, u.zones}
	case n == 18 && len(state.Resumable) > 0:
		r := state.Resumable[v.random.IntN(len(state.Resumable))]
		content := map[string]any{}
		if v.random.IntN(2) == 0 {
			content["zoneIds"] = zones
			return deed{"POST", "resumable/" + r.ID + "/resume", content, zones}
		}
		return deed{"POST", "resumable/" + r.ID + "/resume", content, r.ZoneIDs}
	default:
		if v.random.IntN(2) == 0 {
			return deed{"PUT", "zones/mute", map[string]any{"zoneIds": zones, "muted": v.random.IntN(2) == 0}, zones}
		}
		return deed{"PUT", "zones/volume", map[string]any{"zoneIds": zones, "volume": v.random.IntN(101)}, zones}
	}
}

// move takes a stream to some zones. Often, zones hear it that aren't selected.
func (v *ruleVisit) move(s model.Stream, to []string) deed {
	from := s.ZoneIDs[v.random.IntN(len(s.ZoneIDs)):]
	return deed{"POST", "streams/" + s.ID + "/move", map[string]any{"zoneIds": from, "toZoneIds": to}, slices.Concat(from, to)}
}

// scene saves a scene, and runs it.
func (v *ruleVisit) scene(zones []string) deed {
	content := map[string]any{"name": "Scene", "icon": model.IconReceiver}
	var list []map[string]any
	var off []string
	play := v.random.IntN(3) > 0
	for i, id := range zones {
		z := map[string]any{"zoneId": id}
		switch {
		case (i > 0 || !play) && v.random.IntN(3) == 0:
			z["off"] = true
			off = append(off, id)
		case !play || v.random.IntN(2) == 0:
			z["volume"] = v.random.IntN(101)
		}
		list = append(list, z)
	}
	content["zones"] = list
	if play {
		content["item"] = map[string]any{"kind": "album", "id": v.album, "startTrackId": v.songs[v.random.IntN(len(v.songs))]}
		if d := v.otherDeed(zones); d.path == "play" && v.random.IntN(2) == 0 {
			content["item"] = d.content["item"]
		}
	}
	v.unskippable = off
	if !play {
		v.unskippable = zones
	}
	answer := v.send("POST", "scenes", content)
	text, _ := json.Marshal(content)
	v.note("scene %s\n   %d %s", text, answer.Code, answer.Body)
	if answer.Code != 201 { // Such as for a station that a receiver doesn't have.
		return deed{"GET", "scenes", nil, nil}
	}
	return deed{"POST", "scenes/" + decode[model.Scene](v.t, answer).ID + "/run", nil, zones}
}

// prepareAnnouncements records one, and lets some zones not hear any.
func (v *ruleVisit) prepareAnnouncements() {
	one, err := v.store.AddAnnouncement(v.t.Context(), store.Announcement{Name: "Dinner", File: "dinner.flac", Duration: 900 * time.Millisecond})
	if err != nil {
		v.t.Fatal(err)
	}
	v.announcement, v.undisturbed, v.waiting = one.ID, map[string]bool{}, map[string]int{}
	for _, id := range v.zoneID {
		if v.random.IntN(5) == 0 {
			v.undisturbed[id] = true
			v.want(200, v.send("PATCH", "zones/"+id, map[string]any{"doNotDisturb": true}))
		}
	}
	v.note("do not disturb: %v", v.undisturbed)
}

func (v *ruleVisit) announce(zones []string) deed {
	content := map[string]any{"zoneIds": zones}
	if v.random.IntN(2) == 0 {
		content["volume"] = 1 + v.random.IntN(100)
	}
	return deed{"POST", "announcements/" + v.announcement + "/play", content, zones}
}

func (d deed) announces() bool { return strings.HasPrefix(d.path, "announcements/") }

// schedule saves a schedule that is off, and starts it by hand.
func (v *ruleVisit) schedule(zones []string) deed {
	plan := map[string]any{
		"name": "Breakfast", "enabled": false, "weekdays": []string{"monday"}, "start": "07:00", "length": 600, "zoneIds": zones,
		"item": map[string]any{"kind": "album", "id": v.album},
	}
	if d := v.otherDeed(zones); d.path == "play" && v.random.IntN(2) == 0 {
		plan["item"] = d.content["item"]
	}
	if v.random.IntN(2) == 0 {
		plan["volume"] = v.random.IntN(101)
	}
	answer := v.send("POST", "schedules", plan)
	text, _ := json.Marshal(plan)
	v.note("schedule %s\n   %d %s", text, answer.Code, answer.Body)
	if answer.Code != 201 {
		return deed{"GET", "schedules", nil, nil}
	}
	return deed{"POST", "schedules/" + decode[model.Schedule](v.t, answer).ID + "/run", nil, zones}
}

// wantBack checks that zones are as they were before an announcement. changed is a zone that a remote changed. It waits,
// because receivers can need several attempts to link, and seem to be at rest in between.
func (v *ruleVisit) wantBack(before map[string]zoneFact, changed string) {
	problem := ""
	for begin := time.Now(); time.Since(begin) < 10*time.Second; time.Sleep(50 * time.Millisecond) {
		if problem = v.notBack(before, v.facts(), changed); problem == "" {
			return
		}
	}
	v.t.Errorf("%d: after an announcement, %s", v.step, problem)
}

func (v *ruleVisit) notBack(before, after map[string]zoneFact, changed string) string {
	for id, was := range before {
		now := after[id]
		if was.party != now.party && (!was.party || was.on && !sleeper(before, id)) && !sameReceiver(id, changed) {
			return fmt.Sprintf("%s changed its party mode to %v", id, now.party)
		}
		if now.input == yxc.InputMainSync && now.hears == was.hears {
			now.input = was.input // It followed Main in party mode, and does so in another way now.
		}
		if id == changed || was.like(now) || v.rejoined(id, was, now) {
			continue
		}
		// Receivers don't say what else they play from the network, so that can't come back. "song clip" is an old announcement
		// that a remote plays again.
		if was.hears != "" && (!strings.HasPrefix(was.hears, "song ") || was.hears == "song clip") && !strings.HasPrefix(was.hears, "input:") && now.hears == "" {
			was.hears = ""
			if was.like(now) {
				continue
			}
		}
		// Nothing was heard there, and the zone's own input could make a sound now. So it stays off.
		if was.on && was.hears == "" && was.input != yxc.InputServer && !now.on && now.volume == was.volume {
			continue
		}
		return fmt.Sprintf("%s changed from %+v to %+v", id, was, now)
	}
	return ""
}

// sleeper reports whether party mode, if turned on, would wake a zone on the receiver of a Main zone.
func sleeper(facts map[string]zoneFact, mainID string) bool {
	return slices.ContainsFunc([]string{yxc.Zone2, yxc.Zone3}, func(key string) bool {
		f, ok := facts[strings.TrimSuffix(mainID, yxc.ZoneMain)+key]
		return ok && !f.on
	})
}

func sameReceiver(a, b string) bool {
	a, _, _ = strings.Cut(a, ".")
	b, _, _ = strings.Cut(b, ".")
	return a == b
}

// shared lets a remote put several zones of one receiver on the tuner or a network station, and changes the station in
// only some of them. Without help, this is rare.
func (v *ruleVisit) shared() (before map[string]zoneFact, d deed) {
	receiverID := slices.Sorted(maps.Keys(v.sims))[0]
	input, keys := []string{yxc.InputTuner, "net_radio"}[v.random.IntN(2)], []string{yxc.ZoneMain, yxc.Zone2, yxc.Zone3}
	v.random.Shuffle(len(keys), func(i, j int) { keys[i], keys[j] = keys[j], keys[i] })
	var zones []string
	for _, key := range keys[:2+v.random.IntN(2)] {
		v.sims[receiverID].SetInputByRemote(key, input)
		zones = append(zones, receiverID+"."+key)
	}
	v.note("remote: %v input %s", zones, input)
	before = v.settle()
	v.note("%+v", before)
	zones = zones[:1+v.random.IntN(len(zones)-1)]
	d = deed{"POST", "play", map[string]any{"zoneIds": zones}, zones}
	id := receiverID + ":" + strconv.Itoa(1+v.random.IntN(3))
	switch {
	case v.random.IntN(4) == 0:
		d.path, d.content["command"] = "control", []string{"next", "previous", "pause"}[v.random.IntN(3)]
	case input != yxc.InputTuner:
		d.content["item"] = map[string]any{"kind": "preset", "id": id}
	case v.random.IntN(2) == 0:
		d.path, d.content["preset"] = "receivers/"+receiverID+"/tuner/tune", 1+v.random.IntN(3)
	default:
		d.content["item"] = map[string]any{"kind": "tuner", "id": receiverID + ":preset:" + strconv.Itoa(1+v.random.IntN(3))}
	}
	return before, d
}

// otherDeed plays something else than the library, or changes what isn't music.
func (v *ruleVisit) otherDeed(zones []string) deed {
	pick := func(from ...string) string { return from[v.random.IntN(len(from))] }
	ids := slices.Sorted(maps.Keys(v.sims))
	receiverID := pick(ids...)
	if v.random.IntN(3) > 0 { // Otherwise, most requests are for a receiver that isn't selected.
		receiverID, _, _ = strings.Cut(zones[0], ".")
	}
	play := func(kind, id string) deed {
		return deed{"POST", "play", map[string]any{"zoneIds": zones, "item": map[string]any{"kind": kind, "id": id}}, zones}
	}
	station := map[string]any{"zoneIds": zones, "band": "fm", "frequency": 88_500 + 200*v.random.IntN(20)}
	switch v.random.IntN(14) {
	case 12, 13:
		return deed{"POST", "control", map[string]any{"zoneIds": zones, "command": pick("next", "previous", "pause", "resume")}, zones}
	case 0:
		return play("station", pick("harbor", "jazz"))
	case 1:
		return play("playlist", v.playlist)
	case 2, 3:
		return play("preset", receiverID+":"+pick("1", "2", "3"))
	case 4:
		return play("tuner", receiverID+":"+pick("fm:93900", "am", "preset:1", "preset:2", "preset:3"))
	case 5:
		return deed{"POST", "receivers/" + receiverID + "/tuner/tune", map[string]any{"zoneIds": zones, "preset": 1 + v.random.IntN(4)}, zones}
	case 6:
		step := pick("up", "down", "search_up", "search_down", "stop")
		return deed{"POST", "receivers/" + receiverID + "/tuner/tune", map[string]any{"zoneIds": zones, "step": step}, zones}
	case 7:
		return deed{"PUT", "receivers/" + receiverID + "/tuner/presets/" + pick("1", "2", "3", "4"), nil, nil}
	case 8:
		return deed{"PUT", "receivers/" + receiverID + "/presets/" + pick("1", "2", "3"), nil, nil}
	case 9:
		control, value := "bass", any(v.random.IntN(30)-15)
		if v.random.IntN(2) == 0 {
			control, value = "enhancer", v.random.IntN(2) == 0
		}
		return deed{"PUT", "zones/" + zones[0] + "/sound/" + control, map[string]any{"value": value}, zones[:1]}
	default:
		return deed{"POST", "receivers/" + receiverID + "/tuner/tune", station, zones}
	}
}

func (v *ruleVisit) note(format string, args ...any) {
	line := fmt.Sprintf("%d: ", v.step) + fmt.Sprintf(format, args...)
	v.history = append(v.history, strings.ReplaceAll(line, "00a0de0000", ""))
}

func (v *ruleVisit) act() {
	before := v.settle()
	if v.t.Failed() {
		return
	}
	v.note("%+v", before)
	switch v.random.IntN(8) {
	case 0, 1:
		v.remote(before)
		return
	case 2:
		v.race(before)
		return
	case 3:
		if before = v.unplug(before); v.t.Failed() {
			return
		}
		defer v.plugIn()
	}
	d := v.deed()
	if d.announces() && v.away == "" && v.random.IntN(3) == 0 {
		v.meddle(before, d)
		return
	}
	if v.more && v.away == "" && v.random.IntN(3) == 0 {
		if before, d = v.shared(); v.t.Failed() {
			return
		}
	}
	if d.content == nil {
		d.content = map[string]any{}
	}
	asked := strings.Contains(d.path, "play") || strings.Contains(d.path, "streams/") || strings.Contains(d.path, "control") ||
		strings.Contains(d.path, "stop") || strings.Contains(d.path, "input") || strings.Contains(d.path, "power") || strings.Contains(d.path, "resumable") ||
		strings.HasSuffix(d.path, "/tune") || strings.HasSuffix(d.path, "/run")
	resolve := ""
	if asked && len(v.answers) > 0 && v.random.IntN(6) == 0 {
		resolve = v.answers[v.random.IntN(len(v.answers))]
	}
	for range 10 {
		if resolve != "" {
			d.content["resolve"] = resolve
		}
		allowed := v.allowed(d.zones, resolve)
		if strings.HasPrefix(d.path, "scenes/") {
			allowed = append(allowed, v.unskippable...)
		}
		stop := v.spy(before, allowed)
		answer := v.send(d.method, d.path, d.content)
		content, _ := json.Marshal(d.content)
		v.note("%s %s %s\n   %d %s", d.method, d.path, content, answer.Code, answer.Body)
		if answer.Code != 409 {
			v.finish(answer, before, allowed, stop)
			if d.announces() && v.away == "" && !v.t.Failed() {
				v.wantBack(before, "")
			}
			return
		}
		seen := stop()
		for id, now := range v.facts() {
			if now != before[id] && !v.rejoined(id, before[id], now) {
				seen = append(seen, fmt.Sprintf("%s changed from %+v to %+v", id, before[id], now))
			}
		}
		if len(seen) > 0 {
			v.t.Errorf("%d: a question changed something: %v", v.step, seen)
			return
		}
		conflict := decode[model.Conflict](v.t, answer)
		if len(conflict.Options) == 0 {
			v.t.Errorf("%d: a question without an answer", v.step)
			return
		}
		for _, o := range conflict.Options {
			v.answers = append(v.answers, o.ID)
			v.named(conflict, o, allowed)
		}
		if v.random.IntN(5) == 0 {
			return // Never mind.
		}
		resolve = conflict.Options[v.random.IntN(len(conflict.Options))].ID
	}
	v.t.Errorf("%d: no end of questions", v.step)
}

// meddle uses the remote of a zone during an announcement. That counts, and all others are as before.
func (v *ruleVisit) meddle(before map[string]zoneFact, d deed) {
	id := d.zones[v.random.IntN(len(d.zones))]
	receiverID, key, _ := strings.Cut(id, ".")
	r := v.sims[receiverID]
	if r.State().PartyMode || v.zone(id).FollowsMain || v.follower(receiverID) {
		id = "" // The zones depend on each other.
	}
	answer := v.send(d.method, d.path, d.content)
	for n := 0; answer.Code == 409 && n < 10; n++ {
		conflict := decode[model.Conflict](v.t, answer)
		d.content["resolve"] = conflict.Options[0].ID
		answer = v.send(d.method, d.path, d.content)
	}
	content, _ := json.Marshal(d.content)
	v.note("%s %s %s\n   %d %s", d.method, d.path, content, answer.Code, answer.Body)
	if answer.Code != 200 {
		return
	}
	time.Sleep(time.Duration(v.random.IntN(1500)) * time.Millisecond)
	want := func(zoneFact) bool { return true }
	switch pressed := v.random.IntN(3); {
	case id == "":
	case pressed == 0 && !r.State().Zone(key).On: // The announcement turned it off already, so nobody can notice this.
	case pressed == 0:
		v.note("remote: %s power off", id)
		r.SetPowerByRemote(key, false)
		want = func(now zoneFact) bool { return !now.on }
		v.waits(id, before[id])
	case pressed == 1:
		inputs := v.zone(id).Inputs
		input := inputs[slices.IndexFunc(inputs, func(i model.Input) bool { return !i.Network && i.ID != yxc.InputTuner })].ID
		v.note("remote: %s input %s", id, input)
		r.SetInputByRemote(key, input)
		want = func(now zoneFact) bool {
			return now.on && now.hears == "input:"+input && (now.volume == before[id].volume || v.waited(id, now))
		}
	case r.State().Zone(key).On && r.State().Zone(key).MaxVolume > 0: // Some zones have no volume.
		volume := v.unheard(before[id].volume, r.State().Zone(key).Volume, d.content["volume"])
		v.note("remote: %s volume %d", id, volume)
		r.SetVolumeByRemote(key, volume)
		want = func(now zoneFact) bool { return !now.on || now.volume == volume }
	}
	after := v.settle()
	if id != "" && !want(after[id]) {
		v.t.Errorf("%d: somebody used the remote of %s, but it is %+v", v.step, id, after[id])
	}
	v.wantBack(before, id)
}

// unheard returns a raw volume that is neither that of a zone before or during an announcement, nor what the percentage for
// the announcement comes to. Otherwise, nobody could tell the remote from yamusi. Receivers have 100 to 200 steps.
func (v *ruleVisit) unheard(before, now int, percent any) int {
	announced, _ := percent.(int)
	for volume := range 10 {
		if volume > 0 && volume != before && volume != now && (volume < announced || volume > 2*announced) {
			return volume
		}
	}
	v.t.Fatal("there is no other volume")
	return 0
}

// follower reports whether a receiver has a zone that can only follow Main.
func (v *ruleVisit) follower(receiverID string) bool {
	return slices.ContainsFunc(v.zoneID, func(id string) bool {
		return strings.HasPrefix(id, receiverID+".") && !strings.HasSuffix(id, ".main") && v.zone(id).FollowsMain
	})
}

// unplug takes a receiver off the network. The zones of the others may only lose what they got from it.
func (v *ruleVisit) unplug(before map[string]zoneFact) map[string]zoneFact {
	v.away = strings.Split(v.zoneID[v.random.IntN(len(v.zoneID))], ".")[0]
	v.note("%s is unplugged", v.away)
	v.sims[v.away].SetOffline(true)
	after := v.settle()
	v.note("%+v", after)
	for id, was := range before {
		v.missed[id] = v.missed[id] || strings.HasPrefix(was.hears, "song ") && after[id].hears == ""
		if now := after[id]; now.on != was.on || now.volume != was.volume || now.hears != "" && now.hears != was.hears && !v.homecoming(was, now) && !v.rejoined(id, was, now) {
			v.t.Errorf("%d: with %s unplugged, %s changed from %+v to %+v", v.step, v.away, id, was, now)
		}
	}
	return after
}

func (v *ruleVisit) plugIn() {
	before := v.settle()
	v.note("%+v", before)
	v.note("%s is back", v.away)
	v.sims[v.away].SetOffline(false)
	v.away = ""
	after := v.settle()
	for id, was := range before {
		// Zones that lost their music for a moment can get it back.
		now := after[id]
		if now.on != was.on || now.volume != was.volume || was.hears != "" && now.hears != was.hears {
			v.t.Errorf("%d: when a receiver came back, %s changed from %+v to %+v", v.step, id, was, now)
		}
	}
}

// waits notes that a zone may be off after an announcement, and gets its volume back later. One that is still off from before
// waits for an older volume.
func (v *ruleVisit) waits(id string, was zoneFact) {
	if _, waits := v.waiting[id]; was.on || !waits {
		v.waiting[id] = was.volume
	}
}

// waited accepts the volume from before an earlier announcement, which a zone gets back once it is on.
func (v *ruleVisit) waited(id string, now zoneFact) bool {
	volume, waits := v.waiting[id]
	return waits && now.on && now.volume == volume
}

// rejoined accepts that a zone gets music back that it lost when a receiver was unplugged.
func (v *ruleVisit) rejoined(id string, was, now zoneFact) bool {
	if v.waited(id, now) {
		was.volume = now.volume
		if was.like(now) {
			return true
		}
	}
	if was.hears == "" && was.input == yxc.InputMCLink && now.input == yxc.InputMCLink {
		was.hears = now.hears // Its link was still on the way.
		if was == now {
			return true
		}
	}
	joins := strings.HasPrefix(now.hears, "song ") || now.hears == "" && now.input == yxc.InputMCLink // Halfway.
	// Zone3 can't send music to other receivers. If it played on alone, it joins the one that is back.
	if strings.HasSuffix(id, "."+yxc.Zone3) && len(v.missed) > 0 && was.input == yxc.InputServer && now.input == yxc.InputMCLink &&
		strings.HasPrefix(was.hears, "song ") && (now.hears == "" || now.hears == was.hears) {
		return now.on == was.on && now.mute == was.mute && now.volume == was.volume
	}
	return v.missed[id] && was.hears == "" && joins && now.on == was.on && now.mute == was.mute && now.volume == was.volume
}

// homecoming accepts that music ends in a zone where it can't go on, and that the zone gets its earlier input back.
func (v *ruleVisit) homecoming(was, now zoneFact) bool {
	return strings.HasPrefix(was.hears, "song ") && was.input == yxc.InputMCLink && now.input != yxc.InputMCLink
}

// race lets somebody use a remote, and somebody else another browser, while a request is on its way. What the one with
// the remote wants is what counts.
func (v *ruleVisit) race(before map[string]zoneFact) {
	first, second := v.deed(), v.deed()
	free := slices.DeleteFunc(slices.Clone(v.zoneID), func(id string) bool {
		return slices.Contains(first.zones, id) || slices.Contains(second.zones, id)
	})
	if len(free) == 0 {
		return
	}
	id := free[v.random.IntN(len(free))]
	receiverID, key, _ := strings.Cut(id, ".")
	if v.sims[receiverID].State().PartyMode && key != yxc.ZoneMain {
		return // It can have no input of its own.
	}
	inputs := v.zone(id).Inputs
	input := inputs[slices.IndexFunc(inputs, func(i model.Input) bool { return !i.Network && i.ID != yxc.InputTuner })].ID
	delays := []time.Duration{v.wait(), v.wait(), v.wait()}
	var running sync.WaitGroup
	answers := make([]*httptest.ResponseRecorder, 2)
	for i, d := range []deed{first, second} {
		running.Go(func() {
			time.Sleep(delays[i])
			answers[i] = v.send(d.method, d.path, d.content)
		})
	}
	running.Go(func() {
		time.Sleep(delays[2])
		v.sims[receiverID].SetInputByRemote(key, input)
	})
	running.Wait()
	if first.announces() || second.announces() { // The other request may turn zones off meanwhile.
		for _, id := range slices.Concat(first.zones, second.zones) {
			v.waits(id, before[id])
		}
	}
	for i, d := range []deed{first, second} {
		if answers[i].Code == 200 {
			for _, id := range decode[Outcome](v.t, answers[i]).Late {
				v.missed[id] = true
			}
		}
		v.note("race: %s %s %v after %s\n   %d %s", d.method, d.path, d.content, delays[i], answers[i].Code, answers[i].Body)
		if answers[i].Code >= 500 {
			v.t.Errorf("%d: %s", v.step, answers[i].Body)
		}
	}
	v.note("race: remote: %s input %s after %s", id, input, delays[2])
	after := v.settle()
	if now := after[id]; !now.on || now.hears != "input:"+input {
		v.t.Errorf("%d: somebody chose %s in %s, but it is %+v", v.step, input, id, now)
	}
	for other, was := range before {
		if other != id && slices.Contains(free, other) && (after[other].on != was.on || after[other].volume != was.volume) {
			v.t.Errorf("%d: in a race, %s changed from %+v to %+v", v.step, other, was, after[other])
		}
	}
}

func (v *ruleVisit) wait() time.Duration { return time.Duration(v.random.IntN(60)) * time.Millisecond }

// allowed are the zones that a request may change: the selected ones and those in the answer, without those that are
// to be left out.
func (v *ruleVisit) allowed(zones []string, resolve string) []string {
	zones = slices.Clone(zones)
	for part := range strings.SplitSeq(resolve, ";") {
		verb, list, _ := strings.Cut(part, ":")
		for id := range strings.SplitSeq(list, ",") {
			i := slices.Index(zones, id)
			switch {
			case verb == "skip" && i >= 0:
				zones = slices.Delete(zones, i, i+1)
			case verb != "skip" && i < 0:
				zones = append(zones, id)
			}
		}
	}
	return zones
}

// named checks that a question names the zones that an option adds.
func (v *ruleVisit) named(c model.Conflict, o model.ConflictOption, known []string) {
	for _, id := range v.allowed(nil, o.ID) {
		if slices.Contains(known, id) {
			continue
		}
		if name := v.zone(id).Name; !strings.Contains(c.Body, name) && !strings.Contains(c.Body, "more") {
			v.t.Errorf("%d: option %q changes %s, but the question says only %q", v.step, o.Label, id, c.Body)
		}
	}
}

// wantLimits checks all volumes that receivers were sent, whatever caused that.
func (v *ruleVisit) wantLimits() {
	for receiverID, r := range v.sims {
		for _, call := range r.Calls() {
			key, found := strings.CutSuffix(call.Endpoint, "/setVolume")
			limit, limited := v.limits[receiverID+"."+key]
			if volume, err := strconv.Atoi(call.Query.Get("volume")); found && limited && (err != nil || volume > limit) {
				v.t.Errorf("%s.%s got volume %q, but %d is the most", receiverID, key, call.Query.Get("volume"), limit)
			}
		}
	}
}

func (v *ruleVisit) finish(answer *httptest.ResponseRecorder, before map[string]zoneFact, allowed []string, stop func() []string) {
	if answer.Code >= 500 {
		v.t.Errorf("%d: %s", v.step, answer.Body)
	}
	after := v.settle()
	for _, problem := range stop() {
		v.t.Errorf("%d: %s", v.step, problem)
	}
	for id, was := range before {
		if !slices.Contains(allowed, id) && !was.like(after[id]) && !v.rejoined(id, was, after[id]) {
			v.t.Errorf("%d: %s wasn't selected, but changed from %+v to %+v", v.step, id, was, after[id])
		}
	}
	if answer.Code != 200 {
		return
	}
	out := decode[Outcome](v.t, answer)
	for _, id := range out.Late {
		v.missed[id] = true
	}
	if out.UndoID != "" {
		v.undos = append(v.undos, undoable{out.UndoID, allowed})
	}
	if len(out.Failed) > 0 && v.away == "" {
		v.t.Errorf("%d: failed: %+v", v.step, out.Failed)
	}
}

// like ignores the input of a zone that is off or silent: nobody hears that.
func (f zoneFact) like(o zoneFact) bool {
	if !f.on || f.hears == "" && o.hears == "" {
		f.input, o.input = "", ""
	}
	if strings.HasPrefix(f.hears, "song ") {
		f.input, o.input = "", "" // It can come from another receiver now.
	}
	f.party, o.party = false, false // Yamusi may change that if nobody hears it. See notBack.
	return f == o
}

// spy watches the zones that may not change. The returned function ends that.
func (v *ruleVisit) spy(before map[string]zoneFact, allowed []string) func() []string {
	stop, seen := make(chan struct{}), make(chan []string, 1)
	party := map[string]bool{}
	for id, r := range v.sims {
		party[id] = r.State().PartyMode
	}
	go func() {
		problems := map[string]bool{}
		for {
			for id, now := range v.facts() {
				was := before[id]
				if v.undisturbed[id] && now.on && now.hears == "song clip" {
					problems[id+" doesn't want to be disturbed, but heard an announcement"] = true
				}
				if slices.Contains(allowed, id) {
					continue
				}
				receiverID, _, _ := strings.Cut(id, ".")
				if party[receiverID] {
					// When party mode ends, zones turn off, and play their own input until yamusi puts them back.
					now.hears = ""
				}
				// Music can stop for a moment while it moves to another receiver.
				if now.on && !was.on || now.volume != was.volume && !v.waited(id, now) || now.mute != was.mute ||
					now.hears != "" && now.hears != was.hears && !v.rejoined(id, was, now) {
					problems[fmt.Sprintf("%s changed for a moment from %+v to %+v", id, was, now)] = true
				}
			}
			select {
			case <-stop:
				var list []string
				for p := range problems {
					list = append(list, p)
				}
				seen <- list
				return
			case <-time.After(time.Millisecond):
			}
		}
	}()
	return func() []string { close(stop); return <-seen }
}

// remote does something without yamusi. Yamusi may give music back to zones that lost it, but nothing else.
func (v *ruleVisit) remote(before map[string]zoneFact) {
	id := v.zoneID[v.random.IntN(len(v.zoneID))]
	receiverID, key, _ := strings.Cut(id, ".")
	r := v.sims[receiverID]
	z := v.zone(id)
	pressed := false
	if v.more && r.State().Tuner.KHz > 0 && v.random.IntN(6) == 0 {
		v.note("remote: %s tunes", id)
		r.TuneByRemote("fm", 88_500+200*v.random.IntN(40))
		pressed = true
	}
	switch n := v.random.IntN(6); {
	case n == 0:
		v.note("remote: %s power %v", id, !before[id].on)
		r.SetPowerByRemote(key, !before[id].on)
	case n < 3:
		input := z.Inputs[v.random.IntN(len(z.Inputs))].ID
		v.note("remote: %s input %s", id, input)
		r.SetInputByRemote(key, input)
	case n == 3 && slices.ContainsFunc(z.Inputs, func(i model.Input) bool { return i.ID == "spotify" }):
		v.note("remote: %s spotify plays", id)
		r.PlayByOtherApp(key, "spotify", "Theirs", time.Hour)
	case n == 4:
		on := !r.State().PartyMode
		v.note("remote: %s party %v", id, on)
		r.SetPartyModeByRemote(on)
		v.wake()
	default:
		pressed = true
		button := []string{yxc.PlaybackPause, yxc.PlaybackPlay, yxc.PlaybackStop}[v.random.IntN(3)]
		v.note("remote: %s presses %s", id, button)
		r.PressByRemote(button)
	}
	touched := v.facts()
	after := v.settle()
	for id, was := range touched {
		now, earlier := after[id], before[id]
		back := now.on && was.on && earlier.on && now.hears == earlier.hears && now.volume == was.volume && now.mute == was.mute
		// Music that can't go on in a zone ends there, and the zone leaves the link.
		home := strings.HasPrefix(earlier.hears, "song ") && was.hears != earlier.hears && now.on == was.on && now.volume == was.volume &&
			was.input == yxc.InputMCLink && now.input != yxc.InputMCLink
		if !was.like(now) && !back && !home && !v.rejoined(id, was, now) && !(pressed && was.on == now.on && was.volume == now.volume) {
			v.t.Errorf("%d: after the remote, %s changed from %+v to %+v. Before, it was %+v", v.step, id, was, now, earlier)
		}
	}
}
