// Package player plays music in zones: it owns the queues, starts one song after another, gives way when someone else
// takes over a receiver, and goes on after a restart.
//
// A stream is one queue, or one endless thing such as a station, in the zones that hear it together. The parts:
//
//   - queue.go is the list of songs. item.go finds out what is in something that people want to play.
//   - stream.go says what a stream should do, what its receiver was told, and how far the music is.
//   - judge.go compares that with what the receiver reports. It only thinks.
//   - work.go is the goroutine of each stream. Nothing else sends music to a receiver.
//   - leave.go deals with zones that others switched, and with receivers that vanish.
//   - action.go lets one change of zones at a time reach the streams that it can affect.
//   - sleep.go ends the music with a song when a sleep timer wants that.
//   - play.go, control.go, edit.go, and undo.go are what people ask for. receiver.go is about
//     what receivers bring themselves. view.go is what they see.
//   - save.go keeps all of it for the next start.
//
// Commands such as "next" change only what a stream should do, and return at once. Its goroutine then catches up, and
// drops whatever a newer command made pointless.
package player

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ethanpil/yamusi/internal/house"
	"github.com/ethanpil/yamusi/internal/media"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/store"
)

// Media makes addresses that receivers can play. It is a *media.Server, except in tests.
type Media interface {
	Track(ctx context.Context, q media.TrackRequest) (media.Item, error)
	Prepare(ctx context.Context, item media.Item) error
	ArtURL(ctx context.Context, receiverHost, kind, id string) (string, error)
}

var _ Media = (*media.Server)(nil)

// Options are what a Player needs.
type Options struct {
	Store *store.Store
	House *house.House
	Media Media
	Log   *slog.Logger
	// Resolvers find out how to play the kinds of model.PlayItem that the player doesn't know: station and
	// playlist. The library's kinds, inputs, tuners, and receiver presets are built in.
	Resolvers map[string]Resolver
	// LinkTracks fills in ArtURL. It may be nil.
	LinkTracks func([]model.Track)
	// SourceArt returns the address of the picture of something that plays without yamusi. It may be nil.
	SourceArt func(house.Source) string
	// OnChange reports that Streams, Resumables, or Notices changed. It must return quickly. It may be nil.
	OnChange func()
	// Speed is how many times faster than real ones simulated receivers play. The default is 1.
	Speed float64
}

// pace is how patient the player is. Only tests change it. Times marked as music pass faster with Options.Speed.
type pace struct {
	// loading is the time between looks at a receiver that should start something.
	loading time.Duration
	// tick is the time between checks while everything is fine.
	tick time.Duration
	// ahead is how long before the end of a song the receiver gets the next one. Music.
	ahead time.Duration
	// begin is how long a song may load.
	begin time.Duration
	// late is how long a song may go on after its end, and stall how long it may stand still.
	late, stall time.Duration
	// retry is the wait before another try with a receiver that didn't answer, and grace the time after which the
	// player gives up.
	retry, grace time.Duration
	// recover is how long a receiver may take after a start of yamusi to say what it plays.
	recover time.Duration
	// wake is how long a receiver may take to turn on a zone.
	wake time.Duration
	// save is how often the position is saved, and merge how long other changes are collected.
	save, merge time.Duration
	// undo is how long something can be undone.
	undo time.Duration
}

var normalPace = pace{
	loading: 500 * time.Millisecond, tick: 5 * time.Second, ahead: time.Minute, begin: 20 * time.Second,
	late: 6 * time.Second, stall: 12 * time.Second, retry: 2 * time.Second, grace: 2 * time.Minute,
	recover: 12 * time.Second, wake: 20 * time.Second, save: 10 * time.Second, merge: 300 * time.Millisecond, undo: 40 * time.Second,
}

// Player is safe for concurrent use.
type Player struct {
	store     *store.Store
	house     *house.House
	media     Media
	log       *slog.Logger
	options   Options
	resolvers map[string]Resolver
	speed     float64
	pace      pace
	now       func() time.Time

	// base ends with Run. It carries what must go on when a request ends.
	base    context.Context
	end     context.CancelFunc
	running sync.WaitGroup
	changes chan struct{}
	saving  chan struct{}
	// unmeasured asks for the lengths of the songs in all queues.
	unmeasured chan struct{}

	// keeping is held while returning changes, so that the database gets the changes in the same order. It comes before mu.
	keeping sync.Mutex

	// mu guards the rest, and the fields of all streams. It is never held during requests or database work. The
	// house's methods that only look at its live state, and Own, are fine.
	mu      sync.Mutex
	streams []*stream
	parked  []*parked
	notices []model.Notice
	undos   []*undo
	actions []*action
	// suspended is true during a receiver test. With holds, it is only about to begin. room is how many streams can wait to be resumed.
	suspended, holds bool
	room             int
	// returning are the links that come back after a receiver test. It is nil if there are none, or when they are back.
	returning *comeback
	// interruptions are announcements that aren't over, and their traces that aren't gone.
	interruptions []*interruption
	// reserved are zones where something begins that new announcements must wait for.
	reserved []*reservation
	// arrivals counts requests, and asked has the last one for each zone.
	arrivals uint64
	asked    map[string]uint64
	// requests are those whose songs are being looked up, or that go on after that.
	requests []*request
	// chosen is when people last chose something for a zone. Automation doesn't count.
	chosen map[string]time.Time
	// told holds the last addresses that each receiver got from streams that ended or moved away.
	told map[string][]load
	// turn is closed and replaced when an action ends or a stream comes to rest.
	turn chan struct{}
	// unsaved holds the streams to save, by ID. The value says whether their songs changed, too.
	unsaved        map[string]bool
	noticesChanged bool
}

// parked is a stream that gave way. It has no goroutine.
type parked struct {
	*stream
	reason string
	at     time.Time
}

// New loads what played before the restart. Nothing happens until Run.
func New(ctx context.Context, options Options) (*Player, error) {
	p := &Player{
		store: options.Store, house: options.House, media: options.Media, log: options.Log, options: options,
		speed: max(options.Speed, 0), pace: normalPace, now: time.Now,
		changes: make(chan struct{}, 1), saving: make(chan struct{}, 1), turn: make(chan struct{}), unmeasured: make(chan struct{}, 1),
		told: map[string][]load{}, unsaved: map[string]bool{}, asked: map[string]uint64{}, chosen: map[string]time.Time{}, room: maxParked,
	}
	if p.speed == 0 {
		p.speed = 1
	}
	p.resolvers = p.builtIn()
	for kind, r := range options.Resolvers {
		p.resolvers[kind] = r
	}
	p.base, p.end = context.WithCancel(context.WithoutCancel(ctx))
	if err := p.load(ctx); err != nil {
		return nil, err
	}
	return p, nil
}

// Run plays until ctx ends. Receivers play on after that, and the next Run takes over again. The house must run, too.
func (p *Player) Run(ctx context.Context) {
	stop := context.AfterFunc(ctx, p.end)
	defer stop()
	var others sync.WaitGroup
	others.Go(p.report)
	others.Go(p.saveChanges)
	signal(p.unmeasured) // What played before the restart.
	others.Go(p.measure)
	p.mu.Lock()
	for _, s := range p.streams {
		p.goRun(func(ctx context.Context) { p.recover(ctx, s) })
	}
	for _, i := range p.interruptions {
		p.goRun(func(ctx context.Context) { p.recoverInterruption(ctx, i) })
	}
	p.mu.Unlock()
	for o := range p.house.Watch(p.base) { //nolint:contextcheck // It ends with ctx.
		p.observe(o)
	}
	p.running.Wait()
	others.Wait()
	p.awaitActions(ctx)
	p.flush() //nolint:contextcheck // It also saves after the end of ctx.
}

// maxUnwinding is how long the end of the program waits for actions.
const maxUnwinding = 5 * time.Second

// awaitActions gives actions that were canceled the time to leave zones in order, while the house still works.
func (p *Player) awaitActions(ctx context.Context) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), maxUnwinding)
	defer cancel()
	p.mu.Lock()
	defer p.mu.Unlock()
	for len(p.actions) > 0 {
		if p.waitTurn(ctx) != nil {
			return
		}
	}
}

// observe wakes the streams that a change of a receiver concerns.
func (p *Player) observe(o house.Observation) {
	p.mu.Lock()
	defer p.mu.Unlock()
	known := false
	for _, s := range p.streams {
		if slices.Contains(s.receivers(), o.ReceiverID) {
			signal(s.kick)
			known = known || s.route.ReceiverID == o.ReceiverID
		}
		known = known || s.recovering
	}
	if !known {
		p.welcomeBack(o)
	}
}

func (p *Player) goRun(f func(context.Context)) {
	if p.base.Err() == nil {
		p.running.Go(func() { f(p.base) })
	}
}

// changed never blocks.
func (p *Player) changed() { signal(p.changes) }

// report tells others about changes. Changes that come fast are merged.
func (p *Player) report() {
	for {
		select {
		case <-p.base.Done():
			return
		case <-p.changes:
			if p.options.OnChange != nil {
				p.options.OnChange()
			}
		}
	}
}

func signal(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

// turned wakes everyone who waits for an action to end or for a stream to rest. mu is held.
func (p *Player) turned() {
	close(p.turn)
	p.turn = make(chan struct{})
}

// at returns the stream that a receiver plays, or nil. mu is held.
func (p *Player) at(receiverID string) *stream {
	for _, s := range p.streams {
		if s.route.ReceiverID == receiverID {
			return s
		}
	}
	return nil
}

// find returns a stream by ID, or nil. mu is held.
func (p *Player) find(id string) *stream {
	for _, s := range p.streams {
		if s.id == id {
			return s
		}
	}
	return nil
}

// add starts to look after a stream. mu is held.
func (p *Player) add(s *stream) {
	s.kick = make(chan struct{}, 1)
	s.ctx, s.end = context.WithCancelCause(p.base)
	s.inherit(p.told[s.route.ReceiverID])
	p.streams = append(p.streams, s)
	p.save(s, true)
	signal(p.unmeasured)
	p.goRun(func(context.Context) { p.work(s) }) //nolint:contextcheck // The stream has its own.
	signal(s.kick)
	p.changed()
}

// drop ends a stream for a reason, which Wait returns. It doesn't touch the receiver. mu is held.
func (p *Player) drop(s *stream, reason error) {
	if !p.has(s) {
		return
	}
	p.streams = slices.DeleteFunc(p.streams, func(other *stream) bool { return other == s })
	p.told[s.route.ReceiverID] = s.sent
	if s.end != nil {
		s.end(reason)
	}
	p.unsaved[s.id] = false // Saving something that is gone deletes it.
	signal(p.saving)
	p.changed()
}

func (p *Player) has(s *stream) bool { return slices.Contains(p.streams, s) }

const (
	maxNotices = 20
	noticeAge  = 24 * time.Hour
)

// Levels of notices.
const (
	LevelInfo    = "info"
	LevelWarning = "warning"
	LevelError   = "error"
)

// Notify tells people about something that happened while nobody may have been looking.
func (p *Player) Notify(level, text string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.notify(level, text)
}

// notify is called with mu held.
func (p *Player) notify(level, text string) {
	// The same again only moves to the top.
	p.notices = slices.DeleteFunc(p.notices, func(n model.Notice) bool { return n.Text == text })
	p.notices = append(p.notices, model.Notice{ID: newID(), Level: level, Text: text, At: p.now()})
	if extra := len(p.notices) - maxNotices; extra > 0 {
		p.notices = slices.Delete(p.notices, 0, extra)
	}
	p.noticesChanged = true
	signal(p.saving)
	p.changed()
}

// DismissNotice removes a notice, or all if id is empty.
func (p *Player) DismissNotice(id string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	before := len(p.notices)
	p.notices = slices.DeleteFunc(p.notices, func(n model.Notice) bool { return id == "" || n.ID == id })
	if len(p.notices) == before && id != "" {
		return gone("dismiss a notice")
	}
	p.noticesChanged = true
	signal(p.saving)
	p.changed()
	return nil
}

func receiverOf(zoneID string) string {
	id, _, _ := strings.Cut(zoneID, ".")
	return id
}

func union(lists ...[]string) []string {
	var all []string
	for _, list := range lists {
		for _, id := range list {
			if !slices.Contains(all, id) {
				all = append(all, id)
			}
		}
	}
	return all
}

func without(list, removed []string) []string {
	return slices.DeleteFunc(slices.Clone(list), func(id string) bool { return slices.Contains(removed, id) })
}

func overlap(a, b []string) bool {
	return slices.ContainsFunc(a, func(id string) bool { return slices.Contains(b, id) })
}
