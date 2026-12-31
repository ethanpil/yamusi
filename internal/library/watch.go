package library

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/ethanpil/yamusi/internal/library/deadline"
)

// pictures are the files that can be artwork.
var pictures = map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".webp": true}

// watcher notices changes in music folders on local disks. The scan adds each directory before it
// reads it, so nothing is missed in between. Shares aren't watched, because the system doesn't
// report changes that other computers make.
//
// Everything works without it, only later, so problems are logged and nothing else.
type watcher struct {
	log             *slog.Logger
	quiet, maxQuiet time.Duration
	// request asks for a scan, and pictured says that artwork changed.
	request  func(request)
	pictured func()
	notify   *fsnotify.Watcher // nil if the system refused.

	mu sync.Mutex
	// roots are the music folders' IDs by path.
	roots map[string]string
	// known is what was at a music folder's path when its watches were set up.
	known map[string]fs.FileInfo
	// listed are the music folders that fsnotify lists. It leaves out a second path to a directory
	// that it already watches, such as another bind mount of it.
	listed map[string]bool
	// remote are directories on network file systems. Nothing below them is watched.
	remote map[string]bool
	// watched are the directories with a watch. Some may be deleted since.
	watched map[string]bool
	// full is set once the system allows no more watches, until the next scan of a whole folder.
	full bool

	// Only run uses these.
	dirty       request
	artwork     bool
	firstChange time.Time
}

func newWatcher(log *slog.Logger, quiet, maxQuiet time.Duration, request func(request), pictured func()) *watcher {
	w := &watcher{
		log: log, quiet: quiet, maxQuiet: maxQuiet, request: request, pictured: pictured,
		roots: map[string]string{}, known: map[string]fs.FileInfo{}, listed: map[string]bool{},
		remote: map[string]bool{}, watched: map[string]bool{},
	}
	notify, err := fsnotify.NewWatcher()
	if err != nil {
		log.Warn("can't watch the music folders for changes, so only scans will find them"+limitHint(err), "error", err)
		return w
	}
	w.notify = notify
	return w
}

// limitHint says how to raise the limit that an error is about, if that is the problem.
func limitHint(err error) string {
	if runtime.GOOS != "linux" {
		return ""
	}
	switch {
	case errors.Is(err, syscall.ENOSPC):
		return ". To raise the limit, run: sysctl fs.inotify.max_user_watches=524288"
	case errors.Is(err, syscall.EMFILE):
		return ". To raise the limit, run: sysctl fs.inotify.max_user_instances=512"
	}
	return ""
}

// canWatch reports whether changes in a music folder can be noticed. It also does so if the folder
// can't be reached now, because the disk may only be connected later.
func (w *watcher) canWatch(ctx context.Context, root string) bool {
	if w.notify == nil {
		return false
	}
	remote, err := deadline.Do(ctx, rootLimit, func() (bool, error) { return isRemote(root) })
	return err != nil || !remote
}

// follow tells which music folder is at a path.
func (w *watcher) follow(id, root string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.roots[root] = id
	maps.DeleteFunc(w.remote, func(dir string, _ bool) bool { return within(root, dir) })
}

// unfollow stops watching a music folder.
func (w *watcher) unfollow(root string) {
	w.mu.Lock()
	delete(w.roots, root)
	delete(w.known, root)
	delete(w.listed, root)
	w.mu.Unlock()
	w.drop(root)
}

// renew prepares for a scan of a whole music folder, which sets up its watches. now is what is at
// its path. If that isn't what was watched, the watches there are of no use anymore.
func (w *watcher) renew(root string, now fs.FileInfo) {
	if w.lost(root, now) {
		w.drop(root)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.known[root] = now
	w.full = false // Someone may have raised the limit, or removed a music folder.
}

// lost reports whether a music folder that was watched no longer is. The system drops the watches of
// a disk that is unmounted, and fsnotify doesn't tell. A disk that is mounted over a watched
// directory only hides it. Folders without watches never count, so shares don't: some look like
// another directory each time they are connected.
func (w *watcher) lost(root string, now fs.FileInfo) bool {
	w.mu.Lock()
	then, watched, listed := w.known[root], w.watched[root], w.listed[root]
	w.mu.Unlock()
	return watched && then != nil && (!os.SameFile(then, now) || listed && !slices.Contains(w.notify.WatchList(), root))
}

// watches reports whether a music folder was watched after its last scan.
func (w *watcher) watches(root string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.watched[root]
}

// drop removes the watches of a directory and everything below it.
func (w *watcher) drop(dir string) {
	if w.notify == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.watched[dir] {
		return // The scan adds a directory before those inside it.
	}
	// Moving many directories calls this for each of them, so it compares text, which is far quicker
	// than within. Both paths are clean.
	below := strings.TrimSuffix(dir, string(filepath.Separator)) + string(filepath.Separator)
	for watched := range w.watched {
		if watched == dir || strings.HasPrefix(watched, below) {
			_ = w.notify.Remove(watched) // It only fails if the watch is already gone.
			delete(w.watched, watched)
		}
	}
}

// add watches one directory, if it is on a local disk. The scan calls it for every directory. It can
// hang if the directory is on a share whose server is gone.
func (w *watcher) add(dir string) {
	if w.notify == nil || !w.wants(dir) {
		return
	}
	if remote, err := isRemote(dir); err != nil || remote {
		w.mu.Lock()
		w.remote[dir] = true
		w.mu.Unlock()
		return
	}
	err := w.notify.Add(dir)
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.roots[dir] != "" {
		w.listed[dir] = err == nil && slices.Contains(w.notify.WatchList(), dir)
	}
	if err == nil {
		w.watched[dir] = true
		if len(w.watched) < maxWatches {
			return
		}
		err = errors.New("too many directories for this system")
	}
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrPermission) {
		return // The scan deals with it.
	}
	if !w.full {
		w.full = true
		w.log.Warn("can't watch more directories, so only scans will find changes in the others"+limitHint(err),
			"watched", len(w.watched), "error", err)
	}
}

func (w *watcher) wants(dir string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.full {
		return false
	}
	// Walking up is quicker than comparing with every remote directory.
	for parent := dir; ; parent = filepath.Dir(parent) {
		if w.remote[parent] {
			return false
		}
		if parent == filepath.Dir(parent) {
			return true
		}
	}
}

// run collects changes until ctx ends.
func (w *watcher) run(ctx context.Context) {
	if w.notify == nil {
		return
	}
	defer w.notify.Close()
	overflow := make(chan struct{}, 1)
	// On its own, because fsnotify can hold its lock while it reports an error, and handling an
	// event can need that lock.
	go w.receiveErrors(overflow)
	timer := time.NewTimer(w.quiet)
	timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case event, ok := <-w.notify.Events:
			if !ok {
				return
			}
			if w.handle(event) {
				timer.Reset(w.wait())
			}
		case <-overflow:
			w.dirty.add(w.everything())
			timer.Reset(w.wait())
		case <-timer.C:
			w.flush()
		}
	}
}

// receiveErrors runs until the watcher is closed. An overflow means that changes were lost.
func (w *watcher) receiveErrors(overflow chan<- struct{}) {
	for err := range w.notify.Errors {
		if errors.Is(err, fsnotify.ErrEventOverflow) {
			signal(overflow)
		} else {
			w.log.Warn("trouble watching the music folders", "error", err)
		}
	}
}

// wait returns how long to wait for further changes.
func (w *watcher) wait() time.Duration {
	if w.firstChange.IsZero() {
		w.firstChange = time.Now()
	}
	return max(0, min(w.quiet, w.maxQuiet-time.Since(w.firstChange)))
}

func (w *watcher) flush() {
	if !w.dirty.empty() {
		w.request(w.dirty)
	}
	if w.artwork {
		w.pictured()
	}
	w.dirty, w.artwork, w.firstChange = request{}, false, time.Time{}
}

// everything is a request for all watched folders, for when the system lost track.
func (w *watcher) everything() request {
	w.mu.Lock()
	defer w.mu.Unlock()
	var all request
	for _, id := range w.roots {
		all.add(wholeFolder(id))
	}
	return all
}

// handle notes what a change makes necessary. It reports false if the change doesn't matter.
func (w *watcher) handle(event fsnotify.Event) bool {
	root, id := w.rootOf(event.Name)
	if id == "" || event.Op == fsnotify.Chmod {
		return false
	}
	rel, err := filepath.Rel(root, event.Name)
	if err != nil {
		return false
	}
	if rel == "." {
		// The music folder itself was moved or deleted. The scan finds out.
		w.dirty.add(wholeFolder(id))
		return true
	}
	rel = filepath.ToSlash(rel)
	name := path.Base(rel)
	if ignored(name) {
		return false
	}
	if event.Has(fsnotify.Rename) {
		// It may have been a directory, whatever its name. The watches below still have the old names,
		// and would report changes at places that no longer exist.
		w.drop(event.Name)
	}
	if pictures[strings.ToLower(path.Ext(name))] {
		w.artwork = true
		return true
	}
	children := map[string]bool{}
	if event.Has(fsnotify.Create) {
		if info, err := os.Stat(event.Name); err == nil && info.IsDir() {
			children[name] = true
		}
	}
	left := event.Has(fsnotify.Remove) || event.Has(fsnotify.Rename)
	if !isAudio(name) && !left && len(children) == 0 {
		return false
	}
	dir := path.Dir(rel)
	if dir == "." {
		dir = ""
	}
	w.dirty.add(request{folders: map[string]folderRequest{id: {directories: map[string]map[string]bool{dir: children}}}})
	return true
}

func (w *watcher) rootOf(name string) (root, id string) {
	if name == "" {
		return "", ""
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for root, id := range w.roots {
		if within(root, name) {
			return root, id
		}
	}
	return "", ""
}
