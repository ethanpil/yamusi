package player

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/house"
	"github.com/ethanpil/yamusi/internal/media"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/sim"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
	"github.com/ethanpil/yamusi/internal/store"
)

// source returns the stream of a receiver's own source, once it is as wanted.
func (l *lab) source(what, id string, want func(model.Stream) bool) model.Stream {
	l.t.Helper()
	var found model.Stream
	l.eventually(what, func() bool {
		for _, s := range l.streams() {
			if s.ID == id && want(s) {
				found = s
				return true
			}
		}
		return false
	})
	return found
}

func TestPresets(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A)
	ctx := t.Context()
	receiver, main, second := l.id("a"), l.id("a.main"), l.id("a.zone2")
	item := func(number string) model.PlayItem { return model.PlayItem{Kind: "preset", ID: receiver + ":" + number} }

	// Yamusi's own music gives way.
	l.play("One", "a.main", "a.zone2")
	_, err := l.Play(ctx, PlayRequest{ZoneIDs: []string{main}, Item: item("1")})
	conflict := wantConflict(t, err, model.ConflictShared)
	out, err := l.Play(ctx, PlayRequest{ZoneIDs: []string{main}, Item: item("1"), Resolve: conflict.Options[0].ID})
	if err != nil || out.UndoID == "" {
		t.Fatalf("%+v, %v", out, err)
	}
	l.source("the preset plays", receiver+".net_radio", func(s model.Stream) bool {
		return s.State == model.StatePlaying && !s.Owned && len(s.ZoneIDs) == 2
	})
	if got := l.zone("a.main").Input; got != "net_radio" {
		t.Errorf("Main is on %s", got)
	}
	if l.owned() != 0 {
		t.Error("yamusi's stream is still there")
	}

	// The input stays the same, but the other zone would notice.
	_, err = l.Play(ctx, PlayRequest{ZoneIDs: []string{second}, Item: item("2")})
	_ = wantConflict(t, err, model.ConflictShared)
	_, err = l.Play(ctx, PlayRequest{ZoneIDs: []string{main, second}, Item: item("2")})
	if err != nil {
		t.Fatal(err)
	}

	for _, id := range []string{"9", "x", ""} {
		if _, err := l.Play(ctx, PlayRequest{ZoneIDs: []string{main}, Item: item(id)}); !errors.Is(err, store.ErrInvalid) {
			t.Errorf("preset %q: %v", id, err)
		}
	}
	if _, err := l.Play(ctx, PlayRequest{ZoneIDs: []string{main}, Item: model.PlayItem{Kind: "preset", ID: "nope:1"}}); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("unknown receiver: %v", err)
	}
	l.wantPolite()
}

func TestTune(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602)
	ctx := t.Context()
	receiver, main, second := l.id("a"), l.id("a.main"), l.id("a.zone2")
	tune := func(tuning house.Tuning, resolve string, zones ...string) error {
		_, err := l.Tune(ctx, TuneRequest{ReceiverID: receiver, ZoneIDs: zones, Tuning: tuning, Resolve: resolve})
		return err
	}
	wantFM := func(kHz int) {
		t.Helper()
		if got := l.sims["a"].State().Tuner; got.Band != yxc.BandFM || got.KHz != kHz {
			t.Errorf("the tuner is on %+v, want %d", got, kHz)
		}
	}
	if err := tune(house.Tuning{Step: house.StepUp}, "", main); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("a step without the tuner: %v", err)
	}
	// It switches to the tuner. Another receiver can hear it, too.
	must(t, tune(house.Tuning{Band: "fm", Frequency: 93_900}, "", main, second, l.id("b.main")))
	wantFM(93_900)
	s := l.source("the station shows", receiver+".tuner", func(s model.Stream) bool { return s.Now.Title == "HARBOR" && len(s.ZoneIDs) == 3 })
	if s.Tuner == nil || !s.CanSkip || s.CanPause {
		t.Errorf("stream: %+v", s)
	}

	// Everybody hears the change, so it asks.
	conflict := wantConflict(t, tune(house.Tuning{Step: house.StepUp}, "", main), model.ConflictTogether)
	wantFM(93_900)
	must(t, tune(house.Tuning{Step: house.StepUp}, conflict.Options[0].ID, main))
	wantFM(94_100)
	must(t, tune(house.Tuning{Preset: 2}, house.ResolveAuto, main))
	wantFM(101_100)

	// An old answer can leave out zones that hear the tuner by now.
	if err := tune(house.Tuning{Band: "fm", Frequency: 88_500}, "skip:"+main, main); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("a station for nobody: %v", err)
	}
	_ = wantConflict(t, tune(house.Tuning{Band: "fm", Frequency: 88_500}, "skip:"+main, main, second, l.id("b.main")), model.ConflictTogether)
	wantFM(101_100)

	// Next and previous go through the presets.
	_, err := l.Control(ctx, ControlRequest{ZoneIDs: []string{second}, Command: CommandPrevious})
	_ = wantConflict(t, err, model.ConflictTogether)
	l.control(CommandPrevious, "a.main", "a.zone2", "b.main")
	wantFM(93_900)
	if _, err := l.Control(ctx, ControlRequest{ZoneIDs: []string{main, second, l.id("b.main")}, Command: CommandPause}); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("pause: %v", err)
	}

	// Schedules and scenes play stations as items.
	_, err = l.Play(ctx, PlayRequest{ZoneIDs: []string{l.id("a.zone3")}, Item: model.PlayItem{Kind: "tuner", ID: receiver + ":fm:88500"}, Resolve: house.ResolveAuto})
	must(t, err)
	wantFM(88_500)
	l.wantPolite()
}

// Switching to the tuner ends the music, so a preset without a station must be refused before.
// One zone can't play the tuner, and one that nobody selected hears it. Each question must keep the answer to the other.
func TestTuneAsksOnlyOnceAboutEachZone(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A)
	req := TuneRequest{ReceiverID: l.id("a"), ZoneIDs: l.ids("a.main", "a.zone2"), Tuning: house.Tuning{Band: "fm", Frequency: 93_900}}
	_, err := l.Tune(t.Context(), req)
	must(t, err)
	l.source("the tuner plays in both zones", l.id("a")+".tuner", func(s model.Stream) bool { return len(s.ZoneIDs) == 2 })
	req.ZoneIDs, req.Frequency = l.ids("a.zone2", "a.zone4"), 88_500
	for _, kind := range []string{model.ConflictUnreachable, model.ConflictTogether} {
		_, err := l.Tune(t.Context(), req)
		req.Resolve = wantConflict(t, err, kind).Options[0].ID
	}
	_, err = l.Tune(t.Context(), req)
	must(t, err)
	if got := l.sims["a"].State(); got.Tuner.KHz != 88_500 || got.Zone("zone4").On {
		t.Errorf("tuner %+v, zone4 %+v", got.Tuner, got.Zone("zone4"))
	}
}

func TestEmptyTunerPresetKeepsTheMusic(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A)
	l.play("One", "a.main")
	item := model.PlayItem{Kind: "tuner", ID: l.id("a") + ":preset:20"}
	if _, err := l.Play(t.Context(), PlayRequest{ZoneIDs: l.ids("a.main"), Item: item}); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("got %v", err)
	}
	if got := l.zone("a.main").Input; got != yxc.InputServer || l.owned() != 1 {
		t.Errorf("Main is on %s, with %d streams of yamusi", got, l.owned())
	}
}

// A receiver's message that another zone came along can get lost. That must not keep yamusi from asking.
func TestTuneAsksAboutUnseenZones(t *testing.T) {
	for name, deed := range map[string]func(l *lab) error{
		"tune": func(l *lab) error {
			_, err := l.Tune(t.Context(), TuneRequest{ReceiverID: l.id("a"), ZoneIDs: l.ids("a.main"), Tuning: house.Tuning{Step: house.StepUp}})
			return err
		},
		"skip": func(l *lab) error {
			_, err := l.Control(t.Context(), ControlRequest{ZoneIDs: l.ids("a.main"), Command: CommandNext})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			l := newLab(t, labOptions{}, sim.RXA6A)
			_, err := l.Play(t.Context(), PlayRequest{ZoneIDs: l.ids("a.main"), Item: model.PlayItem{Kind: "tuner", ID: l.id("a") + ":fm:93900"}})
			must(t, err)
			l.sims["a"].ChangeQuirks(func(q *sim.Quirks) { q.DropEvents = true })
			time.Sleep(50 * time.Millisecond) // What yamusi knows gets old.
			remote := yxc.New(l.sims["a"].Addr())
			must(t, remote.SetPower(t.Context(), "zone2", true))
			must(t, remote.SetInput(t.Context(), "zone2", yxc.InputTuner, ""))
			_ = wantConflict(t, deed(l), model.ConflictTogether)
			if got := l.sims["a"].State().Tuner.KHz; got != 93_900 {
				t.Errorf("the tuner went to %d", got)
			}
		})
	}
}

func TestUndoTuning(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A)
	ctx := t.Context()
	play := func(frequency string, zones ...string) string {
		t.Helper()
		out, err := l.Play(ctx, PlayRequest{ZoneIDs: l.ids(zones...), Item: model.PlayItem{Kind: "tuner", ID: l.id("a") + frequency}, Resolve: house.ResolveAuto})
		must(t, err)
		return out.UndoID
	}
	undo := func(id string, wantKHz int) {
		t.Helper()
		_, err := l.Undo(ctx, id)
		must(t, err)
		if got := l.sims["a"].State().Tuner.KHz; got != wantKHz {
			t.Errorf("the tuner is on %d, want %d", got, wantKHz)
		}
	}
	play(":am:1010", "a.main")
	undo(play(":fm:93900", "a.main"), 1010)

	// The tuner was silent in between.
	out, err := l.Play(ctx, PlayRequest{ZoneIDs: l.ids("a.main"), Item: model.PlayItem{Kind: "preset", ID: l.id("a") + ":1"}})
	must(t, err)
	undo(out.UndoID, 1010)

	// Somebody else chose a station since then.
	id := play(":fm:93900", "a.main")
	must(t, l.house.Tune(ctx, l.id("a"), house.Tuning{Band: "fm", Frequency: 101_100}))
	undo(id, 101_100)

	// Another zone came to the tuner, and would hear the change.
	id = play(":fm:93900", "a.main")
	_, err = l.house.Connect(ctx, house.ConnectRequest{ZoneIDs: l.ids("a.zone2"), Input: yxc.InputTuner})
	must(t, err)
	undo(id, 93_900)
	l.wantPolite()
}

func TestModesOfForeignSources(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A)
	l.sims["a"].PlayByOtherApp("main", "spotify", "Song", time.Hour)
	s := l.source("the other app plays", l.id("a")+".spotify", func(s model.Stream) bool { return s.State == model.StatePlaying })
	if s.Shuffle != "off" || s.Repeat != "off" {
		t.Fatalf("modes %q and %q", s.Shuffle, s.Repeat)
	}
	l.control(CommandShuffle, "a.main")
	l.control(CommandRepeat, "a.main")
	l.source("the modes change", s.ID, func(s model.Stream) bool { return s.Shuffle == "on" && s.Repeat == "one" })

	l.play("One", "a.main")
	_, err := l.Control(t.Context(), ControlRequest{ZoneIDs: l.ids("a.main"), Command: CommandShuffle})
	if !errors.Is(err, store.ErrInvalid) {
		t.Errorf("shuffle of a queue: %v", err)
	}
}

func TestDeletedStation(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A)
	out, err := l.Play(t.Context(), PlayRequest{ZoneIDs: l.ids("a.main"), Item: model.PlayItem{Kind: "station", ID: "7"}, Program: &Program{Live: &Live{
		Now:   model.NowPlaying{Kind: "station", Title: "Harbor FM"},
		Media: func(context.Context, LiveRequest) (media.Item, error) { return media.Item{}, store.ErrNotFound },
	}}})
	must(t, err)
	l.eventually("it says why nothing plays", func() bool { return l.stream(out.StreamID).Error == textDeleted })
}

// Some inputs don't leave their receiver, and neither does what plays on them.
func TestCheckZones(t *testing.T) {
	l := newLab(t, labOptions{change: func(name string, o *sim.Options) {
		if name == "a" {
			o.Unlinkable = []string{yxc.InputTuner, "net_radio"}
		}
	}}, sim.RXA6A, sim.RXS602)
	a, b := l.id("a"), l.id("b")
	check := func(kind, id, name string, zones ...string) error {
		return l.CheckZones(t.Context(), model.PlayItem{Kind: kind, ID: id}, name, zones)
	}
	main, second, other := l.id("a.main"), l.id("a.zone2"), l.id("b.main")
	receiver, err := l.house.Receiver(a)
	must(t, err)
	refused := func(err error, name string) {
		t.Helper()
		want := invalid(name + " only plays on " + receiver.Name + ". Choose other zones")
		if !errors.Is(err, store.ErrInvalid) || err.Error() != want.Error() {
			t.Errorf("got %v, want %v", err, want)
		}
	}
	refused(check("input", a+".airplay", "Phone", other), "Phone")
	refused(check("input", a+".airplay", "", main, other), l.inputName(a, "airplay"))
	refused(check("tuner", a+":fm:88500", "FM 88.50 MHz", other), "FM 88.50 MHz")
	refused(check("tuner", a+":preset:1", "News", second, other), "News")
	refused(check("preset", a+":1", "Harbor FM", main, other), "Harbor FM")
	refused(check("preset", a+":1", "\u05d2\u05dc", other), "\u2068\u05d2\u05dc\u2069")

	// Something has to send it, and that may not be a zone that nobody chose.
	sends, err := l.house.Receiver(b)
	must(t, err)
	for _, tt := range []struct{ kind, id string }{{"input", b + ".av1"}, {"tuner", b + ":fm:88500"}, {"preset", b + ":1"}} {
		err := check(tt.kind, tt.id, "TV", main, second)
		if want := invalid("TV needs a zone of " + sends.Name + ". Choose one, too"); err == nil || err.Error() != want.Error() {
			t.Errorf("%s: got %v, want %v", tt.kind, err, want)
		}
	}

	fine := func() {
		t.Helper()
		for _, tt := range []struct {
			kind, id string
			zones    []string
		}{
			{"input", a + ".airplay", []string{main, second}},
			{"input", a + ".hdmi1", []string{main, other}},
			{"input", a + ".gone", []string{other}},
			{"input", "airplay", []string{main, other}},
			{"input", "gone.airplay", []string{other}},
			{"input", a + ".airplay", []string{main, "gone.main"}},
			{"tuner", a + ":fm", []string{second}},
			{"tuner", b + ":fm", []string{main, other}},
			{"preset", a + ":1", []string{main}},
			{"preset", a + ":9", []string{other}}, // It is empty, which is another problem.
			{"preset", b + ":1", []string{main, other}},
			{"album", "1", []string{main, other}},
		} {
			if err := check(tt.kind, tt.id, "Something", tt.zones...); err != nil {
				t.Errorf("%s %s in %v: %v", tt.kind, tt.id, tt.zones, err)
			}
		}
	}
	fine()

	// What yamusi can't ask for doesn't stop anyone. What it knows still counts.
	l.sims["a"].SetOffline(true)
	fine()
	if err := check("preset", a+":1", "Harbor FM", other); err != nil {
		t.Errorf("a preset of a receiver that is away: %v", err)
	}
	refused(check("tuner", a+":fm:88500", "FM 88.50 MHz", other), "FM 88.50 MHz")
}
