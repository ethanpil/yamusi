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
}

var realPace = pace{
	poll: 500 * time.Millisecond, wake: 30 * time.Second, react: 10 * time.Second, start: 30 * time.Second,
	short: 15 * time.Second, hold: 3 * time.Second, link: 3 * time.Minute, restore: 5 * time.Minute,
}

// checker is one run.
type checker struct {
	options Options
	pace    pace
	ask     func(ctx context.Context, question string) (answer, error)
	music   *musicServer
	events  *eventLog
	devices []*device
	report  report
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
	c := &checker{options: options, pace: p, report: report{version: options.Version}}
	if options.Yes {
		c.ask = func(context.Context, string) (answer, error) { return unanswered, nil }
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
	c.music = music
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
		case ok == unanswered:
			return errors.New("nobody answers. Use --yes to run without questions")
		case ok == no:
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
Stop yamusi first if it runs, and don't use the receivers during the test.

`)
}

// testAll restores the receivers even if ctx ends.
func (c *checker) testAll(ctx context.Context) {
	var usable []*device
	for _, d := range c.devices {
		if c.test(ctx, d.label, "Read its state", func(ctx context.Context) (string, error) { return "", d.save(ctx) }) {
			usable = append(usable, d)
		}
	}
	defer func() {
		c.restoreAll(context.WithoutCancel(ctx), usable)
	}()
	var playing []*device
	for _, d := range usable {
		if !c.test(ctx, d.label, "Turn off what would play along", func(ctx context.Context) (string, error) { return "", c.quiet(ctx, d) }) {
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

func (c *checker) restoreAll(ctx context.Context, devices []*device) {
	for _, d := range devices {
		// The limit is inside the test, because a test whose own context ends has no result.
		c.test(ctx, d.label, "Put everything back", func(ctx context.Context) (string, error) {
			limited, cancel := context.WithTimeout(ctx, c.pace.restore)
			defer cancel()
			err := c.restore(limited, d)
			if err != nil && limited.Err() != nil {
				err = problem{text: "it took too long. Check the receiver's power, inputs, and volume"}
			}
			return "", err
		})
	}
}

// test runs one test and notes the result. It returns true if the test passed. When ctx ends, there is
// no result.
func (c *checker) test(ctx context.Context, subject, name string, run func(context.Context) (string, error)) bool {
	if ctx.Err() != nil {
		return false
	}
	c.printf("%s: %s…\n", subject, name)
	detail, err := run(ctx)
	if ctx.Err() != nil {
		return false
	}
	r := result{subject: subject, name: name, outcome: passed, detail: detail}
	if err != nil {
		r.outcome, r.detail = failed, c.explain(err)
		if _, ok := errors.AsType[skipError](err); ok {
			r.outcome = skipped
		}
	}
	c.report.results = append(c.report.results, r)
	return r.outcome == passed
}

// listen asks what the person hears.
func (c *checker) listen(ctx context.Context, subject, name, question, complaint string) {
	c.test(ctx, subject, name, func(ctx context.Context) (string, error) {
		switch heard, err := c.ask(ctx, question); {
		case err != nil:
			return "", err
		case heard == unanswered:
			return "", skipError("nobody listened")
		case heard == no:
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
