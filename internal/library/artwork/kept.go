package artwork

import (
	"context"
	"strconv"

	"github.com/ethanpil/yamusi/internal/library/deadline"
)

// Pictures that others fetch, such as those of radio stations, use the same cache. Whoever keeps one names it with an
// address or something else that is unique.

func keptKey(name string) string { return keyOf("kept", name) }

// Keep saves a picture for Kept. It fails if data isn't a JPEG, PNG, GIF, or WebP picture of a reasonable size. What is
// kept is a new JPEG made from its pixels, so nothing else in the file gets through.
func (s *Service) Keep(ctx context.Context, name string, data []byte) error {
	select {
	case s.decoders <- struct{}{}:
		defer func() { <-s.decoders }()
	case <-ctx.Done():
		return ctx.Err()
	}
	picture, err := deadline.Do(ctx, makeLimit, func() ([]byte, error) { return resize(data, onlineSize) })
	if err != nil {
		return err
	}
	return s.cache.put(keptKey(name), onlineSize, picture)
}

// Kept returns a picture like Get. It returns ErrNone if nobody kept one, or if it was deleted to make room.
func (s *Service) Kept(ctx context.Context, name string, size int) (Image, error) {
	key := keptKey(name)
	if !s.cache.has(key, onlineSize) {
		return Image{}, ErrNone
	}
	size = fitSize(size)
	data, err := s.picture(ctx, source{key: key, name: "kept", load: func(context.Context) ([]byte, error) {
		data, ok := s.cache.get(key, onlineSize)
		if !ok {
			return nil, ErrNone
		}
		return data, nil
	}}, size)
	if err != nil {
		return Image{}, err
	}
	return Image{Data: data, Type: "image/jpeg", ETag: key + "-" + strconv.Itoa(size)}, nil
}
