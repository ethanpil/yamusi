package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ethanpil/yamusi/internal/library/artwork"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/radio"
)

// NewStation describes a station to save: either a search result, or an address.
type NewStation struct {
	ResolveInput
	FoundID string `json:"foundId,omitempty" maxLength:"100" doc:"The ID of a search result, instead of url"`
	URL     string `json:"url,omitempty" maxLength:"4000" doc:"The address of a stream or playlist file. http:// may be left out"`
	Name    string `json:"name,omitempty" maxLength:"200" doc:"Empty for the station's own name"`
}

// StationInput replaces what a saved station has.
type StationInput struct {
	ResolveInput
	Name string `json:"name" minLength:"1" maxLength:"200"`
	URL  string `json:"url" minLength:"1" maxLength:"4000"`
}

// StationMove says where a station goes in the list.
type StationMove struct {
	Before string `json:"before,omitempty" doc:"The ID of the station that comes after it. Empty for the end"`
}

// StationQuery is a search for stations.
type StationQuery struct {
	Text    string `query:"q" maxLength:"200" doc:"A part of the name"`
	Tag     string `query:"tag" maxLength:"100" doc:"A genre or topic, or a part of one"`
	Country string `query:"country" pattern:"^[A-Za-z]{2}$" patternDescription:"a country code of two letters" doc:"Two letters, as in ISO 3166-1"`
	Offset  int    `query:"offset" minimum:"0" maximum:"100000" doc:"How many stations to skip"`
	Limit   int    `query:"limit" minimum:"1" maximum:"200" default:"50" doc:"The most stations to return"`
}

type stationList struct {
	Items []model.Station `json:"items"`
}

type countryList struct {
	Items []model.StationCountry `json:"items"`
}

type tagList struct {
	Items []model.StationTag `json:"items"`
}

func stationOp(method, path, id, summary string) huma.Operation {
	return houseOp("Stations", method, "/stations"+path, id, summary)
}

// Stations registers the routes for saved radio stations and for the search with Radio Browser.
func Stations(s *radio.Service) Feature {
	return func(api huma.API) {
		savedStationRoutes(api, s)
		stationSearchRoutes(api, s)
		stationArtRoute(api, s)
	}
}

func savedStationRoutes(api huma.API, s *radio.Service) {
	huma.Register(api, stationOp(http.MethodGet, "", "list-stations", "List the saved stations in their order"),
		func(ctx context.Context, _ *struct{}) (*body[stationList], error) {
			list, err := s.Stations(ctx)
			return answer(stationList{Items: list}, err)
		})

	add := stationOp(http.MethodPost, "", "add-station", "Save a station")
	add.Description = "Yamusi connects to an address first, which can take 15 seconds. If the station doesn't answer, " +
		"the answer is a conflict of kind silent. Search results are saved at once."
	add.DefaultStatus = http.StatusCreated
	huma.Register(api, withQuestion(api, add), func(ctx context.Context, in *body[NewStation]) (*body[model.Station], error) {
		if in.Body.FoundID != "" {
			return answer(s.AddFound(ctx, in.Body.FoundID, in.Body.Name))
		}
		return answer(s.Add(ctx, radio.Input{Name: in.Body.Name, URL: in.Body.URL, Resolve: in.Body.Resolve}))
	})

	update := stationOp(http.MethodPut, "/{id}", "update-station", "Change a saved station")
	update.Description = "A new address is checked as when a station is saved."
	huma.Register(api, withQuestion(api, update), func(ctx context.Context, in *struct {
		ItemInput
		Body StationInput
	}) (*body[model.Station], error) {
		return answer(s.Update(ctx, in.ID, radio.Input{Name: in.Body.Name, URL: in.Body.URL, Resolve: in.Body.Resolve}))
	})

	huma.Register(api, stationOp(http.MethodDelete, "/{id}", "delete-station", "Delete a saved station. If it plays, it goes on"),
		func(ctx context.Context, in *ItemInput) (*struct{}, error) { return nil, s.Delete(ctx, in.ID) })

	huma.Register(api, stationOp(http.MethodPost, "/{id}/move", "move-station", "Move a saved station in the list"),
		func(ctx context.Context, in *struct {
			ItemInput
			Body StationMove
		}) (*struct{}, error) {
			return nil, s.Move(ctx, in.ID, in.Body.Before)
		})
}

// withQuestion is WithConflict for questions that aren't about zones.
func withQuestion(api huma.API, op huma.Operation) huma.Operation {
	op = WithConflict(api, op)
	op.Responses["409"].Description = "The station doesn't answer. Repeat the request with a choice to save it anyway"
	return op
}

func stationSearchRoutes(api huma.API, s *radio.Service) {
	search := stationOp(http.MethodGet, "/search", "search-stations", "Search stations with Radio Browser")
	search.Description = "Without q, tag, and country, these are the most popular stations. To play one without saving it, " +
		"use an item of kind station with its ID. The answer is 422 if the setting radioSearch is off, and 503 if Radio Browser can't be reached."
	huma.Register(api, search, func(ctx context.Context, in *StationQuery) (*body[model.StationSearch], error) {
		return answer(s.Search(ctx, radio.Query{
			Name: in.Text, Tag: in.Tag, Country: in.Country, Offset: in.Offset, Limit: in.Limit,
		}))
	})
	huma.Register(api, stationOp(http.MethodGet, "/countries", "list-station-countries", "List the countries with stations, those with the most first"),
		func(ctx context.Context, _ *struct{}) (*body[countryList], error) {
			list, err := s.Countries(ctx)
			return answer(countryList{Items: list}, err)
		})
	huma.Register(api, stationOp(http.MethodGet, "/tags", "list-station-tags", "List the most common genres and topics of stations"),
		func(ctx context.Context, in *struct {
			Text  string `query:"q" maxLength:"100" doc:"A part of the genre"`
			Limit int    `query:"limit" minimum:"1" maximum:"200" default:"50" doc:"The most genres to return"`
		}) (*body[tagList], error) {
			list, err := s.Tags(ctx, in.Text, in.Limit)
			return answer(tagList{Items: list}, err)
		})
}

func stationArtRoute(api huma.API, s *radio.Service) {
	op := stationOp(http.MethodGet, "/{id}/art", "get-station-art", "Get the picture of a station")
	op.Description = "Use the `artUrl` of a station or search result, and add `&size=`. The answer is 404 if there is no usable picture."
	op.Responses = pictureResponses(api, "image/jpeg")
	huma.Register(api, op, func(ctx context.Context, in *struct {
		ItemInput
		Size    int    `query:"size" minimum:"1" maximum:"1200" default:"320" doc:"Pixels that the longer side should have"`
		Version string `query:"v" doc:"Part of the addresses in artUrl. It selects nothing"`
	}) (*huma.StreamResponse, error) {
		picture, err := s.Art(ctx, in.ID, in.Size)
		if errors.Is(err, artwork.ErrNone) {
			return nil, huma.Error404NotFound("There is no picture.")
		}
		if err != nil {
			return nil, err
		}
		return &huma.StreamResponse{Body: func(ctx huma.Context) { sendPicture(ctx, picture) }}, nil
	})
}
