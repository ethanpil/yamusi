package schedule

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/ethanpil/yamusi/internal/store"
)

// pauseWait is how long Pause waits for starts and ends that have begun.
const pauseWait = 30 * time.Second

// token is a lock whose wait can be canceled.
type token chan struct{}

func (t token) take(ctx context.Context) error {
	select {
	case t <- struct{}{}:
		return nil
	case <-ctx.Done():
		return context.Cause(ctx)
	}
}

func (t token) release() { <-t }

// Pause stops the clock during a receiver test: nothing starts or ends until resume. What was due by then follows the rules
// for late starts. It waits for starts and ends that have begun.
func (s *Service) Pause(ctx context.Context) (resume func(), err error) {
	limited, cancel := context.WithTimeout(ctx, pauseWait)
	defer cancel()
	if s.clock.take(limited) != nil {
		return nil, s.tooBusy(ctx)
	}
	resume = sync.OnceFunc(func() {
		s.clock.release()
		s.changed()
	})
	for s.works() {
		select {
		case <-time.After(20 * time.Millisecond):
		case <-limited.Done():
			resume()
			return nil, s.tooBusy(ctx)
		}
	}
	return resume, nil
}

func (s *Service) tooBusy(ctx context.Context) error {
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	return fmt.Errorf("%w: a schedule is starting or ending. Try again in a minute", store.ErrInvalid)
}

// works reports whether a start or an end is going on.
func (s *Service) works() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	busy := len(s.occupied) > 0
	for _, r := range s.runs {
		busy = busy || r.working
	}
	return busy
}
