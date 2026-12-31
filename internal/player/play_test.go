package player

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/house"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/sim"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
	"github.com/ethanpil/yamusi/internal/store"
)

func TestAlbumInLinkedReceivers(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{40, 30, 50, 40}}, sim.RXA6A, sim.RXS602)
	out := l.play("one", "a.main", "b.main")
	for _, song := range []string{"one", "two", "three", "four"} {
		l.wantHears(song, "a.main", "b.main")
		s := l.wantState(out.StreamID, model.StatePlaying, song)
		if len(s.ZoneIDs) != 2 || !s.Owned || s.Queue.Length != 4 || s.Queue.From != "Numbers" {
			t.Errorf("stream: %+v", s)
		}
	}
	l.eventually("the stream ends", func() bool { return len(l.streams()) == 0 })
	if got := l.starts("a"); !slices.Equal(got, []string{"one", "two", "three", "four"}) {
		t.Errorf("fetched %q", got)
	}
	// Only the first one was started. The others followed without a gap.
	if n := len(l.sims["a"].CallsTo("AVTransport/Play")); n != 1 {
		t.Errorf("%d starts", n)
	}
	if len(l.resumables()) != 0 || len(l.Notices()) != 0 {
		t.Errorf("left: %+v, %+v", l.resumables(), l.Notices())
	}
	page, err := l.store.RecentlyPlayed(t.Context(), storeAll)
	must(t, err)
	if len(page.Items) != 4 || page.Items[0].Title != "four" {
		t.Errorf("recorded %+v", page.Items)
	}
	l.wantPolite()
}

func TestStubbornReceivers(t *testing.T) {
	tests := map[string]struct {
		change func(name string, o *sim.Options)
		deaf   bool
	}{
		"the next song is dropped": {change: func(_ string, o *sim.Options) { o.Quirks.DropNext = -1 }},
		"next is refused":          {},
		"play is ignored":          {change: func(_ string, o *sim.Options) { o.Quirks.IgnorePlay = 1 }},
		"links are slow":           {change: func(_ string, o *sim.Options) { o.BuildDelay, o.Quirks.FailLinks = 600*time.Millisecond, 1 }},
		"answers are slow":         {change: func(_ string, o *sim.Options) { o.Quirks.Delay = 15 * time.Millisecond }},
		"no events":                {change: func(_ string, o *sim.Options) { o.Quirks.DropEvents = true }, deaf: true},
		"no events, nothing follows": {change: func(_ string, o *sim.Options) {
			o.Quirks.DropEvents, o.Quirks.DropNext = true, -1
		}, deaf: true},
		"everything": {change: func(_ string, o *sim.Options) {
			o.BuildDelay, o.PowerOnDelay, o.StartDelay = 200*time.Millisecond, 100*time.Millisecond, 50*time.Millisecond
			o.Quirks = sim.Quirks{
				Delay: 5 * time.Millisecond, DropEvents: true, RefusePause: true, RestartOnResume: true, IgnoreSeek: true,
				DropNext: 1, FailLinks: 1, IgnorePlay: 1, HideLeader: 2, UnlinkOnInputChange: true,
			}
		}},
	}
	for name, c := range tests {
		t.Run(name, func(t *testing.T) {
			l := newLab(t, labOptions{songs: []float64{50, 40, 40}, change: c.change, deaf: c.deaf}, sim.RXA6A, sim.RXS602)
			if name == "next is refused" {
				l.sims["a"].Refuse("AVTransport/SetNextAVTransportURI", yxc.CodeInternalError, -1)
			}
			out := l.play("one", "a.main", "b.main")
			for _, song := range []string{"one", "two", "three"} {
				l.wantHears(song, "a.main", "b.main")
				l.wantState(out.StreamID, model.StatePlaying, song)
			}
			l.eventually("the stream ends", func() bool { return len(l.streams()) == 0 })
			if len(l.resumables()) != 0 || len(l.Notices()) != 0 {
				t.Errorf("left: %+v, %+v", l.resumables(), l.Notices())
			}
			l.wantPolite()
		})
	}
}

func TestPauseSeekAndResume(t *testing.T) {
	for name, quirks := range map[string]sim.Quirks{
		"well-behaved": {}, "refuses to pause": {RefusePause: true}, "begins anew": {RestartOnResume: true}, "ignores seeking": {IgnoreSeek: true},
	} {
		t.Run(name, func(t *testing.T) {
			l := newLab(t, labOptions{songs: []float64{400, 40}, change: func(_ string, o *sim.Options) { o.Quirks = quirks }}, sim.RXS602)
			out := l.play("one", "a.main")
			l.wantState(out.StreamID, model.StatePlaying, "one")
			_, err := l.Control(t.Context(), ControlRequest{ZoneIDs: l.ids("a.main"), Command: CommandSeek, Position: 200})
			must(t, err)
			if s := l.stream(out.StreamID); s.Position != 200 || s.State != model.StateLoading {
				t.Errorf("right after the seek: %+v", s)
			}
			s := l.wantState(out.StreamID, model.StatePlaying, "one")
			if s.Position < 199 || s.Position > 260 {
				t.Errorf("at %v after the seek", s.Position)
			}
			l.control(CommandPause, "a.main")
			if s := l.stream(out.StreamID); s.State != model.StatePaused {
				t.Errorf("still %s", s.State)
			}
			l.eventually("the receiver is quiet", func() bool { return l.zone("a.main").Hears == "" })
			paused := l.stream(out.StreamID).Position
			// Seeking doesn't start it.
			_, err = l.Control(t.Context(), ControlRequest{ZoneIDs: l.ids("a.main"), Command: CommandSeek, Position: 100})
			must(t, err)
			time.Sleep(200 * time.Millisecond)
			if s := l.stream(out.StreamID); s.Position != 100 || s.State != model.StatePaused || paused < 200 {
				t.Errorf("sought to %v from %v, %s", s.Position, paused, s.State)
			}
			l.control(CommandResume, "a.main")
			l.wantHears("one", "a.main")
			s = l.wantState(out.StreamID, model.StatePlaying, "one")
			if s.Position < 99 || s.Position > 160 {
				t.Errorf("goes on at %v", s.Position)
			}
			// Play on the remote after a pause by yamusi goes on at the place, too.
			_, err = l.Control(t.Context(), ControlRequest{ZoneIDs: l.ids("a.main"), Command: CommandSeek, Position: 250})
			must(t, err)
			l.wantState(out.StreamID, model.StatePlaying, "one")
			l.control(CommandPause, "a.main")
			l.eventually("the receiver is quiet", func() bool { return l.zone("a.main").Hears == "" })
			l.settled(out.StreamID)
			l.sims["a"].PressByRemote(yxc.PlaybackPlay)
			l.eventually("it goes on", func() bool {
				s := l.stream(out.StreamID)
				return s.State == model.StatePlaying && s.Position >= 245
			})
			l.wantPolite()
		})
	}
}

func TestQuickPresses(t *testing.T) {
	// After three seconds of music, "previous" starts the same song again. A busy computer needs the time.
	l := newLab(t, labOptions{songs: []float64{400, 400, 400, 400, 400, 400}, speed: 1}, sim.RXA6A, sim.RXS602)
	out := l.play("one", "a.main", "b.main")
	l.wantState(out.StreamID, model.StatePlaying, "one")
	l.sims["a"].ForgetCalls()
	for _, want := range []string{"two", "three", "four", "five"} {
		l.control(CommandNext, "a.main", "b.main")
		if s := l.stream(out.StreamID); s.Now.Title != want {
			t.Errorf("shows %q, want %q", s.Now.Title, want)
		}
	}
	l.wantState(out.StreamID, model.StatePlaying, "five")
	l.wantHears("five", "a.main", "b.main")
	if got := l.starts("a"); len(got) > 2 {
		t.Errorf("fetched %q on the way", got)
	}
	l.control(CommandPrevious, "a.main", "b.main")
	l.control(CommandPrevious, "a.main", "b.main")
	l.control(CommandPrevious, "a.main", "b.main")
	l.wantHears("two", "a.main", "b.main")
	for range 9 {
		l.control(CommandPause, "a.main", "b.main")
		time.Sleep(3 * time.Millisecond)
		l.control(CommandResume, "a.main", "b.main")
		time.Sleep(3 * time.Millisecond)
	}
	l.wantState(out.StreamID, model.StatePlaying, "two")
	l.wantHears("two", "a.main", "b.main")
	for range 9 {
		l.control(CommandResume, "a.main", "b.main")
		l.control(CommandPause, "a.main", "b.main")
	}
	l.eventually("it is quiet", func() bool { return l.zone("a.main").Hears == "" })
	time.Sleep(300 * time.Millisecond)
	if s := l.stream(out.StreamID); s.State != model.StatePaused || l.zone("a.main").Hears != "" {
		t.Errorf("state %s, hears %q", s.State, l.zone("a.main").Hears)
	}
	// From the last song there is no way on.
	last, _, err := l.Queue(t.Context(), out.StreamID, store.Range{Offset: 5, Limit: 1})
	must(t, err)
	_, err = l.Control(t.Context(), ControlRequest{ZoneIDs: l.ids("a.main", "b.main"), Command: CommandJump, EntryID: last.Items[0].ID})
	must(t, err)
	l.wantHears("six", "a.main", "b.main")
	if _, err = l.Control(t.Context(), ControlRequest{ZoneIDs: l.ids("a.main", "b.main"), Command: CommandNext}); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("got %v", err)
	}
	l.wantPolite()
}

func TestPreviousRestartsTheSong(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{400, 400}}, sim.RXS602)
	out := l.play("two", "a.main")
	l.eventually("it plays a while", func() bool {
		s := l.stream(out.StreamID)
		return s.State == model.StatePlaying && l.sims["a"].State().Player.Position > 10*time.Second
	})
	l.control(CommandPrevious, "a.main")
	if s := l.stream(out.StreamID); s.Now.Title != "two" || s.Position != 0 {
		t.Errorf("at %q %v", s.Now.Title, s.Position)
	}
	l.control(CommandPrevious, "a.main")
	l.wantHears("one", "a.main")
}

func TestQueueChangesWhatFollows(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{60, 60, 60, 60, 60}, speed: 15}, sim.RXS602)
	out := l.play("one", "a.main")
	next := func(want string) {
		t.Helper()
		l.eventually("the receiver has "+want+" next", func() bool { return l.song(l.sims["a"].State().Player.NextURL) == want })
	}
	next("two")
	_, err := l.Play(t.Context(), PlayRequest{ZoneIDs: l.ids("a.main"), Item: model.PlayItem{Kind: "track", ID: l.songs["five"]}, Mode: ModeNext})
	must(t, err)
	next("five")
	must(t, l.SetRepeat(l.edit(out.StreamID), model.RepeatOne))
	next("one")
	l.wantHears("one", "a.main")
	must(t, l.SetRepeat(l.edit(out.StreamID), model.RepeatOff))
	must(t, errorOf(l.Clear(l.edit(out.StreamID))))
	next("")
	_, err = l.Play(t.Context(), PlayRequest{ZoneIDs: l.ids("a.main"), Item: model.PlayItem{Kind: "track", ID: l.songs["three"]}, Mode: ModeEnd})
	must(t, err)
	l.wantHears("three", "a.main")
	l.eventually("the stream ends", func() bool { return len(l.streams()) == 0 })
	// Queuing where nothing plays starts it.
	out, err = l.Play(t.Context(), PlayRequest{ZoneIDs: l.ids("a.main"), Item: l.album("two"), Mode: ModeEnd})
	must(t, err)
	if out.StreamID == "" {
		t.Error("nothing started")
	}
	l.wantHears("two", "a.main")
}

// TestQueueEditsAsk shares a queue with a zone that isn't selected.
func TestQueueEditsAsk(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{400, 400, 400}}, sim.RXA6A, sim.RXS602)
	out := l.play("one", "a.main", "b.main")
	add := PlayRequest{ZoneIDs: l.ids("a.main"), Item: model.PlayItem{Kind: "track", ID: l.songs["two"]}, Mode: ModeEnd}
	_, err := l.Play(t.Context(), add)
	conflict := wantConflict(t, err, model.ConflictTogether)
	e := Edit{StreamID: out.StreamID, ZoneIDs: l.ids("a.main")}
	for name, change := range map[string]func() error{
		"shuffle": func() error { return l.SetShuffle(e, true) },
		"repeat":  func() error { return l.SetRepeat(e, model.RepeatAll) },
		"clear":   func() error { return errorOf(l.Clear(e)) },
	} {
		if _, isConflict := errors.AsType[*model.Conflict](change()); !isConflict {
			t.Errorf("%s asks nothing", name)
		}
	}
	if q := l.stream(out.StreamID).Queue; q.Length != 3 || q.Shuffle || q.Repeat != model.RepeatOff {
		t.Errorf("the queue changed: %+v", q)
	}
	// One answer is enough for all changes.
	add.Resolve, e.Resolve = conflict.Options[0].ID, conflict.Options[0].ID
	_, err = l.Play(t.Context(), add)
	must(t, err)
	must(t, l.SetRepeat(e, model.RepeatAll))
	if q := l.stream(out.StreamID).Queue; q.Length != 4 || q.Repeat != model.RepeatAll {
		t.Errorf("queue = %+v", q)
	}
}

func TestRepeatOne(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{30, 30}}, sim.RXS602)
	out := l.play("one", "a.main")
	must(t, l.SetRepeat(l.edit(out.StreamID), model.RepeatOne))
	l.eventually("it plays three times", func() bool { return len(l.starts("a")) >= 3 })
	for _, song := range l.starts("a") {
		if song != "one" {
			t.Errorf("fetched %q", l.starts("a"))
		}
	}
	must(t, l.SetRepeat(l.edit(out.StreamID), model.RepeatAll))
	l.wantHears("two", "a.main")
	l.wantHears("one", "a.main")
	l.wantState(out.StreamID, model.StatePlaying, "one")
}

func TestSongsThatDontPlay(t *testing.T) {
	for _, deaf := range []bool{false, true} {
		t.Run(map[bool]string{false: "with events", true: "without"}[deaf], func(t *testing.T) {
			l := newLab(t, labOptions{songs: []float64{40, 40, 40, 40, 40, 40}, deaf: deaf}, sim.RXS602)
			l.media.spoil(l.media.broken, l.songs["two"])
			l.media.spoil(l.media.strange, l.songs["three"])
			must(t, l.store.SetTracksMissing(t.Context(), []string{l.songs["five"]}, true))
			// The queue holds the missing song, because it vanished after it was filled.
			out, err := l.Play(t.Context(), PlayRequest{ZoneIDs: l.ids("a.main"), Program: &Program{TrackIDs: []string{
				l.songs["one"], l.songs["two"], l.songs["three"], l.songs["four"], l.songs["five"], l.songs["six"],
			}}})
			must(t, err)
			for _, song := range []string{"one", "four", "six"} {
				l.wantHears(song, "a.main")
			}
			l.eventually("the stream ends", func() bool { return len(l.streams()) == 0 })
			var texts []string
			for _, n := range l.Notices() {
				texts = append(texts, n.Text)
			}
			if len(texts) != 3 || !strings.HasPrefix(texts[0], "Skipped two. ") || texts[2] != "Skipped five. Its file can't be reached." {
				t.Errorf("notices: %q", texts)
			}
			_ = out
		})
	}
}

func TestStopsAfterSeveralFailures(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXS602)
	for _, id := range l.songs {
		l.media.spoil(l.media.broken, id)
	}
	out := l.play("two", "a.main")
	l.eventually("it gives up", func() bool {
		return l.stream(out.StreamID).Error != "" && l.stream(out.StreamID).State == model.StatePaused
	})
	if s := l.stream(out.StreamID); s.Now.Title != "two" || s.Queue.Index != 1 {
		t.Errorf("stopped at %+v", s)
	}
	songs := l.starts("a")
	if slices.Contains(songs, "five") {
		t.Errorf("raced through %q", songs)
	}
	clear(l.media.broken)
	l.control(CommandResume, "a.main")
	s := l.wantState(out.StreamID, model.StatePlaying, "two")
	if s.Error != "" {
		t.Errorf("still says %q", s.Error)
	}
}

// TestEndDuringPlay ends yamusi between waking the zones and linking them. They must not play their old inputs then.
func TestEndDuringPlay(t *testing.T) {
	l := newLab(t, labOptions{change: func(_ string, o *sim.Options) { o.PowerOnDelay = 300 * time.Millisecond }}, sim.RXA6A, sim.RXS602)
	for _, r := range l.sims {
		r.SetInputByRemote("main", "hdmi1")
		r.SetPowerByRemote("main", false)
	}
	l.eventually("the house knows", func() bool {
		a, _ := l.house.Zone(l.id("a.main"))
		b, _ := l.house.Zone(l.id("b.main"))
		return !a.Power && !b.Power && a.Input == "hdmi1" && b.Input == "hdmi1"
	})
	for _, r := range l.sims {
		r.ForgetCalls()
	}
	done := make(chan error)
	go func() {
		_, err := l.Play(t.Context(), PlayRequest{ZoneIDs: l.ids("a.main", "b.main"), Item: l.album("one")})
		done <- err
	}()
	l.eventually("the zones wake up", func() bool { return len(l.sims["b"].CallsTo("main/setPower")) > 0 })
	l.stop()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
	time.Sleep(500 * time.Millisecond) // A request that came through late would wake them now.
	for name, r := range l.sims {
		if zone := r.State().Zone("main"); zone.On {
			t.Errorf("%s is on and hears %q", name, zone.Hears)
		}
	}
}

func TestSelectInputAndUndo(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{400, 400}}, sim.RXA6A, sim.RXS602)
	out := l.play("one", "a.main", "b.main")
	l.wantState(out.StreamID, model.StatePlaying, "one")
	hdmi, err := l.Play(t.Context(), PlayRequest{ZoneIDs: l.ids("a.main"), Item: model.PlayItem{Kind: "input", ID: "hdmi1"}})
	must(t, err)
	l.wantHears("input:hdmi1", "a.main")
	l.wantHears("one", "b.main")
	if s := l.wantState(out.StreamID, model.StatePlaying, "one"); len(s.ZoneIDs) != 1 {
		t.Errorf("zones %q", s.ZoneIDs)
	}
	_, err = l.Undo(t.Context(), hdmi.UndoID)
	must(t, err)
	l.wantHears("one", "a.main", "b.main")
	if s := l.stream(out.StreamID); len(s.ZoneIDs) != 2 || len(l.resumables()) > 0 {
		t.Errorf("after undo: %+v, %+v", s, l.resumables())
	}
	if _, err := l.Undo(t.Context(), hdmi.UndoID); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("undone twice: %v", err)
	}
}

func TestUndo(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{400, 400, 400}}, sim.RXA6A, sim.RXS602)
	first := l.play("one", "a.main", "b.main")
	_, err := l.Control(t.Context(), ControlRequest{ZoneIDs: l.ids("a.main", "b.main"), Command: CommandSeek, Position: 150})
	must(t, err)
	l.wantState(first.StreamID, model.StatePlaying, "one")

	// Other music in one zone of two.
	second := l.play("three", "a.main")
	l.wantHears("three", "a.main")
	l.wantHears("one", "b.main")
	_, err = l.Undo(t.Context(), second.UndoID)
	must(t, err)
	l.wantHears("one", "a.main", "b.main")
	if streams := l.streams(); len(streams) != 1 || streams[0].ID != first.StreamID {
		t.Errorf("streams %+v", streams)
	}

	// Other music in both.
	second = l.play("two", "a.main", "b.main")
	l.wantHears("two", "a.main", "b.main")
	_, err = l.Undo(t.Context(), second.UndoID)
	must(t, err)
	l.wantHears("one", "a.main", "b.main")
	if s := l.wantState(first.StreamID, model.StatePlaying, "one"); s.Position < 149 || s.Position > 399 {
		t.Errorf("goes on at %v", s.Position)
	}

	// Stopped, and one zone was used for something else since.
	stopped, err := l.Stop(t.Context(), StopRequest{ZoneIDs: l.ids("a.main", "b.main"), Off: true})
	must(t, err)
	l.eventually("all is off", func() bool { return !l.zone("a.main").On && !l.zone("b.main").On && len(l.streams()) == 0 })
	l.sims["b"].SetInputByRemote("main", "hdmi1")
	l.eventually("yamusi knows", func() bool { z, _ := l.house.Zone(l.id("b.main")); return z.Power && z.Input == "hdmi1" })
	_, err = l.Undo(t.Context(), stopped.UndoID)
	must(t, err)
	l.wantHears("one", "a.main")
	l.wantHears("input:hdmi1", "b.main")

	// It was silent before.
	_, err = l.Stop(t.Context(), StopRequest{ZoneIDs: l.ids("a.main"), Off: true})
	must(t, err)
	third := l.play("two", "a.main")
	l.wantHears("two", "a.main")
	_, err = l.Undo(t.Context(), third.UndoID)
	must(t, err)
	l.eventually("it is off again", func() bool { return !l.zone("a.main").On && l.owned() == 0 })
	l.wantPolite()
}

func TestConflicts(t *testing.T) {
	setup := func(t *testing.T) (*lab, *Outcome) {
		l := newLab(t, labOptions{songs: []float64{400, 400, 400}}, sim.RXA6A, sim.RXS602)
		out, err := l.Play(t.Context(), PlayRequest{ZoneIDs: l.ids("a.main", "a.zone2", "b.main"), Item: l.album("one")})
		must(t, err)
		l.wantHears("one", "a.main", "a.zone2", "b.main")
		l.wantState(out.StreamID, model.StatePlaying, "one")
		return l, out
	}
	t.Run("skip for all", func(t *testing.T) {
		l, out := setup(t)
		for _, command := range []string{CommandNext, CommandPrevious, CommandPause, CommandSeek} {
			req := ControlRequest{ZoneIDs: l.ids("b.main"), Command: command, Position: 9}
			_, err := l.Control(t.Context(), req)
			conflict := wantConflict(t, err, model.ConflictTogether)
			if len(conflict.Options[0].ZoneIDs) != 3 {
				t.Errorf("%s: %+v", command, conflict)
			}
			if s := l.stream(out.StreamID); s.Now.Title != "one" || s.State != model.StatePlaying {
				t.Fatalf("%s changed something: %+v", command, s)
			}
		}
		req := ControlRequest{ZoneIDs: l.ids("b.main"), Command: CommandNext}
		_, err := l.Control(t.Context(), req)
		req.Resolve = wantConflict(t, err, model.ConflictTogether).Options[0].ID
		_, err = l.Control(t.Context(), req)
		must(t, err)
		l.wantHears("two", "a.main", "a.zone2", "b.main")
		// The answer covers only the zones in the question.
		_, err = l.Play(t.Context(), PlayRequest{ZoneIDs: l.ids("a.main")})
		if !errors.Is(err, store.ErrInvalid) {
			t.Errorf("played nothing: %v", err)
		}
		req.Resolve = allZones + l.id("a.main")
		_, err = l.Control(t.Context(), req)
		if again := wantConflict(t, err, model.ConflictTogether); len(again.Options[0].ZoneIDs) != 3 {
			t.Errorf("asked again: %+v", again)
		}
	})
	t.Run("resume together", func(t *testing.T) {
		l, out := setup(t)
		l.control(CommandPause, "a.main", "a.zone2", "b.main")
		req := ControlRequest{ZoneIDs: l.ids("a.zone2"), Command: CommandResume}
		_, err := l.Control(t.Context(), req)
		req.Resolve = wantConflict(t, err, model.ConflictPaused).Options[0].ID
		_, err = l.Control(t.Context(), req)
		must(t, err)
		l.wantState(out.StreamID, model.StatePlaying, "one")
		l.wantHears("one", "a.main", "a.zone2", "b.main")
	})
	for i, want := range []string{"two", ""} {
		t.Run("play on a shared receiver "+want, func(t *testing.T) {
			l, _ := setup(t)
			req := PlayRequest{ZoneIDs: l.ids("a.main"), Item: l.album("two")}
			_, err := l.Play(t.Context(), req)
			conflict := wantConflict(t, err, model.ConflictShared)
			if len(l.streams()) != 1 || l.streams()[0].Now.Title != "one" {
				t.Fatalf("something changed: %+v", l.streams())
			}
			req.Resolve = conflict.Options[i].ID
			_, err = l.Play(t.Context(), req)
			must(t, err)
			l.wantHears("two", "a.main")
			l.wantHears(want, "a.zone2")
			// The third zone keeps its music, from its own receiver now.
			l.wantHears("one", "b.main")
			if n := len(l.streams()); n != 2 {
				t.Errorf("%d streams", n)
			}
			l.wantPolite()
		})
	}
	t.Run("automation takes what it needs", func(t *testing.T) {
		l, _ := setup(t)
		_, err := l.Play(t.Context(), PlayRequest{ZoneIDs: l.ids("a.main"), Item: l.album("two"), Resolve: house.ResolveAuto})
		must(t, err)
		l.wantHears("two", "a.main")
		l.wantHears("", "a.zone2")
		l.wantHears("one", "b.main")
	})
	t.Run("stop what follows", func(t *testing.T) {
		l := newLab(t, labOptions{songs: []float64{400}}, sim.RXS602)
		req := PlayRequest{ZoneIDs: l.ids("a.zone2"), Item: l.album("one")}
		_, err := l.Play(t.Context(), req)
		req.Resolve = wantConflict(t, err, model.ConflictNeedsMain).Options[0].ID
		_, err = l.Play(t.Context(), req)
		must(t, err)
		l.wantHears("one", "a.main", "a.zone2")
		_, err = l.Stop(t.Context(), StopRequest{ZoneIDs: l.ids("a.main")})
		conflict := wantConflict(t, err, model.ConflictFollows)
		_, err = l.Stop(t.Context(), StopRequest{ZoneIDs: l.ids("a.main"), Resolve: conflict.Options[0].ID})
		must(t, err)
		l.wantHears("", "a.main", "a.zone2")
		if l.sims["a"].State().Zone("zone2").On {
			t.Error("Zone 2 was off before, so it must not go back to its own input")
		}
		if l.owned() != 0 || len(l.resumables()) != 0 {
			t.Errorf("left: %+v %+v", l.streams(), l.resumables())
		}
	})
}

func TestJoinKeepsTheMusic(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{400, 400}}, sim.RXA6A, sim.RXS602, sim.RXS602)
	out := l.play("one", "a.main")
	l.wantState(out.StreamID, model.StatePlaying, "one")
	starts := len(l.starts("a"))
	joined, err := l.Join(t.Context(), JoinRequest{StreamID: out.StreamID, ZoneIDs: l.ids("b.main", "c.main")})
	must(t, err)
	l.wantHears("one", "a.main", "b.main", "c.main")
	if s := l.stream(out.StreamID); len(s.ZoneIDs) != 3 || joined.StreamID != out.StreamID || len(l.starts("a")) != starts {
		t.Errorf("stream %+v, fetched %q", s, l.starts("a"))
	}
	// A zone that needs another format gets one.
	req := JoinRequest{StreamID: out.StreamID, ZoneIDs: l.ids("b.zone2")}
	_, err = l.Join(t.Context(), req)
	must(t, err)
	l.eventually("the format changes", func() bool { return len(l.starts("a")) > starts })
	l.wantHears("one", "a.main", "b.main", "b.zone2", "c.main")
	if _, err = l.Undo(t.Context(), joined.UndoID); err != nil {
		t.Error(err)
	}
	// A source without a queue can be joined, too.
	l.sims["b"].PlayByOtherApp("main", "spotify", "Song", time.Hour)
	l.eventually("the other app is known", func() bool {
		return slices.ContainsFunc(l.streams(), func(s model.Stream) bool { return s.ID == l.id("b")+".spotify" })
	})
	_, err = l.Join(t.Context(), JoinRequest{StreamID: l.id("b") + ".spotify", ZoneIDs: l.ids("c.main")})
	must(t, err)
	l.wantHears("Song", "b.main", "c.main")
	if _, err = l.Join(t.Context(), JoinRequest{StreamID: "nothing", ZoneIDs: l.ids("c.main")}); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("got %v", err)
	}
}

func TestOtherSourcesGetCommands(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXS602)
	l.sims["a"].PlayByOtherApp("main", "spotify", "Song", time.Hour)
	l.eventually("the other app is known", func() bool { s := l.streams(); return len(s) == 1 && s[0].State == model.StatePlaying })
	l.control(CommandPause, "a.main")
	l.eventually("it pauses", func() bool { return l.sims["a"].State().Player.Playback == "pause" })
	l.eventually("yamusi knows", func() bool { return l.streams()[0].State == model.StatePaused })
	l.control(CommandResume, "a.main")
	l.eventually("it goes on", func() bool { return l.sims["a"].State().Player.Playback == "play" })
	l.sims["a"].SetInputByRemote("main", "hdmi1")
	l.eventually("yamusi knows", func() bool { s := l.streams(); return len(s) == 1 && s[0].Now.Input == "hdmi1" })
	if _, err := l.Control(t.Context(), ControlRequest{ZoneIDs: l.ids("a.main"), Command: CommandPause}); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("paused HDMI: %v", err)
	}
}

func TestPlayRefusesNonsense(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXS602)
	for name, c := range map[string]struct {
		req  PlayRequest
		want error
	}{
		"no zone":      {PlayRequest{Item: l.album("one")}, store.ErrInvalid},
		"unknown zone": {PlayRequest{ZoneIDs: []string{"nobody.main"}, Item: l.album("one")}, store.ErrNotFound},
		"unknown kind": {PlayRequest{ZoneIDs: l.ids("a.main"), Item: model.PlayItem{Kind: "smell", ID: "1"}}, store.ErrInvalid},
		"unknown song": {PlayRequest{ZoneIDs: l.ids("a.main"), Item: model.PlayItem{Kind: "album", ID: l.album("one").ID, StartTrackID: "99"}}, store.ErrInvalid},
		"empty album":  {PlayRequest{ZoneIDs: l.ids("a.main"), Item: model.PlayItem{Kind: "album", ID: "99"}}, store.ErrNotFound},
		"unknown mode": {PlayRequest{ZoneIDs: l.ids("a.main"), Item: l.album("one"), Mode: "maybe"}, store.ErrInvalid},
	} {
		if _, err := l.Play(t.Context(), c.req); !errors.Is(err, c.want) {
			t.Errorf("%s: got %v", name, err)
		}
	}
	if l.zone("a.main").On {
		t.Error("something changed")
	}
}

func TestInputAndAllOff(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{400}}, sim.RXA6A, sim.RXS602)
	out := l.play("one", "a.main", "b.main")
	l.wantState(out.StreamID, model.StatePlaying, "one")
	_, err := l.Play(t.Context(), PlayRequest{ZoneIDs: l.ids("a.main"), Item: model.PlayItem{Kind: "input", ID: "hdmi1"}})
	must(t, err)
	l.wantHears("input:hdmi1", "a.main")
	l.wantHears("one", "b.main")
	l.wantState(out.StreamID, model.StatePlaying, "one")
	if _, err = l.AllOff(t.Context()); err != nil {
		t.Error(err)
	}
	if len(l.streams()) != 0 || len(l.resumables()) != 0 {
		t.Errorf("left: %+v %+v", l.streams(), l.resumables())
	}
	if _, err = l.AllOff(t.Context()); err != nil {
		t.Error(err)
	}
	for _, id := range []string{"server", l.sims["a"].DeviceID() + ".server", "a."} {
		_, err = l.Play(t.Context(), PlayRequest{ZoneIDs: l.ids("a.main"), Item: model.PlayItem{Kind: "input", ID: id}})
		if !errors.Is(err, store.ErrInvalid) {
			t.Errorf("input %s: got %v", id, err)
		}
	}
}
