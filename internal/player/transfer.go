package player

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/ethanpil/yamusi/internal/house"
)

// TransferRequest asks that a stream plays in other zones from now on.
type TransferRequest struct {
	StreamID string
	// ZoneIDs are the selected zones. Those that hear the stream stop, unless they are in To. If others hear it, too,
	// Transfer asks about them.
	ZoneIDs []string
	// To are the zones that hear it from now on.
	To      []string
	Resolve string
}

// Transfer moves a stream of yamusi to other zones, with its queue and position. If it can't play in any new zone, it goes on
// where it was.
func (p *Player) Transfer(ctx context.Context, req TransferRequest) (*Outcome, error) {
	if err := p.available(); err != nil {
		return nil, err
	}
	if len(req.To) == 0 {
		return nil, invalid("choose a zone")
	}
	if err := p.checkTransfer(req.StreamID); err != nil {
		return nil, err
	}
	from := p.leaving(req)
	zones := union(req.To, from)
	a, err := p.begin(ctx, zones, claim{keep: req.StreamID, resolve: req.Resolve})
	if err != nil {
		return nil, err
	}
	defer a.end()
	before := a.moment(zones)
	p.mu.Lock()
	s := p.find(req.StreamID)
	if s == nil {
		p.mu.Unlock()
		return nil, gone("find the music to move")
	}
	keep := s.route.ReceiverID
	p.mu.Unlock()
	changed := false
	result, err := p.house.Connect(a.ctx, house.ConnectRequest{ //nolint:contextcheck // a.ctx comes from ctx.
		ZoneIDs: req.To, From: from, Keep: keep, Leaves: true, Resolve: req.Resolve,
		Before: func(now house.Saved) { changed, before.saved = true, now },
	})
	if result != nil {
		a.settle(result, s, chosen(zones, req.Resolve))
	}
	if err != nil {
		if changed && !errors.Is(err, ErrSuperseded) && a.ctx.Err() == nil {
			err = p.stayPut(a, s, before, err)
		}
		return nil, err
	}
	p.mu.Lock()
	s.lost, s.off = nil, nil // Zones that were away must not get it back when it plays elsewhere.
	p.mu.Unlock()
	out := newOutcome(result)
	out.StreamID, out.UndoID = s.id, p.remember(before, result)
	return out, nil
}

// checkTransfer refuses what can't play elsewhere.
func (p *Player) checkTransfer(streamID string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch s := p.find(streamID); {
	case s != nil && s.item.Kind == "announcement":
		return invalid("announcements can't move")
	case s != nil:
		return nil
	}
	if slices.ContainsFunc(p.foreign(), func(o house.Source) bool { return o.ID == streamID }) {
		return invalid("this source can't move. Play it in the other zones instead")
	}
	return gone("find the music to move")
}

// leaving returns the selected zones that music moves away from.
func (p *Player) leaving(req TransferRequest) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := p.find(req.StreamID)
	if s == nil {
		return nil
	}
	return slices.DeleteFunc(without(req.ZoneIDs, req.To), func(id string) bool { return !slices.Contains(s.route.ZoneIDs, id) })
}

// stayPut puts everything back after music couldn't move, and lets it go on where it was. It returns the reason, with the
// zones that didn't get their music back.
func (p *Player) stayPut(a *action, s *stream, m *Moment, reason error) error {
	p.log.Info("music couldn't move, so it stays", "stream", s.id)
	p.mu.Lock()
	p.house.Own(s.route.ReceiverID, true)
	// If the receiver stopped, that was yamusi. So the music starts again there, at its position.
	s.disturbed = true
	p.mu.Unlock()
	p.house.LookAgain(a.ctx, m.zones())
	since := p.house.Save(m.zones())
	out, err := p.restoreIn(a, m, &since, "")
	if err != nil {
		p.log.Warn("couldn't put zones back after music couldn't move", "error", err)
	} else if len(out.Failed) > 0 {
		p.log.Warn("couldn't put zones back after music couldn't move", "zones", out.Failed)
		for _, failure := range out.Failed {
			if text := strings.TrimSuffix(failure.Text, "."); !strings.Contains(reason.Error(), text) {
				reason = fmt.Errorf("%w. %s", reason, text)
			}
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.offerLost(m, "Yamusi couldn't bring this back")
	return reason
}

// goHome lets streams return that moved away completely, before the zones where they play now get back what they did. Those
// would end them otherwise. It returns since with what the zones do then, and the zones whose music has to begin again.
func (p *Player) goHome(a *action, m *Moment, rejoins []rejoin, req house.RestoreRequest, out *Outcome) (since *house.Saved, again []string, err error) {
	if req.Since != nil {
		since = &house.Saved{At: req.Since.At, Zones: slices.Clone(req.Since.Zones), Tuners: req.Since.Tuners, Parties: req.Since.Parties}
	}
	for _, r := range rejoins {
		p.mu.Lock()
		keep, now := r.stream.route.ReceiverID, slices.Clone(r.stream.route.ZoneIDs)
		p.mu.Unlock()
		// Somebody can have moved it there since. The house can't tell, because the lead changes also when a zone leaves.
		theirs := m.after != nil && len(without(now, m.after[r.stream.id])) > 0
		// Or it never moved: it only went on without some zones, and others that heard it then still do.
		past := slices.IndexFunc(m.streams, func(was *stream) bool { return was.id == r.stream.id })
		stayed := past >= 0 && overlap(now, m.streams[past].route.ZoneIDs)
		if theirs || stayed || overlap(now, r.zones) || len(without(now, m.zones())) > 0 {
			continue // It goes on by itself.
		}
		result, err := p.house.Connect(a.ctx, house.ConnectRequest{
			ZoneIDs: r.zones, From: now, Keep: keep, Leaves: true, Over: req.Over, Return: req.Return,
		})
		if result != nil {
			a.settle(result, r.stream, nil)
		}
		if err != nil {
			if errors.Is(err, ErrSuperseded) || a.ctx.Err() != nil {
				return since, nil, err
			}
			p.log.Info("music couldn't go back directly, so it begins again", "stream", r.stream.id, "error", err)
			again = append(again, r.zones...)
			continue
		}
		out.StreamID = r.stream.id
		if since == nil {
			continue
		}
		for _, z := range p.house.Save(now).Zones {
			theirs := !slices.ContainsFunc(result.Before.Zones, func(was house.SavedZone) bool { return was.ID == z.ID })
			if i := slices.IndexFunc(since.Zones, func(was house.SavedZone) bool { return was.ID == z.ID }); i >= 0 && !theirs {
				since.Zones[i] = z
			}
		}
	}
	return since, again, nil
}
