package check

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/musiccast/sim"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

// when runs do before it answers the question that starts with the text. It says yes to all.
func when(question string, do func()) func(context.Context, string) (answer, error) {
	return func(ctx context.Context, q string) (answer, error) {
		if strings.HasPrefix(q, question) {
			do()
		}
		return yes, ctx.Err()
	}
}

func waitUntil(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !ok(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Errorf("still waiting until %s", what)
			return
		}
	}
}

func TestOneDeadReceiverDoesntKeepOthersFromBeingRestored(t *testing.T) {
	t.Parallel()
	a6a, s602 := home(t)
	restored := before(t, s602)
	c, out := checkerFor(t, a6a, s602)
	c.pace.restore = 3 * time.Second
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c.ask = when("Do both", func() {
		a6a.ChangeQuirks(func(q *sim.Quirks) { q.Delay = time.Hour })
		cancel()
	})
	if err := c.run(ctx); err == nil {
		t.Error("it reports no problem")
	}
	got := map[string]outcome{}
	for _, r := range c.report.results {
		if r.name == "Put everything back" {
			got[r.subject] = r.outcome
		}
	}
	if got["RX-A6A"] != failed || got["RX-S602"] != passed {
		t.Errorf("results: %v\n%s", got, out)
	}
	restored()
}

func TestResumeFromTheBeginningFails(t *testing.T) {
	t.Parallel()
	_, s602 := home(t)
	s602.ChangeQuirks(func(q *sim.Quirks) { q.RestartOnResume = true })
	c, _ := checkerFor(t, s602)
	_ = c.run(t.Context())
	wantOutcomes(t, c, map[string]outcome{"Pause": passed, "Resume": failed, "Seek": passed})
}

func TestIgnoredSeekFails(t *testing.T) {
	t.Parallel()
	_, s602 := home(t)
	s602.ChangeQuirks(func(q *sim.Quirks) { q.IgnoreSeek = true })
	c, _ := checkerFor(t, s602)
	c.pace.react = time.Second
	c.ask = when("Do you hear it, quietly", func() {
		waitUntil(t, "the song is far", func() bool { return s602.State().Player.Position > 46*time.Second })
	})
	_ = c.run(t.Context())
	wantOutcomes(t, c, map[string]outcome{"Resume": passed, "Seek": failed})
}

// A person can take longer to answer than the file lasts.
func TestShortFileAndLateAnswer(t *testing.T) {
	t.Parallel()
	src := newTone(highPitch, time.Minute)
	data, err := io.ReadAll(io.NewSectionReader(src, 0, src.size))
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(t.TempDir(), "minute.wav")
	if err := os.WriteFile(name, data, 0o600); err != nil {
		t.Fatal(err)
	}
	_, s602 := home(t)
	c, out := checkerFor(t, s602)
	c.options.File = name
	c.ask = when("Do you hear it, quietly", func() {
		waitUntil(t, "the song is over", func() bool { return s602.State().Player.Playback == "stop" })
	})
	if err := c.run(t.Context()); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
	wantOutcomes(t, c, map[string]outcome{"Pause": passed, "Resume": passed, "Seek": passed})
}

func TestSeekAfterAFailedPause(t *testing.T) {
	t.Parallel()
	_, s602 := home(t)
	c, _ := checkerFor(t, s602)
	c.pace.hold = 300 * time.Millisecond
	c.ask = when("Do you hear it, quietly", func() {
		go func() {
			waitUntil(t, "it is paused", func() bool { return s602.State().Player.Playback == "pause" })
			s602.PressByRemote(yxc.PlaybackStop)
		}()
	})
	_ = c.run(t.Context())
	wantOutcomes(t, c, map[string]outcome{"Pause": failed, "Seek": passed})
}

func TestPartyModeEndsAfterAFailedStart(t *testing.T) {
	t.Parallel()
	_, s602 := home(t)
	restored := before(t, s602)
	c, _ := checkerFor(t, s602)
	c.pace.hold = 300 * time.Millisecond
	go func() {
		waitUntil(t, "party mode is on", func() bool { return s602.State().PartyMode })
		s602.PressByRemote(yxc.PlaybackStop)
	}()
	_ = c.run(t.Context())
	wantOutcomes(t, c, map[string]outcome{"Zone 2 follows Main": failed, "End party mode": passed})
	restored()
}

func TestVolumeStaysLowWhileTheTestMusicPlays(t *testing.T) {
	const loud, quiet = 90, 64
	for name, test := range map[string]struct {
		input string
		// refusals is how often the receiver refuses to stop after the last question.
		refusals int
		want     outcome
		volume   int
	}{
		"it never stops":            {yxc.InputServer, -1, failed, quiet},
		"it stops after some tries": {yxc.InputServer, 4, passed, loud},
		"another input ends it":     {"hdmi2", -1, passed, loud},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, s602 := home(t)
			s602.SetInputByRemote(yxc.ZoneMain, test.input)
			s602.SetVolumeByRemote(yxc.ZoneMain, loud)
			c, out := checkerFor(t, s602)
			c.pace.react = time.Second
			c.ask = when("Do you hear the beeps", func() {
				s602.Refuse("AVTransport/Stop", yxc.CodeInternalError, test.refusals)
			})
			_ = c.run(t.Context())
			wantOutcomes(t, c, map[string]outcome{"Put everything back": test.want})
			if got := s602.State().Zone(yxc.ZoneMain); got.Volume != test.volume || got.Input != test.input {
				t.Errorf("Main is on %s at %d, want %s at %d\n%s", got.Input, got.Volume, test.input, test.volume, out)
			}
			stops := s602.CallsTo("AVTransport/Stop")
			if last := stops[len(stops)-1]; test.refusals > 0 && last.Code != 0 {
				t.Error("it gave up after a refusal")
			}
		})
	}
}
