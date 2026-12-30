// Package check tests on real receivers what the simulator can only assume: playing pushed music,
// linking, party mode, and events.
//
// The report it prints is meant for public issues. It never holds addresses, device IDs, or names that
// people gave, unless Options.Verbose is set.
package check

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"sync"
	"time"

	"github.com/ethanpil/yamusi/internal/musiccast/events"
)

const (
	// DefaultVolume is about -48 dB on receivers of the RX series: quiet, but audible in a silent room.
	DefaultVolume = 40
	// MaxVolume keeps a slip of the finger from hurting ears and speakers.
	MaxVolume = 60
	// DefaultListen is where the yamusi server listens, too. So the check also finds out whether the
	// firewall lets receivers in.
	DefaultListen = ":8480"
	// DefaultEventPort is the server's, for the same reason.
	DefaultEventPort = 41100
)

// Options says what to test and how to talk to the person.
type Options struct {
	// Hosts are receiver addresses with an optional port. Without any, the network is searched.
	Hosts []string
	// File is music to play instead of the test tone. It should be at least a minute long.
	File string
	// Listen is the address that receivers fetch the music from, as [host]:port.
	Listen    string
	EventPort int
	// Volume is in percent of the receiver's range.
	Volume int
	// Yes starts without asking. Nobody is asked what they hear, so those tests are skipped.
	Yes bool
	// Verbose adds names, addresses, and whole error messages.
	Verbose bool
	// Version is yamusi's, for the report.
	Version string
	In      io.Reader
	Out     io.Writer
	Log     *slog.Logger
	// Speed makes RunWith wait less. The default is 1. Only tests change it, for receivers that play faster, too.
	Speed float64
}

// pace holds how long things may take. Tests shorten it.
type pace struct {
	poll time.Duration
	// wake is for turning a zone on.
	wake time.Duration
	// react is for commands that work at once on a healthy receiver.
	react time.Duration
	// start is for the first sound. WAV was seen to take 11 seconds.
	start time.Duration
	// short is a track that ends soon, but leaves time to tell the receiver what follows.
	short time.Duration
	// hold is how long something must stay as it is.
	hold time.Duration
	// link is for linking, which takes minutes on some models.
	link time.Duration
	// restore is for putting back one receiver. It includes link, because linking can't be stopped halfway.
	restore time.Duration
	// hurry is for putting back all receivers when the server ends. Docker waits 10 seconds in total.
	hurry time.Duration
}

func (p pace) faster(speed float64) pace {
	if speed == 0 {
		return p
	}
	for _, d := range []*time.Duration{&p.poll, &p.wake, &p.react, &p.start, &p.hold, &p.link, &p.restore} {
		*d = time.Duration(float64(*d) / speed)
	}
	return p
}

var realPace = pace{
	poll: 500 * time.Millisecond, wake: 30 * time.Second, react: 10 * time.Second, start: 30 * time.Second,
	short: 15 * time.Second, hold: 3 * time.Second, link: 3 * time.Minute, restore: 5 * time.Minute, hurry: 6 * time.Second,
}

// checker is one run.
type checker struct {
	options  Options
	pace     pace
	ask      func(ctx context.Context, question string) (Answer, error)
	words    Words
	observer Observer
	music    *sounds
	events   *eventLog
	devices  []*device
	// models counts the receivers of each model.
	models map[string]int
	// hurry is nil or Parts.Hurry.
	hurry context.Context //nolint:containedctx // As there.

	mu     sync.Mutex // It guards the results, because receivers can be restored at the same time.
	report report
}

// Run finds the receivers, asks before it makes a sound, runs the tests, puts everything back, and
// prints the report. It returns an error if a test failed.
func Run(ctx context.Context, options Options) error {
	err := newChecker(options, realPace).run(ctx)
	if ctx.Err() != nil {
		return errors.New("stopped before the end")
	}
	return err
}

func newChecker(options Options, p pace) *checker {
	c := &checker{options: options, pace: p, words: commandWords, observer: quietObserver{}, report: report{version: options.Version}}
	if options.Yes {
		c.ask = func(context.Context, string) (Answer, error) { return Unanswered, nil }
	} else {
		c.ask = newConsole(options.In, options.Out).ask
	}
	return c
}

func (c *checker) run(ctx context.Context) error {
	music, err := newMusicServer(ctx, c.options.Listen, c.options.File)
	if err != nil {
		return err
	}
	c.music = music.sounds
	defer music.close()
	stop := c.listenForEvents(ctx)
	defer stop()

	if err := c.findReceivers(ctx); err != nil {
		return err
	}
	c.introduce()
	if !c.options.Yes {
		switch ok, err := c.ask(ctx, "Start?"); {
		case err != nil:
			return err
		case ok == Unanswered:
			return errors.New("nobody answers. Use --yes to run without questions")
		case ok == No:
			return nil
		}
	}
	c.testAll(ctx)
	c.printf("\n")
	c.report.write(c.options.Out)
	if failed := c.report.count(failed); failed > 0 {
		return fmt.Errorf("tests that failed: %d", failed)
	}
	return nil
}

func (c *checker) introduce() {
	c.printf("Receivers:\n")
	for _, d := range c.devices {
		c.printf("  %s\n", d.describe(c.options.Verbose))
	}
	c.printf(`
This plays quiet beeps on all of them for several minutes. It stops music that plays now, and turns
off zones that would play along. At the end, it restores power, inputs, and volume.
Stop yamusi first if it runs, or start this test in its settings. Don't use the receivers during the test.

`)
}

// testAll restores the receivers even if ctx ends.
func (c *checker) testAll(ctx context.Context) {
	var usable []*device
	for _, d := range c.devices {
		if c.require(ctx, about(d), "Read its state", func(ctx context.Context) (string, error) {
			if err := d.save(ctx, c.words.Linked); err != nil {
				return "", err
			}
			return "", c.observer.Saved(c.saved(d))
		}) {
			usable = append(usable, d)
		}
	}
	defer func() {
		c.restoreAll(context.WithoutCancel(ctx), usable)
	}()
	var playing []*device
	for _, d := range usable {
		if !c.test(ctx, about(d), "Turn off what would play along", func(ctx context.Context) (string, error) { return "", c.quiet(ctx, d) }) {
			continue
		}
		c.testEvents(ctx, d)
		if c.testPlayback(ctx, d) {
			playing = append(playing, d)
			c.testSecondZone(ctx, d)
			c.testParty(ctx, d)
		}
		c.silence(ctx, d)
	}
	c.testLink(ctx, playing)
}

// restoreAll restores one receiver after the other. When the server is about to end, it does the rest at once.
func (c *checker) restoreAll(ctx context.Context, devices []*device) {
	var hurry <-chan struct{}
	limit, stop := context.WithCancel(ctx)
	defer stop()
	if c.hurry != nil {
		hurry = c.hurry.Done()
		defer context.AfterFunc(c.hurry, func() { //nolint:contextcheck // It ends with the server, unlike ctx.
			_ = pause(limit, c.pace.hurry)
			stop()
		})()
	}
	var all sync.WaitGroup
	for _, d := range devices {
		done := make(chan struct{})
		all.Go(func() {
			defer close(done)
			if c.putBack(ctx, limit, d) {
				c.observer.Restored(d.info.DeviceID)
			}
		})
		select {
		case <-done:
		case <-hurry:
		}
	}
	all.Wait()
}

// putBack restores a receiver before limit ends.
func (c *checker) putBack(ctx, limit context.Context, d *device) bool {
	// The limit is inside the test, because a test whose own context ends has no result.
	return c.test(ctx, about(d), StepRestore, func(ctx context.Context) (_ string, err error) {
		limited, cancel := context.WithTimeout(ctx, c.pace.restore)
		defer cancel()
		defer context.AfterFunc(limit, cancel)()
		defer func() { // The others still need to be restored.
			if reason := recover(); reason != nil {
				err = panicked(reason)
				c.options.Log.Error("restoring a receiver panicked", "error", err)
			}
		}()
		err = c.restore(limited, d)
		if err != nil && limited.Err() != nil {
			err = problem{text: "it took too long. Check the receiver's power, inputs, and volume"}
		}
		return "", err
	})
}

// test runs one test and notes the result. It returns true if the test passed. When ctx ends, there is
// no result.
func (c *checker) test(ctx context.Context, what subject, name string, run func(context.Context) (string, error)) bool {
	if ctx.Err() != nil {
		return false
	}
	c.printf("%s: %s…\n", what.label, name)
	step := Step{what.receivers, what.label, name}
	c.observer.Begin(step)
	detail, err := run(ctx)
	if ctx.Err() != nil {
		return false
	}
	r := result{subject: what.label, name: name, outcome: passed, detail: detail}
	if err != nil {
		r.outcome, r.detail = failed, c.explain(err)
		if _, ok := errors.AsType[skipError](err); ok {
			r.outcome = skipped
		}
	}
	c.mu.Lock()
	c.report.results = append(c.report.results, r)
	c.mu.Unlock()
	if err != nil {
		c.options.Log.Info("a receiver test didn't pass", "test", name, "error", err)
	}
	c.observer.End(Result{step, r.outcome.word(), r.detail})
	return r.outcome == passed
}

// require is test for what comes before all others. If it is skipped, so is the receiver.
func (c *checker) require(ctx context.Context, what subject, name string, run func(context.Context) (string, error)) bool {
	ok := c.test(ctx, what, name, run)
	if !ok && ctx.Err() == nil {
		c.mu.Lock()
		c.report.untested++
		c.mu.Unlock()
	}
	return ok
}

// listen asks what the person hears.
func (c *checker) listen(ctx context.Context, what subject, name, question, complaint string) {
	c.test(ctx, what, name, func(ctx context.Context) (string, error) {
		switch heard, err := c.ask(ctx, question); {
		case err != nil:
			return "", err
		case heard == Unanswered:
			return "", skipError("nobody listened")
		case heard == No:
			return "", problem{text: complaint}
		default:
			return "", nil
		}
	})
}

func (c *checker) printf(format string, args ...any) {
	fmt.Fprintf(c.options.Out, format, args...)
}

// listenForEvents returns a function that ends it.
func (c *checker) listenForEvents(ctx context.Context) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	listener := events.Listen(ctx, c.options.EventPort, c.options.Log)
	c.events = &eventLog{port: listener.Port()}
	done := make(chan struct{})
	go func() {
		defer close(done)
		listener.Run(ctx, c.events.add)
	}()
	return func() {
		cancel()
		<-done
	}
}

var errTooLong = errors.New("it didn't happen in time")

// await asks until ok returns true. One failed request doesn't end it, because receivers miss some when
// they are busy.
func (c *checker) await(ctx context.Context, limit time.Duration, ok func(context.Context) (bool, error)) error {
	limited, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	last := errTooLong
	for {
		done, err := ok(limited)
		if done && err == nil {
			return nil
		}
		if limited.Err() == nil {
			last = errTooLong
			if err != nil {
				last = err
			}
		}
		if pause(limited, c.pace.poll) != nil {
			if err := ctx.Err(); err != nil {
				return err
			}
			return last
		}
	}
}

func pause(ctx context.Context, d time.Duration) error {
	select {
	case <-time.After(d):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func seconds(d time.Duration) string { return fmt.Sprintf("%.1f s", d.Seconds()) }

// routeTo returns the address of this computer that the receiver can reach.
func routeTo(ctx context.Context, host string) (string, error) {
	// Connecting a UDP socket sends nothing. It only picks the address.
	conn, err := new(net.Dialer).DialContext(ctx, "udp4", net.JoinHostPort(host, "9"))
	if err != nil {
		return "", problem{"no route to the receiver", err}
	}
	defer func() { _ = conn.Close() }()
	return conn.LocalAddr().(*net.UDPAddr).IP.String(), nil
}
