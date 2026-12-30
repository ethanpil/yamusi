package media

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func testCache(t *testing.T, dir string, limit int64) *cache {
	t.Helper()
	write := func(_ context.Context, args []string) error { return os.WriteFile(args[0], make([]byte, 6), 0o600) }
	c, err := newCache(dir, limit, 2, write, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.close)
	return c
}

func (c *cache) take(t *testing.T, key string) *job {
	t.Helper()
	j, err := c.acquire(key, func(out string) []string { return []string{out} })
	if err == nil {
		err = j.wait(t.Context())
	}
	if err != nil {
		t.Fatal(err)
	}
	return j
}

func (c *cache) keys() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for key := range c.jobs {
		out = append(out, key)
	}
	slices.Sort(out)
	return out
}

func TestCacheKeepsWhatWasUsedLast(t *testing.T) {
	c := testCache(t, t.TempDir(), 13)
	a := c.take(t, "a")
	c.release(a)
	c.release(c.take(t, "b"))
	if c.take(t, "a") != a {
		t.Error("it converted again")
	}
	c.release(a)
	c.release(c.take(t, "c"))
	if got := c.keys(); !slices.Equal(got, []string{"a", "c"}) {
		t.Errorf("kept %v", got)
	}
	if files, err := os.ReadDir(c.dir); err != nil || len(files) != 2 {
		t.Errorf("%d files, %v", len(files), err)
	}
}

func TestCacheSurvivesCleaning(t *testing.T) {
	c := testCache(t, filepath.Join(t.TempDir(), "transcode"), 13)
	if err := os.RemoveAll(c.dir); err != nil {
		t.Fatal(err)
	}
	c.release(c.take(t, "a"))
}

func TestCacheKeepsWhatIsInUse(t *testing.T) {
	c := testCache(t, t.TempDir(), 1)
	a, b := c.take(t, "a"), c.take(t, "b")
	if got := c.keys(); len(got) != 2 {
		t.Errorf("kept %v", got)
	}
	c.release(a)
	c.release(b)
	if got := c.keys(); len(got) != 0 {
		t.Errorf("kept %v", got)
	}
}

func TestCacheStartsEmptyAndCloses(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "7"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := testCache(t, dir, 10)
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
		t.Errorf("%d files, %v", len(files), err)
	}
	c.run = func(ctx context.Context, _ []string) error { <-ctx.Done(); return ctx.Err() }
	j, err := c.acquire("a", func(string) []string { return nil })
	if err != nil {
		t.Fatal(err)
	}
	c.close()
	if !j.ended() || j.err == nil {
		t.Error("the conversion still runs")
	}
	if _, err := c.acquire("b", func(string) []string { return nil }); err == nil {
		t.Error("a closed cache started a conversion")
	}
}

// blockingCache has one slot, and conversions that last until the test ends them.
func blockingCache(t *testing.T) (c *cache, finish chan struct{}) {
	t.Helper()
	c = testCache(t, t.TempDir(), 100)
	c.slots = make(chan struct{}, 1)
	finish = make(chan struct{})
	c.run = func(ctx context.Context, _ []string) error {
		select {
		case <-finish:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return c, finish
}

func (c *cache) start(t *testing.T, key string) *job {
	t.Helper()
	j, err := c.acquire(key, func(out string) []string { return []string{out} })
	if err != nil {
		t.Fatal(err)
	}
	return j
}

func TestLateReleaseMakesRoom(t *testing.T) {
	c, finish := blockingCache(t)
	skipped := c.start(t, "skipped")
	eventually(t, "the first conversion runs", skipped.running)
	wanted := c.start(t, "wanted")
	c.release(skipped)
	eventually(t, "the wanted conversion runs", wanted.running)
	close(finish)
	if err := wanted.wait(t.Context()); err != nil {
		t.Error(err)
	}
	c.release(wanted)
}

func TestDroppingFreesASlot(t *testing.T) {
	c, finish := blockingCache(t)
	running := c.start(t, "running")
	eventually(t, "the first conversion runs", running.running)
	// This one was given up first, but has no slot to give.
	c.release(c.start(t, "queued"))
	c.release(running)
	wanted := c.start(t, "wanted")
	eventually(t, "the wanted conversion runs", wanted.running)
	close(finish)
	eventually(t, "the others are forgotten", func() bool { return slices.Equal(c.keys(), []string{"wanted"}) })
	c.release(wanted)
}

// A conversion can fail, and its file be gone, before the first reader opens it.
func TestFollowAfterAFailure(t *testing.T) {
	c := testCache(t, t.TempDir(), 100)
	broken := errors.New("broken file")
	c.run = func(context.Context, []string) error { return broken }
	j, err := c.acquire("a", func(string) []string { return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer c.release(j)
	<-j.done
	eventually(t, "the file is gone", func() bool {
		_, err := os.Stat(j.path)
		return errors.Is(err, os.ErrNotExist)
	})
	if err := j.follow(t.Context(), io.Discard, func() {}); !errors.Is(err, broken) {
		t.Errorf("got %v", err)
	}
}
