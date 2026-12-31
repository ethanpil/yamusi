package receivertest

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/ethanpil/yamusi/internal/house"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/check"
	"github.com/ethanpil/yamusi/internal/player"
	"github.com/ethanpil/yamusi/internal/store"
)

const (
	// maxAge is how long after a test yamusi still restores receivers. Later, people have changed the zones by hand.
	maxAge = time.Hour
	// recoverWait is how long a start waits for the receivers, while nothing else may use them. Those that answer later are
	// restored one by one. recoverLimit is how long restoring may take then.
	recoverWait, recoverLimit = 5 * time.Second, 15 * time.Minute
	storeWait                 = 10 * time.Second
	// lateLook is the time between looks for late receivers. maxTries is how often restoring one can fail.
	lateLook = time.Second
	maxTries = 3
)

// unfinished is what a test must restore. It is in the database, because the program can end at any moment.
type unfinished struct {
	// At is when the test changed the first receiver. Receivers are those that it still uses.
	At        time.Time
	Receivers []check.Before
	// Links come back after the test.
	Links *house.Saved `json:",omitempty"`
	// Late are receivers that didn't answer when they should have been restored.
	Late []late
}

type late struct {
	check.Before
	At    time.Time
	Tries int
}

var unfinishedSetting = store.Setting[unfinished]{Key: "receivertest.before"}

// Saved comes before the test changes a receiver.
func (o observer) Saved(b check.Before) error {
	return o.s.keep(o.r, func(list []check.Before) []check.Before {
		if i := slices.IndexFunc(list, func(old check.Before) bool { return old.ID == b.ID }); i >= 0 {
			list[i] = b
			return list
		}
		return append(list, b)
	})
}

func (o observer) Restored(receiverID string) {
	err := o.s.keep(o.r, func(list []check.Before) []check.Before {
		return slices.DeleteFunc(list, func(b check.Before) bool { return b.ID == receiverID })
	})
	if err != nil {
		o.s.Log.Warn("couldn't note that a receiver is restored", "error", err)
	}
}

// update changes what is in the database. Updates run one at a time, so f can also change what is guarded by mu.
func (s *Service) update(f func(*unfinished)) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(s.base), storeWait)
	defer cancel()
	_, err := unfinishedSetting.Update(ctx, s.Store, func(value *unfinished) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		if value.At.IsZero() {
			value.At = time.Now()
		}
		f(value)
		if len(value.Receivers) == 0 && value.Links == nil {
			value.At = time.Time{}
		}
		return nil
	})
	return err
}

// keep changes what is left to restore, also in the database.
func (s *Service) keep(r *run, change func([]check.Before) []check.Before) error {
	return s.update(func(value *unfinished) {
		r.left = change(slices.Clone(r.left))
		value.Receivers = r.left
	})
}

// keepLinks copies to the database which links come back after the test. The player decides that.
func (s *Service) keepLinks(links house.Saved) error {
	return s.update(func(value *unfinished) {
		value.Links = nil
		if len(links.Zones) > 0 {
			value.Links = &links
		}
	})
}

// goOn ends a test, and also the recovery after a restart, when the receivers are given back. First, the player notes what the
// zones do, so that people can change them from now on. Then, late receivers are restored. Links come last, because yamusi
// doesn't restore receivers that it uses.
func (s *Service) goOn(r *run) {
	defer s.Player.Continue()
	s.Player.Returned()
	s.leave(r)
}

// leave hands over the receivers that couldn't be restored to lookAfterLate. All late ones that answer are restored
// now. If the program ends, the next start tries again.
func (s *Service) leave(r *run) {
	s.mu.Lock()
	left := len(r.left)
	s.mu.Unlock()
	if s.base.Err() != nil {
		return
	}
	if left > 0 {
		err := s.update(func(value *unfinished) {
			s.late = append(s.late, asLate(r.left, value.At, s.late)...)
			r.left, value.Receivers, value.Late = nil, nil, s.late
		})
		if err != nil {
			s.Log.Warn("couldn't save which receivers aren't restored yet", "error", err)
		}
	}
	s.tryLate()
	s.wakeLate()
}

// asLate leaves out receivers that are late already, because what is known of them is from before an earlier test.
func asLate(left []check.Before, at time.Time, known []late) []late {
	var out []late
	for _, b := range left {
		if !slices.ContainsFunc(known, func(l late) bool { return l.ID == b.ID }) {
			out = append(out, late{Before: b, At: at})
		}
	}
	return out
}

func (s *Service) wakeLate() {
	select {
	case s.lateCame <- struct{}{}:
	default:
	}
}

// lookAfterLate restores receivers when they answer again, unless somebody uses them by then.
func (s *Service) lookAfterLate() {
	for {
		s.mu.Lock()
		waits, tests := len(s.late) > 0, s.holder != nobody
		s.mu.Unlock()
		var next <-chan time.Time
		if waits {
			next = time.After(lateLook)
		}
		if !tests {
			s.tryLate()
		}
		select {
		case <-next:
		case <-s.lateCame:
		case <-s.base.Done():
			return
		}
	}
}

func (s *Service) tryLate() {
	s.mu.Lock()
	list := slices.Clone(s.late)
	s.mu.Unlock()
	for _, one := range list {
		if s.base.Err() == nil {
			s.restoreLate(one)
		}
	}
}

func (s *Service) restoreLate(one late) {
	receiver, err := s.House.Receiver(one.ID)
	age := time.Since(one.At)
	switch {
	case errors.Is(err, store.ErrNotFound):
		s.dropLate(one.ID) // Somebody removed it.
		return
	case age > maxAge || age < -maxAge:
		s.giveUp(one.ID, receiver.Name)
		return
	case err != nil || !receiver.Online:
		return
	}
	begin := s.Player.Restoring(s.base, one.ID)
	lent, giveBack, err := s.House.Borrow(s.base, one.ID)
	if err == nil {
		restored := begin()
		s.Log.Info("restoring a receiver that was away when its test ended", "receiver", one.ID)
		parts := check.Parts{Receivers: []check.Target{{ID: lent.ID, Host: lent.Host, Model: lent.Model}}, Hurry: s.base}
		err = check.RestoreLate(s.base, one.Before, s.options(), parts)
		giveBack()
		restored(err == nil, errors.Is(err, check.ErrInUse))
	}
	switch {
	case err == nil:
		s.dropLate(one.ID)
	case s.base.Err() != nil, errors.Is(err, house.ErrTesting), errors.Is(err, house.ErrChanging):
		// The next start or the next look tries it again.
	case errors.Is(err, house.ErrInUse), errors.Is(err, check.ErrInUse), one.Tries+1 >= maxTries:
		s.Log.Info("a receiver stays as it is after a test", "receiver", one.ID, "error", err)
		s.giveUp(one.ID, receiver.Name)
	default:
		s.Log.Info("couldn't restore a receiver after a test yet", "receiver", one.ID, "error", err)
		s.changeLate(func(list []late) []late {
			for i := range list {
				if list[i].ID == one.ID {
					list[i].Tries++
				}
			}
			return list
		})
	}
}

// giveUp tells people about a receiver that yamusi can't restore.
func (s *Service) giveUp(id, name string) {
	s.dropLate(id)
	s.Player.Notify(player.LevelWarning, model.Isolated(name)+" isn't as before the receiver test. Check its power, inputs, and volume.")
}

func (s *Service) dropLate(id string) {
	s.changeLate(func(list []late) []late { return slices.DeleteFunc(list, func(l late) bool { return l.ID == id }) })
}

func (s *Service) changeLate(change func([]late) []late) {
	err := s.update(func(value *unfinished) {
		s.late = change(slices.Clone(s.late))
		value.Late = s.late
	})
	if err != nil {
		s.Log.Warn("couldn't note which receivers aren't restored yet", "error", err)
	}
}

// restoreLeft tries once more after a panic.
func (s *Service) restoreLeft(r *run, targets []check.Target) {
	s.mu.Lock()
	left := slices.Clone(r.left)
	s.mu.Unlock()
	if len(left) == 0 {
		return
	}
	parts := check.Parts{Receivers: targets, Observer: observer{s, r}, Hurry: s.base}
	if err := check.Restore(s.base, left, s.options(), parts); err != nil {
		s.Log.Error("couldn't restore the receivers after a test", "error", err)
	}
}

// recovery is what a start does first if the program ended during a test.
type recovery struct {
	ctx   context.Context //nolint:containedctx // It waits for Run.
	r     *run
	links *house.Saved
	// open lets people command the house, and resume lets schedules start again.
	open, resume func()
}

// prepare looks for a test that was cut off. If there is one, music and schedules wait from the first moment, or they would
// be stopped again when the receivers are restored.
func (s *Service) prepare(ctx context.Context) *recovery {
	last, err := unfinishedSetting.Get(ctx, s.Store)
	if err != nil {
		s.Log.Warn("couldn't read what a receiver test left", "error", err)
		return nil
	}
	s.late = last.Late
	if len(last.Receivers) == 0 && last.Links == nil {
		return nil
	}
	if age := time.Since(last.At); age > maxAge || age < -maxAge {
		s.Log.Info("a receiver test was cut off too long ago to restore the receivers")
		s.late = append(s.late, asLate(last.Receivers, last.At, s.late)...) // Which tells people.
		//nolint:contextcheck // It has a limit of its own.
		if err := s.update(func(value *unfinished) { *value = unfinished{Late: s.late} }); err != nil {
			s.Log.Warn("couldn't forget a receiver test", "error", err)
		}
		return nil
	}
	resume, err := s.Schedules.Pause(ctx)
	if err != nil { // Nothing runs yet, so this can't happen.
		s.Log.Warn("couldn't pause the schedules", "error", err)
		resume = func() {}
	}
	s.Player.Hold(last.Links, s.keepLinks)
	r, testing := s.begin(nil, model.TestRestoring)
	r.left = last.Receivers
	return &recovery{testing, r, last.Links, s.House.Hold(), resume}
}

// recoverLast restores the receivers after a test that was cut off.
func (s *Service) recoverLast(last *recovery) {
	r := last.r
	defer func() {
		s.change(func() { s.holder, s.run, s.now = nobody, nil, model.ReceiverTest{State: model.TestIdle} })
		r.stop(nil)
	}()
	defer last.resume()
	s.Log.Info("restoring the receivers after a test that was cut off")
	ctx, cancel := context.WithTimeout(last.ctx, recoverLimit)
	defer cancel()
	s.awaitReceivers(ctx, last)
	last.open()
	defer s.goOn(r)
	if len(r.left) == 0 {
		return
	}
	if err := s.Player.Suspend(ctx, true, s.keepLinks); err != nil {
		s.Log.Warn("couldn't stop the music to restore the receivers", "error", err)
		return
	}
	loan, err := s.House.Lend(ctx)
	if err != nil {
		s.Log.Warn("couldn't restore the receivers yet", "error", err)
		return
	}
	defer loan.Return(s.base)
	parts := check.Parts{Receivers: s.lent(loan), Observer: observer{s, r}, Hurry: s.base}
	if err := check.Restore(ctx, slices.Clone(r.left), s.options(), parts); err != nil {
		s.Log.Info("some receivers aren't restored yet", "error", err)
	}
}

// awaitReceivers waits until the receivers are there, which takes a moment after a start.
func (s *Service) awaitReceivers(ctx context.Context, last *recovery) {
	var wanted []string
	for _, b := range last.r.left {
		wanted = append(wanted, b.ID)
	}
	if last.links != nil {
		for _, z := range last.links.Zones {
			id, _, _ := strings.Cut(z.ID, ".")
			wanted = append(wanted, id, z.ReceiverID)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, recoverWait)
	defer cancel()
	for slices.ContainsFunc(wanted, func(id string) bool {
		r, err := s.House.Receiver(id)
		return err != nil || !r.Online
	}) {
		select {
		case <-ctx.Done():
			return
		case <-time.After(100 * time.Millisecond):
		}
	}
}
