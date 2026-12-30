package radio

import (
	"context"
	"fmt"
	"time"

	"github.com/ethanpil/yamusi/internal/media"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/player"
	"github.com/ethanpil/yamusi/internal/store"
)

// clickPause is how long another start of a station doesn't count for Radio Browser. More often, it ignores them.
const clickPause = 24 * time.Hour

// Resolve is for the player. The ID is that of a saved station or of a search result.
func (s *Service) Resolve(ctx context.Context, item model.PlayItem) (*player.Program, error) {
	found, err := s.find(ctx, item.ID)
	if err != nil {
		return nil, err
	}
	st := found.Station
	if st.ID == "" {
		if err := s.store.SaveHeardStation(ctx, st, found.at); err != nil {
			return nil, err
		}
	}
	id := idOf(st)
	return &player.Program{From: st.Name, Live: &player.Live{
		Now: model.NowPlaying{Kind: "station", Title: st.Name, StationID: id, ArtURL: artURL(st)},
		Media: func(ctx context.Context, q player.LiveRequest) (media.Item, error) {
			item, err := s.media.Station(ctx, media.StationRequest{ReceiverHost: q.ReceiverHost, StationID: id, Tag: q.Tag})
			if err == nil {
				s.click(ctx, st.RadioBrowserID)
			}
			return item, err
		},
	}}, nil
}

// StationURL is for media. Anyone can add stations to Radio Browser.
func (s *Service) StationURL(ctx context.Context, id string) (address string, foreign bool, err error) {
	st, err := s.find(ctx, id)
	return st.URL, st.RadioBrowserID != "", err
}

// find returns a saved station or one from Radio Browser.
func (s *Service) find(ctx context.Context, id string) (foundStation, error) {
	if uuid, ok := browserID(id); ok {
		return s.lookUp(ctx, uuid)
	}
	st, err := s.store.Station(ctx, id)
	return foundStation{Station: st}, err
}

// lookUp returns a station from Radio Browser. It asks only for one that yamusi knows nothing recent about. Without an
// answer, old news are good enough, so what played once doesn't depend on Radio Browser.
func (s *Service) lookUp(ctx context.Context, uuid string) (foundStation, error) {
	known, ok := s.recall(ctx, uuid)
	if now := s.now(); ok && (now.Sub(known.at) < foundAge || now.Sub(known.tried) < retryAge) {
		return known, nil
	}
	found, err := s.ask(ctx, uuid)
	if err == nil || !ok || ctx.Err() != nil {
		return found, err
	}
	known.tried = s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.found[uuid].at.After(known.at) { // Somebody else can have got an answer meanwhile.
		s.found[uuid] = known
	}
	return known, nil
}

// recall returns what yamusi knows about a station from Radio Browser without asking there.
func (s *Service) recall(ctx context.Context, uuid string) (found foundStation, ok bool) {
	s.mu.Lock()
	found, ok = s.found[uuid]
	s.mu.Unlock()
	if ok {
		return found, true
	}
	st, confirmed, err := s.store.HeardStation(ctx, uuid)
	return foundStation{Station: st, at: confirmed}, err == nil
}

func (s *Service) ask(ctx context.Context, uuid string) (foundStation, error) {
	if err := s.allowed(ctx); err != nil {
		return foundStation{}, err
	}
	entry, err := s.browser.station(ctx, uuid)
	if err != nil {
		return foundStation{}, err
	}
	st, ok := entry.station()
	if !ok || st.RadioBrowserID != uuid {
		return foundStation{}, fmt.Errorf("look up a station: %w", store.ErrNotFound)
	}
	s.remember(st)
	return foundStation{Station: st, at: s.now()}, nil
}

func (s *Service) remember(list ...store.Station) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.found)+len(list) > maxRemembered {
		clear(s.found)
	}
	for _, st := range list {
		s.found[st.RadioBrowserID] = foundStation{Station: st, at: s.now()}
	}
}

// click tells Radio Browser that a station plays, which it asks for. It sorts popular stations by that.
func (s *Service) click(ctx context.Context, uuid string) {
	if uuid == "" || s.allowed(ctx) != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if at, ok := s.clicked[uuid]; ok && s.now().Sub(at) < clickPause {
		return
	}
	if len(s.clicked) >= maxRemembered {
		clear(s.clicked)
	}
	s.clicked[uuid] = s.now()
	go func() {
		if err := s.browser.click(context.WithoutCancel(ctx), uuid); err != nil {
			s.log.Debug("couldn't tell Radio Browser that a station plays", "error", err)
		}
	}()
}
