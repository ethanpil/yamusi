package artwork

import (
	"strings"
	"testing"

	"github.com/ethanpil/yamusi/internal/model"
)

func TestAddresses(t *testing.T) {
	var found string
	b := newBench(t, func(o *Options) { o.OnFound = func(albumID string) { found = albumID } })

	tracks := []model.Track{{ID: "1", AlbumID: "7"}, {ID: "2"}}
	b.LinkTracks(tracks)
	if !strings.HasPrefix(tracks[0].ArtURL, "/api/v1/art/album/7?v=") || !strings.HasPrefix(tracks[1].ArtURL, "/api/v1/art/track/2?v=") {
		t.Errorf("addresses = %s, %s", tracks[0].ArtURL, tracks[1].ArtURL)
	}

	first, other := b.URL(Album, "7"), b.URL(Album, "8")
	if b.Invalidate(); b.URL(Album, "7") != first {
		t.Error("new songs must not make clients load every picture again")
	}
	b.online.onFound("7")
	second := b.URL(Album, "7")
	if second == first || found != "7" {
		t.Error("the album's address stayed after its picture was found")
	}
	if b.URL(Album, "8") != other {
		t.Error("the addresses of other albums changed")
	}
	b.Renew()
	if third := b.URL(Album, "7"); third == second || third == first || b.URL(Album, "8") == other {
		t.Error("addresses stayed after pictures changed")
	}
}
