package backup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/store"
)

// exampleSongs is how many songs of an album help to find it.
const exampleSongs = 5

// songList collects the songs that parts mention.
type songList struct {
	store *store.Store
	list  []store.BackupSong
	// places are the places in list by track ID.
	places map[string]int
}

// add returns the places of songs, or -1 for those that don't exist.
func (l *songList) add(ctx context.Context, trackIDs []string) ([]int, error) {
	fresh := slices.DeleteFunc(slices.Clone(trackIDs), func(id string) bool { _, known := l.places[id]; return known })
	slices.Sort(fresh)
	fresh = slices.Compact(fresh)
	songs, err := l.store.BackupSongs(ctx, fresh)
	if err != nil {
		return nil, err
	}
	for _, id := range fresh {
		song, ok := songs[id]
		if !ok {
			continue
		}
		if len(l.list) == maxSongs {
			return nil, errTooMuch
		}
		l.places[id] = len(l.list)
		l.list = append(l.list, song)
	}
	places := make([]int, len(trackIDs))
	for i, id := range trackIDs {
		place, ok := l.places[id]
		if !ok {
			place = -1
		}
		places[i] = place
	}
	return places, nil
}

// out implements Out.
type out struct {
	part  string
	to    *writer
	songs *songList
	done  bool
}

func (o *out) JSON(v any) error {
	if o.done {
		return fmt.Errorf("back up %s: a part has only one JSON", o.part)
	}
	o.done = true
	return o.to.json(o.part+".json", v)
}

func (o *out) File(name string, content io.Reader) error {
	if !fileName.MatchString(name) {
		return fmt.Errorf("back up %s: %q can't be the name of a file", o.part, name)
	}
	return o.to.file(o.part+"/"+name, content)
}

func (o *out) Item(ctx context.Context, item model.PlayItem) (Item, error) {
	result, err := o.item(ctx, item)
	if errors.Is(err, store.ErrNotFound) {
		// It is gone already, and stays that way.
		return Item{PlayItem: result.PlayItem}, nil
	}
	return result, err
}

func (o *out) item(ctx context.Context, item model.PlayItem) (Item, error) {
	result := Item{PlayItem: item}
	start := item.StartTrackID
	result.StartTrackID, result.StartEntryID = "", ""
	var songs []string
	var err error
	switch item.Kind {
	case "track":
		songs = []string{item.ID}
	case "album":
		if songs, err = o.songs.store.TrackIDs(ctx, item); err != nil {
			return result, err
		}
		songs = songs[:min(len(songs), exampleSongs)]
	case "artist", "genre":
		if result.Name, err = o.songs.store.ItemName(ctx, item); err != nil {
			return result, err
		}
	case "folder":
		musicFolder, inside, err := o.songs.store.FolderPlace(ctx, item.ID)
		if err != nil {
			return result, err
		}
		result.MusicFolder, result.Folder = store.DiskPath(musicFolder), store.DiskPath(inside)
	}
	if result.Songs, err = o.songs.add(ctx, songs); err != nil {
		return result, err
	}
	result.Songs = slices.DeleteFunc(result.Songs, func(place int) bool { return place < 0 })
	if start != "" {
		places, err := o.songs.add(ctx, []string{start})
		if err != nil {
			return result, err
		}
		if places[0] >= 0 {
			result.Start = &places[0]
		}
	}
	return result, nil
}
