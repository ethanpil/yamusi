package player

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/house"
	"github.com/ethanpil/yamusi/internal/media"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/sim"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
	"github.com/ethanpil/yamusi/internal/store"
)

// said is an announcement in tests. It is the song "two".
type said struct {
	*Outcome
	done chan error
}

func (l *lab) interruption(length time.Duration, zones ...string) InterruptRequest {
	return InterruptRequest{
		ZoneIDs: l.ids(zones...), Item: model.PlayItem{Kind: "announcement", ID: "x"}, Volume: func(string) int { return 60 },
		Live: l.announcement(length),
	}
}

func (l *lab) announcement(length time.Duration) Live {
	return Live{
		Now: model.NowPlaying{Kind: "announcement", Title: "Dinner"}, Duration: length,
		Media: l.announcementOf("two"),
	}
}

func (l *lab) announcementOf(song string) func(context.Context, LiveRequest) (media.Item, error) {
	return func(ctx context.Context, r LiveRequest) (media.Item, error) {
		return l.media.Track(ctx, media.TrackRequest{ReceiverHost: r.ReceiverHost, TrackID: l.songs[song], Listeners: r.Listeners, Tag: r.Tag})
	}
}

func (l *lab) interrupt(req InterruptRequest) said {
	l.t.Helper()
	s := said{done: make(chan error, 1)}
	req.Done = func(err error) { s.done <- err }
	var err error
	s.Outcome, err = l.Interrupt(l.t.Context(), req)
	must(l.t, err)
	if len(s.Failed) > 0 {
		l.t.Errorf("failed: %+v", s.Failed)
	}
	return s
}

func (l *lab) wantDone(s said, ok bool) {
	l.t.Helper()
	select {
	case err := <-s.done:
		if (err == nil) != ok {
			l.t.Errorf("the announcement ended with %v", err)
		}
	case <-time.After(patience):
		l.show()
		l.t.Fatal("the announcement never ended")
	}
}

func (l *lab) volume(zone string) int {
	l.t.Helper()
	return l.zone(zone).Volume
}

func (l *lab) wantLevel(want int, zones ...string) {
	l.t.Helper()
	for _, zone := range zones {
		l.eventually("the volume of "+zone+" is right", func() bool { return l.volume(zone) == want })
	}
}

func TestInterrupt(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{4000, 100}}, sim.RXA6A, sim.RXS602)
	first := l.play("one", "a.main", "b.main")
	must(t, l.house.SetVolume(t.Context(), l.id("a.main"), 20))
	must(t, l.house.SetVolume(t.Context(), l.id("b.main"), 25))
	must(t, l.house.SetMute(t.Context(), l.ids("b.main"), true))
	quietA, quietB := l.volume("a.main"), l.volume("b.main")
	l.wantState(first.StreamID, model.StatePlaying, "one")
	at := l.stream(first.StreamID).Position

	s := l.interrupt(l.interruption(100*time.Second, "a.main", "b.main"))
	l.wantHears("two", "a.main", "b.main")
	if l.volume("a.main") <= quietA || l.volume("b.main") <= quietB || l.zone("b.main").Mute {
		t.Errorf("too quiet: %+v and %+v", l.zone("a.main"), l.zone("b.main"))
	}
	l.wantDone(s, true)
	l.wantHears("one", "a.main", "b.main")
	l.wantState(first.StreamID, model.StatePlaying, "one")
	if l.volume("a.main") != quietA || l.volume("b.main") != quietB || !l.zone("b.main").Mute {
		t.Errorf("not as before: %+v and %+v", l.zone("a.main"), l.zone("b.main"))
	}
	if now := l.stream(first.StreamID).Position; now < at {
		t.Errorf("the song went back from %v to %v", at, now)
	}
	if left, err := l.store.Interruptions(t.Context()); err != nil || len(left) > 0 {
		t.Errorf("still saved: %v, %v", left, err)
	}
	l.wantPolite()
}

// Zones that sleep wake for it, and other inputs come back.
func TestInterruptWakesZones(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{4000, 60}}, sim.RXA6A, sim.RXS602)
	_, err := l.Play(t.Context(), PlayRequest{ZoneIDs: l.ids("a.main"), Item: model.PlayItem{Kind: "input", ID: "hdmi1"}})
	must(t, err)
	_, err = l.Stop(t.Context(), StopRequest{ZoneIDs: l.ids("b.main"), Off: true})
	must(t, err)
	before := l.volume("b.main")
	s := l.interrupt(l.interruption(60*time.Second, "a.main", "b.main"))
	l.wantHears("two", "a.main", "b.main")
	l.wantDone(s, true)
	l.wantHears("input:hdmi1", "a.main")
	l.eventually("the zone is off", func() bool { return !l.zone("b.main").On })
	if l.volume("b.main") != before {
		t.Errorf("volume %d, want %d", l.volume("b.main"), before)
	}
}

// The other zones of a receiver share its network player.
func TestInterruptOneZoneOfAReceiver(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{4000, 60}}, sim.RXA6A)
	l.play("one", "a.main", "a.zone2")
	req := l.interruption(60*time.Second, "a.zone2")
	_, err := l.Interrupt(t.Context(), req)
	_ = wantConflict(t, err, model.ConflictShared)
	l.wantHears("one", "a.main", "a.zone2")
	quiet := l.volume("a.main")
	req.Resolve = house.ResolveAuto
	s := l.interrupt(req)
	l.wantHears("two", "a.zone2")
	if hears := l.song(l.zone("a.main").Hears); hears == "two" && l.volume("a.main") != quiet {
		t.Errorf("main got the volume of the announcement")
	}
	l.wantDone(s, true)
	l.wantHears("one", "a.main", "a.zone2")
	l.wantLevel(quiet, "a.main")
}

// Whoever uses the remote during an announcement wins.
func TestInterruptGivesWay(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{4000, 200, 4000}}, sim.RXA6A, sim.RXS602, sim.RXS602, sim.RXS602)
	for _, zone := range []string{"a.main", "b.main", "c.main", "d.main"} {
		l.play("one", zone)
		must(t, l.house.SetVolume(t.Context(), l.id(zone), 20))
	}
	quiet := l.volume("a.main")
	s := l.interrupt(l.interruption(200*time.Second, "a.main", "b.main", "c.main", "d.main"))
	l.wantHears("two", "a.main", "b.main", "c.main", "d.main")
	l.sims["a"].SetInputByRemote("main", "hdmi1")
	l.sims["b"].SetVolumeByRemote("main", 7)
	l.sims["c"].SetPowerByRemote("main", false)
	l.eventually("yamusi noticed", func() bool { return slices.Equal(l.stream(s.StreamID).ZoneIDs, l.ids("b.main", "d.main")) })
	l.wantHears("two", "b.main", "d.main")
	third := l.play("three", "d.main")
	l.wantHears("two", "b.main")
	l.wantDone(s, true)
	l.wantHears("input:hdmi1", "a.main")
	l.wantHears("one", "b.main")
	l.wantHears("three", "d.main")
	l.wantState(third.StreamID, model.StatePlaying, "three")
	l.wantLevel(quiet, "a.main", "d.main")
	l.wantLevel(7, "b.main")
	if l.zone("c.main").On {
		t.Error("a zone that was turned off is on again")
	}
	// A zone that is off takes no volume, so it comes back when the zone does.
	l.sims["c"].SetPowerByRemote("main", true)
	l.wantLevel(quiet, "c.main")
	l.eventually("nothing is left", func() bool {
		left, err := l.store.Interruptions(t.Context())
		return err == nil && len(left) == 0
	})
}

// What was silent stays silent: a station that somebody stopped, and Spotify during a pause.
func TestInterruptStartsNothing(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{4000, 20}}, sim.RXS602, sim.RXS602, sim.RXS602)
	l.sims["a"].PlayByOtherApp("main", "net_radio", "Night Jazz", 0)
	l.sims["b"].PlayByOtherApp("main", "spotify", "Theirs", time.Hour)
	l.sims["c"].PlayByOtherApp("main", "net_radio", "Night Jazz", 0)
	l.wantHears("Night Jazz", "a.main", "c.main")
	l.wantHears("Theirs", "b.main")
	l.sims["a"].PressByRemote("stop")
	l.sims["b"].PressByRemote("pause")
	l.wantHears("", "a.main", "b.main")
	time.Sleep(200 * time.Millisecond) // Yamusi notices.
	for range 2 {
		l.wantDone(l.interrupt(l.interruption(20*time.Second, "a.main", "b.main", "c.main")), true)
	}
	time.Sleep(200 * time.Millisecond) // Receivers take a moment to begin.
	l.wantHears("", "a.main", "b.main")
	l.wantHears("Night Jazz", "c.main")
	if a, b := l.zone("a.main"), l.zone("b.main"); !a.On || a.Input != "net_radio" || !b.On || b.Input != "spotify" {
		t.Errorf("a is %+v, and b %+v", a, b)
	}
}

// A zone that was on without music, and that had to be stopped, is on again.
func TestInterruptPutsSilentZonesBack(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{4000, 20}}, sim.RXA6A)
	l.play("one", "a.main", "a.zone2")
	_, err := l.Stop(t.Context(), StopRequest{ZoneIDs: l.ids("a.main", "a.zone2")})
	must(t, err)
	l.wantHears("", "a.main", "a.zone2")
	req := l.interruption(20*time.Second, "a.zone2")
	req.Resolve = "stop:" + l.id("a.main")
	s := l.interrupt(req)
	l.wantHears("two", "a.zone2")
	l.wantDone(s, true)
	l.eventually("both are on", func() bool { return l.zone("a.main").On && l.zone("a.zone2").On })
	l.wantHears("", "a.main", "a.zone2")
}

// A whole house hears an announcement, and then each zone has back what it had.
func TestInterruptEverywhere(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{4000, 20, 4000}}, sim.RXA6A, sim.RXS602, sim.RXS602, sim.RXS602, sim.RXS602, sim.RXS602)
	l.play("one", "a.main", "a.zone2", "b.main")
	l.play("three", "c.main")
	l.sims["d"].PlayByOtherApp("main", "net_radio", "Night Jazz", 0)
	l.sims["e"].SetPowerByRemote("main", true)
	l.sims["e"].SetInputByRemote("main", "hdmi1")
	l.wantHears("Night Jazz", "d.main")
	time.Sleep(200 * time.Millisecond) // Yamusi notices.
	facts := func() map[string]string {
		facts := map[string]string{}
		for name, r := range l.sims {
			z := r.State().Zone("main")
			facts[name] = fmt.Sprint(z.On, z.Volume, z.Input)
		}
		return facts
	}
	before := facts()
	all := []string{"a.main", "a.zone2", "b.main", "c.main", "d.main", "e.main", "f.main"}
	s := l.interrupt(l.interruption(20*time.Second, all...))
	l.wantHears("two", all...)
	l.wantDone(s, true)
	l.wantHears("one", "a.main", "a.zone2", "b.main")
	l.wantHears("three", "c.main")
	l.wantHears("Night Jazz", "d.main")
	l.eventually("everything is as before", func() bool { return maps.Equal(facts(), before) })
}

// Zones of other receivers hear the tuner again, although another zone of theirs had to go off first.
func TestInterruptPutsALinkedTunerBack(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{4000, 20}}, sim.RXA6A, sim.RXS602, sim.RXA6A)
	l.sims["a"].SetPowerByRemote("zone2", true)
	l.sims["a"].SetPowerByRemote("zone3", true)
	l.sims["a"].SetInputByRemote("zone2", "net_radio")
	l.eventually("the zones are on", func() bool { return l.zone("a.zone2").On && l.zone("a.zone3").On })
	l.sims["c"].SetPowerByRemote("zone2", true)
	l.sims["c"].SetInputByRemote("zone2", "mc_link")
	l.eventually("the zone has it", func() bool { return l.zone("c.zone2").On && l.zone("c.zone2").Input == "mc_link" })
	l.sims["c"].SetPowerByRemote("zone2", false)
	l.eventually("the zone is off", func() bool { return !l.zone("c.zone2").On })
	l.sims["c"].PlayByOtherApp("main", "spotify", "Theirs", time.Hour)
	l.sims["a"].SetInputByRemote("zone3", "net_radio")
	l.wantHears("Theirs", "c.main")
	linked := []string{"a.main", "b.main", "c.main", "c.zone3"}
	_, err := l.Play(t.Context(), PlayRequest{ZoneIDs: l.ids(linked...), Item: model.PlayItem{Kind: "input", ID: l.id("a") + ".tuner"}})
	must(t, err)
	l.wantHears("input:tuner", linked...)
	req := l.interruption(20*time.Second, "a.main", "c.zone2")
	req.Resolve = "stop:" + strings.Join(l.ids("a.zone2", "a.zone3", "b.main", "c.main", "c.zone3"), ",")
	s := l.interrupt(req)
	l.wantHears("two", "a.main", "c.zone2")
	l.wantDone(s, true)
	l.wantHears("input:tuner", linked...)
}

// Events can be lost, and what somebody did just before the end counts all the same.
func TestInterruptNoticesALateRemote(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{4000, 20}, deaf: true}, sim.RXS602, sim.RXS602, sim.RXS602)
	zones := []string{"a.main", "b.main", "c.main"}
	for _, zone := range zones {
		l.play("one", zone)
	}
	s := l.interrupt(l.interruption(20*time.Second, zones...))
	l.wantHears("two", zones...)
	time.Sleep(600 * time.Millisecond) // It plays for a second.
	l.sims["a"].SetPowerByRemote("main", false)
	l.sims["b"].SetVolumeByRemote("main", 7)
	l.sims["c"].SetInputByRemote("main", "aux")
	l.wantDone(s, true)
	l.wantHears("input:aux", "c.main")
	if l.zone("a.main").On || l.volume("b.main") != 7 {
		t.Errorf("a is %+v, and b %+v", l.zone("a.main"), l.zone("b.main"))
	}
}

// A leader that somebody turns off can stop first. Nobody wanted silence in the other zone, so its music comes back.
func TestInterruptedLeaderStopsBeforeItIsOff(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{4000, 100}}, sim.RXS602, sim.RXS602)
	first := map[string]string{"a": l.play("one", "a.main").StreamID, "b": l.play("one", "b.main").StreamID}
	s := l.interrupt(l.interruption(100*time.Second, "a.main", "b.main"))
	l.wantHears("two", "a.main", "b.main")
	l.wantState(s.StreamID, model.StatePlaying, "Dinner")
	leader, other := "a", "b"
	if len(l.sims["b"].CallsTo("dist/startDistribution")) > 0 {
		leader, other = other, leader
	}
	l.sims[leader].PressByRemote(yxc.PlaybackStop)
	l.wantState(s.StreamID, model.StatePaused, "Dinner")
	time.Sleep(5 * l.pace.loading)
	l.sims[leader].SetPowerByRemote("main", false)
	l.wantDone(s, true)
	l.wantHears("one", other+".main")
	l.wantState(first[other], model.StatePlaying, "one")
	if l.zone(leader + ".main").On {
		t.Error("the leader is on again")
	}
}

// Somebody takes Main of the leader, and Zone3 of two receivers can't get the announcement from anywhere else. One of them is
// left without it. That is nobody's choice, so it goes back, too.
func TestInterruptedZoneLosesItsLeader(t *testing.T) {
	for _, ends := range []bool{false, true} { // Whether the group ends when the leader changes its input.
		for _, tt := range []struct{ before, others string }{{"", "a.zone3"}, {"one", "a.zone3"}, {"", ""}, {"one", ""}} {
			t.Run(fmt.Sprintf("group ends %t, before %q, others %q", ends, tt.before, tt.others), func(t *testing.T) {
				l := newLab(t, labOptions{songs: []float64{4000, 60}}, sim.RXA6A, sim.RXA6A)
				l.sims["a"].ChangeQuirks(func(q *sim.Quirks) { q.UnlinkOnInputChange = ends })
				if tt.before != "" {
					l.play(tt.before, "b.zone3")
				}
				zones := []string{"a.main", "b.zone3"}
				if tt.others != "" {
					zones = append(zones, tt.others)
				}
				s := l.interrupt(l.interruption(60*time.Second, zones...))
				l.wantHears("two", zones...)
				l.sims["a"].SetInputByRemote("main", "hdmi1")
				<-s.done // Without a zone that hears it, it ends early.
				l.eventually("the zones are as before", func() bool { return !l.zone("a.zone3").On && l.zone("b.zone3").On == (tt.before != "") })
				l.wantHears(tt.before, "b.zone3")
				l.wantHears("input:hdmi1", "a.main")
			})
		}
	}
}

func TestPausedInterruption(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{4000, 4000}}, sim.RXS602)
	first := l.play("one", "a.main")
	quiet := l.volume("a.main")
	s := l.interrupt(l.interruption(4000*time.Second, "a.main"))
	l.wantState(s.StreamID, model.StatePlaying, "Dinner")
	l.control(CommandPause, "a.main")
	l.wantDone(s, false)
	l.wantState(first.StreamID, model.StatePaused, "one")
	l.wantHears("", "a.main")
	l.wantLevel(quiet, "a.main")
}

func TestBrokenInterruption(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{4000, 4000}}, sim.RXS602)
	first := l.play("one", "a.main")
	req := l.interruption(4000*time.Second, "a.main")
	req.Live.Media = func(context.Context, LiveRequest) (media.Item, error) { return media.Item{}, errors.New("no file") }
	s := l.interrupt(req)
	l.wantDone(s, false)
	l.wantState(first.StreamID, model.StatePlaying, "one")
}

// The second one must not take the first for what was before.
func TestInterruptionsQueue(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{4000, 60}}, sim.RXS602)
	l.play("one", "a.main")
	quiet := l.volume("a.main")
	first := l.interrupt(l.interruption(60*time.Second, "a.main"))
	second := l.interrupt(l.interruption(60*time.Second, "a.main"))
	l.wantDone(first, true)
	l.wantDone(second, true)
	l.wantHears("one", "a.main")
	l.wantLevel(quiet, "a.main")
}

// Stopping an announcement asks for silence, so the music waits.
func TestStoppedInterruption(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{4000, 100}}, sim.RXS602, sim.RXS602)
	first := l.play("one", "a.main")
	l.play("one", "b.main")
	quiet := l.volume("a.main")
	s := l.interrupt(l.interruption(100*time.Second, "a.main", "b.main"))
	l.wantHears("two", "a.main", "b.main")
	_, err := l.Stop(t.Context(), StopRequest{ZoneIDs: l.ids("b.main")})
	must(t, err)
	l.wantHears("two", "a.main")
	l.wantHears("", "b.main")
	l.wantDone(s, true)
	l.wantHears("one", "a.main")
	l.wantHears("", "b.main")
	l.eventually("the music of b can go on", func() bool { return len(l.resumables()) == 1 })

	s = l.interrupt(l.interruption(100*time.Second, "a.main"))
	l.wantState(s.StreamID, model.StatePlaying, "Dinner")
	_, err = l.Stop(t.Context(), StopRequest{ZoneIDs: l.ids("a.main")})
	must(t, err)
	l.wantDone(s, false)
	l.wantHears("", "a.main")
	l.wantLevel(quiet, "a.main", "b.main")
	l.wantState(first.StreamID, model.StatePaused, "one")
}

// Do not disturb counts for every answer. Zone2 of this receiver can only follow Main.
func TestInterruptAvoids(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{4000, 60}}, sim.RXS602, sim.RXS602)
	req := l.interruption(60*time.Second, "a.zone2", "b.main")
	req.Avoid, req.Resolve = l.ids("a.main"), house.ResolveAuto
	s := l.interrupt(req)
	l.wantHears("two", "b.main")
	if l.zone("a.main").On || l.zone("a.zone2").Hears != "" {
		t.Errorf("main is %+v, and zone2 %+v", l.zone("a.main"), l.zone("a.zone2"))
	}
	l.wantDone(s, true)
	l.eventually("the zone is off", func() bool { return !l.zone("b.main").On })
}

// An answer can be older than do not disturb.
func TestInterruptAvoidsInOldAnswers(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{4000, 60}}, sim.RXA6A)
	l.play("one", "a.main", "a.zone2")
	req := l.interruption(60*time.Second, "a.zone2")
	req.Avoid, req.Resolve = l.ids("a.main"), "add:"+l.id("a.main")
	_, err := l.Interrupt(t.Context(), req)
	conflict := wantConflict(t, err, model.ConflictShared)
	if len(conflict.Options) != 1 || conflict.Options[0].Label != "Stop that zone" {
		t.Errorf("options %+v", conflict.Options)
	}
	l.wantHears("one", "a.main", "a.zone2")
}

// forgetSince makes a saved interruption look as if yamusi had ended while it began.
func (l *lab) forgetSince() {
	l.t.Helper()
	db, err := store.Open(l.t.Context(), l.path)
	must(l.t, err)
	defer db.Close()
	list, err := db.Interruptions(l.t.Context())
	must(l.t, err)
	var state savedInterruption
	must(l.t, json.Unmarshal(list[0].State, &state))
	state.Since, state.StreamID = nil, ""
	list[0].State, err = json.Marshal(state)
	must(l.t, err)
	must(l.t, db.SaveInterruption(l.t.Context(), list[0]))
}

// Yamusi stops in the middle, and nothing is lost.
func TestInterruptionSurvivesRestart(t *testing.T) {
	for name, length := range map[string]time.Duration{
		"over by then": 20 * time.Second, "still playing": 200 * time.Second, "before it was certain": 20 * time.Second,
	} {
		t.Run(name, func(t *testing.T) {
			options := labOptions{songs: []float64{4000, length.Seconds()}}
			l := newLab(t, options, sim.RXA6A, sim.RXS602)
			first := l.play("one", "a.main")
			l.wantState(first.StreamID, model.StatePlaying, "one")
			_, err := l.Stop(t.Context(), StopRequest{ZoneIDs: l.ids("b.main"), Off: true})
			must(t, err)
			quiet := l.volume("a.main")
			l.interrupt(l.interruption(length, "a.main", "b.main"))
			l.wantHears("two", "a.main", "b.main")
			l.stop()
			if name != "still playing" {
				l.wantHears("", "a.main", "b.main")
			}
			if name == "before it was certain" {
				l.forgetSince()
			}
			l.open(options)
			l.wantHears("one", "a.main")
			l.wantState(first.StreamID, model.StatePlaying, "one")
			l.wantLevel(quiet, "a.main")
			l.eventually("the zone is off", func() bool { return !l.zone("b.main").On })
			l.eventually("nothing is left", func() bool {
				left, err := l.store.Interruptions(t.Context())
				return err == nil && len(left) == 0
			})
		})
	}
}

// Long after the announcement, nobody wants music to start by itself.
func TestOldInterruption(t *testing.T) {
	options := labOptions{songs: []float64{4000, 20}}
	l := newLab(t, options, sim.RXS602)
	first := l.play("one", "a.main")
	l.wantState(first.StreamID, model.StatePlaying, "one")
	quiet := l.volume("a.main")
	l.mu.Lock()
	l.pace.begin = -maxInterrupted // So it was over long ago.
	l.mu.Unlock()
	_, err := l.Interrupt(t.Context(), l.interruption(20*time.Second, "a.main"))
	must(t, err)
	l.stop()
	l.wantHears("", "a.main")
	l.open(options)
	l.wantParked("one", "Yamusi restarted")
	l.wantLevel(quiet, "a.main")
	l.wantHears("", "a.main")
}

// The time that an announcement has begins when its zones are free, and not when it was asked for.
func TestInterruptionAfterALongWait(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{4000, 160, 20}}, sim.RXS602)
	l.play("one", "a.main")
	first := l.interrupt(l.interruption(160*time.Second, "a.main")) // 8 seconds.
	l.mu.Lock()
	l.pace.begin = 2 * time.Second // So the second one has 7 seconds.
	l.mu.Unlock()
	req := l.interruption(20*time.Second, "a.main")
	req.Live.Media = l.announcementOf("three")
	second := l.interrupt(req)
	l.wantDone(first, true)
	l.wantDone(second, true)
	l.wantHears("one", "a.main")
}

// Whoever waits looks at what the others do meanwhile. Only the race detector sees a problem with that.
func TestInterruptionsAreWatched(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{4000, 20}}, sim.RXS602)
	l.play("one", "a.main")
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			select {
			case <-stop:
				return
			case <-time.After(time.Millisecond):
			}
			l.mu.Lock()
			for _, i := range l.interruptions {
				_, _, _, _ = i.before.zones(), i.said, len(i.heard), i.until
			}
			l.mu.Unlock()
		}
	}()
	l.wantDone(l.interrupt(l.interruption(20*time.Second, "a.main")), true)
	close(stop)
	<-stopped
}

// Yamusi stops right after a receiver began with an announcement. The next start must recognize its address, or it takes the
// announcement for another app's music, and leaves the zones to it.
func TestInterruptionSurvivesRestartWhileItBegins(t *testing.T) {
	options := labOptions{songs: []float64{4000, 160}}
	l := newLab(t, options, sim.RXA6A, sim.RXS602)
	first := l.play("one", "a.main")
	l.wantState(first.StreamID, model.StatePlaying, "one")
	slowed := make(chan struct{})
	req := l.interruption(160*time.Second, "a.main", "b.main")
	req.Live.Media = func(ctx context.Context, r LiveRequest) (media.Item, error) {
		go func() { // From here on, the answer about whether it plays takes a while.
			defer close(slowed)
			for deadline := time.Now().Add(patience); time.Now().Before(deadline) && l.song(l.sims["a"].State().Player.URL) != "two"; {
				time.Sleep(time.Millisecond)
			}
			l.sims["a"].ChangeQuirks(func(q *sim.Quirks) { q.Delay = 700 * time.Millisecond })
		}()
		time.Sleep(100 * time.Millisecond) // By now, the stream is saved without the address.
		return l.announcementOf("two")(ctx, r)
	}
	l.interrupt(req)
	<-slowed
	l.wantHears("two", "a.main")
	l.stop()
	l.sims["a"].ChangeQuirks(func(q *sim.Quirks) { q.Delay = 0 })
	l.wantHears("two", "a.main")
	l.open(options)
	l.wantHears("one", "a.main")
	l.eventually("the zone is off", func() bool { return !l.zone("b.main").On })
}

// The music goes on in another receiver meanwhile, so the zones only join it again. Party mode must come back, too.
func TestInterruptionPutsPartyModeBack(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{4000, 60}}, sim.RXA6A, sim.RXS602)
	l.sims["a"].SetPowerByRemote("main", true)
	l.sims["a"].SetPartyModeByRemote(true)
	l.eventually("yamusi knows", func() bool {
		now := l.house.Save(l.ids("a.zone2", "a.zone3"))
		return now.Parties[0].On && now.Zones[0].On && now.Zones[1].On
	})
	first := l.play("one", "a.main", "a.zone2", "a.zone3", "b.main")
	l.wantState(first.StreamID, model.StatePlaying, "one")
	req := l.interruption(60*time.Second, "a.zone2")
	req.Resolve = "stop:" + strings.Join(l.ids("a.main", "a.zone3"), ",")
	said := l.interrupt(req)
	l.wantHears("one", "b.main")
	if l.sims["a"].State().PartyMode {
		t.Fatal("party mode goes on, so this shows nothing")
	}
	l.wantDone(said, true)
	l.wantHears("one", "a.main", "a.zone2", "a.zone3", "b.main")
	if !l.sims["a"].State().PartyMode {
		t.Error("party mode is off")
	}
}

// Main hears another receiver's tuner before. During the announcement, a zone joins, and somebody presses the party key, so
// more zones follow. The tuner comes back all the same, and party mode stays.
func TestInterruptionOfALinkedTunerWithNewListeners(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{4000, 80}}, sim.RXA6A, sim.RXS602, sim.RXS602)
	_, err := l.house.Connect(t.Context(), house.ConnectRequest{ZoneIDs: l.ids("a.main", "b.main"), Input: "tuner", ReceiverID: l.id("b")})
	must(t, err)
	l.wantHears("input:tuner", "a.main", "b.main")
	said := l.interrupt(l.interruption(80*time.Second, "a.main", "b.main"))
	l.wantHears("two", "a.main", "b.main")
	_, err = l.Join(t.Context(), JoinRequest{StreamID: said.StreamID, ZoneIDs: l.ids("c.main")})
	must(t, err)
	l.sims["a"].SetPartyModeByRemote(true)
	l.wantHears("two", "a.zone2", "a.zone3")
	l.wantDone(said, true)
	l.wantHears("input:tuner", "a.main", "a.zone2", "a.zone3", "b.main")
	l.wantHears("", "c.main")
	if !l.sims["a"].State().PartyMode {
		t.Error("party mode is off")
	}
}

// Whenever the program ends, the address must be known by then, so it is saved before the receiver gets it.
func TestAnnouncementIsSavedBeforeItBegins(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{4000, 400}, pace: func(p *pace) { p.merge = time.Hour }}, sim.RXS602)
	l.interrupt(l.interruption(400*time.Second, "a.main"))
	l.wantHears("two", "a.main")
	saved, err := l.store.Playbacks(t.Context())
	must(t, err)
	_, address, _ := strings.Cut(l.sims["a"].State().Player.URL, "/media/")
	if tag := strings.Split(address, "/")[1]; len(saved) != 1 || !strings.Contains(string(saved[0].State), tag) {
		t.Errorf("the address with %s isn't among what is saved: %+v", tag, saved)
	}
}

// After a restart, a receiver can take so long to answer that the player gives up the announcement. It is still yamusi's.
func TestInterruptionOfASlowReceiver(t *testing.T) {
	options := labOptions{songs: []float64{4000, 400}}
	l := newLab(t, options, sim.RXS602)
	first := l.play("one", "a.main")
	l.wantState(first.StreamID, model.StatePlaying, "one")
	said := l.interrupt(l.interruption(400*time.Second, "a.main"))
	l.wantState(said.StreamID, model.StatePlaying, "Dinner")
	l.stop()
	l.sims["a"].ChangeQuirks(func(q *sim.Quirks) { q.Delay = 100 * time.Millisecond })
	options.pace = func(p *pace) { p.recover, p.grace = time.Millisecond, patience }
	l.open(options)
	l.wantHears("one", "a.main")
	l.wantState(first.StreamID, model.StatePlaying, "one")
}

// Yamusi stops while a zone still wakes up for an announcement. The zone looks off after the next start, but isn't for long.
func TestInterruptionSurvivesRestartWhileZonesWake(t *testing.T) {
	options := labOptions{songs: []float64{4000, 400}, change: func(_ string, o *sim.Options) { o.PowerOnDelay = 1500 * time.Millisecond }}
	l := newLab(t, options, sim.RXS602)
	l.sims["a"].SetPowerByRemote("main", false)
	l.eventually("the zone is off", func() bool { return !l.zone("a.main").On })
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		_, _ = l.Interrupt(ctx, l.interruption(400*time.Second, "a.main"))
	}()
	l.eventually("the zone wakes", func() bool { return l.zone("a.main").Waking })
	saved, err := l.store.Interruptions(t.Context())
	must(t, err)
	l.stop()
	<-ended
	db, err := store.Open(t.Context(), l.path)
	must(t, err)
	for _, one := range saved { // As if the program was killed, without anything that it did at its end.
		must(t, db.SaveInterruption(t.Context(), one))
	}
	must(t, db.Close())
	answer, err := http.Get("http://" + l.sims["a"].Addr() + "/YamahaExtendedControl/v1/main/setPower?power=on")
	must(t, err)
	must(t, answer.Body.Close())
	l.open(options)
	l.eventually("the zone woke", func() bool { return !l.zone("a.main").Waking })
	l.eventually("the zone is off", func() bool { return !l.zone("a.main").On })
	l.eventually("the announcement is forgotten", func() bool {
		left, err := l.store.Interruptions(t.Context())
		return err == nil && len(left) == 0
	})
	if l.zone("a.main").On {
		t.Error("the zone is on")
	}
}

// reserve waits until a schedule may start in zones.
func (l *lab) reserve(since time.Time, zones ...string) (chosen []string, free func()) {
	l.t.Helper()
	l.eventually("nothing is in the way", func() (ok bool) {
		chosen, free, ok = l.Reserve(l.ids(zones...), since)
		return ok
	})
	return chosen, free
}

func TestReserve(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{4000, 60}}, sim.RXA6A, sim.RXS602)
	first := l.play("one", "a.main")
	l.wantState(first.StreamID, model.StatePlaying, "one")
	said := l.interrupt(l.interruption(60*time.Second, "a.main"))
	_, free, ok := l.Reserve(l.ids("b.main"), time.Now())
	if !ok {
		t.Fatal("the zone without the announcement has to wait")
	}
	free()
	if _, _, ok := l.Reserve(l.ids("a.zone2"), time.Now()); ok { // It shares the receiver.
		t.Error("it doesn't wait for the end")
	}
	_, free = l.reserve(time.Now(), "a.zone2")
	free()
	l.wantDone(said, true)
	l.wantHears("one", "a.main")
}

// Another announcement waits behind the first one. Whatever begins next, a schedule must not cut it off.
func TestReserveInARow(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{4000, 60, 60}}, sim.RXS602)
	first := l.interrupt(l.interruption(60*time.Second, "a.main"))
	var second said
	var running sync.WaitGroup
	running.Go(func() { second = l.interrupt(l.interruption(60*time.Second, "a.main")) })
	l.wantDone(first, true)
	running.Wait() // Right after the first ends, a schedule could also win, and the second would wait for it.
	_, free := l.reserve(time.Now(), "a.main")
	l.wantDone(second, true)
	third := make(chan said, 1)
	running.Go(func() { third <- l.interrupt(l.interruption(60*time.Second, "a.main")) })
	l.play("one", "a.main")
	l.wantHears("one", "a.main")
	time.Sleep(100 * time.Millisecond)
	l.wantHears("one", "a.main") // Nothing begins before the end of the reservation.
	free()
	running.Wait()
	l.wantDone(<-third, true)
	l.wantHears("one", "a.main")
}

// wantChosen checks for which zones people chose something after since.
func (l *lab) wantChosen(since time.Time, want ...string) {
	l.t.Helper()
	var all []string
	for name := range l.sims {
		all = append(all, name+".main")
	}
	chosen, free := l.reserve(since, all...)
	free()
	if ids := slices.Sorted(slices.Values(l.ids(want...))); !slices.Equal(chosen, ids) {
		l.t.Errorf("chosen: %v, want %v", chosen, want)
	}
}

// Schedules must know what people chose, in yamusi or with a remote, but not what schedules and sleep timers did.
func TestChosen(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{4000, 100}}, sim.RXA6A, sim.RXS602, sim.RXS602)
	want := l.wantChosen
	begin := time.Now()
	item, auto := l.album("one"), house.ResolveAuto
	_, err := l.Play(t.Context(), PlayRequest{ZoneIDs: l.ids("a.main"), Item: item, Resolve: auto})
	must(t, err)
	_, err = l.Stop(t.Context(), StopRequest{ZoneIDs: l.ids("a.main"), Off: true, Resolve: auto})
	must(t, err)
	want(begin)

	_, err = l.Play(t.Context(), PlayRequest{ZoneIDs: l.ids("a.main"), Item: item})
	must(t, err)
	want(begin, "a.main")
	want(time.Now())

	begin = time.Now()
	_, err = l.Play(t.Context(), PlayRequest{ZoneIDs: l.ids("b.zone2"), Item: item})
	if _, isQuestion := errors.AsType[*model.Conflict](err); !isQuestion {
		t.Errorf("got %v, want a question", err)
	}
	want(begin)
	l.play("one", "b.main", "c.main")
	want(begin, "b.main", "c.main")

	// Two of three zones leave an announcement: one with the remote, and one in yamusi.
	said := l.interrupt(l.interruption(100*time.Second, "a.main", "b.main", "c.main"))
	begin = time.Now()
	l.sims["b"].SetInputByRemote("main", "hdmi1")
	l.sims["c"].SetPowerByRemote("main", false)
	l.eventually("the zones left", func() bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		return len(l.chosen) == 3 && l.chosen[l.id("b.main")].After(begin) && l.chosen[l.id("c.main")].After(begin)
	})
	l.wantDone(said, true)
	want(begin, "b.main", "c.main")
}

// Everything that people do to what zones hear counts, also if the zones stay the same.
func TestChosenWithoutNewZones(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{4000, 4000}}, sim.RXA6A, sim.RXS602, sim.RXS602)
	first := l.play("one", "a.main", "b.main")
	l.wantState(first.StreamID, model.StatePlaying, "one")
	tuner := model.PlayItem{Kind: "tuner", ID: l.id("a") + ":fm:88500"}
	for _, test := range []struct {
		name string
		do   func(resolve string) error
		want []string
	}{
		{"power", func(resolve string) error {
			_, err := l.PowerOn(t.Context(), l.ids("c.main"), resolve)
			return err
		}, []string{"c.main"}},
		{"queue", func(resolve string) error {
			_, err := l.Play(t.Context(), PlayRequest{ZoneIDs: l.ids("a.main", "b.main"), Item: l.album("one"), Mode: ModeEnd, Resolve: resolve})
			return err
		}, []string{"a.main", "b.main"}},
		{"pause", func(resolve string) error {
			_, err := l.Control(t.Context(), ControlRequest{ZoneIDs: l.ids("a.main", "b.main"), Command: CommandPause, Resolve: resolve})
			return err
		}, []string{"a.main", "b.main"}},
		{"resume", func(resolve string) error {
			_, err := l.Control(t.Context(), ControlRequest{ZoneIDs: l.ids("a.main", "b.main"), Command: CommandResume, Resolve: resolve})
			return err
		}, []string{"a.main", "b.main"}},
		{"tuner", func(resolve string) error {
			if _, err := l.Play(t.Context(), PlayRequest{ZoneIDs: l.ids("a.main"), Item: tuner, Resolve: house.ResolveAuto}); err != nil {
				return err
			}
			_, err := l.Tune(t.Context(), TuneRequest{ReceiverID: l.id("a"), ZoneIDs: l.ids("a.main"), Tuning: house.Tuning{Preset: 2}, Resolve: resolve})
			return err
		}, []string{"a.main"}},
	} {
		begin := time.Now()
		must(t, test.do(house.ResolveAuto))
		l.wantChosen(begin)
		if test.name == "pause" || test.name == "resume" { // Once more, or there is nothing left to do.
			l.control(map[string]string{"pause": CommandResume, "resume": CommandPause}[test.name], "a.main", "b.main")
			begin = time.Now()
		}
		must(t, test.do(""))
		l.wantChosen(begin, test.want...)
	}
}

// An answer adds or stops zones, or leaves them out. That is what counts, and not the selection.
func TestChosenByAnAnswer(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{4000, 4000}}, sim.RXA6A, sim.RXS602)
	for _, verb := range []string{"add", "stop"} {
		l.play("one", "a.main", "a.zone2")
		begin := time.Now()
		req := PlayRequest{ZoneIDs: l.ids("a.zone2"), Item: l.album("two"), Resolve: verb + ":" + l.id("a.main")}
		_, err := l.Play(t.Context(), req)
		must(t, err)
		l.wantChosen(begin, "a.main", "a.zone2")
	}
	begin := time.Now()
	_, err := l.Play(t.Context(), PlayRequest{ZoneIDs: l.ids("a.main", "a.zone2", "b.main"), Item: l.album("one"), Resolve: "skip:" + l.id("b.main")})
	must(t, err)
	l.wantChosen(begin, "a.main", "a.zone2")

	// Yamusi asked while nothing played. By now, the songs join what both zones hear, whatever the answer was.
	_, err = l.AllOff(t.Context())
	must(t, err)
	l.play("one", "a.main", "b.main")
	for _, answer := range []string{"skip:" + l.id("b.main"), "add:" + l.id("a.zone2")} {
		begin = time.Now()
		_, err = l.Play(t.Context(), PlayRequest{ZoneIDs: l.ids("a.main", "b.main"), Item: l.album("one"), Mode: ModeEnd, Resolve: answer})
		must(t, err)
		l.wantChosen(begin, "a.main", "b.main")
	}
}

// After an undo, only what people chose before counts.
func TestUndoIsNoChoice(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{4000, 4000}}, sim.RXS602, sim.RXS602)
	begin := time.Now()
	l.play("one", "a.main")
	mistake := l.play("two", "a.main", "b.main")
	l.wantChosen(begin, "a.main", "b.main")
	_, err := l.Undo(t.Context(), mistake.UndoID)
	must(t, err)
	l.wantHears("one", "a.main")
	l.wantChosen(begin, "a.main")

	since := time.Now()
	mistake = l.play("two", "a.main", "b.main")
	l.control(CommandPause, "a.main", "b.main") // That was about the wrong music, too.
	_, err = l.Undo(t.Context(), mistake.UndoID)
	must(t, err)
	l.wantHears("one", "a.main")
	l.wantChosen(since)
	l.wantChosen(begin, "a.main")

	mistake = l.play("two", "a.main", "b.main")
	since = time.Now()
	l.sims["b"].SetInputByRemote("main", "hdmi1")
	l.eventually("the zone left", func() bool { return !slices.Contains(l.stream(mistake.StreamID).ZoneIDs, l.id("b.main")) })
	undone := time.Now()
	_, err = l.Undo(t.Context(), mistake.UndoID)
	must(t, err)
	l.wantHears("one", "a.main")
	l.wantChosen(since, "b.main")
	l.wantChosen(undone)

	// Yamusi doesn't notice who switches from one input to another. But the undo leaves such a zone alone.
	since = time.Now()
	mistake, err = l.Play(t.Context(), PlayRequest{ZoneIDs: l.ids("b.main"), Item: model.PlayItem{Kind: "input", ID: "hdmi1"}})
	must(t, err)
	l.sims["b"].SetInputByRemote("main", "hdmi2")
	l.eventually("yamusi noticed", func() bool {
		z, err := l.house.Zone(l.id("b.main"))
		return err == nil && z.Input == "hdmi2"
	})
	_, err = l.Undo(t.Context(), mistake.UndoID)
	must(t, err)
	l.wantHears("input:hdmi2", "b.main")
	l.wantChosen(since, "b.main")

	// The undo sees that somebody used the remote a moment ago.
	since = time.Now()
	mistake = l.play("one", "b.main")
	l.sims["b"].SetInputByRemote("main", "hdmi1")
	_, err = l.Undo(t.Context(), mistake.UndoID)
	must(t, err)
	l.wantHears("input:hdmi1", "b.main")
	l.wantChosen(since, "b.main")
}

// A receiver that returns from a power cut in standby wasn't turned off by anybody.
func TestPowerCutIsNoChoice(t *testing.T) {
	for name, cut := range map[string]bool{"power cut": true, "remote": false} {
		t.Run(name, func(t *testing.T) {
			l := newLab(t, labOptions{songs: []float64{4000}}, sim.RXS602)
			out := l.play("one", "a.main")
			l.wantState(out.StreamID, model.StatePlaying, "one")
			begin := time.Now()
			if cut {
				l.sims["a"].SetOffline(true)
				l.eventually("yamusi noticed", func() bool { return l.stream(out.StreamID).Error != "" })
			}
			l.sims["a"].SetPowerByRemote("main", false)
			l.sims["a"].SetOffline(false)
			l.eventually("the music gave way", func() bool { return len(l.resumables()) == 1 })
			if cut {
				l.wantChosen(begin)
			} else {
				l.wantChosen(begin, "a.main")
			}
		})
	}
}

// slowResolver finds something only when find is closed.
type slowResolver struct {
	program *Program
	begun   chan struct{}
	find    chan struct{}
}

func (r slowResolver) Name(context.Context, model.PlayItem) (string, error) { return "Slow", nil }
func (r slowResolver) Resolve(context.Context, model.PlayItem) (*Program, error) {
	close(r.begun)
	<-r.find
	return r.program, nil
}

// Somebody chose something, and yamusi is still looking for its songs.
func TestReserveBeforeSongsAreFound(t *testing.T) {
	slow := slowResolver{program: &Program{}, begun: make(chan struct{}), find: make(chan struct{})}
	l := newLab(t, labOptions{resolvers: map[string]Resolver{"slow": slow}}, sim.RXS602, sim.RXS602)
	slow.program.TrackIDs = []string{l.songs["one"]}
	begin := time.Now()
	var running sync.WaitGroup
	running.Go(func() {
		_, err := l.Play(t.Context(), PlayRequest{ZoneIDs: l.ids("a.main"), Item: model.PlayItem{Kind: "slow", ID: "x"}})
		if err != nil {
			t.Error(err)
		}
	})
	<-slow.begun
	if _, free, ok := l.Reserve(l.ids("a.main"), begin); ok {
		free()
		t.Error("a schedule would replace what people just chose")
	}
	if _, free, ok := l.Reserve(l.ids("a.main"), time.Now()); !ok {
		t.Error("what people chose before the planned start holds it up")
	} else {
		free()
	}
	if _, free, ok := l.Reserve(l.ids("b.main"), begin); !ok {
		t.Error("other zones wait")
	} else {
		free()
	}
	close(slow.find)
	running.Wait()
	chosen, free := l.reserve(begin, "a.main", "b.main")
	free()
	if !slices.Equal(chosen, l.ids("a.main")) {
		t.Errorf("chosen: %v", chosen)
	}
}

// After the clock was set back, it doesn't show yet when people chose something. That must not hold up schedules until then.
func TestReserveAfterClockWasSetBack(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXS602)
	l.mu.Lock()
	l.choose(request{zones: l.ids("a.main"), wanted: time.Now().Add(2 * time.Hour)})
	l.mu.Unlock()
	chosen, free := l.reserve(time.Now().Add(-time.Second), "a.main")
	free()
	if len(chosen) > 0 {
		t.Errorf("chosen: %v", chosen)
	}
}

// People asked for something, such as silence, and the receivers are still working on it.
func TestReserveDuringAnAction(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXS602)
	for _, test := range []struct {
		claim claim
		ok    bool
	}{{claim{}, false}, {claim{resolve: house.ResolveAuto}, true}, {claim{polite: true}, true}} {
		begin := time.Now()
		a, err := l.begin(t.Context(), l.ids("a.main"), test.claim)
		must(t, err)
		_, free, ok := l.Reserve(l.ids("a.main"), begin)
		if ok {
			free()
		}
		if ok != test.ok {
			t.Errorf("%+v: got %v", test.claim, ok)
		}
		a.end()
		_, free = l.reserve(begin, "a.main")
		free()
	}
}

// TestRemoteDuringAnUndo: a zone is about to go back to music that still plays, but somebody chooses something else there.
func TestRemoteDuringAnUndo(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{2000, 2000}}, sim.RXS602, sim.RXS602, sim.RXS602)
	l.play("one", "a.main", "b.main", "c.main")
	l.wantHears("one", "a.main", "b.main", "c.main")
	out := l.play("two", "b.main", "c.main")
	l.wantHears("two", "b.main", "c.main")
	for _, r := range l.sims {
		r.ForgetCalls()
		r.ChangeQuirks(func(q *sim.Quirks) { q.Delay = 50 * time.Millisecond }) // Or it comes too late.
	}
	var pressed sync.WaitGroup
	defer pressed.Wait()
	pressed.Go(func() {
		for t.Context().Err() == nil { // The group of the second song ends before b and c join the first one again.
			if len(l.sims["b"].CallsTo("dist/stopDistribution"))+len(l.sims["c"].CallsTo("dist/stopDistribution")) > 0 {
				l.sims["b"].SetInputByRemote("main", "hdmi1")
				return
			}
			time.Sleep(time.Millisecond)
		}
	})
	_, err := l.Undo(t.Context(), out.UndoID)
	must(t, err)
	l.wantHears("one", "a.main", "c.main")
	l.wantHears("input:hdmi1", "b.main")
}

// TestVolumesComeBackBehindANewerRequest: somebody starts something slow during an announcement, and then something else. That
// ends everything that waits for the first one, but the volume must still go back.
func TestVolumesComeBackBehindANewerRequest(t *testing.T) {
	begun, goOn := make(chan struct{}), make(chan struct{})
	slow := ResolverFunc(func(context.Context, model.PlayItem) (*Program, error) {
		return &Program{Input: "net_radio", Then: func(context.Context, house.Route) error {
			close(begun)
			<-goOn
			return nil
		}}, nil
	})
	l := newLab(t, labOptions{songs: []float64{4000, 4000}, resolvers: map[string]Resolver{"slow": slow}}, sim.RXA6A)
	l.play("one", "a.main")
	before := l.volume("a.main")
	announcement := l.interrupt(l.interruption(4000*time.Second, "a.main"))
	if l.volume("a.main") == before {
		t.Fatal("the announcement is as loud as the music")
	}
	results := make(chan error, 2)
	play := func(item model.PlayItem) {
		_, err := l.Play(t.Context(), PlayRequest{ZoneIDs: l.ids("a.main"), Item: item})
		results <- err
	}
	waiting := func(what string, ok func() bool) {
		l.eventually(what, func() bool {
			l.mu.Lock()
			defer l.mu.Unlock()
			return ok()
		})
	}
	go play(model.PlayItem{Kind: "slow", ID: "1"})
	<-begun
	var back *action
	waiting("the zones wait to go back", func() bool {
		if len(l.actions) == 2 {
			back = l.actions[1]
		}
		return back != nil
	})
	go play(l.album("one"))
	waiting("the song ends that wait", func() bool { return !slices.Contains(l.actions, back) })
	close(goOn)
	<-results
	<-results
	l.wantDone(announcement, false)
	l.wantLevel(before, "a.main")
	l.wantHears("one", "a.main")
	waiting("nothing is left of it", func() bool { return len(l.interruptions) == 0 })
}
