package schedule

import (
	"slices"
	"time"

	"github.com/ethanpil/yamusi/internal/model"
)

// This file only calculates. Local times are minutes on the wall clock since the beginning of 1970, as if every day had 24
// hours. instant turns them into real times, and it never changes their order. So what doesn't overlap on the wall clock
// never overlaps in reality, not even when daylight saving time begins or ends.

const (
	day  = 24 * 60
	week = 7 * day
)

var weekdays = []model.Weekday{"sunday", "monday", "tuesday", "wednesday", "thursday", "friday", "saturday"}

// timing says when a schedule plays.
type timing struct {
	// once is the only day, counted from 1970-01-01, or -1 for one that runs every week on days.
	once int
	days [7]bool // From Sunday.
	// start is in minutes from midnight.
	start int
	// length is in minutes. It is 0 for something that is over at once.
	length int
	// open means that it ends with its music, so that length is only a guess.
	open bool
	// real means that people chose a length, and not the time of the end.
	real bool
}

// newTiming takes a plan that was checked. songs is how long its music plays if it has no other end.
func newTiming(p model.SchedulePlan, songs time.Duration) timing {
	t := timing{once: -1, start: minutes(p.Start)}
	if p.Date != "" {
		date, _ := time.Parse(time.DateOnly, p.Date)
		t.once = dayOf(date)
	}
	for _, name := range p.Weekdays {
		if i := slices.Index(weekdays, name); i >= 0 {
			t.days[i] = true
		}
	}
	switch {
	case p.End != "":
		t.length = mod(minutes(p.End)-t.start, day)
	case p.Length > 0:
		t.length, t.real = p.Length, true
	default:
		t.length, t.open = int((songs+time.Minute-1)/time.Minute), true
	}
	return t
}

// minutes reads a time such as 07:30.
func minutes(text string) int {
	t, _ := time.Parse(clockLayout, text)
	return t.Hour()*60 + t.Minute()
}

const clockLayout = "15:04"

// mod is never negative, unlike %.
func mod(a, b int) int { return ((a % b) + b) % b }

// dayOf counts the days from 1970-01-01 to the date that a time shows.
func dayOf(t time.Time) int {
	y, m, d := t.Date()
	return int(time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Unix() / (day * 60))
}

func dateOf(d int) time.Time { return time.Unix(int64(d)*day*60, 0).UTC() }

// on reports whether it runs on a day.
func (t timing) on(d int) bool {
	if t.once >= 0 {
		return d == t.once
	}
	return t.days[mod(d+int(time.Thursday), 7)] // 1970-01-01 was a Thursday.
}

// overlap reports whether two schedules ever play at the same time.
func overlap(a, b timing) bool {
	if a.length == 0 || b.length == 0 {
		return false
	}
	if a.once >= 0 && b.once >= 0 {
		from, to := a.once*day+a.start, b.once*day+b.start
		return from < to+b.length && to < from+a.length
	}
	for _, from := range a.starts() {
		for _, to := range b.starts() {
			if mod(to-from, week) < a.length || mod(from-to, week) < b.length {
				return true
			}
		}
	}
	return false
}

// overlapsItself reports whether it still plays when it starts again.
func (t timing) overlapsItself() bool {
	starts := t.starts()
	if t.once >= 0 || len(starts) == 0 {
		return false
	}
	for i, from := range starts {
		next := starts[(i+1)%len(starts)]
		if gap := mod(next-from-1, week) + 1; t.length > gap {
			return true
		}
	}
	return false
}

// starts lists its starts in minutes from the beginning of a week, in order.
func (t timing) starts() []int {
	if t.once >= 0 {
		return []int{mod(t.once+int(time.Thursday), 7)*day + t.start}
	}
	var list []int
	for i, on := range t.days {
		if on {
			list = append(list, i*day+t.start)
		}
	}
	return list
}

// occurrence is one time that a schedule runs.
type occurrence struct {
	start time.Time
	// end is zero if it ends with its music.
	end time.Time
	// day is the local date of the start, counted from 1970-01-01.
	day int
}

// at returns the occurrence of a day. It is false if there is none. That includes the rare night in which the clock jumps
// over all of it.
func (t timing) at(d int, loc *time.Location) (occurrence, bool) {
	if !t.on(d) {
		return occurrence{}, false
	}
	from := d*day + t.start
	o := occurrence{start: instant(from, loc), day: d}
	if t.open {
		return o, true
	}
	o.end = instant(from+t.length, loc)
	if t.real {
		// An hour is an hour, also in the night with 25 of them. In the one with 23, it ends early instead of playing into
		// the next schedule.
		o.end = earlier(o.end, o.start.Add(time.Duration(t.length)*time.Minute))
	}
	return o, o.start.Before(o.end)
}

// next returns the first occurrence that starts after a time.
func (t timing) next(after time.Time, loc *time.Location) (occurrence, bool) {
	from, to := dayOf(after.In(loc))-1, dayOf(after.In(loc))+15 // One can fall away.
	if t.once >= 0 {
		from, to = t.once, t.once
	}
	for d := from; d <= to; d++ {
		if o, ok := t.at(d, loc); ok && o.start.After(after) {
			return o, true
		}
	}
	return occurrence{}, false
}

// instant returns when the wall clock shows a time. If it shows it twice, that is the first time. If it jumps over it, that
// is the moment of the jump.
func instant(wall int, loc *time.Location) time.Time {
	date := dateOf(0).AddDate(0, 0, (wall-mod(wall, day))/day)
	t := time.Date(date.Year(), date.Month(), date.Day(), 0, mod(wall, day), 0, 0, loc)
	since, until := t.ZoneBounds()
	switch shows := dayOf(t)*day + t.Hour()*60 + t.Minute(); {
	case shows > wall:
		return since
	case shows < wall:
		return until
	case since.IsZero():
		return t
	}
	_, before := since.Add(-time.Second).Zone()
	_, now := t.Zone()
	if first := t.Add(-time.Duration(before-now) * time.Second); before > now && first.Before(since) {
		return first
	}
	return t
}

func earlier(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}
