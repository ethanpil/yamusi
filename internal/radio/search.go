package radio

import (
	"context"
	"strings"

	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/store"
)

// Query says what stations to search for. Without Name, Tag, and Country, the most popular ones are found.
type Query struct {
	Name string
	// Tag is a genre or topic, or a part of one.
	Tag string
	// Country is a code of two letters.
	Country       string
	Offset, Limit int
}

// Search finds stations with Radio Browser, the most popular first. Stations that didn't work lately are left out.
func (s *Service) Search(ctx context.Context, q Query) (model.StationSearch, error) {
	if err := s.allowed(ctx); err != nil {
		return model.StationSearch{}, err
	}
	q.Name, q.Tag, q.Country = strings.TrimSpace(q.Name), strings.TrimSpace(q.Tag), strings.ToUpper(q.Country)
	entries, more, err := s.browser.search(ctx, q)
	if err != nil {
		return model.StationSearch{}, err
	}
	saved, err := s.store.Stations(ctx)
	if err != nil {
		return model.StationSearch{}, err
	}
	savedIDs := map[string]string{}
	for _, st := range saved {
		savedIDs[st.URL] = st.ID
		if st.RadioBrowserID != "" {
			savedIDs[st.RadioBrowserID] = st.ID
		}
	}
	result := model.StationSearch{Items: []model.FoundStation{}, More: more}
	var known []store.Station
	for _, entry := range entries {
		st, ok := entry.station()
		if !ok {
			continue
		}
		known = append(known, st)
		found := entry.describe(st)
		if found.SavedID = savedIDs[st.RadioBrowserID]; found.SavedID == "" {
			found.SavedID = savedIDs[st.URL]
		}
		result.Items = append(result.Items, found)
	}
	s.remember(known...)
	return result, nil
}

// Countries lists the countries with stations, those with the most first.
func (s *Service) Countries(ctx context.Context) ([]model.StationCountry, error) {
	if err := s.allowed(ctx); err != nil {
		return nil, err
	}
	return s.browser.countries(ctx)
}

// Tags lists the most common genres and topics that contain a text, which may be empty.
func (s *Service) Tags(ctx context.Context, text string, limit int) ([]model.StationTag, error) {
	if err := s.allowed(ctx); err != nil {
		return nil, err
	}
	return s.browser.tags(ctx, strings.ToLower(strings.TrimSpace(text)), limit)
}

// allowed fails if people turned the search off. Everything that contacts Radio Browser asks first.
func (s *Service) allowed(ctx context.Context) error {
	settings, err := store.GeneralSettings.Get(ctx, s.store)
	if err != nil {
		return err
	}
	if !settings.RadioSearch {
		return invalid("station search is off. Turn it on in Settings")
	}
	return nil
}
