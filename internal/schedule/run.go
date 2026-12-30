package schedule

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
	"github.com/ethanpil/yamusi/internal/player"
	"github.com/ethanpil/yamusi/internal/store"
)

const (
	// maxGone is how long music without an end time may be away, such as during an undo, until its run is over.
	maxGone = time.Minute
	// maxEnding is how long yamusi tries to end a schedule. Later, it is more likely that people like it as it is.
	maxEnding = 30 * time.Minute
	// retryEnd is the time until the next try after something refused.
	retryEnd = 30 * time.Second
	// settling is how long zones may still seem to do what they did before the start.
	settling = 30 * time.Second
)

// run is a schedule that plays. The exported fields are saved.
type run struct {
	id         string
	ScheduleID string
	Name       string
	ByHand     bool `json:",omitempty"`
	Start      time.Time
	// Day is the local date for which it was planned.
	Day int
	// End is zero if it ends with its music. Expected is when that will probably be.
	End      time.Time
	Expected time.Time
	// Ending is when yamusi first tried to end it.
	Ending time.Time
	// Leftover says that the schedule runs again in other zones.
	Leftover bool `json:",omitempty"`
	// StreamID is what the zones hear. Yamusi has a queue or a station for it if it is Owned. Otherwise, it is the ID of
	// a source, such as an input.
	StreamID string
	Owned    bool
	// Zones are the ones that are still the schedule's own.
	Zones []runZone
	// Fade is how long the volume rises, beginning at FadeFrom, which is when it really started.
	Fade     time.Duration `json:",omitempty"`
	FadeFrom time.Time
	// Attempt is only there until the music plays.
	Attempt *attempt `json:",omitempty"`

	// saved is what the database has.
	saved string
	// working is true while a job works on it, and next is when the next one may.
	working bool
	next    time.Time
	// watched is true while somebody waits for the end of the music, and over when it ended by itself.
	watched, over bool
	goneSince     time.Time
}

type runZone struct {
	ID string
	// Woken says that it was off before.
	Woken bool `json:",omitempty"`
	// Seen says that it was on since the start, and Heard that it played the music.
	Seen  bool `json:",omitempty"`
	Heard bool `json:",omitempty"`
	// Used says that somebody chose something else there.
	Used bool `json:",omitempty"`
	// Target is the volume to reach, and Set the one that yamusi set last. Late means that nothing was set yet, because
	// the zone wasn't ready.
	Target int  `json:",omitempty"`
	Set    int  `json:",omitempty"`
	Fading bool `json:",omitempty"`
	Late   bool `json:",omitempty"`
	// odd says that the volume wasn't the one that yamusi set when it looked last.
	odd bool
}

func newID() string { return strings.ToLower(rand.Text()[:16]) }

// shift moves a run to another time.
func (r *run) shift(by time.Duration) {
	for _, at := range []*time.Time{&r.Start, &r.End, &r.Expected, &r.Ending, &r.FadeFrom} {
		if !at.IsZero() {
			*at = at.Add(by)
		}
	}
	r.next, r.goneSince = time.Time{}, time.Time{}
}

// lookAfter notices what people did, moves the volume, and ends a run when it is time. The slow part goes on as a job.
// behind are the players that starts wait for. It doesn't end there, so that zones don't turn off in between.
func (s *Service) lookAfter(r *run, now snapshot, behind map[string]bool) {
	s.mu.Lock()
	zones := r.zoneIDs()
	s.mu.Unlock()
	players := s.players(zones)
	occupied := s.isOccupied(players, false) || share(behind, players)
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.working || !slices.Contains(s.runs, r) {
		return
	}
	at := s.now()
	announcing := r.observe(now, at)
	present := now.streams[r.StreamID]
	switch {
	case present:
		r.over, r.goneSince = false, time.Time{}
		if r.Owned && !r.watched {
			r.watched = true
			s.watchers.Go(func() { s.watch(r) })
		}
	case r.goneSince.IsZero() || announcing:
		r.goneSince = at
	}
	ends := r.over || !r.End.IsZero() && !at.Before(r.End)
	var job func()
	if !announcing && !occupied && !at.Before(r.next) {
		switch {
		case ends:
			job = func() { s.finish(r, now) }
		case len(r.Zones) == 0, r.End.IsZero() && !present && r.reachable(now) && at.Sub(r.goneSince) > maxGone:
			job = func() { s.forget(r) }
		default:
			if levels := r.levels(now, at); len(levels) > 0 {
				job = func() { s.setLevels(r, levels) }
			}
		}
	}
	if job == nil {
		s.jobs.Go(func() { s.save(s.base) })
		return
	}
	if ends && r.Ending.IsZero() {
		r.Ending = at
	}
	r.working = true
	free := func() {}
	if ends {
		o := &occupation{players: players}
		s.occupied[o] = struct{}{}
		free = func() { delete(s.occupied, o) }
	}
	s.jobs.Go(func() {
		job()
		s.mu.Lock()
		r.working = false
		free()
		s.mu.Unlock()
		s.save(s.base)
	})
}

// watch waits for the music to end by itself.
func (s *Service) watch(r *run) {
	err := s.Player.Wait(s.base, r.StreamID)
	s.mu.Lock()
	r.watched, r.over = false, err == nil
	s.mu.Unlock()
	if err == nil {
		s.changed()
	}
}

func (r *run) zoneIDs() []string {
	ids := make([]string, len(r.Zones))
	for i, z := range r.Zones {
		ids[i] = z.ID
	}
	return ids
}

// reachable reports whether at least one zone is there.
func (r *run) reachable(now snapshot) bool {
	return slices.ContainsFunc(r.Zones, func(z runZone) bool { return now.zones[z.ID].online })
}

// observe drops zones that people took away from the schedule. It returns true during an announcement, after which
// everything will be as before.
func (r *run) observe(now snapshot, at time.Time) (announcing bool) {
	r.Zones = slices.DeleteFunc(r.Zones, func(z runZone) bool {
		zone := now.zones[z.ID]
		return zone.online && !zone.Power && z.Seen // Someone turned it off.
	})
	gone := map[string]bool{}
	for i := range r.Zones {
		z := &r.Zones[i]
		zone := now.zones[z.ID]
		if !zone.online || !zone.Power {
			continue
		}
		z.Seen = true
		network := slices.Contains([]string{yxc.InputServer, yxc.InputMCLink, yxc.InputMainSync, ""}, zone.Input)
		switch {
		case zone.StreamID == r.StreamID:
			z.Heard, z.Used = true, false
		case now.announcements[zone.StreamID]:
			announcing = true
		case !z.Heard && at.Sub(r.FadeFrom) < settling:
		case zone.StreamID == "" && (network || !r.Owned):
		case r.Owned:
			z.Used = true // It gets the music back if people undo that.
		case z.Fading: // It goes once it has its volume.
			z.Used = true
		default:
			gone[z.ID] = true
		}
	}
	r.Zones = slices.DeleteFunc(r.Zones, func(z runZone) bool { return gone[z.ID] })
	return announcing
}

// finish ends the music where people left it alone, and turns off the zones that the schedule woke.
func (s *Service) finish(r *run, now snapshot) {
	var hearing, off []string
	missing := false
	s.mu.Lock()
	for _, z := range r.Zones {
		zone := now.zones[z.ID]
		switch hears := zone.StreamID == r.StreamID; {
		case !zone.online:
			missing = missing || z.Woken && z.Seen || z.Heard
		case !zone.Power || z.Used:
		case z.Woken:
			off = append(off, z.ID)
		case hears && (r.Owned || now.network(r.StreamID)):
			hearing = append(hearing, z.ID)
		default: // HDMI and the like can only be silenced by turning off the zone, which a schedule must not do then.
		}
	}
	due := r.Ending
	if !r.End.IsZero() && r.End.Before(due) {
		due = r.End
	}
	s.mu.Unlock()
	if len(hearing)+len(off) == 0 && !missing {
		s.forget(r)
		return
	}
	if s.now().Sub(due) > maxEnding {
		s.Player.Notify(player.LevelWarning, model.Isolated(r.Name)+" couldn't end on time. Check its zones.")
		s.forget(r)
		return
	}
	done := true
	if len(hearing) > 0 { // All together. Otherwise, the music would move to the zones that are turned off next.
		done = s.stop(slices.Concat(hearing, off), false) && done
	}
	done = s.stop(off, true) && done
	switch {
	case done && !missing:
		s.forget(r)
	case !done:
		s.mu.Lock()
		r.next = s.now().Add(retryEnd)
		s.mu.Unlock()
	default: // It goes on as soon as the others are back, such as after a restart.
	}
}

// stop reports whether all zones did what they were asked.
func (s *Service) stop(zones []string, off bool) bool {
	if len(zones) == 0 {
		return true
	}
	out, err := s.Player.Stop(s.base, player.StopRequest{ZoneIDs: zones, Off: off, Resolve: resolveAuto})
	switch {
	case errors.Is(err, player.ErrSuperseded):
		return false // Somebody just changed something. The next look shows what it is.
	case err != nil:
		s.Log.Warn("couldn't end a schedule", "zones", zones, "error", err)
		return false
	}
	return len(out.Failed) == 0
}

// forget ends a run and leaves everything as it is.
func (s *Service) forget(r *run) {
	s.savingRuns.Lock()
	defer s.savingRuns.Unlock()
	s.mu.Lock()
	s.runs = slices.DeleteFunc(s.runs, func(one *run) bool { return one == r })
	s.mu.Unlock()
	if err := s.Store.SaveScheduleRun(context.WithoutCancel(s.base), r.id, nil); err != nil {
		s.Log.Error("couldn't save the end of a schedule", "error", err)
	}
	s.changed()
}

func (s *Service) isRunning(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.ContainsFunc(s.runs, func(r *run) bool { return r.id == id })
}

// clearAttempt forgets a start that is over and has no run. One that ended already has nothing left to delete.
func (s *Service) clearAttempt(ctx context.Context, id string) {
	if err := s.Store.SaveScheduleRun(context.WithoutCancel(ctx), id, nil); err != nil {
		s.Log.Error("couldn't save that the start of a schedule is over", "error", err)
	}
}

// save writes the runs that changed.
func (s *Service) save(ctx context.Context) {
	s.savingRuns.Lock()
	defer s.savingRuns.Unlock()
	changed := map[*run]string{}
	s.mu.Lock()
	for _, r := range s.runs {
		if state, err := json.Marshal(r); err == nil && string(state) != r.saved {
			changed[r] = string(state)
		}
	}
	s.mu.Unlock()
	for r, state := range changed {
		if err := s.Store.SaveScheduleRun(context.WithoutCancel(ctx), r.id, json.RawMessage(state)); err != nil {
			s.Log.Error("couldn't save what a schedule does", "error", err)
			continue
		}
		s.mu.Lock()
		r.saved = state
		s.mu.Unlock()
	}
}

// moveEnd gives a run the end of the schedule that was just saved.
func (s *Service) moveEnd(one store.Schedule) {
	t := newTiming(one.Plan, 0)
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.runs {
		if r.ScheduleID != one.ID || r.Leftover {
			continue
		}
		switch {
		case t.open:
			r.End = time.Time{}
		case r.ByHand:
			r.End = r.Start.Add(time.Duration(t.length) * time.Minute)
		default:
			// The days don't matter: it runs already.
			t.once = r.Day
			if o, ok := t.at(r.Day, s.Location); ok {
				r.End = o.end
			}
		}
	}
}

// levels returns the volumes that zones need now. Zones whose volume somebody changed get none anymore. If somebody chose
// something else during a fade-in, that must be as loud as the zone would have been in the end. mu is held.
func (r *run) levels(now snapshot, at time.Time) map[string]int {
	levels := map[string]int{}
	for i := range r.Zones {
		z := &r.Zones[i]
		zone := now.zones[z.ID]
		other := z.Used && z.Fading
		if !zone.online || !zone.Power || !z.Late && !z.Fading || !other && (z.Used || zone.StreamID != r.StreamID) {
			continue
		}
		if z.Fading && (zone.Muted || zone.Volume != z.Set) {
			// Receivers can report a change a moment late, so it counts only when it is still there.
			z.Fading, z.odd = !z.odd && !zone.Muted, true
			continue
		}
		z.odd = false
		level, done := z.Target, at.Sub(r.FadeFrom)
		if r.Fade > 0 && done < r.Fade && !other {
			level = int(int64(z.Target) * int64(max(done, 0)) / int64(r.Fade))
		}
		if z.Late || level != z.Set {
			levels[z.ID] = level
		}
		if !z.Late && (done >= r.Fade || other) {
			z.Fading = false
		}
	}
	return levels
}

// setLevels sets volumes, and notes what became of them.
func (s *Service) setLevels(r *run, levels map[string]int) {
	for _, id := range sortedKeys(levels) {
		err := s.House.SetVolume(s.base, id, levels[id])
		zone, zoneErr := s.House.Zone(id)
		s.mu.Lock()
		for i := range r.Zones {
			if z := &r.Zones[i]; z.ID == id {
				if z.Late {
					z.Late, z.Fading = false, r.Fade > 0
				}
				if err = errors.Join(err, zoneErr); err != nil {
					s.Log.Warn("couldn't set the volume for a schedule", "zone", id, "error", err)
					z.Fading = false
				}
				z.Set = zone.Volume // Receivers round.
			}
		}
		s.mu.Unlock()
	}
}

func sortedKeys[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }
