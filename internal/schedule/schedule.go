// Package schedule starts music, scenes, and announcements at the times that people chose, and ends them again.
//
//   - timing.go calculates when schedules run, and whether two of them overlap.
//   - check.go decides what can be saved.
//   - schedule.go is what the API calls.
//   - clock.go looks at the clock and starts what is due. It never relies on a timer alone: computers sleep, and clocks jump.
//   - start.go starts a schedule, and run.go looks after it until it ends.
//   - backup.go is the part in backups.
package schedule

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/player"
	"github.com/ethanpil/yamusi/internal/store"
)

// Player is what schedules need of the player. It is a *player.Player, except in tests.
type Player interface {
	Play(ctx context.Context, req player.PlayRequest) (*player.Outcome, error)
	Stop(ctx context.Context, req player.StopRequest) (*player.Outcome, error)
	SetRepeat(e player.Edit, mode string) error
	Wait(ctx context.Context, streamID string) error
	// Reserve returns false while an announcement is on its way in the zones. Otherwise, it keeps new ones waiting until free is
	// called. chosen are all zones for which people chose something after since.
	Reserve(zoneIDs []string, since time.Time) (chosen []string, free func(), ok bool)
	Name(ctx context.Context, item model.PlayItem) (string, error)
	CheckZones(ctx context.Context, item model.PlayItem, name string, zoneIDs []string) error
	Notify(level, text string)
}

var _ Player = (*player.Player)(nil)

// House is what schedules need of the house. It is a *house.House, except in tests.
type House interface {
	Zone(id string) (model.Zone, error)
	SetVolume(ctx context.Context, zoneID string, percent int) error
	SetMute(ctx context.Context, zoneIDs []string, on bool) error
}

// Scenes runs scenes. A scene.Runner is one.
type Scenes interface {
	Run(ctx context.Context, id, resolve string, without ...string) (*player.Outcome, error)
	Zones(ctx context.Context, id string) ([]string, error)
	// Content is what a scene starts, or nil if it leaves the music alone.
	Content(ctx context.Context, id string) (*model.PlayItem, error)
}

// Announcements plays announcements.
type Announcements interface {
	// Announce plays a saved announcement in zones. It returns when the zones are ready, and the rest goes on by itself.
	Announce(ctx context.Context, id string, zoneIDs []string, resolve string) (*player.Outcome, error)
}

// Options are what the service needs.
type Options struct {
	Store         *store.Store
	Player        Player
	House         House
	Scenes        Scenes
	Announcements Announcements
	// State returns the live state.
	State func(ctx context.Context) (model.State, error)
	Log   *slog.Logger
	// Location is the time zone of the schedules. The default is the computer's.
	Location *time.Location
	// OnChange is called when a schedule changed, started, or ended.
	OnChange func()
}

// Service looks after schedules. It is safe for concurrent use.
type Service struct {
	Options
	now func() time.Time

	// base ends with Run.
	base context.Context
	end  context.CancelFunc
	// jobs are starts and ends, and watchers wait for music to end.
	jobs, watchers sync.WaitGroup
	// wake makes the clock look again at once.
	wake chan struct{}
	// editing is held while a schedule is checked and saved, so that two that overlap can't slip in together. saving is
	// only held for the change itself, because the clock needs it, too.
	editing, saving sync.Mutex
	// savingRuns keeps the runs in the database in order.
	savingRuns sync.Mutex
	// clock is held during each look at the clock, and by Pause.
	clock token

	// mu guards the rest. It is never held during requests or database work.
	mu    sync.Mutex
	items []store.Schedule
	runs  []*run
	// waiting has the schedules that wait for their receivers, and since when.
	waiting map[string]time.Time
	// held are the starts, by schedule, that wait for announcements. They stay due.
	held map[string]hold
	// occupied are the players of starts and ends that are happening right now.
	occupied map[*occupation]struct{}
	// tried are the starts, by schedule, that the last program couldn't finish.
	tried map[string]*attempt
	// begun are the IDs, by schedule, of starts that couldn't be noted. The next try takes the same one.
	begun map[string]string
	// behind is since when the clock shows a time long before the last start. It is zero if it doesn't.
	behind time.Time
}

// New loads the schedules. Nothing happens until Run.
func New(ctx context.Context, o Options) (*Service, error) {
	s := &Service{
		Options: o, wake: make(chan struct{}, 1), waiting: map[string]time.Time{}, held: map[string]hold{}, occupied: map[*occupation]struct{}{},
		tried: map[string]*attempt{}, begun: map[string]string{}, clock: make(token, 1),
		// Without the monotonic clock, which stops while the computer sleeps.
		now: func() time.Time { return time.Now().Round(0) },
	}
	s.Location = cmp.Or(o.Location, time.Local)
	s.base, s.end = context.WithCancel(context.WithoutCancel(ctx))
	var err error
	if s.items, err = s.Store.Schedules(ctx); err != nil {
		return nil, err
	}
	saved, err := s.Store.ScheduleRuns(ctx)
	if err != nil {
		return nil, err
	}
	for id, state := range saved {
		r := &run{id: id, saved: string(state)}
		if err := json.Unmarshal(state, r); err != nil {
			s.Log.Warn("couldn't read what a schedule did before the restart", "error", err)
			continue
		}
		if r.Attempt == nil {
			s.runs = append(s.runs, r)
		} else if err := s.tryAgain(ctx, r); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// changed tells clients and the clock. It never blocks.
func (s *Service) changed() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
	if s.OnChange != nil {
		s.OnChange()
	}
}

// Now is the time on the clock that schedules follow.
func (s *Service) Now() time.Time { return s.now().In(s.Location) }

// find returns a schedule, or store.ErrNotFound.
func (s *Service) find(id string) (store.Schedule, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, one := range s.items {
		if one.ID == id {
			return one, nil
		}
	}
	return store.Schedule{}, store.ErrNotFound
}

// others returns the schedules besides one.
func (s *Service) others(id string) []store.Schedule {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(s.items), func(one store.Schedule) bool { return one.ID == id })
}

// List returns the schedules by the time of day at which they start.
func (s *Service) List(ctx context.Context) ([]model.Schedule, error) {
	return s.describeAll(ctx, s.byStart())
}

// Search returns the schedules whose names match a text, the best first and up to limit, and how many match.
func (s *Service) Search(ctx context.Context, text string, limit int) (model.Page[model.Schedule], error) {
	found := store.Named(s.byStart(), text, limit, func(one store.Schedule) string { return one.Plan.Name })
	list, err := s.describeAll(ctx, found.Items)
	return model.Page[model.Schedule]{Items: list, Total: found.Total}, err
}

func (s *Service) byStart() []store.Schedule {
	items := s.others("")
	slices.SortStableFunc(items, func(a, b store.Schedule) int {
		return cmp.Or(strings.Compare(a.Plan.Start, b.Plan.Start), strings.Compare(a.Plan.Name, b.Plan.Name))
	})
	return items
}

func (s *Service) describeAll(ctx context.Context, items []store.Schedule) ([]model.Schedule, error) {
	list := make([]model.Schedule, len(items))
	for i, one := range items {
		var err error
		if list[i], err = s.describe(ctx, one); err != nil {
			return nil, err
		}
	}
	return list, nil
}

// Get returns a schedule.
func (s *Service) Get(ctx context.Context, id string) (model.Schedule, error) {
	one, err := s.find(id)
	if err != nil {
		return model.Schedule{}, err
	}
	return s.describe(ctx, one)
}

func (s *Service) describe(ctx context.Context, one store.Schedule) (model.Schedule, error) {
	out := model.Schedule{ID: one.ID, SchedulePlan: one.Plan}
	var err error
	if out.ItemName, err = s.currentName(ctx, one); errors.Is(err, store.ErrNotFound) {
		out.ItemName, out.Missing, err = one.Label, true, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.runs {
		if r.ScheduleID == one.ID && !r.Leftover {
			out.Running, out.EndsAt = true, s.local(r.End)
		}
	}
	if !one.Plan.Enabled {
		return out, err
	}
	t := newTiming(one.Plan, 0)
	next, ok := t.next(later(one.HandledAt, s.now()), s.Location)
	if ok && one.Skip == dateOf(next.day).Format(time.DateOnly) {
		out.Skipped = s.local(next.start)
		next, ok = t.next(next.start, s.Location)
	}
	if ok {
		out.Next, out.NextEnd = s.local(next.start), s.local(next.end)
	}
	return out, err
}

func (s *Service) local(at time.Time) *time.Time {
	if at.IsZero() {
		return nil
	}
	at = at.In(s.Location)
	return &at
}

// Create saves a new schedule.
func (s *Service) Create(ctx context.Context, plan model.SchedulePlan) (model.Schedule, error) {
	s.editing.Lock()
	defer s.editing.Unlock()
	one, err := s.check(ctx, plan, store.Schedule{})
	if err != nil {
		return model.Schedule{}, err
	}
	s.saving.Lock()
	one.HandledAt = s.now()
	if one, err = s.Store.CreateSchedule(ctx, one); err == nil {
		s.mu.Lock()
		s.items = append(s.items, one)
		s.mu.Unlock()
	}
	s.saving.Unlock()
	if err != nil {
		return model.Schedule{}, err
	}
	s.changed()
	return s.describe(ctx, one)
}

// Update replaces a schedule. If it runs, a new end counts at once, and the rest from the next time on.
func (s *Service) Update(ctx context.Context, id string, plan model.SchedulePlan) (model.Schedule, error) {
	return s.update(ctx, id, func(model.SchedulePlan) model.SchedulePlan { return plan })
}

// SetEnabled turns a schedule on or off. If it runs, it goes on until its end.
func (s *Service) SetEnabled(ctx context.Context, id string, on bool) (model.Schedule, error) {
	return s.update(ctx, id, func(plan model.SchedulePlan) model.SchedulePlan {
		plan.Enabled = on
		return plan
	})
}

func (s *Service) update(ctx context.Context, id string, change func(model.SchedulePlan) model.SchedulePlan) (model.Schedule, error) {
	s.editing.Lock()
	defer s.editing.Unlock()
	old, err := s.find(id)
	if err != nil {
		return model.Schedule{}, err
	}
	checked, err := s.check(ctx, change(old.Plan), old)
	if err != nil {
		return model.Schedule{}, err
	}
	newEnd, moved := false, false
	one, err := s.modify(ctx, id, func(one *store.Schedule) {
		was, is := one.Plan, checked.Plan
		same := sameTimes(was, is)
		if same && is.Date != "" && old.Plan.Enabled && !was.Enabled {
			is.Enabled = false // It started just now.
		}
		if moved = !same || !was.Enabled || !is.Enabled; moved {
			one.HandledAt, one.Skip = s.now(), "" // It must not start for a time before this change.
		}
		newEnd = same && (was.End != is.End || was.Length != is.Length)
		one.Plan, one.Label = is, checked.Label
	})
	if err != nil {
		return model.Schedule{}, err
	}
	s.mu.Lock()
	delete(s.waiting, id)
	if moved {
		delete(s.held, id)
	}
	s.mu.Unlock()
	if newEnd {
		s.moveEnd(one)
	}
	s.changed()
	return s.describe(ctx, one)
}

// modify changes a schedule and saves it. The clock and people can both do that, so it always starts from the latest.
func (s *Service) modify(ctx context.Context, id string, change func(*store.Schedule)) (store.Schedule, error) {
	s.saving.Lock()
	defer s.saving.Unlock()
	one, err := s.find(id)
	if err != nil {
		return one, err
	}
	change(&one)
	if err := s.Store.UpdateSchedule(ctx, one); err != nil {
		return one, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.items {
		if s.items[i].ID == id {
			s.items[i] = one
		}
	}
	return one, nil
}

// Delete deletes a schedule. If it runs, it goes on until its end.
func (s *Service) Delete(ctx context.Context, id string) error {
	s.saving.Lock()
	defer s.saving.Unlock()
	if err := s.Store.DeleteSchedule(ctx, id); err != nil {
		return err
	}
	s.mu.Lock()
	s.items = slices.DeleteFunc(s.items, func(one store.Schedule) bool { return one.ID == id })
	delete(s.waiting, id)
	delete(s.held, id)
	s.mu.Unlock()
	s.changed()
	return nil
}

// SetSkip leaves out the next start, or ends that.
func (s *Service) SetSkip(ctx context.Context, id string, skip bool) (model.Schedule, error) {
	var refused error
	one, err := s.modify(ctx, id, func(one *store.Schedule) {
		next, ok := newTiming(one.Plan, 0).next(later(one.HandledAt, s.now()), s.Location)
		switch {
		case !skip:
			one.Skip = ""
		case !one.Plan.Enabled || !ok:
			refused = invalid("turn on this schedule first")
		default:
			one.Skip = dateOf(next.day).Format(time.DateOnly)
		}
	})
	if err := cmp.Or(err, refused); err != nil {
		return model.Schedule{}, err
	}
	s.changed()
	return s.describe(ctx, one)
}

// RunNow starts a schedule at once, for as long as planned. A person does this, so it can return a *model.Conflict.
func (s *Service) RunNow(ctx context.Context, id, resolve string) (*player.Outcome, error) {
	one, err := s.find(id)
	if err != nil {
		return nil, err
	}
	o := occurrence{start: s.now()}
	if t := newTiming(one.Plan, 0); !t.open {
		o.end = o.start.Add(time.Duration(t.length) * time.Minute)
	}
	what, err := s.contents(ctx, one.Plan)
	if errors.Is(err, store.ErrNotFound) {
		return nil, errGone
	}
	if err != nil {
		return nil, err
	}
	free := s.occupy(s.players(what.zones), isAnnouncement(what.item))
	defer free()
	return s.start(ctx, newID(), one, what, o, resolve, true)
}
