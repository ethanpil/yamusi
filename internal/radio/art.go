package radio

import (
	"context"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/ethanpil/yamusi/internal/library/artwork"
	"github.com/ethanpil/yamusi/internal/store"
)

const (
	maxPicture   = 5 << 20
	pictureLimit = 10 * time.Second
	// maxFetchers is how many pictures are fetched at once. Slow websites must not hold up all others.
	maxFetchers = 8
	// picturelessAge is how long an address without a usable picture isn't tried again.
	picturelessAge = 6 * time.Hour
)

// artURL returns the address of a station's picture on this server, or nothing if there is none. It changes when the
// picture's own address does.
func artURL(st store.Station) string {
	if st.Favicon == "" {
		return ""
	}
	version := strconv.FormatUint(uint64(crc32.ChecksumIEEE([]byte(st.Favicon))), 36)
	return "/api/v1/stations/" + url.PathEscape(idOf(st)) + "/art?v=" + version
}

// Art returns a station's picture, whose longer side is about size pixels. It returns artwork.ErrNone if there is none
// that can be used.
//
// The browser doesn't fetch it itself, because that would tell the station's website who looks at it, and fail for
// plain HTTP. It never asks Radio Browser: a page with old results would cause a question for each of them.
func (s *Service) Art(ctx context.Context, id string, size int) (artwork.Image, error) {
	st, err := s.known(ctx, id)
	if err != nil {
		return artwork.Image{}, err
	}
	if st.Favicon == "" {
		return artwork.Image{}, artwork.ErrNone
	}
	picture, err := s.pictures.Kept(ctx, st.Favicon, size)
	if !errors.Is(err, artwork.ErrNone) {
		return picture, err
	}
	if s.isPictureless(st.Favicon) {
		return artwork.Image{}, artwork.ErrNone
	}
	// One that leaves must not spoil it for others who wait for the same picture.
	done := s.fetching.DoChan(st.Favicon, func() (any, error) {
		return nil, s.fetchPicture(context.WithoutCancel(ctx), st.Favicon)
	})
	select {
	case result := <-done:
		if result.Err != nil {
			return artwork.Image{}, artwork.ErrNone
		}
	case <-ctx.Done():
		return artwork.Image{}, ctx.Err()
	}
	return s.pictures.Kept(ctx, st.Favicon, size)
}

func (s *Service) known(ctx context.Context, id string) (store.Station, error) {
	uuid, ok := browserID(id)
	if !ok {
		return s.store.Station(ctx, id)
	}
	found, ok := s.recall(ctx, uuid)
	if !ok {
		return store.Station{}, artwork.ErrNone
	}
	return found.Station, nil
}

func (s *Service) isPictureless(address string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	at, ok := s.pictureless[address]
	return ok && s.now().Sub(at) < picturelessAge
}

// fetchPicture keeps the picture at an address, or remembers that there is none.
func (s *Service) fetchPicture(ctx context.Context, address string) error {
	s.fetchers <- struct{}{}
	defer func() { <-s.fetchers }()
	data, err := s.download(ctx, address)
	if err == nil {
		err = s.pictures.Keep(ctx, address, data)
	}
	if err != nil {
		s.log.Debug("couldn't get a station's picture", "error", err)
		s.mu.Lock()
		defer s.mu.Unlock()
		if len(s.pictureless) >= maxRemembered {
			clear(s.pictureless)
		}
		s.pictureless[address] = s.now()
	}
	return err
}

func (s *Service) download(ctx context.Context, address string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, pictureLimit)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("User-Agent", s.userAgent)
	response, err := s.pictureClient.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the answer is %s", response.Status)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxPicture+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxPicture {
		return nil, errors.New("the picture is too big")
	}
	return data, nil
}
