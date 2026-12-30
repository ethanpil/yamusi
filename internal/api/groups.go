package api

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ethanpil/yamusi/internal/house"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/store"
)

// GroupServices are what the routes for groups call.
type GroupServices struct {
	Store *store.Store
	House *house.House
	Hub   *Hub
}

// GroupInput describes a group.
type GroupInput struct {
	Name    string   `json:"name" minLength:"1" maxLength:"60"`
	Icon    Icon     `json:"icon"`
	ZoneIDs []string `json:"zoneIds" minItems:"1" maxItems:"200"`
}

type groupList struct {
	Items []model.Group `json:"items"`
}

// Groups registers the routes for saved groups of zones.
func Groups(s GroupServices) Feature {
	return func(api huma.API) {
		huma.Register(api, houseOp("Groups", http.MethodGet, "/groups", "list-groups", "List the groups in the order they were made"),
			func(ctx context.Context, _ *struct{}) (*body[groupList], error) {
				groups, err := s.Store.Groups(ctx)
				return answer(groupList{Items: groups}, err)
			})

		create := houseOp("Groups", http.MethodPost, "/groups", "create-group", "Save a group")
		create.DefaultStatus = http.StatusCreated
		huma.Register(api, create, func(ctx context.Context, in *body[GroupInput]) (*body[model.Group], error) {
			return s.save(ctx, "", in.Body, s.Store.CreateGroup)
		})
		huma.Register(api, houseOp("Groups", http.MethodPut, "/groups/{id}", "update-group", "Replace a group"),
			func(ctx context.Context, in *struct {
				ItemInput
				Body GroupInput
			}) (*body[model.Group], error) {
				return s.save(ctx, in.ID, in.Body, s.Store.UpdateGroup)
			})
		huma.Register(api, houseOp("Groups", http.MethodDelete, "/groups/{id}", "delete-group", "Delete a group. Its zones aren't affected"),
			func(ctx context.Context, in *ItemInput) (*struct{}, error) {
				if err := s.Store.DeleteGroup(ctx, in.ID); err != nil {
					return nil, err
				}
				s.Hub.StateChanged()
				return nil, nil
			})
	}
}

func (s GroupServices) save(ctx context.Context, id string, in GroupInput, save func(context.Context, model.Group) (model.Group, error)) (*body[model.Group], error) {
	saved, err := s.zonesOf(ctx, id)
	if err != nil {
		return nil, err
	}
	for _, zoneID := range in.ZoneIDs {
		if slices.Contains(saved, zoneID) {
			continue // Its receiver may not report it at the moment.
		}
		zone, err := s.House.Zone(zoneID)
		switch {
		case errors.Is(err, store.ErrNotFound):
			return nil, huma.Error422UnprocessableEntity("A zone in this group was deleted. Reload the page.")
		case err != nil:
			return nil, err
		case !zone.Music:
			return nil, huma.Error422UnprocessableEntity(model.Isolated(zone.Name) + " can't play music. Choose another zone.")
		}
	}
	group, err := save(ctx, model.Group{ID: id, Name: in.Name, Icon: string(in.Icon), ZoneIDs: in.ZoneIDs})
	if err != nil {
		return nil, err
	}
	s.Hub.StateChanged()
	return &body[model.Group]{group}, nil
}

// zonesOf returns the zones that are in a saved group now, or none if there is no such group.
func (s GroupServices) zonesOf(ctx context.Context, id string) ([]string, error) {
	groups, err := s.Store.Groups(ctx)
	if err != nil {
		return nil, err
	}
	for _, group := range groups {
		if group.ID == id {
			return group.ZoneIDs, nil
		}
	}
	return nil, nil
}
