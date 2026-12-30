package check

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/ethanpil/yamusi/internal/musiccast/sim"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

// speed makes the simulated music run faster. testPace fits it.
const speed = 10

var testPace = pace{
	poll: 5 * time.Millisecond, wake: 2 * time.Second, react: 5 * time.Second, start: 5 * time.Second,
	short: 5 * time.Second, hold: 50 * time.Millisecond, link: 2 * time.Second, restore: 10 * time.Second,
}

func newReceiver(t *testing.T, options sim.Options) *sim.Receiver {
	t.Helper()
	options.Speed = speed
	options.PowerOnDelay = 20 * time.Millisecond
	options.BuildDelay = cmp.Or(options.BuildDelay, 30*time.Millisecond)
	r, err := sim.New(options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	return r
}

// home is one receiver of each model, in the middle of everyday use.
func home(t *testing.T) (a6a, s602 *sim.Receiver) {
	t.Helper()
	a6a = newReceiver(t, sim.Options{Fixture: sim.RXA6A, Name: "Secret Lair", ZoneNames: map[string]string{yxc.Zone2: "Secret Cave"}})
	s602 = newReceiver(t, sim.Options{Fixture: sim.RXS602, Name: "Secret Attic"})
	a6a.SetInputByRemote(yxc.ZoneMain, "hdmi1")
	a6a.SetVolumeByRemote(yxc.ZoneMain, 90)
	a6a.SetMuteByRemote(yxc.ZoneMain, true)
	a6a.PlayByOtherApp(yxc.Zone3, "spotify", "Somebody's song", time.Hour)
	s602.SetInputByRemote(yxc.Zone2, "aux")
	return a6a, s602
}

// checkerFor returns a checker that answers every question with yes.
func checkerFor(t *testing.T, receivers ...*sim.Receiver) (*checker, *bytes.Buffer) {
	t.Helper()
	var out bytes.Buffer
	options := Options{Listen: "127.0.0.1:0", Volume: DefaultVolume, Version: "test", In: strings.NewReader(""), Out: &out, Log: slog.New(slog.DiscardHandler)}
	for _, r := range receivers {
		options.Hosts = append(options.Hosts, r.Addr())
	}
	c := newChecker(options, testPace)
	c.ask = func(context.Context, string) (Answer, error) { return Yes, nil }
	return c, &out
}

func (r *report) outcomeOf(t *testing.T, name string) outcome {
	t.Helper()
	for _, result := range r.results {
		if strings.HasPrefix(result.name, name) {
			return result.outcome
		}
	}
	t.Errorf("no result for %q", name)
	return ""
}

func wantOutcomes(t *testing.T, c *checker, want map[string]outcome) {
	t.Helper()
	for name, outcome := range want {
		if got := c.report.outcomeOf(t, name); got != outcome {
			t.Errorf("%q: %s, want %s", name, got, outcome)
		}
	}
}

// before notes the state of receivers. The returned function checks that it is the same again.
func before(t *testing.T, receivers ...*sim.Receiver) func() {
	t.Helper()
	type zone struct {
		id, input string
		on, mute  bool
		volume    int
	}
	look := func(r *sim.Receiver) (zones []zone, party bool) {
		s := r.State()
		for _, z := range s.Zones {
			zones = append(zones, zone{z.ID, z.Input, z.On, z.Mute, z.Volume})
		}
		return zones, s.PartyMode
	}
	var checks []func()
	for _, r := range receivers {
		was, party := look(r)
		checks = append(checks, func() {
			t.Helper()
			now, partyNow := look(r)
			for i := range was {
				if was[i] != now[i] {
					t.Errorf("zone is %+v, was %+v", now[i], was[i])
				}
			}
			if s := r.State(); partyNow != party || s.Link.Group != "" || s.Player.Playback == "play" && s.Player.URL != "" {
				t.Errorf("party mode %v (was %v), link %+v, player %+v", partyNow, party, s.Link, s.Player)
			}
		})
	}
	return func() {
		t.Helper()
		for _, check := range checks {
			check()
		}
	}
}

// identifying finds what a public report must not hold.
var identifying = regexp.MustCompile(`(?i)00a0de|simulated|secret|somebody|\d+\.\d+\.\d+\.\d+|uuid`)

func TestEverythingWorks(t *testing.T) {
	t.Parallel()
	a6a, s602 := home(t)
	restored := before(t, a6a, s602)
	c, out := checkerFor(t, a6a, s602)
	questions := 0
	c.ask = func(_ context.Context, question string) (Answer, error) {
		if question == "Start?" {
			if len(a6a.CallsTo("main/setPower"))+len(s602.CallsTo("main/setPower")) > 0 {
				t.Error("it changed something before the person agreed")
			}
			return Yes, nil
		}
		questions++
		main := a6a.State().Zone(yxc.ZoneMain)
		other := s602.State()
		var heard []string
		switch {
		case strings.Contains(question, "both"):
			heard = []string{main.Hears, other.Zone(yxc.ZoneMain).Hears}
		case strings.Contains(question, "Zone 2 of RX-S602"):
			heard = []string{other.Zone(yxc.ZoneMain).Hears, other.Zone(yxc.Zone2).Hears}
		case strings.Contains(question, "RX-S602"):
			heard = []string{other.Zone(yxc.ZoneMain).Hears}
		default:
			heard = []string{main.Hears}
			if main.Volume != 64 || main.Mute {
				t.Errorf("Main plays at %d, mute %v", main.Volume, main.Mute)
			}
		}
		for _, h := range heard {
			if h != heard[0] || !strings.HasPrefix(h, "http://") {
				t.Errorf("%q: the zones hear %q", question, heard)
			}
		}
		return Yes, nil
	}
	if err := c.run(t.Context()); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
	if questions != 4 {
		t.Errorf("%d questions, want 4", questions)
	}
	if n := c.report.count(skipped); n > 0 {
		t.Errorf("%d skipped tests\n%s", n, out)
	}
	if leak := identifying.FindString(out.String()); leak != "" {
		t.Errorf("the output holds %q:\n%s", leak, out)
	}
	restored()
	for _, r := range []*sim.Receiver{a6a, s602} {
		if n := r.State().MaxParallel; n > 1 {
			t.Errorf("%d requests at once", n)
		}
	}
}

func TestWithoutQuestions(t *testing.T) {
	t.Parallel()
	_, s602 := home(t)
	c, _ := checkerFor(t, s602)
	c.options.Yes = true
	c.ask = newChecker(c.options, testPace).ask
	if err := c.run(t.Context()); err != nil {
		t.Error(err)
	}
	wantOutcomes(t, c, map[string]outcome{"Hear it": skipped, "Play beeps": passed, "Link two receivers": skipped})
}

func TestMisbehavingReceivers(t *testing.T) {
	t.Parallel()
	a6a, s602 := home(t)
	restored := before(t, a6a, s602)
	quirks := func(q *sim.Quirks) {
		*q = sim.Quirks{RefusePause: true, DropNext: -1, DropEvents: true, FailLinks: -1}
	}
	a6a.ChangeQuirks(quirks)
	s602.ChangeQuirks(quirks)
	a6a.Refuse("AVTransport/Seek", yxc.CodeGuarded, -1)
	s602.Refuse("system/setPartyVolume", yxc.CodeInvalidRequest, -1)
	c, out := checkerFor(t, a6a, s602)
	c.pace.react, c.pace.start, c.pace.link = time.Second, 3*time.Second, time.Second
	c.ask = func(_ context.Context, question string) (Answer, error) {
		if strings.Contains(question, "Zone 2") {
			return No, nil
		}
		return Yes, nil
	}
	err := c.run(t.Context())
	if err == nil || !strings.Contains(err.Error(), "failed") {
		t.Errorf("got error %v", err)
	}
	wantOutcomes(t, c, map[string]outcome{
		"See a change": passed, "Get an event": failed, "Play beeps": passed, "Pause": failed, "Seek": failed,
		"Go on with": failed, "Hear it in Zone 2": failed, "Change the party volume": failed,
		"Mute the party": passed, "Link them": failed, "Unlink them": passed, "Put everything back": passed,
	})
	if strings.Contains(out.String(), "Resume") || strings.Contains(out.String(), "In sync") {
		t.Error("it went on after a test that others need")
	}
	restored()
}

func TestFirstPlayAfterStandbyFails(t *testing.T) {
	t.Parallel()
	_, s602 := home(t)
	s602.ChangeQuirks(func(q *sim.Quirks) { q.IgnorePlay = 1 })
	c, out := checkerFor(t, s602)
	c.pace.start = 3 * time.Second
	if err := c.run(t.Context()); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
	if n := strings.Count(out.String(), "only on the second try"); n != 1 {
		t.Errorf("the report mentions %d second tries, want 1\n%s", n, out)
	}
}

func TestStoppingPutsEverythingBack(t *testing.T) {
	for _, moment := range []string{"Do you hear it, quietly", "Do you hear the beeps", "Do both"} {
		t.Run(moment, func(t *testing.T) {
			t.Parallel()
			a6a, s602 := home(t)
			restored := before(t, a6a, s602)
			c, _ := checkerFor(t, a6a, s602)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			c.ask = func(ctx context.Context, question string) (Answer, error) {
				if strings.HasPrefix(question, moment) {
					cancel()
				}
				return Yes, ctx.Err()
			}
			_ = c.run(ctx)
			wantOutcomes(t, c, map[string]outcome{"Put everything back": passed})
			restored()
		})
	}
}

// Receivers refuse to stop linking halfway, so restoring has to wait for it.
func TestStoppingWhileLinking(t *testing.T) {
	t.Parallel()
	a6a := newReceiver(t, sim.Options{Fixture: sim.RXA6A, BuildDelay: time.Second})
	s602 := newReceiver(t, sim.Options{Fixture: sim.RXS602})
	restored := before(t, a6a, s602)
	c, _ := checkerFor(t, a6a, s602)
	c.pace.link = 5 * time.Second
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		for ctx.Err() == nil && len(a6a.CallsTo("dist/startDistribution")) == 0 {
			time.Sleep(time.Millisecond)
		}
		cancel()
	}()
	_ = c.run(ctx)
	wantOutcomes(t, c, map[string]outcome{"Put everything back": passed})
	restored()
	for _, r := range []*sim.Receiver{a6a, s602} {
		if got := r.State().Link.Group; got != "" {
			t.Errorf("still in the group %s", got)
		}
	}
}

// Party mode turns zones on, also when somebody had turned one off since it started.
func TestPartyModeComesBackWithoutTheZonesThatWereOff(t *testing.T) {
	t.Parallel()
	_, s602 := home(t)
	s602.SetInputByRemote(yxc.ZoneMain, "hdmi2")
	s602.SetPartyModeByRemote(true)
	s602.SetPowerByRemote(yxc.Zone2, false)
	restored := before(t, s602)
	c, out := checkerFor(t, s602)
	if err := c.run(t.Context()); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
	time.Sleep(100 * time.Millisecond) // Zone 2 would turn on after PowerOnDelay.
	restored()
}

func TestPartyModeComesBack(t *testing.T) {
	t.Parallel()
	_, s602 := home(t)
	s602.SetInputByRemote(yxc.ZoneMain, "hdmi2")
	s602.SetPartyModeByRemote(true)
	restored := before(t, s602)
	t.Cleanup(func() {
		s602.SetPartyModeByRemote(false)
		if input := s602.State().Zone(yxc.Zone2).Input; input != "aux" {
			t.Errorf("after party mode, Zone 2 is on %s, want aux", input)
		}
	})
	c, out := checkerFor(t, s602)
	if err := c.run(t.Context()); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
	restored()
}

func TestNoSoundAtAnUnknownVolume(t *testing.T) {
	t.Parallel()
	_, s602 := home(t)
	s602.SetFixedVolume(yxc.ZoneMain, true)
	c, _ := checkerFor(t, s602)
	if err := c.run(t.Context()); err == nil {
		t.Error("it reports no problem")
	}
	if n := len(s602.CallsTo("AVTransport/Play")); n > 0 {
		t.Errorf("it played %d times at a volume that it couldn't lower", n)
	}
}

func TestLinkedReceiversAreLeftAlone(t *testing.T) {
	a6a, s602 := home(t)
	group := yxc.NewGroupID()
	err := yxc.New(s602.Addr()).SetClientInfo(t.Context(), yxc.ClientInfo{GroupID: group, Zones: []string{yxc.ZoneMain}, ServerIP: a6a.Host()})
	if err != nil {
		t.Fatal(err)
	}
	s602.ForgetCalls()
	c, _ := checkerFor(t, s602)
	if err := c.run(t.Context()); err != nil {
		t.Error(err)
	}
	wantOutcomes(t, c, map[string]outcome{"Read its state": skipped})
	for _, call := range s602.Calls() {
		if !strings.Contains(call.Endpoint, "/get") {
			t.Errorf("it called %s", call.Endpoint)
		}
	}
}

func TestDecliningChangesNothing(t *testing.T) {
	a6a, _ := home(t)
	a6a.ForgetCalls()
	for name, a := range map[string]Answer{"no": No, "nobody": Unanswered} {
		c, _ := checkerFor(t, a6a)
		c.ask = func(context.Context, string) (Answer, error) { return a, nil }
		if err := c.run(t.Context()); (err != nil) != (a == Unanswered) {
			t.Errorf("%s: got error %v", name, err)
		}
	}
	for _, call := range a6a.Calls() {
		if !strings.Contains(call.Endpoint, "/get") {
			t.Errorf("it called %s", call.Endpoint)
		}
	}
}

func TestOwnFile(t *testing.T) {
	t.Parallel()
	name := filepath.Join(t.TempDir(), "My secret song.WAV")
	src := newTone(highPitch, 5*time.Minute)
	data, err := io.ReadAll(io.NewSectionReader(src, 0, src.size))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, data, 0o600); err != nil {
		t.Fatal(err)
	}
	a6a, _ := home(t)
	c, out := checkerFor(t, a6a, a6a) // The same receiver twice counts once.
	c.options.File = name
	if err := c.run(t.Context()); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
	wantOutcomes(t, c, map[string]outcome{"Play the WAV file": passed, "Go on with": passed})
	if len(c.devices) != 1 {
		t.Errorf("%d receivers, want 1", len(c.devices))
	}
	if leak := identifying.FindString(out.String()); leak != "" {
		t.Errorf("the output holds %q:\n%s", leak, out)
	}
}

func TestVerboseNamesReceivers(t *testing.T) {
	a6a, _ := home(t)
	c, out := checkerFor(t, a6a)
	c.options.Verbose = true
	c.ask = func(context.Context, string) (Answer, error) { return No, nil }
	if err := c.run(t.Context()); err != nil {
		t.Error(err)
	}
	if !strings.Contains(out.String(), a6a.Addr()) || !strings.Contains(out.String(), "Secret Lair") {
		t.Errorf("no name or address:\n%s", out)
	}
}

func TestRunReportsAnEarlyEnd(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err := Run(ctx, Options{Listen: "127.0.0.1:0", Out: io.Discard, In: strings.NewReader(""), Log: slog.New(slog.DiscardHandler)})
	if err == nil || err.Error() != "stopped before the end" {
		t.Errorf("got %v", err)
	}
}

func TestAwait(t *testing.T) {
	c := &checker{pace: realPace}
	synctest.Test(t, func(t *testing.T) {
		tries := 0
		err := c.await(t.Context(), time.Minute, func(context.Context) (bool, error) {
			tries++
			return tries == 3, map[bool]error{true: yxc.ErrUnreachable}[tries == 1]
		})
		if err != nil || tries != 3 {
			t.Errorf("one failed request ended it: %v after %d tries", err, tries)
		}
		if err := c.await(t.Context(), time.Minute, func(context.Context) (bool, error) { return false, nil }); !errors.Is(err, errTooLong) {
			t.Errorf("got %v after the time was over", err)
		}
		err = c.await(t.Context(), time.Minute, func(context.Context) (bool, error) { return false, yxc.ErrUnreachable })
		if !errors.Is(err, yxc.ErrUnreachable) {
			t.Errorf("got %v from a dead receiver", err)
		}
	})
}
