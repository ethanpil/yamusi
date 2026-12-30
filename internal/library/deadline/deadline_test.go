package deadline

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestDo(t *testing.T) {
	ctx := context.Background()
	if v, err := Do(ctx, time.Minute, func() (int, error) { return 7, nil }); v != 7 || err != nil {
		t.Errorf("got %d, %v", v, err)
	}
	release := make(chan struct{})
	defer close(release)
	hang := func() (int, error) { <-release; return 7, nil }
	if v, err := Do(ctx, time.Millisecond, hang); v != 0 || !errors.Is(err, ErrExceeded) {
		t.Errorf("a hanging call gave %d, %v", v, err)
	}
	canceled, cancel := context.WithCancel(ctx)
	time.AfterFunc(time.Millisecond, cancel)
	if _, err := Do(canceled, time.Minute, hang); !errors.Is(err, context.Canceled) {
		t.Errorf("a canceled call gave %v", err)
	}
	if _, err := Do(ctx, time.Minute, func() (int, error) { panic("boom") }); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Errorf("a panic gave %v", err)
	}
}
