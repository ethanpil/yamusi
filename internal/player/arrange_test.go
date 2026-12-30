package player

import (
	"errors"
	"testing"

	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/sim"
	"github.com/ethanpil/yamusi/internal/store"
)

func (l *lab) wantVolume(zone string, percent int) {
	l.t.Helper()
	l.eventually("the volume is right", func() bool {
		z, err := l.house.Zone(l.id(zone))
		return err == nil && z.Volume == percent && l.zone(zone).Volume == (l.zone(zone).MaxVolume*percent+50)/100
	})
}

func (l *lab) setVolume(zone string, percent int) {
	l.t.Helper()
	must(l.t, l.house.SetVolume(l.t.Context(), l.id(zone), percent))
	l.wantVolume(zone, percent)
}

// A scene is one action: one question, and one undo for the music, the zone that goes off, and the volumes.
func TestPlayWithVolumesAndZonesOff(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{400, 400}}, sim.RXA6A, sim.RXS602)
	l.play("one", "a.main", "a.zone2")
	l.wantHears("one", "a.main", "a.zone2")
	l.setVolume("a.main", 20)
	l.setVolume("a.zone2", 25)

	req := PlayRequest{
		ZoneIDs: l.ids("a.main", "b.main"), Off: l.ids("a.zone2"), Item: l.album("two"),
		Volumes: map[string]int{l.id("a.main"): 40, l.id("b.main"): 30},
	}
	out, err := l.Play(t.Context(), req)
	must(t, err)
	if len(out.Failed)+len(out.Late) > 0 {
		t.Errorf("%+v", out)
	}
	l.wantHears("two", "a.main", "b.main")
	l.wantHears("", "a.zone2")
	l.wantVolume("a.main", 40)
	l.wantVolume("b.main", 30)
	if l.zone("a.zone2").On {
		t.Error("zone2 is still on")
	}

	// Somebody turns one of them down, which stays.
	l.setVolume("a.main", 10)
	_, err = l.Undo(t.Context(), out.UndoID)
	must(t, err)
	l.wantHears("one", "a.main", "a.zone2")
	l.wantVolume("a.main", 10)
	l.wantVolume("a.zone2", 25)
	l.eventually("the other receiver is off again", func() bool { return !l.zone("b.main").On })
	l.wantPolite()
}

func TestTurningOffAZoneAsksAboutItsListeners(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{400, 400}}, sim.RXA6A, sim.RXS602)
	// B gets the music from the leader, so it can't go on alone if Main of A has another input.
	l.sims["a"].SetInputByRemote("zone2", "hdmi1")
	l.play("one", "a.main", "b.main")
	l.wantHears("one", "a.main", "b.main")
	before := l.zone("a.zone2")

	_, err := l.Play(t.Context(), PlayRequest{
		ZoneIDs: l.ids("a.zone2"), Off: l.ids("a.main"), Item: l.album("two"), Volumes: map[string]int{l.id("a.zone2"): 50},
	})
	if err == nil {
		// It is fine without a question if the others don't notice.
		l.wantHears("one", "b.main")
	} else {
		_ = wantConflict(t, err, model.ConflictTogether)
		if now := l.zone("a.zone2"); now.Volume != before.Volume || now.Input != before.Input {
			t.Errorf("a question changed %+v to %+v", before, now)
		}
	}
	l.wantHears("one", "b.main")
}

func TestArrange(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{400, 400}}, sim.RXA6A, sim.RXS602)
	volumes := map[string]int{l.id("a.main"): 35, l.id("b.main"): 45}
	if _, err := l.Arrange(t.Context(), ArrangeRequest{Volumes: volumes}); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("nothing is on: %v", err)
	}
	playing := l.play("one", "a.main", "a.zone2")
	l.wantHears("one", "a.main", "a.zone2")
	l.setVolume("a.main", 20)

	// Volumes alone leave the music alone, also on undo.
	starts := len(l.starts("a"))
	out, err := l.Arrange(t.Context(), ArrangeRequest{Volumes: volumes})
	must(t, err)
	l.wantVolume("a.main", 35)
	if l.zone("b.main").On {
		t.Error("a volume turned a zone on")
	}
	l.play("two", "b.main")
	_, err = l.Undo(t.Context(), out.UndoID)
	must(t, err)
	l.wantVolume("a.main", 20)
	l.wantHears("one", "a.main", "a.zone2")
	l.wantHears("two", "b.main")
	if n := len(l.starts("a")); n != starts {
		t.Errorf("the music started again: %d, %d", starts, n)
	}

	// With a zone that goes off.
	out, err = l.Arrange(t.Context(), ArrangeRequest{Off: l.ids("a.zone2"), Volumes: volumes})
	must(t, err)
	l.eventually("zone2 is off", func() bool { return !l.zone("a.zone2").On })
	l.wantVolume("a.main", 35)
	l.wantVolume("b.main", 45)
	_, err = l.Undo(t.Context(), out.UndoID)
	must(t, err)
	l.wantHears("one", "a.main", "a.zone2")
	l.wantVolume("a.main", 20)
	l.wantHears("two", "b.main")
	if s := l.stream(playing.StreamID); len(s.ZoneIDs) != 2 {
		t.Errorf("zones %q", s.ZoneIDs)
	}
	l.wantPolite()
}
