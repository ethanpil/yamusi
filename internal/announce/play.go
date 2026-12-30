package announce

import (
	"cmp"
	"context"
	"errors"
	"path/filepath"
	"slices"
	"time"

	"github.com/ethanpil/yamusi/internal/house"
	"github.com/ethanpil/yamusi/internal/media"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/player"
	"github.com/ethanpil/yamusi/internal/store"
)

const (
	// leadIn is silence before an announcement. Receivers swallow the first moment while they turn up.
	leadIn = 600 * time.Millisecond
	// prepareTime is how long the conversion for receivers may delay an announcement.
	prepareTime = time.Minute
)

// Files tells the media server where the recordings are.
type Files struct{ Store *store.Store }

// ClipFile implements media.ClipSource.
func (f Files) ClipFile(ctx context.Context, id string) (media.ClipFile, error) {
	a, err := f.Store.Announcement(ctx, id)
	return media.ClipFile{Name: filepath.Join(directory, a.File), Duration: a.Duration}, err
}

// Resolver lets the player go on with an announcement after a restart.
func Resolver(db *store.Store, m Media) player.Resolver {
	return player.ResolverFunc(func(ctx context.Context, item model.PlayItem) (*player.Program, error) {
		a, err := db.Announcement(ctx, item.ID)
		if err != nil {
			return nil, err
		}
		what := live(a, m)
		return &player.Program{From: title(a), Live: &what}, nil
	})
}

func title(a store.Announcement) string { return cmp.Or(a.Name, "Announcement") }

func live(a store.Announcement, m Media) player.Live {
	return player.Live{
		Now:      model.NowPlaying{Kind: Kind, Title: title(a), Duration: (a.Duration + leadIn).Seconds()},
		Duration: a.Duration + leadIn,
		Media: func(ctx context.Context, q player.LiveRequest) (media.Item, error) {
			return m.Clip(ctx, media.ClipRequest{ReceiverHost: q.ReceiverHost, ClipID: a.ID, LeadIn: leadIn, Tag: q.Tag})
		},
	}
}

var errUndisturbed = invalid("do not disturb is on there. Choose another zone")

// Request asks to play an announcement.
type Request struct {
	ID      string
	ZoneIDs []string
	// Volume in percent replaces the announcement volume of each zone, up to its maximum. It may be nil.
	Volume *int
	// Resolve is the ID of the chosen option of an earlier *model.Conflict, or house.ResolveAuto.
	Resolve string
}

// Result says what became of a request.
type Result struct {
	player.Outcome
	// Skipped are zones with do not disturb.
	Skipped []string
	// Queued says that it plays after another announcement, so Outcome is still empty.
	Queued bool
}

// Announce plays an announcement for a schedule. It is Play with the usual volumes.
func (s *Service) Announce(ctx context.Context, id string, zoneIDs []string, resolve string) (*player.Outcome, error) {
	result, err := s.Play(ctx, Request{ID: id, ZoneIDs: zoneIDs, Resolve: resolve})
	if err != nil {
		return nil, err
	}
	return &result.Outcome, nil
}

// Play interrupts what the zones play with an announcement. It returns when the zones are ready, or at once if another
// announcement comes first. The rest goes on by itself.
func (s *Service) Play(ctx context.Context, req Request) (*Result, error) {
	a, err := s.Store.Announcement(ctx, req.ID)
	if err != nil {
		return nil, err
	}
	result := &Result{}
	var zones []string
	for _, id := range req.ZoneIDs {
		z, err := s.House.Zone(id)
		switch {
		case err != nil:
			return nil, err
		case slices.Contains(zones, id) || slices.Contains(result.Skipped, id):
		case z.DoNotDisturb:
			result.Skipped = append(result.Skipped, id)
		default:
			zones = append(zones, id)
		}
	}
	if len(zones) == 0 {
		return nil, errUndisturbed
	}
	req.ZoneIDs = zones
	s.use(a.ID, 1)
	if s.takeTurn() {
		// The music goes on during the conversion.
		if err = s.prepare(ctx, a, zones); err == nil {
			err = s.interrupt(ctx, a, req, &result.Outcome)
		}
		if err != nil {
			s.passTurn(a.ID)
			return nil, err
		}
		return result, nil
	}
	if err := s.enqueue(a, req); err != nil {
		s.use(a.ID, -1)
		return nil, err
	}
	result.Queued = true
	return result, nil
}

// takeTurn reports whether nothing else plays or waits.
func (s *Service) takeTurn() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.waiting > 0 {
		return false
	}
	select {
	case s.turn <- struct{}{}:
		return true
	default:
		return false
	}
}

// passTurn lets the next one play. id is the announcement that is over.
func (s *Service) passTurn(id string) {
	s.use(id, -1)
	<-s.turn
}

func (s *Service) use(id string, n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.used[id] += n; s.used[id] <= 0 {
		delete(s.used, id)
	}
}

// enqueue lets an announcement play after the others. Questions come now, while someone is there to answer them.
func (s *Service) enqueue(a store.Announcement, req Request) error {
	err := s.House.CheckConnect(house.ConnectRequest{ZoneIDs: req.ZoneIDs, Resolve: req.Resolve, Avoid: s.undisturbed()})
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.waiting >= maxQueue {
		return invalid("too many announcements are waiting. Try again later")
	}
	if s.base.Err() != nil {
		return s.base.Err()
	}
	s.waiting++
	s.jobs.Go(func() { s.await(a, req) })
	return nil
}

// await plays an announcement when it is its turn. Those that wait longest come first.
func (s *Service) await(a store.Announcement, req Request) {
	ctx := s.base
	err := s.prepare(ctx, a, req.ZoneIDs)
	if err == nil {
		select {
		case s.turn <- struct{}{}:
		case <-ctx.Done():
			err = ctx.Err()
		}
	}
	s.mu.Lock()
	s.waiting--
	s.mu.Unlock()
	if err == nil {
		if _, err = s.Store.Announcement(ctx, a.ID); err == nil {
			err = s.interrupt(ctx, a, req, &player.Outcome{})
		}
		if err != nil {
			s.passTurn(a.ID)
		}
	} else {
		s.use(a.ID, -1)
	}
	switch {
	case err == nil, ctx.Err() != nil, errors.Is(err, store.ErrNotFound), errors.Is(err, player.ErrSuperseded),
		errors.Is(err, errUndisturbed):
		// It was deleted, or somebody wants something else there.
	default:
		s.Log.Warn("an announcement didn't play", "error", err)
		s.Player.Notify(player.LevelWarning, model.Isolated(title(a))+" didn't play. Try it again.")
	}
}

// interrupt plays an announcement, and passes the turn on when the zones are back. If it returns an error, the caller
// does that.
func (s *Service) interrupt(ctx context.Context, a store.Announcement, req Request, out *player.Outcome) error {
	quiet := s.undisturbed() // It can be new, if the announcement had to wait.
	zones := slices.DeleteFunc(slices.Clone(req.ZoneIDs), func(id string) bool { return slices.Contains(quiet, id) })
	if len(zones) == 0 {
		return errUndisturbed
	}
	result, err := s.Player.Interrupt(ctx, player.InterruptRequest{
		ZoneIDs: zones, Item: model.PlayItem{Kind: Kind, ID: a.ID}, Live: live(a, s.Media),
		Avoid: quiet, Resolve: req.Resolve,
		Volume: func(zoneID string) int {
			z, _ := s.House.Zone(zoneID)
			if req.Volume != nil {
				return min(*req.Volume, z.MaxVolume)
			}
			return min(z.AnnounceVolume, z.MaxVolume)
		},
		Done: func(err error) {
			if errors.Is(err, player.ErrNotHeard) {
				s.Log.Warn("an announcement didn't play to its end", "error", err)
				s.Player.Notify(player.LevelWarning, model.Isolated(title(a))+" didn't play to the end. Try it again.")
			}
			s.passTurn(a.ID)
		},
	})
	if err != nil {
		return err
	}
	*out = *result
	return nil
}

// undisturbed lists the zones with do not disturb. No answer to a question may add them.
func (s *Service) undisturbed() []string {
	var ids []string
	for _, r := range s.House.Receivers() {
		for _, z := range r.Zones {
			if z.DoNotDisturb {
				ids = append(ids, z.ID)
			}
		}
	}
	return ids
}

// prepare converts an announcement for receivers. The result is the same for all of them.
func (s *Service) prepare(ctx context.Context, a store.Announcement, zones []string) error {
	host := ""
	for _, r := range s.House.Receivers() {
		if slices.ContainsFunc(r.Zones, func(z model.Zone) bool { return slices.Contains(zones, z.ID) }) {
			host = r.Host
		}
	}
	item, err := s.Media.Clip(ctx, media.ClipRequest{ReceiverHost: host, ClipID: a.ID, LeadIn: leadIn})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, prepareTime)
	defer cancel()
	return s.Media.Prepare(ctx, item)
}
