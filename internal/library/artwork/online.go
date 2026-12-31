package artwork

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/ethanpil/yamusi/internal/library/deadline"
	"github.com/ethanpil/yamusi/internal/media"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/store"
)

const (
	musicBrainz = "https://musicbrainz.org"
	coverArt    = "https://coverartarchive.org"

	onlineLimit = 30 * time.Second
	// requestPause is MusicBrainz's rule: at most one request in a second. A little more allows
	// for clocks and networks that aren't even.
	requestPause = 1100 * time.Millisecond
	// troublePause is the wait after a service or the network failed.
	troublePause = 5 * time.Minute
	// maxWaiting limits the lookups that wait, which take a second or more each. People who look
	// at an album again put it back in line.
	maxWaiting = 500
	// maxMatches is how many releases with the same name are tried.
	maxMatches = 3
	// onlineSize is the size that online pictures are kept in. The smaller ones are made from it.
	onlineSize = 1200
)

// errNotOnline means that an online service answered, and has nothing.
var errNotOnline = errors.New("not found online")

// online finds album covers with MusicBrainz, which knows albums, and the Cover Art Archive, which
// has the pictures. It sends them the album's artist and title, so it only works if people turn it
// on.
type online struct {
	store     *store.Store
	cache     *cache
	log       *slog.Logger
	client    *http.Client
	userAgent string
	onFound   func(albumID string)

	// Tests replace these.
	musicBrainz, coverArt string
	pause, trouble        time.Duration

	wake chan struct{}
	// last is when MusicBrainz was last asked. Only run uses it.
	last time.Time

	mu      sync.Mutex
	waiting []lookup
	queued  map[string]bool // By key.
}

type lookup struct {
	key, albumID, artist, title string
}

func newOnline(opts Options, c *cache) *online {
	client := media.PublicClient(false) // The archive redirects to other servers.
	client.Timeout = onlineLimit
	return &online{
		store: opts.Store, cache: c, log: opts.Log, onFound: opts.OnFound,
		client:      client,
		userAgent:   "yamusi/" + opts.Version + " (https://github.com/ethanpil/yamusi)",
		musicBrainz: musicBrainz, coverArt: coverArt,
		pause: requestPause, trouble: troublePause,
		wake:   make(chan struct{}, 1),
		queued: map[string]bool{},
	}
}

func (o *online) enabled(ctx context.Context) bool {
	settings, err := store.GeneralSettings.Get(ctx, o.store)
	return err == nil && settings.OnlineArt
}

// source returns an album's online picture if it is already here. Otherwise it puts the album in
// line, if people allow it. A picture that was found stays in use when the setting is turned off.
func (o *online) source(ctx context.Context, albumID string) (source, bool) {
	detail, err := o.store.Album(ctx, albumID)
	if err != nil {
		return source{}, false
	}
	l, ok := lookupFor(detail.Album)
	if !ok {
		return source{}, false
	}
	if o.cache.use(l.key, onlineSize) {
		return source{key: l.key, name: "online", load: func(context.Context) ([]byte, error) {
			data, ok := o.cache.get(l.key, onlineSize)
			if !ok {
				return nil, ErrNone // Deleted a moment ago to make room.
			}
			return data, nil
		}}, true
	}
	if o.enabled(ctx) && !o.cache.missed(l.key) {
		o.enqueue(l)
	}
	return source{}, false
}

// lookupFor returns what to search for, or false if the album isn't tagged well enough.
func lookupFor(album model.Album) (lookup, bool) {
	artist, title := letters(album.Artist), letters(album.Title)
	if artist == "" || title == "" {
		return lookup{}, false
	}
	return lookup{keyOf("online", artist, title), album.ID, album.Artist, withoutEdition(album.Title)}, true
}

func (o *online) enqueue(l lookup) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.queued[l.key] {
		return
	}
	if len(o.waiting) >= maxWaiting {
		delete(o.queued, o.waiting[0].key)
		o.waiting = o.waiting[1:]
	}
	o.queued[l.key] = true
	o.waiting = append(o.waiting, l)
	select {
	case o.wake <- struct{}{}:
	default:
	}
}

// next returns the album that came last, because someone is likely looking at it.
func (o *online) next() (lookup, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.waiting) == 0 {
		return lookup{}, false
	}
	l := o.waiting[len(o.waiting)-1]
	o.waiting = o.waiting[:len(o.waiting)-1]
	return l, true
}

func (o *online) done(l lookup) {
	o.mu.Lock()
	defer o.mu.Unlock()
	delete(o.queued, l.key)
}

func (o *online) run(ctx context.Context) {
	for ctx.Err() == nil {
		l, ok := o.next()
		if !ok {
			select {
			case <-ctx.Done():
			case <-o.wake:
			}
			continue
		}
		err := o.find(ctx, l)
		o.done(l)
		if err != nil && ctx.Err() == nil {
			o.log.Warn("couldn't look up album art online. It will be tried again later", "error", err)
			sleep(ctx, o.trouble)
		}
	}
}

// find looks up one album and saves the result, including that there is none. An error means that
// asking failed, which says nothing about the album.
func (o *online) find(ctx context.Context, l lookup) error {
	if !o.enabled(ctx) {
		return nil // It was turned off while the album waited.
	}
	picture, err := o.fetch(ctx, l)
	if errors.Is(err, errNotOnline) {
		return o.cache.putMiss(l.key)
	}
	if err != nil {
		return err
	}
	if err := o.cache.put(l.key, onlineSize, picture); err != nil {
		return err
	}
	o.onFound(l.albumID)
	return nil
}

func (o *online) fetch(ctx context.Context, l lookup) ([]byte, error) {
	ids, err := o.search(ctx, l)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		data, err := o.get(ctx, o.coverArt+"/release-group/"+url.PathEscape(id)+"/front-1200", maxPictureBytes)
		if err == nil {
			data, err = deadline.Do(ctx, makeLimit, func() ([]byte, error) { return resize(data, onlineSize) })
			if err == nil {
				return data, nil
			}
			o.log.Debug("couldn't use an online picture", "error", err)
			continue
		}
		if !errors.Is(err, errNotOnline) {
			return nil, err
		}
	}
	return nil, errNotOnline
}

// search returns the MusicBrainz IDs of the albums with the same title. MusicBrainz also returns
// similar ones, whose covers would be wrong.
func (o *online) search(ctx context.Context, l lookup) ([]string, error) {
	sleep(ctx, o.pause-time.Since(o.last))
	o.last = time.Now()
	query := url.Values{
		"query": {fmt.Sprintf("releasegroup:%s AND artist:%s", quote(l.title), quote(l.artist))},
		"fmt":   {"json"},
		"limit": {"10"},
	}
	data, err := o.get(ctx, o.musicBrainz+"/ws/2/release-group?"+query.Encode(), 1<<20)
	if err != nil {
		return nil, err
	}
	var answer struct {
		Groups []struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		} `json:"release-groups"`
	}
	if err := json.Unmarshal(data, &answer); err != nil {
		return nil, fmt.Errorf("read MusicBrainz's answer: %w", err)
	}
	var ids []string
	for _, group := range answer.Groups {
		if group.ID != "" && letters(group.Title) == letters(l.title) && len(ids) < maxMatches {
			ids = append(ids, group.ID)
		}
	}
	return ids, nil
}

// get fetches a page of at most limit bytes. It returns errNotOnline if there is none.
func (o *online) get(ctx context.Context, address string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", o.userAgent)
	resp, err := o.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound, http.StatusBadRequest:
		return nil, errNotOnline
	default:
		return nil, fmt.Errorf("%s answered %s", req.URL.Host, resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("read the answer of %s: %w", req.URL.Host, err)
	}
	if int64(len(data)) > limit {
		return nil, errNotOnline // Nothing useful is that big.
	}
	return data, nil
}

// quote makes a phrase for MusicBrainz's search, whose syntax has special characters.
func quote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// edition matches additions such as "(Deluxe Edition)" and "[Remastered 2011]".
var edition = regexp.MustCompile(`(?i)\s*[(\[][^)\]]*\b(?:edition|remaster(?:ed)?|deluxe|expanded|bonus|version|anniversary|disc|cd|explicit)\b[^)\]]*[)\]]`)

func withoutEdition(title string) string {
	if short := strings.TrimSpace(edition.ReplaceAllString(title, "")); short != "" {
		return short
	}
	return title
}

// letters returns the letters and digits of a name, without case, accents, and the edition.
func letters(name string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return r
		}
		return -1
	}, store.SameText(withoutEdition(name)))
}

func sleep(ctx context.Context, d time.Duration) {
	if d <= 0 {
		return
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}
