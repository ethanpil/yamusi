package library

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"time"

	"github.com/ethanpil/yamusi/internal/library/deadline"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/store"
)

// Folder is a music folder, with the reason if it can't be read.
type Folder struct {
	model.MusicFolder
	Problem string `json:"problem,omitempty" doc:"Why the folder can't be read, and what to do"`
}

// awayFolder is a music folder that can't be read now.
type awayFolder struct {
	reason string
	// dir is the directory that couldn't be listed, by its full path. It is empty if there was
	// another problem, or if it isn't known.
	dir string
	// root is what was at the folder's path instead, such as the empty directory under a
	// disconnected share. It is nil if there was nothing.
	root fs.FileInfo
}

// awayError means that a music folder can't be read as a whole. It doesn't stop the scan of the
// others.
type awayError struct {
	Reason string // For people.
	root   fs.FileInfo
	cause  error // Nil if the folder could be opened, but isn't as it should be.
}

func (e *awayError) Error() string { return e.Reason }

func (e *awayError) Unwrap() error { return e.cause }

// away returns an awayError about the music folder dir. The format has a place for its path.
func away(root fs.FileInfo, cause error, format, dir string) error {
	return &awayError{fmt.Sprintf(format, model.Isolated(store.ReadablePath(dir))), root, cause}
}

// rootProblem explains why a music folder can't be opened.
func rootProblem(dir string, err error) error {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return away(nil, err, "Can't find %s. Check that the share is connected.", dir)
	case errors.Is(err, fs.ErrPermission):
		return away(nil, err, "Yamusi isn't allowed to read %s. Check the folder's permissions.", dir)
	case errors.Is(err, deadline.ErrExceeded):
		return away(nil, err, "%s doesn't answer. Check that the share is connected.", dir)
	default:
		return away(nil, err, "Can't read %s. Check the disk or share.", dir)
	}
}

// Folders lists the music folders.
func (s *Service) Folders(ctx context.Context) ([]Folder, error) {
	present, err := s.presentFolders(ctx)
	if err != nil {
		return nil, err
	}
	folders := make([]Folder, len(present))
	for i, folder := range present {
		folders[i] = s.describe(folder)
	}
	return folders, nil
}

func (s *Service) describe(folder model.MusicFolder) Folder {
	f := Folder{MusicFolder: folder}
	if !folder.Available {
		s.mu.Lock()
		f.Problem = s.away[folder.ID].reason
		s.mu.Unlock()
		if f.Problem == "" { // It was found before the last restart.
			f.Problem = fmt.Sprintf("Can't read %s. Check that the share is connected.", model.Isolated(store.ReadablePath(folder.Path)))
		}
	}
	return f
}

// presentFolders lists the music folders without those that are being removed.
func (s *Service) presentFolders(ctx context.Context) ([]model.MusicFolder, error) {
	folders, err := s.store.MusicFolders(ctx)
	if err != nil {
		return nil, err
	}
	state, err := scanSetting.Get(ctx, s.store)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(folders, func(f model.MusicFolder) bool {
		return slices.Contains(state.Removing, f.ID)
	}), nil
}

// folder returns a music folder, or store.ErrNotFound.
func (s *Service) folder(ctx context.Context, id string) (model.MusicFolder, error) {
	folders, err := s.presentFolders(ctx)
	if err != nil {
		return model.MusicFolder{}, err
	}
	for _, f := range folders {
		if f.ID == id {
			return f, nil
		}
	}
	return model.MusicFolder{}, fmt.Errorf("find a music folder: %w", store.ErrNotFound)
}

// AddFolder adds a music folder and scans it soon. The name may be empty, for the directory's own.
// A folder that can't be used gives store.ErrInvalid with a reason for people.
func (s *Service) AddFolder(ctx context.Context, path, name string) (Folder, error) {
	path, err := s.checkFolder(ctx, s.onDisk(ctx, path), "")
	if err != nil {
		return Folder{}, err
	}
	added, err := s.store.AddMusicFolder(ctx, path, name)
	if err != nil {
		return Folder{}, err
	}
	s.request(wholeFolder(added.ID))
	return s.describe(added), nil
}

// UpdateFolder changes a music folder's path and name. Its songs stay the same, so this is how to
// follow a folder that was moved as a whole.
func (s *Service) UpdateFolder(ctx context.Context, id, path, name string) (Folder, error) {
	old, err := s.folder(ctx, id)
	if err != nil {
		return Folder{}, err
	}
	path = s.onDisk(ctx, filepath.Clean(path))
	if path == old.Path {
		updated, err := s.store.UpdateMusicFolder(ctx, id, path, name)
		return s.describe(updated), err
	}
	if path, err = s.checkFolder(ctx, path, id); err != nil {
		return Folder{}, err
	}
	var updated model.MusicFolder
	err = s.between(ctx, func(ctx context.Context) error {
		old, err := s.folder(ctx, id) // It may have changed while this waited.
		if err != nil {
			return err
		}
		if updated, err = s.store.UpdateMusicFolder(ctx, id, path, name); err != nil {
			return err
		}
		s.forget(old)
		// Here, because the caller may be gone by now.
		s.request(wholeFolder(id))
		s.changed(true)
		return nil
	})
	if err != nil {
		return Folder{}, err
	}
	return s.describe(updated), nil
}

// RemoveFolder takes a music folder and its songs out of the library. It touches no files. If ctx
// or the program ends first, the removal goes on by itself.
func (s *Service) RemoveFolder(ctx context.Context, id string) error {
	if _, err := s.folder(ctx, id); err != nil {
		return err
	}
	return s.between(ctx, func(ctx context.Context) error {
		folder, err := s.folder(ctx, id) // It may have changed while this waited.
		if err != nil {
			return err
		}
		err = s.updateState(ctx, func(state *scanState) { state.Removing = append(state.Removing, id) })
		if err != nil {
			return err
		}
		s.changed(true) // The folder is off the list, even if the rest fails.
		return s.finishRemoval(ctx, folder)
	})
}

// finishRemovals goes on with removals that failed, or that an earlier run of the program began.
func (s *Service) finishRemovals(ctx context.Context) {
	err := s.tryRemovals(ctx)
	if ctx.Err() != nil {
		return
	}
	if err != nil && !s.removalFailed {
		s.log.Error("couldn't finish removing a music folder, so yamusi keeps trying", "error", err)
	}
	s.removalFailed = err != nil
}

func (s *Service) tryRemovals(ctx context.Context) error {
	state, err := scanSetting.Get(ctx, s.store)
	if err != nil || len(state.Removing) == 0 {
		return err
	}
	folders, err := s.store.MusicFolders(ctx)
	if err != nil {
		return err
	}
	for _, id := range state.Removing {
		folder := model.MusicFolder{ID: id} // Only the state is left if it isn't in the list.
		if i := slices.IndexFunc(folders, func(f model.MusicFolder) bool { return f.ID == id }); i >= 0 {
			folder = folders[i]
		}
		err = errors.Join(err, s.finishRemoval(ctx, folder))
	}
	return err
}

func (s *Service) finishRemoval(ctx context.Context, folder model.MusicFolder) error {
	s.forget(folder)
	if err := s.store.RemoveMusicFolder(ctx, folder.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	defer s.changed(true)
	other := func(id string) bool { return id == folder.ID }
	return s.updateState(ctx, func(state *scanState) {
		state.Removing = slices.DeleteFunc(state.Removing, other)
		state.Imported = slices.DeleteFunc(state.Imported, other)
	})
}

// forget drops what is remembered about a music folder at its present path.
func (s *Service) forget(folder model.MusicFolder) {
	delete(s.rejects, folder.ID)
	s.mu.Lock()
	delete(s.away, folder.ID)
	s.mu.Unlock()
	if s.watch != nil {
		s.watch.unfollow(folder.Path)
	}
}

// seed adds the configured music folders on the first start. They might not be connected yet, so
// it only refuses those that can never work.
func (s *Service) seed(ctx context.Context, dirs []string) error {
	state, err := scanSetting.Get(ctx, s.store)
	if err != nil || state.Seeded || len(dirs) == 0 {
		return err
	}
	for _, dir := range dirs {
		dir = s.onDisk(ctx, dir)
		err := s.checkPlace(ctx, dir, "")
		if err == nil {
			_, err = s.store.AddMusicFolder(ctx, dir, "")
		}
		if errors.Is(err, store.ErrInvalid) {
			s.log.Warn("skipped a music folder from the configuration", "folder", dir, "error", err)
		} else if err != nil {
			return err
		}
	}
	return s.updateState(ctx, func(state *scanState) { state.Seeded = true })
}

// checkFolder checks that a directory can be a music folder, and returns its tidied path. id is
// the folder being changed, or empty.
func (s *Service) checkFolder(ctx context.Context, path, id string) (string, error) {
	path = filepath.Clean(path)
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("%w: enter the full path of the folder", store.ErrInvalid)
	}
	if err := s.checkPlace(ctx, path, id); err != nil {
		return "", err
	}
	_, err := s.openRoot(ctx, path)
	if err == nil {
		_, err = deadline.Do(ctx, listLimit, func() ([]item, error) { return s.listDir(path) })
		if err != nil && ctx.Err() == nil {
			err = rootProblem(path, err)
		}
	}
	if _, ok := errors.AsType[*awayError](err); ok {
		return "", fmt.Errorf("%w: %w", store.ErrInvalid, folderProblem(path, err))
	}
	return path, err
}

// folderProblem says what is wrong with a path that someone entered. It is shown as a sentence
// that gets its final period elsewhere.
func folderProblem(path string, err error) error {
	path = model.Isolated(store.ReadablePath(path))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("%s doesn't exist on the server. Check the path", path)
	case errors.Is(err, syscall.ENOTDIR):
		return fmt.Errorf("%s is a file. Choose a folder", path)
	case errors.Is(err, deadline.ErrExceeded):
		return fmt.Errorf("%s doesn't answer. Check that the share is connected", path)
	default:
		return fmt.Errorf("yamusi can't read %s. Check the folder's permissions", path)
	}
}

// checkPlace refuses folders that overlap yamusi's own data or another music folder, also by way of
// symbolic links. Songs would appear twice, and pictures from the cache could count as music.
func (s *Service) checkPlace(ctx context.Context, path, id string) error {
	target := s.realPath(ctx, path)
	data := s.realPath(ctx, s.dataDir)
	if overlap(path, s.dataDir) || overlap(target, data) {
		return fmt.Errorf("%w: yamusi keeps its own data in %s. Choose another folder", store.ErrInvalid, model.Isolated(store.ReadablePath(s.dataDir)))
	}
	if isSystem(target) {
		return errOffLimits
	}
	folders, err := s.store.MusicFolders(ctx)
	if err != nil {
		return err
	}
	for _, other := range folders {
		if other.ID != id && overlap(target, s.realPath(ctx, other.Path)) {
			return fmt.Errorf("%w: this folder overlaps %s. Choose another folder", store.ErrInvalid, model.Isolated(store.ReadablePath(other.Path)))
		}
	}
	return ctx.Err()
}

func overlap(a, b string) bool { return within(a, b) || within(b, a) }

// realPath follows symbolic links. A path that can't be followed now is returned as it is.
func (s *Service) realPath(ctx context.Context, path string) string {
	target, err := deadline.Do(ctx, rootLimit, func() (string, error) { return followed(path), nil })
	if err != nil {
		return path
	}
	return target
}

func (s *Service) realRoots(ctx context.Context, folders []model.MusicFolder) []string {
	roots := make([]string, len(folders))
	for i, folder := range folders {
		roots[i] = s.realPath(ctx, folder.Path)
	}
	return roots
}

// markAway records that a music folder can't be read. Its songs stay in the library.
func (s *Service) markAway(ctx context.Context, folder model.MusicFolder, problem *awayError) error {
	lost := awayFolder{reason: problem.Reason, root: problem.root}
	if failed, ok := errors.AsType[*listError](problem); ok {
		lost.dir = failed.dir
	}
	s.mu.Lock()
	s.away[folder.ID] = lost
	s.mu.Unlock()
	if !folder.Available {
		return nil
	}
	s.log.Warn("a music folder can't be read, so it is skipped", "folder", folder.Path, "problem", problem.Reason)
	return s.store.SetMusicFolderAvailable(ctx, folder.ID, false)
}

// markBack records that a music folder can be read.
func (s *Service) markBack(ctx context.Context, folder model.MusicFolder) error {
	s.mu.Lock()
	delete(s.away, folder.ID)
	s.mu.Unlock()
	if folder.Available {
		return nil
	}
	s.log.Info("a music folder can be read again", "folder", folder.Path)
	return s.store.SetMusicFolderAvailable(ctx, folder.ID, true)
}

// checkFolders scans folders that are connected again, so that their songs are back soon and not only
// after the next full scan. It also scans local ones whose watches were lost.
func (s *Service) checkFolders(ctx context.Context) {
	folders, err := s.presentFolders(ctx)
	if err != nil {
		s.logUnlessDone(ctx, "couldn't check the music folders", err)
		return
	}
	for _, folder := range folders {
		if folder.Available && !s.watch.watches(folder.Path) {
			continue
		}
		s.mu.Lock()
		busy := s.checking[folder.ID]
		s.checking[folder.ID] = true
		then := s.away[folder.ID]
		s.mu.Unlock()
		if !busy {
			// On its own, because a dead share can block it for hours. There is never more than one
			// for each folder.
			go s.examineFolder(folder, then)
		}
	}
}

func (s *Service) examineFolder(folder model.MusicFolder, then awayFolder) {
	var due bool
	if folder.Available {
		now, err := os.Stat(folder.Path)
		due = err != nil || s.watch.lost(folder.Path, now)
	} else {
		due = s.isBack(folder.Path, then)
	}
	s.mu.Lock()
	delete(s.checking, folder.ID)
	s.mu.Unlock()
	if due {
		s.request(wholeFolder(folder.ID))
	}
}

// isBack reports whether a scan of a music folder that couldn't be read may work now. If it only
// hoped so, the same scan would fail every minute.
func (s *Service) isBack(root string, then awayFolder) bool {
	start := time.Now()
	now, err := os.Stat(root)
	if err != nil || time.Since(start) > rootLimit {
		return false
	}
	if then.root != nil {
		return !os.SameFile(then.root, now) || !then.root.ModTime().Equal(now.ModTime())
	}
	// These are the steps at which the scan can fail.
	start = time.Now()
	if _, err := filepath.EvalSymlinks(root); err != nil {
		return false
	}
	if then.dir != "" && then.dir != root {
		if _, err := s.listDir(then.dir); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return false
		}
	}
	_, err = s.listDir(root)
	return err == nil && time.Since(start) < listLimit
}
