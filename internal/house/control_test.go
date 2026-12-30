package house

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/events"
	"github.com/ethanpil/yamusi/internal/musiccast/sim"
	"github.com/ethanpil/yamusi/internal/musiccast/upnp"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
	"github.com/ethanpil/yamusi/internal/store"
)

func TestVolume(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602)
	ctx := t.Context()
	_, err := l.PowerOn(ctx, l.ids("a.main", "b.main", "a.zone4"), "")
	must(t, err)
	l.wantOn(true, "a.main", "b.main", "a.zone4")
	must(t, l.SetVolume(ctx, l.id("a.main"), 50))
	if got := l.zone("a.main").Volume; got != 81 {
		t.Errorf("volume %d", got)
	}
	if z, _ := l.Zone(l.id("a.main")); z.Volume != 50 {
		t.Errorf("shown as %d", z.Volume)
	}
	must(t, l.UpdateZone(ctx, l.id("a.main"), store.ZoneSettings{MaxVolume: 40, AnnounceVolume: 30}))
	must(t, l.SetVolume(ctx, l.id("a.main"), 100))
	if got := l.zone("a.main").Volume; got != 64 {
		t.Errorf("above the maximum: %d", got)
	}
	// The receiver's own maximum counts, too.
	l.sims["b"].SetMaxVolume("main", 30)
	l.eventually("the new maximum is known", func() bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		_, z := l.zoneState(l.id("b.main"))
		return *z.status.MaxVolume == 30
	})
	must(t, l.SetVolume(ctx, l.id("b.main"), 90))
	if got := l.zone("b.main").Volume; got != 30 {
		t.Errorf("above the receiver's maximum: %d", got)
	}
	for _, zone := range []string{"a.zone4", "a.zone2"} { // Without volume, and off.
		if err := l.SetVolume(ctx, l.id(zone), 10); !errors.Is(err, store.ErrInvalid) {
			t.Errorf("%s: got %v", zone, err)
		}
	}
	l.sims["b"].SetFixedVolume("main", true)
	l.eventually("the fixed volume is known", func() bool {
		return errors.Is(l.SetVolume(ctx, l.id("b.main"), 10), store.ErrInvalid)
	})
	must(t, l.SetMute(ctx, l.ids("a.main", "a.zone2"), true))
	if !l.zone("a.main").Mute {
		t.Error("not muted")
	}
	l.wantPolite()
}

func TestDragKeepsTheBalance(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602)
	ctx := t.Context()
	zones := l.ids("a.main", "b.main", "a.zone2")
	_, err := l.PowerOn(ctx, zones[:2], "")
	must(t, err)
	must(t, l.SetVolume(ctx, zones[0], 40))
	must(t, l.SetVolume(ctx, zones[1], 20))
	volumes := func() [2]int { return [2]int{l.zone("a.main").Volume, l.zone("b.main").Volume} }
	start := volumes()
	for _, level := range []int{30, 7, 0, 3, 100, 40} {
		must(t, l.SetVolumes(ctx, zones, level))
	}
	if got := volumes(); got != start {
		t.Errorf("after a drag to both ends: %v, want %v", got, start)
	}
	// Two at zero without a history go up together.
	l.sims["a"].SetVolumeByRemote("main", 0)
	l.sims["b"].SetVolumeByRemote("main", 0)
	l.eventually("both are at zero", func() bool {
		z, _ := l.Zone(zones[0])
		o, _ := l.Zone(zones[1])
		return z.Volume+o.Volume == 0
	})
	must(t, l.SetVolumes(ctx, zones, 10))
	if got := volumes(); got[0] != got[1] || got[0] == 0 {
		t.Errorf("up from zero: %v", got)
	}
}

func TestFastVolumeChangesAreMerged(t *testing.T) {
	l := newLab(t, labOptions{change: func(_ string, o *sim.Options) { o.Quirks.Delay = 20 * time.Millisecond }}, sim.RXS602)
	_, err := l.PowerOn(t.Context(), l.ids("a.main"), "")
	must(t, err)
	l.sims["a"].ForgetCalls()
	errs := make(chan error)
	for percent := range 60 {
		go func() { errs <- l.SetVolume(t.Context(), l.id("a.main"), percent) }()
		time.Sleep(time.Millisecond)
	}
	for range 60 {
		must(t, <-errs)
	}
	must(t, l.SetVolume(t.Context(), l.id("a.main"), 25))
	if got := l.zone("a.main").Volume; got != 40 {
		t.Errorf("volume %d", got)
	}
	if n := len(l.sims["a"].CallsTo("main/setVolume")); n > 20 {
		t.Errorf("%d requests for 60 changes", n)
	}
	l.wantPolite()
}

func TestSleepTimer(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602)
	ctx := t.Context()
	l.play("one", ConnectRequest{ZoneIDs: l.ids("a.main")})
	l.sims["b"].SetInputByRemote("main", "hdmi1")
	must(t, l.SetSleep(ctx, l.ids("a.main", "b.main"), 45))
	z, _ := l.Zone(l.id("b.main"))
	if z.SleepAt == nil || time.Until(*z.SleepAt).Round(time.Minute) != 45*time.Minute {
		t.Errorf("sleep at %v", z.SleepAt)
	}
	must(t, l.SetSleep(ctx, l.ids("b.main"), 0))
	if z, _ = l.Zone(l.id("b.main")); z.SleepAt != nil {
		t.Errorf("sleep at %v", z.SleepAt)
	}
	if err := l.SetSleep(ctx, l.ids("b.main"), -1); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("got %v", err)
	}
	// Turning the zone off ends the timer. Without that, it would go off again later.
	must(t, l.SetSleep(ctx, l.ids("b.main"), 45))
	time.Sleep(3 * l.pace.active) // It has to be seen on first.
	l.sims["b"].SetPowerByRemote("main", false)
	l.eventually("the timer ends", func() bool {
		z, _ := l.Zone(l.id("b.main"))
		return z.SleepAt == nil
	})
	if z, _ = l.Zone(l.id("a.main")); z.SleepAt == nil {
		t.Error("the other timer ended, too")
	}
	l.sims["b"].SetPowerByRemote("main", true)
	// The time is up while yamusi restarts.
	l.stop()
	db, err := store.Open(ctx, l.path)
	must(t, err)
	_, err = memorySetting.Update(ctx, db, func(m *memory) error {
		m.Sleep[l.id("a.main")] = time.Now().Add(-time.Minute)
		m.Sleep[l.id("b.main")] = time.Now().Add(-time.Hour)
		return nil
	})
	must(t, err)
	must(t, db.Close())
	l.open(labOptions{})
	l.eventually("the zone is off", func() bool { return !l.zone("a.main").On })
	l.wantOn(true, "b.main")
	if z, _ = l.Zone(l.id("b.main")); z.SleepAt != nil {
		t.Errorf("sleep at %v", z.SleepAt)
	}
}

func TestKnownReceivers(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602)
	ctx := t.Context()
	list := l.Receivers()
	if len(list) != 2 || list[0].Model != "RX-A6A" || !list[0].Online || list[0].Problem != "" || len(list[0].Zones) != 4 {
		t.Fatalf("receivers: %+v", list)
	}
	zone4 := list[0].Zones[3]
	if zone4.Music || slices.ContainsFunc(list[0].Zones[1].Inputs, func(i model.Input) bool { return i.ID == yxc.InputMCLink || i.ID == yxc.InputMainSync }) {
		t.Errorf("zones: %+v", list[0].Zones)
	}
	must(t, l.UpdateReceiver(ctx, l.id("a"), "Den", ""))
	must(t, l.UpdateZone(ctx, l.id("a.zone2"), store.ZoneSettings{Name: "Porch", MaxVolume: 70, AnnounceVolume: 30}))
	r, err := l.Receiver(l.id("a"))
	must(t, err)
	if r.Name != "Den" || r.Zones[1].Name != "Porch" || r.Zones[1].MaxVolume != 70 {
		t.Errorf("after the changes: %+v", r)
	}
	must(t, l.Forget(ctx, l.id("b")))
	if _, err := l.Receiver(l.id("b")); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("got %v", err)
	}
	if err := l.Forget(ctx, l.id("b")); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("got %v", err)
	}
	// Discovery leaves it alone, but a person can bring it back.
	found, err := l.finder.Describe(ctx, l.sims["b"].Addr())
	must(t, err)
	l.adoptFound(ctx, found)
	if len(l.Receivers()) != 1 {
		t.Error("discovery brought it back")
	}
	back, err := l.Add(ctx, l.sims["b"].Addr())
	must(t, err)
	if back.ID != l.id("b") || !back.Online || len(l.Receivers()) != 2 {
		t.Errorf("back: %+v", back)
	}
	if _, err := l.Add(ctx, "127.0.0.99:9"); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("got %v", err)
	}
}

func TestNewAddress(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXS602)
	l.sims["a"].Close()
	moved, err := sim.New(sim.Options{Fixture: sim.RXS602, DeviceID: labID("a"), Addr: "127.0.0.9:0"})
	must(t, err)
	t.Cleanup(moved.Close)
	l.sims["a"] = moved
	l.eventually("it counts as offline", func() bool { return !l.Receivers()[0].Online })
	found, err := l.finder.Describe(t.Context(), moved.Addr())
	must(t, err)
	l.adoptFound(t.Context(), found)
	l.eventually("it is back", func() bool {
		r := l.Receivers()
		return len(r) == 1 && r[0].Online && r[0].Host == moved.Addr()
	})
	result := l.play("one", ConnectRequest{ZoneIDs: l.ids("a.main")})
	l.wantHears("one", "a.main")
	if result.Route.Host != "127.0.0.9" {
		t.Errorf("host %q", result.Route.Host)
	}
}

func TestAnotherReceiverAtTheAddress(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXS602)
	addr := l.sims["a"].Addr()
	l.sims["a"].Close()
	// One failed poll is enough: the receiver doesn't need to be offline for a while.
	l.eventually("a poll fails", func() bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		return l.devices[0].lost || !l.devices[0].online
	})
	var other *sim.Receiver
	l.eventually("the address is free", func() (ok bool) {
		var err error
		other, err = sim.New(sim.Options{Fixture: sim.RXS602, DeviceID: labID("b"), Addr: addr})
		return err == nil
	})
	defer other.Close()
	l.eventually("the house notices", func() bool { r := l.Receivers()[0]; return !r.Online && r.Problem == problemOther })
}

func TestFixedAddressesAndSearch(t *testing.T) {
	l := newLab(t, labOptions{noWait: true}, sim.RXA6A, sim.RXS602)
	addrs := []string{l.sims["a"].Addr(), l.sims["b"].Addr()}
	l.stop()
	l.path += "2"
	l.sims["b"].SetOffline(true)
	l.open(labOptions{noWait: true, options: Options{Receivers: addrs[1:], Discovery: true, Finder: listFinder{quietFinder{upnp.NewFinder(l.log)}, addrs[:1]}}})
	l.eventually("the search found one", func() bool { return len(l.Receivers()) == 1 })
	l.sims["b"].SetOffline(false)
	l.eventually("the fixed address answers", func() bool { return len(l.Receivers()) == 2 })
	l.ready()
}

// listFinder finds receivers at known addresses.
type listFinder struct {
	quietFinder
	addrs []string
}

func (f listFinder) Search(ctx context.Context, _ time.Duration) ([]upnp.Device, error) {
	var found []upnp.Device
	for _, addr := range f.addrs {
		if device, err := f.Describe(ctx, addr); err == nil {
			found = append(found, device)
		}
	}
	return found, nil
}

func TestEventsAreFasterThanPolling(t *testing.T) {
	p := quick
	p.active, p.idle = time.Hour, time.Hour
	listener := events.Listen(t.Context(), 0, slog.New(slog.DiscardHandler))
	l := newLab(t, labOptions{pace: &p, options: Options{Events: listener}}, sim.RXA6A)
	l.eventually("the receiver sends events", func() bool { return l.sims["a"].State().Subscribers > 0 })
	l.sims["a"].SetPowerByRemote("main", true)
	l.sims["a"].SetVolumeByRemote("main", 80)
	l.eventually("the volume is known", func() bool { z, _ := l.Zone(l.id("a.main")); return z.Power && z.Volume == 50 })
}

func TestSavedIsJSON(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A)
	l.play("one", ConnectRequest{ZoneIDs: l.ids("a.main")})
	data, err := json.Marshal(l.Save(l.ids("a.main", "a.zone4")))
	must(t, err)
	if !strings.Contains(string(data), `"source":"server"`) {
		t.Errorf("saved: %s", data)
	}
}
