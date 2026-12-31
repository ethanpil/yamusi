// Package library keeps the library in step with the music folders. It scans them on a schedule and
// on request, watches local ones for changes, and manages the list of folders.
//
// Music folders are read-only: nothing here writes to them. Tags are read by the tags package, and
// artwork comes from the artwork package.
package library

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"path"
	"slices"
	"sync"
	"time"

	"github.com/ethanpil/yamusi/internal/library/tags"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/store"
)

const (
	// tick is how often the schedule and the music folders are checked. The schedule compares
	// clock times each time, so it copes with changed settings, a changed clock, and a computer
	// that slept.
	tick = time.Minute
	// quiet is how long a folder must be left alone before its changes are read, so that a file
	// that is being copied is read once, when it is complete.
	quiet = 3 * time.Second
	// maxQuiet limits that wait, or a long copy would hide its first songs until the end.
	maxQuiet = time.Minute
	// changedEvery limits how often clients are told to load the library again during a scan.
	changedEvery = 5 * time.Second
)

// Reasons why a scan ends early.
var (
	errStopped     = errors.New("stopped by request")
	errInterrupted = errors.New("interrupted by a change to the music folders")
	errClosed      = errors.New("the library is shutting down")
)

// scanState is what must survive a restart.
type scanState struct {
	// LastScan is when the whole library was last checked.
	LastScan time.Time
	// Seeded is true once the folders of the configuration were added.
	Seeded bool
	// Imported lists the music folders whose first scan is complete.
	Imported []string
	// Removing lists the music folders whose removal has begun.
	Removing []string
}

var scanSetting = store.Setting[scanState]{Key: "library.scan"}

// Options are what the service needs. Store, DataDir, and Reader are required.
type Options struct {
	Store *store.Store
	// DataDir is yamusi's own directory, which can't be a music folder.
	DataDir string
	Reader  *tags.Reader
	Log     *slog.Logger
	// MusicDirs are added as music folders on the first start. They might not exist yet.
	MusicDirs []string
	// OnProgress is called while a scan runs, and when it ends. It must be quick.
	OnProgress func(model.ScanProgress)
	// OnChanged is called after songs or pictures changed. It must be quick.
	OnChanged func()
	// OnPictures is called before OnChanged if pictures may have changed: image files, or those
	// inside songs. It must be quick.
	OnPictures func()
	// Now replaces time.Now in tests.
	Now func() time.Time
}

// Service scans the music folders and manages their list. It is safe for concurrent use.
//
// Everything that changes tracks happens in Run, one thing at a time. So there is only ever one
// scan, and a folder can't be scanned while it is being removed.
type Service struct {
	store      *store.Store
	log        *slog.Logger
	dataDir    string
	onProgress func(model.ScanProgress)
	onChanged  func()
	onPictures func()
	now        func() time.Time
	// listDir reads a directory. Tests replace it, to fail like a broken share.
	listDir func(path string) ([]item, error)
	// readTags reads a song. Tests replace it for the same reason.
	readTags func(ctx context.Context, path string) (tags.Info, error)
	// busy reports whether an earlier try to read a file still runs.
	busy  func(path string, size int64, modTime time.Time) bool
	watch *watcher

	tick            time.Duration
	quiet, maxQuiet time.Duration

	wake chan struct{}

	mu       sync.Mutex
	closed   bool
	jobs     []job
	pending  request
	current  *request // The scan that runs now.
	stop     context.CancelCauseFunc
	progress model.ScanProgress
	// away explains which music folders can't be read. It is the only record of the reason.
	away map[string]awayFolder
	// checking are the folders that checkFolders waits for.
	checking map[string]bool

	// Only Run uses the fields below.
	// tried is when the last complete scan began, whether it worked or not.
	tried time.Time
	// rejects are the files that can't be read, by music folder and path.
	rejects     map[string]map[string]reject
	lastChanged time.Time
	// removalFailed is true if the last try to finish a removal failed, which is logged once.
	removalFailed bool
	// retagged is true if the current scan read songs that the library knew. Their pictures may be
	// new, which clients are told once at the end, because they then load all pictures again.
	retagged bool
}

// job is a change to the music folders that must not run during a scan.
type job struct {
	run  func(ctx context.Context) error
	done chan error
}

// New returns a service, after adding the configured music folders if this is the first start.
func New(ctx context.Context, opts Options) (*Service, error) {
	s := &Service{
		store: opts.Store, log: opts.Log, dataDir: opts.DataDir,
		onProgress: opts.OnProgress, onChanged: opts.OnChanged, onPictures: opts.OnPictures, now: opts.Now,
		listDir: listDir, readTags: opts.Reader.Read, busy: opts.Reader.Busy,
		tick: tick, quiet: quiet, maxQuiet: maxQuiet,
		wake:     make(chan struct{}, 1),
		away:     map[string]awayFolder{},
		checking: map[string]bool{},
		rejects:  map[string]map[string]reject{},
	}
	if s.log == nil {
		s.log = slog.Default()
	}
	if s.onProgress == nil {
		s.onProgress = func(model.ScanProgress) {}
	}
	if s.onChanged == nil {
		s.onChanged = func() {}
	}
	if s.onPictures == nil {
		s.onPictures = func() {}
	}
	if s.now == nil {
		s.now = time.Now
	}
	if err := s.seed(ctx, opts.MusicDirs); err != nil {
		return nil, fmt.Errorf("add the configured music folders: %w", err)
	}
	return s, nil
}

// Run scans, watches, and changes the music folders until ctx ends.
func (s *Service) Run(ctx context.Context) {
	var background sync.WaitGroup
	defer background.Wait()
	defer s.close()

	s.finishRemovals(ctx)
	s.watch = newWatcher(s.log, s.quiet, s.maxQuiet, s.request, func() {
		s.onPictures()
		s.onChanged()
	})
	background.Go(func() { s.watch.run(ctx) })
	s.scanWatchable(ctx)

	ticks := time.NewTicker(s.tick)
	defer ticks.Stop()
	s.checkSchedule(ctx)
	for ctx.Err() == nil {
		if s.runNext(ctx) {
			continue
		}
		select {
		case <-ctx.Done():
		case <-s.wake:
		case <-ticks.C:
			s.finishRemovals(ctx)
			s.checkSchedule(ctx)
			s.checkFolders(ctx)
		}
	}
}

// runNext does the next thing that waits, and reports false if there is none. Changes to the
// folders go before scans, because people wait for them.
func (s *Service) runNext(ctx context.Context) bool {
	s.mu.Lock()
	if len(s.jobs) > 0 {
		next := s.jobs[0]
		s.jobs = s.jobs[1:]
		s.mu.Unlock()
		next.done <- next.run(ctx)
		return true
	}
	if s.pending.empty() {
		s.mu.Unlock()
		return false
	}
	req := s.pending
	s.pending = request{}
	s.current = &req
	scanCtx, stop := context.WithCancelCause(ctx)
	s.stop = stop
	s.mu.Unlock()

	err := s.scan(scanCtx, req)
	stop(nil)
	s.mu.Lock()
	s.current, s.stop = nil, nil
	if errors.Is(err, errInterrupted) {
		s.pending.add(req)
	}
	s.mu.Unlock()
	return true
}

// close refuses further changes, whose callers would wait forever.
func (s *Service) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	for _, j := range s.jobs {
		j.done <- errClosed
	}
	s.jobs = nil
}

// between runs fn in Run between two scans. It interrupts a scan, which starts again afterward and
// soon gets back to where it was. fn runs to its end even if ctx ends first.
func (s *Service) between(ctx context.Context, fn func(ctx context.Context) error) error {
	j := job{fn, make(chan error, 1)}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return errClosed
	}
	s.jobs = append(s.jobs, j)
	if s.stop != nil {
		s.stop(errInterrupted)
	}
	s.mu.Unlock()
	signal(s.wake)
	select {
	case err := <-j.done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Scan checks the whole library soon. If that is already happening, it changes nothing.
func (s *Service) Scan() {
	s.mu.Lock()
	joined := s.current != nil && s.current.everything
	s.mu.Unlock()
	if !joined {
		s.request(request{everything: true})
	}
}

// StopScan ends the scan that runs now and forgets those that wait. What was found is kept.
func (s *Service) StopScan() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pending = request{}
	if s.stop != nil {
		s.stop(errStopped)
	}
}

// Progress returns how the current scan is going, or how the last one went.
func (s *Service) Progress() model.ScanProgress {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.progress
}

// request adds to what the next scan checks.
func (s *Service) request(r request) {
	s.mu.Lock()
	s.pending.add(r)
	s.mu.Unlock()
	signal(s.wake)
}

// changed tells clients about new data, but not too often. The end of a scan always counts.
func (s *Service) changed(final bool) {
	if now := s.now(); final || now.Sub(s.lastChanged) >= changedEvery {
		s.lastChanged = now
		s.onChanged()
	}
}

func signal(ch chan<- struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

// request says what to check. Requests that come during a scan are merged into one.
type request struct {
	everything bool
	// retry also reads the songs again that couldn't be read, wherever they are.
	retry   bool
	folders map[string]folderRequest
}

// folderRequest is what to check in one music folder.
type folderRequest struct {
	whole bool
	// retry reads songs that couldn't be read, also if they haven't changed.
	retry bool
	// directories are checked without their subdirectories, except for the named ones, which are
	// new.
	directories map[string]map[string]bool
	// asked are the directories to check without those that are only there for songs to try again.
	asked map[string]map[string]bool
}

func wholeFolder(id string) request {
	return request{folders: map[string]folderRequest{id: {whole: true}}}
}

func (r *request) empty() bool { return !r.everything && !r.retry && len(r.folders) == 0 }

// add merges another request, which it doesn't change.
func (r *request) add(other request) {
	r.retry = r.retry || other.retry
	if r.everything = r.everything || other.everything; r.everything {
		r.folders = nil
		return
	}
	if r.folders == nil {
		r.folders = map[string]folderRequest{}
	}
	for id, add := range other.folders {
		have := r.folders[id]
		if have.whole = have.whole || add.whole; have.whole {
			have.directories = nil
		} else {
			have.addDirectories(add.directories)
		}
		r.folders[id] = have
	}
}

func (f *folderRequest) addDirectories(more map[string]map[string]bool) {
	if f.directories == nil {
		f.directories = map[string]map[string]bool{}
	}
	for dir, children := range more {
		if f.directories[dir] == nil {
			f.directories[dir] = map[string]bool{}
		}
		maps.Copy(f.directories[dir], children)
	}
}

// starts returns the directories to check, by path, with the names of their subdirectories to walk.
func (f *folderRequest) starts() map[string]map[string]bool {
	if f.whole {
		return map[string]map[string]bool{"": nil}
	}
	return f.directories
}

// again returns the request with the directories of songs that couldn't be read, to try them again. It has the
// top of the music folder, too, because only that shows that a share is disconnected (emptied).
func (f folderRequest) again(unreadable []string) folderRequest {
	f.retry = true
	if f.whole {
		return f
	}
	all := folderRequest{retry: true, asked: f.directories}
	all.addDirectories(f.directories) // A copy, because the request may be needed again.
	all.addDirectories(map[string]map[string]bool{"": nil})
	for _, song := range unreadable {
		all.addDirectories(map[string]map[string]bool{directoryOf(song): nil})
	}
	return all
}

// covers reports whether a song is in what was asked for. A retry also sees songs beside those that it is about, and
// must leave them alone: it can't tell a song that moved from a new or deleted one.
func (f *folderRequest) covers(song string) bool {
	if f.whole || !f.retry {
		return true
	}
	dir := directoryOf(song)
	if _, ok := f.asked[dir]; ok {
		return true
	}
	for dir != "" {
		parent := directoryOf(dir)
		if f.asked[parent][path.Base(dir)] {
			return true
		}
		dir = parent
	}
	return false
}

// folder returns what to check in a music folder, and whether there is anything.
func (r *request) folder(id string) (folderRequest, bool) {
	if r.everything {
		return folderRequest{whole: true}, true
	}
	f, ok := r.folders[id]
	return f, ok
}

// visible reports whether people should see the progress. Small updates are over too quickly.
func (r *request) visible() bool {
	return r.everything || r.retry || slices.ContainsFunc(slices.Collect(maps.Values(r.folders)),
		func(f folderRequest) bool { return f.whole })
}
