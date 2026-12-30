package house

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/sim"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
	"github.com/ethanpil/yamusi/internal/store"
)

func (l *lab) control(zone, id string) model.SoundControl {
	l.t.Helper()
	controls, err := l.Sound(l.id(zone))
	must(l.t, err)
	i := slices.IndexFunc(controls, func(c model.SoundControl) bool { return c.ID == id })
	if i < 0 {
		l.t.Fatalf("%s has no %s", zone, id)
	}
	return controls[i]
}

func wantInvalid(t *testing.T, err error, text string) {
	t.Helper()
	if !errors.Is(err, store.ErrInvalid) || !strings.HasSuffix(err.Error(), ": "+text) {
		t.Errorf("got %v, want %q", err, text)
	}
}

func TestSoundFollowsTheReport(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A, sim.RXS602)
	for zone, want := range map[string]string{
		"a.main": "sound_program surr_decoder_type surround_ai pure_direct enhancer bass treble extra_bass subwoofer_volume " +
			"dialogue_level dialogue_lift adaptive_drc link_control link_audio_delay",
		"a.zone2": "enhancer tone_mode bass treble extra_bass balance mono link_control",
		"a.zone4": "",
		"b.main": "sound_program surr_decoder_type direct enhancer bass treble extra_bass subwoofer_volume " +
			"dialogue_level adaptive_drc link_control link_audio_delay",
		"b.zone2": "",
	} {
		controls, err := l.Sound(l.id(zone))
		must(t, err)
		var ids []string
		for _, c := range controls {
			ids = append(ids, c.ID)
			if !c.Disabled {
				t.Errorf("%s: %s is enabled while the zone is off", zone, c.ID)
			}
		}
		if got := strings.Join(ids, " "); got != want {
			t.Errorf("%s has %q, want %q", zone, got, want)
		}
		z, err := l.Zone(l.id(zone))
		must(t, err)
		if (z.SoundVersion == 0) != (want == "") {
			t.Errorf("%s has the sound version %d with the settings %q", zone, z.SoundVersion, want)
		}
	}
	program := l.control("a.main", "sound_program")
	if program.Kind != model.SoundChoice || len(program.Options) != 27 || program.Options[6].Name != "Village Vanguard" {
		t.Errorf("sound program: %+v", program)
	}
	decoder := l.control("b.main", "surr_decoder_type")
	if len(decoder.Options) != 5 || decoder.Options[0].Name != "Dolby PLIIx Movie" {
		t.Errorf("decoder: %+v", decoder)
	}
	if bass := l.control("a.main", "bass"); bass.Kind != model.SoundSlider || bass.Min != -12 || bass.Max != 12 || bass.Step != 1 {
		t.Errorf("bass: %+v", bass)
	}
}

func TestSetSound(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXA6A)
	ctx, main, second := t.Context(), l.id("a.main"), l.id("a.zone2")
	wantInvalid(t, l.SetSound(ctx, main, "enhancer", true), "turn on the zone first")
	l.sims["a"].SetPowerByRemote("main", true)
	l.sims["a"].SetPowerByRemote("zone2", true)
	l.eventually("the zones are on", func() bool {
		return !l.control("a.main", "bass").Disabled && l.control("a.zone2", "bass").Value == 0
	})
	before, err := l.Zone(main)
	must(t, err)

	must(t, l.SetSound(ctx, main, "sound_program", "munich"))
	must(t, l.SetSound(ctx, main, "bass", -3.0))
	must(t, l.SetSound(ctx, main, "treble", 4))
	must(t, l.SetSound(ctx, main, "enhancer", true))
	settings := l.zone("a.main").Settings
	if settings["sound_program"] != "munich" || settings["enhancer"] != true {
		t.Errorf("settings: %v", settings)
	}
	if bass, treble := l.control("a.main", "bass").Value, l.control("a.main", "treble").Value; bass != -3 || treble != 4 {
		t.Errorf("bass %v, treble %v", bass, treble)
	}
	after, err := l.Zone(main)
	must(t, err)
	if after.SoundVersion == before.SoundVersion {
		t.Error("the version stayed the same")
	}

	// The decoder counts only for its own sound program, and bass only for manual tone.
	wantInvalid(t, l.SetSound(ctx, main, "surr_decoder_type", "auto"), "the receiver doesn't allow this now")
	must(t, l.SetSound(ctx, main, "sound_program", "surr_decoder"))
	must(t, l.SetSound(ctx, main, "surr_decoder_type", "auto"))
	must(t, l.SetSound(ctx, second, "tone_mode", "bypass"))
	if !l.control("a.zone2", "bass").Disabled {
		t.Error("bass is enabled without manual tone")
	}

	wantInvalid(t, l.SetSound(ctx, main, "bass", 13), "choose a value from -12 to 12")
	wantInvalid(t, l.SetSound(ctx, main, "bass", 1.5), "choose a value from -12 to 12")
	wantInvalid(t, l.SetSound(ctx, main, "bass", "loud"), "choose a value from -12 to 12")
	wantInvalid(t, l.SetSound(ctx, main, "enhancer", nil), "choose one of the options")
	wantInvalid(t, l.SetSound(ctx, main, "surr_decoder_type", "toggle"), "choose one of the options")
	for _, id := range []string{"direct", "nonsense"} {
		wantInvalid(t, l.SetSound(ctx, main, id, true), "this zone doesn't have this setting. Reload the page")
	}
	l.sims["a"].Refuse("main/setPureDirect", yxc.CodeGuarded, 1)
	wantInvalid(t, l.SetSound(ctx, main, "pure_direct", true), "the receiver doesn't allow this now")

	l.sims["a"].SetSoundByRemote("main", "dialogue_level", 2)
	l.eventually("the change with the remote shows", func() bool { return l.control("a.main", "dialogue_level").Value == 2 })
	l.wantPolite()
}

func TestSoundSliderSendsTheLatest(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXS602)
	l.sims["a"].SetPowerByRemote("main", true)
	l.eventually("the zone is on", func() bool { return !l.control("a.main", "bass").Disabled })
	l.sims["a"].ChangeQuirks(func(q *sim.Quirks) { q.Delay = quick.step })
	var drags sync.WaitGroup
	for value := -12; value <= 12; value++ {
		drags.Go(func() { _ = l.SetSound(t.Context(), l.id("a.main"), "bass", value) })
	}
	drags.Wait()
	must(t, l.SetSound(t.Context(), l.id("a.main"), "bass", 5))
	if n := len(l.sims["a"].CallsTo("main/setToneControl")); n > 25 {
		t.Errorf("%d requests", n)
	}
	if got := l.control("a.main", "bass").Value; got != 5 {
		t.Errorf("bass is %v", got)
	}
}

// Older values give up for the newest one. So it must arrive even if nobody waits for it anymore.
func TestSoundArrivesWithoutItsClient(t *testing.T) {
	l := newLab(t, labOptions{}, sim.RXS602)
	l.sims["a"].SetPowerByRemote("main", true)
	l.eventually("the zone is on", func() bool { return !l.control("a.main", "bass").Disabled })
	d, err := l.find(l.id("a"))
	must(t, err)
	must(t, d.sounding.take(t.Context())) // As if another setting were on its way.
	var clients sync.WaitGroup
	set := func(ctx context.Context, value, count int) {
		clients.Go(func() { _ = l.SetSound(ctx, l.id("a.main"), "bass", value) })
		l.eventually("the request waits", func() bool {
			l.mu.Lock()
			defer l.mu.Unlock()
			return d.sounds["main/bass"] == count
		})
	}
	set(t.Context(), 3, 1)
	ctx, leave := context.WithCancel(t.Context())
	set(ctx, 7, 2)
	leave()
	time.Sleep(50 * time.Millisecond)
	d.sounding.release()
	clients.Wait()
	if got := l.control("a.main", "bass").Value; got != 7 {
		t.Errorf("bass is %v", got)
	}
	if n := len(l.sims["a"].CallsTo("main/setToneControl")); n != 1 {
		t.Errorf("%d requests", n)
	}
}
