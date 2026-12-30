package library

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/ethanpil/yamusi/internal/library/deadline"
	"github.com/ethanpil/yamusi/internal/store"
)

// maxDirectories keeps the answer small. Nobody scrolls further to pick a music folder.
const maxDirectories = 2000

// systemDirs hold no music, and some of their files react to being read. /run isn't one of them,
// because desktops connect disks below /run/media.
var systemDirs = []string{"/proc", "/sys", "/dev"}

var errOffLimits = fmt.Errorf("%w: this folder can't hold music. Choose another folder", store.ErrInvalid)

// Directory is a directory on the server.
type Directory struct {
	Name string `json:"name"`
	Path string `json:"path" doc:"Full path, to send back as it is"`
}

// DirectoryList is what someone who picks a folder sees.
type DirectoryList struct {
	Path string `json:"path" doc:"Full path, or empty for the list of drives on Windows"`
	Name string `json:"name" doc:"The directory's name to show. Empty at the top"`
	// Parent is missing at the top.
	Parent      *string     `json:"parent,omitempty" doc:"Path of the directory above"`
	Directories []Directory `json:"directories"`
}

// Browse lists the directories in a directory on the server, for picking a music folder. An empty
// path starts at the top. It never tells about files, hidden directories, or yamusi's own data.
func (s *Service) Browse(ctx context.Context, path string) (DirectoryList, error) {
	if path == "" {
		if runtime.GOOS == "windows" {
			return drives(), nil
		}
		path = "/"
	}
	path = filepath.Clean(path)
	if !filepath.IsAbs(path) {
		return DirectoryList{}, fmt.Errorf("%w: enter the full path of the folder", store.ErrInvalid)
	}
	path = s.onDisk(ctx, path)
	dirs, err := deadline.Do(ctx, rootLimit, func() ([]Directory, error) { return s.subdirectories(path) })
	switch {
	case err == nil:
	case ctx.Err() != nil:
		return DirectoryList{}, ctx.Err()
	case errors.Is(err, errOffLimits):
		return DirectoryList{}, err
	default:
		return DirectoryList{}, fmt.Errorf("%w: %w", store.ErrInvalid, folderProblem(path, err))
	}
	list := DirectoryList{Path: path, Parent: parentOf(path), Directories: dirs}
	if filepath.Dir(path) != path {
		list.Name = store.ReadableName(filepath.Base(path))
	}
	return list, nil
}

// PathText returns a path as clients get it. JSON has only UTF-8, so each other byte becomes U+FFFD and
// two hexadecimal digits. Different paths stay different, and PathOf turns them back.
func PathText(path string) string {
	if utf8.ValidString(path) && !strings.ContainsRune(path, utf8.RuneError) {
		return path
	}
	var b strings.Builder
	for i, r := range path {
		if r != utf8.RuneError {
			b.WriteRune(r)
			continue
		}
		// One byte, or the three of a real U+FFFD, or PathOf could mistake that for a sign of its own.
		_, size := utf8.DecodeRuneInString(path[i:])
		for _, c := range []byte(path[i : i+size]) {
			fmt.Fprintf(&b, "%c%02x", utf8.RuneError, c)
		}
	}
	return b.String()
}

var pathByte = regexp.MustCompile("\uFFFD[89a-f][0-9a-f]")

// PathOf returns the path that a client means.
func PathOf(text string) string {
	return pathByte.ReplaceAllStringFunc(text, func(sign string) string {
		c, _ := strconv.ParseUint(sign[len(sign)-2:], 16, 8) // The pattern allows only such digits.
		return string([]byte{byte(c)})
	})
}

// onDisk returns a path as the disk has it, because people can type accents in another way. A path that
// isn't there stays as it is.
func (s *Service) onDisk(ctx context.Context, path string) string {
	found, err := deadline.Do(ctx, rootLimit, func() (string, error) { return spelledAsOnDisk(path), nil })
	if err != nil {
		return path
	}
	return found
}

func spelledAsOnDisk(path string) string {
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) || !strings.ContainsFunc(path, func(r rune) bool { return r > unicode.MaxASCII }) {
		return path
	}
	dir, name := filepath.Split(path)
	if dir = filepath.Clean(dir); dir == path {
		return path
	}
	dir = spelledAsOnDisk(dir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return path
	}
	found := name
	for _, entry := range entries {
		if entry.Name() == name {
			return filepath.Join(dir, name)
		}
		if found == name && norm.NFC.String(entry.Name()) == norm.NFC.String(name) {
			found = entry.Name()
		}
	}
	return filepath.Join(dir, found)
}

func parentOf(path string) *string {
	parent := filepath.Dir(path)
	if parent == path {
		if runtime.GOOS != "windows" {
			return nil
		}
		parent = "" // The list of drives.
	}
	return &parent
}

// offLimits reports whether a real path is in a system directory or in yamusi's own data.
func (s *Service) offLimits(target string) bool {
	return within(followed(s.dataDir), target) || isSystem(target)
}

func isSystem(target string) bool {
	return runtime.GOOS != "windows" &&
		slices.ContainsFunc(systemDirs, func(dir string) bool { return within(dir, target) })
}

// followed returns the path behind symbolic links, or the path itself if it can't be followed.
func followed(path string) string {
	if target, err := filepath.EvalSymlinks(path); err == nil {
		return target
	}
	return path
}

// subdirectories lists the directories to offer. It checks where links lead, because one could
// point to a directory that is off limits.
func (s *Service) subdirectories(path string) ([]Directory, error) {
	target := followed(path)
	if s.offLimits(target) {
		return nil, errOffLimits
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, err
	}
	dirs := []Directory{}
	for _, entry := range entries {
		if ignored(entry.Name()) || !s.offers(target, entry) {
			continue
		}
		dirs = append(dirs, Directory{store.ReadableName(entry.Name()), filepath.Join(path, entry.Name())})
		if len(dirs) == maxDirectories {
			break
		}
	}
	slices.SortStableFunc(dirs, func(a, b Directory) int {
		return cmp.Compare(store.SameText(a.Name), store.SameText(b.Name))
	})
	return dirs, nil
}

// offers reports whether an entry of a directory is a directory that isn't off limits, or a link to
// one.
func (s *Service) offers(parent string, entry fs.DirEntry) bool {
	target := filepath.Join(parent, entry.Name())
	if entry.Type()&fs.ModeSymlink == 0 {
		return entry.IsDir() && !s.offLimits(target)
	}
	target = followed(target)
	info, err := os.Stat(target)
	return err == nil && info.IsDir() && !s.offLimits(target)
}

func drives() DirectoryList {
	list := DirectoryList{Directories: []Directory{}}
	for letter := 'A'; letter <= 'Z'; letter++ {
		root := string(letter) + `:\`
		if _, err := os.Stat(root); err == nil {
			list.Directories = append(list.Directories, Directory{root, root})
		}
	}
	return list
}
