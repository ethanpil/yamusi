package api

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ethanpil/yamusi/internal/library/artwork"
	"github.com/ethanpil/yamusi/internal/media"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/radio"
)

// silentMedia finds a station everywhere, except at addresses with "silent" in them.
type silentMedia struct{ radio.Media }

func (silentMedia) ProbeStation(_ context.Context, address string) (media.StationInfo, error) {
	if strings.Contains(address, "silent") {
		return media.StationInfo{}, media.ErrStationUnreachable
	}
	return media.StationInfo{Name: "Harbor FM"}, nil
}

func TestStations(t *testing.T) {
	h := newHarnessWith(t, func(h *harness) []Feature {
		pictures := artwork.New(artwork.Options{Store: h.store, Dir: t.TempDir()})
		s := radio.New(radio.Options{
			Store: h.store, Pictures: pictures, Version: "test", OnChange: func() { h.hub.Changed(model.TopicStations) },
		})
		s.SetMedia(silentMedia{})
		return []Feature{Stations(s), Search(SearchServices{Store: h.store, Artwork: pictures, Stations: s.SearchStations})}
	})
	const base = "/api/v1/stations"
	first := decode[model.Station](t, h.want(201, h.do("POST", base, `{"url":"radio.example/live"}`)))
	if first.Name != "Harbor FM" || first.URL != "http://radio.example/live" {
		t.Errorf("station = %+v", first)
	}
	question := decode[model.Conflict](t, h.want(409, h.do("POST", base, `{"url":"http://silent.example","name":"Quiet"}`)))
	if question.Kind != "silent" || len(question.Options) != 1 || question.Options[0].ZoneIDs == nil {
		t.Fatalf("question = %+v", question)
	}
	second := decode[model.Station](t, h.want(201, h.do("POST", base,
		fmt.Sprintf(`{"url":"http://silent.example","name":"Quiet","resolve":%q}`, question.Options[0].ID))))

	h.want(409, h.do("PUT", base+"/"+first.ID, `{"name":"Port FM","url":"http://silent.example/2"}`))
	h.want(200, h.do("PUT", base+"/"+first.ID, `{"name":"Port FM","url":"http://radio.example/2"}`))
	h.want(404, h.do("PUT", base+"/x", `{"name":"Port FM","url":"http://radio.example/3"}`))
	h.want(204, h.do("POST", base+"/"+second.ID+"/move", fmt.Sprintf(`{"before":%q}`, first.ID)))
	list := func() string {
		t.Helper()
		return names(decode[stationList](t, h.want(200, h.do("GET", base, ""))).Items, func(s model.Station) string { return s.Name })
	}
	if got := list(); got != "Quiet, Port FM" {
		t.Errorf("stations = %s", got)
	}
	found := decode[model.SearchResult](t, h.want(200, h.do("GET", "/api/v1/search?q=port", "")))
	if len(found.Stations) != 1 || found.Stations[0].ID != first.ID || found.Counts.Stations.Total != 1 {
		t.Errorf("found %+v", found.Stations)
	}
	h.want(404, h.do("GET", base+"/"+first.ID+"/art?size=160", ""))
	h.want(204, h.do("DELETE", base+"/"+second.ID, ""))
	h.want(404, h.do("DELETE", base+"/"+second.ID, ""))
	if got := list(); got != "Port FM" {
		t.Errorf("stations = %s", got)
	}

	// The search must not ask anyone if it is off.
	h.want(200, h.do("PUT", "/api/v1/settings", `{"scanEvery":"daily","onlineArt":false,"radioSearch":false}`))
	for _, path := range []string{"/search", "/search?q=jazz&country=de", "/countries", "/tags"} {
		w := h.want(422, h.do("GET", base+path, ""))
		if got := decode[huma.ErrorModel](t, w).Detail; got != "Station search is off. Turn it on in Settings." {
			t.Errorf("%s: %q", path, got)
		}
	}
	h.want(422, h.do("GET", base+"/search?country=Germany", ""))
}

func TestStationTexts(t *testing.T) {
	h := newHarness(t, func(api huma.API) {
		huma.Register(api, huma.Operation{OperationID: "fail", Method: "GET", Path: "/fail"},
			func(context.Context, *struct{}) (*struct{}, error) {
				return nil, fmt.Errorf("%w: busy", radio.ErrUnavailable)
			})
	})
	w := h.want(503, h.do("GET", "/api/v1/fail", ""))
	if got := decode[huma.ErrorModel](t, w).Detail; got != "Radio Browser doesn't answer. Try again later." {
		t.Errorf("got %q", got)
	}
}
