package schedule

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/ethanpil/yamusi/internal/house"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
	"github.com/ethanpil/yamusi/internal/player"
	"github.com/ethanpil/yamusi/internal/store"
)

const resolveAuto = house.ResolveAuto

// snapshot is the live state in a form that is easy to ask.
type snapshot struct {
	zones map[string]zoneNow
	// streams are the IDs of all that plays, and announcements those that interrupt something.
	streams, announcements map[string]bool
}

type zoneNow struct {
	model.Zone
	online bool
}

func newSnapshot(state model.State) snapshot {
	n := snapshot{zones: map[string]zoneNow{}, streams: map[string]bool{}, announcements: map[string]bool{}}
	for _, r := range state.Receivers {
		for _, z := range r.Zones {
			n.zones[z.ID] = zoneNow{z, r.Online}
		}
	}
	for _, one := range state.Streams {
		n.streams[one.ID] = true
		if one.Now.Kind == kindAnnouncement {
			n.announcements[one.ID] = true
		}
	}
	return n
}

// network reports whether a source, such as a preset, uses a receiver's network player, which can stop.
func (n snapshot) network(sourceID string) bool {
	_, input, _ := strings.Cut(sourceID, ".")
	if input == yxc.InputServer {
		return true
	}
	for _, z := range n.zones {
		if slices.ContainsFunc(z.Inputs, func(i model.Input) bool { return i.ID == input && i.Network }) {
			return true
		}
	}
	return false
}

// start does what a schedule says, and begins to look after it as a run with an ID. The caller occupies the players.
func (s *Service) start(ctx context.Context, id string, one store.Schedule, what contents, o occurrence, resolve string, byHand bool) (*player.Outcome, error) {
	plan := one.Plan
	if plan.SceneID == "" { // It goes on without the zones of receivers that people removed.
		what.zones = slices.DeleteFunc(slices.Clone(what.zones), func(id string) bool {
			_, err := s.House.Zone(id)
			return errors.Is(err, store.ErrNotFound)
		})
		if len(what.zones) == 0 {
			return nil, invalid("its zones were deleted. Choose others")
		}
	}
	switch {
	case isAnnouncement(what.item) && s.Announcements == nil:
		return nil, invalid("announcements don't work here")
	case isAnnouncement(what.item):
		out, err := s.Announcements.Announce(ctx, what.item.ID, what.zones, resolve)
		s.reportFailed(plan.Name, out, byHand)
		return out, err
	case what.brief:
		out, err := s.Scenes.Run(ctx, plan.SceneID, resolve, what.without...)
		s.reportFailed(plan.Name, out, byHand)
		return out, err
	case what.endless && o.end.IsZero():
		return nil, errNoEnd // The scene plays something else than it did when this was saved.
	}
	state, err := s.State(ctx)
	if err != nil {
		return nil, err
	}
	before := newSnapshot(state)
	s.recall(one.ID, o.start, before)
	fading := s.fading(before)
	for id, z := range fading { // As if the fade-in were over.
		zone := before.zones[id]
		zone.Volume = z.Target
		before.zones[id] = zone
	}
	var fade time.Duration
	var out *player.Outcome
	volumes, targets := map[string]int{}, map[string]int{}
	if plan.SceneID != "" {
		out, err = s.Scenes.Run(ctx, plan.SceneID, resolve, what.without...)
	} else {
		fade = time.Duration(plan.FadeIn) * time.Minute
		for _, id := range what.zones {
			zone, ok := before.zones[id]
			if !ok || !slices.Contains(zone.Features, model.FeatureVolume) || plan.Volume == nil && fade == 0 {
				continue
			}
			targets[id] = zone.Volume
			if plan.Volume != nil {
				targets[id] = min(*plan.Volume, zone.MaxVolume)
			}
			volumes[id] = targets[id]
			if fade > 0 {
				volumes[id] = 0
			}
		}
		out, err = s.Player.Play(ctx, player.PlayRequest{ZoneIDs: what.zones, Volumes: volumes, Item: *what.item, Resolve: resolve})
	}
	if out == nil {
		return nil, err // Otherwise, it woke zones, although it couldn't start everything.
	}
	if out.StreamID == "" && out.SourceID == "" { // People use all zones where the scene would play.
		s.reportFailed(plan.Name, out, byHand)
		return out, err
	}
	r := &run{
		id: id, ScheduleID: one.ID, Name: plan.Name, ByHand: byHand, Start: o.start, Day: o.day, End: o.end,
		StreamID: out.StreamID, Owned: true, FadeFrom: s.now(), Fade: fade,
	}
	if what.songs > 0 {
		r.Expected = s.now().Add(what.songs)
	}
	if out.StreamID == "" {
		r.StreamID, r.Owned = out.SourceID, false
	}
	if what.repeat != "" && r.Owned {
		edit := player.Edit{StreamID: r.StreamID, ZoneIDs: what.zones, Resolve: resolveAuto}
		if err := s.Player.SetRepeat(edit, what.repeat); err != nil {
			s.Log.Warn("couldn't repeat the music of a schedule", "error", err)
		}
	}
	if plan.SceneID == "" { // First, because mute ends a fade-in.
		s.unmute(ctx, what.zones, before)
	}
	s.follow(ctx, r, what.zones, before, targets, fading, out)
	s.reportFailed(plan.Name, out, byHand)
	return out, err
}

// recall changes a snapshot to how zones were before the attempt that the last program couldn't finish. Otherwise, zones that
// it turned on would stay on in the end.
func (s *Service) recall(scheduleID string, start time.Time, before snapshot) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tried := s.tried[scheduleID]
	delete(s.tried, scheduleID)
	if tried == nil || !tried.Start.Equal(start) {
		return
	}
	for id, was := range tried.Zones {
		if z, ok := before.zones[id]; ok {
			z.Power, z.Volume = z.Power && was.On, was.Volume
			before.zones[id] = z
		}
	}
}

// reportFailed tells people about zones that didn't take part. Who started it by hand sees that in the outcome.
func (s *Service) reportFailed(name string, out *player.Outcome, byHand bool) {
	if out == nil || byHand {
		return
	}
	for _, z := range out.Failed {
		s.Player.Notify(player.LevelWarning, model.Isolated(name)+": "+z.Text)
	}
}

// fading returns the zones whose volume still rises for a schedule, without those where somebody changed it.
func (s *Service) fading(now snapshot) map[string]runZone {
	s.mu.Lock()
	defer s.mu.Unlock()
	zones := map[string]runZone{}
	for _, r := range s.runs {
		for _, z := range r.Zones {
			if zone := now.zones[z.ID]; z.Fading && zone.Volume == z.Set && !zone.Muted {
				zones[z.ID] = z
			}
		}
	}
	return zones
}

// follow finds out which zones a run has, and saves it. targets are the volumes to reach, and fading are the zones that
// still had one to reach for another run.
func (s *Service) follow(ctx context.Context, r *run, zones []string, before snapshot, targets map[string]int, fading map[string]runZone,
	out *player.Outcome,
) {
	state, err := s.State(ctx)
	if err != nil {
		s.Log.Error("couldn't look at the zones of a schedule", "error", err)
	}
	after := newSnapshot(state)
	receivers := map[string]bool{}
	for id, zone := range after.zones {
		if zone.StreamID == r.StreamID || slices.Contains(zones, id) {
			receivers[zone.ReceiverID] = true
		}
	}
	for _, id := range sortedKeys(after.zones) {
		zone, was := after.zones[id], before.zones[id]
		late := slices.Contains(out.Late, id)
		// A zone can need Main, which wakes up with it.
		hears, woke := zone.StreamID == r.StreamID, was.online && !was.Power && (zone.Power || late)
		// Receivers need a moment to play a preset, and the zone has no source until then.
		waits := !r.Owned && zone.Power && zone.StreamID == "" && slices.Contains(zones, id) &&
			!slices.ContainsFunc(out.Failed, func(f house.ZoneProblem) bool { return f.ZoneID == id })
		if !hears && !late && !waits && (!woke || !receivers[zone.ReceiverID]) {
			continue
		}
		z := runZone{ID: id, Woken: woke, Seen: zone.Power, Heard: hears}
		if target, ok := targets[id]; ok {
			z.Target = target
			z.Late = late || !zone.Power
			z.Set = zone.Volume
			z.Fading = r.Fade > 0 && !z.Late
		} else if old, ok := fading[id]; ok && zone.Volume == old.Set { // Otherwise, a scene has set it.
			z.Target, z.Late = old.Target, true
		}
		r.Zones = append(r.Zones, z)
	}
	s.mu.Lock()
	s.takeOver(r, before)
	s.runs = append(s.runs, r)
	s.mu.Unlock()
	s.save(ctx)
}

// takeOver removes the zones of a new run from the ones before it. mu is held.
func (s *Service) takeOver(r *run, before snapshot) {
	now := s.now()
	for _, old := range s.runs {
		ended := false
		old.Zones = slices.DeleteFunc(old.Zones, func(z runZone) bool {
			i := slices.IndexFunc(r.Zones, func(mine runZone) bool { return mine.ID == z.ID })
			if i < 0 {
				return false
			}
			hears := before.zones[z.ID].StreamID
			ended = ended || hears == old.StreamID
			// It is still on only because of the schedule before.
			r.Zones[i].Woken = r.Zones[i].Woken || z.Woken && !z.Used && (hears == old.StreamID || hears == "")
			return true
		})
		if old.ScheduleID == r.ScheduleID { // Its zones changed, and the rest of the old ones have to end.
			old.End, old.Leftover = now, true
		}
		if planned := later(old.End, old.Expected); ended && len(old.Zones) == 0 && !old.ByHand && !r.ByHand &&
			old.ScheduleID != r.ScheduleID && planned.Sub(now) > time.Minute {
			// This happens if a playlist got longer since the schedules were saved. Saving looks at the rest.
			s.Player.Notify(player.LevelInfo, fmt.Sprintf("%s ended %s early. Choose an end time for it.", model.Isolated(r.Name), model.Isolated(old.Name)))
		}
	}
}

// unmute makes the music heard in zones that were muted.
func (s *Service) unmute(ctx context.Context, zones []string, before snapshot) {
	var muted []string
	for _, id := range zones {
		if before.zones[id].Muted {
			muted = append(muted, id)
		}
	}
	if len(muted) == 0 {
		return
	}
	if err := s.House.SetMute(ctx, muted, false); err != nil {
		s.Log.Warn("couldn't end mute for a schedule", "zones", muted, "error", err)
	}
}

// reportStart tells people why a schedule didn't start.
func (s *Service) reportStart(name string, err error) {
	reason := "Try it again."
	conflict, isConflict := errors.AsType[*model.Conflict](err)
	switch {
	case err == nil, s.base.Err() != nil:
		return
	case errors.Is(err, player.ErrSuperseded):
		s.Log.Info("a schedule gave way to something else", "schedule", name)
		return
	case errors.Is(err, store.ErrNotFound):
		reason = "What it plays was deleted."
	case isConflict:
		reason = conflict.Title + "."
	case errors.Is(err, store.ErrInvalid):
		if _, text, ok := strings.Cut(err.Error(), store.ErrInvalid.Error()+": "); ok {
			reason = model.Sentence(text)
		}
	default:
		s.Log.Error("couldn't start a schedule", "schedule", name, "error", err)
	}
	s.Player.Notify(player.LevelError, model.Isolated(name)+" couldn't start. "+reason)
}
