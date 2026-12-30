package schedule

import (
	"context"
	"errors"
	"testing"
	"time"
)

// What is due during a receiver test starts afterward.
func TestPause(t *testing.T) {
	l := newLab(t, "Europe/Berlin", "2026-03-02 06:00")
	l.add("Breakfast", nil)
	l.lookAt("2026-03-02 06:00")
	resume, err := l.Pause(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	l.change(func() { l.at = l.clock("2026-03-02 07:05") })
	looked := make(chan struct{})
	go func() {
		defer close(looked)
		l.tick(t.Context())
	}()
	select {
	case <-looked:
		t.Fatal("the clock goes on")
	case <-time.After(50 * time.Millisecond):
	}
	l.wantRuns(0)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if _, err := l.Pause(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a second pause: %v", err)
	}
	resume()
	resume()
	<-looked
	l.jobs.Wait()
	l.wantRuns(1)
}

// A start that has begun may finish.
func TestPauseWaits(t *testing.T) {
	l := newLab(t, "Europe/Berlin", "2026-03-02 06:00")
	o := &occupation{}
	l.Service.mu.Lock()
	l.occupied[o] = struct{}{}
	l.Service.mu.Unlock()
	time.AfterFunc(60*time.Millisecond, func() {
		l.Service.mu.Lock()
		defer l.Service.mu.Unlock()
		delete(l.occupied, o)
	})
	began := time.Now()
	resume, err := l.Pause(t.Context())
	if err != nil || time.Since(began) < 50*time.Millisecond {
		t.Fatalf("after %v: %v", time.Since(began), err)
	}
	resume()
}
