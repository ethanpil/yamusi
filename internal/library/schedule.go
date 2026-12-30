package library

import (
	"context"
	"time"

	"github.com/ethanpil/yamusi/internal/store"
)

// Scheduled scans start at this time, when a household is likely asleep. Those that run every hour
// start at the same minute.
const (
	scanHour   = 3
	scanMinute = 20
)

// lastDue returns the latest time, up to now, at which a scan was planned. It reports false if
// scans only run by hand.
func lastDue(every string, now time.Time) (time.Time, bool) {
	year, month, day := now.Date()
	at := func(year int, month time.Month, day int) time.Time {
		return time.Date(year, month, day, scanHour, scanMinute, 0, 0, now.Location())
	}
	switch every {
	case "hourly":
		due := time.Date(year, month, day, now.Hour(), scanMinute, 0, 0, now.Location())
		if due.After(now) {
			due = due.Add(-time.Hour)
		}
		return due, true
	case "daily":
		due := at(year, month, day)
		if due.After(now) {
			due = at(year, month, day-1)
		}
		return due, true
	case "weekly": // On Sundays.
		sunday := day - int(now.Weekday())
		due := at(year, month, sunday)
		if due.After(now) {
			due = at(year, month, sunday-7)
		}
		return due, true
	case "monthly":
		due := at(year, month, 1)
		if due.After(now) {
			due = at(year, month-1, 1)
		}
		return due, true
	default:
		return time.Time{}, false
	}
}

// scanDue reports whether a planned scan hasn't happened yet. That includes one from a time when
// yamusi was off, and the very first one.
func scanDue(every string, last, now time.Time) bool {
	due, ok := lastDue(every, now)
	// A last scan in the future means that the clock was wrong.
	return ok && (last.Before(due) || last.After(now))
}

// checkSchedule requests a full scan when it is time. It reads the setting each time, so a change
// needs no notice.
func (s *Service) checkSchedule(ctx context.Context) {
	now := s.now() // Before the setting, so that a new time never meets an old setting.
	settings, err := store.GeneralSettings.Get(ctx, s.store)
	if err != nil {
		s.logUnlessDone(ctx, "couldn't read when to scan the library", err)
		return
	}
	state, err := scanSetting.Get(ctx, s.store)
	if err != nil {
		s.logUnlessDone(ctx, "couldn't read when the library was last scanned", err)
		return
	}
	last := state.LastScan
	if s.tried.After(last) {
		last = s.tried // A scan that failed waits for the next time, or it would repeat forever.
	}
	if scanDue(settings.ScanEvery, last, now) {
		s.Scan()
	}
}

func (s *Service) logUnlessDone(ctx context.Context, msg string, err error) {
	if ctx.Err() == nil {
		s.log.Error(msg, "error", err)
	}
}

// scanWatchable requests a scan of every local folder at the start. It sets up the watches, and
// finds what changed while yamusi was off. Folders that can't be reached are scanned too, so that
// they are marked as away and noticed when they are back.
func (s *Service) scanWatchable(ctx context.Context) {
	folders, err := s.presentFolders(ctx)
	if err != nil {
		s.logUnlessDone(ctx, "couldn't list the music folders", err)
		return
	}
	for _, folder := range folders {
		if s.watch.canWatch(ctx, folder.Path) {
			s.request(wholeFolder(folder.ID))
		}
	}
}
