package backup

import (
	"archive/zip"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/playlist"
	"github.com/ethanpil/yamusi/internal/store"
)

// Options are what the service needs.
type Options struct {
	Store *store.Store
	// Dir is for the copies that yamusi makes before a restore.
	Dir string
	// Version is that of yamusi. It is only noted in the file.
	Version string
	Log     *slog.Logger
	// FindSongs is that of playlist.Service.
	FindSongs func(ctx context.Context, wanted []playlist.Wanted) ([]string, error)
	// Parts are restored in this order.
	Parts []Part
	// Hold keeps others away during a restore until release, or refuses it. It may be nil.
	Hold func() (release func(), err error)
}

// Service writes and restores backups. It is safe for concurrent use.
type Service struct {
	Options
	now func() time.Time
	// restoring makes sure that there is only one restore at a time.
	restoring sync.Mutex
}

// New returns a service.
func New(o Options) *Service { return &Service{Options: o, now: time.Now} }

const (
	// maxCopies is how many copies from before a restore stay.
	maxCopies  = 5
	copyPrefix = "before-restore-"
	// draftPrefix is for files that aren't complete.
	draftPrefix = ".new-"
)

var copyName = regexp.MustCompile(`^` + copyPrefix + `[0-9-]{1,40}\.zip$`)

// File is a backup on the disk. Close deletes it.
type File struct{ *os.File }

// Close closes and deletes the file.
func (f *File) Close() error { return errors.Join(f.File.Close(), os.Remove(f.Name())) }

// Create writes a backup to a temporary file, which is open at its start. The caller must close it.
func (s *Service) Create(ctx context.Context) (_ *File, err error) {
	file, err := s.Draft()
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, file.Close())
		}
	}()
	if err := s.write(ctx, file); err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err == nil {
		_, err = file.Seek(0, io.SeekStart)
	}
	if err != nil {
		return nil, fmt.Errorf("write a backup: %w", err)
	}
	if info.Size() > MaxSize {
		return nil, errTooMuch
	}
	return file, nil
}

// Draft returns an empty temporary file, which only yamusi's user can read. The caller must close it.
func (s *Service) Draft() (*File, error) {
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return nil, fmt.Errorf("make a directory for backups: %w", err)
	}
	file, err := os.CreateTemp(s.Dir, draftPrefix+"*")
	if err != nil {
		return nil, fmt.Errorf("make a file for a backup: %w", err)
	}
	return &File{file}, nil
}

func (s *Service) write(ctx context.Context, to io.Writer) error {
	w := &writer{zip: zip.NewWriter(to), now: s.now(), left: maxContent}
	songs := &songList{store: s.Store, list: []store.BackupSong{}, places: map[string]int{}}
	about := manifest{Format: format, Version: version, Yamusi: s.Version, CreatedAt: s.now().UTC().Truncate(time.Second)}
	for _, part := range s.Parts {
		o := &out{part: part.Name(), to: w, songs: songs}
		if err := part.Export(ctx, o); err != nil {
			return fmt.Errorf("back up %s: %w", part.Name(), err)
		}
		if !o.done {
			return fmt.Errorf("back up %s: the part wrote no JSON", part.Name())
		}
		about.Parts = append(about.Parts, part.Name())
	}
	err := w.json(songsName, songs.list)
	if err == nil {
		err = w.json(manifestName, about)
	}
	if err == nil {
		err = w.zip.Close()
	}
	if err != nil {
		return fmt.Errorf("write a backup: %w", err)
	}
	return nil
}

// Restore replaces everything that a backup has with its content, or changes nothing if it returns an error. First, it
// makes a copy of how everything is now.
func (s *Service) Restore(ctx context.Context, file *os.File) (model.RestoreResult, error) {
	var result model.RestoreResult
	if !s.restoring.TryLock() {
		return result, fmt.Errorf("restore a backup: %w: another restore is running. Try again in a minute", store.ErrInvalid)
	}
	defer s.restoring.Unlock()
	if s.Hold != nil {
		release, err := s.Hold()
		if err != nil {
			return result, fmt.Errorf("restore a backup: %w", err)
		}
		defer release()
	}
	a, err := openArchive(file)
	if err != nil {
		return result, s.failed(err)
	}
	warn := &warnings{}
	parts, finish, err := s.prepare(ctx, a, warn)
	replaced := false
	defer func() {
		if !replaced {
			finish(false)
		}
	}()
	if err != nil {
		return result, s.failed(err)
	}
	saved, err := s.keepCopy(ctx)
	if err != nil {
		return result, s.failed(err)
	}
	for _, part := range parts {
		if part.Begin != nil {
			part.Begin()
		}
	}
	err = s.Store.Replace(ctx, func(tx *store.Tx) error {
		for _, part := range parts {
			if err := part.Apply(ctx, tx); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		s.deleteCopy(saved) // Everything is as it was.
		return result, s.failed(err)
	}
	replaced, result.Copy = true, saved
	finish(true)
	for _, part := range parts {
		if part.Last != nil {
			part.Last()
		}
	}
	s.deleteOldCopies(saved, filepath.Base(file.Name()))
	s.Log.Info("restored a backup", "created", a.manifest.CreatedAt, "copy", result.Copy)
	result.CreatedAt, result.Warnings = a.manifest.CreatedAt, warn.list
	if result.Warnings == nil {
		result.Warnings = []string{}
	}
	if warn.more {
		result.Warnings = append(result.Warnings, "There are more problems like these.")
	}
	return result, nil
}

// failed notes the details of a damaged backup, which people don't get to see.
func (s *Service) failed(err error) error {
	if damaged, ok := errors.AsType[*damagedError](err); ok {
		s.Log.Warn("refused a damaged backup", "detail", damaged.detail)
	}
	return fmt.Errorf("restore a backup: %w", err)
}

// prepare reads and checks all parts. finish must be called once, also after an error.
func (s *Service) prepare(ctx context.Context, a *archive, warn *warnings) (ready []Restore, finish func(ok bool), err error) {
	finish = func(ok bool) {
		for _, part := range ready {
			if part.Finish != nil {
				part.Finish(ok)
			}
		}
	}
	list, err := a.songs()
	if err != nil {
		return nil, finish, err
	}
	songs, err := s.findSongs(ctx, list)
	if err != nil {
		return nil, finish, err
	}
	known := 0
	for _, part := range s.Parts {
		if !slices.Contains(a.manifest.Parts, part.Name()) {
			continue
		}
		known++
		i := &in{archive: a, part: part.Name(), songs: songs, warn: warn.add, find: func(item Item) (model.PlayItem, error) {
			return s.findItem(ctx, item, songs)
		}}
		restore, err := part.Prepare(ctx, i)
		if err = cmp.Or(err, i.err); err != nil {
			if restore.Finish != nil {
				restore.Finish(false)
			}
			return ready, finish, fmt.Errorf("prepare %s: %w", part.Name(), err)
		}
		ready = append(ready, restore)
	}
	if known < len(a.manifest.Parts) {
		warn.add("This yamusi doesn't know everything in the backup. Update yamusi, and restore it again.")
	}
	return ready, finish, nil
}

// keepCopy saves how everything is now.
func (s *Service) keepCopy(ctx context.Context) (name string, err error) {
	file, err := s.Create(ctx)
	if err != nil {
		return "", fmt.Errorf("copy the present state: %w", err)
	}
	draft := file.Name()
	err = errors.Join(file.Sync(), file.File.Close())
	stamp := s.now().Format("20060102-150405")
	name = copyPrefix + stamp + ".zip"
	for n := 2; err == nil; n++ {
		if _, statErr := os.Lstat(filepath.Join(s.Dir, name)); errors.Is(statErr, fs.ErrNotExist) {
			break
		}
		name = fmt.Sprintf("%s%s-%d.zip", copyPrefix, stamp, n)
	}
	if err == nil {
		err = os.Rename(draft, filepath.Join(s.Dir, name))
	}
	if err != nil {
		return "", fmt.Errorf("copy the present state: %w", errors.Join(err, os.Remove(draft)))
	}
	return name, nil
}

// deleteOldCopies deletes the oldest copies, but none of keep: the one that was just made, and the one that was restored.
func (s *Service) deleteOldCopies(keep ...string) {
	copies, err := s.Copies()
	if err != nil {
		s.Log.Warn("couldn't look for old copies", "error", err)
		return
	}
	for _, old := range copies[min(len(copies), maxCopies):] {
		if !slices.Contains(keep, old.Name) {
			s.deleteCopy(old.Name)
		}
	}
}

func (s *Service) deleteCopy(name string) {
	if err := os.Remove(filepath.Join(s.Dir, name)); err != nil {
		s.Log.Warn("couldn't delete a copy", "error", err)
	}
}

// Copies lists the copies that yamusi made before restores, the latest first.
func (s *Service) Copies() ([]model.BackupCopy, error) {
	entries, err := os.ReadDir(s.Dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("list copies: %w", err)
	}
	copies := []model.BackupCopy{}
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() || !copyName.MatchString(entry.Name()) {
			continue
		}
		copies = append(copies, model.BackupCopy{Name: entry.Name(), Size: info.Size(), CreatedAt: info.ModTime().UTC()})
	}
	slices.SortFunc(copies, func(a, b model.BackupCopy) int {
		return cmp.Or(b.CreatedAt.Compare(a.CreatedAt), strings.Compare(b.Name, a.Name))
	})
	return copies, nil
}

// Copy opens a copy. The caller must close it.
func (s *Service) Copy(name string) (*os.File, error) {
	if !copyName.MatchString(name) {
		return nil, fmt.Errorf("open a copy: %w", store.ErrNotFound)
	}
	file, err := os.Open(filepath.Join(s.Dir, name))
	if errors.Is(err, fs.ErrNotExist) {
		err = store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("open a copy: %w", err)
	}
	return file, nil
}

// Tidy deletes what a crash left behind. Call it before anything else.
func (s *Service) Tidy() {
	entries, err := os.ReadDir(s.Dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		s.Log.Warn("couldn't look for unfinished backups", "error", err)
	}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), draftPrefix) {
			continue
		}
		if err := os.Remove(filepath.Join(s.Dir, entry.Name())); err != nil {
			s.Log.Warn("couldn't delete an unfinished backup", "error", err)
		}
	}
}
