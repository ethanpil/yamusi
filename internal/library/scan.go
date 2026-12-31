package library

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/text/unicode/norm"

	"github.com/ethanpil/yamusi/internal/library/deadline"
	"github.com/ethanpil/yamusi/internal/library/tags"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/store"
)

const (
	// maxReaders is how many files are open at once. More would only make a hard disk seek.
	maxReaders = 4
	// batchFiles are read before they are saved. A directory is kept together up to maxBatchFiles,
	// because the store keeps an album's ID best when all of it changes at once.
	batchFiles    = 250
	maxBatchFiles = 1000
	// rootLimit is how long a music folder may take to answer at all.
	rootLimit = 20 * time.Second
)

// plan is what a scan has to read in one music folder.
type plan struct {
	folder model.MusicFolder
	root   fs.FileInfo
	files  []store.AudioFile // Without tags.
	// unreadable are the files that couldn't be read before.
	unreadable map[string]bool
}

// scan checks what was requested. It first looks at all the folders, so that a song that was moved
// from one to another is recognized, and so that the total is known.
func (s *Service) scan(ctx context.Context, req request) error {
	visible := req.visible()
	if visible {
		s.beginProgress()
	}
	if req.everything {
		s.tried = s.now()
	}
	problems, err := s.scanFolders(ctx, req)
	if err != nil && ctx.Err() != nil {
		err = context.Cause(ctx) // Tells apart being stopped and being interrupted.
	}
	switch {
	case err == nil, errors.Is(err, errStopped):
		if req.everything {
			err = errors.Join(err, s.saveLastScan(ctx))
		}
	case errors.Is(err, errInterrupted) || ctx.Err() != nil:
	default:
		s.log.Error("the library scan failed", "error", err)
		problems = append(problems, "The scan failed. Check the server log.")
	}
	if visible {
		s.endProgress(strings.Join(problems, " "))
	}
	if s.retagged {
		s.retagged = false
		s.onPictures()
	}
	s.changed(true)
	return err
}

// scanFolders returns what people should know about folders that can't be read.
func (s *Service) scanFolders(ctx context.Context, req request) (problems []string, err error) {
	folders, err := s.presentFolders(ctx)
	if err != nil {
		return nil, err
	}
	for i, folder := range folders {
		if folders[i], err = s.followSpelling(ctx, folder); err != nil {
			return nil, err
		}
		if want, _ := req.folder(folder.ID); folders[i].Path != folder.Path && !want.whole {
			s.request(wholeFolder(folder.ID)) // Its watches are gone, and only this sets them again.
		}
	}
	roots := s.realRoots(ctx, folders)
	var plans []plan
	for _, folder := range folders {
		want, ok := req.folder(folder.ID)
		if !ok && !req.retry {
			continue
		}
		unreadable, err := s.store.UnreadablePaths(ctx, folder.ID)
		if err != nil {
			return problems, err
		}
		if req.retry {
			if !ok && len(unreadable) == 0 {
				continue
			}
			want = want.again(unreadable)
		}
		p, err := s.look(ctx, folder, want, roots, unreadable)
		if away, ok := errors.AsType[*awayError](err); ok {
			problems = append(problems, away.Reason)
			err = s.markAway(ctx, folder, away)
		}
		if err != nil {
			return problems, fmt.Errorf("scan %s: %w", folder.Path, err)
		}
		if len(p.files) > 0 {
			plans = append(plans, p)
		}
	}
	s.report(func(p *model.ScanProgress) {
		p.Total = p.Checked
		for _, plan := range plans {
			p.Total += len(plan.files)
		}
	})
	for _, p := range plans {
		err := s.readPlan(ctx, p)
		if away, ok := errors.AsType[*awayError](err); ok {
			problems = append(problems, away.Reason)
			err = s.markAway(ctx, p.folder, away)
		}
		if err != nil {
			return problems, fmt.Errorf("scan %s: %w", p.folder.Path, err)
		}
	}
	return problems, s.saveImported(ctx, req)
}

// followSpelling finds a music folder again whose path has its accents apart now, or in one piece, because
// a share was connected in another way.
func (s *Service) followSpelling(ctx context.Context, folder model.MusicFolder) (model.MusicFolder, error) {
	if norm.NFD.String(folder.Path) == norm.NFC.String(folder.Path) {
		return folder, nil
	}
	path := s.onDisk(ctx, folder.Path)
	if path == folder.Path || norm.NFC.String(path) != norm.NFC.String(folder.Path) {
		return folder, nil
	}
	updated, err := s.store.UpdateMusicFolder(ctx, folder.ID, path, folder.Name)
	if errors.Is(err, store.ErrInvalid) {
		return folder, nil // Another music folder is there.
	}
	if err != nil {
		return folder, err
	}
	s.forget(folder)
	return updated, nil
}

// look compares a music folder with the library. It updates what needs no reading, and returns the
// files that do. unreadable are the paths of those that couldn't be read before.
func (s *Service) look(ctx context.Context, folder model.MusicFolder, want folderRequest, roots, unreadable []string) (plan, error) {
	root, err := s.openRoot(ctx, folder.Path)
	if err != nil {
		return plan{}, err
	}
	w := &walk{
		root: folder.Path, roots: roots, listDir: s.listDir,
		unknown: map[string]error{}, dirs: map[string]dirState{},
	}
	if s.watch != nil {
		s.watch.follow(folder.ID, folder.Path)
		w.before = s.watch.add
		if s.watch.lost(folder.Path, root) {
			// Without the disk, the directories that changed last would look deleted.
			want = folderRequest{whole: true, retry: want.retry}
		}
		if want.whole {
			s.watch.renew(folder.Path, root)
		}
	}
	known, gone, err := s.walkFolder(ctx, w, folder, want, len(unreadable) > 0)
	if err != nil {
		return plan{}, err
	}
	// A share can disconnect during the walk, which looks as if every song was deleted.
	if now, err := s.openRoot(ctx, folder.Path); err != nil {
		return plan{}, err
	} else if !os.SameFile(root, now) {
		return plan{}, away(root, nil, "%s was disconnected during the scan. Check the share.", folder.Path)
	}
	if err := s.markBack(ctx, folder); err != nil {
		return plan{}, err
	}
	folder.Available = true // For markAway, if the folder is lost again while songs are read.
	s.logUnreadable(folder, w)

	listed := make(map[string]bool, len(unreadable))
	for _, song := range unreadable {
		listed[song] = true
	}
	files, returned, cleared := s.compare(folder, want, w.files, known, listed)
	if err := s.updateUnreadable(ctx, folder, w, want, unreadable, cleared); err != nil {
		return plan{}, err
	}
	if err := s.store.SetTracksMissing(ctx, gone, true); err != nil {
		return plan{}, err
	}
	if err := s.store.SetTracksMissing(ctx, returned, false); err != nil {
		return plan{}, err
	}
	s.report(func(p *model.ScanProgress) {
		p.Checked += len(w.files) - len(files)
		p.Removed += len(gone)
		p.Added += len(returned)
	})
	if len(gone)+len(returned) > 0 {
		s.changed(false)
	}
	return plan{folder, root, files, listed}, nil
}

// walkFolder walks what was asked for, and returns the songs that the library knows there, and the
// track IDs of those that are gone. unreadable says that the folder had songs that can't be read.
func (s *Service) walkFolder(ctx context.Context, w *walk, folder model.MusicFolder, want folderRequest, unreadable bool) (known map[string]store.KnownFile, gone []string, err error) {
	directories := want.starts()
	if want.whole {
		err = w.all(ctx)
	} else {
		for dir, children := range directories {
			if err = w.some(ctx, dir, children); err != nil {
				break
			}
		}
	}
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil, context.Cause(ctx)
		}
		return nil, nil, rootProblem(folder.Path, err)
	}

	w.found = make(map[string]bool, len(w.files))
	for _, f := range w.files {
		w.found[f.path] = true
	}
	known = map[string]store.KnownFile{}
	for dir := range directories {
		_, asked := want.asked[dir]
		asked = asked || !want.retry || want.whole
		files, err := s.store.KnownFiles(ctx, folder.ID, dir)
		if err != nil {
			return nil, nil, err
		}
		if dir == "" && emptied(w, files, unreadable) {
			root, _ := s.openRoot(ctx, folder.Path) // Only to notice later that it changed.
			return nil, nil, away(root, nil, "%s is empty. Check that the share is connected.", folder.Path)
		}
		for song, file := range files {
			known[song] = file
			if asked && !file.Missing && !w.found[song] && w.gone(song, dir) {
				gone = append(gone, file.TrackID)
			}
		}
	}
	return known, tidyIDs(gone), nil
}

// tidyIDs removes repeated track IDs and puts them in the order in which they were given out. That
// keeps the songs of an album together, so that the store doesn't count each album many times.
func tidyIDs(ids []string) []string {
	slices.SortFunc(ids, func(a, b string) int { return cmp.Or(cmp.Compare(len(a), len(b)), cmp.Compare(a, b)) })
	return slices.Compact(ids)
}

// emptied reports whether a music folder that had songs suddenly holds nothing. That is what the
// empty directory under a disconnected share looks like, so it must not count as deleting
// everything.
func emptied(w *walk, known map[string]store.KnownFile, unreadable bool) bool {
	if len(w.files) > 0 || len(w.unknown) > 0 {
		return false
	}
	for dir, state := range w.dirs {
		// Directories that the walk didn't enter or couldn't read may well hold songs.
		if state != read && dir != "" {
			return false
		}
	}
	if unreadable {
		return true
	}
	for _, file := range known {
		if !file.Missing {
			return true
		}
	}
	return false
}

// compare returns the files to read, the track IDs of missing songs that are back unchanged, and the files
// listed as unreadable that are again as the library knows them.
func (s *Service) compare(folder model.MusicFolder, want folderRequest, found []foundFile, known map[string]store.KnownFile, listed map[string]bool) (files []store.AudioFile, returned, cleared []string) {
	rejects := s.rejects[folder.ID]
	kept := map[string]reject{}
	now := s.now()
	seen := make(map[string]bool, len(found))
	for _, f := range found {
		if seen[f.path] {
			continue // Requests for a directory and its parent overlap.
		}
		seen[f.path] = true
		if !listed[f.path] && !want.covers(f.path) {
			continue
		}
		if rejected, ok := rejects[f.path]; ok && rejected.equal(f.stamp) {
			kept[f.path] = rejected
			if !want.retry && rejected.skip(now) {
				continue
			}
		}
		if want.retry && listed[f.path] && s.busy(fullPath(folder, f.path), f.size, f.modTime) {
			continue // Another try would only wait for the first one.
		}
		have, ok := known[f.path]
		if !ok || !f.equal(stamp{have.Size, have.ModTime}) {
			files = append(files, store.AudioFile{Path: f.path, Size: f.size, ModTime: f.modTime})
			continue
		}
		if have.Missing {
			returned = append(returned, have.TrackID)
		}
		if listed[f.path] {
			cleared = append(cleared, f.path)
		}
	}
	if want.whole {
		s.rejects[folder.ID] = kept // Forgets the files that are gone.
	}
	// Sorting by path alone would mix the songs of a directory with those of its subdirectories.
	slices.SortFunc(files, func(a, b store.AudioFile) int {
		return cmp.Or(cmp.Compare(path.Dir(a.Path), path.Dir(b.Path)), cmp.Compare(a.Path, b.Path))
	})
	return files, returned, cleared
}

// fullPath returns the path on the disk of a file in a music folder.
func fullPath(folder model.MusicFolder, song string) string {
	return filepath.Join(folder.Path, filepath.FromSlash(song))
}

// readPlan reads the tags of new and changed files, and saves them in batches.
func (s *Service) readPlan(ctx context.Context, p plan) error {
	importing, err := s.importing(ctx, p.folder.ID)
	if err != nil {
		return err
	}
	var unread []string
	for files := p.files; len(files) > 0; {
		n := batchEnd(files)
		songs, failed := s.readBatch(ctx, p.folder, files[:n])
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		if len(failed) > 0 {
			// First, because a share that is gone says nothing about its files.
			if err := s.stillThere(ctx, p); err != nil {
				return err
			}
		}
		unreadable, cleared := s.unreadable(failed)
		// Before judge, which makes the next scans skip them, so they would never get on the list.
		if err := s.store.UpdateUnreadable(ctx, p.folder.ID, unreadable, nil); err != nil {
			return err
		}
		s.judge(p.folder.ID, failed)
		if importing {
			s.dateByFile(songs)
		}
		result, err := s.store.SaveTracks(ctx, p.folder.ID, songs)
		s.report(func(sp *model.ScanProgress) {
			sp.Added += result.Added
			sp.Updated += result.Updated
			// A moved song was counted as removed, but it is still there.
			sp.Removed = max(sp.Removed-result.Moved, 0)
			sp.Updated += result.Moved
		})
		if err != nil {
			return err
		}
		for _, song := range songs {
			cleared = append(cleared, song.Path)
		}
		for _, song := range cleared {
			delete(s.rejects[p.folder.ID], song)
		}
		cleared = slices.DeleteFunc(cleared, func(song string) bool { return !p.unreadable[song] })
		if err := s.store.UpdateUnreadable(ctx, p.folder.ID, nil, cleared); err != nil {
			return err
		}
		s.retagged = s.retagged || result.Updated > 0
		if len(songs)+len(unreadable) > 0 {
			s.changed(false)
		}
		for _, song := range unreadable {
			unread = append(unread, song.Path)
		}
		files = files[n:]
	}
	s.logUnreadableSongs(p.folder, unread)
	return nil
}

// batchEnd returns how many files to read next, following the store's own rule.
func batchEnd(files []store.AudioFile) int {
	n := min(batchFiles, len(files))
	for n < len(files) && n < maxBatchFiles && path.Dir(files[n].Path) == path.Dir(files[n-1].Path) {
		n++
	}
	return n
}

// failure is a file that couldn't be read.
type failure struct {
	file store.AudioFile
	err  error
}

// readBatch returns the files that could be read, with their tags, and the others.
func (s *Service) readBatch(ctx context.Context, folder model.MusicFolder, files []store.AudioFile) (songs []store.AudioFile, failed []failure) {
	errs := make([]error, len(files))
	next := make(chan int)
	var readers sync.WaitGroup
	for range min(maxReaders, runtime.NumCPU()+1) {
		readers.Go(func() {
			for i := range next {
				errs[i] = s.readFile(ctx, folder, &files[i])
				s.report(func(p *model.ScanProgress) { p.Checked++ })
			}
		})
	}
	for i := range files {
		if ctx.Err() != nil {
			break
		}
		next <- i
	}
	close(next)
	readers.Wait()

	for i, err := range errs {
		if err == nil {
			songs = append(songs, files[i])
		} else {
			failed = append(failed, failure{files[i], err})
		}
	}
	return songs, failed
}

func (s *Service) readFile(ctx context.Context, folder model.MusicFolder, f *store.AudioFile) error {
	info, err := s.readTags(ctx, fullPath(folder, f.Path))
	if err != nil {
		return err
	}
	f.Title, f.Artist, f.AlbumArtist, f.Album = info.Title, info.Artist, info.AlbumArtist, info.Album
	f.Genres, f.Compilation = info.Genres, info.Compilation
	f.Year, f.Disc, f.Number = info.Year, info.Disc, info.Number
	f.Duration, f.Format, f.Bitrate = info.Duration, info.Format, info.Bitrate
	f.SampleRate, f.BitDepth, f.Channels = info.SampleRate, info.BitDepth, info.Channels
	f.HasArt = info.HasArt
	return nil
}

const (
	// promptTries is how often a file that takes too long is read in the very next scan. Usually the
	// disk or share was only busy.
	promptTries = 3
	// firstPause is how long the file is left alone after that. It doubles each time up to
	// maxPause, so that files that never end don't hold up every scan.
	firstPause = 24 * time.Hour
	maxPause   = 30 * 24 * time.Hour
)

// reject is a file that couldn't be read. It is tried again when it changes.
type reject struct {
	stamp
	// timeouts is how often reading took too long. It is 0 for a damaged file.
	timeouts int
	// retry is when a file that took too long gets another chance without a change.
	retry time.Time
}

func (r reject) skip(now time.Time) bool { return r.timeouts == 0 || now.Before(r.retry) }

// judge decides when to read files again that couldn't be read. What it doesn't remember is read in
// the next scan.
func (s *Service) judge(folderID string, failed []failure) {
	if s.rejects[folderID] == nil {
		s.rejects[folderID] = map[string]reject{}
	}
	rejects := s.rejects[folderID]
	for _, f := range failed {
		is := stamp{f.file.Size, f.file.ModTime}
		switch {
		case errors.Is(f.err, tags.ErrUnreadable):
			rejects[f.file.Path] = reject{stamp: is}
			s.log.Debug("skipped a damaged song", "error", f.err)
		case errors.Is(f.err, deadline.ErrExceeded):
			before := rejects[f.file.Path]
			if !before.equal(is) {
				before = reject{}
			}
			rejects[f.file.Path] = reject{is, before.timeouts + 1, s.now().Add(pause(before.timeouts + 1))}
			s.log.Debug("gave up on a song that takes too long", "error", f.err)
		default:
			// The earlier reason to skip it says nothing anymore.
			if before, ok := rejects[f.file.Path]; ok && before.timeouts > 0 {
				before.retry = time.Time{}
				rejects[f.file.Path] = before
			} else {
				delete(rejects, f.file.Path)
			}
			s.log.Debug("couldn't open a song", "error", f.err)
		}
	}
}

// pause returns how long to leave a file alone after reading it took too long so many times.
func pause(timeouts int) time.Duration {
	if timeouts < promptTries {
		return 0
	}
	wait := firstPause
	for range timeouts - promptTries {
		if wait *= 2; wait >= maxPause {
			return maxPause
		}
	}
	return wait
}

// dateByFile makes the first import count the files' own dates as when they were added. Otherwise
// the whole library would be "recently added".
func (s *Service) dateByFile(files []store.AudioFile) {
	now := s.now()
	for i := range files {
		if t := files[i].ModTime; t.Before(now) && t.Unix() > 0 {
			files[i].AddedAt = t
		}
	}
}

// stillThere checks whether the music folder is the same that the scan began with.
func (s *Service) stillThere(ctx context.Context, p plan) error {
	now, err := s.openRoot(ctx, p.folder.Path)
	if err != nil {
		return err
	}
	if !os.SameFile(p.root, now) {
		return away(p.root, nil, "%s was disconnected during the scan. Check the share.", p.folder.Path)
	}
	return nil
}

// openRoot checks that a music folder can be read at all.
func (s *Service) openRoot(ctx context.Context, dir string) (fs.FileInfo, error) {
	info, err := deadline.Do(ctx, rootLimit, func() (fs.FileInfo, error) { return os.Stat(dir) })
	if err != nil {
		if ctx.Err() != nil {
			return nil, context.Cause(ctx)
		}
		return nil, rootProblem(dir, err)
	}
	if !info.IsDir() {
		return nil, away(info, syscall.ENOTDIR, "%s is a file. Choose a folder instead.", dir)
	}
	return info, nil
}

func (s *Service) logUnreadable(folder model.MusicFolder, w *walk) {
	var dirs []string
	for dir, state := range w.dirs {
		if state == unreadable {
			dirs = append(dirs, dir)
		}
	}
	if len(dirs) > 0 {
		slices.Sort(dirs)
		s.log.Warn("some directories can't be read, so their songs stay as they were. Check the permissions",
			"folder", folder.Path, "directories", len(dirs), "first", dirs[0])
	}
}

// saveLastScan records a scan of everything. It counts even if the scan was stopped, because the
// one who stopped it doesn't want it to start again right away.
func (s *Service) saveLastScan(ctx context.Context) error {
	return s.updateState(ctx, func(state *scanState) { state.LastScan = s.tried })
}

// importing reports whether the first scan of a music folder isn't complete.
func (s *Service) importing(ctx context.Context, folderID string) (bool, error) {
	state, err := scanSetting.Get(ctx, s.store)
	return !slices.Contains(state.Imported, folderID), err
}

// saveImported records which music folders are past their first scan. One without songs stays new,
// because its share may not be connected yet.
func (s *Service) saveImported(ctx context.Context, req request) error {
	folders, err := s.presentFolders(ctx)
	if err != nil {
		return err
	}
	state, err := scanSetting.Get(ctx, s.store)
	if err != nil {
		return err
	}
	var imported []string
	for _, folder := range folders {
		want, _ := req.folder(folder.ID)
		if want.whole && folder.Available && folder.TrackCount > 0 || slices.Contains(state.Imported, folder.ID) {
			imported = append(imported, folder.ID)
		}
	}
	if slices.Equal(imported, state.Imported) {
		return nil
	}
	return s.updateState(ctx, func(state *scanState) { state.Imported = imported })
}

// updateState changes the saved state, even if the scan is being stopped.
func (s *Service) updateState(ctx context.Context, change func(*scanState)) error {
	_, err := scanSetting.Update(context.WithoutCancel(ctx), s.store, func(state *scanState) error {
		change(state)
		return nil
	})
	if err != nil {
		return fmt.Errorf("save the state of the library: %w", err)
	}
	return nil
}

func (s *Service) beginProgress() {
	now := s.now()
	s.mu.Lock()
	s.progress = model.ScanProgress{Running: true, StartedAt: &now}
	p := s.progress
	s.mu.Unlock()
	s.onProgress(p)
}

// report changes the progress, if the scan is one that people see.
func (s *Service) report(change func(*model.ScanProgress)) {
	s.mu.Lock()
	p := s.progress
	if p.Running {
		change(&p)
		s.progress = p
	}
	s.mu.Unlock()
	if p.Running {
		s.onProgress(p)
	}
}

func (s *Service) endProgress(problem string) {
	now := s.now()
	s.report(func(p *model.ScanProgress) { p.FinishedAt, p.Error = &now, problem })
	s.mu.Lock()
	s.progress.Running = false
	p := s.progress
	s.mu.Unlock()
	s.onProgress(p)
}
