package player

import (
	"database/sql"
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/sim"
)

// heard is what each zone plays, by the short name of the zone.
func (l *lab) heard(zones ...string) map[string]string {
	all := map[string]string{}
	for _, zone := range zones {
		z := l.zone(zone)
		all[zone] = l.song(z.Hears)
		if !z.On {
			all[zone] = "off"
		}
	}
	return all
}

// TestUndoAfterEverything does something and undoes it. All zones must hear the same again, at about the same place.
func TestUndoAfterEverything(t *testing.T) {
	for seed := range seeds(3) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			l := newLab(t, labOptions{songs: []float64{4000, 4000, 4000, 4000, 4000, 4000}}, sim.RXA6A, sim.RXS602, sim.RXS602)
			rng := rand.New(rand.NewPCG(seed, 1)) //nolint:gosec // Tests should do the same every time.
			zones := []string{"a.main", "a.zone2", "b.main", "c.main"}
			some := func() []string {
				list := slices.Clone(zones)
				rng.Shuffle(len(list), func(i, j int) { list[i], list[j] = list[j], list[i] })
				return list[:1+rng.IntN(3)]
			}
			play := func() (*Outcome, error) {
				return l.Play(t.Context(), PlayRequest{ZoneIDs: l.ids(some()...), Item: l.album(numbers[rng.IntN(6)]), Resolve: "auto"})
			}
			for range 2 {
				_, err := play()
				must(t, err)
			}
			if rng.IntN(2) == 0 {
				l.sims["c"].SetInputByRemote("main", "hdmi2")
			}
			for step := range 5 {
				if rng.IntN(3) == 0 {
					_, _ = l.Control(t.Context(), ControlRequest{ZoneIDs: l.ids(some()...), Command: CommandPause, Resolve: "auto"})
				}
				l.wantAgreement()
				before, streams := l.heard(zones...), l.streams()
				var out *Outcome
				var err error
				var what string
				moves := slices.IndexFunc(streams, func(s model.Stream) bool { return s.Owned })
				switch n := rng.IntN(7); {
				case n < 2, n > 4 && moves < 0:
					what = "play"
					out, err = play()
				case n == 2:
					what = "stop"
					out, err = l.Stop(t.Context(), StopRequest{ZoneIDs: l.ids(some()...), Off: rng.IntN(2) == 0, Resolve: "auto"})
				case n == 3:
					what = "all off"
					out, err = l.AllOff(t.Context())
				case n == 4:
					what = "input"
					out, err = l.Play(t.Context(), PlayRequest{ZoneIDs: l.ids(some()...), Item: model.PlayItem{Kind: "input", ID: "tuner"}, Resolve: "auto"})
				default:
					what = "move"
					s := streams[moves]
					out, err = l.Transfer(t.Context(), TransferRequest{StreamID: s.ID, ZoneIDs: s.ZoneIDs[:1], To: l.ids(some()...), Resolve: "auto"})
				}
				must(t, err)
				if rng.IntN(2) == 0 {
					l.wantAgreement()
				}
				after := l.heard(zones...)
				if out.UndoID == "" {
					t.Fatalf("step %d: no undo for %s", step, what)
				}
				_, err = l.Undo(t.Context(), out.UndoID)
				must(t, err)
				l.wantAgreement()
				if got := l.heard(zones...); !maps.Equal(got, before) {
					t.Fatalf("step %d, %s:\nbefore %v\nafter  %v\nundone %v\nstreams before %+v", step, what, before, after, got, streams)
				}
				for _, s := range streams {
					if now := l.stream(s.ID); s.Owned && (now.State != s.State || now.Queue.Length != s.Queue.Length) {
						t.Errorf("step %d, %s: the stream was %+v, and is %+v", step, what, s, now)
					}
				}
			}
			if n := len(l.resumables()); n > 1 {
				t.Errorf("%d resumables", n)
			}
		})
	}
}

// TestRemoteWins switches a zone with the remote at any moment. Yamusi must never switch it back.
func TestRemoteWins(t *testing.T) {
	for seed := range seeds(5) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			l := newLab(t, labOptions{songs: []float64{40, 4000, 40, 4000, 4000}, change: func(_ string, o *sim.Options) {
				o.BuildDelay, o.StartDelay, o.PowerOnDelay = 50*time.Millisecond, 20*time.Millisecond, 20*time.Millisecond
				o.Quirks.DropEvents = seed%3 == 0
				o.Quirks.DropNext = int(seed % 2)
			}}, sim.RXA6A, sim.RXS602, sim.RXS602)
			rng := rand.New(rand.NewPCG(seed, 2)) //nolint:gosec // Tests should do the same every time.
			zones := []string{"a.main", "a.zone2", "b.main", "c.main"}
			for range 3 {
				first := numbers[rng.IntN(3)]
				_, err := l.Play(t.Context(), PlayRequest{ZoneIDs: l.ids(zones...), Item: l.album(first), Resolve: "auto"})
				must(t, err)
				if rng.IntN(2) == 0 {
					l.wantHears(first, "a.main")
				}
				switch rng.IntN(4) {
				case 0:
					l.control(CommandNext, zones...)
				case 1:
					l.control(CommandPause, zones...)
				}
				time.Sleep(time.Duration(rng.IntN(2200)) * time.Millisecond)
				zone := zones[rng.IntN(len(zones))]
				r, key := l.sims[zone[:1]], zone[2:]
				off := rng.IntN(2) == 0
				want := "input:hdmi1"
				if off {
					want = "off"
					r.SetPowerByRemote(key, false)
				} else {
					r.SetInputByRemote(key, "hdmi1")
				}
				l.wantAgreement()
				for _, r := range l.resumables() {
					if strings.HasPrefix(r.Reason, "Another app") {
						t.Fatalf("gave way to nobody: %+v", r)
					}
				}
				if got := l.heard(zone)[zone]; got != want {
					t.Fatalf("%s hears %q, but somebody chose %q", zone, got, want)
				}
				rest := without(zones, []string{zone})
				streams := l.streams()
				t.Logf("%s chose %s: %v, %d streams", zone, want, l.heard(rest...), len(streams))
			}
		})
	}
}

// TestPlaysAreCountedOnce skips, seeks, pauses, and restarts, and then compares with what was heard.
func TestPlaysAreCountedOnce(t *testing.T) {
	// The songs are long enough for a slow computer: none ends or counts by accident for some seconds after each step.
	l := newLab(t, labOptions{songs: []float64{240, 400, 400, 60, 4000}}, sim.RXS602)
	out := l.play("one", "a.main")
	at := func(title string, position float64) {
		t.Helper()
		l.eventually(fmt.Sprintf("%s is at %v", title, position), func() bool {
			s := l.stream(out.StreamID)
			return s.Now.Title == title && s.State == model.StatePlaying &&
				time.Duration(s.Position*float64(time.Second))+time.Since(s.PositionAt)*speed >= time.Duration(position*float64(time.Second))
		})
	}
	seek := func(position float64) {
		t.Helper()
		_, err := l.Control(t.Context(), ControlRequest{ZoneIDs: l.ids("a.main"), Command: CommandSeek, Position: position})
		must(t, err)
	}
	at("one", 125) // Counts.
	l.control(CommandPause, "a.main")
	l.control(CommandResume, "a.main")
	at("one", 130)
	l.stop()
	l.open(labOptions{})
	at("one", 135)
	seek(0) // Still the same play.
	at("one", 125)
	l.control(CommandNext, "a.main")
	at("two", 10)
	seek(390) // Two is hardly heard.
	at("three", 5)
	l.control(CommandNext, "a.main")
	at("five", 1) // Four was heard from start to end.
	want := map[string]int{"one": 1, "two": 0, "three": 0, "four": 1}
	l.eventually("the plays are recorded", func() bool { return l.plays("four") == 1 })
	for title, n := range want {
		if got := l.plays(title); got != n {
			t.Errorf("%s has %d plays, want %d", title, got, n)
		}
	}
}

// plays asks the database how often a song was played.
func (l *lab) plays(title string) int {
	l.t.Helper()
	db, err := sql.Open("sqlite", l.path)
	must(l.t, err)
	defer func() { _ = db.Close() }()
	count := 0
	must(l.t, db.QueryRowContext(l.t.Context(), "SELECT coalesce(sum(count), 0) FROM plays WHERE track_id = ?", l.songs[title]).Scan(&count))
	return count
}
