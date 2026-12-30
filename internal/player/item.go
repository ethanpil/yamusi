package player

import (
	"context"
	mathrand "math/rand/v2"
	"slices"
	"strings"
	"time"

	"github.com/ethanpil/yamusi/internal/house"
	"github.com/ethanpil/yamusi/internal/media"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
	"github.com/ethanpil/yamusi/internal/store"
)

// Program is how to play something. One of TrackIDs, Live, and Input is set.
type Program struct {
	// From is the name of what is played, such as the album's title, for display.
	From string
	// TrackIDs become the queue. The player looks after PlayItem.StartTrackID and Shuffle.
	TrackIDs []string
	// Start is where PlayItem.StartEntryID is in TrackIDs.
	Start int
	// Live is something without a queue.
	Live *Live
	// Input is something that receivers play by themselves. ReceiverID says whose input it is, or is empty if any
	// receiver's will do.
	Input      string
	ReceiverID string
	// Then runs when the zones are on Input, such as to recall a preset. With it, zones that are on Input already count
	// as changed. It may be nil.
	Then func(ctx context.Context, route house.Route) error
}

// Live is a station, an announcement, or anything else that isn't a list of songs. It can't be sought.
type Live struct {
	// Now describes it. If the station tells what it plays, that replaces Now.Artist: see Player.SetTitle.
	Now model.NowPlaying
	// Duration is 0 if there is no end.
	Duration time.Duration
	// Media returns its address for a receiver. It is called for each start.
	Media func(ctx context.Context, q LiveRequest) (media.Item, error)
}

// LiveRequest asks for an address.
type LiveRequest struct {
	ReceiverHost string
	Listeners    []media.Listener
	// Tag belongs into the address, where the player recognizes it.
	Tag string
}

// Resolver finds out how to play an item. Text in its errors is shown to people if they are store.ErrInvalid.
//
// After a restart, the player asks again for a Live, so the same item must lead to the same thing.
type Resolver interface {
	Resolve(ctx context.Context, item model.PlayItem) (*Program, error)
}

// ResolverFunc is a function that is a Resolver.
type ResolverFunc func(ctx context.Context, item model.PlayItem) (*Program, error)

// Resolve calls f.
func (f ResolverFunc) Resolve(ctx context.Context, item model.PlayItem) (*Program, error) {
	return f(ctx, item)
}

func (p *Player) builtIn() map[string]Resolver {
	tracks := func(name func(context.Context, string) (string, error)) Resolver {
		return ResolverFunc(func(ctx context.Context, item model.PlayItem) (*Program, error) {
			ids, err := p.store.TrackIDs(ctx, item)
			if err != nil {
				return nil, err
			}
			from, err := name(ctx, item.ID)
			return &Program{TrackIDs: ids, From: from}, err
		})
	}
	return map[string]Resolver{
		"track": tracks(func(context.Context, string) (string, error) { return "", nil }),
		"album": tracks(func(ctx context.Context, id string) (string, error) {
			album, err := p.store.Album(ctx, id)
			return album.Album.Title, err
		}),
		"artist": tracks(func(ctx context.Context, id string) (string, error) {
			artist, err := p.store.Artist(ctx, id)
			return artist.Artist.Name, err
		}),
		"genre": tracks(func(ctx context.Context, id string) (string, error) {
			genre, err := p.store.Genre(ctx, id)
			return genre.Name, err
		}),
		"folder": tracks(func(ctx context.Context, id string) (string, error) {
			folder, err := p.store.Folder(ctx, id)
			return folder.Folder.Name, err
		}),
		// People's own playlists need a Resolver that takes over this one, and still knows these two.
		"playlist": tracks(func(_ context.Context, id string) (string, error) {
			if id == store.PlaylistFavorites {
				return "Favorites", nil
			}
			return "All songs", nil
		}),
		"input": ResolverFunc(func(_ context.Context, item model.PlayItem) (*Program, error) {
			// The input of a certain receiver is written like the ID of its stream.
			receiverID, input, ok := strings.Cut(item.ID, ".")
			if !ok {
				receiverID, input = "", item.ID
			}
			if input == "" || input == yxc.InputServer {
				return nil, invalid("choose music to play instead")
			}
			return &Program{ReceiverID: receiverID, Input: input}, nil
		}),
		"tuner":  ResolverFunc(p.resolveTuner),
		"preset": ResolverFunc(p.resolvePreset),
	}
}

func (p *Player) resolve(ctx context.Context, item model.PlayItem) (*Program, error) {
	r, ok := p.resolvers[item.Kind]
	if !ok {
		return nil, invalid("this can't be played yet")
	}
	program, err := r.Resolve(ctx, item)
	if err != nil {
		return nil, err
	}
	if program.Live == nil && program.Input == "" && len(program.TrackIDs) == 0 {
		return nil, invalid("there are no songs here")
	}
	return program, nil
}

// start returns where to begin.
func (program *Program) start(item model.PlayItem) (int, error) {
	if item.StartEntryID != "" {
		return program.Start, nil
	}
	if item.StartTrackID == "" {
		if item.Shuffle {
			return mathrand.IntN(len(program.TrackIDs)), nil
		}
		return 0, nil
	}
	i := slices.Index(program.TrackIDs, item.StartTrackID)
	if i < 0 {
		return 0, invalid("this song isn't here anymore. Reload the page")
	}
	return i, nil
}
