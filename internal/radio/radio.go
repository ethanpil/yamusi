// Package radio looks after stations: the saved ones, those that a search with Radio Browser finds, and their
// pictures.
//
// A station from Radio Browser can play without being saved. Its ID is "rb-" and the UUID that it has there, which is
// the same on all of Radio Browser's servers.
package radio

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/ethanpil/yamusi/internal/library/artwork"
	"github.com/ethanpil/yamusi/internal/media"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/store"
)

const (
	// maxAddress is longer than what stations have, even with keys in them.
	maxAddress = 2000
	// probeLimit is how long people wait to hear whether a station is there.
	probeLimit = 15 * time.Second
	// foundAge is how long yamusi trusts what it knows about a station that isn't saved. Radio Browser corrects
	// addresses.
	foundAge = 24 * time.Hour
	// retryAge is how long yamusi goes on with old news after Radio Browser didn't answer. Each start would wait for it.
	retryAge = 10 * time.Minute
	// maxRemembered limits the maps in memory. A full one is emptied.
	maxRemembered = 5000
	// SaveAnyway answers the question whether to save a station that doesn't answer.
	SaveAnyway = "save"
)

// Media finds out what is at an address, and sends stations to receivers. *media.Server is one.
type Media interface {
	ProbeStation(ctx context.Context, address string) (media.StationInfo, error)
	Station(ctx context.Context, q media.StationRequest) (media.Item, error)
}

// Pictures keeps pictures. *artwork.Service is one.
type Pictures interface {
	Keep(ctx context.Context, name string, data []byte) error
	Kept(ctx context.Context, name string, size int) (artwork.Image, error)
}

// Options are what a Service needs.
type Options struct {
	Store    *store.Store
	Pictures Pictures
	Log      *slog.Logger
	// Version is the program's version. Radio Browser asks programs to say who they are.
	Version string
	// OnChange is called after the list of saved stations changed. It must be quick.
	OnChange func()
}

// Service looks after stations. It is safe for concurrent use.
type Service struct {
	store     *store.Store
	media     Media
	pictures  Pictures
	log       *slog.Logger
	userAgent string
	onChange  func()
	browser   *browser

	// pictureClient fetches pictures.
	pictureClient *http.Client
	fetching      singleflight.Group
	fetchers      chan struct{}

	// now is replaced in tests.
	now func() time.Time

	mu sync.Mutex
	// found are stations from searches, by Radio Browser's ID.
	found map[string]foundStation
	// pictureless are the addresses that lately gave no picture, and when.
	pictureless map[string]time.Time
	// clicked is when Radio Browser was told last that a station plays.
	clicked map[string]time.Time
}

type foundStation struct {
	store.Station
	// at is when Radio Browser said this, and tried when yamusi last asked again in vain.
	at, tried time.Time
}

// New returns a Service. Before anything plays, SetMedia must be called.
func New(o Options) *Service {
	if o.Log == nil {
		o.Log = slog.Default()
	}
	if o.OnChange == nil {
		o.OnChange = func() {}
	}
	userAgent := "yamusi/" + o.Version
	return &Service{
		store: o.Store, pictures: o.Pictures, log: o.Log, onChange: o.OnChange, userAgent: userAgent,
		browser:       newBrowser(userAgent, o.Log),
		pictureClient: media.PublicClient(false),
		fetchers:      make(chan struct{}, maxFetchers),
		now:           time.Now,
		found:         map[string]foundStation{},
		pictureless:   map[string]time.Time{},
		clicked:       map[string]time.Time{},
	}
}

// SetMedia connects the server for receivers, which itself needs the Service for the addresses of stations.
func (s *Service) SetMedia(m Media) { s.media = m }

// Stations lists the saved stations.
func (s *Service) Stations(ctx context.Context) ([]model.Station, error) {
	return describeAll(s.store.Stations(ctx))
}

// SearchStations returns the saved stations whose names match a text, the best first and up to limit, and how many
// match. It asks nobody on the internet, unlike Search.
func (s *Service) SearchStations(ctx context.Context, text string, limit int) (model.Page[model.Station], error) {
	found, err := s.store.SearchStations(ctx, text, limit)
	list, err := describeAll(found.Items, err)
	return model.Page[model.Station]{Items: list, Total: found.Total}, err
}

func describeAll(list []store.Station, err error) ([]model.Station, error) {
	if err != nil {
		return nil, err
	}
	out := make([]model.Station, len(list))
	for i, st := range list {
		out[i] = describe(st)
	}
	return out, nil
}

func describe(st store.Station) model.Station {
	out := model.Station{ID: st.ID, Name: st.Name, URL: st.URL, ArtURL: artURL(st)}
	if st.RadioBrowserID != "" {
		out.FoundID = browserPrefix + st.RadioBrowserID
	}
	return out
}

// Input is what people say about a station.
type Input struct {
	// Name may be empty when a station is added.
	Name string
	URL  string
	// Resolve is SaveAnyway to save a station that doesn't answer. Otherwise, that is a model.Conflict.
	Resolve string
}

// Add saves the station at an address.
func (s *Service) Add(ctx context.Context, in Input) (model.Station, error) {
	address, err := cleanAddress(in.URL)
	if err != nil {
		return model.Station{}, err
	}
	name := store.CleanStationName(in.Name)
	info, err := s.probe(ctx, address, in.Resolve)
	if err != nil {
		return model.Station{}, err
	}
	if name == "" {
		name = store.CleanStationName(info.Name)
	}
	if name == "" {
		u, _ := url.Parse(address) // cleanAddress checked it.
		name = u.Hostname()
	}
	return s.saved(s.store.AddStation(ctx, store.Station{Name: name, URL: address}))
}

// AddFound saves a station that a search found. Radio Browser checks its stations every day, so yamusi doesn't.
func (s *Service) AddFound(ctx context.Context, id, name string) (model.Station, error) {
	uuid, ok := browserID(id)
	if !ok {
		return model.Station{}, fmt.Errorf("save a station: %w", store.ErrNotFound)
	}
	found, err := s.lookUp(ctx, uuid)
	if err != nil {
		return model.Station{}, err
	}
	st := found.Station
	if name = store.CleanStationName(name); name != "" {
		st.Name = name
	}
	return s.saved(s.store.AddStation(ctx, st))
}

// Update changes the name and address of a saved station.
func (s *Service) Update(ctx context.Context, id string, in Input) (model.Station, error) {
	st, err := s.store.Station(ctx, id)
	if err != nil {
		return model.Station{}, err
	}
	address, err := cleanAddress(in.URL)
	if err != nil {
		return model.Station{}, err
	}
	if address != st.URL {
		if _, err := s.probe(ctx, address, in.Resolve); err != nil {
			return model.Station{}, err
		}
		// It isn't the one that Radio Browser knows anymore. People more likely fixed its address than chose another
		// station, so its picture stays.
		st.URL, st.RadioBrowserID = address, ""
	}
	st.Name = in.Name
	return s.saved(s.store.UpdateStation(ctx, st))
}

func (s *Service) saved(st store.Station, err error) (model.Station, error) {
	if err != nil {
		return model.Station{}, err
	}
	s.onChange()
	return describe(st), nil
}

// Delete deletes a saved station. If it plays, it goes on.
func (s *Service) Delete(ctx context.Context, id string) error {
	if err := s.store.DeleteStation(ctx, id); err != nil {
		return err
	}
	s.onChange()
	return nil
}

// Move puts a saved station before another one, or at the end if before is empty.
func (s *Service) Move(ctx context.Context, id, before string) error {
	if err := s.store.MoveStation(ctx, id, before); err != nil {
		return err
	}
	s.onChange()
	return nil
}

// probe checks that there is a station at an address, and puts problems in words for people.
func (s *Service) probe(ctx context.Context, address, resolve string) (media.StationInfo, error) {
	if resolve == SaveAnyway {
		return media.StationInfo{}, nil
	}
	limited, cancel := context.WithTimeout(ctx, probeLimit)
	defer cancel()
	info, err := s.media.ProbeStation(limited, address)
	switch {
	case err == nil:
		return info, nil
	case ctx.Err() != nil:
		return media.StationInfo{}, ctx.Err()
	case errors.Is(err, media.ErrStationAddress):
		return media.StationInfo{}, invalid("yamusi can't connect to this address. Enter another one")
	case errors.Is(err, media.ErrNotStation):
		return media.StationInfo{}, invalid("there is no station at this address. Enter the address of its stream")
	}
	s.log.Info("a new station doesn't answer", "error", err)
	return media.StationInfo{}, &model.Conflict{
		Kind: model.ConflictSilent, Title: "This station doesn't answer",
		Body:    "Check the address, or save it and try again later.",
		Options: []model.ConflictOption{{ID: SaveAnyway, Label: "Save anyway", ZoneIDs: []string{}}},
	}
}

func invalid(text string) error { return fmt.Errorf("%w: %s", store.ErrInvalid, text) }

// scheme matches the start of a full address. "example.com:8000" isn't one.
var scheme = regexp.MustCompile(`(?i)^[a-z][a-z0-9+.-]*://`)

// cleanAddress checks an address, and completes one without http://.
func cleanAddress(text string) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", invalid("enter the station's address")
	}
	if !scheme.MatchString(text) {
		text = "http://" + text
	}
	u, err := url.Parse(text)
	if err != nil || u.Hostname() == "" || u.Scheme != "http" && u.Scheme != "https" {
		return "", invalid("enter an address that starts with http:// or https://")
	}
	// The address is longer now if it had no http:// or has characters from other scripts.
	if text = u.String(); len(text) > maxAddress {
		return "", invalid("this address is too long. Enter a shorter one")
	}
	return text, nil
}

const browserPrefix = "rb-"

var uuidFormat = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

// browserID returns Radio Browser's ID of a station, or false if the ID belongs to a saved one.
func browserID(id string) (string, bool) {
	uuid, ok := strings.CutPrefix(id, browserPrefix)
	return uuid, ok && uuidFormat.MatchString(uuid)
}

// idOf returns the ID that a station has for clients.
func idOf(st store.Station) string {
	if st.ID != "" {
		return st.ID
	}
	return browserPrefix + st.RadioBrowserID
}
