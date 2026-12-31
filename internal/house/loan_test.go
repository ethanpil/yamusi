package house

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/events"
	"github.com/ethanpil/yamusi/internal/musiccast/sim"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

func (l *lab) lend() *Loan {
	l.t.Helper()
	loan, err := l.Lend(l.t.Context())
	must(l.t, err)
	l.t.Cleanup(func() { loan.Return(context.Background()) })
	return loan
}

func (l *lab) turnOn(zone string) {
	l.t.Helper()
	name, key, _ := strings.Cut(zone, ".")
	l.sims[name].SetPowerByRemote(key, true)
	l.eventually("the zone is on", func() bool { z, _ := l.Zone(l.id(zone)); return z.Power })
}

func newLabWithEvents(t *testing.T, o labOptions, fixtures ...string) *lab {
	t.Helper()
	listener := events.Listen(t.Context(), 0, o.options.Log)
	o.options.Events = listener
	return newLab(t, o, fixtures...)
}

// TestNobodyUsesLentReceivers calls everything that could. New commands belong in here.
func TestNobodyUsesLentReceivers(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602)
	l.play("one", ConnectRequest{ZoneIDs: l.ids("a.main", "b.main")})
	ctx, main, a := t.Context(), l.id("a.main"), l.id("a")
	saved := l.Save(l.ids("a.main", "b.main"))
	must(t, l.SetSleep(ctx, l.ids("b.main"), 1))
	loan := l.lend()
	if _, err := l.Lend(ctx); !errors.Is(err, ErrTesting) {
		t.Errorf("a second loan: %v", err)
	}
	for _, r := range l.sims {
		r.ForgetCalls()
	}
	player, err := l.Player(a)
	must(t, err)
	result := func(_ any, err error) error { return err }
	for name, err := range map[string]error{
		"Add":                result(l.Add(ctx, l.sims["a"].Host()+":1")),
		"AllOff":             result(l.AllOff(ctx)),
		"Connect":            result(l.Connect(ctx, ConnectRequest{ZoneIDs: []string{main}, Input: "hdmi1"})),
		"Forget":             l.Forget(ctx, a),
		"PowerOn":            result(l.PowerOn(ctx, l.ids("a.zone2"), "")),
		"Presets":            result(l.Presets(ctx, a)),
		"RecallPreset":       l.RecallPreset(ctx, main, 1),
		"Release":            result(l.Release(ctx, ReleaseRequest{ZoneIDs: []string{main}, Off: true})),
		"Restore":            result(l.Restore(ctx, RestoreRequest{To: saved})),
		"RestoreVolume":      result(l.RestoreVolume(ctx, saved.Zones[0], saved.Zones[0])),
		"Search":             l.Search(ctx),
		"SetMute":            l.SetMute(ctx, []string{main}, true),
		"SetSleep":           l.SetSleep(ctx, []string{main}, 5),
		"SetSound":           l.SetSound(ctx, main, "bass", 1),
		"SetVolume":          l.SetVolume(ctx, main, 10),
		"SetVolumes":         l.SetVolumes(ctx, []string{main}, 10),
		"StorePreset":        l.StorePreset(ctx, a, 1),
		"StoreTunerPreset":   l.StoreTunerPreset(ctx, a, 1),
		"SwitchTunerPreset":  l.SwitchTunerPreset(ctx, a, true),
		"Tune":               l.Tune(ctx, a, Tuning{Band: yxc.BandFM, Frequency: 98500}),
		"the player's Pause": player.Pause(ctx),
	} {
		if !errors.Is(err, ErrTesting) {
			t.Errorf("%s: %v", name, err)
		}
	}
	l.LookAgain(ctx, []string{main})
	l.Refresh(ctx, a)
	l.RestoreVolumes(ctx, saved.Zones)
	_, _ = l.Art(ctx, a)
	_, _ = l.Tuner(ctx, a)
	l.handleEvent(netip.MustParseAddr(l.sims["a"].Host()), &yxc.Event{DeviceID: a, Main: &yxc.ZoneEvent{StatusUpdated: true}})
	time.Sleep(time.Second) // Polls, tidying, and discovery are much more frequent.
	for name, r := range l.sims {
		for _, call := range r.Calls() {
			t.Errorf("%s got %s", name, call.Endpoint)
		}
	}
	for _, r := range l.Receivers() {
		if !r.Online {
			t.Errorf("%s counts as offline", r.Name)
		}
	}
	loan.Return(ctx)
	loan.Return(ctx)
	must(t, l.SetVolume(ctx, main, 10))
	l.wantPolite()
}

func TestTheStateIsFrozenDuringALoan(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602)
	l.turnOn("a.main")
	l.sims["b"].SetInputByRemote("main", "hdmi2")
	l.eventually("the input is known", func() bool { z, _ := l.Zone(l.id("b.main")); return z.Input == "hdmi2" })
	must(t, l.SetSleep(t.Context(), l.ids("a.main", "b.main"), 60))
	loan := l.lend()
	// What a test does.
	l.sims["a"].SetPowerByRemote("main", false)
	l.sims["b"].SetInputByRemote("main", "hdmi1")
	time.Sleep(300 * time.Millisecond)
	if z, _ := l.Zone(l.id("a.main")); !z.Power {
		t.Error("the state changed")
	}
	l.sims["a"].SetPowerByRemote("main", true)
	loan.Return(t.Context())
	if z, _ := l.Zone(l.id("b.main")); z.Input != "hdmi1" {
		t.Errorf("after the test, the house still thinks of %s", z.Input)
	}
	time.Sleep(300 * time.Millisecond)
	for _, id := range l.ids("a.main", "b.main") {
		if z, _ := l.Zone(id); z.SleepAt == nil {
			t.Errorf("the sleep timer of %s is lost", id)
		}
	}
}

func TestSleepTimerDuringALoan(t *testing.T) {
	var ahead atomic.Int64
	now := func() time.Time { return time.Now().Add(time.Duration(ahead.Load())) }
	l := newLab(t, labOptions{now: now}, sim.RXS602)
	l.turnOn("a.main")
	must(t, l.SetSleep(t.Context(), l.ids("a.main"), 10))
	loan := l.lend()
	ahead.Store(int64(time.Hour)) // Much later than sleepGrace after the timer.
	signal(l.sleepers)
	time.Sleep(300 * time.Millisecond)
	l.wantOn(true, "a.main")
	loan.Return(t.Context())
	l.eventually("the zone is off", func() bool { return !l.zone("a.main").On })
}

// The timer was up long before the test, but waited for a song that the test ended.
func TestSleepTimerForASongDuringALoan(t *testing.T) {
	var ahead atomic.Int64
	var over atomic.Bool
	now := func() time.Time { return time.Now().Add(time.Duration(ahead.Load())) }
	begin := time.Now()
	l := newLab(t, labOptions{now: now, options: Options{SongEnds: func(zones []string) map[string]time.Time {
		if over.Load() {
			return nil
		}
		return map[string]time.Time{zones[0]: begin.Add(50 * time.Minute)}
	}}}, sim.RXS602)
	l.turnOn("a.main")
	must(t, l.SleepAfterSong(t.Context(), l.ids("a.main"), 0))
	l.eventually("the end of the song is known", func() bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		return !l.memory.SleepSongs[l.id("a.main")].Ends.IsZero()
	})
	ahead.Store(int64(40 * time.Minute))
	loan := l.lend()
	over.Store(true)
	ahead.Store(int64(85 * time.Minute))
	loan.Return(t.Context())
	l.eventually("the zone is off", func() bool { return !l.zone("a.main").On })
}

func TestLendWaitsForChanges(t *testing.T) {
	l := newLab(t, labOptions{change: func(_ string, o *sim.Options) { o.PowerOnDelay = 700 * time.Millisecond }}, sim.RXS602)
	l.sims["a"].SetPowerByRemote("main", false)
	l.eventually("the zone is off", func() bool { z, _ := l.Zone(l.id("a.main")); return !z.Power })
	began := make(chan error, 1)
	go func() {
		_, err := l.PowerOn(context.WithoutCancel(t.Context()), l.ids("a.main"), "")
		began <- err
	}()
	l.eventually("it turns on", func() bool { return len(l.sims["a"].CallsTo("main/setPower")) > 0 })
	loan := l.lend()
	select {
	case err := <-began:
		must(t, err)
	default:
		t.Error("the loan began in the middle of a change")
	}
	loan.Return(t.Context())

	done, err := l.job()
	must(t, err)
	short, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if _, err := l.Lend(short); err == nil {
		t.Error("it didn't wait")
	}
	done()
	must(t, l.SetVolume(t.Context(), l.id("a.main"), 10)) // The gate is open again.
}

func TestEventsGoToTheTest(t *testing.T) {
	l := newLabWithEvents(t, labOptions{}, sim.RXS602)
	loan := l.lend()
	if loan.Port() == 0 {
		t.Fatal("no port")
	}
	var heard atomic.Int64
	detach := loan.Attach(func(_ netip.Addr, e *yxc.Event) {
		if e.DeviceID == l.id("a") {
			heard.Add(1)
		}
	})
	l.sims["a"].SetVolumeByRemote("main", 33)
	l.eventually("the event is there", func() bool { return heard.Load() > 0 })
	detach()
	before := heard.Load()
	l.sims["a"].SetVolumeByRemote("main", 34)
	loan.Return(t.Context())
	if heard.Load() != before {
		t.Error("it still hears events")
	}
	if z, _ := l.Zone(l.id("a.main")); z.Volume == 0 {
		t.Errorf("the volume is %d", z.Volume)
	}
}

func TestReturnWithASilentReceiver(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602)
	l.turnOn("a.main")
	loan := l.lend()
	l.sims["b"].SetOffline(true)
	loan.Return(t.Context())
	must(t, l.SetMute(t.Context(), l.ids("a.main"), true))
	l.eventually("the other counts as offline", func() bool {
		i := slices.IndexFunc(l.Receivers(), func(r model.Receiver) bool { return r.ID == l.id("b") })
		return !l.Receivers()[i].Online
	})
	l.sims["b"].SetOffline(false)
	l.eventually("it is back", func() bool { r, _ := l.Receiver(l.id("b")); return r.Online })
}

func TestLinkedZones(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602)
	l.play("one", ConnectRequest{ZoneIDs: l.ids("a.main", "b.main")})
	if got := l.short(l.LinkedZones()); len(got) != 1 || !strings.HasSuffix(got[0], ".main") {
		t.Errorf("got %v", got)
	}
}

func TestBorrow(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602)
	ctx, a := t.Context(), l.id("a")
	lent, giveBack, err := l.Borrow(ctx, a)
	must(t, err)
	if lent.ID != a || lent.Host == "" {
		t.Errorf("lent %+v", lent)
	}
	time.Sleep(200 * time.Millisecond) // For the last request.
	l.sims["a"].ForgetCalls()
	// The others go on, and requests to this one wait.
	l.turnOn("b.main")
	muted := make(chan error, 1)
	l.sims["a"].SetPowerByRemote("main", true)
	go func() {
		_, err := l.PowerOn(ctx, l.ids("a.zone2"), "")
		muted <- err
	}()
	time.Sleep(500 * time.Millisecond)
	if calls := l.sims["a"].Calls(); len(calls) > 0 {
		t.Errorf("%d requests, the first is %+v", len(calls), calls[0])
	}
	giveBack()
	must(t, <-muted)
	if z, _ := l.Zone(l.id("a.main")); !z.Power {
		t.Error("the state is old")
	}

	// An action is over soon, so it isn't the same as music.
	changing := l.begin(ctx, l.ids("a.zone2"), true)
	if _, _, err := l.Borrow(ctx, a); !errors.Is(err, ErrChanging) {
		t.Errorf("during an action: %v", err)
	}
	changing.finish()
	_, giveBack, err = l.Borrow(ctx, a)
	must(t, err)
	giveBack()

	// Not while yamusi plays there, or through a link.
	l.play("one", ConnectRequest{ZoneIDs: l.ids("a.main", "b.main")})
	for _, name := range []string{"a", "b"} {
		if _, _, err := l.Borrow(ctx, l.id(name)); !errors.Is(err, ErrInUse) {
			t.Errorf("%s: %v", name, err)
		}
	}
	loan := l.lend()
	if _, _, err := l.Borrow(ctx, a); !errors.Is(err, ErrTesting) {
		t.Errorf("during a test: %v", err)
	}
	loan.Return(ctx)
	l.wantPolite()
}

// After the start, the house looks for its receivers, while people have to wait.
func TestHold(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A)
	release := l.Hold()
	ctx, main := t.Context(), l.id("a.main")
	if err := l.SetVolume(ctx, main, 10); !errors.Is(err, ErrTesting) {
		t.Errorf("volume: %v", err)
	}
	if _, err := l.PowerOn(ctx, []string{main}, ""); !errors.Is(err, ErrTesting) {
		t.Errorf("power: %v", err)
	}
	l.turnOn("a.main") // It still follows the receiver.
	release()
	must(t, l.SetVolume(ctx, main, 10))
}
