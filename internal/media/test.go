package media

import (
	"context"
	"crypto/rand"
	"net/http"
	"sync"

	"github.com/ethanpil/yamusi/internal/store"
)

// kindTest is for the sounds of a receiver test. The hooks don't hear of it, or the player would take it for music.
const kindTest = "test"

// testSounds are the sounds of the test that runs now.
type testSounds struct {
	tag   string
	serve func(w http.ResponseWriter, r *http.Request, key string)
}

// LendTest lets receivers fetch the sounds of a receiver test, until release. address signs them like all other media, so
// the test also finds out whether receivers can reach yamusi.
func (s *Server) LendTest(serve func(w http.ResponseWriter, r *http.Request, key string)) (
	address func(ctx context.Context, receiverHost, key, extension string) (string, error), release func(),
) {
	sounds := &testSounds{tag: rand.Text(), serve: serve}
	s.test.Store(sounds)
	address = func(ctx context.Context, receiverHost, key, _ string) (string, error) {
		wav := rendition{mode: modeOriginal, extension: "wav"}
		return s.address(ctx, receiverHost, target{kind: kindTest, id: key, tag: sounds.tag, rendition: wav})
	}
	return address, sync.OnceFunc(func() { s.test.CompareAndSwap(sounds, nil) })
}

func (s *Server) serveTest(w http.ResponseWriter, r *http.Request, t target) error {
	sounds := s.test.Load()
	if sounds == nil || sounds.tag != t.tag {
		return store.ErrNotFound
	}
	sounds.serve(w, r, t.id)
	return nil
}
