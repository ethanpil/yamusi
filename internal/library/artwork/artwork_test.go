package artwork

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/library/audiotest"
	"github.com/ethanpil/yamusi/internal/library/tags"
	"github.com/ethanpil/yamusi/internal/media"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/store"
)

var (
	red   = color.RGBA{200, 0, 0, 255}
	green = color.RGBA{0, 200, 0, 255}
	blue  = color.RGBA{0, 0, 200, 255}
)

// bench is a service with its own library. Its songs exist, but aren't scanned.
type bench struct {
	*Service
	t      *testing.T
	db     *store.Store
	music  string
	folder string
}

func newBench(t *testing.T, change func(*Options)) *bench {
	t.Helper()
	base := t.TempDir()
	log := slog.New(slog.DiscardHandler)
	db, err := store.Open(t.Context(), filepath.Join(base, "yamusi.db"), store.WithLog(log))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	b := &bench{t: t, db: db, music: filepath.Join(base, "music")}
	folder, err := db.AddMusicFolder(t.Context(), b.music, "")
	if err != nil {
		t.Fatal(err)
	}
	b.folder = folder.ID
	opts := Options{Store: db, Reader: tags.NewReader("ffprobe", log), Dir: filepath.Join(base, "cache"), Log: log, Version: "test"}
	if change != nil {
		change(&opts)
	}
	b.Service = New(opts)
	return b
}

// song adds a song of an album, with an embedded picture unless it is nil.
func (b *bench) song(rel, artist, album string, picture []byte) model.Track {
	b.t.Helper()
	path := filepath.Join(b.music, rel)
	audiotest.Song(b.t, path, nil)
	if picture != nil {
		audiotest.Embed(b.t, path, picture)
	}
	info, err := os.Stat(path)
	if err != nil {
		b.t.Fatal(err)
	}
	_, err = b.db.SaveTracks(b.t.Context(), b.folder, []store.AudioFile{{
		Path: rel, Size: info.Size(), ModTime: info.ModTime(), Title: rel, Artist: artist, Album: album,
		Format: "wav", HasArt: picture != nil,
	}})
	if err != nil {
		b.t.Fatal(err)
	}
	id, err := b.db.TrackIDByPath(b.t.Context(), path)
	if err != nil {
		b.t.Fatal(err)
	}
	track, err := b.db.Track(b.t.Context(), id)
	if err != nil {
		b.t.Fatal(err)
	}
	return track
}

func (b *bench) image(rel string, content []byte) {
	b.t.Helper()
	audiotest.File(b.t, filepath.Join(b.music, rel), content)
}

// shows checks which color a picture has. nil means that there must be none.
func (b *bench) shows(kind Kind, id string, want color.Color) {
	b.t.Helper()
	got, err := b.Get(b.t.Context(), kind, id, 160)
	if want == nil {
		if !errors.Is(err, store.ErrNotFound) {
			b.t.Errorf("%s: got %d bytes and %v, want none", kind, len(got.Data), err)
		}
		return
	}
	if err != nil {
		b.t.Errorf("%s: %v", kind, err)
		return
	}
	img, err := jpeg.Decode(bytes.NewReader(got.Data))
	if err != nil || got.Type != "image/jpeg" || got.ETag == "" {
		b.t.Errorf("%s: not a proper picture: %v", kind, err)
		return
	}
	if c := img.At(img.Bounds().Dx()/2, img.Bounds().Dy()/2); !similar(c, want) {
		b.t.Errorf("%s: got color %v, want %v", kind, c, want)
	}
}

func similar(a, b color.Color) bool {
	r1, g1, b1, _ := a.RGBA()
	r2, g2, b2, _ := b.RGBA()
	near := func(x, y uint32) bool { return max(x, y)-min(x, y) < 0x1500 }
	return near(r1, r2) && near(g1, g2) && near(b1, b2)
}

func TestWherePicturesComeFrom(t *testing.T) {
	b := newBench(t, nil)
	redJPEG, greenJPEG, blueJPEG := audiotest.JPEG(t, 50, 50, red), audiotest.JPEG(t, 50, 50, green), audiotest.JPEG(t, 50, 50, blue)

	inside := b.song("A/Inside/1.wav", "A", "Inside", redJPEG)
	b.image("A/Inside/cover.jpg", greenJPEG)
	b.shows(Album, inside.AlbumID, red)
	b.shows(Track, inside.ID, red)

	beside := b.song("A/Beside/1.wav", "A", "Beside", nil)
	b.image("A/Beside/back.jpg", redJPEG)
	b.image("A/Beside/Folder.PNG", greenJPEG) // The content decides, not the extension.
	b.shows(Album, beside.AlbumID, green)
	b.shows(Track, beside.ID, green)
	b.image("A/Beside/Cover.JPG", blueJPEG)
	b.shows(Album, beside.AlbumID, green) // The listing is remembered,
	b.Invalidate()
	b.shows(Album, beside.AlbumID, blue) // until a scan sees the change.

	discs := b.song("B/Discs/CD 1/1.wav", "B", "Discs", nil)
	b.image("B/Discs/front.jpeg", greenJPEG)
	b.shows(Album, discs.AlbumID, green)

	bare := b.song("C/Bare/1.wav", "C", "Bare", nil)
	b.shows(Album, bare.AlbumID, nil)
	b.shows(Track, bare.ID, nil)
	b.shows(Artist, bare.ArtistID, nil)

	other := b.song("C/Bare/2.wav", "C", "Bare", redJPEG)
	b.shows(Track, bare.ID, red) // From another song of its album.
	b.shows(Artist, other.ArtistID, red)

	b.shows(Artist, discs.ArtistID, green)
	b.image("B/artist.png", blueJPEG)
	b.Invalidate()
	b.shows(Album, discs.AlbumID, green)

	broken := b.song("D/Broken/1.wav", "D", "Broken", []byte("\xff\xd8\xffnot really"))
	b.shows(Album, broken.AlbumID, nil)
	b.image("D/Broken/album.jpg", greenJPEG)
	b.Invalidate()
	b.shows(Album, broken.AlbumID, green)

	for _, id := range []string{"999", "x", ""} {
		for _, kind := range []Kind{Album, Track, Artist, Folder} {
			b.shows(kind, id, nil)
		}
	}
}

func TestArtistPictureBesideAlbums(t *testing.T) {
	b := newBench(t, nil)
	track := b.song("B/Album/1.wav", "B", "Album", audiotest.JPEG(t, 20, 20, red))
	b.image("B/artist.jpg", audiotest.JPEG(t, 20, 20, blue))
	b.shows(Artist, track.ArtistID, blue)
}

func TestFolderPictures(t *testing.T) {
	b := newBench(t, nil)
	b.song("A/Album/1.wav", "A", "Album", audiotest.JPEG(t, 20, 20, red))
	b.image("A/folder.jpg", audiotest.JPEG(t, 20, 20, green))
	folderID := func(parent string) string {
		t.Helper()
		page, err := b.db.Folders(t.Context(), parent, store.Range{})
		if err != nil || len(page.Items) != 1 {
			t.Fatalf("%+v, %v", page, err)
		}
		return page.Items[0].ID
	}
	top := folderID("")
	artist := folderID(top)
	b.shows(Folder, top, red)
	b.shows(Folder, artist, green)
	b.shows(Folder, folderID(artist), red)
}

func TestCoversWithForeignNames(t *testing.T) {
	b := newBench(t, nil)
	greenJPEG := audiotest.JPEG(t, 50, 50, green)
	for i, picture := range []string{
		"Copertina.JPG", "\u05e2\u05d8\u05d9\u05e4\u05d4.jpg", "\u041e\u0411\u041b\u041e\u0416\u041a\u0410.jpeg", "car\u00e1tula.jpg", "cara\u0301tula.jpg", "COVER.jpg",
		"\u05d9\u05dd \u05e9\u05c1\u05e7\u05d8.jpg", // The album's own name, with and without niqqud.
	} {
		dir := fmt.Sprintf("%d %% #?\u202e/\u05d9\u05dd \u05e9\u05e7\u05d8", i)
		track := b.song(dir+"/1.wav", "A", fmt.Sprint("Album ", i), nil)
		b.image(dir+"/"+picture, greenJPEG)
		b.image(dir+"/other.jpg", audiotest.JPEG(t, 50, 50, red))
		b.shows(Album, track.AlbumID, green)
		b.shows(Folder, track.FolderID, green)
	}
}

func TestSizes(t *testing.T) {
	b := newBench(t, nil)
	track := b.song("A/1.wav", "A", "A", audiotest.JPEG(t, 1500, 750, red))
	for asked, want := range map[int]int{-5: 160, 0: 160, 160: 160, 161: 320, 640: 640, 1200: 1200, 9999: 1200} {
		got, err := b.Get(t.Context(), Track, track.ID, asked)
		if err != nil {
			t.Fatal(err)
		}
		config, err := jpeg.DecodeConfig(bytes.NewReader(got.Data))
		if err != nil || config.Width != want || config.Height != want/2 {
			t.Errorf("size %d gave %d x %d, %v", asked, config.Width, config.Height, err)
		}
	}
	small := b.song("B/1.wav", "B", "B", audiotest.JPEG(t, 30, 20, red))
	got, err := b.Get(t.Context(), Track, small.ID, 640)
	if err != nil {
		t.Fatal(err)
	}
	if config, err := jpeg.DecodeConfig(bytes.NewReader(got.Data)); err != nil || config.Width != 30 {
		t.Errorf("a small picture became %+v, %v", config, err)
	}
}

func TestCachedPicturesOutliveTheShare(t *testing.T) {
	b := newBench(t, nil)
	seen := b.song("A/1.wav", "A", "A", audiotest.JPEG(t, 20, 20, red))
	unseen := b.song("B/1.wav", "B", "B", audiotest.JPEG(t, 20, 20, red))
	b.shows(Track, seen.ID, red)
	if err := errors.Join(os.RemoveAll(b.music), b.db.SetMusicFolderAvailable(t.Context(), b.folder, false)); err != nil {
		t.Fatal(err)
	}
	b.shows(Track, seen.ID, red)
	b.shows(Track, unseen.ID, nil)
}

// bomb returns a tiny PNG that claims to be huge.
func bomb() []byte {
	var b bytes.Buffer
	b.WriteString("\x89PNG\r\n\x1a\n")
	header := []byte("IHDR")
	header = binary.BigEndian.AppendUint32(header, 60_000)
	header = binary.BigEndian.AppendUint32(header, 60_000)
	header = append(header, 8, 6, 0, 0, 0)
	b.Write(binary.BigEndian.AppendUint32(nil, 13))
	b.Write(header)
	b.Write(binary.BigEndian.AppendUint32(nil, crc32.ChecksumIEEE(header)))
	return b.Bytes()
}

func TestResizeRefusesBadPictures(t *testing.T) {
	for name, data := range map[string][]byte{
		"nothing": nil, "text": []byte("not a picture"), "bomb": bomb(),
		"too big": make([]byte, maxPictureBytes+1), "half": audiotest.JPEG(t, 100, 100, red)[:300],
	} {
		if _, err := resize(data, 160); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if _, err := resize(bomb(), 160); err == nil || !strings.Contains(err.Error(), "too many") {
		t.Errorf("the bomb was decoded: %v", err)
	}
}

func TestResizePutsTransparencyOnWhite(t *testing.T) {
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewNRGBA(image.Rect(0, 0, 40, 40))); err != nil {
		t.Fatal(err)
	}
	out, err := resize(b.Bytes(), 160)
	if err != nil {
		t.Fatal(err)
	}
	img, err := jpeg.Decode(bytes.NewReader(out))
	if err != nil || !similar(img.At(20, 20), color.White) {
		t.Errorf("got %v, %v", img.At(20, 20), err)
	}
}

func TestCacheStaysSmall(t *testing.T) {
	c := newCache(filepath.Join(t.TempDir(), "art"), 10_000, slog.New(slog.DiscardHandler))
	key := func(i int) string { return keyOf("test", i) }
	for i := range 20 {
		if err := c.put(key(i), 160, make([]byte, 1000)); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(time.Duration(i-100) * time.Hour)
		if err := os.Chtimes(c.path(key(i), sizeSuffix(160)), at, at); err != nil {
			t.Fatal(err)
		}
		if i >= 5 {
			// Used pictures stay, even old ones.
			if _, ok := c.get(key(5), 160); !ok {
				t.Fatalf("the picture in use was deleted after %d", i)
			}
		}
	}
	_, total, err := c.list()
	if err != nil || total > 10_000 || total != c.total {
		t.Errorf("the cache has %d bytes and counted %d, %v", total, c.total, err)
	}
	if c.use(key(0), 160) || !c.use(key(19), 160) {
		t.Error("the wrong pictures were deleted")
	}
}

func TestSamePictureIsMadeOnce(t *testing.T) {
	b := newBench(t, nil)
	var loads atomic.Int32
	src := source{key: keyOf("x"), load: func() func(context.Context) ([]byte, error) {
		picture := audiotest.JPEG(t, 50, 50, red)
		return func(context.Context) ([]byte, error) {
			loads.Add(1)
			time.Sleep(50 * time.Millisecond)
			return picture, nil
		}
	}()}
	var all sync.WaitGroup
	for range 20 {
		all.Go(func() {
			if _, err := b.picture(t.Context(), src, 160); err != nil {
				t.Error(err)
			}
		})
	}
	all.Wait()
	if n := loads.Load(); n != 1 {
		t.Errorf("loaded %d times", n)
	}
}

// fakeWeb plays MusicBrainz and the Cover Art Archive.
type fakeWeb struct {
	*httptest.Server
	mu       sync.Mutex
	searches []string
	at       []time.Time
	agent    string
	down     bool
	picture  []byte
}

func newFakeWeb(t *testing.T) *fakeWeb {
	w := &fakeWeb{picture: audiotest.JPEG(t, 60, 60, blue)}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /ws/2/release-group", func(rw http.ResponseWriter, r *http.Request) {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.searches = append(w.searches, r.URL.Query().Get("query"))
		w.at = append(w.at, time.Now())
		w.agent = r.UserAgent()
		if w.down {
			rw.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = rw.Write([]byte(`{"release-groups":[
			{"id":"wrong","title":"Known Album II","score":100},
			{"id":"no-picture","title":"KNOWN album","score":98},
			{"id":"right","title":"Known Album","score":95}]}`))
	})
	mux.HandleFunc("GET /release-group/{id}/front-1200", func(rw http.ResponseWriter, r *http.Request) {
		if r.PathValue("id") == "wrong" {
			t.Error("asked for the cover of another album")
		}
		if r.PathValue("id") != "right" {
			rw.WriteHeader(http.StatusNotFound)
			return
		}
		http.Redirect(rw, r, "/picture.jpg", http.StatusTemporaryRedirect)
	})
	mux.HandleFunc("GET /picture.jpg", func(rw http.ResponseWriter, _ *http.Request) { _, _ = rw.Write(w.picture) })
	w.Server = httptest.NewServer(mux)
	t.Cleanup(w.Close)
	return w
}

func (w *fakeWeb) count() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.searches)
}

func (w *fakeWeb) setDown(down bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.down = down
}

func (b *bench) allowOnline(allow bool) {
	b.t.Helper()
	if err := store.GeneralSettings.Set(b.t.Context(), b.db, model.Settings{ScanEvery: "daily", OnlineArt: allow}); err != nil {
		b.t.Fatal(err)
	}
}

func (b *bench) goOnline(w *fakeWeb) {
	b.online.musicBrainz, b.online.coverArt = w.URL, w.URL
	b.online.client = media.PublicClient(true)
	b.online.pause, b.online.trouble = 100*time.Millisecond, 100*time.Millisecond
	runCtx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); b.Run(runCtx) }()
	b.t.Cleanup(func() { cancel(); <-done })
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("waited too long for %s", what)
		}
	}
}

func TestOnline(t *testing.T) {
	found := make(chan string, 10)
	b := newBench(t, func(o *Options) { o.OnFound = func(id string) { found <- id } })
	w := newFakeWeb(t)
	b.goOnline(w)
	known := b.song("K/1.wav", `The "Band"`, "Known Album (Deluxe Edition)", nil)
	unknown := b.song("U/1.wav", "Nobody", "Unknown", nil)
	untagged := b.song("X/1.wav", "", "", nil)

	b.shows(Album, known.AlbumID, nil)
	time.Sleep(50 * time.Millisecond)
	if w.count() != 0 {
		t.Fatal("asked online without permission")
	}

	b.allowOnline(true)
	b.shows(Album, known.AlbumID, nil) // Nobody waits for the lookup.
	if id := <-found; id != known.AlbumID {
		t.Errorf("found album %q", id)
	}
	b.shows(Album, known.AlbumID, blue)
	b.shows(Track, known.ID, blue)
	if want := `releasegroup:"Known Album" AND artist:"The \"Band\""`; w.searches[0] != want {
		t.Errorf("searched for %s", w.searches[0])
	}
	if w.agent != "yamusi/test (https://github.com/ethanpil/yamusi)" {
		t.Errorf("user agent %q", w.agent)
	}

	b.shows(Album, unknown.AlbumID, nil)
	eventually(t, "the second search", func() bool { return b.cache.missed(keyOf("online", "nobody", "unknown")) })
	b.shows(Album, unknown.AlbumID, nil)
	b.shows(Track, untagged.ID, nil)
	time.Sleep(3 * b.online.pause)
	if n := w.count(); n != 2 {
		t.Errorf("%d searches, want 2: an album that isn't there must not be looked up again", n)
	}
	if gap := w.at[1].Sub(w.at[0]); gap < b.online.pause-10*time.Millisecond {
		t.Errorf("only %v between two searches", gap)
	}

	b.allowOnline(false)
	b.shows(Album, known.AlbumID, blue)
}

func TestOnlineTroubleIsntRemembered(t *testing.T) {
	b := newBench(t, nil)
	w := newFakeWeb(t)
	w.setDown(true)
	b.goOnline(w)
	b.allowOnline(true)
	track := b.song("K/1.wav", "Band", "Known Album", nil)
	b.shows(Album, track.AlbumID, nil)
	eventually(t, "the failed search", func() bool { return w.count() == 1 })
	w.setDown(false)
	eventually(t, "the picture", func() bool {
		_, err := b.Get(t.Context(), Album, track.AlbumID, 320)
		return err == nil
	})
}

func TestOnlineStaysOnTheInternet(t *testing.T) {
	w := newFakeWeb(t)
	if _, err := newBench(t, nil).online.get(t.Context(), w.URL, 1); !errors.Is(err, media.ErrStationAddress) {
		t.Errorf("got %v", err)
	}
}

// Smaller pictures are made from the large copy, so it must not look unused while people see those.
func TestLargeCopyStaysInUse(t *testing.T) {
	b := newBench(t, nil)
	b.allowOnline(true)
	track := b.song("K/1.wav", "Band", "Known Album", nil)
	album, err := b.db.Album(t.Context(), track.AlbumID)
	if err != nil {
		t.Fatal(err)
	}
	l, _ := lookupFor(album.Album)
	picture := audiotest.JPEG(t, 50, 50, blue)
	if err := errors.Join(b.cache.put(l.key, onlineSize, picture), b.Keep(t.Context(), "station", picture)); err != nil {
		t.Fatal(err)
	}
	for name, show := range map[string]struct {
		key string
		get func() error
	}{
		"album":   {l.key, func() error { _, err := b.Get(t.Context(), Album, track.AlbumID, 160); return err }},
		"station": {keptKey("station"), func() error { _, err := b.Kept(t.Context(), "station", 160); return err }},
	} {
		if err := show.get(); err != nil { // Makes the small copy.
			t.Fatal(err)
		}
		large, old := b.cache.path(show.key, sizeSuffix(onlineSize)), time.Now().Add(-10*touchAge)
		if err := errors.Join(os.Chtimes(large, old, old), show.get()); err != nil {
			t.Fatal(err)
		}
		if info, err := os.Stat(large); err != nil || time.Since(info.ModTime()) > touchAge {
			t.Errorf("the large picture of the %s looks unused: %v", name, err)
		}
	}
}

func TestLetters(t *testing.T) {
	for a, b := range map[string]string{
		"Known Album": "KNOWN  album!", "Album (Deluxe Edition)": "Album", "Album [2011 Remaster]": "album",
		"(Deluxe Edition)": "deluxe edition", "Homogénic": "homogénic",
	} {
		if letters(a) != letters(b) {
			t.Errorf("%q and %q should count as the same title", a, b)
		}
	}
	if letters("Album (Live)") == letters("Album") {
		t.Error("a live album counts as the studio album")
	}
}
