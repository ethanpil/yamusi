package schedule

import (
	"fmt"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/model"
)

// zones have all kinds of jumps: an hour, half an hour, at midnight, and a whole day in Samoa in 2011.
var testZones = []string{
	"UTC", "America/New_York", "Europe/Berlin", "Australia/Lord_Howe", "America/Sao_Paulo", "Asia/Kolkata", "Pacific/Apia", "Africa/Casablanca",
}

func location(t testing.TB, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Skip("this computer doesn't know time zones")
	}
	return loc
}

// wallMinutes marks the minutes in which a schedule plays, from a day on. It is slow and simple.
func wallMinutes(t timing, first, days int) []bool {
	out := make([]bool, days*day)
	for d := first - t.length/day - 1; d < first+days; d++ {
		if !t.on(d) {
			continue
		}
		for m := range t.length {
			if at := (d-first)*day + t.start + m; at >= 0 && at < len(out) {
				out[at] = true
			}
		}
	}
	return out
}

func bothPlay(a, b timing, first, days int) bool {
	x, y := wallMinutes(a, first, days), wallMinutes(b, first, days)
	for i := range x {
		if x[i] && y[i] {
			return true
		}
	}
	return false
}

// TestOverlapExhaustive tries all pairs of a coarse grid, where every edge touches some other edge.
func TestOverlapExhaustive(t *testing.T) {
	const once = 20_000 // A day in 2024.
	var all []timing
	for start := 0; start < day; start += day / 4 {
		for length := 0; length <= day; length += day / 4 {
			for d := range 7 {
				weekly := timing{once: -1, start: start, length: length}
				weekly.days[d] = true
				all = append(all, weekly)
			}
			for d := range 3 {
				all = append(all, timing{once: once + d, start: start, length: length})
			}
			both := timing{once: -1, start: start, length: length}
			both.days[0], both.days[6] = true, true
			all = append(all, both)
		}
	}
	masks := make([][]bool, len(all))
	for i, a := range all {
		masks[i] = wallMinutes(a, once-7, 21)
	}
	for i, a := range all {
		for j, b := range all {
			want := false
			for m := 0; m < len(masks[i]); m += day / 4 {
				want = want || masks[i][m] && masks[j][m]
			}
			if got := overlap(a, b); got != want {
				t.Fatalf("%+v and %+v: got %v, want %v", a, b, got, want)
			}
		}
	}
}

func randomTiming(r *rand.Rand, first int) timing {
	t := timing{once: -1, start: r.IntN(day), length: 1 + r.IntN(day), real: r.IntN(2) == 0}
	if r.IntN(3) == 0 { // Around the hours in which clocks jump.
		t.start = r.IntN(5 * 60)
	}
	if r.IntN(2) == 0 {
		t.length = 1 + r.IntN(180)
	}
	if r.IntN(3) == 0 {
		t.once = first + r.IntN(14)
		return t
	}
	for range 1 + r.IntN(3) {
		t.days[r.IntN(7)] = true
	}
	return t
}

// TestOverlapRandom compares overlap with single minutes, also for music that plays for days.
func TestOverlapRandom(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for range 4000 {
		first := 15_000 + r.IntN(10_000)
		a, b := randomTiming(r, first), randomTiming(r, first)
		if r.IntN(10) == 0 {
			a.length, a.real, a.open = r.IntN(3*day), false, true
		}
		if got, want := overlap(a, b), bothPlay(a, b, first-7, 28); got != want || got != overlap(b, a) {
			t.Fatalf("%+v and %+v: got %v, want %v", a, b, got, want)
		}
	}
}

// TestNoOverlapInReality checks what makes the wall clock good enough: what passes overlap never plays at the same time,
// not even when clocks jump.
func TestNoOverlapInReality(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	jumps := 0
	for _, name := range testZones {
		loc := location(t, name)
		// Days around each jump in some years.
		var days []int
		for at := time.Date(2010, 1, 1, 0, 0, 0, 0, loc); at.Year() < 2028; {
			_, until := at.ZoneBounds()
			if until.IsZero() {
				break
			}
			days, at = append(days, dayOf(until)), until
		}
		days = append(days, 20_000)
		jumps += len(days)
		for range 4000 {
			first := days[r.IntN(len(days))] - 7
			a, b := randomTiming(r, first), randomTiming(r, first)
			if overlap(a, b) {
				continue
			}
			for x := first; x < first+14; x++ {
				for y := x - 2; y <= x+2; y++ {
					one, ok := a.at(x, loc)
					two, also := b.at(y, loc)
					if ok && also && one.start.Before(two.end) && two.start.Before(one.end) {
						t.Fatalf("%s: %+v from %v to %v, and %+v from %v to %v", name, a, one.start, one.end, b, two.start, two.end)
					}
				}
			}
		}
	}
	if jumps < 100 {
		t.Errorf("only %d jumps: the test needs more", jumps)
	}
}

// TestInstant checks each minute around jumps against a clock that really runs.
func TestInstant(t *testing.T) {
	for _, tt := range []struct{ zone, from string }{
		{"America/New_York", "2026-03-07"}, {"America/New_York", "2026-10-31"}, {"Europe/Berlin", "2026-03-28"}, {"Europe/Berlin", "2026-10-24"},
		{"Australia/Lord_Howe", "2026-04-04"}, {"Australia/Lord_Howe", "2026-10-03"}, {"America/Sao_Paulo", "2017-10-14"},
		{"America/Sao_Paulo", "2018-02-16"}, {"Pacific/Apia", "2011-12-29"}, {"Asia/Kolkata", "2026-03-28"},
	} {
		loc := location(t, tt.zone)
		begin, err := time.ParseInLocation(time.DateOnly, tt.from, loc)
		if err != nil {
			t.Fatal(err)
		}
		first := dayOf(begin) * day
		// The first moment at which the clock shows a minute or a later one.
		at := begin
		for wall := first; wall < first+3*day; wall++ {
			for dayOf(at)*day+at.Hour()*60+at.Minute() < wall {
				at = at.Add(time.Minute)
			}
			if got := instant(wall, loc); !got.Equal(at) {
				t.Fatalf("%s: %s %02d:%02d is %v, want %v", tt.zone, dateOf(wall/day).Format(time.DateOnly), wall%day/60, wall%60, got, at)
			}
		}
	}
}

func TestOccurrences(t *testing.T) {
	const layout = "2006-01-02 15:04 MST"
	for _, tt := range []struct {
		name, zone  string
		plan        model.SchedulePlan
		songs       time.Duration
		after       string
		start, end  string
		thenStarts  string // The one after that.
		nothingElse bool
	}{
		{name: "weekly, later today", plan: model.SchedulePlan{Weekdays: []model.Weekday{"wednesday"}, Start: "07:30", End: "08:00"},
			after: "2026-12-30 07:29 EST", start: "2026-12-30 07:30 EST", end: "2026-12-30 08:00 EST", thenStarts: "2027-01-06 07:30 EST"},
		{name: "weekly, just started", plan: model.SchedulePlan{Weekdays: []model.Weekday{"wednesday", "friday"}, Start: "07:30", End: "08:00"},
			after: "2026-12-30 07:30 EST", start: "2027-01-01 07:30 EST", end: "2027-01-01 08:00 EST", thenStarts: "2027-01-06 07:30 EST"},
		{name: "over midnight", plan: model.SchedulePlan{Date: "2026-12-31", Start: "23:00", End: "01:00"},
			after: "2026-12-30 07:29 EST", start: "2026-12-31 23:00 EST", end: "2027-01-01 01:00 EST", nothingElse: true},
		{name: "with its own length", plan: model.SchedulePlan{Date: "2026-12-31", Start: "23:00"}, songs: time.Hour,
			after: "2026-12-30 07:29 EST", start: "2026-12-31 23:00 EST", nothingElse: true},
		{name: "a start that doesn't exist", plan: model.SchedulePlan{Weekdays: []model.Weekday{"sunday"}, Start: "02:30", End: "03:15"},
			after: "2026-03-07 12:00 EST", start: "2026-03-08 03:00 EDT", end: "2026-03-08 03:15 EDT", thenStarts: "2026-03-15 02:30 EDT"},
		{name: "none of it exists", plan: model.SchedulePlan{Weekdays: []model.Weekday{"sunday"}, Start: "02:10", End: "02:50"},
			after: "2026-03-07 12:00 EST", start: "2026-03-15 02:10 EDT", end: "2026-03-15 02:50 EDT", thenStarts: "2026-03-22 02:10 EDT"},
		{name: "the clock jumps over a short one with a length", plan: model.SchedulePlan{Date: "2026-03-08", Start: "01:45", Length: 90},
			after: "2026-03-07 12:00 EST", start: "2026-03-08 01:45 EST", end: "2026-03-08 03:15 EDT", nothingElse: true},
		{name: "a start that exists twice", plan: model.SchedulePlan{Weekdays: []model.Weekday{"sunday"}, Start: "01:30", End: "02:15"},
			after: "2026-10-31 12:00 EDT", start: "2026-11-01 01:30 EDT", end: "2026-11-01 02:15 EST", thenStarts: "2026-11-08 01:30 EST"},
		{name: "a length stays the same", plan: model.SchedulePlan{Weekdays: []model.Weekday{"sunday"}, Start: "01:30", Length: 45},
			after: "2026-10-31 12:00 EDT", start: "2026-11-01 01:30 EDT", end: "2026-11-01 01:15 EST", thenStarts: "2026-11-08 01:30 EST"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			loc := location(t, "America/New_York")
			parse := func(text string) time.Time {
				at, err := time.ParseInLocation(layout, text, loc)
				if err != nil {
					t.Fatal(err)
				}
				return at
			}
			timing := newTiming(tt.plan, tt.songs)
			got, ok := timing.next(parse(tt.after), loc)
			if !ok || !got.start.Equal(parse(tt.start)) {
				t.Fatalf("starts %v, want %s", got.start, tt.start)
			}
			if tt.end == "" && !got.end.IsZero() || tt.end != "" && !got.end.Equal(parse(tt.end)) {
				t.Errorf("ends %v, want %q", got.end, tt.end)
			}
			then, ok := timing.next(got.start, loc)
			if ok == tt.nothingElse || ok && !then.start.Equal(parse(tt.thenStarts)) {
				t.Errorf("then starts %v, want %q", then.start, tt.thenStarts)
			}
		})
	}
}

func TestOverlapsItself(t *testing.T) {
	daily := [7]bool{true, true, true, true, true, true, true}
	for _, tt := range []struct {
		timing
		want bool
	}{
		{timing{once: -1, days: daily, length: day}, false},
		{timing{once: -1, days: daily, length: day + 1}, true},
		{timing{once: -1, days: [7]bool{1: true}, length: week}, false},
		{timing{once: -1, days: [7]bool{1: true}, length: week + 1}, true},
		{timing{once: -1, days: [7]bool{0: true, 6: true}, length: day + 1}, true},
		{timing{once: 20_000, length: 3 * week}, false},
	} {
		if got := tt.overlapsItself(); got != tt.want {
			t.Errorf("%+v: got %v", tt.timing, got)
		}
	}
	if fmt.Sprint(mod(-1, 7)) != "6" {
		t.Error("mod is wrong")
	}
}

// firstAt searches minute by minute for the first time at which clocks show a time of a day or a later one.
func firstAt(d, minute int, loc *time.Location) time.Time {
	at := time.Date(1970, 1, 1+d, 0, 0, 0, 0, time.UTC).Add(-26 * time.Hour)
	for {
		local := at.In(loc)
		if today := dayOf(local); today > d || today == d && local.Hour()*60+local.Minute() >= minute {
			return at
		}
		at = at.Add(time.Minute)
	}
}

// TestRandomWeeks lets random schedules run for a week around a jump of the clocks. The service must refuse those that
// overlap, and zones must play exactly when single minutes say so.
func TestRandomWeeks(t *testing.T) {
	const step = 5
	r := rand.New(rand.NewPCG(5, 6))
	for _, name := range testZones {
		loc := location(t, name)
		jump := 20_000
		if _, until := time.Date(2010+r.IntN(10), 1+time.Month(r.IntN(12)), 1, 0, 0, 0, 0, loc).ZoneBounds(); !until.IsZero() {
			jump = dayOf(until)
		}
		first := jump - 3
		text := func(d int) string { return time.Unix(int64(d)*86400, 0).UTC().Format(time.DateOnly) }
		l := newLab(t, name, text(first)+" 12:00")
		type span struct{ from, to time.Time }
		plays := map[string][]span{}
		saved := map[string][]timing{}
		refused := 0
		for i := range 40 {
			one := randomTiming(r, first)
			one.start -= one.start % step
			one.length = min(max(one.length-one.length%step, step), day-step)
			if i%4 == 0 { // In the night of the jump.
				one = timing{once: jump, start: r.IntN(4*60/step) * step, length: step * (1 + r.IntN(20))}
			}
			zone := []string{bMain, cMain}[r.IntN(2)]
			_, err := l.Create(t.Context(), radioPlan(fmt.Sprint(name, " ", i), func(p *model.SchedulePlan) {
				clock := func(m int) string { return fmt.Sprintf("%02d:%02d", m/60%24, m%60) }
				p.ZoneIDs, p.Start, p.End, p.Weekdays = []string{zone}, clock(one.start), clock(one.start+one.length), nil
				for d, on := range one.days {
					if on {
						p.Weekdays = append(p.Weekdays, weekdays[d])
					}
				}
				if one.once >= 0 {
					p.Date = text(one.once)
				}
			}))
			if _, exists := one.at(one.once, loc); one.once >= 0 && (!exists || !firstAt(one.once, one.start, loc).After(l.time())) {
				continue // It is over or never comes, and is refused for that.
			}
			clash := false
			for _, other := range saved[zone] {
				clash = clash || bothPlay(one, other, first-7, 35)
			}
			if clash != (err != nil) {
				t.Fatalf("%s: %+v, clash %v: %v", name, one, clash, err)
			}
			if clash {
				refused++
				continue
			}
			saved[zone] = append(saved[zone], one)
			for d := first - 1; d < first+8; d++ {
				if !one.on(d) {
					continue
				}
				from, to := firstAt(d, one.start, loc), firstAt(d+(one.start+one.length)/day, (one.start+one.length)%day, loc)
				if from.After(l.time()) {
					plays[zone] = append(plays[zone], span{from, to})
				}
			}
		}
		starts := 0
		for at := l.time(); dayOf(at.In(loc)) < first+7; at = at.Add(step * time.Minute) {
			l.look(at)
			for _, zone := range []string{bMain, cMain} {
				want := false
				for _, p := range plays[zone] {
					want = want || !at.Before(p.from) && at.Before(p.to)
					if at.Equal(p.from) {
						starts++
					}
				}
				if z, _ := l.Zone(zone); z.Power != want {
					t.Fatalf("%s at %v: %s is on: %v. Schedules: %+v", name, at.In(loc), zone, z.Power, saved[zone])
				}
			}
		}
		if len(l.notices) > 0 || starts < 5 || refused == 0 {
			t.Errorf("%s: %d starts, %d refused, notices %q", name, starts, refused, l.notices)
		}
	}
}
