package player

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/house"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/sim"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
	"github.com/ethanpil/yamusi/internal/store"
)

// TestQueueShrinksWhileSongsFail: the song to go back to after several failures can be gone.
func TestQueueShrinksWhileSongsFail(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{400, 400, 400, 400}}, sim.RXS602)
	out := l.play("three", "a.main")
	l.wantState(out.StreamID, model.StatePlaying, "three")
	l.mu.Lock()
	s := l.find(out.StreamID)
	l.songFailed(s, textMissing) // Now "four".
	s.queue.clear()
	l.songFailed(s, textMissing)
	now := s.queue.current().Track
	l.mu.Unlock()
	if now != l.songs["four"] {
		t.Errorf("stopped at %s", now)
	}
	if got := l.stream(out.StreamID); got.State != model.StatePaused || got.Error == "" {
		t.Errorf("stream %+v", got)
	}
}

// TestShortSongsBetweenBrokenOnes: only failures in a row count, also if the songs between are short.
func TestShortSongsBetweenBrokenOnes(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{2, 40, 2, 40, 1, 40, 1.5, 400}}, sim.RXS602)
	for _, song := range []string{"two", "four", "six"} {
		l.media.spoil(l.media.broken, l.songs[song])
	}
	out := l.play("one", "a.main")
	l.wantState(out.StreamID, model.StatePlaying, "eight")
	if n := len(l.Notices()); n != 3 {
		t.Errorf("notices %+v", l.Notices())
	}
}

// TestClearedSongDoesntPlay: a receiver that keeps the next song although it was taken off the queue must not play it.
func TestClearedSongDoesntPlay(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{60, 4000}}, sim.RXS602)
	out := l.play("one", "a.main")
	l.eventually("the next song is known", func() bool { return l.song(l.sims["a"].State().Player.NextURL) == "two" })
	l.sims["a"].Refuse("AVTransport/SetNextAVTransportURI", 5, -1)
	must(t, errorOf(l.Clear(l.edit(out.StreamID))))
	l.eventually("the stream ends", func() bool { return len(l.streams()) == 0 })
	l.wantHears("", "a.main")
	if n := len(l.resumables()); n != 0 {
		t.Errorf("%d resumables", n)
	}
}

// TestResumeFromTwoBrowsers: both people pressed the same button, so both get the music, once.
func TestResumeFromTwoBrowsers(t *testing.T) {
	for _, apart := range []time.Duration{0, 5 * time.Millisecond, 30 * time.Millisecond, 60 * time.Millisecond} {
		t.Run(apart.String(), func(t *testing.T) {
			l := newLab(t, labOptions{songs: []float64{4000}}, sim.RXS602)
			l.play("one", "a.main")
			l.wantHears("one", "a.main")
			l.sims["a"].SetInputByRemote("main", "hdmi1")
			parked := l.wantParked("one", "Main switched to HDMI1")
			var both sync.WaitGroup
			for i := range 2 {
				both.Go(func() {
					time.Sleep(time.Duration(i) * apart)
					if _, err := l.Resume(t.Context(), ResumeRequest{ID: parked.ID}); err != nil && !errors.Is(err, ErrSuperseded) {
						t.Error(err)
					}
				})
			}
			both.Wait()
			l.wantState(parked.ID, model.StatePlaying, "one")
			l.wantHears("one", "a.main")
			time.Sleep(200 * time.Millisecond)
			if l.owned() != 1 || len(l.resumables()) != 0 {
				t.Errorf("streams %+v, resumables %+v", l.streams(), l.resumables())
			}
		})
	}
}

// TestPausedReceiverAnswersAgain: what is wrong must not stay on the screen when it is over.
func TestPausedReceiverAnswersAgain(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{4000}, pace: func(p *pace) { p.grace = time.Minute }}, sim.RXS602)
	out := l.play("one", "a.main")
	l.wantState(out.StreamID, model.StatePlaying, "one")
	l.control(CommandPause, "a.main")
	l.settled(out.StreamID)
	l.sims["a"].SetOffline(true)
	l.eventually("people are told", func() bool { return l.stream(out.StreamID).Error != "" })
	l.sims["a"].SetOffline(false)
	l.eventually("it is over", func() bool { return l.stream(out.StreamID).Error == "" })
	if s := l.stream(out.StreamID); s.State != model.StatePaused {
		t.Errorf("state %s", s.State)
	}
}

// TestPauseBeforeItBegins replaces music, and pauses before the receiver heard of the new one.
func TestPauseBeforeItBegins(t *testing.T) {
	for _, wait := range []time.Duration{0, 2 * time.Millisecond, 10 * time.Millisecond, 30 * time.Millisecond} {
		t.Run(wait.String(), func(t *testing.T) {
			l := newLab(t, labOptions{songs: []float64{4000, 4000}}, sim.RXS602)
			old := l.play("one", "a.main")
			l.wantState(old.StreamID, model.StatePlaying, "one")
			out := l.play("two", "a.main")
			time.Sleep(wait)
			l.control(CommandPause, "a.main")
			l.wantHears("", "a.main")
			l.settled(out.StreamID)
			time.Sleep(300 * time.Millisecond)
			if s := l.stream(out.StreamID); s.State != model.StatePaused || s.Now.Title != "two" || len(l.resumables()) > 0 {
				t.Errorf("stream %+v, resumables %+v", s, l.resumables())
			}
			l.control(CommandResume, "a.main")
			l.wantHears("two", "a.main")
		})
	}
}

// TestLeaderPlaysOnAlone: a leader that was away comes back, and still plays the music by itself.
func TestLeaderPlaysOnAlone(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{4000}, pace: func(p *pace) { p.grace = 20 * time.Second }}, sim.RXS602, sim.RXS602)
	out := l.play("one", "a.main", "b.main")
	l.wantState(out.StreamID, model.StatePlaying, "one")
	leader := "a"
	if l.sims["b"].State().Player.URL != "" {
		leader = "b"
	}
	l.sims[leader].SetOffline(true)
	l.eventually("the other goes on", func() bool {
		s := l.stream(out.StreamID)
		return s.State == model.StatePlaying && len(s.ZoneIDs) == 1
	})
	l.sims[leader].SetOffline(false)
	l.sims[leader].PressByRemote(yxc.PlaybackPlay)
	l.eventually("both play together", func() bool { return len(l.streams()) == 1 && len(l.stream(out.StreamID).ZoneIDs) == 2 })
	l.wantAgreement()
	if urls := []string{l.zone("a.main").Hears, l.zone("b.main").Hears}; urls[0] != urls[1] {
		t.Errorf("they hear %q", urls)
	}
}

// TestPauseJustBeforeStart: a start that comes too late must not touch what people see.
func TestPauseJustBeforeStart(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{4000}}, sim.RXS602)
	out := l.play("one", "a.main")
	l.wantState(out.StreamID, model.StatePlaying, "one")
	l.control(CommandPause, "a.main")
	l.settled(out.StreamID)
	l.mu.Lock()
	s := l.find(out.StreamID)
	l.mu.Unlock()
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	l.start(canceled, s)
	if got := l.stream(out.StreamID).State; got != model.StatePaused {
		t.Errorf("state %s", got)
	}
}

// TestSkipInTwoStreams: one selected stream at its last song must not hide that the other one skipped.
func TestSkipInTwoStreams(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{4000, 4000}}, sim.RXS602, sim.RXS602)
	first, last := l.play("one", "a.main"), l.play("two", "b.main")
	out, err := l.Control(t.Context(), ControlRequest{ZoneIDs: l.ids("a.main", "b.main"), Command: CommandNext})
	must(t, err)
	if out.StreamID != first.StreamID {
		t.Errorf("skipped in %q", out.StreamID)
	}
	l.wantHears("two", "a.main", "b.main")
	l.wantState(last.StreamID, model.StatePlaying, "two")
}

// TestLongQueue: 50,000 songs must stay quick, and the position must not write them again.
func TestLongQueue(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{4000}}, sim.RXS602)
	songs := slices.Repeat([]string{l.songs["one"]}, 50_000)
	out, err := l.Play(t.Context(), PlayRequest{ZoneIDs: l.ids("a.main"), Program: &Program{TrackIDs: songs}})
	must(t, err)
	l.wantState(out.StreamID, model.StatePlaying, "one")
	page, _, err := l.Queue(t.Context(), out.StreamID, store.Range{Offset: 100, Limit: 10_000})
	must(t, err)
	var ids []string
	for _, item := range page.Items {
		ids = append(ids, item.ID)
	}
	begin := time.Now()
	must(t, l.SetShuffle(l.edit(out.StreamID), true))
	must(t, l.SetShuffle(l.edit(out.StreamID), false))
	must(t, errorOf(l.Remove(l.edit(out.StreamID), ids)))
	if took := time.Since(begin); took > 2*time.Second {
		t.Errorf("editing took %v", took)
	}
	l.eventually("everything is saved", func() bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		return !l.unsaved[out.StreamID]
	})
	l.mu.Lock()
	state := l.playback(out.StreamID, false)
	l.mu.Unlock()
	if state.Queue != nil || len(state.State) > 5000 {
		t.Errorf("saves %d and %d bytes for a new position", len(state.State), len(state.Queue))
	}
	must(t, l.SetRepeat(l.edit(out.StreamID), model.RepeatAll))
	l.mu.Lock()
	withSongs := l.unsaved[out.StreamID]
	l.mu.Unlock()
	if withSongs {
		t.Error("to repeat writes all songs")
	}
}

// TestPlayCountsOnce restarts yamusi right after a song counted.
func TestPlayCountsOnce(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{60, 4000}, pace: func(p *pace) { p.save = time.Hour }}, sim.RXS602)
	out := l.play("one", "a.main")
	l.eventually("it counts", func() bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		s := l.find(out.StreamID)
		return s.counted
	})
	l.eventually("that is saved", func() bool {
		saved, err := l.store.Playbacks(t.Context())
		must(t, err)
		_, state, err := l.unpack(saved[0])
		must(t, err)
		return state.Counted
	})
}

// TestUndoIsForgotten: old undos hold whole queues.
func TestUndoIsForgotten(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{4000}, pace: func(p *pace) { p.undo = 50 * time.Millisecond }}, sim.RXS602)
	for i := range 3 {
		out := l.play("one", "a.main")
		if out.UndoID == "" {
			t.Error("no undo " + strconv.Itoa(i))
		}
	}
	time.Sleep(60 * time.Millisecond)
	l.streams()
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.undos) > 0 {
		t.Errorf("%d undos are left", len(l.undos))
	}
}

// TestFirstSongIsMissing: what the receiver played before is no other app.
func TestFirstSongIsMissing(t *testing.T) {
	setup := func(t *testing.T) *lab {
		l := newLab(t, labOptions{songs: []float64{400, 400, 400, 400}}, sim.RXS602)
		must(t, l.store.SetTracksMissing(t.Context(), []string{l.songs["two"], l.songs["three"]}, true))
		return l
	}
	play := func(l *lab, songs ...string) *Outcome {
		l.t.Helper()
		var ids []string
		for _, song := range songs {
			ids = append(ids, l.songs[song])
		}
		out, err := l.Play(l.t.Context(), PlayRequest{ZoneIDs: l.ids("a.main"), Program: &Program{TrackIDs: ids}})
		must(l.t, err)
		return out
	}
	t.Run("the next one plays", func(t *testing.T) {
		l := setup(t)
		l.wantState(l.play("one", "a.main").StreamID, model.StatePlaying, "one")
		out := play(l, "two", "four")
		l.wantHears("four", "a.main")
		l.wantState(out.StreamID, model.StatePlaying, "four")
		if n := l.Notices(); len(n) != 1 || len(l.resumables()) != 0 {
			t.Errorf("notices %+v, resumables %+v", n, l.resumables())
		}
	})
	t.Run("nothing plays", func(t *testing.T) {
		l := setup(t)
		l.wantState(l.play("one", "a.main").StreamID, model.StatePlaying, "one")
		out := play(l, "two", "three")
		if s := l.wantState(out.StreamID, model.StatePaused, "two"); s.Error == "" {
			t.Errorf("stream %+v", s)
		}
		l.wantHears("", "a.main") // Nobody could stop the old music otherwise.
		// If someone lets the old music go on with the remote, that is no other app.
		l.settled(out.StreamID)
		l.mu.Lock()
		known := l.find(out.StreamID).knows(l.sims["a"].State().Player.URL)
		l.mu.Unlock()
		if !known {
			t.Error("the address of the stream before is unknown")
		}
		// The second try finds a silent receiver.
		l.control(CommandResume, "a.main")
		l.eventually("it gives up again", func() bool {
			s := l.stream(out.StreamID)
			return s.State == model.StatePaused && s.Error != ""
		})
		if n := len(l.resumables()); n != 0 {
			t.Errorf("%d resumables", n)
		}
	})
	t.Run("a silent receiver with an old address", func(t *testing.T) {
		l := setup(t)
		l.wantState(l.play("one", "a.main").StreamID, model.StatePlaying, "one")
		_, err := l.Stop(t.Context(), StopRequest{ZoneIDs: l.ids("a.main")})
		must(t, err)
		l.stop()
		l.open(labOptions{})
		if url := l.sims["a"].State().Player.URL; l.song(url) != "one" {
			t.Fatalf("the receiver forgot its last address: %q", url)
		}
		l.sims["a"].Refuse("AVTransport/SetAVTransportURI", 714, 2)
		out := play(l, "two", "one", "four")
		l.wantHears("four", "a.main")
		l.wantState(out.StreamID, model.StatePlaying, "four")
		if n := l.Notices(); len(n) != 2 || len(l.resumables()) != 0 {
			t.Errorf("notices %+v, resumables %+v", n, l.resumables())
		}
	})
}

// TestUndoOfAResumeThatGaveWay: the same queue must not be there twice.
func TestUndoOfAResumeThatGaveWay(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{400, 400}}, sim.RXS602)
	l.wantState(l.play("one", "a.main").StreamID, model.StatePlaying, "one")
	l.sims["a"].SetInputByRemote("main", "hdmi1")
	l.eventually("it gives way", func() bool { return len(l.resumables()) == 1 })
	out, err := l.Resume(t.Context(), ResumeRequest{ID: l.resumables()[0].ID})
	must(t, err)
	l.wantHears("one", "a.main")
	l.control(CommandNext, "a.main")
	l.wantState(out.StreamID, model.StatePlaying, "two")
	l.sims["a"].SetInputByRemote("main", "hdmi1")
	l.eventually("it gives way again", func() bool { return len(l.resumables()) == 1 })
	_, err = l.Undo(t.Context(), out.UndoID)
	must(t, err)
	if list := l.resumables(); len(list) != 1 || list[0].Now.Title != "two" {
		t.Errorf("resumables %+v", list)
	}
}

// TestNothingToAskAboutWhatPlays: a button that changes nothing asks nothing.
func TestNothingToAskAboutWhatPlays(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602)
	_, err := l.Play(t.Context(), PlayRequest{ZoneIDs: l.ids("a.main", "b.main"), Item: model.PlayItem{Kind: "input", ID: l.id("a") + ".spotify"}})
	must(t, err)
	l.sims["a"].PlayByOtherApp("main", "spotify", "Theirs", time.Hour)
	source := func(state model.PlayState) func() bool {
		return func() bool {
			s := l.streams()
			return len(s) == 1 && !s[0].Owned && len(s[0].ZoneIDs) == 2 && s[0].State == state
		}
	}
	l.eventually("both hear the other app", source(model.StatePlaying))
	req := ControlRequest{ZoneIDs: l.ids("b.main"), Command: CommandResume}
	_, err = l.Control(t.Context(), req)
	must(t, err)
	l.sims["a"].PressByRemote(yxc.PlaybackPause)
	l.eventually("it is paused", source(model.StatePaused))
	_, err = l.Control(t.Context(), req)
	_ = wantConflict(t, err, model.ConflictPaused)
	req.Command = CommandPause
	_, err = l.Control(t.Context(), req)
	must(t, err)
}

// TestSleepTellsWhatFailed: the house tries those zones again.
func TestSleepTellsWhatFailed(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{400}}, sim.RXA6A, sim.RXS602)
	l.play("one", "a.main", "b.main")
	l.wantHears("one", "a.main", "b.main")
	l.sims["b"].Refuse("main/setPower", yxc.CodeInternalError, 1)
	if failed := l.Sleep(t.Context(), l.ids("a.main", "b.main")); !slices.Equal(failed, l.ids("b.main")) {
		t.Errorf("failed: %v", failed)
	}
	if failed := l.Sleep(t.Context(), l.ids("a.main", "b.main")); len(failed) != 0 || l.zone("b.main").On {
		t.Errorf("failed again: %v", failed)
	}
}

// TestStreamsKnowEarlierAddresses: receivers keep playing or showing what they got, also after a stream moved.
func TestStreamsKnowEarlierAddresses(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{400, 400}}, sim.RXS602, sim.RXS602)
	one, two := l.play("one", "a.main").StreamID, l.play("two", "b.main").StreamID
	l.wantHears("one", "a.main")
	l.wantHears("two", "b.main")
	l.settled(one)
	l.settled(two)
	l.mu.Lock()
	defer l.mu.Unlock()
	x, y := l.find(one), l.find(two)
	for _, s := range []*stream{x, y} {
		for range maxSent {
			s.tell(load{Tag: newTag()})
		}
		s.tell(s.now)
	}
	last := map[*stream]load{x: x.now, y: y.now}
	to := func(s *stream) house.Route { r := s.route; r.Restart = true; return r }
	result := &house.Result{Moves: []house.Move{{From: receiverOf(l.id("a.main")), Route: to(y)}, {From: receiverOf(l.id("b.main")), Route: to(x)}}}
	a := &action{p: l.Player}
	l.mu.Unlock()
	a.settle(result, nil, nil)
	l.mu.Lock()
	for _, s := range []*stream{x, y} {
		for _, sent := range last {
			if !s.knows("http://x/" + sent.Tag) {
				t.Errorf("a stream that moved forgot an address")
			}
		}
	}
}

// TestNothingIsLeftOfAStreamThatIsOver: a pause would leave music that looks like that of another app.
func TestNothingIsLeftOfAStreamThatIsOver(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{4000}}, sim.RXS602)
	out := l.play("one", "a.main")
	l.wantState(out.StreamID, model.StatePlaying, "one")
	l.settled(out.StreamID)
	l.mu.Lock()
	s := l.find(out.StreamID)
	s.over, s.goal.playing = true, false
	s.change(errChanged)
	l.mu.Unlock()
	l.eventually("nothing is left", func() bool { return len(l.streams()) == 0 })
}

// TestTheLastPressWins: something that takes long to look up must not replace what was chosen after it.
func TestTheLastPressWins(t *testing.T) {
	looking, found := make(chan struct{}), make(chan struct{})
	slow := ResolverFunc(func(context.Context, model.PlayItem) (*Program, error) {
		close(looking)
		<-found
		return &Program{TrackIDs: []string{"1"}}, nil
	})
	l := newLab(t, labOptions{songs: []float64{4000, 4000}, resolvers: map[string]Resolver{"slow": slow}}, sim.RXS602)
	first := make(chan error, 1)
	go func() {
		_, err := l.Play(t.Context(), PlayRequest{ZoneIDs: l.ids("a.main"), Item: model.PlayItem{Kind: "slow", ID: "1"}})
		first <- err
	}()
	<-looking
	l.play("two", "a.main")
	close(found)
	if err := <-first; !errors.Is(err, ErrSuperseded) {
		t.Errorf("got %v", err)
	}
	l.wantHears("two", "a.main")
}
