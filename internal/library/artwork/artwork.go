// Package artwork finds, resizes, and caches the pictures of albums, songs, artists, and folders.
//
// A picture comes from the audio file, then from an image in its directory, then, if people allow
// it, from the Cover Art Archive. Music folders are only read. Everything made here is in the
// cache directory, which can be deleted at any time.
package artwork

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strconv"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/ethanpil/yamusi/internal/library/deadline"
	"github.com/ethanpil/yamusi/internal/library/tags"
	"github.com/ethanpil/yamusi/internal/store"
)

// Sizes are the lengths of a picture's longer side that Get returns. A smaller original isn't
// enlarged. Receivers get 480.
var Sizes = []int{160, 320, 480, 640, 1200}

const (
	// defaultMaxBytes holds the pictures that a grid of 30,000 albums shows.
	defaultMaxBytes = 1 << 30
	// maxDecoders limits how many pictures are in memory at once. A big one takes over 100 MB.
	maxDecoders = 2
	// makeLimit is how long a new picture may take, with waiting for others.
	makeLimit = time.Minute
	// readLimit is how long one directory or file may take. A share that is gone may never answer.
	readLimit = 10 * time.Second
	// listingAge is how long a directory's list of pictures is used, if no scan notices a change.
	listingAge = 10 * time.Minute
	// maxRemembered limits the maps that only save time. A full one is emptied.
	maxRemembered = 20_000
)

// ErrNone means that there is no picture, or none yet. It is also a store.ErrNotFound.
var ErrNone = fmt.Errorf("no artwork: %w", store.ErrNotFound)

// Kind says what a picture is of.
type Kind string

// Kinds of things with pictures.
const (
	Album  Kind = "album"
	Track  Kind = "track"
	Artist Kind = "artist"
	Folder Kind = "folder"
)

// Image is a picture that is ready to be shown.
type Image struct {
	Data []byte
	// Type is the MIME type.
	Type string
	// ETag changes when the picture does. It has no quotes.
	ETag string
}

// Options are what the service needs. Store, Reader, and Dir are required.
type Options struct {
	Store  *store.Store
	Reader *tags.Reader
	// Dir is the cache directory, which belongs to this service alone.
	Dir string
	Log *slog.Logger
	// Version is the program's version. MusicBrainz asks programs to say who they are.
	Version string
	// MaxBytes limits the cache. The default is 1 GiB.
	MaxBytes int64
	// OnFound is called after a picture was found online. Clients that got ErrNone for the album
	// can ask again. It must be quick.
	OnFound func(albumID string)
}

// Service serves pictures. It is safe for concurrent use.
type Service struct {
	store  *store.Store
	reader *tags.Reader
	log    *slog.Logger
	cache  *cache
	online *online
	// versions are part of the pictures' addresses.
	versions *versions

	making   singleflight.Group
	decoders chan struct{}

	mu sync.Mutex
	// listings are the pictures in directories.
	listings map[string]listing
	// broken are the keys of sources that hold no usable picture.
	broken map[string]bool
}

// New returns a service. Looking up pictures online also needs Run.
func New(opts Options) *Service {
	if opts.Log == nil {
		opts.Log = slog.Default()
	}
	if opts.MaxBytes <= 0 {
		opts.MaxBytes = defaultMaxBytes
	}
	if opts.OnFound == nil {
		opts.OnFound = func(string) {}
	}
	numbers := newVersions()
	onFound := opts.OnFound
	opts.OnFound = func(albumID string) {
		numbers.renewAlbum(albumID)
		onFound(albumID)
	}
	pictures := newCache(opts.Dir, opts.MaxBytes, opts.Log)
	return &Service{
		store: opts.Store, reader: opts.Reader, log: opts.Log,
		cache: pictures, online: newOnline(opts, pictures), versions: numbers,
		decoders: make(chan struct{}, maxDecoders),
		listings: map[string]listing{},
		broken:   map[string]bool{},
	}
}

// Run looks up missing album art online until ctx ends, while the setting allows it.
func (s *Service) Run(ctx context.Context) { s.online.run(ctx) }

// Renew gives every picture a new address, so that clients load it again. Call it after pictures
// changed.
func (s *Service) Renew() {
	s.Invalidate()
	s.versions.renew()
}

// Invalidate makes the service look at the music folders again. Call it after songs changed.
func (s *Service) Invalidate() {
	s.mu.Lock()
	defer s.mu.Unlock()
	clear(s.listings)
}

// Get returns the picture of something, as a JPEG whose longer side is at most the next of Sizes.
// It returns ErrNone if there is no picture, and store.ErrNotFound for an unknown ID. If one may be
// found online, it is looked for in the background.
func (s *Service) Get(ctx context.Context, kind Kind, id string, size int) (Image, error) {
	size = fitSize(size)
	sources, err := s.sources(ctx, kind, id)
	if err != nil {
		return Image{}, err
	}
	for source := range sources {
		data, err := s.picture(ctx, source, size)
		if err == nil {
			return Image{Data: data, Type: "image/jpeg", ETag: source.key + "-" + strconv.Itoa(size)}, nil
		}
		if ctx.Err() != nil {
			return Image{}, ctx.Err()
		}
		if !errors.Is(err, ErrNone) {
			s.log.Debug("couldn't use a picture", "source", source.name, "error", err)
		}
	}
	return Image{}, ErrNone
}

func fitSize(size int) int {
	i, _ := slices.BinarySearch(Sizes, size)
	return Sizes[min(i, len(Sizes)-1)]
}

// picture returns a source's picture in a size, from the cache if possible.
func (s *Service) picture(ctx context.Context, src source, size int) ([]byte, error) {
	if data, ok := s.cache.get(src.key, size); ok {
		return data, nil
	}
	if src.offline || s.isBroken(src.key) {
		return nil, ErrNone
	}
	// People often ask for the same picture at the same time. It is made once, and one of them
	// leaving must not spoil it for the others.
	made := s.making.DoChan(src.key+"-"+strconv.Itoa(size), func() (any, error) {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), makeLimit)
		defer cancel()
		return s.make(ctx, src, size)
	})
	select {
	case result := <-made:
		data, _ := result.Val.([]byte)
		return data, result.Err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *Service) make(ctx context.Context, src source, size int) ([]byte, error) {
	select {
	case s.decoders <- struct{}{}:
		defer func() { <-s.decoders }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	original, err := src.load(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the picture: %w", err)
	}
	data, err := deadline.Do(ctx, makeLimit, func() ([]byte, error) { return resize(original, size) })
	if err != nil {
		if ctx.Err() == nil {
			s.markBroken(src.key)
		}
		return nil, fmt.Errorf("resize the picture: %w", err)
	}
	if err := s.cache.put(src.key, size, data); err != nil {
		s.log.Warn("couldn't save a picture in the cache", "error", err)
	}
	return data, nil
}

func (s *Service) isBroken(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.broken[key]
}

func (s *Service) markBroken(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.broken) >= maxRemembered {
		clear(s.broken)
	}
	s.broken[key] = true
}

// readFile reads a picture from a music folder.
func readFile(ctx context.Context, path string) ([]byte, error) {
	return deadline.Do(ctx, readLimit, func() ([]byte, error) {
		info, err := os.Stat(path)
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() || info.Size() > maxPictureBytes {
			return nil, fmt.Errorf("%s isn't a picture of a reasonable size", path)
		}
		return os.ReadFile(path)
	})
}
