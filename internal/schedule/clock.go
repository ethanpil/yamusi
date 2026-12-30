package schedule

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
	"github.com/ethanpil/yamusi/internal/player"
	"github.com/ethanpil/yamusi/internal/store"
)

const (
	// maxLate is how late a schedule may start. A start that is missed by more is only reported.
	maxLate = 5 * time.Minute
	// maxWait is how long a start waits for some of its receivers, such as after a power failure. If none is there, it
	// waits until maxLate.
	maxWait = time.Minute
	// calm and busy are the times between two looks at the clock. A timer alone would come late, because it stands still
	// while the computer sleeps, and knows nothing of a clock that is set.
	calm = 10 * time.Second
	busy = 2 * time.Second
	// farBehind is how far back a clock must jump so that starts happen a second time. It must stay there for
	// staysBehind, because some computers begin with an old time until they reach a time server.
	farBehind   = time.Hour
	staysBehind = 10 * time.Minute
)

// Run starts and ends schedules until ctx ends. The player must run at least as long.
func (s *Service) Run(ctx context.Context) {
	defer func() {
		s.end()
		s.jobs.Wait()
		s.watchers.Wait()
	}()
	for {
		s.tick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
		case <-time.After(s.pause()):
		}
	}
}

// pause returns how long to wait until the next look at the clock.
func (s *Service) pause() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	now, wait := s.now(), calm
	if len(s.runs)+len(s.waiting)+len(s.held)+len(s.occupied) > 0 {
		wait = busy
	}
	for _, one := range s.items {
		if one.Plan.Enabled {
			if next, ok := newTiming(one.Plan, 0).next(later(one.HandledAt, now), s.Location); ok {
				wait = min(wait, next.start.Sub(now))
			}
		}
	}
	for _, r := range s.runs {
		if r.End.After(now) {
			wait = min(wait, r.End.Sub(now))
		}
	}
	return max(wait, 10*time.Millisecond)
}

// tick does what is due now. Starts and ends go on by themselves, as jobs.
func (s *Service) tick(ctx context.Context) {
	if s.clock.take(ctx) != nil {
		return
	}
	defer s.clock.release()
	s.checkClock(ctx)
	due := s.due(ctx)
	// Only runs that stand still now fit the state that is read next. The others would seem to be changed by people.
	s.mu.Lock()
	runs := slices.DeleteFunc(slices.Clone(s.runs), func(r *run) bool { return r.working })
	s.mu.Unlock()
	if len(due)+len(runs) == 0 {
		return
	}
	state, err := s.State(ctx)
	if err != nil {
		s.Log.Error("couldn't look after schedules", "error", err)
		return
	}
	house := newSnapshot(state)
	// Starts come first. Then, zones that go from one schedule to the next don't turn off in between.
	behind := map[string]bool{}
	for _, d := range due {
		s.startDue(ctx, d, house, behind)
	}
	for _, r := range runs {
		s.lookAfter(r, house, behind) //nolint:contextcheck // It goes on after ctx, until the service ends.
	}
}

type dueStart struct {
	store.Schedule
	occurrence
}

// due returns the schedules to start now, and reports the ones that yamusi missed.
func (s *Service) due(ctx context.Context) []dueStart {
	var list []dueStart
	now := s.now()
	for _, one := range s.others("") {
		if !one.Plan.Enabled {
			continue
		}
		t := newTiming(one.Plan, 0)
		var start *occurrence
		var last occurrence
		handled, missed := false, 0
		s.mu.Lock()
		held := s.held[one.ID]
		s.mu.Unlock()
		for o, ok := t.next(one.HandledAt, s.Location); ok && !o.start.After(now); o, ok = t.next(o.start, s.Location) {
			switch {
			case dateOf(o.day).Format(time.DateOnly) == one.Skip:
				handled = true
			case now.Sub(held.until(o)) > maxLate || !o.end.IsZero() && !o.end.After(now):
				handled, last = true, o
				missed++
			default:
				start = &o
				continue
			}
			if !s.handled(ctx, one, o) {
				return nil // Without a note, it could start again and again.
			}
		}
		if start != nil {
			list = append(list, dueStart{one, *start})
		}
		if missed > 0 {
			s.reportMissed(one, last, missed)
		}
		if handled {
			s.changed()
		}
	}
	slices.SortStableFunc(list, func(a, b dueStart) int {
		if x, y := isAnnouncement(a.Plan.Item), isAnnouncement(b.Plan.Item); x != y {
			if x { // It interrupts the music that starts at the same time.
				return 1
			}
			return -1
		}
		return a.start.Compare(b.start)
	})
	return list
}

func isAnnouncement(item *model.PlayItem) bool { return item != nil && item.Kind == kindAnnouncement }

// handled notes that a start is done, so that it never happens twice. What runs once is off afterwards. It returns false if
// that didn't work, or if the schedule isn't as it was anymore, because people and restores can change it at any time. Then
// the next look at the clock decides again.
func (s *Service) handled(ctx context.Context, was store.Schedule, o occurrence) bool {
	stale := false
	_, err := s.modify(ctx, was.ID, func(one *store.Schedule) {
		if stale = !one.HandledAt.Before(o.start) || !reflect.DeepEqual(one.Plan, was.Plan); stale {
			return
		}
		one.HandledAt = later(one.HandledAt, o.start)
		if one.Skip == dateOf(o.day).Format(time.DateOnly) {
			one.Skip = ""
		}
		if one.Plan.Date != "" {
			one.Plan.Enabled = false
		}
	})
	if err != nil {
		s.Log.Error("couldn't save the time of a schedule", "error", err)
	}
	return err == nil && !stale
}

// attempt is what a start saves before it does anything. If the program ends before the music plays, even without a chance
// to say so, the next one starts the schedule again. After maxLate, that is a missed start, so it can't go on forever.
type attempt struct {
	Start time.Time
	// HandledAt and Enabled are what the schedule had before.
	HandledAt time.Time
	Enabled   bool
	// Zones are how the zones were, because the start can have changed them.
	Zones map[string]zoneBefore
}

type zoneBefore struct {
	On     bool
	Volume int
}

// try notes that a start begins. house is how the zones are now. The run gets the same ID, and so takes the place of the attempt.
func (s *Service) try(ctx context.Context, id string, d dueStart, house snapshot) {
	one := &attempt{Start: d.start, HandledAt: d.HandledAt, Enabled: d.Plan.Enabled, Zones: map[string]zoneBefore{}}
	for zone, z := range house.zones {
		if z.online {
			one.Zones[zone] = zoneBefore{z.Power, z.Volume}
		}
	}
	s.mu.Lock()
	if before, again := s.tried[d.ID]; again && before.Start.Equal(d.start) && len(before.Zones) > 0 { // It has changed the zones already.
		one.Zones = before.Zones
	}
	s.mu.Unlock()
	state, err := json.Marshal(run{ScheduleID: d.ID, Attempt: one})
	if err == nil {
		err = s.Store.SaveScheduleRun(context.WithoutCancel(ctx), id, state)
	}
	if err != nil {
		s.Log.Error("couldn't save the start of a schedule", "error", err)
	}
}

// tryAgain makes a schedule due again whose start didn't finish before the program ended.
func (s *Service) tryAgain(ctx context.Context, r *run) error {
	_, err := s.modify(ctx, r.ScheduleID, func(one *store.Schedule) {
		if one.HandledAt.Equal(later(r.Attempt.HandledAt, r.Attempt.Start)) { // Otherwise, it was edited.
			one.HandledAt, one.Plan.Enabled = r.Attempt.HandledAt, r.Attempt.Enabled
		}
	})
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	s.tried[r.ScheduleID] = r.Attempt
	return s.Store.SaveScheduleRun(ctx, r.id, nil)
}

func (s *Service) reportMissed(one store.Schedule, last occurrence, times int) {
	s.mu.Lock()
	_, waited := s.waiting[one.ID]
	held := s.held[one.ID].start.Equal(last.start)
	delete(s.waiting, one.ID)
	delete(s.held, one.ID)
	s.mu.Unlock()
	name := model.Isolated(one.Plan.Name)
	at := last.start.In(s.Location).Format("Monday, January 2, at 3:04 PM")
	switch {
	case held && !last.end.IsZero() && !s.now().Before(last.end):
		s.Player.Notify(player.LevelWarning, name+" couldn't start. An announcement played until its end time.")
	case waited:
		s.Player.Notify(player.LevelWarning, name+" couldn't start. Check the power and network of its zones.")
	case times == 1:
		s.Player.Notify(player.LevelWarning, fmt.Sprintf("Yamusi missed %s on %s.", name, at))
	default:
		s.Player.Notify(player.LevelWarning, fmt.Sprintf("Yamusi missed %s %d times, last on %s.", name, times, at))
	}
}

// startDue starts a schedule, unless it has to wait for its receivers, for another schedule on the same ones, or for an
// announcement. Then it stays due, and the next look at the clock decides again with what is true by then. behind collects the
// players of starts that wait for announcements.
func (s *Service) startDue(ctx context.Context, d dueStart, house snapshot, behind map[string]bool) {
	what, err := s.contents(ctx, d.Plan) // start reports a problem with it.
	if err == nil && !s.ready(d.ID, what.zones, house) {
		return
	}
	players := s.players(what.zones)
	if s.isOccupied(players, true) {
		return
	}
	again := !isAnnouncement(d.Plan.Item) // Announcements clean up after a crash themselves, and wait for each other.
	begin := func() {}
	if again && err == nil {
		now, chosen, free, ok := s.reserve(ctx, d, what.zones, players, behind)
		if !ok {
			return
		}
		house, begin = now, free
		if what.zones, what.without = s.untouched(what.zones, chosen, now); len(what.zones) == 0 && len(what.without) > 0 {
			err = player.ErrSuperseded
		}
	}
	s.mu.Lock()
	id := cmp.Or(s.begun[d.ID], newID())
	s.begun[d.ID] = id
	s.mu.Unlock()
	if again {
		s.try(ctx, id, d, house) // First, or a crash right now would lose the start.
	}
	if !s.handled(ctx, d.Schedule, d.occurrence) {
		if again { // If that fails, too, the next try writes over it. A leftover would start the schedule twice.
			s.clearAttempt(ctx, id)
		}
		begin()
		return
	}
	s.mu.Lock()
	delete(s.begun, d.ID)
	delete(s.waiting, d.ID)
	delete(s.held, d.ID)
	s.mu.Unlock()
	free := s.occupy(players, !again)
	s.jobs.Go(func() {
		defer free()
		defer begin()
		if err == nil {
			var out *player.Outcome
			out, err = s.start(s.base, id, d.Schedule, what, d.occurrence, resolveAuto, false) //nolint:contextcheck // It goes on after ctx, until the service ends.
			if out == nil && errors.Is(err, context.Canceled) {
				return // The next start of the program tries again.
			}
		}
		if again && !s.isRunning(id) {
			s.clearAttempt(ctx, id)
		}
		s.reportStart(d.Plan.Name, err)
		s.changed()
	})
}

// hold is a start that waits for announcements.
type hold struct {
	// start is the planned one, and seen when it last had to wait.
	start, seen time.Time
}

// until returns when a start could have happened at the earliest, because waiting for announcements doesn't make it late.
func (h hold) until(o occurrence) time.Time {
	if h.start.Equal(o.start) {
		return h.seen
	}
	return o.start
}

// reserve lets announcements in the zones end first, or the music would cut them off. All zones wait, so that they start
// together. What was planned for later on the same players stays behind it. If ok is true, new announcements wait until free is
// called, now is how the zones are, and chosen are all zones for which people chose something after the planned start.
func (s *Service) reserve(ctx context.Context, d dueStart, zones []string, players, behind map[string]bool) (
	now snapshot, chosen []string, free func(), ok bool,
) {
	if !share(behind, players) {
		chosen, free, ok = s.Player.Reserve(zones, d.start)
	}
	if !ok {
		maps.Copy(behind, players)
		s.mu.Lock()
		s.held[d.ID] = hold{d.start, s.now()}
		s.mu.Unlock()
		return snapshot{}, nil, nil, false
	}
	state, err := s.State(ctx) // Only now, because an announcement could have changed the zones until a moment ago.
	if err != nil {
		s.Log.Error("couldn't look at the zones of a schedule", "error", err)
		free()
		return snapshot{}, nil, nil, false
	}
	return newSnapshot(state), chosen, free, true
}

// untouched splits zones into those where a schedule can start, and those that people use for what they chose after the planned
// start. Zones of the same receiver can't play two things from the network, so they count, too, as do those whose input people
// hear from another receiver. If people hear what Main does, that can be because of Main, such as in party mode.
func (s *Service) untouched(zones, chosen []string, now snapshot) (left, used []string) {
	for _, id := range zones {
		one := now.zones[id]
		main := now.zones[one.ReceiverID+"."+yxc.ZoneMain]
		if slices.ContainsFunc(chosen, func(other string) bool {
			their := now.zones[other]
			switch {
			case other == id:
				return true
			case one.ReceiverID != their.ReceiverID:
				source, _, isInput := strings.Cut(their.StreamID, ".") // Music from yamusi has no receiver, and can go on without it.
				return isInput && source == one.ReceiverID && their.Power && (one.StreamID == their.StreamID || now.network(their.StreamID))
			case !share(s.players([]string{id}), s.players([]string{other})):
				return false
			}
			if other == main.ID && one.FollowsMain {
				return true
			}
			return their.Power && their.StreamID != "" &&
				(other != main.ID && their.StreamID == main.StreamID || now.network("."+their.Input) ||
					slices.Contains([]string{yxc.InputMCLink, yxc.InputMainSync}, their.Input))
		}) {
			used = append(used, id)
		} else {
			left = append(left, id)
		}
	}
	return left, used
}

// ready reports whether the receivers of the zones are there, or were waited for long enough.
func (s *Service) ready(id string, zones []string, house snapshot) bool {
	known, online := 0, 0
	for _, zone := range zones {
		if z, ok := house.zones[zone]; ok {
			known++
			if z.online {
				online++
			}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	since, waits := s.waiting[id]
	if online == known || online > 0 && waits && now.Sub(since) >= maxWait {
		return true
	}
	if !waits {
		s.waiting[id] = now
	}
	return false
}

// occupation is a set of players that a start or an end works on.
type occupation struct {
	players map[string]bool
	// announces is true for an announcement. It can wait minutes for others before it begins.
	announces bool
}

// occupy keeps due starts and ends away from players until free is called.
func (s *Service) occupy(players map[string]bool, announces bool) (free func()) {
	o := &occupation{players, announces}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.occupied[o] = struct{}{}
	return func() {
		s.mu.Lock()
		delete(s.occupied, o)
		s.mu.Unlock()
		s.changed()
	}
}

// isOccupied reports whether something else works on players. Starts don't count announcements: they queue in the player, and
// Reserve knows about them.
func (s *Service) isOccupied(players map[string]bool, starts bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for o := range s.occupied {
		if share(o.players, players) && !(starts && o.announces) {
			return true
		}
	}
	return false
}

// checkClock notices a clock that was set back by a lot. Otherwise, schedules would do nothing until it shows the time of
// their last start again, which can take years.
func (s *Service) checkClock(ctx context.Context) {
	now := s.now()
	ahead := func(at time.Time) bool { return at.Sub(now) > farBehind }
	s.mu.Lock()
	var ids []string
	for _, one := range s.items {
		if ahead(one.HandledAt) {
			ids = append(ids, one.ID)
		}
	}
	behind := len(ids) > 0
	for _, r := range s.runs {
		behind = behind || ahead(r.Start)
	}
	switch {
	case !behind:
		s.behind = time.Time{}
	case s.behind.IsZero() || now.Before(s.behind):
		s.behind = now
	}
	if !behind || now.Sub(s.behind) < staysBehind {
		s.mu.Unlock()
		return
	}
	for _, r := range s.runs {
		if ahead(r.Start) {
			r.shift(now.Sub(r.Start))
		}
	}
	s.mu.Unlock()
	s.Log.Info("the clock was set back, so schedules start again from now on")
	for _, id := range ids {
		if _, err := s.modify(ctx, id, func(one *store.Schedule) { one.HandledAt = now }); err != nil {
			s.Log.Error("couldn't save the time of a schedule", "error", err)
		}
	}
}
