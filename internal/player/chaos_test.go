package player

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/sim"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

// seeds is how many random runs a test does. The environment can ask for more, to look for rare problems.
func seeds(usual uint64) uint64 {
	if n, err := strconv.ParseUint(os.Getenv("YAMUSI_TEST_SEEDS"), 10, 64); err == nil {
		return n
	}
	return usual
}

// TestChaos lets a household do anything, with receivers that misbehave, lose their network, and yamusi restarting. When
// everybody is quiet again, yamusi must show exactly what the zones hear.
func TestChaos(t *testing.T) {
	quirks := map[string]func(*sim.Quirks){
		"polite":           func(*sim.Quirks) {},
		"slow":             func(q *sim.Quirks) { q.Delay = 15 * time.Millisecond },
		"without events":   func(q *sim.Quirks) { q.DropEvents = true },
		"refuses pause":    func(q *sim.Quirks) { q.RefusePause = true },
		"starts over":      func(q *sim.Quirks) { q.RestartOnResume = true },
		"drops the next":   func(q *sim.Quirks) { q.DropNext = -1 },
		"fails to link":    func(q *sim.Quirks) { q.FailLinks = 3 },
		"ignores play":     func(q *sim.Quirks) { q.IgnorePlay = 3 },
		"hides leader":     func(q *sim.Quirks) { q.HideLeader = 10 },
		"unlinks on input": func(q *sim.Quirks) { q.UnlinkOnInputChange = true },
		"everything": func(q *sim.Quirks) {
			*q = sim.Quirks{
				Delay: 5 * time.Millisecond, DropEvents: true, RefusePause: true, RestartOnResume: true, IgnoreSeek: true,
				DropNext: 5, FailLinks: 2, IgnorePlay: 3, HideLeader: 5, UnlinkOnInputChange: true,
			}
		},
	}
	for name, change := range quirks {
		for seed := range seeds(1) {
			t.Run(fmt.Sprintf("%s %d", name, seed), func(t *testing.T) {
				o := labOptions{songs: []float64{400, 30, 400, 1, 1.5, 400, 60, 400}, change: func(_ string, o *sim.Options) {
					o.BuildDelay, o.StartDelay, o.PowerOnDelay = 30*time.Millisecond, 10*time.Millisecond, 20*time.Millisecond
					change(&o.Quirks)
				}}
				l := newLab(t, o, sim.RXA6A, sim.RXS602, sim.RXS602)
				zones := []string{"a.main", "a.zone2", "b.main", "c.main"}
				for round := range uint64(2) {
					var household sync.WaitGroup
					for person := range uint64(4) {
						household.Go(func() {
							rng := rand.New(rand.NewPCG(seed*10+round, person)) //nolint:gosec // Tests should do the same every time.
							for range 10 {
								if person == 2 && rng.IntN(3) == 0 {
									r := l.sims[zones[rng.IntN(len(zones))][:1]]
									r.SetOffline(true)
									time.Sleep(time.Duration(rng.IntN(400)) * time.Millisecond)
									r.SetOffline(false)
								}
								l.anything(rng, zones, person == 3)
								time.Sleep(time.Duration(rng.IntN(60)) * time.Millisecond)
							}
						})
					}
					household.Wait()
					for _, stream := range l.streams() { // A second of music on repeat never holds still.
						if stream.Owned {
							_ = l.SetRepeat(l.edit(stream.ID), model.RepeatOff) // It may have ended.
						}
					}
					l.wantAgreement()
					l.stop()
					l.open(o)
					l.wantAgreement()
				}
			})
		}
	}
}

// wantAgreement waits until the streams are what the zones hear, and stay that.
func (l *lab) wantAgreement() {
	l.t.Helper()
	why, since := "", time.Time{}
	for deadline := time.Now().Add(patience); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if why = l.disagreement(); why != "" {
			since = time.Time{}
			continue
		}
		if since.IsZero() {
			since = time.Now()
		}
		if time.Since(since) > 700*time.Millisecond {
			return
		}
	}
	l.show()
	l.t.Errorf("no agreement: %s", why)
}

func (l *lab) disagreement() string {
	streams := l.streams()
	hears := map[string]string{}
	for name, r := range l.sims {
		for _, z := range r.State().Zones {
			hears[l.id(name)+"."+z.ID] = l.song(z.Hears)
		}
	}
	shown := map[string]string{}
	for _, s := range streams {
		if s.State == model.StateLoading {
			return "a stream is still loading"
		}
		for _, zone := range s.ZoneIDs {
			if other, twice := shown[zone]; twice {
				return zone + " is in two streams, also in " + other
			}
			shown[zone] = s.ID
			switch {
			case s.State == model.StatePlaying && s.Owned && hears[zone] != s.Now.Title:
				return fmt.Sprintf("%s hears %q instead of %q", zone, hears[zone], s.Now.Title)
			case s.State != model.StatePlaying && s.Owned && hears[zone] != "":
				return fmt.Sprintf("%s hears %q while %s", zone, hears[zone], s.State)
			}
		}
		if off := l.offBy(s); off.Abs() > 8*time.Second { // That is 0.4 seconds here.
			return fmt.Sprintf("the position of %s is off by %s", s.Now.Title, off)
		}
	}
	for zone, song := range hears {
		if slices.Contains(numbers, song) && shown[zone] == "" {
			return fmt.Sprintf("%s hears %q, but no stream has it", zone, song)
		}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, s := range l.Player.streams {
		if s.held != 0 || s.busy != 0 {
			return fmt.Sprintf("held %d, busy %d", s.held, s.busy)
		}
	}
	if len(l.actions) > 0 {
		return "an action never ends"
	}
	return ""
}

// offBy is how far a stream's position is from where its receiver really is. The address says where it started.
func (l *lab) offBy(s model.Stream) time.Duration {
	if !s.Owned || s.State != model.StatePlaying {
		return 0
	}
	shown := time.Duration(s.Position*float64(time.Second)) + time.Since(s.PositionAt)*speed
	for _, r := range l.sims {
		at := r.State().Player
		if at.Playback != yxc.PlaybackPlay || !strings.Contains(at.URL, "/media/"+s.Now.TrackID+"/") || !l.leads(s.ID, r) {
			continue
		}
		start, _, _ := strings.Cut(path.Base(at.URL), "-")
		millis, _ := strconv.Atoi(start)
		return min(shown, time.Duration(s.Now.Duration*float64(time.Second))) - time.Duration(millis)*time.Millisecond - at.Position
	}
	return 0
}

func (l *lab) leads(streamID string, r *sim.Receiver) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	s := l.find(streamID)
	return s != nil && s.route.ReceiverID == r.DeviceID()
}
