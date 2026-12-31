package house

import (
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/musiccast/sim"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

// watching starts an action for zones that nobody selected, in the middle of which a test then is.
func (l *lab) watching(zones ...string) (*action, *world) {
	l.t.Helper()
	a := l.begin(l.t.Context(), l.ids(zones...), false)
	l.t.Cleanup(a.finish)
	w, err := a.survey(a.zones)
	must(l.t, err)
	return a, w
}

// TestRemoteTakesOthersBetweenTwoAttempts: what the first attempt did for the music of others isn't the last word. Somebody
// takes its new leader, or all zones.
func TestRemoteTakesOthersBetweenTwoAttempts(t *testing.T) {
	for _, all := range []bool{false, true} {
		t.Run(map[bool]string{false: "the leader", true: "all"}[all], func(t *testing.T) {
			t.Parallel()
			p := quick
			p.react = 500 * time.Millisecond
			var l *lab
			leader, other := "", ""
			l = newLab(t, labOptions{pace: &p, onLog: func(message string) {
				if !strings.Contains(message, "trying again") || leader != "" {
					return
				}
				leader, other = "a", "c"
				if l.zone("c.main").Input == yxc.InputServer {
					leader, other = "c", "a"
				}
				l.sims[leader].SetInputByRemote("main", "av1")
				if all {
					l.sims[other].SetInputByRemote("main", "av1")
				}
			}}, sim.RXA6A, sim.RXS602, sim.RXS602, sim.RXS602)
			l.play("song", ConnectRequest{ZoneIDs: l.ids("b.main", "a.main", "c.main"), ReceiverID: l.id("b")})
			first := sync.OnceFunc(func() {
				l.when("b", "main/setInput", func() {
					l.when("b", "dist/startDistribution", func() { l.sims["d"].SetInputByRemote("main", "av1") })
				})
			})
			result, err := l.Connect(t.Context(), ConnectRequest{
				ZoneIDs: l.ids("b.main", "d.main"), Input: "hdmi1", ReceiverID: l.id("b"), Before: func(Saved) { first() },
			})
			must(t, err)
			if leader == "" {
				t.Fatal("there was no second attempt")
			}
			owned := l.snapshot().owned
			if owned[l.id(leader)] {
				t.Error("what plays on the receiver that somebody took still counts as yamusi's")
			}
			if all {
				if len(result.Moves) > 0 || !slices.Equal(result.Ended, l.ids("b")) || owned[l.id(other)] {
					t.Errorf("moves %+v, ended %v, owned %v, although nobody hears the music anymore", result.Moves, result.Ended, owned)
				}
				return
			}
			if len(result.Moves) != 1 || result.Moves[0].From != l.id("b") || result.Moves[0].Route.ReceiverID != l.id(other) {
				t.Fatalf("moves %+v, want one from b to %s", result.Moves, other)
			}
			l.start("song", &Result{Route: &result.Moves[0].Route})
			l.wantHears("song", other+".main")
		})
	}
}

// TestOthersCantFollowTheirNewLeader: somebody takes a leader, and one of the others fails to join the next one. People have to
// know that it's silent.
func TestOthersCantFollowTheirNewLeader(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602, sim.RXS602, sim.RXS602)
	l.play("song", ConnectRequest{ZoneIDs: l.ids("b.main", "a.main", "c.main", "d.main"), ReceiverID: l.id("b")})
	l.wantHears("song", "b.main", "a.main", "c.main", "d.main")
	first := sync.OnceFunc(func() {
		l.when("a", "main/setInput", func() {
			l.sims["a"].SetInputByRemote("main", "av1")
			l.sims["d"].Refuse("dist/setClientInfo", yxc.CodeInternalError, -1)
		})
	})
	result, err := l.Connect(t.Context(), ConnectRequest{ZoneIDs: l.ids("b.main"), Input: "hdmi1", Before: func(Saved) { first() }})
	must(t, err)
	if len(result.Moves) != 1 || !slices.Equal(result.Moves[0].Route.ZoneIDs, l.ids("c.main")) {
		t.Errorf("moves %+v, want that c goes on", result.Moves)
	}
	if len(result.Failed) != 1 || result.Failed[0].ZoneID != l.id("d.main") {
		t.Errorf("problems for people: %+v, want one about d", result.Failed)
	}
}

// TestOthersGetASecondTry: a zone that fell out of the new group joins again. The selected zones don't need another attempt for
// that, which would interrupt their music.
func TestOthersGetASecondTry(t *testing.T) {
	p := quick
	p.react = 300 * time.Millisecond
	l := newLab(t, labOptions{pace: &p}, sim.RXA6A, sim.RXS602, sim.RXS602)
	l.play("song", ConnectRequest{ZoneIDs: l.ids("a.main")})
	l.sims["c"].SetInputByRemote("main", yxc.InputMCLink)
	a, w := l.watching("a.main", "b.main", "c.main")
	d := newDraft(w)
	d.moves = []move{{
		from: source{l.id("b"), yxc.InputServer}, to: source{l.id("a"), yxc.InputServer}, lead: l.id("a.main"), zones: l.ids("a.main", "c.main"),
	}}
	a.expect(d)
	r := a.runner()
	result := r.conclude(t.Context(), d)
	if len(result.Moves) != 1 || len(result.Moves[0].Route.ZoneIDs) != 2 || len(r.missed)+len(r.failed) > 0 {
		t.Fatalf("moves %+v, missed %v, failed %v", result.Moves, r.missed, r.failed)
	}
	l.start("song", &Result{Route: &result.Moves[0].Route})
	l.wantHears("song", "a.main", "c.main")
}

// TestOthersLinkedByAnotherApp: a zone that somebody linked to other music meanwhile waits for nothing, although it is still on
// the input for links.
func TestOthersLinkedByAnotherApp(t *testing.T) {
	p := quick
	p.react = 300 * time.Millisecond
	l := newLab(t, labOptions{pace: &p}, sim.RXA6A, sim.RXS602, sim.RXS602, sim.RXS602)
	l.play("song", ConnectRequest{ZoneIDs: l.ids("a.main")})
	l.play("other", ConnectRequest{ZoneIDs: l.ids("d.main", "c.main"), ReceiverID: l.id("d")})
	l.wantHears("other", "c.main", "d.main")
	a, w := l.watching("a.main", "b.main", "c.main")
	d := newDraft(w)
	d.moves = []move{{
		from: source{l.id("b"), yxc.InputServer}, to: source{l.id("a"), yxc.InputServer}, lead: l.id("a.main"), zones: l.ids("a.main", "c.main"),
	}}
	a.expect(d)
	r := a.runner()
	if result := r.conclude(t.Context(), d); len(result.Moves) != 1 || len(r.failed) > 0 {
		t.Errorf("moves %+v, failed %v", result.Moves, r.failed)
	}
	l.wantHears("other", "c.main", "d.main")
}

// TestLeaderThatCantPlay: a zone that was to play for the others doesn't take its new input. It doesn't stay on in silence.
func TestLeaderThatCantPlay(t *testing.T) {
	for _, woken := range []bool{false, true} {
		t.Run(map[bool]string{false: "was on", true: "was woken"}[woken], func(t *testing.T) {
			t.Parallel()
			l := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602)
			l.sims["a"].SetInputByRemote("main", "av1")
			l.LookAgain(t.Context(), l.ids("a.main"))
			l.play("song", ConnectRequest{ZoneIDs: l.ids("b.main", "a.main"), ReceiverID: l.id("b")})
			l.wantHears("song", "b.main", "a.main")
			if woken {
				l.remember(t.Context(), func(m *memory) { m.Woken = l.ids("a.main") })
			}
			l.sims["a"].Refuse("main/setInput", yxc.CodeInternalError, 1)
			result, err := l.Connect(t.Context(), ConnectRequest{ZoneIDs: l.ids("b.main"), Input: "hdmi1"})
			must(t, err)
			if len(result.Failed) != 1 || result.Failed[0].ZoneID != l.id("a.main") {
				t.Errorf("problems for people: %+v, want one about a", result.Failed)
			}
			l.wantOn(!woken, "a.main")
			if !woken {
				l.wantHears("input:av1", "a.main")
			}
		})
	}
}

// TestAnotherActionIsNoRemote: an action that needs more receivers lets go of the ones it has. What yamusi does there meanwhile
// isn't a person's choice.
func TestAnotherActionIsNoRemote(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXS602, sim.RXS602)
	l.sims["b"].SetInputByRemote("main", "av1")
	l.LookAgain(t.Context(), l.ids("b.main"))
	a, w := l.watching("b.main")
	a.zones = l.ids("a.main", "b.main") // Or the others would end it.
	a.expect(newDraft(w))
	other, _ := l.watching("a.main")
	grown := make(chan error, 1)
	go func() {
		_, err := a.claim(l.ids("a", "b"))
		grown <- err
	}()
	_, err := l.Connect(t.Context(), ConnectRequest{ZoneIDs: l.ids("b.main"), Input: "hdmi1"}) // Waits until b is free.
	must(t, err)
	other.finish()
	must(t, <-grown)
	a.notice(l.snapshot())
	if len(a.theirs) > 0 {
		t.Errorf("somebody seems to have used the remote of %v", l.short(a.theirs))
	}
}

// TestRemoteWhileMainDoesntAnswer: the look at the zone itself is enough.
func TestRemoteWhileMainDoesntAnswer(t *testing.T) {
	p := quick
	p.active, p.idle = time.Minute, time.Minute // Only the action itself asks for the state.
	l := newLab(t, labOptions{pace: &p}, sim.RXA6A)
	l.sims["a"].SetInputByRemote("zone2", yxc.InputMainSync)
	l.LookAgain(t.Context(), l.ids("a.main"))
	a, w := l.watching("a.main")
	a.expect(newDraft(w))
	l.sims["a"].Refuse("main/getStatus", yxc.CodeInternalError, -1)
	l.sims["a"].SetInputByRemote("zone2", "av1")
	d, err := l.find(l.id("a"))
	must(t, err)
	if !a.runner().takenNow(t.Context(), d, yxc.Zone2) {
		t.Error("yamusi doesn't know that somebody chose something else")
	}
}

// TestRemoteSwitchesBack: a zone that is part of a plan again counts like the others.
func TestRemoteSwitchesBack(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXS602)
	l.sims["a"].SetInputByRemote("main", "hdmi1")
	l.LookAgain(t.Context(), l.ids("a.main"))
	a, w := l.watching("a.main")
	a.expect(newDraft(w))
	l.sims["a"].SetInputByRemote("main", "av1")
	l.LookAgain(t.Context(), a.zones)
	w = l.snapshot()
	a.notice(w)
	wantIDs(t, l.short(a.theirs), "a.main")
	d := newDraft(w)
	d.do(step{kind: stepInput, receiver: l.id("a"), zones: []string{yxc.ZoneMain}, input: yxc.InputServer})
	a.expect(d)
	problems := map[string]string{l.id("a.main"): "couldn't join"}
	if a.forgive(problems); len(problems) == 0 {
		t.Error("yamusi hides a problem in the zone, as if it still weren't part of this")
	}
}

// TestRemoteTakesTheLastLeader: yamusi can't send music to the receiver that is left. It woke the zone there, so it turns it
// off again.
func TestRemoteTakesTheLastLeader(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXS602, sim.RXS602, sim.RXS602)
	l.play("song", ConnectRequest{ZoneIDs: l.ids("b.main", "a.main", "c.main"), ReceiverID: l.id("b")})
	l.wantHears("song", "b.main", "a.main", "c.main")
	c, err := l.find(l.id("c"))
	must(t, err)
	l.mu.Lock()
	c.transport = nil
	l.mu.Unlock()
	l.remember(t.Context(), func(m *memory) { m.Woken = l.ids("c.main") })
	first := sync.OnceFunc(func() {
		l.when("a", "main/setInput", func() { l.sims["a"].SetInputByRemote("main", "av1") })
	})
	result, err := l.Connect(t.Context(), ConnectRequest{ZoneIDs: l.ids("b.main"), Input: "hdmi1", Before: func(Saved) { first() }})
	must(t, err)
	l.wantOn(false, "c.main")
	l.wantHears("input:av1", "a.main")
	if len(result.Moves) > 0 || !slices.Contains(result.Ended, l.id("b")) {
		t.Errorf("moves %+v, ended %v", result.Moves, result.Ended)
	}
	if len(result.Failed) != 1 || result.Failed[0].ZoneID != l.id("c.main") {
		t.Errorf("problems for people: %+v, want one about c", result.Failed)
	}
}

// TestRemoteDuringARestore: what somebody chooses while zones go back is newer than what they go back to. The others go back.
func TestRemoteDuringARestore(t *testing.T) {
	for name, c := range map[string]struct {
		// off are zones to go back to standby. The others hear the TV of their own receiver.
		off      []string
		at       string
		endpoint string
		press    func(r *sim.Receiver)
		want     string
	}{
		"between two steps": {[]string{"a.main"}, "a", "main/setPower", func(r *sim.Receiver) { r.SetInputByRemote("main", "av1") }, "input:av1"},
		"turned off":        {[]string{"a.main"}, "a", "main/setPower", func(r *sim.Receiver) { r.SetPowerByRemote("main", false) }, ""},
		// c is about to be turned off, too, and somebody wants it on.
		"on the way to standby": {[]string{"a.main", "c.main"}, "b", "dist/stopDistribution", func(r *sim.Receiver) { r.SetInputByRemote("main", "av1") }, "input:av1"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := newLab(t, labOptions{}, sim.RXS602, sim.RXS602, sim.RXS602)
			for _, name := range []string{"a", "b", "c"} {
				l.sims[name].SetInputByRemote("main", "hdmi1")
				l.sims[name].SetPowerByRemote("main", !slices.Contains(c.off, name+".main"))
			}
			zones := l.ids("a.main", "b.main", "c.main")
			l.LookAgain(t.Context(), zones)
			before := l.Save(zones)
			l.play("song", ConnectRequest{ZoneIDs: zones, ReceiverID: l.id("b")})
			l.wantHears("song", "a.main", "b.main", "c.main")
			l.when(c.at, c.endpoint, func() { c.press(l.sims["c"]) })
			out, err := l.Restore(t.Context(), RestoreRequest{To: before})
			must(t, err)
			l.wantHears(c.want, "c.main")
			l.wantOn(c.want != "", "c.main")
			l.wantHears("input:hdmi1", "b.main")
			l.wantOn(false, "a.main")
			if len(out.Failed) > 0 || slices.Contains(out.Skipped, l.id("c.main")) {
				t.Errorf("failed %+v, skipped %v", out.Failed, l.short(out.Skipped))
			}
		})
	}
}

// TestRemoteTakesMusicThatGoesBack: the rest hears it again, from another receiver if somebody took the leader. If all zones are
// taken, there is nothing to start, and that is no problem.
func TestRemoteTakesMusicThatGoesBack(t *testing.T) {
	for _, taken := range [][]string{{"leader"}, {"leader", "other"}} {
		t.Run(strings.Join(taken, " and "), func(t *testing.T) {
			t.Parallel()
			p := quick
			p.react = 500 * time.Millisecond
			l := newLab(t, labOptions{pace: &p}, sim.RXS602, sim.RXS602)
			zones := l.ids("a.main", "b.main")
			l.play("song", ConnectRequest{ZoneIDs: zones, ReceiverID: l.id("a")})
			l.wantHears("song", "a.main", "b.main")
			before := l.Save(zones)
			for _, id := range zones {
				_, err := l.Connect(t.Context(), ConnectRequest{ZoneIDs: []string{id}, Input: "hdmi1", ReceiverID: strings.TrimSuffix(id, ".main")})
				must(t, err)
			}
			l.wantHears("input:hdmi1", "a.main", "b.main")
			press := sync.OnceFunc(func() {
				for _, name := range []string{"a", "b"} {
					if len(taken) == 2 || l.zone(name+".main").Input == yxc.InputServer {
						l.sims[name].SetInputByRemote("main", "av1")
					}
				}
			})
			l.when("a", "dist/startDistribution", press)
			l.when("b", "dist/startDistribution", press)
			out, err := l.Restore(t.Context(), RestoreRequest{To: before, Music: l.ids("a")})
			must(t, err)
			if len(out.Failed) > 0 {
				t.Errorf("problems for people: %+v", out.Failed)
			}
			free := slices.DeleteFunc([]string{"a.main", "b.main"}, func(zone string) bool { return l.zone(zone).Hears == "input:av1" })
			if len(free) != 2-len(taken) || len(out.Music) != len(free) {
				t.Fatalf("%q go back, with the music %+v", free, out.Music)
			}
			for _, m := range out.Music {
				l.start("song", &Result{Route: &m.Route})
				l.wantHears("song", free...)
			}
		})
	}
}

// TestRemoteTakesTheOnlyOneThatAnswers: the zone that is away is a problem, but not the one that somebody took.
func TestRemoteTakesTheOnlyOneThatAnswers(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXS602, sim.RXS602)
	zones := l.ids("a.main", "b.main")
	l.play("song", ConnectRequest{ZoneIDs: zones, ReceiverID: l.id("a")})
	l.wantHears("song", "a.main", "b.main")
	before := l.Save(zones)
	_, err := l.Connect(t.Context(), ConnectRequest{ZoneIDs: l.ids("a.main"), Input: "hdmi1"})
	must(t, err)
	l.sims["b"].SetOffline(true)
	l.eventually("b is away", func() bool { return !l.snapshot().receiver(l.id("b")).online })
	back := l.NewReturn(zones)
	l.sims["a"].SetInputByRemote("main", "av1")
	out, err := l.Restore(t.Context(), RestoreRequest{To: before, Music: l.ids("a"), Return: back})
	must(t, err)
	l.wantHears("input:av1", "a.main")
	if len(out.Failed) != 1 || out.Failed[0].ZoneID != l.id("b.main") {
		t.Errorf("problems for people: %+v, want one about b", out.Failed)
	}
}
