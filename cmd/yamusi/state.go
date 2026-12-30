package main

import (
	"context"

	"github.com/ethanpil/yamusi/internal/house"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/player"
	"github.com/ethanpil/yamusi/internal/receivertest"
	"github.com/ethanpil/yamusi/internal/store"
)

// liveState puts the picture of the house together that clients get. Whatever changes a part of it calls
// Hub.StateChanged.
type liveState struct {
	store  *store.Store
	house  *house.House
	player *player.Player
	tests  *receivertest.Service
}

func (s *liveState) read(ctx context.Context) (model.State, error) {
	groups, err := s.store.Groups(ctx)
	if err != nil {
		return model.State{}, err
	}
	state := model.State{Receivers: s.house.Receivers(), Groups: groups, Test: s.tests.State()}
	err = s.player.Describe(ctx, &state)
	return state, err
}
