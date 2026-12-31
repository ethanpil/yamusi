package player

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/house"
	"github.com/ethanpil/yamusi/internal/media"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/sim"
	"github.com/ethanpil/yamusi/internal/musiccast/upnp"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
	"github.com/ethanpil/yamusi/internal/store"
)

func TestGivesWay(t *testing.T) {
	setup := func(t *testing.T, zones ...string) (*lab, string) {
		l := newLab(t, labOptions{songs: []float64{400, 400}}, sim.RXA6A, sim.RXS602)
		out := l.play("one", zones...)
		l.wantHears("one", zones...)
		l.wantState(out.StreamID, model.StatePlaying, "one")
		return l, out.StreamID
	}
	// quiet checks that yamusi doesn't fight.
	quiet := func(l *lab, name string) {
		l.t.Helper()
		l.sims[name].ForgetCalls()
		time.Sleep(400 * time.Millisecond)
		for _, c := range l.sims[name].Calls() {
			for _, bad := range []string{"SetAVTransportURI", "AVTransport/Play", "setInput", "setPower", "setPlayback"} {
				if len(l.sims[name].CallsTo(bad)) > 0 {
					l.t.Fatalf("yamusi fights back: %+v", c)
				}
			}
		}
	}

	t.Run("another input", func(t *testing.T) {
		l, id := setup(t, "a.main")
		l.sims["a"].SetInputByRemote("main", "hdmi2")
		r := l.wantParked("one", "Main (RX-A6A) switched to HDMI2")
		if r.ID != id || l.owned() != 0 {
			t.Errorf("resumable %+v, streams %+v", r, l.streams())
		}
		quiet(l, "a")
		l.wantHears("input:hdmi2", "a.main")
		out, err := l.Resume(t.Context(), ResumeRequest{ID: r.ID})
		must(t, err)
		if s := l.wantState(out.StreamID, model.StatePlaying, "one"); s.ID != id || len(l.resumables()) != 0 {
			t.Errorf("resumed %+v", s)
		}
		l.wantHears("one", "a.main")
		_, err = l.Undo(t.Context(), out.UndoID)
		must(t, err)
		l.wantHears("input:hdmi2", "a.main")
		if left := l.resumables(); len(left) != 1 || left[0].ID != id || l.owned() != 0 {
			t.Errorf("after undo: %+v, %+v", left, l.streams())
		}
	})
	t.Run("turned off", func(t *testing.T) {
		l, _ := setup(t, "a.main", "b.main")
		l.sims["a"].SetPowerByRemote("main", false)
		l.sims["b"].SetPowerByRemote("main", false)
		l.eventually("the stream gives way", func() bool { return len(l.resumables()) == 1 })
		quiet(l, "a")
		quiet(l, "b")
		// Resume in the zone where it is pressed.
		l.control(CommandResume, "b.main")
		l.wantHears("one", "b.main")
		if l.zone("a.main").On {
			t.Error("the other zone is on, too")
		}
	})
	t.Run("another app", func(t *testing.T) {
		l, _ := setup(t, "a.main", "b.main")
		l.sims["a"].PlayByOtherApp("main", "spotify", "Song", time.Hour)
		l.eventually("the music goes on in the other zone or gives way", func() bool { return l.zone("a.main").Hears == "Song" })
		l.wantHears("one", "b.main")
		l.wantHears("Song", "a.main")
		if n := l.owned(); n != 1 || len(l.resumables()) != 0 {
			t.Errorf("streams %+v", l.streams())
		}
	})
	t.Run("another app on the same input", func(t *testing.T) {
		l, _ := setup(t, "a.main")
		found, err := upnp.NewFinder(nil).Describe(t.Context(), l.sims["a"].Addr())
		must(t, err)
		other, err := l.media.Track(t.Context(), media.TrackRequest{TrackID: l.songs["two"], Tag: "other"})
		must(t, err)
		app := upnp.NewTransport(found.AVTransport)
		must(t, app.SetURI(t.Context(), upnp.Media{URL: other.URL, MIME: other.MIME, Title: "Song"}))
		must(t, app.Play(t.Context()))
		l.wantParked("one", "Another app plays in Main (RX-A6A)")
		quiet(l, "a")
	})
	t.Run("a linked zone leaves", func(t *testing.T) {
		l, id := setup(t, "a.main", "b.main")
		l.sims["b"].SetInputByRemote("main", "hdmi1")
		l.eventually("the zone is gone", func() bool { return len(l.stream(id).ZoneIDs) == 1 })
		quiet(l, "b")
		l.wantHears("one", "a.main")
		l.wantHears("input:hdmi1", "b.main")
	})
	t.Run("the leader leaves", func(t *testing.T) {
		l, id := setup(t, "a.main", "b.main")
		l.eventually("it plays a while", func() bool {
			return l.sims["a"].State().Player.Position+l.sims["b"].State().Player.Position > 5*time.Second
		})
		leader, other := "a", "b"
		if l.sims["b"].State().Player.URL != "" {
			leader, other = other, leader
		}
		l.sims[leader].SetInputByRemote("main", "hdmi1")
		l.eventually("the music moves", func() bool {
			return l.song(l.sims[other].State().Player.URL) == "one" && len(l.stream(id).ZoneIDs) == 1
		})
		l.wantHears("one", other+".main")
		l.wantHears("input:hdmi1", leader+".main")
		if s := l.wantState(id, model.StatePlaying, "one"); s.Position < 1 {
			t.Errorf("began anew: %+v", s)
		}

		quiet(l, leader)
	})
	t.Run("one zone of a receiver leaves", func(t *testing.T) {
		l, id := setup(t, "a.main", "a.zone2")
		l.sims["a"].SetPowerByRemote("main", false)
		l.eventually("the zone is gone", func() bool { return len(l.stream(id).ZoneIDs) == 1 })
		l.wantHears("one", "a.zone2")
		quiet(l, "a")
	})
	t.Run("pause and play on the remote", func(t *testing.T) {
		l, id := setup(t, "a.main", "b.main")
		for range 3 {
			l.settled(id)
			l.sims["a"].PressByRemote(yxc.PlaybackPause)
			l.wantState(id, model.StatePaused, "one")
			quiet(l, "a")
			at := l.stream(id).Position
			l.sims["a"].PressByRemote(yxc.PlaybackPlay)
			if s := l.wantState(id, model.StatePlaying, "one"); s.Position < at-2 {
				t.Errorf("went back from %v to %v", at, s.Position)
			}
			l.wantHears("one", "a.main", "b.main")
		}
		if len(l.resumables()) != 0 {
			t.Errorf("resumables %+v", l.resumables())
		}
	})
	t.Run("stop on the remote", func(t *testing.T) {
		l, id := setup(t, "a.main")
		l.sims["a"].PressByRemote(yxc.PlaybackStop)
		l.wantState(id, model.StatePaused, "one")
		quiet(l, "a")
		l.control(CommandResume, "a.main")
		l.wantHears("one", "a.main")
		l.wantState(id, model.StatePlaying, "one")
	})
	t.Run("while paused", func(t *testing.T) {
		l, _ := setup(t, "a.main")
		l.control(CommandPause, "a.main")
		l.eventually("it is quiet", func() bool { return l.zone("a.main").Hears == "" })
		l.sims["a"].SetInputByRemote("main", "hdmi2")
		l.wantParked("one", "Main (RX-A6A) switched to HDMI2")
	})
	t.Run("dismissed", func(t *testing.T) {
		l, _ := setup(t, "a.main")
		l.sims["a"].SetPowerByRemote("main", false)
		r := l.wantParked("one", "Main (RX-A6A) was turned off")
		must(t, l.Dismiss(r.ID))
		if len(l.resumables()) != 0 {
			t.Error("it is still there")
		}
		if err := l.Dismiss(r.ID); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("dismissed twice: %v", err)
		}
	})
}

func TestRemoteInputWhileStarting(t *testing.T) {
	for _, after := range []time.Duration{0, 20 * time.Millisecond, 60 * time.Millisecond, 120 * time.Millisecond} {
		t.Run(after.String(), func(t *testing.T) {
			l := newLab(t, labOptions{songs: []float64{400, 400}, change: func(_ string, o *sim.Options) {
				o.StartDelay, o.Quirks.Delay = 80*time.Millisecond, 5*time.Millisecond
			}}, sim.RXS602)
			l.play("one", "a.main")
			time.Sleep(after)
			l.sims["a"].SetInputByRemote("main", "hdmi1")
			l.eventually("the stream gives way", func() bool { return len(l.resumables()) == 1 && l.owned() == 0 })
			l.wantHears("input:hdmi1", "a.main")
			l.wantPolite()
		})
	}
}

// TestGroupEndsBeforeItsLeader: whoever reads the leader while somebody turns it off can see that the group is gone, but the
// zone still on. The other zone goes on all the same.
func TestGroupEndsBeforeItsLeader(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXS602, sim.RXS602)
	id := l.play("one", "a.main", "b.main").StreamID
	l.wantState(id, model.StatePlaying, "one")
	l.mu.Lock()
	s := l.find(id)
	leader, other := "a", "b"
	if s.route.LeaderZoneID != l.id("a.main") {
		leader, other = other, leader
	}
	s.miss(l.id(other+".main"), l.now())
	l.setZones(s, l.ids(leader+".main"))
	l.sims[leader].SetPowerByRemote("main", false)
	l.mu.Unlock()
	l.eventually("the music goes on in the other zone", func() bool {
		return l.song(l.zone(other+".main").Hears) == "one" && !l.zone(leader+".main").On
	})
	l.wantState(id, model.StatePlaying, "one")
}

func TestReceiverGoesOffline(t *testing.T) {
	t.Run("and comes back", func(t *testing.T) {
		l := newLab(t, labOptions{songs: []float64{4000, 400}, pace: func(p *pace) { p.grace = 20 * time.Second }}, sim.RXS602)
		out := l.play("one", "a.main")
		l.wantState(out.StreamID, model.StatePlaying, "one")
		l.sims["a"].SetOffline(true)
		l.eventually("people are told", func() bool { return l.stream(out.StreamID).Error == "RX-S602 doesn't answer." })
		at := l.stream(out.StreamID)
		if at.State != model.StateLoading {
			t.Errorf("state %s", at.State)
		}
		time.Sleep(300 * time.Millisecond)
		l.sims["a"].SetOffline(false)
		s := l.wantState(out.StreamID, model.StatePlaying, "one")
		if s.Error != "" || s.Position < at.Position-2 {
			t.Errorf("goes on as %+v after %v", s, at.Position)
		}
		l.wantHears("one", "a.main")
	})
	t.Run("for good", func(t *testing.T) {
		l := newLab(t, labOptions{songs: []float64{400, 400}, pace: func(p *pace) { p.grace = time.Second }}, sim.RXS602)
		l.play("one", "a.main")
		l.wantHears("one", "a.main")
		l.sims["a"].SetOffline(true)
		l.wantParked("one", "RX-S602 doesn't answer")
	})
	t.Run("the leader", func(t *testing.T) {
		l := newLab(t, labOptions{songs: []float64{4000, 400}, pace: func(p *pace) { p.grace = 20 * time.Second }}, sim.RXA6A, sim.RXS602, sim.RXS602)
		out := l.play("one", "a.main", "b.main", "c.main")
		l.wantHears("one", "a.main", "b.main", "c.main")
		l.wantState(out.StreamID, model.StatePlaying, "one")
		l.mu.Lock()
		lead := l.find(out.StreamID).route.ReceiverID
		l.mu.Unlock()
		var leader string
		others := []string{"a.main", "b.main", "c.main"}
		for name, r := range l.sims {
			if r.DeviceID() == lead {
				leader = name
				others = slices.DeleteFunc(others, func(z string) bool { return z == name+".main" })
			}
		}
		l.sims[leader].SetOffline(true)
		l.eventually("the others go on", func() bool {
			s := l.stream(out.StreamID)
			return s.State == model.StatePlaying && len(s.ZoneIDs) == 2 && s.Error == ""
		})
		l.wantHears("one", others...)
		l.sims[leader].SetOffline(false)
		l.eventually("the third is back", func() bool { return len(l.stream(out.StreamID).ZoneIDs) == 3 })
		l.wantHears("one", "a.main", "b.main", "c.main")
	})
	t.Run("a linked one", func(t *testing.T) {
		l := newLab(t, labOptions{songs: []float64{4000, 400}, pace: func(p *pace) { p.grace = 20 * time.Second }}, sim.RXA6A, sim.RXS602)
		out := l.play("one", "a.main", "b.main")
		l.wantHears("one", "a.main", "b.main")
		client := "b"
		if l.sims["b"].State().Player.URL != "" {
			client = "a"
		}
		l.sims[client].SetOffline(true)
		l.eventually("the other goes on", func() bool { return len(l.stream(out.StreamID).ZoneIDs) == 1 })
		l.sims[client].SetOffline(false)
		l.eventually("it is back", func() bool { return len(l.stream(out.StreamID).ZoneIDs) == 2 })
		l.wantHears("one", "a.main", "b.main")
	})
}

// TestLostZoneHearsSomethingElse: a zone that lost its network was linked to another receiver since, so it doesn't wait anymore.
func TestLostZoneHearsSomethingElse(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602, sim.RXS602)
	out := l.play("one", "a.main")
	l.wantHears("one", "a.main")
	_, err := l.house.Connect(t.Context(), house.ConnectRequest{ZoneIDs: l.ids("b.main", "c.main"), Input: yxc.InputTuner, ReceiverID: l.id("c")})
	must(t, err)
	if input := l.zone("b.main").Input; input != yxc.InputMCLink {
		t.Fatalf("b is on %q, want a link", input)
	}
	receiver, err := l.house.Player(l.id("a"))
	must(t, err)
	l.mu.Lock()
	defer l.mu.Unlock()
	s := l.find(out.StreamID)
	s.miss(l.id("b.main"), l.now().Add(-3*l.pace.tick))
	l.rejoinLost(s, receiver.Last())
	if s.busy > 0 || len(s.lost) > 0 {
		t.Error("yamusi takes the zone back")
	}
}

func TestRestart(t *testing.T) {
	restart := func(l *lab, meanwhile func()) {
		l.t.Helper()
		l.stop()
		if meanwhile != nil {
			meanwhile()
		}
		l.open(labOptions{})
		l.eventually("the streams are sorted out", func() bool {
			l.mu.Lock()
			defer l.mu.Unlock()
			return !slices.ContainsFunc(l.Player.streams, func(s *stream) bool { return s.recovering })
		})
	}
	songs := []float64{120, 120, 120}
	t.Run("the music goes on", func(t *testing.T) {
		l := newLab(t, labOptions{songs: songs}, sim.RXA6A, sim.RXS602)
		out := l.play("two", "a.main", "b.main")
		must(t, l.SetRepeat(l.edit(out.StreamID), model.RepeatAll))
		l.wantState(out.StreamID, model.StatePlaying, "two")
		l.wantHears("two", "b.main")
		fetched := len(l.starts("a")) + len(l.starts("b"))
		restart(l, nil)
		s := l.wantState(out.StreamID, model.StatePlaying, "two")
		if len(s.ZoneIDs) != 2 || s.Queue.Repeat != model.RepeatAll || s.Queue.Length != 3 || len(l.resumables()) != 0 {
			t.Errorf("after the restart: %+v, %+v", s, l.resumables())
		}
		if n := len(l.starts("a")) + len(l.starts("b")); n != fetched {
			t.Errorf("it was started again")
		}
		l.wantHears("three", "a.main", "b.main")
		l.wantHears("one", "a.main", "b.main")
	})
	t.Run("the next song began meanwhile", func(t *testing.T) {
		l := newLab(t, labOptions{songs: []float64{80, 120, 400}}, sim.RXS602)
		out := l.play("one", "a.main")
		l.eventually("the next song is known", func() bool { return l.sims["a"].State().Player.NextURL != "" })
		time.Sleep(50 * time.Millisecond)
		restart(l, func() { l.wantHears("two", "a.main") })
		l.wantState(out.StreamID, model.StatePlaying, "two")
		l.wantHears("three", "a.main")
	})
	t.Run("it ended meanwhile", func(t *testing.T) {
		l := newLab(t, labOptions{songs: songs}, sim.RXS602)
		l.play("two", "a.main")
		l.wantHears("two", "a.main")
		time.Sleep(300 * time.Millisecond)
		restart(l, func() { l.sims["a"].PressByRemote(yxc.PlaybackStop) })
		l.wantParked("two", "Yamusi restarted")
		l.control(CommandResume, "a.main")
		l.wantHears("two", "a.main")
		// What can be resumed survives another restart.
		l.sims["a"].SetPowerByRemote("main", false)
		l.wantParked("two", "Main was turned off")
		restart(l, nil)
		l.wantParked("two", "Main was turned off")
	})
	t.Run("paused", func(t *testing.T) {
		l := newLab(t, labOptions{songs: songs}, sim.RXS602)
		out := l.play("two", "a.main")
		l.wantState(out.StreamID, model.StatePlaying, "two")
		l.control(CommandPause, "a.main")
		l.settled(out.StreamID)
		restart(l, nil)
		l.wantState(out.StreamID, model.StatePaused, "two")
		l.control(CommandResume, "a.main")
		l.wantHears("two", "a.main")
	})
	t.Run("the receiver is away", func(t *testing.T) {
		l := newLab(t, labOptions{songs: songs}, sim.RXS602)
		l.play("two", "a.main")
		l.wantHears("two", "a.main")
		restart(l, func() { l.sims["a"].SetOffline(true) })
		l.wantParked("two", "RX-S602 doesn't answer")
	})
	t.Run("another input", func(t *testing.T) {
		l := newLab(t, labOptions{songs: songs}, sim.RXS602)
		l.play("two", "a.main")
		l.wantHears("two", "a.main")
		restart(l, func() { l.sims["a"].SetInputByRemote("main", "hdmi1") })
		l.eventually("it can be resumed", func() bool { return len(l.resumables()) == 1 && l.owned() == 0 })
		l.wantHears("input:hdmi1", "a.main")
	})
}

func TestLiveAndAnnouncement(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{4000, 100}}, sim.RXA6A, sim.RXS602)
	first := l.play("one", "a.main", "b.main")
	l.wantState(first.StreamID, model.StatePlaying, "one")

	program := func(kind string, length time.Duration, song string) *Program {
		return &Program{Live: &Live{
			Now: model.NowPlaying{Kind: kind, Title: "Dinner"}, Duration: length,
			Media: func(ctx context.Context, r LiveRequest) (media.Item, error) {
				return l.media.Track(ctx, media.TrackRequest{ReceiverHost: r.ReceiverHost, TrackID: l.songs[song], Listeners: r.Listeners, Tag: r.Tag})
			},
		}}
	}
	// The announcement is a song here, 100 seconds long.
	said, err := l.Play(t.Context(), PlayRequest{ZoneIDs: l.ids("a.main", "b.main"), Item: model.PlayItem{Kind: "announcement"}, Program: program("announcement", 100*time.Second, "two")})
	must(t, err)
	l.wantHears("two", "a.main", "b.main")
	s := l.wantState(said.StreamID, model.StatePlaying, "Dinner")
	if s.CanSkip || s.CanSeek || s.Queue != nil {
		t.Errorf("announcement %+v", s)
	}
	must(t, l.Wait(t.Context(), said.StreamID))
	_, err = l.Undo(t.Context(), said.UndoID)
	must(t, err)
	l.wantHears("one", "a.main", "b.main")
	l.wantState(first.StreamID, model.StatePlaying, "one")

	// A station has no end, and pausing it is a stop.
	station, err := l.Play(t.Context(), PlayRequest{ZoneIDs: l.ids("a.main"), Item: model.PlayItem{Kind: "station", ID: "7"}, Program: program("station", 0, "two")})
	must(t, err)
	l.wantHears("two", "a.main")
	l.wantHears("one", "b.main")
	l.wantState(station.StreamID, model.StatePlaying, "Dinner")
	l.mu.Lock()
	tag := l.find(station.StreamID).now.Tag
	l.mu.Unlock()
	l.SetTitle(media.Fetch{Tag: tag}, "Paper Moons - Rain")
	if got := l.stream(station.StreamID).Now; got.Title != "Dinner" || got.Artist != "Paper Moons - Rain" {
		t.Errorf("now %+v", got)
	}
	if _, err := l.Play(t.Context(), PlayRequest{ZoneIDs: l.ids("a.main"), Item: l.album("one"), Mode: ModeEnd}); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("queued behind a station: %v", err)
	}
	l.control(CommandPause, "a.main")
	l.wantState(station.StreamID, model.StatePaused, "Dinner")
	l.wantHears("", "a.main")
	l.control(CommandResume, "a.main")
	l.wantHears("two", "a.main")
	if _, err := l.Control(t.Context(), ControlRequest{ZoneIDs: l.ids("a.main"), Command: CommandNext}); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("skipped a station: %v", err)
	}
	// It connects again when it breaks off.
	fetched := len(l.starts("a"))
	l.eventually("the station is fetched again", func() bool { return len(l.starts("a")) > fetched })
	l.wantState(station.StreamID, model.StatePlaying, "Dinner")
}

func TestSlowReceiverDelaysNobody(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{4000}}, sim.RXS602, sim.RXS602)
	l.sims["a"].ChangeQuirks(func(q *sim.Quirks) { q.Delay = time.Second })
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = l.Play(t.Context(), PlayRequest{ZoneIDs: l.ids("a.main"), Item: l.album("one")})
	}()
	begin := time.Now()
	out := l.play("one", "b.main")
	l.wantState(out.StreamID, model.StatePlaying, "one")
	select {
	case <-done:
		t.Errorf("the slow receiver was faster than %v", time.Since(begin))
	default:
	}
	l.sims["a"].ChangeQuirks(func(q *sim.Quirks) { q.Delay = 0 })
	<-done
}

func TestOneZoneFails(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{4000}}, sim.RXA6A, sim.RXS602)
	l.sims["b"].SetOffline(true)
	l.eventually("yamusi knows", func() bool { r, _ := l.house.Receiver(l.id("b")); return !r.Online })
	out, err := l.Play(t.Context(), PlayRequest{ZoneIDs: l.ids("a.main", "b.main"), Item: l.album("one")})
	must(t, err)
	if len(out.Failed) != 1 || out.Failed[0].ZoneID != l.id("b.main") {
		t.Errorf("failed %+v", out.Failed)
	}
	l.wantHears("one", "a.main")
}

// TestManyAtOnce lets several people and remotes do anything at the same time. In the end, one last wish counts, and
// everything agrees with what is heard.
func TestManyAtOnce(t *testing.T) {
	for seed := range uint64(4) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			l := newLab(t, labOptions{songs: []float64{100, 60, 200, 100, 80, 100}, change: func(_ string, o *sim.Options) {
				o.Quirks.Delay, o.BuildDelay, o.StartDelay = time.Millisecond, 10*time.Millisecond, 10*time.Millisecond
			}}, sim.RXA6A, sim.RXS602, sim.RXS602)
			zones := []string{"a.main", "a.zone2", "b.main", "c.main"}
			var everybody sync.WaitGroup
			for person := range uint64(4) {
				everybody.Go(func() {
					rng := rand.New(rand.NewPCG(seed, person)) //nolint:gosec // Tests should do the same every time.
					for range 12 {
						l.anything(rng, zones, person == 3)
						time.Sleep(time.Duration(rng.IntN(60)) * time.Millisecond)
					}
				})
			}
			everybody.Wait()
			out, err := l.Play(t.Context(), PlayRequest{ZoneIDs: l.ids(zones...), Item: l.album("three"), Resolve: "auto"})
			must(t, err)
			l.wantHears("three", zones...)
			l.wantState(out.StreamID, model.StatePlaying, "three")
			if n := l.owned(); n != 1 {
				t.Errorf("streams %+v", l.streams())
			}
			l.wantPolite()
			l.mu.Lock()
			for _, s := range l.Player.streams {
				if s.held != 0 || s.busy != 0 {
					t.Errorf("held %d, busy %d", s.held, s.busy)
				}
			}
			if len(l.actions) > 0 {
				t.Errorf("%d actions are left", len(l.actions))
			}
			l.mu.Unlock()
			restarted := l.streams()[0]
			l.stop()
			l.open(labOptions{})
			l.eventually("it survives a restart", func() bool { s := l.stream(restarted.ID); return s.State == model.StatePlaying })
		})
	}
}

func (l *lab) anything(rng *rand.Rand, zones []string, remote bool) {
	some := []string{zones[rng.IntN(len(zones))]}
	if rng.IntN(2) == 0 {
		some = union(some, []string{zones[rng.IntN(len(zones))]})
	}
	name := some[0][:1]
	ctx, ids := l.t.Context(), l.ids(some...)
	var err error
	if remote {
		switch rng.IntN(4) {
		case 0:
			l.sims[name].SetInputByRemote("main", "hdmi1")
		case 1:
			l.sims[name].SetPowerByRemote("main", rng.IntN(2) == 0)
		case 2:
			l.sims[name].PressByRemote(yxc.PlaybackPause)
		case 3:
			l.sims[name].PressByRemote(yxc.PlaybackPlay)
		}
		return
	}
	switch rng.IntN(14) {
	case 0, 1, 2:
		_, err = l.Play(ctx, PlayRequest{ZoneIDs: ids, Item: l.album(numbers[rng.IntN(6)]), Resolve: "auto", Mode: []string{"", ModeNext, ModeEnd}[rng.IntN(3)]})
	case 3:
		_, err = l.Stop(ctx, StopRequest{ZoneIDs: ids, Resolve: "auto", Off: rng.IntN(2) == 0})
	case 4, 5:
		_, err = l.Control(ctx, ControlRequest{ZoneIDs: ids, Resolve: "auto", Command: []string{CommandPause, CommandResume, CommandNext, CommandPrevious}[rng.IntN(4)]})
	case 6:
		if streams := l.streams(); len(streams) > 0 {
			_, err = l.Join(ctx, JoinRequest{StreamID: streams[0].ID, ZoneIDs: ids, Resolve: "auto"})
		}
	case 7:
		var out *Outcome
		if out, err = l.Play(ctx, PlayRequest{ZoneIDs: ids, Item: l.album("two"), Resolve: "auto"}); err == nil {
			_, err = l.Undo(ctx, out.UndoID)
		}
	case 8, 9:
		if streams := l.streams(); len(streams) > 0 && streams[0].Queue != nil {
			err = l.changeQueue(rng, streams[0])
		}
	case 10:
		if list := l.resumables(); len(list) > 0 {
			_, err = l.Resume(ctx, ResumeRequest{ID: list[0].ID, Resolve: "auto"})
		}
	case 11:
		l.Sleep(ctx, ids)
	case 12, 13:
		if streams := l.streams(); len(streams) > 0 {
			var out *Outcome
			s := streams[rng.IntN(len(streams))]
			out, err = l.Transfer(ctx, TransferRequest{StreamID: s.ID, ZoneIDs: s.ZoneIDs, To: ids, Resolve: "auto"})
			if err == nil && rng.IntN(3) == 0 {
				_, err = l.Undo(ctx, out.UndoID)
			}
		}
	}
	if err != nil && !errors.Is(err, ErrSuperseded) && !errors.Is(err, store.ErrInvalid) && !errors.Is(err, store.ErrNotFound) {
		l.t.Errorf("%v", err)
	}
}

func (l *lab) changeQueue(rng *rand.Rand, s model.Stream) error {
	e := l.edit(s.ID)
	page, _, err := l.Queue(l.t.Context(), s.ID, store.Range{Limit: 100})
	if err != nil {
		return err
	}
	some := func() string { return page.Items[rng.IntN(len(page.Items))].ID }
	switch rng.IntN(6) {
	case 0:
		return l.SetShuffle(e, rng.IntN(2) == 0)
	case 1:
		return l.SetRepeat(e, []string{model.RepeatOff, model.RepeatAll, model.RepeatOne}[rng.IntN(3)])
	case 2:
		_, err := l.Move(e, some(), some())
		return err
	case 3:
		_, err := l.Remove(e, []string{some(), some()})
		return err
	case 4:
		_, err := l.Clear(e)
		return err
	default:
		_, err := l.Control(l.t.Context(), ControlRequest{ZoneIDs: s.ZoneIDs, Command: CommandJump, EntryID: some(), Resolve: "auto"})
		return err
	}
}

// TestRemoteAtBadMoments presses pause and play around the change from one song to the next.
func TestRemoteAtBadMoments(t *testing.T) {
	for _, before := range []time.Duration{4 * time.Second, time.Second, 200 * time.Millisecond, 0} {
		t.Run(before.String(), func(t *testing.T) {
			l := newLab(t, labOptions{songs: []float64{30, 400}}, sim.RXS602)
			out := l.play("one", "a.main")
			l.eventually("the moment comes", func() bool {
				at := l.sims["a"].State().Player
				return at.Position >= 30*time.Second-before || l.song(at.URL) == "two"
			})
			l.eventually("the receiver obeys", func() bool { // It ignores the key while it loads.
				l.sims["a"].PressByRemote(yxc.PlaybackPause)
				return l.sims["a"].State().Player.Playback == yxc.PlaybackPause
			})
			l.eventually("it is paused", func() bool { return l.stream(out.StreamID).State == model.StatePaused })
			time.Sleep(200 * time.Millisecond)
			if s := l.stream(out.StreamID); s.State != model.StatePaused || l.zone("a.main").Hears != "" {
				t.Errorf("%s, and hears %q", s.State, l.zone("a.main").Hears)
			}
			l.sims["a"].PressByRemote(yxc.PlaybackPlay)
			l.wantHears("two", "a.main")
			l.wantState(out.StreamID, model.StatePlaying, "two")
		})
	}
}

// TestSameButtonTwice checks that the last one of several quick wishes counts.
func TestSameButtonTwice(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{400, 400, 400, 400}, change: func(_ string, o *sim.Options) {
		o.BuildDelay, o.PowerOnDelay = 300*time.Millisecond, 200*time.Millisecond
	}}, sim.RXA6A, sim.RXS602)
	var all sync.WaitGroup
	arrivals := func() uint64 {
		l.mu.Lock()
		defer l.mu.Unlock()
		return l.arrivals
	}
	for _, song := range []string{"one", "two", "three", "four"} {
		press, before := PlayRequest{ZoneIDs: l.ids("a.main", "b.main"), Item: l.album(song)}, arrivals()
		all.Go(func() {
			_, err := l.Play(t.Context(), press)
			if err != nil && (song == "four" || !errors.Is(err, ErrSuperseded)) {
				t.Errorf("%s: %v", song, err)
			}
		})
		l.eventually("the press arrives", func() bool { return arrivals() > before }) // A busy computer could swap them.
		time.Sleep(50 * time.Millisecond)
	}
	all.Wait()
	l.wantHears("four", "a.main", "b.main")
	if n := l.owned(); n != 1 || len(l.resumables()) != 0 {
		t.Errorf("streams %+v, resumables %+v", l.streams(), l.resumables())
	}
	l.wantPolite()
}
