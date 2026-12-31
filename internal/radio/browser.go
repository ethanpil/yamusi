package radio

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/store"
)

// ErrUnavailable means that none of Radio Browser's servers answered.
var ErrUnavailable = errors.New("Radio Browser can't be reached") //nolint:staticcheck // It starts with a name.

const (
	browserDomain = "radio-browser.info"
	// browserPool is a name for all servers together.
	browserPool = "all.api." + browserDomain

	dnsLimit    = 5 * time.Second
	answerLimit = 8 * time.Second
	// serversAge is how long the list of servers is used.
	serversAge = time.Hour
	// cacheAge is what the servers use, too.
	cacheAge  = 10 * time.Minute
	maxCached = 200
	maxAnswer = 8 << 20
	maxTags   = 10
)

// browser is a client for Radio Browser, a public list of stations that volunteers run. See
// https://api.radio-browser.info/howto. Its callers check the setting first.
type browser struct {
	client    *http.Client
	userAgent string
	log       *slog.Logger
	// discover returns the addresses of the servers in the order to try them. Tests replace it.
	discover func(ctx context.Context) []string
	now      func() time.Time

	mu        sync.Mutex
	servers   []string
	serversAt time.Time
	cache     map[string]cachedAnswer
}

type cachedAnswer struct {
	value any
	at    time.Time
}

func newBrowser(userAgent string, log *slog.Logger) *browser {
	return &browser{
		client: &http.Client{Timeout: answerLimit, CheckRedirect: stayWithRadioBrowser}, userAgent: userAgent, log: log,
		discover: discoverServers, now: time.Now, cache: map[string]cachedAnswer{},
	}
}

// stayWithRadioBrowser refuses redirects to others. They could lead to devices at home, or tell others what people search.
func stayWithRadioBrowser(request *http.Request, via []*http.Request) error {
	if request.URL.Scheme != "https" || !strings.HasSuffix(request.URL.Hostname(), "."+browserDomain) || len(via) > 3 {
		return fmt.Errorf("a redirect to %s isn't allowed", request.URL.Host)
	}
	return nil
}

// discoverServers asks DNS for the servers, which come and go. LookupSRV shuffles them. The name of the pool is a
// second chance, for networks whose DNS doesn't pass on such questions.
func discoverServers(ctx context.Context) []string {
	ctx, cancel := context.WithTimeout(ctx, dnsLimit)
	defer cancel()
	_, records, _ := net.DefaultResolver.LookupSRV(ctx, "api", "tcp", browserDomain) // Without any, the pool remains.
	var servers []string
	for _, r := range records {
		name := strings.ToLower(strings.TrimSuffix(r.Target, "."))
		// Nobody else may get the searches, even if someone changes the answers of DNS.
		if strings.HasSuffix(name, "."+browserDomain) {
			servers = append(servers, "https://"+name)
		}
	}
	return append(servers, "https://"+browserPool)
}

// entry is a station in Radio Browser's answers.
type entry struct {
	UUID        string `json:"stationuuid"`
	Name        string `json:"name"`
	URL         string `json:"url"`
	Favicon     string `json:"favicon"`
	Tags        string `json:"tags"`
	CountryCode string `json:"countrycode"`
	Codec       string `json:"codec"`
	Bitrate     int    `json:"bitrate"`
}

// station returns false if the entry isn't usable. Anyone can add stations, so everything is checked.
func (e entry) station() (store.Station, bool) {
	address, err := cleanAddress(e.URL)
	name := store.CleanStationName(e.Name)
	if err != nil || name == "" || !uuidFormat.MatchString(e.UUID) {
		return store.Station{}, false
	}
	favicon := ""
	if scheme.MatchString(strings.TrimSpace(e.Favicon)) {
		favicon, _ = cleanAddress(e.Favicon) // Without a usable address, there is no picture.
	}
	return store.Station{Name: name, URL: address, Favicon: favicon, RadioBrowserID: e.UUID}, true
}

func (e entry) describe(st store.Station) model.FoundStation {
	found := model.FoundStation{
		ID: idOf(st), Name: st.Name, ArtURL: artURL(st), Tags: []string{}, CountryCode: e.CountryCode,
		Codec: store.CleanStationName(e.Codec), Bitrate: max(e.Bitrate, 0),
	}
	if found.Codec == "UNKNOWN" {
		found.Codec = ""
	}
	for tag := range strings.SplitSeq(e.Tags, ",") {
		if tag = store.CleanStationName(tag); tag != "" && len(found.Tags) < maxTags {
			found.Tags = append(found.Tags, tag)
		}
	}
	return found
}

type searchAnswer struct {
	entries []entry
	more    bool
}

func (b *browser) search(ctx context.Context, q Query) ([]entry, bool, error) {
	query := url.Values{
		"hidebroken": {"true"}, "order": {"clickcount"}, "reverse": {"true"},
		"offset": {strconv.Itoa(q.Offset)},
		"limit":  {strconv.Itoa(q.Limit + 1)}, // One more shows whether there are more.
	}
	for name, value := range map[string]string{"name": q.Name, "tag": q.Tag, "countrycode": q.Country} {
		if value != "" {
			query.Set(name, value)
		}
	}
	path := "/json/stations/search?" + query.Encode()
	answer, err := cached(b, path, func() (searchAnswer, error) {
		var entries []entry
		if err := b.get(ctx, path, &entries); err != nil {
			return searchAnswer{}, err
		}
		more := len(entries) > q.Limit
		return searchAnswer{entries[:min(len(entries), q.Limit)], more}, nil
	})
	return answer.entries, answer.more, err
}

func (b *browser) station(ctx context.Context, uuid string) (entry, error) {
	var entries []entry
	if err := b.get(ctx, "/json/stations/byuuid?uuids="+uuid, &entries); err != nil {
		return entry{}, err
	}
	if len(entries) == 0 {
		return entry{}, fmt.Errorf("look up a station: %w", store.ErrNotFound)
	}
	return entries[0], nil
}

func (b *browser) click(ctx context.Context, uuid string) error {
	var answer struct{}
	return b.get(ctx, "/json/url/"+uuid, &answer)
}

const listQuery = "?hidebroken=true&order=stationcount&reverse=true"

func (b *browser) countries(ctx context.Context) ([]model.StationCountry, error) {
	const path = "/json/countries" + listQuery
	return cached(b, path, func() ([]model.StationCountry, error) {
		var answer []struct {
			Name  string `json:"name"`
			Code  string `json:"iso_3166_1"`
			Count int    `json:"stationcount"`
		}
		if err := b.get(ctx, path, &answer); err != nil {
			return nil, err
		}
		list, seen := []model.StationCountry{}, map[string]bool{}
		for _, c := range answer {
			if name := store.CleanStationName(c.Name); len(c.Code) == 2 && name != "" && !seen[c.Code] {
				seen[c.Code] = true
				list = append(list, model.StationCountry{Code: c.Code, Name: name, StationCount: c.Count})
			}
		}
		return list, nil
	})
}

func (b *browser) tags(ctx context.Context, text string, limit int) ([]model.StationTag, error) {
	path := "/json/tags"
	if text != "" {
		path += "/" + url.PathEscape(text)
	}
	path += listQuery + "&limit=" + strconv.Itoa(limit)
	return cached(b, path, func() ([]model.StationTag, error) {
		var answer []struct {
			Name  string `json:"name"`
			Count int    `json:"stationcount"`
		}
		if err := b.get(ctx, path, &answer); err != nil {
			return nil, err
		}
		list, seen := []model.StationTag{}, map[string]bool{"": true}
		for _, t := range answer {
			if name := store.CleanStationName(t.Name); !seen[name] { // Cleaning can make two the same.
				seen[name] = true
				list = append(list, model.StationTag{Name: name, StationCount: t.Count})
			}
		}
		return list, nil
	})
}

// cached returns a recent answer, or loads a new one. Nobody may change what it returns.
func cached[T any](b *browser, key string, load func() (T, error)) (T, error) {
	b.mu.Lock()
	known, ok := b.cache[key]
	b.mu.Unlock()
	if ok && b.now().Sub(known.at) < cacheAge {
		return known.value.(T), nil // Each path always has the same type.
	}
	value, err := load()
	if err != nil {
		return value, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.cache) >= maxCached {
		clear(b.cache)
	}
	b.cache[key] = cachedAnswer{value, b.now()}
	return value, nil
}

// get asks one server after the other until one answers.
func (b *browser) get(ctx context.Context, path string, out any) error {
	var problems []error
	for _, server := range b.list(ctx) {
		err := b.getFrom(ctx, server, path, out)
		if err == nil {
			b.prefer(server)
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		problems = append(problems, err)
	}
	b.mu.Lock()
	b.servers = nil // There may be others now.
	b.mu.Unlock()
	err := errors.Join(problems...)
	b.log.Warn("Radio Browser can't be reached", "error", err)
	return fmt.Errorf("%w: %w", ErrUnavailable, err)
}

func (b *browser) getFrom(ctx context.Context, server, path string, out any) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, server+path, nil)
	if err != nil {
		return err
	}
	request.Header.Set("User-Agent", b.userAgent)
	response, err := b.client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("%s answered %s", request.URL.Host, response.Status)
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, maxAnswer)).Decode(out); err != nil {
		return fmt.Errorf("read the answer of %s: %w", request.URL.Host, err)
	}
	return nil
}

// list returns the servers, the one that answered last first.
func (b *browser) list(ctx context.Context) []string {
	b.mu.Lock()
	servers, at := slices.Clone(b.servers), b.serversAt
	b.mu.Unlock()
	if len(servers) > 0 && b.now().Sub(at) < serversAge {
		return servers
	}
	servers = b.discover(ctx)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.servers, b.serversAt = slices.Clone(servers), b.now()
	return servers
}

func (b *browser) prefer(server string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if i := slices.Index(b.servers, server); i > 0 {
		b.servers = slices.Insert(slices.Delete(b.servers, i, i+1), 0, server)
	}
}
