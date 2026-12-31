package player

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/media"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/sim"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
	"github.com/ethanpil/yamusi/internal/store"
)

// transfer moves a stream without a question.
func (l *lab) transfer(streamID string, from, to []string) *Outcome {
	l.t.Helper()
	out, err := l.Transfer(l.t.Context(), TransferRequest{StreamID: streamID, ZoneIDs: l.ids(from...), To: l.ids(to...)})
	must(l.t, err)
	if len(out.Failed) > 0 || out.StreamID != streamID || out.UndoID == "" {
		l.t.Errorf("outcome %+v", out)
	}
	return out
}

func (l *lab) wantZones(streamID string, zones ...string) {
	l.t.Helper()
	want := slices.Sorted(slices.Values(l.ids(zones...)))
	l.eventually("the stream has its zones", func() bool {
		return slices.Equal(slices.Sorted(slices.Values(l.stream(streamID).ZoneIDs)), want)
	})
}

// position is where a stream is in its song now, in seconds.
func (l *lab) position(id string) float64 {
	s := l.stream(id)
	if s.State != model.StatePlaying {
		return s.Position
	}
	return s.Position + time.Since(s.PositionAt).Seconds()*speed
}

func long() labOptions { return labOptions{songs: []float64{4000, 4000, 4000, 4000}} }

func TestTransferToAnotherReceiver(t *testing.T) {
	l := newLab(t, long(), sim.RXA6A, sim.RXS602, sim.RXS602)
	l.sims["c"].SetInputByRemote("main", "hdmi1")
	id := l.play("two", "b.main").StreamID
	l.wantState(id, model.StatePlaying, "two")
	must(t, l.SetRepeat(l.edit(id), model.RepeatAll))
	must(t, l.SetShuffle(l.edit(id), true))
	_, err := l.Control(t.Context(), ControlRequest{ZoneIDs: l.ids("b.main"), Command: CommandSeek, Position: 1000})
	must(t, err)
	l.wantState(id, model.StatePlaying, "two")

	out := l.transfer(id, []string{"b.main"}, []string{"c.main"})
	l.wantHears("two", "c.main")
	l.wantHears("", "b.main")
	if !l.zone("b.main").On {
		t.Error("the old zone was turned off")
	}
	s := l.wantState(id, model.StatePlaying, "two")
	if at := l.position(id); at < 1000 || at > 3000 || s.Queue.Repeat != model.RepeatAll || !s.Queue.Shuffle || s.Queue.Length != 4 {
		t.Errorf("at %v with %+v", at, s.Queue)
	}
	l.wantZones(id, "c.main")
	l.wantAgreement()

	_, err = l.Undo(t.Context(), out.UndoID)
	must(t, err)
	l.wantHears("two", "b.main")
	l.wantHears("input:hdmi1", "c.main")
	l.wantState(id, model.StatePlaying, "two")
	if at := l.position(id); at < 1000 {
		t.Errorf("after the undo, it is at %v", at)
	}
	l.wantAgreement()
	l.wantPolite()
}

// Main and Zone 2 of the RX-A6A share a network player.
func TestTransferWithinAReceiver(t *testing.T) {
	l := newLab(t, long(), sim.RXA6A)
	l.sims["a"].SetInputByRemote("zone2", "av1")
	id := l.play("one", "a.main").StreamID
	l.wantState(id, model.StatePlaying, "one")
	out := l.transfer(id, []string{"a.main"}, []string{"a.zone2"})
	l.wantHears("one", "a.zone2")
	l.wantHears("", "a.main")
	l.wantZones(id, "a.zone2")
	l.wantAgreement()
	if starts := l.starts("a"); len(starts) != 1 {
		t.Errorf("the music started %d times", len(starts))
	}
	_, err := l.Undo(t.Context(), out.UndoID)
	must(t, err)
	l.wantHears("one", "a.main")
	l.wantHears("input:av1", "a.zone2")
	l.wantState(id, model.StatePlaying, "one")
	l.wantAgreement()
}

func TestTransferStaysPaused(t *testing.T) {
	l := newLab(t, long(), sim.RXS602, sim.RXS602)
	id := l.play("one", "a.main").StreamID
	l.wantState(id, model.StatePlaying, "one")
	_, err := l.Control(t.Context(), ControlRequest{ZoneIDs: l.ids("a.main"), Command: CommandSeek, Position: 500})
	must(t, err)
	l.wantState(id, model.StatePlaying, "one")
	l.control(CommandPause, "a.main")
	l.settled(id)
	at := l.position(id)
	l.transfer(id, []string{"a.main"}, []string{"b.main"})
	l.settled(id)
	l.wantHears("", "a.main", "b.main")
	if now := l.stream(id); now.State != model.StatePaused || now.Position != at || at < 500 {
		t.Errorf("it was paused at %v, and is %+v", at, now)
	}
	l.control(CommandResume, "b.main")
	l.wantHears("one", "b.main")
	l.wantHears("", "a.main")
	l.wantAgreement()
}

// Some zones stay, some stop, and some are new. One of them plays something else.
func TestTransferChangesSomeZones(t *testing.T) {
	l := newLab(t, long(), sim.RXA6A, sim.RXS602, sim.RXS602)
	id := l.play("one", "a.main", "b.main").StreamID
	l.wantHears("one", "a.main", "b.main")
	other := l.play("two", "c.main").StreamID
	l.wantHears("two", "c.main")
	out := l.transfer(id, []string{"a.main", "b.main"}, []string{"b.main", "c.main"})
	l.wantHears("one", "b.main", "c.main")
	l.wantHears("", "a.main")
	l.wantZones(id, "b.main", "c.main")
	if n := l.owned(); n != 1 {
		t.Errorf("%d streams", n)
	}
	l.wantAgreement()
	_, err := l.Undo(t.Context(), out.UndoID)
	must(t, err)
	l.wantHears("one", "a.main", "b.main")
	l.wantHears("two", "c.main")
	l.wantState(other, model.StatePlaying, "two")
	l.wantAgreement()
}

func TestTransferAsksAboutOthers(t *testing.T) {
	l := newLab(t, long(), sim.RXA6A, sim.RXS602, sim.RXS602)
	id := l.play("one", "a.main", "b.main").StreamID
	l.wantHears("one", "a.main", "b.main")
	req := TransferRequest{StreamID: id, ZoneIDs: l.ids("a.main"), To: l.ids("c.main")}
	_, err := l.Transfer(t.Context(), req)
	conflict := wantConflict(t, err, model.ConflictTogether)
	if len(conflict.Options) != 2 || conflict.Options[0].ID != "stop:"+l.id("b.main") || conflict.Options[1].ID != "add:"+l.id("b.main") {
		t.Fatalf("options %+v", conflict.Options)
	}
	// The web app selects these zones, so they are only those with the music.
	if got := conflict.Options[0].ZoneIDs; !slices.Equal(got, l.ids("c.main")) {
		t.Errorf("the music would be in %v", got)
	}
	l.wantHears("one", "a.main", "b.main")
	l.wantHears("", "c.main")
	req.Resolve = conflict.Options[1].ID
	_, err = l.Transfer(t.Context(), req)
	must(t, err)
	l.wantHears("one", "b.main", "c.main")
	l.wantHears("", "a.main")
	l.wantZones(id, "b.main", "c.main")

	req.ZoneIDs, req.To, req.Resolve = l.ids("b.main"), l.ids("a.main"), "stop:"+l.id("c.main")
	_, err = l.Transfer(t.Context(), req)
	must(t, err)
	l.wantHears("one", "a.main")
	l.wantHears("", "b.main", "c.main")
	l.wantAgreement()
}

// Zone 2 of the RX-S602 can only hear network music together with Main.
func TestTransferToAZoneThatNeedsMain(t *testing.T) {
	l := newLab(t, long(), sim.RXS602, sim.RXS602)
	id := l.play("one", "a.main").StreamID
	l.wantHears("one", "a.main")
	req := TransferRequest{StreamID: id, ZoneIDs: l.ids("a.main"), To: l.ids("b.zone2")}
	_, err := l.Transfer(t.Context(), req)
	req.Resolve = wantConflict(t, err, model.ConflictNeedsMain).Options[0].ID
	_, err = l.Transfer(t.Context(), req)
	must(t, err)
	l.wantHears("one", "b.main", "b.zone2")
	l.wantHears("", "a.main")
	if !l.sims["b"].State().PartyMode {
		t.Error("no party mode")
	}
	l.wantAgreement()
	// Back to Main alone, which ends party mode.
	l.transfer(id, []string{"b.main", "b.zone2"}, []string{"b.main"})
	l.wantHears("one", "b.main")
	l.eventually("Zone 2 is silent", func() bool { return l.zone("b.zone2").Hears == "" || !l.zone("b.zone2").On })
	l.wantAgreement()
}

func TestTransferOfAStation(t *testing.T) {
	l := newLab(t, long(), sim.RXS602, sim.RXS602)
	out, err := l.Play(t.Context(), PlayRequest{ZoneIDs: l.ids("a.main"), Item: model.PlayItem{Kind: "station", ID: "7"}, Program: &Program{Live: &Live{
		Now: model.NowPlaying{Kind: "station", Title: "Harbor FM"},
		Media: func(ctx context.Context, r LiveRequest) (media.Item, error) {
			return l.media.Track(ctx, media.TrackRequest{ReceiverHost: r.ReceiverHost, TrackID: l.songs["one"], Listeners: r.Listeners, Tag: r.Tag})
		},
	}}})
	must(t, err)
	l.wantState(out.StreamID, model.StatePlaying, "Harbor FM")
	l.transfer(out.StreamID, []string{"a.main"}, []string{"b.main"})
	l.wantHears("one", "b.main")
	l.wantHears("", "a.main")
	l.wantState(out.StreamID, model.StatePlaying, "Harbor FM")
}

func TestTransferRefuses(t *testing.T) {
	l := newLab(t, long(), sim.RXA6A, sim.RXS602)
	l.sims["a"].SetInputByRemote("main", "hdmi1")
	l.eventually("the TV is known", func() bool { return len(l.streams()) == 1 })
	source := l.streams()[0].ID
	for _, id := range []string{source, "nothing"} {
		_, err := l.Transfer(t.Context(), TransferRequest{StreamID: id, ZoneIDs: l.ids("a.main"), To: l.ids("b.main")})
		if !errors.Is(err, store.ErrInvalid) && !errors.Is(err, store.ErrNotFound) {
			t.Errorf("%s: %v", id, err)
		}
	}
	l.wantHears("input:hdmi1", "a.main")
	if l.zone("b.main").On {
		t.Error("the other zone woke up")
	}
}

// If the new zone fails, the music goes on where it was, without a break if that is possible.
func TestTransferFails(t *testing.T) {
	refuse := func(endpoint string) func(l *lab) {
		return func(l *lab) { l.sims["c"].Refuse(endpoint, yxc.CodeInternalError, -1) }
	}
	for name, fail := range map[string]func(l *lab){
		"offline":  func(l *lab) { l.sims["c"].SetOffline(true) },
		"no power": refuse("main/setPower"),
		"no input": refuse("main/setInput"),
	} {
		t.Run(name, func(t *testing.T) {
			l := newLab(t, long(), sim.RXA6A, sim.RXS602, sim.RXS602)
			id := l.play("one", "b.main").StreamID
			l.wantState(id, model.StatePlaying, "one")
			fail(l)
			_, err := l.Transfer(t.Context(), TransferRequest{StreamID: id, ZoneIDs: l.ids("b.main"), To: l.ids("c.main")})
			if !errors.Is(err, store.ErrInvalid) {
				t.Fatalf("got %v", err)
			}
			l.wantHears("one", "b.main")
			l.wantState(id, model.StatePlaying, "one")
			l.wantZones(id, "b.main")
			if n := len(l.starts("b")); n != 1 {
				t.Errorf("the music started %d times", n)
			}
			l.wantAgreement()
		})
	}
}

// What played in the new zone comes back, too.
func TestTransferFailsAfterTheOtherMusicEnded(t *testing.T) {
	l := newLab(t, long(), sim.RXA6A, sim.RXS602, sim.RXS602)
	id := l.play("one", "a.main", "b.main").StreamID
	l.wantHears("one", "a.main", "b.main")
	other := l.play("two", "c.main").StreamID
	l.wantState(other, model.StatePlaying, "two")
	for _, name := range []string{"b", "c"} { // Whoever of them leads, two attempts to link fail.
		l.sims[name].ChangeQuirks(func(q *sim.Quirks) { q.FailLinks = 2 })
	}
	_, err := l.Transfer(t.Context(), TransferRequest{StreamID: id, ZoneIDs: l.ids("a.main", "b.main"), To: l.ids("b.main", "c.main")})
	if !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("got %v", err)
	}
	l.wantHears("two", "c.main")
	l.wantHears("one", "a.main", "b.main")
	l.wantState(id, model.StatePlaying, "one")
	l.wantAgreement()
}

// A zone that the answer leaves out is no new zone that failed.
func TestTransferLeavesAZoneOut(t *testing.T) {
	l := newLab(t, long(), sim.RXS602, sim.RXS602, sim.RXS602)
	id := l.play("one", "a.main", "b.main").StreamID
	l.wantHears("one", "a.main", "b.main")
	req := TransferRequest{StreamID: id, ZoneIDs: l.ids("a.main", "b.main"), To: l.ids("b.main", "c.zone2")}
	_, err := l.Transfer(t.Context(), req)
	req.Resolve = wantConflict(t, err, model.ConflictNeedsMain).Options[1].ID
	_, err = l.Transfer(t.Context(), req)
	must(t, err)
	l.wantHears("one", "b.main")
	l.wantHears("", "a.main")
	l.wantAgreement()
}

// The music isn't interrupted if one new zone fails, and the other one is left out or offline.
func TestTransferFailsWithoutTheOtherZone(t *testing.T) {
	for name, offline := range map[string]bool{"left out": false, "offline": true} {
		t.Run(name, func(t *testing.T) {
			l := newLab(t, long(), sim.RXS602, sim.RXS602, sim.RXS602)
			id := l.play("one", "a.main").StreamID
			l.wantState(id, model.StatePlaying, "one")
			l.sims["b"].Refuse("main/setInput", yxc.CodeInternalError, -1)
			req := TransferRequest{StreamID: id, ZoneIDs: l.ids("a.main"), To: l.ids("b.main", "c.zone2"), Resolve: "skip:" + l.id("c.zone2")}
			if offline {
				req.To, req.Resolve = l.ids("b.main", "c.main"), ""
				l.sims["c"].SetOffline(true)
				l.eventually("the receiver is offline", func() bool {
					r, err := l.house.Receiver(receiverOf(l.id("c.main")))
					return err == nil && !r.Online
				})
			}
			if _, err := l.Transfer(t.Context(), req); !errors.Is(err, store.ErrInvalid) {
				t.Errorf("got %v", err)
			}
			l.wantHears("one", "a.main")
			l.wantState(id, model.StatePlaying, "one")
			if n := len(l.starts("a")); n != 1 {
				t.Errorf("the music started %d times", n)
			}
			l.wantAgreement()
		})
	}
}

// Undo leaves music where somebody moved it since.
func TestUndoTakesNoMovedMusicAway(t *testing.T) {
	l := newLab(t, long(), sim.RXS602, sim.RXS602, sim.RXS602)
	id := l.play("one", "a.main", "c.main").StreamID
	l.wantHears("one", "a.main", "c.main")
	out := l.play("two", "a.main", "b.main")
	l.wantHears("two", "a.main", "b.main")
	l.wantHears("one", "c.main")
	l.transfer(id, []string{"c.main"}, []string{"b.main"})
	l.wantHears("one", "b.main")
	_, err := l.Undo(t.Context(), out.UndoID)
	must(t, err)
	l.wantHears("one", "a.main", "b.main")
	l.wantAgreement()
}

// Undo leaves music in zones that heard it all the time, although it had to change receivers since.
func TestUndoLeavesMusicThatStayed(t *testing.T) {
	l := newLab(t, long(), sim.RXS602, sim.RXS602, sim.RXS602)
	id := l.play("one", "a.main", "b.main", "c.main").StreamID
	l.wantHears("one", "a.main", "b.main", "c.main")
	out := l.play("two", "a.main")
	l.wantHears("two", "a.main")
	l.wantHears("one", "b.main", "c.main")
	l.mu.Lock()
	leader := l.find(id).route.LeaderZoneID
	l.mu.Unlock()
	left, stays := "b.main", "c.main"
	if leader == l.id("c.main") {
		left, stays = stays, left
	}
	_, err := l.Stop(t.Context(), StopRequest{ZoneIDs: l.ids(left)})
	must(t, err)
	l.wantHears("one", stays)
	_, err = l.Undo(t.Context(), out.UndoID)
	must(t, err)
	l.wantHears("one", "a.main", stays)
	l.wantAgreement()
}

// The music goes back completely, although it had to change receivers since.
func TestUndoOfATransferAfterItsLeaderLeft(t *testing.T) {
	l := newLab(t, long(), sim.RXA6A, sim.RXS602, sim.RXS602)
	id := l.play("one", "a.main").StreamID
	l.wantState(id, model.StatePlaying, "one")
	out := l.transfer(id, []string{"a.main"}, []string{"b.main", "c.main"})
	l.wantHears("one", "b.main", "c.main")
	_, err := l.Stop(t.Context(), StopRequest{ZoneIDs: l.ids("b.main")})
	must(t, err)
	l.wantHears("one", "c.main")
	_, err = l.Undo(t.Context(), out.UndoID)
	must(t, err)
	l.wantHears("one", "a.main")
	l.wantHears("", "b.main", "c.main")
	l.wantAgreement()
}
