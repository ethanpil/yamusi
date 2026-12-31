package check

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/ethanpil/yamusi/internal/musiccast/upnp"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

// Parts are what the running server lends to the tests, instead of the ports and the console of "yamusi check".
type Parts struct {
	// Receivers replace Options.Hosts. One that doesn't answer is skipped.
	Receivers []Target
	// Serve lets receivers fetch the sounds until release.
	Serve  func(sounds func(w http.ResponseWriter, r *http.Request, key string)) (address Address, release func())
	Events EventSource
	// Ask returns Unanswered if nobody listens. Then, whatever must be heard is skipped.
	Ask      func(ctx context.Context, question string) (Answer, error)
	Observer Observer
	Words    Words
	// Hurry ends when the server is about to end. Then, all receivers are restored at once, within some seconds.
	Hurry context.Context //nolint:containedctx // It isn't for a call. It says when to be fast.
}

// Target is a receiver to test.
type Target struct {
	ID, Host, Model string
	// Limits are the highest volumes that people allow in its zones, in percent. Zones without one have no limit.
	Limits map[string]int
}

// EventSource hears what receivers announce.
type EventSource interface {
	// Port is 0 if events can't be received.
	Port() int
	// Attach passes events on until detach returns.
	Attach(handle func(netip.Addr, *yxc.Event)) (detach func())
}

// Observer follows the tests. While receivers are restored, several goroutines can call it.
type Observer interface {
	Begin(Step)
	End(Result)
	// Saved gets what to put back later, before a test changes it. It can come twice for a receiver.
	Saved(Before) error
	// Restored says that a receiver is as before again.
	Restored(receiverID string)
}

// Step is one test. Receivers are the IDs of those it is about, and Label is what the report calls them.
type Step struct {
	Receivers   []string
	Label, Name string
}

// StepRestore is the name of the last step of each receiver.
const StepRestore = "Put everything back"

// Result is the outcome of a step: "passed", "failed", or "skipped".
type Result struct {
	Step
	Outcome, Detail string
}

// Place is a zone to listen to. Label is the receiver in the report.
type Place struct{ ReceiverID, Zone, Label string }

// Words are the texts that differ between the command and the web app.
type Words struct {
	EventPort    string
	NeverFetched string
	Details      string
	Linked       string
	// Hear asks whether the test music plays there. party means that the zone follows Main.
	Hear func(at Place, party bool) string
	// Together asks about linked receivers.
	Together string
}

var commandWords = Words{
	EventPort:    "the event port is in use. Choose another with --event-port",
	NeverFetched: "Check this computer's firewall and --listen",
	Details:      "Add --verbose for details",
	Linked:       "it is linked. Unlink it in Yamaha's app, then run this again",
	Hear: func(at Place, party bool) string {
		if party {
			return "Do you hear the beeps in " + zoneName(at.Zone) + " of " + at.Label + "?"
		}
		return "Do you hear it, quietly, in " + zoneName(at.Zone) + " of " + at.Label + "?"
	},
	Together: "Do both receivers play the beeps together, without an echo?",
}

// Before is what a receiver goes back to after the tests. It can be stored, so that another process can finish.
type Before struct {
	ID    string
	Party bool
	Zones map[string]ZoneBefore
}

// ZoneBefore is one zone of a receiver.
type ZoneBefore struct {
	On bool
	// Input is empty if party mode hides it.
	Input  string
	Volume *int
	Mute   *bool
	// Tested is the volume during the tests, except for single steps. Another one means that somebody changed it since.
	Tested *int
}

func (c *checker) saved(d *device) Before {
	out := Before{ID: d.info.DeviceID, Party: d.party, Zones: map[string]ZoneBefore{}}
	for id, z := range d.before {
		one := ZoneBefore{On: z.IsOn(), Input: z.Input, Volume: z.Volume, Mute: z.Mute}
		if z.Volume != nil {
			one.Tested = new(c.testVolume(d, id))
		}
		out.Zones[id] = one
	}
	return out
}

func (d *device) use(b Before) error {
	d.party, d.before = b.Party, map[string]*yxc.ZoneStatus{}
	for _, z := range d.features.Zones {
		was, ok := b.Zones[z.ID]
		if !ok {
			return errors.New("the receiver has other zones now")
		}
		power := "standby"
		if was.On {
			power = "on"
		}
		d.before[z.ID] = &yxc.ZoneStatus{Power: power, Input: was.Input, Volume: was.Volume, Mute: was.Mute}
	}
	return nil
}

// Report says what the tests found. It holds nothing that identifies a home.
type Report struct{ report report }

func (r *Report) String() string {
	var out strings.Builder
	r.report.write(&out)
	return strings.TrimSpace(out.String()) + "\n"
}

// Failed is how many tests failed.
func (r *Report) Failed() int { return r.report.count(failed) }

// Untested is how many receivers were left out, because they didn't answer or were linked.
func (r *Report) Untested() int { return r.report.untested }

// RunWith runs the tests with parts of the running server, and puts everything back. When ctx ends, the report has the
// results so far. It returns an error only if a test panicked.
func RunWith(ctx context.Context, options Options, parts Parts) (out *Report, err error) {
	c, done := newPartsChecker(options, parts)
	defer done()
	defer func() { // Receivers are restored by now.
		if reason := recover(); reason != nil {
			err = panicked(reason)
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		out = &Report{c.report}
	}()
	c.meet(ctx, parts.Receivers)
	c.testAll(ctx)
	return nil, nil //nolint:nilnil // The deferred function sets the report.
}

// Restore puts receivers back after another process couldn't. Those that worked are reported to the observer.
func Restore(ctx context.Context, before []Before, options Options, parts Parts) error {
	c, done := newPartsChecker(options, parts)
	defer done()
	var devices []*device
	for _, b := range before {
		var d *device
		err := errors.New("it isn't there")
		for _, t := range parts.Receivers {
			if t.ID == b.ID {
				d, err = c.lookAt(ctx, t)
			}
		}
		if err == nil {
			err = d.use(b)
		}
		if err != nil {
			c.options.Log.Warn("a receiver can't be restored", "error", err)
			continue
		}
		d.label = c.label(d.info.Model)
		d.played = true // Nobody knows, so its volume rises only when it is silent.
		devices = append(devices, d)
	}
	c.restoreAll(context.WithoutCancel(ctx), devices)
	if c.report.count(passed) < len(before) {
		return errors.New("some receivers aren't as before")
	}
	return nil
}

// ErrInUse means that somebody has used a receiver since the test.
var ErrInUse = errors.New("somebody uses the receiver")

// lateLimit is short, because meanwhile, everything else waits for the receiver.
const lateLimit = time.Minute

// RestoreLate puts back a receiver that was away when the test ended. Meanwhile, people may have used it, so it fails with
// ErrInUse if anything isn't as before or as in the test. It also never turns on a zone that is off by now.
func RestoreLate(ctx context.Context, before Before, options Options, parts Parts) error {
	c, done := newPartsChecker(options, parts)
	defer done()
	c.pace.restore = min(c.pace.restore, lateLimit)
	d, err := c.lookAt(ctx, parts.Receivers[0])
	if err != nil {
		return err
	}
	if err := d.use(before); err != nil {
		return err
	}
	for _, z := range d.features.Zones {
		now, err := d.client.GetStatus(ctx, z.ID)
		if err != nil {
			return err
		}
		was := before.Zones[z.ID]
		if now.IsOn() && !(d.testInput(now.Input) || now.Input == was.Input || was.Input == "") {
			return ErrInUse
		}
		if v := now.Volume; v != nil && !isNear(*v, was.Volume) && !isNear(*v, was.Tested) {
			return ErrInUse
		}
		if !now.IsOn() {
			d.before[z.ID].Power = now.Power
		}
	}
	d.played = d.AVTransport.URL != "" // Otherwise, it never got music.
	if d.played {
		now, err := d.playing(ctx)
		if err != nil {
			return err
		}
		if now.input == yxc.InputServer && now.state == upnp.StatePlaying && !ours(now.uri) {
			return ErrInUse
		}
	}
	c.restoreAll(context.WithoutCancel(ctx), []*device{d})
	if c.report.count(passed) == 0 {
		return errors.New(c.report.results[0].detail)
	}
	return nil
}

// isNear also accepts one step more or less, because testEvents and testPartyVolume change the volume that much.
func isNear(volume int, was *int) bool {
	return was != nil && volume >= *was-1 && volume <= *was+1
}

// testInput reports whether the tests select an input.
func (d *device) testInput(input string) bool {
	cable, ok := d.cableInput()
	return ok && input == cable || slices.Contains([]string{yxc.InputServer, yxc.InputMCLink, yxc.InputMainSync}, input)
}

func newPartsChecker(options Options, parts Parts) (c *checker, done func()) {
	c = &checker{
		options: options, pace: realPace.faster(options.Speed), ask: parts.Ask, words: parts.Words, music: newSounds(),
		events: &eventLog{}, report: report{version: options.Version}, observer: parts.Observer, hurry: parts.Hurry,
	}
	detach, release := func() {}, func() {}
	if parts.Events != nil {
		c.events.port = parts.Events.Port()
		detach = parts.Events.Attach(c.events.add)
	}
	if c.observer == nil {
		c.observer = quietObserver{}
	}
	if parts.Serve != nil {
		c.music.address, release = parts.Serve(c.music.serve)
	}
	return c, func() {
		detach()
		release()
	}
}

// meet looks at the receivers. It skips those that don't answer.
func (c *checker) meet(ctx context.Context, targets []Target) {
	for _, t := range targets {
		label := c.label(t.Model)
		c.require(ctx, subject{label, []string{t.ID}}, "Find it", func(ctx context.Context) (string, error) {
			d, err := c.lookAt(ctx, t)
			if err != nil {
				return "", skipError(c.explain(err))
			}
			d.label, d.limits = label, t.Limits
			c.devices = append(c.devices, d)
			c.report.receivers = append(c.report.receivers, d.describe(false))
			return "", nil
		})
	}
}

func (c *checker) lookAt(ctx context.Context, t Target) (*device, error) {
	found, err := upnp.NewFinder(c.options.Log).Describe(ctx, t.Host)
	if err != nil {
		return nil, err
	}
	d, err := c.identify(ctx, found)
	if err == nil && d.info.DeviceID != t.ID {
		err = problem{text: "another receiver has its address"}
	}
	return d, err
}

func panicked(reason any) error { return fmt.Errorf("%v\n%s", reason, debug.Stack()) }

// quietObserver is for the command, which prints what happens.
type quietObserver struct{}

func (quietObserver) Begin(Step)         {}
func (quietObserver) End(Result)         {}
func (quietObserver) Saved(Before) error { return nil }
func (quietObserver) Restored(string)    {}

// subject is what a test is about.
type subject struct {
	label     string
	receivers []string
}

func about(d *device) subject { return subject{d.label, []string{d.info.DeviceID}} }

func (d *device) place(zone string) Place { return Place{d.info.DeviceID, zone, d.label} }

// label tells receivers of one model apart.
func (c *checker) label(model string) string {
	if c.models == nil {
		c.models = map[string]int{}
	}
	model = cmp.Or(model, "Receiver")
	c.models[model]++
	if n := c.models[model]; n > 1 {
		return fmt.Sprintf("%s (%d)", model, n)
	}
	return model
}
