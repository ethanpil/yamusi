package library

import (
	"context"
	"errors"
	"io/fs"
	"path"
	"slices"
	"strings"

	"github.com/ethanpil/yamusi/internal/library/deadline"
	"github.com/ethanpil/yamusi/internal/library/tags"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/store"
)

// The store has the list of songs that can't be read, for people. When to read them again is only in
// Service.rejects, so a new version of yamusi tries them all once more.

// loggedNames is how many unreadable songs the log names.
const loggedNames = 3

// Unreadable lists the files that the last scan couldn't read.
func (s *Service) Unreadable(ctx context.Context, r store.Range) (model.Page[model.UnreadableSong], error) {
	folders, err := s.presentFolders(ctx)
	if err != nil {
		return model.Page[model.UnreadableSong]{}, err
	}
	ids := make([]string, len(folders))
	for i, folder := range folders {
		ids[i] = folder.ID
	}
	return s.store.UnreadableSongs(ctx, ids, r)
}

// RetryUnreadable soon reads the songs again that couldn't be read. If that is already happening, it
// changes nothing.
func (s *Service) RetryUnreadable() {
	s.mu.Lock()
	joined := s.current != nil && s.current.retry
	s.mu.Unlock()
	if !joined {
		s.request(request{retry: true})
	}
}

// directoryOf returns the directory of a song in its music folder, with "" for the top.
func directoryOf(song string) string {
	if dir := path.Dir(song); dir != "." {
		return dir
	}
	return ""
}

// updateUnreadable brings the list up to date with what a walk found, before any file is read.
// cleared are files that are fine.
func (s *Service) updateUnreadable(ctx context.Context, folder model.MusicFolder, w *walk, want folderRequest, listed, cleared []string) error {
	starts := want.starts()
	for _, song := range listed {
		if w.unlisted(song, starts) {
			cleared = append(cleared, song)
		}
	}
	var failed []store.UnreadableSong
	var names []string
	for song, err := range w.unknown {
		if isAudio(song) { // Others are links that may lead to directories.
			failed = append(failed, store.UnreadableSong{Path: song, Reason: reasonOf(err), TriedAt: s.now()})
			names = append(names, song)
			delete(s.rejects[folder.ID], song)
		}
	}
	// Or the next scans would skip those that come back, and they would never get on the list again.
	for _, song := range cleared {
		delete(s.rejects[folder.ID], song)
	}
	if err := s.store.UpdateUnreadable(ctx, folder.ID, failed, cleared); err != nil {
		return err
	}
	s.logUnreadableSongs(folder, names)
	return nil
}

// unlisted reports whether a song is certainly gone from the directories in which the walk began.
func (w *walk) unlisted(song string, starts map[string]map[string]bool) bool {
	if w.found[song] {
		return false
	}
	for dir := directoryOf(song); ; dir = directoryOf(dir) {
		if _, ok := starts[dir]; ok && w.gone(song, dir) {
			return true
		}
		if dir == "" {
			return false
		}
	}
}

// unreadable describes files that couldn't be read. Those that were deleted meanwhile are cleared instead.
func (s *Service) unreadable(failed []failure) (songs []store.UnreadableSong, cleared []string) {
	for _, f := range failed {
		reason := reasonOf(f.err)
		switch {
		case reason == "":
			cleared = append(cleared, f.file.Path)
			continue
		case reason == model.UnreadableDamaged && f.file.Size == 0:
			reason = model.UnreadableEmpty
		}
		songs = append(songs, store.UnreadableSong{Path: f.file.Path, Reason: reason, TriedAt: s.now()})
	}
	return songs, cleared
}

// reasonOf returns why a file couldn't be read, or nothing if it is gone. An error can join those of several
// programs, so what tells the most comes first.
func reasonOf(err error) string {
	switch {
	case errors.Is(err, tags.ErrUnreadable):
		return model.UnreadableDamaged
	case errors.Is(err, deadline.ErrExceeded), errors.Is(err, tags.ErrBusy):
		return model.UnreadableSlow
	case errors.Is(err, tags.ErrStuck):
		return model.UnreadableWaiting
	case errors.Is(err, fs.ErrPermission):
		return model.UnreadablePermission
	case errors.Is(err, fs.ErrNotExist):
		return ""
	default:
		return model.UnreadableFailed
	}
}

func (s *Service) logUnreadableSongs(folder model.MusicFolder, songs []string) {
	if len(songs) == 0 {
		return
	}
	first := slices.Sorted(slices.Values(songs))
	first = first[:min(loggedNames, len(first))]
	s.log.Warn("some songs can't be read. To see them all, open Settings > Music folders",
		"folder", folder.Path, "files", len(songs), "first", strings.Join(first, ", "))
}
