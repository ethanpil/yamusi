// Package deadline runs calls that can't be interrupted, such as reading a file on a share whose
// server is gone, without waiting for them forever.
package deadline

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// ErrExceeded means that a call took too long and was left behind.
var ErrExceeded = errors.New("took too long")

type result[T any] struct {
	value T
	err   error
}

// Do runs fn and returns its result. If fn takes longer than the limit, or ctx ends first, Do
// returns without it: fn goes on in the background, and its result is dropped. So fn must not
// change anything that the caller uses. A panic in fn becomes an error.
func Do[T any](ctx context.Context, limit time.Duration, fn func() (T, error)) (T, error) {
	var none T
	if err := ctx.Err(); err != nil {
		return none, err
	}
	ctx, cancel := context.WithTimeoutCause(ctx, limit, ErrExceeded)
	defer cancel()
	done := make(chan result[T], 1) // Buffered, so that a call left behind can end.
	go func() {
		value, err := recovered(fn)
		done <- result[T]{value, err}
	}()
	select {
	case r := <-done:
		return r.value, r.err
	case <-ctx.Done():
		return none, context.Cause(ctx)
	}
}

func recovered[T any](fn func() (T, error)) (value T, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	return fn()
}
