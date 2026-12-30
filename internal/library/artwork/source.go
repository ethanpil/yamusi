package artwork

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"iter"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/ethanpil/yamusi/internal/library/deadline"
	"github.com/ethanpil/yamusi/internal/store"
)

const (
	// maxTries limits the songs and directories of an album, and the albums of an artist, that are
	// searched for a picture.
	maxTries = 5
	// maxDirPictures is more than any album needs, and keeps a directory of photos out of memory.
	maxDirPictures = 100
)

// Names of image files, best first, in the form of store.SameText and without extension. The later ones
// mean "cover" in Italian, French, Spanish, Portuguese, German, Russian, and Hebrew. ownName stands for
// the name of the directory.
var (
	coverNames = []string{
		"cover", "folder", "front", "album", "copertina", "pochette", "couverture", "portada", "caratula", "capa",
		"titelbild", "обложка", "\u05e2\u05d8\u05d9\u05e4\u05d4", "\u05e2\u05d8\u05d9\u05e4\u05ea \u05d4\u05d0\u05dc\u05d1\u05d5\u05de", ownName,
	}
	artistNames = []string{"artist", "artista", "artiste"}
	pictureExts = []string{".jpg", ".jpeg", ".png", ".webp"}
)

const ownName = "/"

// discDir matches directories that hold one disc of an album, whose cover is often one level up.
var discDir = regexp.MustCompile(`(?i)^(?:disc|disk|cd)[\s_.-]*\d{1,2}$`)

// source is a place where a picture may be.
type source struct {
	// key names the picture in the cache. It changes when the file does.
	key  string
	name string // For the log.
	// offline is true if the file can't be reached now, so that only the cache can help.
	offline bool
	load    func(ctx context.Context) ([]byte, error)
}

func keyOf(parts ...any) string {
	sum := sha256.Sum256(fmt.Appendf(nil, "%q", parts))
	return hex.EncodeToString(sum[:16])
}

// sources returns the places to look, best first. Finding later ones takes time, so they are found
// when they are needed.
func (s *Service) sources(ctx context.Context, kind Kind, id string) (iter.Seq[source], error) {
	switch kind {
	case Album:
		files, err := s.store.AlbumFiles(ctx, id)
		if err != nil {
			return nil, err
		}
		return s.albumSources(ctx, id, files, true), nil
	case Track:
		return s.trackSources(ctx, id)
	case Artist:
		return s.artistSources(ctx, id)
	case Folder:
		return s.folderSources(ctx, id)
	default:
		return nil, fmt.Errorf("%w: unknown kind of artwork", store.ErrInvalid)
	}
}

func chain(all ...iter.Seq[source]) iter.Seq[source] {
	return func(yield func(source) bool) {
		for _, sources := range all {
			for src := range sources {
				if !yield(src) {
					return
				}
			}
		}
	}
}

// albumSources looks into the songs, then their directories, then online if allowed.
func (s *Service) albumSources(ctx context.Context, albumID string, files []store.TrackFile, lookUp bool) iter.Seq[source] {
	return func(yield func(source) bool) {
		tries := 0
		for _, file := range files {
			if file.HasArt {
				if tries++; tries > maxTries {
					break
				}
				if !yield(s.embedded(file)) {
					return
				}
			}
		}
		for _, dir := range albumDirs(files) {
			for src := range s.pictures(ctx, dir, coverNames) {
				if !yield(src) {
					return
				}
			}
		}
		if lookUp && len(files) > 0 {
			if src, ok := s.online.source(ctx, albumID); ok {
				yield(src)
			}
		}
	}
}

// albumDirs returns the directories that may hold an album's cover. It skips unavailable ones.
func albumDirs(files []store.TrackFile) []string {
	var dirs []string
	add := func(dir string) {
		if !slices.Contains(dirs, dir) && len(dirs) < maxTries {
			dirs = append(dirs, dir)
		}
	}
	for _, file := range files {
		if file.Missing {
			continue
		}
		dir := filepath.Dir(file.Path)
		add(dir)
		if discDir.MatchString(filepath.Base(dir)) {
			add(filepath.Dir(dir))
		}
	}
	return dirs
}

func (s *Service) trackSources(ctx context.Context, id string) (iter.Seq[source], error) {
	file, err := s.store.TrackFile(ctx, id)
	if err != nil {
		return nil, err
	}
	track, err := s.store.Track(ctx, id)
	if err != nil {
		return nil, err
	}
	own := s.fileSources(ctx, file)
	if track.AlbumID == "" {
		return own, nil
	}
	files, err := s.store.AlbumFiles(ctx, track.AlbumID)
	if err != nil {
		return nil, err
	}
	return chain(own, s.albumSources(ctx, track.AlbumID, files, true)), nil
}

// fileSources looks into one song, then its directory.
func (s *Service) fileSources(ctx context.Context, file store.TrackFile) iter.Seq[source] {
	return s.albumSources(ctx, "", []store.TrackFile{file}, false)
}

// artistSources looks for a picture named "artist" next to the albums, then takes an album's.
func (s *Service) artistSources(ctx context.Context, id string) (iter.Seq[source], error) {
	artist, err := s.store.Artist(ctx, id)
	if err != nil {
		return nil, err
	}
	return func(yield func(source) bool) {
		var covers []iter.Seq[source]
		for i, album := range artist.Albums[:min(len(artist.Albums), maxTries)] {
			files, err := s.store.AlbumFiles(ctx, album.ID)
			if err != nil {
				return // Only a failing database or a caller that left gets here.
			}
			for _, dir := range albumDirs(files) {
				for src := range s.pictures(ctx, filepath.Dir(dir), artistNames) {
					if !yield(src) {
						return
					}
				}
			}
			covers = append(covers, s.albumSources(ctx, album.ID, files, i == 0))
		}
		if len(covers) == 0 { // A guest on other artists' albums.
			if tracks, err := s.store.ArtistTracks(ctx, id, store.Range{Limit: 1}); err == nil && len(tracks.Items) > 0 {
				if own, err := s.trackSources(ctx, tracks.Items[0].ID); err == nil {
					covers = append(covers, own)
				}
			}
		}
		chain(covers...)(yield)
	}, nil
}

// folderSources looks for a picture in the folder itself, then takes that of its first song.
func (s *Service) folderSources(ctx context.Context, id string) (iter.Seq[source], error) {
	folder, err := s.store.Folder(ctx, id)
	if err != nil {
		return nil, err
	}
	tracks, err := s.store.FolderTracks(ctx, id, true, store.Range{Limit: 1})
	if err != nil {
		return nil, err
	}
	if len(tracks.Items) == 0 {
		return chain(), nil
	}
	file, err := s.store.TrackFile(ctx, tracks.Items[0].ID)
	if err != nil {
		return nil, err
	}
	first := s.fileSources(ctx, file)
	dir, err := s.folderPath(ctx, file.Path, len(folder.Parents))
	if err != nil || dir == "" || file.Missing {
		return first, err
	}
	return chain(s.pictures(ctx, dir, coverNames), first), nil
}

// folderPath returns the directory that contains a song and is so many levels below its music
// folder. It is empty if there is none.
func (s *Service) folderPath(ctx context.Context, song string, depth int) (string, error) {
	folders, err := s.store.MusicFolders(ctx)
	if err != nil {
		return "", err
	}
	for _, folder := range folders {
		rel, err := filepath.Rel(folder.Path, filepath.Dir(song))
		if err != nil || !filepath.IsLocal(rel) {
			continue
		}
		parts := strings.Split(filepath.ToSlash(rel), "/")
		if depth == 0 {
			return folder.Path, nil
		}
		if depth <= len(parts) {
			return filepath.Join(folder.Path, filepath.FromSlash(path.Join(parts[:depth]...))), nil
		}
	}
	return "", nil
}

func (s *Service) embedded(file store.TrackFile) source {
	return source{
		key:  keyOf("embedded", file.Path, file.Size, file.ModTime.UnixNano()),
		name: file.Path, offline: file.Missing,
		load: func(ctx context.Context) ([]byte, error) {
			picture, err := s.reader.Picture(ctx, file.Path)
			if err == nil && len(picture) == 0 {
				err = errors.New("the picture in the song is empty")
			}
			return picture, err
		},
	}
}

// listing is what a directory held some time ago.
type listing struct {
	pictures []pictureFile
	at       time.Time
}

type pictureFile struct {
	path    string
	name    string // As in coverNames.
	ext     string
	size    int64
	modTime time.Time
}

// pictures yields the images in a directory that have one of the names, best first.
func (s *Service) pictures(ctx context.Context, dir string, names []string) iter.Seq[source] {
	return func(yield func(source) bool) {
		found := s.list(ctx, dir)
		for _, name := range names {
			for _, ext := range pictureExts {
				for _, file := range found {
					if file.name != name || file.ext != ext {
						continue
					}
					src := source{
						key:  keyOf("file", file.path, file.size, file.modTime.UnixNano()),
						name: file.path,
						load: func(ctx context.Context) ([]byte, error) { return readFile(ctx, file.path) },
					}
					if !yield(src) {
						return
					}
				}
			}
		}
	}
}

// list returns the images in a directory whose names matter. It remembers them for a while,
// because a page of albums asks for the same directories in several sizes.
func (s *Service) list(ctx context.Context, dir string) []pictureFile {
	s.mu.Lock()
	known, ok := s.listings[dir]
	s.mu.Unlock()
	if ok && time.Since(known.at) < listingAge {
		return known.pictures
	}
	found, err := deadline.Do(ctx, readLimit, func() ([]pictureFile, error) { return listPictures(dir) })
	if ctx.Err() != nil {
		return nil
	}
	if err != nil {
		s.log.Debug("couldn't look for pictures", "directory", dir, "error", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.listings) >= maxRemembered {
		clear(s.listings)
	}
	s.listings[dir] = listing{found, time.Now()} // Also after an error, or a dead share would be asked each time.
	return found
}

func listPictures(dir string) ([]pictureFile, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	own := store.SameText(filepath.Base(dir))
	var found []pictureFile
	for _, entry := range entries {
		ext := path.Ext(entry.Name())
		name := store.SameText(strings.TrimSuffix(entry.Name(), ext))
		ext = strings.ToLower(ext)
		if name == own && !slices.Contains(coverNames, name) {
			name = ownName
		}
		if !slices.Contains(pictureExts, ext) || !slices.Contains(coverNames, name) && !slices.Contains(artistNames, name) {
			continue
		}
		full := filepath.Join(dir, entry.Name())
		info, err := os.Stat(full)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		found = append(found, pictureFile{full, name, ext, info.Size(), info.ModTime()})
		if len(found) == maxDirPictures {
			break
		}
	}
	return found, nil
}
