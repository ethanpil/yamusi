package player

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/ethanpil/yamusi/internal/house"
	"github.com/ethanpil/yamusi/internal/media"
	"github.com/ethanpil/yamusi/internal/model"
)

// stream is a queue or something live in the zones that hear it together. Player.mu guards everything.
type stream struct {
	id   string
	item model.PlayItem
	from string
	// queue is nil for something live. live is nil until it is needed after a restart.
	queue *queue
	live  *Live
	// show describes something live.
	show model.NowPlaying
	// title is what a station says it plays.
	title string
	// route is where it plays. Its ZoneIDs are the zones that hear it now.
	route house.Route

	// goal is what people want, and done what the receiver was told. The goroutine of the stream makes them the same.
	goal, done point
	// status, pos, and posAt say how far the music is. While it plays, the clock goes on from there.
	status model.PlayState
	pos    time.Duration
	posAt  time.Time
	// length is that of the current song, or 0 if it isn't known yet or there is no end.
	length time.Duration
	// heard is how much of the song was played until posAt, and counted is true once that counts as a play.
	heard   time.Duration
	counted bool

	// now is what the receiver was told to play. next follows without a gap, if the receiver remembers it. sent are
	// earlier ones, to recognize them.
	now  load
	next *load
	sent []load
	// ready is on its way to become next. noNext is the entry for which that didn't work.
	ready  *preparation
	noNext string
	// telling is true while the receiver gets the next song, or forgets it. Two such requests could overtake each other.
	telling bool
	// nodding are zones that go off because their song is over. The next one waits for that, but not longer than nodUntil.
	nodding  []string
	nodUntil time.Time
	// recheck is true when zones came or went, so that the format may have to change.
	recheck bool

	// began is when the receiver was told to start, and settled when it did the last thing that it was told. Older
	// observations mean nothing.
	began, settled time.Time
	// seen is the last position that the receiver reported, and seenAt when it got there.
	seen   time.Duration
	seenAt time.Time

	// problem is shown to people. troubled is since when the receiver can't be used.
	problem  string
	troubled time.Time
	// disturbed is true if the receiver may have stopped because of yamusi or the network, and not because someone
	// wanted that.
	disturbed bool
	// retried is true if the song already failed once. failures counts songs in a row that didn't play, and firstFailed
	// is the entry of the first.
	retried     bool
	failures    int
	firstFailed string
	// badFetches counts how often the receiver got nothing from yamusi for this song.
	badFetches int
	// brokeOff says that a station ended its stream. The receiver plays what it still has, and then stops.
	brokeOff bool
	// delivered is true when the receiver got the whole song, so that a short one counts as played even if nobody saw it.
	delivered bool
	// over is true when the receiver plays a song that nobody wants anymore. The stream ends as soon as it is silent.
	over bool
	// lost are zones whose receivers vanished. They rejoin when they are back soon.
	lost map[string]absence
	// off are zones that were turned off, with the time.
	off map[string]time.Time
	// stoppedAt is when the receiver stopped without yamusi. That can be the first sign of a zone that leaves.
	stoppedAt time.Time

	// recovering is true after a restart, until the receiver said whether it still plays this.
	recovering bool
	// held is above 0 while an action may take the zones away, so that the goroutine rests. busy is above 0 while an
	// action changes the zones, but the music goes on.
	held, busy int
	working    bool
	cancel     context.CancelCauseFunc // Of the present step.
	kick       chan struct{}
	ctx        context.Context
	end        context.CancelCauseFunc
}

// point is a state to reach. load counts the starts, so that a new number means: start again at the position.
type point struct {
	load    int
	playing bool
}

// unknown is what a receiver was told by others. It may still play the music before, which has to stop even if this
// stream is paused before it begins.
var unknown = point{playing: true}

// load is one address that a receiver was given. The same song gets a new one each time, so that they can be told apart.
type load struct {
	Tag   string `json:"tag"`
	Entry string `json:"entry,omitempty"`
	URL   string `json:"-"` // The tag is enough later, and the address is signed.
	// Start is where in the song the address begins, and Length that of the whole song.
	Start  time.Duration `json:"start"`
	Length time.Duration `json:"length"`
	// Format is compared when other zones listen. It is empty for something live.
	Format media.Format `json:"format"`
}

// matches recognizes the address by its tag, because receivers may write it differently.
func (l load) matches(url string) bool {
	return l.Tag != "" && (l.URL == url || strings.Contains(url, l.Tag))
}

// maxSent is how many earlier addresses are remembered.
const maxSent = 8

func newTag() string { return newID() }

// Reasons why a step ends early.
var (
	errChanged    = errors.New("something else is wanted now")
	errHeld       = errors.New("an action changes the zones")
	errUnreadable = errors.New("the file can't be read")
)

func newStream(item model.PlayItem, program *Program, route house.Route, now time.Time) *stream {
	s := &stream{
		id: newID(), item: item, from: program.From, live: program.Live, route: route,
		goal: point{load: 1, playing: true}, done: unknown, status: model.StateLoading, posAt: now,
	}
	if program.Live != nil {
		s.show = program.Live.Now
	}
	return s
}

// receivers are those of all zones, and the one that plays.
func (s *stream) receivers() []string {
	ids := []string{s.route.ReceiverID}
	for _, zone := range s.route.ZoneIDs {
		ids = append(ids, receiverOf(zone))
	}
	return union(ids)
}

// passed is how much music played since the last sync.
func (s *stream) passed(now time.Time, speed float64) time.Duration {
	if s.status != model.StatePlaying {
		return 0
	}
	return time.Duration(max(0, float64(now.Sub(s.posAt))*speed))
}

func (s *stream) position(now time.Time, speed float64) time.Duration {
	at := s.pos + s.passed(now, speed)
	if s.length > 0 {
		at = min(at, s.length)
	}
	return at
}

// overdue is for how long the song should have been over. It is negative before the end.
func (s *stream) overdue(now time.Time, speed float64) time.Duration {
	if s.length == 0 {
		return -time.Hour
	}
	return s.pos + s.passed(now, speed) - s.length
}

// sync sets the clock.
func (s *stream) sync(now time.Time, speed float64, at time.Duration, status model.PlayState) {
	s.heard += s.passed(now, speed)
	s.pos, s.posAt, s.status = max(at, 0), now, status
}

// rest stops the clock where it is.
func (s *stream) rest(now time.Time, speed float64, status model.PlayState) {
	s.sync(now, speed, s.position(now, speed), status)
}

// answers notes that the receiver can be used again.
func (s *stream) answers() {
	if !s.troubled.IsZero() {
		s.troubled, s.problem = time.Time{}, ""
	}
}

// change cancels what the goroutine does, because the goal is another one now.
func (s *stream) change(reason error) {
	if s.cancel != nil {
		s.cancel(reason)
	}
	signal(s.kick)
}

// restart asks for a new start at the present position.
func (s *stream) restart() {
	s.goal.load++
	s.next, s.ready = nil, nil
}

// goTo makes another entry of the queue the current one and plays it from the start.
func (s *stream) goTo(index int, now time.Time, speed float64) {
	s.queue.index = index
	s.sync(now, speed, 0, model.StateLoading)
	s.fresh()
	s.restart()
	s.goal.playing = true
}

// fresh forgets what belongs to the song before.
func (s *stream) fresh() {
	s.heard, s.counted, s.length, s.retried, s.badFetches, s.noNext = 0, false, 0, false, 0, ""
	s.problem = ""
}

// tell notes what the receiver gets now.
func (s *stream) tell(l load) {
	s.sent = append(s.sent, l)
	if len(s.sent) > maxSent {
		s.sent = slices.Delete(s.sent, 0, len(s.sent)-maxSent)
	}
}

// inherit adds the addresses that a receiver got before this stream, so that they aren't mistaken for another app. The
// stream's own stay the longest, because a receiver that comes back can still play them.
func (s *stream) inherit(sent []load) {
	last := func(list []load) []load { return list[max(0, len(list)-maxSent/2):] }
	s.sent = slices.Concat(last(sent), last(s.sent))
}

// untold reports whether the receiver got nothing from this stream yet, not even a stop.
func (s *stream) untold() bool { return s.done == unknown && s.now.Tag == "" }

// knows reports whether the address is one of this stream, or of one before it on the same receiver.
func (s *stream) knows(url string) bool {
	return s.now.matches(url) || s.next != nil && s.next.matches(url) || slices.ContainsFunc(s.sent, func(l load) bool { return l.matches(url) })
}

func (s *stream) endless() bool { return s.queue == nil && s.length == 0 }

// playsLongEnough reports whether the song counts as played: half of it, or 4 minutes.
func (s *stream) playsLongEnough(now time.Time, speed float64) bool {
	return s.heard+s.passed(now, speed) >= s.countsAfter()
}

func (s *stream) countsAfter() time.Duration {
	const enough = 4 * time.Minute
	if s.length == 0 {
		return enough
	}
	return min(s.length/2, enough)
}

func listeners(route house.Route) []media.Listener {
	out := make([]media.Listener, len(route.Listeners))
	for i, l := range route.Listeners {
		out[i] = media.Listener(l)
	}
	return out
}
