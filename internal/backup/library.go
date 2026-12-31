package backup

import (
	"context"
	"strconv"
	"time"

	"github.com/ethanpil/yamusi/internal/store"
)

// Library is the part for what people made with the songs of the library: playlists, favorites, and plays. changed is
// called after a restore.
func Library(s *store.Store, changed func()) Part { return libraryPart{s, changed} }

type libraryPart struct {
	store   *store.Store
	changed func()
}

// Songs are places in the list of songs.
type (
	savedLibrary struct {
		Playlists longList[savedPlaylist] `json:"playlists"`
		Favorites longList[savedFavorite] `json:"favorites"`
		Plays     longList[savedPlays]    `json:"plays"`
	}
	savedPlaylist struct {
		ID        string    `json:"id"`
		Name      string    `json:"name"`
		CreatedAt time.Time `json:"createdAt"`
		UpdatedAt time.Time `json:"updatedAt"`
		Songs     []int     `json:"songs"`
	}
	savedFavorite struct {
		Song    int       `json:"song"`
		AddedAt time.Time `json:"addedAt"`
	}
	savedPlays struct {
		Song         int       `json:"song"`
		Count        int64     `json:"count"`
		LastPlayedAt time.Time `json:"lastPlayedAt"`
	}
)

const libraryName = "library"

func (libraryPart) Name() string { return libraryName }

func (p libraryPart) Export(ctx context.Context, o Out) error {
	data, err := p.store.LibraryData(ctx)
	if err != nil {
		return err
	}
	songs := o.(*out).songs // The parts in this package work with many songs at once.
	saved := savedLibrary{[]savedPlaylist{}, []savedFavorite{}, []savedPlays{}}
	for _, list := range data.Playlists {
		places, err := songs.add(ctx, list.TrackIDs)
		if err != nil {
			return err
		}
		one := savedPlaylist{list.ID, list.Name, list.CreatedAt, list.UpdatedAt, []int{}}
		for _, place := range places {
			if place >= 0 {
				one.Songs = append(one.Songs, place)
			}
		}
		saved.Playlists = append(saved.Playlists, one)
	}
	ids := make([]string, 0, len(data.Favorites)+len(data.Plays))
	for _, f := range data.Favorites {
		ids = append(ids, f.TrackID)
	}
	for _, played := range data.Plays {
		ids = append(ids, played.TrackID)
	}
	places, err := songs.add(ctx, ids)
	if err != nil {
		return err
	}
	for i, f := range data.Favorites {
		if place := places[i]; place >= 0 {
			saved.Favorites = append(saved.Favorites, savedFavorite{place, f.AddedAt})
		}
	}
	for i, played := range data.Plays {
		if place := places[len(data.Favorites)+i]; place >= 0 {
			saved.Plays = append(saved.Plays, savedPlays{place, played.Count, played.LastPlayedAt})
		}
	}
	return o.JSON(saved)
}

func (p libraryPart) Prepare(_ context.Context, i In) (Restore, error) {
	var saved savedLibrary
	if err := i.JSON(&saved); err != nil {
		return Restore{}, err
	}
	r := libraryReader{songs: i.(*in).songs, lost: map[string]store.BackupSong{}}
	data, err := r.read(saved)
	if err != nil {
		return Restore{}, err
	}
	if n := len(r.lost); n > 0 {
		i.Warn(count(n, "1 song isn't in the library. It comes back when a scan finds it.",
			"%d songs aren't in the library. They come back when a scan finds them."))
	}
	return Restore{
		Apply: func(ctx context.Context, tx *store.Tx) error {
			return p.store.ReplaceLibraryData(ctx, tx, data, r.lost)
		},
		Finish: then(p.changed),
	}, nil
}

type libraryReader struct {
	songs *foundSongs
	// lost are the songs in use that the library doesn't have.
	lost map[string]store.BackupSong
}

func (r *libraryReader) song(place int) (string, error) {
	if place < 0 || place >= len(r.songs.ids) {
		return "", Damaged("a song that isn't in the list")
	}
	id := r.songs.ids[place]
	if r.songs.lost[place] {
		r.lost[id] = r.songs.songs[place]
	}
	return id, nil
}

func (r *libraryReader) read(saved savedLibrary) (data store.LibraryData, err error) {
	if len(saved.Playlists) > store.MaxPlaylists {
		return data, Damaged("too many playlists")
	}
	seen := map[string]bool{}
	for _, list := range saved.Playlists {
		if n, err := strconv.ParseInt(list.ID, 10, 64); err != nil || n < 1 || n >= 1<<53 || strconv.FormatInt(n, 10) != list.ID || seen[list.ID] {
			return data, Damaged("wrong ID of a playlist")
		}
		seen[list.ID] = true
		one := store.PlaylistData{ID: list.ID, Name: store.CleanPlaylistName(list.Name), CreatedAt: list.CreatedAt, UpdatedAt: list.UpdatedAt}
		if one.Name == "" || len(list.Songs) > store.MaxPlaylistSongs {
			return data, Damaged("wrong playlist")
		}
		if err := CheckTimes(list.CreatedAt, list.UpdatedAt); err != nil {
			return data, err
		}
		for _, place := range list.Songs {
			id, err := r.song(place)
			if err != nil {
				return data, err
			}
			one.TrackIDs = append(one.TrackIDs, id)
		}
		data.Playlists = append(data.Playlists, one)
	}
	for _, f := range saved.Favorites {
		id, err := r.song(f.Song)
		if err != nil {
			return data, err
		}
		if err := CheckTimes(f.AddedAt); err != nil {
			return data, err
		}
		data.Favorites = append(data.Favorites, store.FavoriteData{TrackID: id, AddedAt: f.AddedAt})
	}
	for _, played := range saved.Plays {
		id, err := r.song(played.Song)
		if err != nil {
			return data, err
		}
		if played.Count < 1 || played.Count > 1<<40 {
			return data, Damaged("wrong number of plays")
		}
		if err := CheckTimes(played.LastPlayedAt); err != nil {
			return data, err
		}
		data.Plays = append(data.Plays, store.PlayData{TrackID: id, Count: played.Count, LastPlayedAt: played.LastPlayedAt})
	}
	return data, nil
}
