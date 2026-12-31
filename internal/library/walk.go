package library

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/ethanpil/yamusi/internal/library/deadline"
)

const (
	// listLimit is how long one directory may take. Slow shares need a while for a big one.
	listLimit = 2 * time.Minute
	// maxLinks limits links inside linked directories, which can lead anywhere.
	maxLinks = 4
)

// extensions are the files that count as songs.
var extensions = map[string]bool{
	".flac": true, ".mp3": true, ".m4a": true, ".m4b": true, ".aac": true, ".alac": true,
	".wav": true, ".aiff": true, ".aif": true, ".wma": true, ".ogg": true, ".oga": true,
	".opus": true, ".dsf": true, ".dff": true, ".ape": true, ".wv": true,
}

// junk are directories that storage systems keep for themselves, in lower case.
var junk = map[string]bool{
	"@eadir": true, "@tmp": true, "@recycle": true, "@recently-snapshot": true,
	"#recycle": true, "#snapshot": true, "$recycle.bin": true, "system volume information": true,
	"lost+found": true, "network trash folder": true, "temporary items": true, "__macosx": true,
}

func isAudio(name string) bool { return extensions[strings.ToLower(path.Ext(name))] }

// ignored reports whether a file or directory is hidden or a storage system's own. Names with
// several dots at the start aren't hidden: "...And Justice for All" is an album.
func ignored(name string) bool {
	return strings.HasPrefix(name, ".") && !strings.HasPrefix(name, "..") || junk[strings.ToLower(name)]
}

// stamp tells whether a file changed.
type stamp struct {
	size    int64
	modTime time.Time
}

// equal compares times in the form in which the store keeps them. Nanoseconds overflow for dates that
// some files have by mistake, such as the year 2446, which would make them look changed every time.
func (a stamp) equal(b stamp) bool {
	return a.size == b.size && a.modTime.UnixNano() == b.modTime.UnixNano()
}

// foundFile is a song file. Its path is inside the music folder, with slashes.
type foundFile struct {
	path string
	stamp
}

// item is an entry of a directory that matters.
type item struct {
	name string
	// dir is also true for an unknown link, which may lead to a directory.
	dir bool
	// link is the real path behind a symbolic link, or empty.
	link string
	// unknown is why it can't be examined, although it is there. It is nil for all others.
	unknown error
	stamp
}

// listDir returns the songs and directories in a directory, sorted by name. It follows links, and
// leaves out what is ignored.
func listDir(dir string) ([]item, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var items []item
	for _, entry := range entries {
		linked := entry.Type()&fs.ModeSymlink != 0
		if ignored(entry.Name()) || !entry.IsDir() && !linked && !isAudio(entry.Name()) {
			continue
		}
		it, ok := examine(dir, entry, linked)
		if ok {
			items = append(items, it)
		}
	}
	return items, nil
}

// examine reads the details of an entry. It reports false if the entry is of no use.
func examine(dir string, entry fs.DirEntry, linked bool) (item, bool) {
	it := item{name: entry.Name()}
	if entry.IsDir() {
		it.dir = true
		return it, true
	}
	full := filepath.Join(dir, entry.Name())
	info, err := os.Stat(full)
	if err == nil && linked {
		it.link, err = filepath.EvalSymlinks(full)
	}
	if errors.Is(err, fs.ErrNotExist) {
		// It was just deleted, or it is a link to nowhere. The link may lead to a disk that is
		// unplugged, but it looks the same after its target was deleted, and those songs must not stay
		// in the lists forever. Missing songs keep their favorites, and are back with the disk.
		return item{}, false
	}
	if err != nil {
		it.dir, it.unknown = linked, err
		return it, linked || isAudio(entry.Name())
	}
	it.dir = info.IsDir()
	it.stamp = stamp{info.Size(), info.ModTime()}
	return it, it.dir || info.Mode().IsRegular() && isAudio(entry.Name())
}

// dirState is what a walk knows about a directory.
type dirState int

const (
	listed     dirState = iota + 1 // It exists, but the walk didn't look inside.
	read                           // Everything directly inside is known.
	unreadable                     // It exists, but refused to be read.
)

// walk collects the songs of one music folder.
type walk struct {
	root string
	// roots are the real paths of all music folders. Links into them are skipped, because the songs
	// there are found without the link.
	roots   []string
	listDir func(path string) ([]item, error)
	// before is called with the full path of a directory before it is read. If the directory doesn't
	// answer, the walk leaves this call behind, too.
	before func(dir string)

	files []foundFile
	// found are the paths of files, once the walk is over.
	found map[string]bool
	// unknown are songs that exist but can't be examined, with the reason.
	unknown map[string]error
	dirs    map[string]dirState
}

// place is a directory in the walk.
type place struct {
	path string // Inside the music folder. Empty for the music folder itself.
	real string
	// links are the real paths of the linked directories that led here.
	links []string
}

func (p place) child(it item) place {
	c := place{path.Join(p.path, it.name), filepath.Join(p.real, it.name), p.links}
	if it.link != "" {
		c.real = it.link
		c.links = append(slices.Clone(p.links), it.link)
	}
	return c
}

// listError tells which directory made a walk fail.
type listError struct {
	dir string // The full path.
	err error
}

func (e *listError) Error() string { return "list " + e.dir + ": " + e.err.Error() }

func (e *listError) Unwrap() error { return e.err }

// all walks the whole folder. A directory that can't be read doesn't stop it, but the music folder
// itself must be readable.
func (w *walk) all(ctx context.Context) error {
	start, err := w.locate(ctx, "")
	if err != nil {
		return err
	}
	return w.visit(ctx, start, nil)
}

// some reads one directory, and walks those of its subdirectories that are named.
func (w *walk) some(ctx context.Context, dir string, children map[string]bool) error {
	start, err := w.locate(ctx, dir)
	switch {
	case err == nil:
		return w.visit(ctx, start, func(name string) bool { return children[name] })
	case ctx.Err() != nil, errors.Is(err, deadline.ErrExceeded), dir == "":
		return &listError{filepath.Join(w.root, filepath.FromSlash(dir)), err}
	case errors.Is(err, fs.ErrNotExist):
		w.dirs[dir] = read // It is gone, so it holds nothing.
	default:
		w.dirs[dir] = unreadable
	}
	return nil
}

// visit reads a directory. enter chooses the subdirectories to walk, and nil means all of them,
// and everything below.
func (w *walk) visit(ctx context.Context, at place, enter func(name string) bool) error {
	full := filepath.Join(w.root, filepath.FromSlash(at.path))
	items, err := deadline.Do(ctx, listLimit, func() ([]item, error) {
		if w.before != nil {
			w.before(full)
		}
		return w.listDir(full)
	})
	switch {
	case err == nil:
	case ctx.Err() != nil, errors.Is(err, deadline.ErrExceeded), at.path == "":
		return &listError{full, err} // A share that doesn't answer would take as long for every directory.
	case errors.Is(err, fs.ErrNotExist):
		w.dirs[at.path] = read // Just deleted.
		return nil
	default:
		w.dirs[at.path] = unreadable
		return nil
	}
	w.dirs[at.path] = read
	for _, it := range items {
		if it.link != "" && w.skipLink(at, it) {
			continue
		}
		child := at.child(it)
		switch {
		case it.unknown != nil:
			w.unknown[child.path] = it.unknown
			if it.dir && w.dirs[child.path] == 0 {
				w.dirs[child.path] = unreadable
			}
		case !it.dir:
			w.files = append(w.files, foundFile{child.path, it.stamp})
		case enter == nil || enter(it.name):
			if err := w.visit(ctx, child, nil); err != nil {
				return err
			}
		case w.dirs[child.path] == 0: // Another request may have read it already.
			w.dirs[child.path] = listed
		}
	}
	return nil
}

// skipLink reports whether a link leads to something that the walk finds anyway, or in circles.
func (w *walk) skipLink(at place, it item) bool {
	for _, root := range w.roots {
		if within(root, it.link) || it.dir && within(it.link, root) {
			return true
		}
	}
	if !it.dir {
		return false
	}
	if len(at.links) >= maxLinks {
		return true
	}
	return slices.ContainsFunc(at.links, func(seen string) bool {
		return within(seen, it.link) || within(it.link, seen)
	})
}

// locate finds the real path of a directory, and the links on the way to it.
func (w *walk) locate(ctx context.Context, dir string) (place, error) {
	return deadline.Do(ctx, listLimit, func() (place, error) {
		root, err := filepath.EvalSymlinks(w.root)
		at := place{real: root}
		if err != nil || dir == "" {
			return at, err
		}
		for name := range strings.SplitSeq(dir, "/") {
			direct := filepath.Join(at.real, name)
			target, err := filepath.EvalSymlinks(direct)
			if err != nil {
				return place{}, err
			}
			it := item{name: name, dir: true}
			if target != direct {
				it.link = target
			}
			at = at.child(it)
		}
		return at, nil
	})
}

// gone reports whether a known song was deleted. It is only sure if the walk saw the place where
// the song should be.
func (w *walk) gone(song, from string) bool {
	dir, rest := from, strings.TrimPrefix(strings.TrimPrefix(song, from), "/")
	for {
		if w.dirs[dir] != read {
			return false
		}
		name, deeper, inside := strings.Cut(rest, "/")
		if !inside {
			return w.unknown[song] == nil
		}
		dir, rest = path.Join(dir, name), deeper
		if w.dirs[dir] == 0 {
			return true
		}
	}
}

// within reports whether p is dir or below it.
func within(dir, p string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && filepath.IsLocal(rel)
}
