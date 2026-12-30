// Package receivertest runs the tests of package check from inside the server. While they run, nothing else in yamusi uses
// the receivers.
package receivertest

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ethanpil/yamusi/internal/house"
	"github.com/ethanpil/yamusi/internal/media"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/check"
	"github.com/ethanpil/yamusi/internal/player"
	"github.com/ethanpil/yamusi/internal/schedule"
	"github.com/ethanpil/yamusi/internal/store"
)

const (
	// limit and limitEach are how long a test may take: once, and for each receiver. Linking alone can take minutes.
	limit, limitEach = 10 * time.Minute, 10 * time.Minute
	// patience is how long a question waits, and maxSilence how many in a row may get no answer before the test asks no more.
	patience   = 2 * time.Minute
	maxSilence = 2
)

// Answers of people.
const (
	AnswerYes = "yes"
	AnswerNo  = "no"
	// AnswerNobody means that nobody can listen, also for all further questions.
	AnswerNobody = "nobody"
)

// Options are what the service needs.
type Options struct {
	Store     *store.Store
	House     *house.House
	Player    *player.Player
	Schedules *schedule.Service
	Media     *media.Server
	Log       *slog.Logger
	Version   string
	// OnChange is called when the test changed, and OnState also when something changed for all pages.
	OnChange, OnState func()

	// Speed makes the tests wait less, and Patience is for questions. Only tests change them.
	Speed    float64
	Patience time.Duration
}

// Service runs one test at a time. It is safe for concurrent use.
type Service struct {
	Options

	// base ends with Run.
	base    context.Context
	end     context.CancelFunc
	running sync.WaitGroup

	// mu guards the rest. It is never held while another service is called.
	mu     sync.Mutex
	holder holder
	// ended is true when no test may begin anymore.
	ended bool
	now   model.ReceiverTest
	run   *run
	// late are receivers that still have to be restored, and lateCame wakes lookAfterLate.
	late     []late
	lateCame chan struct{}
	// last is nil unless the program ended during a test. Only New and Run use it.
	last *recovery
}

// holder says who keeps others from the receivers and their settings.
type holder int

const (
	nobody holder = iota
	aTest
	aRestore
)

// run is one test.
type run struct {
	stop context.CancelCauseFunc
	// deaf means that it asks nobody anymore. silent counts questions in a row without an answer.
	deaf      bool
	silent    int
	questions int
	answers   chan string
	names     map[string]string
	// left are the receivers that aren't restored yet.
	left []check.Before
}

var (
	errStopped = errors.New("somebody stopped the test")
	errTooLong = errors.New("the test took too long")
)

// New returns a service. Its Run also finishes what a test couldn't restore before the last end of the program. Until then,
// New holds the player and the schedules, so they must not run yet.
func New(ctx context.Context, o Options) *Service {
	s := &Service{Options: o, now: model.ReceiverTest{State: model.TestIdle}, lateCame: make(chan struct{}, 1)}
	if s.Patience == 0 {
		s.Patience = patience
	}
	s.base, s.end = context.WithCancel(context.WithoutCancel(ctx))
	s.last = s.prepare(ctx)
	return s
}

// Run waits until ctx ends, and then until the receivers are restored, for some seconds at most. The house must run longer.
func (s *Service) Run(ctx context.Context) {
	if s.last != nil {
		s.running.Go(func() { s.recoverLast(s.last) }) //nolint:contextcheck // It uses base, which ends with ctx.
	}
	s.running.Go(s.lookAfterLate)
	<-ctx.Done()
	s.mu.Lock()
	s.ended = true
	s.mu.Unlock()
	s.end()
	s.running.Wait()
}

// Now returns the test that runs, or the last one.
func (s *Service) Now() model.ReceiverTest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.view()
}

// view is called with mu held.
func (s *Service) view() model.ReceiverTest {
	out := s.now
	out.Receivers, out.Results = slices.Clone(out.Receivers), slices.Clone(out.Results)
	if out.Receivers == nil {
		out.Receivers = []model.TestReceiver{}
	}
	if out.Results == nil {
		out.Results = []model.TestResult{}
	}
	return out
}

// State is for the live state. It is nil if no test runs.
func (s *Service) State() *model.TestState {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.holder != aTest {
		return nil
	}
	return &model.TestState{State: s.now.State, Asks: s.now.Question != nil}
}

// change changes the test and tells clients.
func (s *Service) change(f func()) {
	s.mu.Lock()
	before, asked := s.now.State, s.now.Question != nil
	f()
	forAll := s.now.State != before || (s.now.Question != nil) != asked
	s.mu.Unlock()
	if s.OnChange != nil {
		s.OnChange()
	}
	if forAll && s.OnState != nil {
		s.OnState()
	}
}

// Start begins a test, and returns before it makes a sound. Unattended tests ask nothing.
func (s *Service) Start(unattended bool) (model.ReceiverTest, error) {
	receivers := named(slices.DeleteFunc(s.House.Receivers(), func(r model.Receiver) bool { return !r.Online }))
	s.mu.Lock()
	switch {
	case s.holder == aTest:
		s.mu.Unlock()
		return model.ReceiverTest{}, house.ErrTesting
	case s.holder == aRestore:
		s.mu.Unlock()
		return model.ReceiverTest{}, invalid("a restore is running. Try again when it ends")
	case s.ended:
		s.mu.Unlock()
		return model.ReceiverTest{}, context.Canceled
	case len(receivers) == 0:
		s.mu.Unlock()
		return model.ReceiverTest{}, invalid("no receivers are online. Check their power and network")
	}
	r, ctx := s.begin(receivers, model.TestPreparing)
	r.deaf = unattended
	begun := s.view()
	s.running.Go(func() { s.work(ctx, r) })
	s.mu.Unlock()
	s.change(func() {})
	if s.OnState != nil {
		s.OnState()
	}
	return begun, nil
}

// named tells receivers with the same name apart, by their model, and then by a number.
func named(receivers []model.Receiver) []model.TestReceiver {
	list := make([]model.TestReceiver, len(receivers))
	names, both := map[string]int{}, map[[2]string]int{}
	for _, r := range receivers {
		names[r.Name]++
		both[[2]string{r.Name, r.Model}]++
	}
	number := map[[2]string]int{}
	for i, r := range receivers {
		list[i] = model.TestReceiver{ID: r.ID, Name: r.Name}
		key := [2]string{r.Name, r.Model}
		number[key]++
		switch {
		case names[r.Name] == 1:
		case both[key] == 1:
			list[i].Name = fmt.Sprintf("%s (%s)", r.Name, r.Model)
		default:
			list[i].Name = fmt.Sprintf("%s (%s, %d)", r.Name, r.Model, number[key])
		}
	}
	return list
}

// begin is called with mu held.
func (s *Service) begin(receivers []model.TestReceiver, state string) (*run, context.Context) {
	started := time.Now().Truncate(time.Second)
	r := &run{answers: make(chan string, 1), names: map[string]string{}}
	for _, one := range receivers {
		r.names[one.ID] = one.Name
	}
	ctx, stop := context.WithCancelCause(s.base)
	r.stop = stop
	s.holder, s.run = aTest, r
	s.now = model.ReceiverTest{ID: "t" + strconv.FormatInt(started.UnixNano()/int64(time.Second), 36), State: state, StartedAt: &started, Receivers: receivers}
	return r, ctx
}

// Stop ends the test, if one runs, and lets it restore the receivers.
func (s *Service) Stop() {
	s.change(func() {
		if s.holder != aTest || s.now.State == model.TestRestoring {
			return
		}
		s.now.State, s.now.Question = model.TestRestoring, nil
		s.run.stop(errStopped)
	})
}

// Answer answers a question. An answer that is too late, or the second one, does nothing.
func (s *Service) Answer(questionID, answer string) {
	s.change(func() {
		if q := s.now.Question; q == nil || q.ID != questionID {
			return
		}
		s.now.Question = nil
		s.run.answers <- answer // It has room, because a question takes only one.
	})
}

// Block keeps tests from starting until release. It is for restores of backups.
func (s *Service) Block() (release func(), err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.holder != nobody {
		return nil, house.ErrTesting
	}
	s.holder = aRestore
	return sync.OnceFunc(func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.holder = nobody
	}), nil
}

// work is one test from start to end. Each part of yamusi stops before the next, and goes on in the opposite order. So the
// player and the schedules never see what the test does.
func (s *Service) work(ctx context.Context, r *run) {
	var report *check.Report
	var err error
	defer func() { s.finish(ctx, r, report, err) }()
	defer func() {
		if reason := recover(); reason != nil {
			err = fmt.Errorf("the receiver test panicked: %v", reason)
		}
	}()
	var tested error
	err = s.alone(ctx, func(loan *house.Loan) {
		targets := s.lent(loan)
		ctx, cancel := context.WithTimeoutCause(ctx, limit+time.Duration(len(targets))*limitEach, errTooLong)
		defer cancel()
		s.change(func() {
			if s.now.State == model.TestPreparing {
				s.now.State = model.TestRunning
			}
		})
		if report, tested = check.RunWith(ctx, s.options(), s.parts(r, targets, loan)); tested != nil {
			s.restoreLeft(r, targets)
		} else if ctx.Err() != nil {
			tested = context.Cause(ctx)
		}
	})
	err = cmp.Or(err, tested)
}

// alone calls f while nothing else uses the receivers.
func (s *Service) alone(ctx context.Context, f func(*house.Loan)) error {
	resume, err := s.Schedules.Pause(ctx)
	if err != nil {
		return err
	}
	defer resume()
	music, err := s.Player.Suspend(ctx, false, s.keepLinks)
	if err != nil {
		return err
	}
	defer s.Player.Continue(music)
	loan, err := s.House.Lend(ctx)
	if err != nil {
		return err
	}
	defer loan.Return(s.base) //nolint:contextcheck // Somebody who stops the test doesn't stop this.
	f(loan)
	return nil
}

func (s *Service) lent(loan *house.Loan) []check.Target {
	var targets []check.Target
	for _, r := range loan.Receivers() {
		target := check.Target{ID: r.ID, Host: r.Host, Model: r.Model, Limits: map[string]int{}}
		if known, err := s.House.Receiver(r.ID); err == nil {
			for _, z := range known.Zones {
				target.Limits[z.Key] = z.MaxVolume
			}
		}
		targets = append(targets, target)
	}
	return targets
}

func (s *Service) options() check.Options {
	return check.Options{Volume: check.DefaultVolume, Version: s.Version, Out: discard{}, Log: s.Log, Speed: s.Speed}
}

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }

func (s *Service) parts(r *run, targets []check.Target, loan *house.Loan) check.Parts {
	return check.Parts{
		Receivers: targets, Serve: s.Media.LendTest, Events: loan, Observer: observer{s, r}, Hurry: s.base,
		Ask: func(ctx context.Context, question string) (check.Answer, error) { return s.ask(ctx, r, question) },
		Words: check.Words{
			EventPort:    "the event port is in use. Set YAMUSI_EVENT_PORT to another",
			NeverFetched: "Check this computer's firewall and YAMUSI_MEDIA_URL",
			Details:      "Check the server log",
			Linked:       "it is linked. Unlink it in Yamaha's app, then test again",
			Hear: func(at check.Place, _ bool) string {
				return "Do you hear quiet beeps in " + s.House.ZoneName(store.ZoneID(at.ReceiverID, at.Zone)) + "?"
			},
			Together: "Do both receivers beep together, without an echo?",
		},
	}
}

// ask waits for an answer from any browser.
func (s *Service) ask(ctx context.Context, r *run, text string) (check.Answer, error) {
	deaf := false
	s.change(func() {
		if deaf = r.deaf || ctx.Err() != nil; deaf {
			return
		}
		r.questions++
		s.now.Question = &model.TestQuestion{ID: s.now.ID + "-q" + strconv.Itoa(r.questions), Text: text, EndsAt: time.Now().Add(s.Patience)}
	})
	if deaf {
		return check.Unanswered, ctx.Err()
	}
	answer := ""
	select {
	case answer = <-r.answers:
	case <-time.After(s.Patience):
	case <-ctx.Done():
	}
	s.change(func() {
		s.now.Question = nil
		select {
		case answer = <-r.answers: // It came at the last moment. The next question must not get it.
		default:
		}
		r.silent++
		if answer != "" {
			r.silent = 0
		}
		r.deaf = r.deaf || answer == AnswerNobody || r.silent >= maxSilence
	})
	switch answer {
	case AnswerYes:
		return check.Yes, ctx.Err()
	case AnswerNo:
		return check.No, ctx.Err()
	}
	return check.Unanswered, ctx.Err()
}

// finish notes how the test ended. Only now, others can start one.
func (s *Service) finish(ctx context.Context, r *run, report *check.Report, err error) {
	s.leave(r) //nolint:contextcheck // The test is over, and this must still be saved.
	outcome, problem := model.TestPassed, ""
	switch {
	case errors.Is(err, errTooLong):
		outcome, problem = model.TestStopped, "The test took too long. Check your receivers, then test again."
	case ctx.Err() != nil:
		outcome = model.TestStopped
	case errors.Is(err, store.ErrInvalid):
		_, reason, _ := strings.Cut(err.Error(), store.ErrInvalid.Error()+": ")
		outcome, problem = model.TestFailed, model.Sentence(reason)
	case err != nil:
		s.Log.Error("a receiver test failed", "error", err)
		outcome, problem = model.TestFailed, "Yamusi had a problem. Check the server log."
	case report.Failed()+report.Untested() > 0:
		outcome = model.TestProblems
	}
	ended := time.Now().Truncate(time.Second)
	s.change(func() {
		s.holder, s.run = nobody, nil
		s.now.State, s.now.Outcome, s.now.Problem, s.now.EndedAt = model.TestDone, outcome, problem, &ended
		s.now.Current, s.now.Question = nil, nil
		if report != nil {
			s.now.Report = report.String()
		}
	})
	r.stop(nil)
}

// observer notes what the tests do. While receivers are restored, several goroutines can call it.
type observer struct {
	s *Service
	r *run
}

func (o observer) step(step check.Step) model.TestStep {
	names := make([]string, len(step.Receivers))
	for i, id := range step.Receivers {
		names[i] = o.r.names[id]
		if names[i] == "" {
			names[i] = step.Label
		}
	}
	switch len(names) {
	case 0:
		names = []string{step.Label}
	case 1:
	default:
		for i := range names {
			names[i] = model.Isolated(names[i])
		}
	}
	return model.TestStep{Receiver: strings.Join(names, " with "), Test: step.Name}
}

func (o observer) Begin(step check.Step) {
	o.s.change(func() {
		o.s.now.Current = new(o.step(step))
		if step.Name == check.StepRestore {
			o.s.now.State = model.TestRestoring
		}
	})
}

func (o observer) End(result check.Result) {
	o.s.change(func() {
		o.s.now.Results = append(o.s.now.Results, model.TestResult{TestStep: o.step(result.Step), Outcome: result.Outcome, Detail: result.Detail})
	})
}

func invalid(text string) error { return fmt.Errorf("%w: %s", store.ErrInvalid, text) }
