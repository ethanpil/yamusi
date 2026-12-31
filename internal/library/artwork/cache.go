package artwork

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// touchAge is how old a file's date gets before its use is noted. Writing it every time would
	// keep a disk awake.
	touchAge = 24 * time.Hour
	// missAge is how long an album that isn't in the online archive isn't looked up again.
	missAge = 30 * 24 * time.Hour
	// tempAge is when a temporary file is surely left over from a crash.
	tempAge = time.Hour
)

const (
	missSuffix = ".none"
	tempPrefix = "tmp-"
)

// cache keeps finished pictures as files, and deletes those not used for the longest time when
// there are too many bytes.
type cache struct {
	dir string
	max int64
	log *slog.Logger

	mu sync.Mutex
	// total is the size of all files, or negative while it isn't known.
	total int64
}

func newCache(dir string, limit int64, log *slog.Logger) *cache {
	return &cache{dir: dir, max: limit, log: log, total: -1}
}

func (c *cache) path(key, suffix string) string {
	return filepath.Join(c.dir, key[:2], key+suffix) // Directories with many files are slow to list.
}

func sizeSuffix(size int) string { return "-" + strconv.Itoa(size) + ".jpg" }

func (c *cache) get(key string, size int) ([]byte, bool) {
	data, err := os.ReadFile(c.path(key, sizeSuffix(size)))
	return data, err == nil && c.use(key, size)
}

// use reports whether a picture is there, and notes that it was used. Call it also for a picture that others are made
// from. Otherwise, it looks unused as long as they are there.
func (c *cache) use(key string, size int) bool {
	path := c.path(key, sizeSuffix(size))
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	if time.Since(info.ModTime()) > touchAge {
		now := time.Now()
		_ = os.Chtimes(path, now, now) // Failing only means that the file may be deleted sooner.
	}
	return true
}

func (c *cache) put(key string, size int, data []byte) error {
	return c.write(c.path(key, sizeSuffix(size)), data)
}

// missed reports whether a lookup found nothing not long ago.
func (c *cache) missed(key string) bool {
	info, err := os.Stat(c.path(key, missSuffix))
	return err == nil && time.Since(info.ModTime()) < missAge
}

func (c *cache) putMiss(key string) error { return c.write(c.path(key, missSuffix), nil) }

// write replaces a file in one step, so that nobody reads half of it.
func (c *cache) write(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(path), tempPrefix)
	if err != nil {
		return err
	}
	_, err = temp.Write(data)
	if err = errors.Join(err, temp.Close()); err == nil {
		err = os.Rename(temp.Name(), path)
	}
	if err != nil {
		return errors.Join(err, os.Remove(temp.Name()))
	}
	return c.grow(int64(len(data)))
}

// grow counts new bytes and makes room if necessary.
func (c *cache) grow(n int64) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.total >= 0 {
		if c.total += n; c.total <= c.max {
			return nil
		}
	}
	if err := c.tidy(); err != nil {
		return fmt.Errorf("make room in the cache: %w", err)
	}
	return nil
}

type cachedFile struct {
	path string
	size int64
	used time.Time
}

// tidy counts the files, and deletes the oldest ones if they are too big together. It leaves some
// room, so that it doesn't run again at once.
func (c *cache) tidy() error {
	files, total, err := c.list()
	if err != nil {
		return err
	}
	if total > c.max {
		slices.SortFunc(files, func(a, b cachedFile) int { return a.used.Compare(b.used) })
		for _, file := range files {
			if total <= c.max/10*9 {
				break
			}
			if err := os.Remove(file.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			total -= file.size
		}
		c.log.Debug("deleted old pictures from the cache", "bytes", total)
	}
	c.total = total
	return nil
}

// list returns the cached files, and deletes useless ones on the way.
func (c *cache) list() (files []cachedFile, total int64, err error) {
	err = filepath.WalkDir(c.dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		info, err := entry.Info()
		if errors.Is(err, fs.ErrNotExist) {
			return nil // Another picture just replaced it.
		}
		if err != nil {
			return err
		}
		age := time.Since(info.ModTime())
		if strings.HasPrefix(entry.Name(), tempPrefix) && age > tempAge || strings.HasSuffix(path, missSuffix) && age > missAge {
			return os.Remove(path)
		}
		files = append(files, cachedFile{path, info.Size(), info.ModTime()})
		total += info.Size()
		return nil
	})
	return files, total, err
}
