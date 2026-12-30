package artwork

import (
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/ethanpil/yamusi/internal/model"
)

// Path starts the address of every picture in yamusi's API. The rest is the kind and the ID.
const Path = "/api/v1/art/"

// versions number the pictures, so that their addresses change when they do. A page that shows an
// album otherwise keeps the old cover until someone loads it again.
//
// One number for all pictures is enough, because covers rarely change. The exception is a lookup
// online, which can find one after the other for minutes, so those are counted by album.
type versions struct {
	mu     sync.Mutex
	all    int64
	albums map[string]int
}

func newVersions() *versions {
	// Starting at the time keeps a restart from using a number again.
	return &versions{all: time.Now().Unix(), albums: map[string]int{}}
}

func (v *versions) renew() {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.all++
	clear(v.albums)
}

func (v *versions) renewAlbum(id string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.albums[id]++
}

func (v *versions) of(kind Kind, id string) string {
	v.mu.Lock()
	defer v.mu.Unlock()
	version := strconv.FormatInt(v.all, 36)
	if n := v.albums[id]; kind == Album && n > 0 {
		version += "." + strconv.Itoa(n)
	}
	return version
}

// URL returns the address of a picture on this server, for clients of the API. It doesn't check
// that there is one: finding out takes too long for a whole list.
func (s *Service) URL(kind Kind, id string) string {
	return Path + string(kind) + "/" + url.PathEscape(id) + "?v=" + s.versions.of(kind, id)
}

// TrackURL returns the address of a song's picture. Songs on an album use the album's, or a list of
// songs would open every file.
func (s *Service) TrackURL(track model.Track) string {
	if track.AlbumID != "" {
		return s.URL(Album, track.AlbumID)
	}
	return s.URL(Track, track.ID)
}

// LinkTracks fills in ArtURL.
func (s *Service) LinkTracks(tracks []model.Track) {
	for i := range tracks {
		tracks[i].ArtURL = s.TrackURL(tracks[i])
	}
}

// LinkAlbums fills in ArtURL.
func (s *Service) LinkAlbums(albums []model.Album) {
	for i := range albums {
		albums[i].ArtURL = s.URL(Album, albums[i].ID)
	}
}

// LinkArtists fills in ArtURL.
func (s *Service) LinkArtists(artists []model.Artist) {
	for i := range artists {
		artists[i].ArtURL = s.URL(Artist, artists[i].ID)
	}
}

// LinkFolders fills in ArtURL.
func (s *Service) LinkFolders(folders []model.Folder) {
	for i := range folders {
		folders[i].ArtURL = s.URL(Folder, folders[i].ID)
	}
}
