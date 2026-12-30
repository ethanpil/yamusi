package house

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/events"
	"github.com/ethanpil/yamusi/internal/musiccast/sim"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
	"github.com/ethanpil/yamusi/internal/store"
)

// tuned waits until the tuner of a receiver shows a station.
func (l *lab) tuned(name string, want func(model.Stream) bool) model.Stream {
	l.t.Helper()
	var found model.Stream
	l.eventually("the tuner shows the station", func() bool {
		sources := l.Sources()
		i := slices.IndexFunc(sources, func(s Source) bool { return s.ID == l.id(name)+".tuner" })
		if i < 0 || sources[i].Stream.Tuner == nil {
			return false
		}
		found = sources[i].Stream
		return want(found)
	})
	return found
}

func TestTuner(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A)
	ctx, id := t.Context(), l.id("a")
	tuner, err := l.Tuner(ctx, id)
	must(t, err)
	want := model.TunerBand{ID: "fm", Name: "FM", Min: 87_500, Max: 107_900, Step: 200}
	if len(tuner.Bands) != 2 || tuner.Bands[1] != want || tuner.PresetCount != 40 || len(tuner.Presets) != 3 {
		t.Fatalf("tuner: %+v", tuner)
	}
	if p := tuner.Presets[2]; p != (model.TunerPreset{ID: id + ":preset:3", Number: 3, Band: "am", Frequency: 1010, Name: "AM 1010 kHz"}) {
		t.Errorf("preset: %+v", p)
	}
	wantInvalid(t, l.Tune(ctx, id, Tuning{Step: StepUp}), "choose the tuner in this zone first")
	wantInvalid(t, l.StoreTunerPreset(ctx, id, 4), "play the station first")

	_, err = l.Connect(ctx, ConnectRequest{ZoneIDs: l.ids("a.zone2"), Input: yxc.InputTuner})
	must(t, err)
	must(t, l.Tune(ctx, id, Tuning{Band: "fm", Frequency: 93_900}))
	s := l.tuned("a", func(s model.Stream) bool { return s.Tuner.Frequency == 93_900 })
	if s.Now.Title != "HARBOR" || s.Now.Artist != "Harbor FM, your morning show" || !s.CanSkip || !s.Tuner.Tuned || !s.Tuner.Stereo ||
		s.Tuner.Preset != 1 || s.Tuner.Genre != "Pop" {
		t.Errorf("stream: %+v, %+v", s, s.Tuner)
	}
	for _, step := range []struct {
		to        Tuning
		band      string
		frequency int
	}{
		{Tuning{Step: StepUp}, "fm", 94_100},
		{Tuning{Step: StepSearchUp}, "fm", 101_100},
		{Tuning{Step: StepStop}, "fm", 101_100},
		{Tuning{Step: StepDown}, "fm", 100_900},
		{Tuning{Band: "am"}, "am", 710},
		{Tuning{Preset: 3}, "am", 1010},
		{Tuning{Step: StepSearchDown}, "am", 710},
	} {
		must(t, l.Tune(ctx, id, step.to))
		if got := l.sims["a"].State().Tuner; got.Band != step.band || got.KHz != step.frequency {
			t.Errorf("%+v leads to %+v", step.to, got)
		}
	}
	must(t, l.SwitchTunerPreset(ctx, id, true))
	must(t, l.StoreTunerPreset(ctx, id, 7))
	tuner, err = l.Tuner(ctx, id)
	must(t, err)
	if p := tuner.Presets[3]; p.Number != 7 || p.Frequency != 93_900 {
		t.Errorf("stored %+v", p)
	}
	l.sims["a"].TuneByRemote("fm", 88_500)
	s = l.tuned("a", func(s model.Stream) bool { return s.Tuner.Frequency == 88_500 })
	if s.Now.Title != "FM 88.50 MHz" || s.Now.Artist != "" {
		t.Errorf("now %+v", s.Now)
	}

	wantInvalid(t, l.Tune(ctx, id, Tuning{Band: "fm", Frequency: 87_600}), "choose a frequency in steps of 0.20 MHz")
	wantInvalid(t, l.Tune(ctx, id, Tuning{Band: "fm", Frequency: 1010}), "choose a frequency from 87.50 MHz to 107.90 MHz")
	wantInvalid(t, l.Tune(ctx, id, Tuning{Band: "am", Frequency: 9999}), "choose a frequency from 530 kHz to 1710 kHz")
	wantInvalid(t, l.Tune(ctx, id, Tuning{Band: "dab"}), "choose a band that this receiver has")
	wantInvalid(t, l.Tune(ctx, id, Tuning{}), "choose a band that this receiver has")
	wantInvalid(t, l.Tune(ctx, id, Tuning{Preset: 41}), "choose a preset from 1 to 40")
	wantInvalid(t, l.Tune(ctx, id, Tuning{Step: "sideways"}), "choose how to tune")
	wantInvalid(t, l.Tune(ctx, id, Tuning{Preset: 20}), "this preset is empty. Choose another one")
	if _, err := l.Tuner(ctx, "nope"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("unknown receiver: %v", err)
	}
	l.wantPolite()

	l.sims["a"].SetOffline(true)
	l.eventually("the receiver is offline", func() bool { r, err := l.Receiver(id); return err == nil && !r.Online })
	wantInvalid(t, l.Tune(ctx, id, Tuning{Step: StepUp}), "the receiver doesn't answer. Check its power and network")
	wantInvalid(t, l.StoreTunerPreset(ctx, id, 1), "the receiver doesn't answer. Check its power and network")
}

// Zones switch to the tuner before it tunes, so everything that can't work must come up before.
func TestCheckTuningWithPresetsByBand(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A)
	d, err := l.find(l.id("a"))
	must(t, err)
	separate := func(bands ...string) {
		l.mu.Lock()
		defer l.mu.Unlock()
		features, tuner := *d.features, *d.features.Tuner
		tuner.Preset.Type, tuner.Funcs = "separate", bands
		features.Tuner = &tuner
		d.features = &features
	}
	check := func(tuning Tuning) error { return l.CheckTuning(t.Context(), l.id("a"), tuning) }
	separate("am", "fm", "rds")
	must(t, check(Tuning{Band: "fm", Preset: 1}))
	wantInvalid(t, check(Tuning{Preset: 1}), "choose the band of the preset")
	for _, band := range []string{"dab", "rds", "common", "x"} {
		wantInvalid(t, check(Tuning{Band: band, Preset: 1}), "choose a band that this receiver has")
	}
	separate()
	wantInvalid(t, check(Tuning{Band: "fm", Preset: 1}), "choose a band that this receiver has")
}

// A receiver without power would keep people waiting until the request ends.
func TestCheckTuningDoesntWaitForMissingReceiver(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A)
	d, err := l.find(l.id("a"))
	must(t, err)
	l.sims["a"].SetOffline(true)
	l.eventually("the receiver is missing", func() bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		return !d.online
	})
	must(t, d.turn.take(t.Context())) // Whoever asks the receiver waits for this.
	defer d.turn.release()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	must(t, l.CheckTuning(ctx, l.id("a"), Tuning{Preset: 20}))
	if ctx.Err() != nil {
		t.Error("it asked the receiver")
	}
}

func TestDAB(t *testing.T) {
	info := &yxc.TunerPlayInfo{Band: yxc.BandDAB}
	if s := tunerState(info); s.Band != "dab" || s.Station != "" {
		t.Errorf("without details: %+v", s)
	}
	f, err := yxc.ParseFeatures([]byte(`{"response_code":0,"tuner":{"func_list":["fm","rds","dab"],
		"range_step":[{"id":"fm","min":87500,"max":108000,"step":50}],"preset":{"type":"separate","num":30}}}`))
	must(t, err)
	if bands := tunerBands(f.Tuner); len(bands) != 2 || bands[1] != (model.TunerBand{ID: "dab", Name: "DAB"}) {
		t.Errorf("bands: %+v", bands)
	}
	wantIDs(t, presetBands(f.Tuner), "fm", "dab")
}

func TestParseTuning(t *testing.T) {
	for id, want := range map[string]Tuning{
		"a:fm:88500":     {Band: "fm", Frequency: 88_500},
		"a:am":           {Band: "am"},
		"a:preset:3":     {Preset: 3},
		"a:preset:3:dab": {Preset: 3, Band: "dab"},
	} {
		if receiver, got, err := ParseTuning(id); err != nil || receiver != "a" || got != want {
			t.Errorf("%s: %q, %+v, %v", id, receiver, got, err)
		}
	}
	for _, id := range []string{"", "a", ":fm", "a:fm:", "a:fm:x", "a:fm:-5", "a:preset", "a:preset:0", "a:fm:1:2", "a:preset:1:fm:2"} {
		if _, _, err := ParseTuning(id); !errors.Is(err, store.ErrInvalid) {
			t.Errorf("%q: %v", id, err)
		}
	}
}

func TestReceiverPresets(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A)
	ctx, id := t.Context(), l.id("a")
	presets, err := l.Presets(ctx, id)
	must(t, err)
	want := model.ReceiverPreset{ID: id + ":2", Number: 2, Name: "Night Jazz", Input: "net_radio", InputName: "Net Radio"}
	if presets.Count != 40 || len(presets.Items) != 2 || presets.Items[1] != want {
		t.Fatalf("presets: %+v", presets)
	}
	if receiver, p, err := l.Preset(ctx, id+":2"); err != nil || receiver != id || p != want {
		t.Errorf("preset: %+v, %v", p, err)
	}
	_, _, err = l.Preset(ctx, id+":9")
	wantInvalid(t, err, "this preset is empty. Choose another one")

	wantInvalid(t, l.StorePreset(ctx, id, 41), "choose a preset from 1 to 40")
	wantInvalid(t, l.StorePreset(ctx, id, 5), "play something first")
	l.play("one", ConnectRequest{ZoneIDs: l.ids("a.main")})
	err = l.StorePreset(ctx, id, 5)
	wantInvalid(t, err, "receivers can't store yamusi's music. Save a playlist instead")

	for name, change := range map[string]func(*sim.Quirks){
		"with events":    func(*sim.Quirks) {},
		"without events": func(q *sim.Quirks) { q.DropEvents = true },
	} {
		l.sims["a"].ChangeQuirks(change)
		l.sims["a"].PlayByOtherApp("main", "spotify", name, 0)
		must(t, l.StorePreset(ctx, id, 5))
		must(t, l.StorePreset(ctx, id, 5)) // The same again changes nothing in the list.
		if _, p, err := l.Preset(ctx, id+":5"); err != nil || p.Name != name || p.Input != "spotify" {
			t.Errorf("stored %+v, %v", p, err)
		}
	}
}

// All stations have the same input, so an old entry looks like the new one unless its name counts.
func TestStorePresetWithoutNews(t *testing.T) {
	listener := events.Listen(t.Context(), 0, slog.New(slog.DiscardHandler))
	l := newLab(t, labOptions{options: Options{Events: listener}}, sim.RXA6A)
	ctx, id := t.Context(), l.id("a")
	l.sims["a"].SetPowerByRemote("main", true)
	l.eventually("the zone is on", func() bool { return l.zone("a.main").On })
	must(t, l.RecallPreset(ctx, l.id("a.main"), 1))
	l.eventually("the station plays", func() bool { return l.zone("a.main").Input == "net_radio" })

	l.sims["a"].ChangeQuirks(func(q *sim.Quirks) { q.DropEvents, q.IgnoreStore = true, true })
	wantInvalid(t, l.StorePreset(ctx, id, 2), "the receiver didn't confirm this. Check the preset")
	wantInvalid(t, l.StorePreset(ctx, id, 9), "the receiver can't store this")
	must(t, l.StorePreset(ctx, id, 1)) // It has this station already.

	l.sims["a"].ChangeQuirks(func(q *sim.Quirks) { q.DropEvents = false })
	l.eventually("the receiver sends events", func() bool { return l.sims["a"].State().Subscribers > 0 })
	wantInvalid(t, l.StorePreset(ctx, id, 2), "the receiver can't store this")
}

// Zones that hear an input already would notice that something else begins there.
func TestFreshInputAsks(t *testing.T) {
	for _, input := range []string{yxc.InputTuner, "net_radio"} {
		for _, others := range [][]string{{"a.zone2"}, {"a.zone2", "b.main"}} {
			w := build(fixture(t, sim.RXA6A), fixture(t, sim.RXS602))
			all := append([]string{"a.main"}, others...)
			w = planConnect(w, connectTask{zones: all, input: input, receiver: "a"}, choices{}).world
			w.receiver("a").quiet = false
			if input != yxc.InputTuner {
				w.receiver("a").player = input
			}
			for _, r := range w.receivers {
				r.cut = false
			}
			again := connectTask{zones: []string{"a.main"}, input: input, receiver: "a"}
			if d := planConnect(w, again, choices{}); len(others) == 1 && d.any() {
				t.Errorf("%s: the same input affects %q", input, d.affected)
			}
			again.fresh = true
			wantIDs(t, planConnect(w, again, choices{}).affected, others...)
			d := planConnect(w, again, choices{add: others})
			if d.any() || len(d.steps) > 0 {
				t.Errorf("%s: with all zones: %+v, steps %+v", input, d.trouble, d.steps)
			}
		}
	}
}
