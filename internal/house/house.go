// Package house knows the receivers and zones, keeps track of what they do, and controls them.
//
// It enforces yamusi's main rule: zones that weren't selected never change without asking. An action
// that would change one returns a *model.Conflict, and is repeated with the ID of the chosen option.
//
// The parts, from the inside out:
//
//   - world.go is a picture of the house that can predict what a change does.
//   - plan.go and conflict.go decide what to change and what to ask. They only think.
//   - run.go and link.go carry out a plan, and deal with receivers that are slow, refuse, or vanish.
//   - device.go and poll.go talk to one receiver and keep its live state. discover.go finds receivers.
//   - connect.go, volume.go, sound.go, tuner.go, presets.go, sleep.go, saved.go, and player.go are what other packages call.
//
// House plays nothing by itself. It prepares a Route, and internal/player starts the music there.
package house

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/ethanpil/yamusi/internal/musiccast/events"
	"github.com/ethanpil/yamusi/internal/musiccast/upnp"
	"github.com/ethanpil/yamusi/internal/store"
)

// Finder finds receivers. It is a *upnp.Finder, except in tests.
type Finder interface {
	Search(ctx context.Context, wait time.Duration) ([]upnp.Device, error)
	Watch(ctx context.Context, found func(upnp.Device)) error
	Describe(ctx context.Context, host string) (upnp.Device, error)
}

// Options are what a House needs.
type Options struct {
	Store  *store.Store
	Finder Finder
	Log    *slog.Logger
	// Receivers are addresses with an optional port that are always added, even without Discovery.
	Receivers []string
	// Discovery looks for receivers on the network.
	Discovery bool
	// Events may be nil. Polling is enough, but slower. Run runs it.
	Events *events.Listener

	// OnChange reports that Receivers or Sources changed. It must return quickly.
	OnChange func()
	// OnPresets reports that presets in a receiver changed, for clients that show them. It must return quickly.
	OnPresets func()
	// OnSleep turns off zones whose sleep timer ended. If it is nil, the house does that alone, which
	// ends yamusi's music in zones that hear it from them. It returns the zones that didn't go off, to try them again.
	OnSleep func(ctx context.Context, zoneIDs []string) (failed []string)
	// SongEnds returns when the songs end for which sleep timers wait. It leaves out zones that hear nothing with an end,
	// and those whose song is over. They go off at once. If it is nil, no timer waits.
	SongEnds func(zoneIDs []string) map[string]time.Time
	// OnTimers reports that people set or ended sleep timers. It must return quickly. It may be nil.
	OnTimers func()

	// Speed makes the house look at receivers this many times more often, for simulated ones. The default is 1.
	Speed float64
}

// pace is how patient the house is. Only tests change it.
type pace struct {
	// active and idle are the times between polls, with and without a zone that is on.
	active, idle time.Duration
	// retry is the wait after a receiver didn't answer. It doubles up to retryMax.
	retry, retryMax time.Duration
	// silence is how long a receiver may take connections without answering before it counts as offline.
	// Reading a menu blocks a receiver for up to 30 seconds.
	silence time.Duration
	// fresh is how old the live state may be when an action is planned. It only saves a second look in the same action:
	// somebody can have used a remote control since the last poll.
	fresh time.Duration
	// look limits how long an action waits for the current state of a receiver.
	look time.Duration
	// step is the wait between two looks at a receiver that is changing.
	step time.Duration
	// react is how long a receiver may take to do something simple, power to wake up, and link to link.
	react, power, link time.Duration
	// search is the time between searches while a receiver is missing, and searchIdle otherwise.
	search, searchIdle time.Duration
	// locate is the wait after a receiver's UPnP service wasn't found.
	locate time.Duration
	// oldGroup is how long groups from before a restart may stay silent. The player may still take over music that
	// plays on.
	oldGroup time.Duration
}

var normalPace = pace{
	active: 5 * time.Second, idle: 10 * time.Second,
	retry: 2 * time.Second, retryMax: time.Minute, silence: 40 * time.Second,
	fresh: 250 * time.Millisecond, look: 4 * time.Second, step: 250 * time.Millisecond,
	react: 5 * time.Second, power: 20 * time.Second, link: 30 * time.Second,
	search: time.Minute, searchIdle: 10 * time.Minute, locate: 2 * time.Minute, oldGroup: 15 * time.Second,
}

// faster shortens what is only there to spare real receivers. Limits for slow ones stay.
func (p pace) faster(by float64) pace {
	if by <= 0 {
		return p
	}
	for _, wait := range []*time.Duration{&p.active, &p.idle, &p.retry, &p.retryMax, &p.fresh, &p.step} {
		*wait = time.Duration(float64(*wait) / by)
	}
	return p
}

// House is safe for concurrent use.
type House struct {
	store   *store.Store
	finder  Finder
	log     *slog.Logger
	options Options
	pace    pace
	now     func() time.Time

	// base ends with Run. It carries what must go on when a request ends.
	base    context.Context
	end     context.CancelFunc
	running sync.WaitGroup
	// changes wakes the goroutine that reports changes, and sleepers the one with the sleep timers.
	changes, sleepers chan struct{}
	// saving holds a token while the memory is written, and adopting while a receiver is added. reporting is held while
	// a report is saved or a receiver removed, so that a late report doesn't bring it back.
	saving, adopting, reporting token
	// reloading is held while settings are read, so that older ones can't replace newer ones.
	reloading token

	// mu guards the rest, including the fields of devices that say so. It is never held during requests
	// or database work.
	mu       sync.Mutex
	devices  []*device
	memory   memory
	actions  map[*action]struct{}
	balances map[string]*balance
	watchers map[*watcher]struct{}
	// owned are the receivers whose network player has yamusi's music, also if it is paused.
	owned map[string]bool
	// removed are the receivers that people removed since the start.
	removed map[string]bool
	// drowsy holds the last sleep timer of each zone whose time was up, because it stays in memory until the zone is off.
	drowsy map[string]time.Time
	gate   gate
}

// memory is what the house must know after a restart.
type memory struct {
	// Groups are the IDs of the groups that yamusi made.
	Groups []string `json:"groups,omitempty"`
	// Party lists the receivers on which yamusi turned party mode on.
	Party []string `json:"party,omitempty"`
	// Earlier holds the inputs of zones before yamusi linked them.
	Earlier map[string]string `json:"earlier,omitempty"`
	// Woken are the zones that yamusi turned on and that still follow Main or another receiver.
	Woken []string `json:"woken,omitempty"`
	// Sleep is when to turn zones off.
	Sleep map[string]time.Time `json:"sleep,omitempty"`
	// SleepSongs holds the zones that hear their song to the end after that time. Each has a time in Sleep, too.
	SleepSongs map[string]songWait `json:"sleepSongs,omitempty"`
	// Forgotten are receivers that people removed, so that discovery doesn't bring them back.
	Forgotten []string `json:"forgotten,omitempty"`
}

var memorySetting = store.Setting[memory]{Key: "house.memory"}

func (m memory) clone() memory {
	m.Groups, m.Party, m.Forgotten = slices.Clone(m.Groups), slices.Clone(m.Party), slices.Clone(m.Forgotten)
	m.Woken = slices.Clone(m.Woken)
	m.Earlier, m.Sleep, m.SleepSongs = maps.Clone(m.Earlier), maps.Clone(m.Sleep), maps.Clone(m.SleepSongs)
	if m.Earlier == nil {
		m.Earlier = map[string]string{}
	}
	if m.Sleep == nil {
		m.Sleep = map[string]time.Time{}
	}
	if m.SleepSongs == nil {
		m.SleepSongs = map[string]songWait{}
	}
	return m
}

// New loads the known receivers. They count as offline until Run has reached them.
func New(ctx context.Context, options Options) (*House, error) {
	h := &House{
		store: options.Store, finder: options.Finder, log: options.Log, options: options,
		pace: normalPace.faster(options.Speed), now: time.Now,
		changes: make(chan struct{}, 1), sleepers: make(chan struct{}, 1),
		saving: newToken(), adopting: newToken(), reporting: newToken(), reloading: newToken(),
		actions: map[*action]struct{}{}, balances: map[string]*balance{}, watchers: map[*watcher]struct{}{},
		owned: map[string]bool{}, removed: map[string]bool{}, drowsy: map[string]time.Time{}, gate: newGate(),
	}
	h.base, h.end = context.WithCancel(context.WithoutCancel(ctx))
	saved, err := memorySetting.Get(ctx, h.store)
	if err != nil {
		// Losing it is no reason to stay off.
		h.log.Warn("couldn't read what receivers did before the restart", "error", err)
	}
	h.memory = saved.clone()
	known, err := h.store.Receivers(ctx)
	if err != nil {
		return nil, err
	}
	for _, r := range known {
		h.devices = append(h.devices, h.newDevice(r))
	}
	return h, nil
}

// Run keeps the live state up to date until ctx ends. Then it ends the actions that are still running.
func (h *House) Run(ctx context.Context) {
	stop := context.AfterFunc(ctx, h.end)
	defer stop()
	h.mu.Lock()
	devices := slices.Clone(h.devices)
	h.mu.Unlock()
	for _, d := range devices {
		h.start(d)
	}
	h.goRun(h.report)
	h.goRun(h.runSleepTimers)
	h.goRun(h.tidy)
	h.discover()
	if h.options.Events != nil {
		h.goRun(func(ctx context.Context) { h.options.Events.Run(ctx, h.handleEvent) })
	}
	<-ctx.Done()
	h.end()
	h.running.Wait()
}

func (h *House) goRun(f func(context.Context)) {
	h.running.Go(func() { f(h.base) })
}

// report tells others about changes. Changes that come fast are merged.
func (h *House) report(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-h.changes:
		}
		h.notifyWatchers()
		if h.options.OnChange != nil {
			h.options.OnChange()
		}
	}
}

// changed never blocks.
func (h *House) changed() { signal(h.changes) }

func signal(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

// remember changes what survives a restart. It also completes if ctx ends. change runs with mu held.
func (h *House) remember(ctx context.Context, change func(*memory)) {
	h.mu.Lock()
	next := h.memory.clone()
	change(&next)
	same := next.equal(h.memory)
	h.memory = next
	h.mu.Unlock()
	if same {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if h.saving.take(ctx) != nil {
		return
	}
	defer h.saving.release()
	// Another change may have come in between, and it may already be saved. The latest is always right.
	h.mu.Lock()
	next = h.memory
	h.mu.Unlock()
	if err := memorySetting.Set(ctx, h.store, next); err != nil {
		h.log.Warn("couldn't save what receivers do for the next start", "error", err)
	}
}

func (m memory) equal(o memory) bool {
	return slices.Equal(m.Groups, o.Groups) && slices.Equal(m.Party, o.Party) && slices.Equal(m.Forgotten, o.Forgotten) &&
		slices.Equal(m.Woken, o.Woken) &&
		maps.Equal(m.Earlier, o.Earlier) && maps.EqualFunc(m.Sleep, o.Sleep, time.Time.Equal) &&
		maps.EqualFunc(m.SleepSongs, o.SleepSongs, songWait.equal)
}

// add and remove keep a list free of repeats.
func add(list []string, id string) []string    { return union(list, []string{id}) }
func remove(list []string, id string) []string { return without(list, []string{id}) }

// token is a lock whose wait can be canceled.
type token chan struct{}

func newToken() token { return make(token, 1) }

func (t token) take(ctx context.Context) error {
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	select {
	case t <- struct{}{}:
		return nil
	case <-ctx.Done():
		return context.Cause(ctx)
	}
}

func (t token) release() { <-t }

func pause(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return context.Cause(ctx)
	}
}

// invalid is an error whose text the API shows. It starts in lower case and has no final period.
func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", store.ErrInvalid, fmt.Sprintf(format, args...))
}
