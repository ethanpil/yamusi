package store

import (
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestPlayback(t *testing.T) {
	s, c := openTest(t)
	ctx := t.Context()
	one := Playback{ID: "one", Kind: PlaybackStream, State: json.RawMessage(`{"a":1}`), Queue: json.RawMessage(`["x"]`)}
	must(t, s.SavePlayback(ctx, one))
	c.advance(time.Second)
	must(t, s.SavePlayback(ctx, Playback{ID: "two", Kind: PlaybackResumable, State: json.RawMessage(`{}`), Queue: json.RawMessage(`[]`)}))
	c.advance(time.Second)

	// Only the state changes.
	one.Kind, one.State, one.Queue = PlaybackResumable, json.RawMessage(`{"a":2}`), nil
	must(t, s.SavePlayback(ctx, one))
	list, err := s.Playbacks(ctx)
	must(t, err)
	if len(list) != 2 || list[0].ID != "one" || list[0].Kind != PlaybackResumable || string(list[0].State) != `{"a":2}` ||
		string(list[0].Queue) != `["x"]` || !list[0].UpdatedAt.After(list[1].UpdatedAt) {
		t.Errorf("got %+v", list)
	}
	if err := s.SavePlayback(ctx, Playback{ID: "new", Kind: PlaybackStream, State: json.RawMessage(`{}`)}); !errors.Is(err, ErrNotFound) {
		t.Errorf("saved a new one without songs: %v", err)
	}
	must(t, s.DeletePlayback(ctx, "one"))
	must(t, s.DeletePlayback(ctx, "one"))
	if list, err = s.Playbacks(ctx); err != nil || len(list) != 1 {
		t.Errorf("got %+v, %v", list, err)
	}
}
