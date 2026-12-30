package schedule

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/store"
)

const (
	maxName   = 60
	maxLength = day
	maxFade   = 60
	maxZones  = 200

	kindAnnouncement = "announcement"
	kindInput        = "input"
	kindTuner        = "tuner"
)

// songKinds are the items that are over when their songs are.
var songKinds = []string{"track", "album", "artist", "genre", "folder", "playlist"}

// receiverKinds are the items that receivers play by themselves.
var receiverKinds = []string{kindInput, kindTuner, "preset"}

// invalid is an error whose text the API shows. It starts in lower case and has no final period.
func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", store.ErrInvalid, fmt.Sprintf(format, args...))
}

var (
	errGone  = invalid("what this plays was deleted. Choose something else")
	errNoEnd = invalid("this doesn't end by itself. Choose an end time")
	// errUnsaved is for a recording that would be deleted before the schedule runs.
	errUnsaved = invalid("this announcement isn't saved. Save it first")
)

// tidy checks everything about a plan that doesn't depend on the rest of yamusi, and removes what has no effect.
func tidy(p model.SchedulePlan) (model.SchedulePlan, error) {
	p.Name = strings.Join(strings.Fields(p.Name), " ")
	p.ZoneIDs = unique(p.ZoneIDs)
	if p.Item != nil {
		item := *p.Item
		p.Item = &item
	}
	p.Weekdays = slices.DeleteFunc(slices.Clone(weekdays), func(d model.Weekday) bool { return !slices.Contains(p.Weekdays, d) })
	if len(p.Weekdays) > 0 && p.Weekdays[0] == weekdays[0] { // Sunday comes last.
		p.Weekdays = append(p.Weekdays[1:], weekdays[0])
	}
	date, badDate := time.Parse(time.DateOnly, p.Date)
	_, badStart := time.Parse(clockLayout, p.Start)
	_, badEnd := time.Parse(clockLayout, p.End)
	switch {
	case p.Name == "" || !utf8.ValidString(p.Name):
		return p, invalid("enter a schedule name")
	case utf8.RuneCountInString(p.Name) > maxName:
		return p, invalid("enter a shorter schedule name")
	case p.Date == "" && len(p.Weekdays) == 0:
		return p, invalid("choose a date or weekdays")
	case p.Date != "" && len(p.Weekdays) > 0:
		return p, invalid("choose either a date or weekdays")
	case p.Date != "" && (badDate != nil || date.Year() < 1971):
		return p, invalid("choose a date")
	case badStart != nil:
		return p, invalid("choose a start time")
	case p.End != "" && (badEnd != nil || p.End == p.Start):
		return p, invalid("choose an end time that differs from the start")
	case p.End != "" && p.Length != 0:
		return p, invalid("choose either an end time or a length")
	case p.Length < 0 || p.Length > maxLength:
		return p, invalid("choose a length of at most 24 hours")
	case p.FadeIn < 0 || p.FadeIn > maxFade:
		return p, invalid("choose a fade-in of at most %d minutes", maxFade)
	case p.Volume != nil && (*p.Volume < 0 || *p.Volume > 100):
		return p, invalid("volume must be from 0 to 100")
	case !slices.Contains([]string{"", model.RepeatOff, model.RepeatAll, model.RepeatOne}, p.Repeat):
		return p, invalid("choose what to repeat")
	case (p.Item == nil) == (p.SceneID == ""), p.Item != nil && (p.Item.ID == "" || p.Item.Kind == ""):
		return p, invalid("choose what to play")
	case p.Item != nil && len(p.ZoneIDs) == 0:
		return p, invalid("choose at least one zone")
	case len(p.ZoneIDs) > maxZones:
		return p, invalid("choose fewer zones")
	}
	if p.Repeat == model.RepeatOff || p.Item == nil || !slices.Contains(songKinds, p.Item.Kind) {
		p.Repeat = ""
	}
	switch {
	case p.SceneID != "":
		p.ZoneIDs, p.Volume, p.FadeIn = nil, nil, 0
	case p.Item.Kind == kindAnnouncement:
		p.Volume, p.FadeIn, p.End, p.Length = nil, 0, "", 0
	}
	return p, nil
}

func unique(ids []string) []string {
	var out []string
	for _, id := range ids {
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// check returns the schedule to save for a plan. old is the one that it replaces, or empty. editing is held.
func (s *Service) check(ctx context.Context, plan model.SchedulePlan, old store.Schedule) (store.Schedule, error) {
	plan, err := tidy(plan)
	if err != nil {
		return store.Schedule{}, err
	}
	one := store.Schedule{ID: old.ID, Plan: plan, Label: old.Label}
	if !samePlay(plan, old.Plan) {
		if one.Label, err = s.name(ctx, plan); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				err = errGone
			}
			return store.Schedule{}, err
		}
	}
	if err := s.checkZones(ctx, one, old.Plan); err != nil || !plan.Enabled {
		return one, err
	}
	what, err := s.contents(ctx, plan)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return store.Schedule{}, errGone
	case err != nil:
		return store.Schedule{}, err
	}
	t := newTiming(plan, what.songs)
	from := s.now()
	if old.Plan.Enabled && sameTimes(plan, old.Plan) { // Its start can still wait, such as for an announcement.
		from = earlier(from, old.HandledAt)
	}
	if _, ok := t.next(from, s.Location); !ok {
		return store.Schedule{}, invalid("this time has passed. Choose a later one")
	}
	switch {
	case what.brief:
		if plan.SceneID != "" { // There is nothing that could end.
			one.Plan.End, one.Plan.Length = "", 0
		}
		return one, nil
	case what.endless && t.open:
		return store.Schedule{}, errNoEnd
	case t.overlapsItself():
		return store.Schedule{}, invalid("this still plays when it starts again. Choose an end time")
	}
	return one, s.checkOverlap(ctx, one.ID, t, what.zones)
}

// samePlay reports whether two plans play the same, so that its name is known.
func samePlay(a, b model.SchedulePlan) bool {
	return a.SceneID == b.SceneID && (a.Item == nil) == (b.Item == nil) && (a.Item == nil || *a.Item == *b.Item)
}

// sameTimes reports whether two plans start at the same times.
func sameTimes(a, b model.SchedulePlan) bool {
	return a.Date == b.Date && a.Start == b.Start && slices.Equal(a.Weekdays, b.Weekdays)
}

func (s *Service) checkZones(ctx context.Context, one store.Schedule, old model.SchedulePlan) error {
	plan := one.Plan
	for _, id := range plan.ZoneIDs {
		zone, err := s.House.Zone(id)
		switch {
		case errors.Is(err, store.ErrNotFound):
			if !slices.Contains(old.ZoneIDs, id) { // Otherwise, its receiver may come back.
				return invalid("a zone was deleted. Reload the page")
			}
		case err != nil:
			return err
		case !zone.Music && plan.Item.Kind != kindInput:
			return invalid("%s can't play music. Choose another zone", model.Isolated(zone.Name))
		}
	}
	if plan.Item == nil || samePlay(plan, old) && sameZones(plan.ZoneIDs, old.ZoneIDs) {
		return nil // Older schedules can still be renamed, moved, and turned off.
	}
	return s.Player.CheckZones(ctx, *plan.Item, one.Label, plan.ZoneIDs)
}

// sameZones compares lists without repetitions, in any order.
func sameZones(a, b []string) bool {
	return len(a) == len(b) && !slices.ContainsFunc(a, func(id string) bool { return !slices.Contains(b, id) })
}

func (s *Service) checkOverlap(ctx context.Context, id string, t timing, zones []string) error {
	players := s.players(zones)
	for _, other := range s.others(id) {
		if !other.Plan.Enabled {
			continue
		}
		what, err := s.contents(ctx, other.Plan)
		if errors.Is(err, store.ErrNotFound) {
			continue // It can't play anymore.
		}
		if err != nil {
			return err
		}
		if what.brief || !overlap(t, newTiming(other.Plan, what.songs)) || !share(players, s.players(what.zones)) {
			continue
		}
		return invalid("this overlaps with %s. Choose another time or other zones", model.Isolated(other.Plan.Name))
	}
	return nil
}

// players names what schedules can't use at the same time. All zones of a receiver share its network player, also those
// that follow Main. HDMI-only zones don't.
func (s *Service) players(zones []string) map[string]bool {
	keys := map[string]bool{}
	for _, id := range zones {
		if zone, err := s.House.Zone(id); err == nil && !zone.Music {
			keys[id] = true
			continue
		}
		receiver, _, _ := strings.Cut(id, ".")
		keys[receiver] = true
	}
	return keys
}

func share(a, b map[string]bool) bool {
	for key := range a {
		if b[key] {
			return true
		}
	}
	return false
}

// contents is what comes of a plan right now. Scenes, playlists, and albums can change later.
type contents struct {
	item   *model.PlayItem
	zones  []string
	repeat string
	// songs is how long the songs play, and endless is true for what never ends by itself.
	songs   time.Duration
	endless bool
	// brief is true for what is over at once: announcements, and scenes that start nothing.
	brief bool
	// without are zones of the plan that aren't in zones, because people chose something there after the planned start.
	without []string
}

// contents returns store.ErrNotFound if something was deleted.
func (s *Service) contents(ctx context.Context, plan model.SchedulePlan) (contents, error) {
	what := contents{item: plan.Item, zones: plan.ZoneIDs, repeat: plan.Repeat}
	if plan.SceneID != "" {
		var err error
		if what.item, err = s.Scenes.Content(ctx, plan.SceneID); err != nil {
			return what, err
		}
		if what.zones, err = s.Scenes.Zones(ctx, plan.SceneID); err != nil {
			return what, err
		}
	}
	switch {
	case what.item == nil || what.item.Kind == kindAnnouncement:
		what.brief = true
	case what.repeat != "" || !slices.Contains(songKinds, what.item.Kind):
		what.endless = true
	case plan.End == "" && plan.Length == 0: // Otherwise, it doesn't matter.
		var err error
		what.songs, err = s.Store.PlayLength(ctx, *what.item)
		return what, err
	}
	return what, nil
}

// name checks that what a plan plays exists, and returns what it is called. It can ask receivers and Radio Browser.
func (s *Service) name(ctx context.Context, plan model.SchedulePlan) (string, error) {
	known, name, err := s.savedName(ctx, plan)
	switch {
	case !known:
		return s.Player.Name(ctx, *plan.Item)
	case err == nil && name == "" && isAnnouncement(plan.Item):
		return "", errUnsaved
	}
	return name, err
}

// currentName is name for lists: it asks nobody, and returns the last known name of what receivers and Radio Browser have.
func (s *Service) currentName(ctx context.Context, one store.Schedule) (string, error) {
	if known, name, err := s.savedName(ctx, one.Plan); known {
		return name, err
	}
	return one.Label, nil
}

// foundStation starts the IDs of stations that aren't saved. They can't be deleted.
const foundStation = "rb-"

// savedName looks in the database. known is false if the name isn't there.
func (s *Service) savedName(ctx context.Context, plan model.SchedulePlan) (known bool, name string, err error) {
	switch {
	case plan.SceneID != "":
		scene, err := s.Store.Scene(ctx, plan.SceneID)
		return true, scene.Name, err
	case plan.Item.Kind == kindAnnouncement:
		a, err := s.Store.Announcement(ctx, plan.Item.ID)
		return true, a.Name, err
	case slices.Contains(receiverKinds, plan.Item.Kind), strings.HasPrefix(plan.Item.ID, foundStation):
		return false, "", nil
	case plan.Item.Kind != "station" && !slices.Contains(songKinds, plan.Item.Kind):
		return true, "", invalid("choose what to play")
	}
	name, err = s.Store.ItemName(ctx, *plan.Item)
	return true, name, err
}
