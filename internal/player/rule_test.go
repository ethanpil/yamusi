package player

import (
	"testing"

	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/sim"
)

func TestUndoOfAJoinLeavesTheOthersAlone(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{400, 400}}, sim.RXA6A, sim.RXS602, sim.RXS602)
	l.sims["a"].SetInputByRemote("zone2", "av1")
	first := l.play("one", "b.main", "b.zone2")
	l.wantHears("one", "b.main", "b.zone2")
	joined, err := l.Join(t.Context(), JoinRequest{StreamID: first.StreamID, ZoneIDs: l.ids("a.zone2", "c.main")})
	must(t, err)
	l.wantHears("one", "a.zone2", "b.main", "b.zone2", "c.main")
	_, err = l.Undo(t.Context(), joined.UndoID)
	must(t, err)
	l.wantHears("input:av1", "a.zone2")
	l.wantHears("one", "b.main", "b.zone2")
	l.wantState(first.StreamID, model.StatePlaying, "one")
}

// Somebody can leave an input a moment before somebody else joins it.
func TestJoinTakesNobodyBack(t *testing.T) {
	l := newLab(t, labOptions{deaf: true}, sim.RXA6A, sim.RXS602, sim.RXS602)
	_, err := l.Play(t.Context(), PlayRequest{ZoneIDs: l.ids("a.main", "b.main"), Item: model.PlayItem{Kind: "input", ID: "av1"}})
	must(t, err)
	l.wantHears("input:av1", "a.main", "b.main")
	var id string
	l.eventually("yamusi knows", func() bool {
		for _, s := range l.streams() {
			if len(s.ZoneIDs) == 2 {
				id = s.ID
			}
		}
		return id != ""
	})
	l.sims["b"].SetInputByRemote("main", "hdmi1")
	_, err = l.Join(t.Context(), JoinRequest{StreamID: id, ZoneIDs: l.ids("c.main")})
	must(t, err)
	l.wantHears("input:av1", "a.main", "c.main")
	l.wantHears("input:hdmi1", "b.main")
}

// The answer to a question can add zones of a stream that the selected ones have nothing to do with.
func TestUndoBringsBackWhatMovedAway(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{400, 400, 400}}, sim.RXA6A, sim.RXS602, sim.RXS602)
	l.play("one", "b.main", "a.zone3")
	l.wantHears("one", "b.main", "a.zone3")
	l.play("two", "c.main")
	out, err := l.Play(t.Context(), PlayRequest{ZoneIDs: l.ids("c.main"), Item: l.album("three"), Resolve: "add:" + l.id("b.main")})
	must(t, err)
	l.wantHears("three", "b.main", "c.main")
	l.wantHears("one", "a.zone3")
	_, err = l.Undo(t.Context(), out.UndoID)
	must(t, err)
	l.wantHears("one", "b.main", "a.zone3")
	l.wantHears("two", "c.main")
}
