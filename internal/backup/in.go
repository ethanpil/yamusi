package backup

import (
	"context"
	"errors"
	"io"
	"slices"
	"strconv"

	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/playlist"
	"github.com/ethanpil/yamusi/internal/store"
)

// missingID never exists.
const missingID = "missing"

// maxWarnings is how many warnings people get to read.
const maxWarnings = 50

// foundSongs are the songs of a backup as this installation knows them.
type foundSongs struct {
	songs []store.BackupSong
	// ids are the track IDs by place. Songs that the library doesn't have get one of their own, which is theirs once a
	// scan finds them.
	ids []string
	// lost says which songs the library doesn't have.
	lost []bool
}

// findSongs looks for the files themselves first, then for the same song at a similar place, and then for songs that the
// library had once.
func (s *Service) findSongs(ctx context.Context, songs []store.BackupSong) (*foundSongs, error) {
	f := &foundSongs{songs: songs, lost: make([]bool, len(songs))}
	var err error
	if f.ids, err = s.Store.SameSongs(ctx, songs, false); err != nil {
		return nil, err
	}
	var wanted []playlist.Wanted
	for _, i := range f.open() {
		song := songs[i]
		wanted = append(wanted, playlist.Wanted{Path: string(song.MusicFolder + "/" + song.Path), Title: song.Title, Artist: song.Artist, Duration: song.Duration})
	}
	if err := f.fill(false, func([]store.BackupSong) ([]string, error) { return s.FindSongs(ctx, wanted) }); err != nil {
		return nil, err
	}
	if err := f.fill(true, func(open []store.BackupSong) ([]string, error) { return s.Store.SameSongs(ctx, open, true) }); err != nil {
		return nil, err
	}
	err = f.fill(true, func(open []store.BackupSong) ([]string, error) {
		if len(open) == 0 {
			return nil, nil
		}
		first, err := s.Store.ReserveTrackIDs(ctx, len(open))
		ids := make([]string, len(open))
		for i := range ids {
			ids[i] = strconv.FormatInt(first+int64(i), 10)
		}
		return ids, err
	})
	return f, err
}

// open are the places of songs without an ID.
func (f *foundSongs) open() []int {
	var places []int
	for i, id := range f.ids {
		if id == "" {
			places = append(places, i)
		}
	}
	return places
}

func (f *foundSongs) fill(lost bool, find func(open []store.BackupSong) ([]string, error)) error {
	open := f.open()
	songs := make([]store.BackupSong, len(open))
	for i, place := range open {
		songs[i] = f.songs[place]
	}
	ids, err := find(songs)
	for i, id := range ids {
		f.ids[open[i]], f.lost[open[i]] = id, lost && id != ""
	}
	return err
}

// in implements In.
type in struct {
	*archive
	part string
	// find looks up an item.
	find  func(Item) (model.PlayItem, error)
	songs *foundSongs
	warn  func(string)
	err   error
}

func (i *in) JSON(v any) error                               { return i.json(i.part+".json", v) }
func (i *in) Files() []string                                { return i.filesOf(i.part) }
func (i *in) File(name string) (io.ReadCloser, int64, error) { return i.open(i.part + "/" + name) }
func (i *in) Warn(text string)                               { i.warn(text) }

func (i *in) Item(item Item) (local model.PlayItem, found bool) {
	local, err := i.find(item)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			i.err = errors.Join(i.err, err)
		}
		local = item.PlayItem
		local.ID, local.StartTrackID, local.StartEntryID = missingID, "", ""
		return local, false
	}
	return local, true
}

// findItem translates an item to the IDs of this installation. It returns store.ErrNotFound if the library doesn't have it.
func (s *Service) findItem(ctx context.Context, item Item, songs *foundSongs) (local model.PlayItem, err error) {
	local = item.PlayItem
	local.StartTrackID, local.StartEntryID = "", ""
	song := func(place int) (string, bool) {
		if place < 0 || place >= len(songs.ids) || songs.lost[place] {
			return "", false
		}
		return songs.ids[place], true
	}
	if item.Start != nil {
		local.StartTrackID, _ = song(*item.Start)
	}
	switch item.Kind {
	case "track", "album":
		for _, place := range item.Songs[:min(len(item.Songs), exampleSongs)] {
			id, ok := song(place)
			if !ok {
				continue
			}
			if local.ID = id; item.Kind == "track" {
				return local, nil
			}
			track, err := s.Store.Track(ctx, id)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				return local, err
			}
			if local.ID = track.AlbumID; local.ID != "" {
				return local, nil
			}
		}
		return local, store.ErrNotFound
	case "artist", "genre":
		local.ID, err = s.Store.NamedID(ctx, item.Kind, item.Name)
	case "folder":
		if item.MusicFolder == "" {
			return local, store.ErrNotFound
		}
		local.ID, err = s.Store.FolderAt(ctx, string(item.MusicFolder), string(item.Folder))
	}
	return local, err
}

// warnings collects texts for people, each once.
type warnings struct {
	list []string
	more bool
}

func (w *warnings) add(text string) {
	switch {
	case slices.Contains(w.list, text):
	case len(w.list) == maxWarnings:
		w.more = true
	default:
		w.list = append(w.list, text)
	}
}
