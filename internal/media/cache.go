package media

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

// cache holds converted songs as files. A receiver gets a song while FFmpeg still writes it, and can
// come back for any part of it later, even after a lost connection.
//
// Files live only as long as the process: nothing records what they hold, and converting again takes
// seconds.
type cache struct {
	dir   string
	limit int64
	run   func(ctx context.Context, args []string) error
	log   *slog.Logger
	// slots limits how many conversions run at the same time.
	slots chan struct{}

	ctx    context.Context
	cancel context.CancelFunc
	work   sync.WaitGroup

	mu     sync.Mutex
	closed bool
	jobs   map[string]*job
	// files numbers the files, so that a new attempt never writes to the file of an old one.
	files int
}

// job is one conversion and the file it makes. The cache's lock guards readers, lastUsed, and size.
type job struct {
	path   string
	cancel context.CancelFunc
	// begun is closed when the conversion got a slot.
	begun chan struct{}
	// done is closed when the conversion ended. err may be read after that.
	done chan struct{}
	err  error

	readers  int
	lastUsed time.Time
	size     int64
}

// errDropped ends a conversion that nobody waits for, to make room for another.
var errDropped = errors.New("the conversion was dropped")

func newCache(dir string, limit int64, slots int, run func(context.Context, []string) error, log *slog.Logger) (*cache, error) {
	// What an earlier run left is useless, and may be large.
	if err := os.RemoveAll(dir); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	c := &cache{dir: dir, limit: limit, run: run, log: log, slots: make(chan struct{}, slots), jobs: map[string]*job{}}
	c.ctx, c.cancel = context.WithCancel(context.Background())
	return c, nil
}

// close stops the conversions and waits for them.
func (c *cache) close() {
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
	c.cancel()
	c.work.Wait()
}

// acquire returns the job for a key, and starts one if there is none. args gets the path of the file
// to write. The caller must release the job.
func (c *cache) acquire(key string, args func(out string) []string) (*job, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, context.Canceled
	}
	if j, ok := c.jobs[key]; ok {
		j.readers++
		return j, nil
	}
	c.files++
	j := &job{path: filepath.Join(c.dir, strconv.Itoa(c.files)), begun: make(chan struct{}), done: make(chan struct{}), readers: 1}
	// Somebody may have cleared the cache by hand.
	if err := os.MkdirAll(c.dir, 0o750); err != nil {
		return nil, fmt.Errorf("create the folder for converted songs: %w", err)
	}
	// Readers open the file before FFmpeg starts.
	file, err := os.OpenFile(j.path, os.O_CREATE|os.O_WRONLY, 0o600)
	if err == nil {
		err = file.Close()
	}
	if err != nil {
		return nil, fmt.Errorf("create a file for a converted song: %w", err)
	}
	ctx, cancel := context.WithCancel(c.ctx)
	j.cancel = cancel
	c.jobs[key] = j
	c.work.Go(func() {
		defer cancel()
		c.finish(key, j, c.convert(ctx, key, j, args(j.path)))
	})
	return j, nil
}

func (c *cache) release(j *job) {
	c.mu.Lock()
	defer c.mu.Unlock()
	j.readers--
	j.lastUsed = time.Now()
	// Receivers often ask for the next song before they let go of the last one.
	if j.idle() && c.someoneWaits() {
		c.dropIdle()
	}
	c.evict()
}

func (c *cache) convert(ctx context.Context, key string, j *job, args []string) error {
	if err := c.takeSlot(ctx, key, j); err != nil {
		return err
	}
	defer func() { <-c.slots }()
	started := time.Now()
	err := c.run(ctx, args)
	c.log.Debug("converted a song", "duration", time.Since(started), "error", err)
	return err
}

// takeSlot waits until the conversion may run. The one that people wait for goes first: skipping
// through a queue must not leave the song they stopped at behind all the others.
func (c *cache) takeSlot(ctx context.Context, key string, j *job) error {
	select {
	case c.slots <- struct{}{}:
	default:
		c.mu.Lock()
		c.dropIdle()
		c.mu.Unlock()
		select {
		case c.slots <- struct{}{}:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if j.readers == 0 {
		<-c.slots
		// Someone who asks for it from now on starts it anew.
		delete(c.jobs, key)
		return errDropped
	}
	close(j.begun)
	return nil
}

// dropIdle cancels the running conversion that has been without a reader for longest. The lock is
// held.
func (c *cache) dropIdle() {
	var (
		oldest    *job
		oldestKey string
	)
	for key, j := range c.jobs {
		if j.idle() && (oldest == nil || j.lastUsed.Before(oldest.lastUsed)) {
			oldest, oldestKey = j, key
		}
	}
	if oldest != nil {
		// Someone who asks for it from now on starts it anew.
		delete(c.jobs, oldestKey)
		oldest.cancel()
	}
}

// someoneWaits reports whether a conversion with a reader has no slot yet. The lock is held.
func (c *cache) someoneWaits() bool {
	for _, j := range c.jobs {
		if j.readers > 0 && !isClosed(j.begun) && !j.ended() {
			return true
		}
	}
	return false
}

// finish records the result. A failed job is forgotten, so that the next request tries again.
func (c *cache) finish(key string, j *job, err error) {
	if err == nil {
		var info os.FileInfo
		if info, err = os.Stat(j.path); err == nil {
			j.size = info.Size() // Nobody reads it before done is closed.
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	j.err = err
	close(j.done)
	if err == nil {
		c.evict()
		return
	}
	if c.jobs[key] == j {
		delete(c.jobs, key)
	}
	c.remove(j)
}

// evict deletes the files that have been unused for longest until the rest fits. The lock is held.
func (c *cache) evict() {
	var total int64
	for _, j := range c.jobs {
		if j.ended() {
			total += j.size
		}
	}
	for total > c.limit {
		var (
			oldest    *job
			oldestKey string
		)
		for key, j := range c.jobs {
			if j.readers == 0 && j.ended() && (oldest == nil || j.lastUsed.Before(oldest.lastUsed)) {
				oldest, oldestKey = j, key
			}
		}
		if oldest == nil {
			return
		}
		delete(c.jobs, oldestKey)
		c.remove(oldest)
		total -= oldest.size
	}
}

func (c *cache) remove(j *job) {
	// On Windows, a file that is still being read can't be deleted. The next start does it.
	if err := os.Remove(j.path); err != nil {
		c.log.Debug("can't delete a converted song", "error", err)
	}
}

func (j *job) ended() bool { return isClosed(j.done) }

// running reports whether the conversion has a slot.
func (j *job) running() bool { return isClosed(j.begun) && !j.ended() }

// idle reports whether the conversion runs for nobody. The cache's lock is held.
func (j *job) idle() bool { return j.readers == 0 && j.running() }

func isClosed(c <-chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}

// wait returns when the file is complete.
func (j *job) wait(ctx context.Context) error {
	select {
	case <-j.done:
		return j.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

const (
	// growInterval is how often to look whether FFmpeg wrote more.
	growInterval = 50 * time.Millisecond
	// growTimeout ends a conversion that writes nothing, such as one that reads from a share that
	// went away.
	growTimeout = time.Minute
	copySize    = 64 << 10
)

// follow copies the file to w while it grows, until it is complete.
func (j *job) follow(ctx context.Context, w io.Writer, flush func()) error {
	file, err := os.Open(j.path)
	if err != nil {
		if j.ended() && j.err != nil { // Then the file is gone.
			return j.err
		}
		return err
	}
	defer func() { _ = file.Close() }() // It was only read.
	buffer := make([]byte, copySize)
	lastData := time.Now()
	for {
		// Asked before reading: what is written after the last read is then never missed.
		ended := j.ended()
		n, err := file.Read(buffer)
		if n > 0 {
			if _, err := w.Write(buffer[:n]); err != nil {
				return errReceiverGone
			}
			flush()
			lastData = time.Now()
			continue
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		if ended {
			return j.err
		}
		if !j.running() {
			lastData = time.Now() // Waiting for a slot can take long, and isn't a failure.
		}
		if time.Since(lastData) > growTimeout {
			j.cancel()
			return errors.New("the conversion stopped making progress")
		}
		if err := j.waitForMore(ctx); err != nil {
			return err
		}
	}
}

func (j *job) waitForMore(ctx context.Context) error {
	select {
	case <-j.done:
		return nil
	case <-time.After(growInterval):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
