package player

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/house"
	"github.com/ethanpil/yamusi/internal/media"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/sim"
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
