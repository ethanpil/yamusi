package player

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/house"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/sim"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

// sleepAfterSong is "End of song".
func (l *lab) sleepAfterSong(zones ...string) {
	l.t.Helper()
	must(l.t, l.house.SleepAfterSong(l.t.Context(), l.ids(zones...), 0))
}

func (l *lab) wantOff(zones ...string) {
	l.t.Helper()
	for _, zone := range zones {
		l.eventually(zone+" is off", func() bool { return !l.zone(zone).On })
		l.eventually("its timer is over", func() bool { return !l.sleeps(zone) })
	}
}

// sleeps reports whether a zone has a timer.
func (l *lab) sleeps(zone string) bool {
	z, err := l.house.Zone(l.id(zone))
	must(l.t, err)
	return z.SleepAt != nil
}

// handedOut waits until the receiver knows the next song.
func (l *lab) handedOut(id, want string) {
	l.t.Helper()
	l.eventually("the receiver gets "+want+" as the next song", func() bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		s := l.find(id)
		if s == nil || s.telling {
			return false
		}
		if s.next == nil {
			return want == ""
		}
		at, ok := s.queue.find(s.next.Entry)
		return ok && s.queue.entries[at].Track == l.songs[want]
	})
}

func (l *lab) neverPlayed(song string, names ...string) {
	l.t.Helper()
	for _, name := range names {
		if got := l.starts(name); slices.Contains(got, song) {
			l.t.Errorf("%s fetched %q", name, got)
		}
	}
}

func TestSleepAfterSong(t *testing.T) {
	// 60 seconds of music take 3.
	setup := func(t *testing.T, zones ...string) (*lab, string) {
		l := newLab(t, labOptions{songs: []float64{60, 60, 60}}, sim.RXA6A, sim.RXS602)
		out := l.play("one", zones...)
		l.wantHears("one", zones...)
		l.wantState(out.StreamID, model.StatePlaying, "one")
		return l, out.StreamID
	}
	t.Run("the next song was handed out", func(t *testing.T) {
		l, id := setup(t, "a.main", "b.main")
		l.handedOut(id, "two")
		l.sleepAfterSong("a.main", "b.main")
		l.handedOut(id, "")
		z, _ := l.house.Zone(l.id("a.main"))
		if !z.SleepAfterSong || !z.Power {
			t.Errorf("zone: %+v", z)
		}
		began := time.Now()
		l.wantOff("a.main", "b.main")
		if time.Since(began) < time.Second {
			t.Error("the song didn't end")
		}
		l.neverPlayed("two", "a", "b")
		l.eventually("the stream ends", func() bool { return len(l.streams()) == 0 })
		if len(l.resumables())+len(l.Notices()) != 0 {
			t.Errorf("left: %+v, %+v", l.resumables(), l.Notices())
		}
		page, err := l.store.RecentlyPlayed(t.Context(), storeAll)
		must(t, err)
		if len(page.Items) != 1 {
			t.Errorf("recorded %+v", page.Items)
		}
		l.wantPolite()
	})
	t.Run("ended at the last moment", func(t *testing.T) {
		l, id := setup(t, "a.main")
		l.sleepAfterSong("a.main")
		l.handedOut(id, "")
		must(t, l.house.SetSleep(t.Context(), l.ids("a.main"), 0))
		l.handedOut(id, "two")
		l.wantHears("two", "a.main")
		if n := len(l.sims["a"].CallsTo("AVTransport/Play")); n != 1 {
			t.Errorf("%d starts, so there was a gap", n)
		}
	})
	t.Run("a later timer", func(t *testing.T) {
		l, id := setup(t, "a.main")
		must(t, l.house.SleepAfterSong(t.Context(), l.ids("a.main"), 60))
		l.wantState(id, model.StatePlaying, "two")
		if !l.sleeps("a.main") {
			t.Error("the timer is lost")
		}
	})
	t.Run("only some zones", func(t *testing.T) {
		for _, tired := range []string{"a.main", "b.main"} { // One of them leads.
			t.Run(tired, func(t *testing.T) {
				l, id := setup(t, "a.main", "b.main")
				awake := map[string]string{"a.main": "b.main", "b.main": "a.main"}[tired]
				l.sleepAfterSong(tired)
				l.handedOut(id, "")
				l.wantOff(tired)
				l.wantHears("two", awake)
				s := l.wantState(id, model.StatePlaying, "two")
				if !slices.Equal(s.ZoneIDs, l.ids(awake)) {
					t.Errorf("stream: %+v", s)
				}
				l.wantHears("three", awake)
			})
		}
	})
	t.Run("repeat one", func(t *testing.T) {
		l, id := setup(t, "a.main")
		must(t, l.SetRepeat(l.edit(id), model.RepeatOne))
		l.sleepAfterSong("a.main")
		l.wantOff("a.main")
		if got := l.starts("a"); len(got) != 1 {
			t.Errorf("fetched %q", got)
		}
	})
	t.Run("the last song", func(t *testing.T) {
		l := newLab(t, labOptions{songs: []float64{60}}, sim.RXS602)
		l.wantState(l.play("one", "a.main").StreamID, model.StatePlaying, "one")
		l.sleepAfterSong("a.main")
		l.wantOff("a.main")
	})
	t.Run("skipped", func(t *testing.T) {
		l, id := setup(t, "a.main")
		l.sleepAfterSong("a.main")
		l.control(CommandNext, "a.main")
		l.wantHears("two", "a.main")
		l.wantState(id, model.StatePlaying, "two")
		if !l.sleeps("a.main") {
			t.Error("the timer is lost")
		}
		l.wantOff("a.main")
		l.neverPlayed("three", "a")
	})
	t.Run("something else is played", func(t *testing.T) {
		l, _ := setup(t, "a.main")
		l.sleepAfterSong("a.main")
		l.play("two", "a.main")
		l.wantHears("two", "a.main")
		if l.sleeps("a.main") {
			t.Error("the timer goes on")
		}
		l.wantHears("three", "a.main")
	})
	t.Run("a zone joins", func(t *testing.T) {
		l, id := setup(t, "a.main")
		l.sleepAfterSong("a.main")
		_, err := l.Join(t.Context(), JoinRequest{StreamID: id, ZoneIDs: l.ids("b.main")})
		must(t, err)
		if !l.sleeps("a.main") {
			t.Error("the timer is lost")
		}
		l.wantOff("a.main")
		l.wantHears("two", "b.main")
	})
	t.Run("an input", func(t *testing.T) {
		l, _ := setup(t, "a.main")
		l.sims["b"].SetPowerByRemote("main", true)
		l.sims["b"].SetInputByRemote("main", "hdmi1")
		l.eventually("the house knows it", func() bool {
			z, _ := l.house.Zone(l.id("b.main"))
			return z.Power && z.Input == "hdmi1"
		})
		l.sleepAfterSong("b.main")
		l.wantOff("b.main")
	})
	// Whoever switches the zone while the timer waits is awake.
	for name, choose := range map[string]func(*sim.Receiver){
		"an input with the remote": func(r *sim.Receiver) { r.SetInputByRemote("main", "aux") },
		"another app":              func(r *sim.Receiver) { r.PlayByOtherApp("main", "spotify", "Song", time.Hour) },
	} {
		t.Run(name, func(t *testing.T) {
			for _, zones := range [][]string{{"b.main"}, {"a.main", "b.main"}} {
				t.Run(fmt.Sprint(zones), func(t *testing.T) {
					l, _ := setup(t, zones...)
					l.sleepAfterSong("b.main")
					choose(l.sims["b"])
					l.eventually("the timer is over", func() bool { return !l.sleeps("b.main") })
					time.Sleep(500 * time.Millisecond)
					if !l.zone("b.main").On {
						t.Error("the zone went off")
					}
				})
			}
		})
	}
	t.Run("the receiver doesn't forget the next song", func(t *testing.T) {
		l, id := setup(t, "a.main")
		l.handedOut(id, "two")
		l.sims["a"].Refuse("AVTransport/SetNextAVTransportURI", yxc.CodeInternalError, -1)
		l.sleepAfterSong("a.main")
		l.wantOff("a.main")
		l.neverPlayed("three", "a")
	})
}

// A zone that loses its network for a moment hears the rest of the song, too.
func TestSleepAfterSongWithoutNetwork(t *testing.T) {
	setup := func(t *testing.T) (*lab, string) {
		l := newLab(t, labOptions{songs: []float64{100, 200}}, sim.RXA6A, sim.RXS602)
		id := l.play("one", "a.main", "b.main").StreamID
		l.wantHears("one", "a.main", "b.main")
		l.wantState(id, model.StatePlaying, "one")
		l.sleepAfterSong("b.main")
		l.sims["b"].SetOffline(true)
		l.eventually("the zone is missing", func() bool { return len(l.stream(id).ZoneIDs) == 1 })
		return l, id
	}
	t.Run("back during the song", func(t *testing.T) {
		l, id := setup(t)
		l.sims["b"].SetOffline(false)
		l.eventually("the zone is back", func() bool { return len(l.stream(id).ZoneIDs) == 2 })
		l.wantHears("one", "b.main")
		if !l.sleeps("b.main") {
			t.Error("the timer is lost")
		}
		l.wantOff("b.main")
		l.wantHears("two", "a.main")
	})
	t.Run("back after it", func(t *testing.T) {
		l, id := setup(t)
		l.wantState(id, model.StatePlaying, "two")
		l.sims["b"].SetOffline(false)
		l.wantOff("b.main")
		if title := l.stream(id).Now.Title; title != "two" {
			t.Errorf("it waited for %q", title)
		}
	})
}

// A paused song must not keep zones on forever.
func TestSleepAfterPausedSong(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{400, 400}}, sim.RXS602)
	id := l.play("one", "a.main").StreamID
	l.wantState(id, model.StatePlaying, "one")
	l.sleepAfterSong("a.main")
	l.control(CommandPause, "a.main")
	l.settled(id)
	time.Sleep(3 * time.Second / speed * 10)
	if !l.zone("a.main").On || !l.sleeps("a.main") {
		t.Fatal("it went off at once")
	}
	l.control(CommandResume, "a.main")
	l.wantState(id, model.StatePlaying, "one")
	l.control(CommandPause, "a.main")
	l.settled(id)
	l.mu.Lock()
	l.find(id).posAt = time.Now().Add(-maxPaused)
	l.mu.Unlock()
	l.wantOff("a.main")
}

// The song goes on after an announcement, and the timer still waits for it.
func TestSleepAfterInterruptedSong(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{200, 20, 200}}, sim.RXS602)
	id := l.play("one", "a.main").StreamID
	l.wantState(id, model.StatePlaying, "one")
	l.sleepAfterSong("a.main")
	said := l.interrupt(l.interruption(20*time.Second, "a.main"))
	l.wantHears("two", "a.main")
	l.wantDone(said, true)
	if !l.sleeps("a.main") {
		t.Error("the timer is lost")
	}
	l.wantHears("one", "a.main")
	l.wantOff("a.main")
	l.eventually("the stream ends", func() bool { return len(l.streams()) == 0 })
}

// Yamusi can restart while a timer waits.
func TestSleepAfterSongAndRestart(t *testing.T) {
	for name, away := range map[string]time.Duration{"during the song": 0, "over by then": 3 * time.Second} {
		t.Run(name, func(t *testing.T) {
			l := newLab(t, labOptions{songs: []float64{100, 100}}, sim.RXS602)
			id := l.play("one", "a.main").StreamID
			l.wantState(id, model.StatePlaying, "one")
			l.sleepAfterSong("a.main")
			l.handedOut(id, "")
			time.Sleep(300 * time.Millisecond) // The house notes the end.
			l.stop()
			time.Sleep(away * 2)
			l.open(labOptions{})
			l.wantOff("a.main")
			l.neverPlayed("two", "a")
		})
	}
}

func TestSongEnds(t *testing.T) {
	now := time.Now()
	queue := newQueue([]string{"one", "two"}, 0, false)
	tests := map[string]struct {
		stream stream
		want   time.Duration
		none   bool
	}{
		"plays":                {stream: stream{queue: queue, status: model.StatePlaying, goal: point{playing: true}, posAt: now, pos: 10 * time.Second, length: time.Minute}, want: 50 * time.Second},
		"a station":            {stream: stream{status: model.StatePlaying, goal: point{playing: true}}, none: true},
		"paused":               {stream: stream{queue: queue, status: model.StatePaused, posAt: now.Add(-time.Minute), length: time.Minute}, want: maxPaused - time.Minute},
		"paused long ago":      {stream: stream{queue: queue, status: model.StatePaused, posAt: now.Add(-time.Hour), length: time.Minute}, none: true},
		"no length":            {stream: stream{queue: queue, status: model.StatePlaying, goal: point{playing: true}, began: now.Add(-time.Minute)}, want: maxUnknown - time.Minute},
		"no length, for hours": {stream: stream{queue: queue, status: model.StatePlaying, goal: point{playing: true}, began: now.Add(-time.Hour)}, none: true},
		"after a restart":      {stream: stream{queue: queue, recovering: true, status: model.StatePaused, goal: point{playing: true}, posAt: now.Add(-time.Hour), length: time.Minute}, want: time.Minute - time.Hour},
	}
	for name, c := range tests {
		t.Run(name, func(t *testing.T) {
			p := &Player{now: func() time.Time { return now }, speed: 1}
			c.stream.route = house.Route{ZoneIDs: []string{"a.main", "a.zone2", "b.main"}}
			c.stream.nodding = []string{"b.main"}
			p.streams = []*stream{&c.stream}
			got := p.SongEnds([]string{"a.main", "b.main", "c.main"})
			want := fmt.Sprint(map[string]time.Time{"a.main": now.Add(c.want)})
			if c.none {
				want = fmt.Sprint(map[string]time.Time{})
			}
			if fmt.Sprint(got) != want {
				t.Errorf("got %v, want %v", got, want)
			}
		})
	}
}
