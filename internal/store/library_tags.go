package store

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/ethanpil/yamusi/internal/charset"
)

// Tags in old encodings are repaired here and not where files are read, because a short name can only be
// recognized with the other songs of its directory. raw_tags keeps the texts as the files have them, so the
// result doesn't depend on which files a scan reads, or in what order.

// directorySongs are the songs that are judged together: those in a directory and in its "CD 1" and "CD 2".
type directorySongs struct {
	folderID int64
	path     string
}

func songsAround(folderID int64, dir string) directorySongs {
	if folderDisc(dir) != 0 {
		dir = parentPath(dir)
	}
	return directorySongs{folderID, dir}
}

// texts returns what Repair judges, in the order that setTexts expects.
func (f *AudioFile) texts() []string {
	return append([]string{f.Title, f.Artist, f.AlbumArtist, f.Album}, f.Genres...)
}

func (f *AudioFile) setTexts(texts []string) {
	f.Title, f.Artist, f.AlbumArtist, f.Album, f.Genres = texts[0], texts[1], texts[2], texts[3], texts[4:]
}

// repairTags returns the files with readable tags, and the songs in their directories that became readable by
// them, or have to change for another reason.
func (b *libraryBatch) repairTags(ctx context.Context, folderID int64, files []AudioFile) (repaired, others []AudioFile, err error) {
	repaired = slices.Clone(files)
	reading := map[string]bool{}
	around := map[directorySongs][]*AudioFile{}
	var order []directorySongs
	for i := range repaired {
		f := &repaired[i]
		reading[f.Path] = true
		f.content = contentKey(*f)
		if texts := f.texts(); charset.IsTelling(texts) {
			raw, err := json.Marshal(texts)
			if err != nil {
				return nil, nil, err
			}
			f.rawTags = string(raw)
			place := songsAround(folderID, parentPath(f.Path))
			if around[place] == nil {
				order = append(order, place)
			}
			around[place] = append(around[place], f)
		}
	}
	for _, place := range order {
		changed, err := b.repairAround(ctx, place, around[place], reading)
		if err != nil {
			return nil, nil, err
		}
		others = append(others, changed...)
	}
	return repaired, others, nil
}

// repairAround repairs the given files together with the songs that the library has around them. It returns those
// of the library that change. reading has the paths of all files that are saved now.
func (b *libraryBatch) repairAround(ctx context.Context, place directorySongs, files []*AudioFile, reading map[string]bool) ([]AudioFile, error) {
	stored, err := b.tellingSongs(ctx, place)
	if err != nil {
		return nil, err
	}
	stored = slices.DeleteFunc(stored, func(s tellingSong) bool { return reading[s.file.Path] })
	songs := make([][]string, 0, len(files)+len(stored))
	for _, f := range files {
		songs = append(songs, f.texts())
	}
	for _, s := range stored {
		songs = append(songs, s.file.texts())
	}
	charset.Repair(songs)
	for i, f := range files {
		f.setTexts(songs[i])
	}
	var changed []AudioFile
	for i, s := range stored {
		s.file.setTexts(songs[len(files)+i])
		if !s.missing && !slices.Equal(s.shown, shownTexts(tidyTags(s.file))) {
			changed = append(changed, s.file)
		}
	}
	return changed, nil
}

func shownTexts(f AudioFile) []string {
	return []string{f.Title, f.Artist, f.AlbumArtist, f.Album, strings.Join(f.Genres, "; ")}
}

// tellingSong is a song in the library with raw_tags. Missing ones still tell what texts mean.
type tellingSong struct {
	file    AudioFile // with the texts as the file has them
	shown   []string  // the texts as the library has them, as in shownTexts
	missing bool
}

func (b *libraryBatch) tellingSongs(ctx context.Context, place directorySongs) ([]tellingSong, error) {
	at, found, err := b.storedDirectory(ctx, directoryPath{place.folderID, place.path})
	if err != nil || !found {
		return nil, err
	}
	inside, err := b.paths(ctx, "SELECT id, path, tree_key FROM directories WHERE parent_id = ?", at.id)
	if err != nil {
		return nil, err
	}
	directories := []int64{at.id}
	for _, dir := range inside {
		if folderDisc(dir.path) != 0 {
			directories = append(directories, dir.id)
		}
	}
	var songs []tellingSong
	for _, id := range directories {
		here, err := queryAll(ctx, b.tx, scanTellingSong, `
			SELECT path, size, mtime_ns, content_key, raw_tags, compilation, year, disc, number, duration,
				format, sample_rate, bit_depth, channels, bitrate, has_art, missing, title, artist, album_artist, album, genre
			FROM tracks WHERE directory_id = ? AND raw_tags <> '' ORDER BY path`, id)
		if err != nil {
			return nil, err
		}
		songs = append(songs, here...)
	}
	return songs, nil
}

func scanTellingSong(row scanner) (tellingSong, error) {
	s := tellingSong{shown: make([]string, 5)}
	f := &s.file
	var mtime int64
	if err := row.Scan(&f.Path, &f.Size, &mtime, &f.content, &f.rawTags, &f.Compilation, &f.Year, &f.Disc, &f.Number, &f.Duration,
		&f.Format, &f.SampleRate, &f.BitDepth, &f.Channels, &f.Bitrate, &f.HasArt, &s.missing,
		&s.shown[0], &s.shown[1], &s.shown[2], &s.shown[3], &s.shown[4]); err != nil {
		return s, err
	}
	f.ModTime = time.Unix(0, mtime)
	var texts []string
	if err := json.Unmarshal([]byte(f.rawTags), &texts); err != nil {
		return s, err
	}
	f.setTexts(texts)
	return s, nil
}

// saveAgain saves songs that the library has, after their texts changed.
func (b *libraryBatch) saveAgain(ctx context.Context, folderID int64, files []AudioFile) error {
	for _, f := range files {
		if err := b.saveFile(ctx, folderID, f, &SaveResult{}); err != nil {
			return err
		}
	}
	return nil
}

// repairBack repairs songs that were missing for a while, because the library may know more by now.
func (b *libraryBatch) repairBack(ctx context.Context, trackIDs []int64) error {
	done := map[directorySongs]bool{}
	for _, id := range trackIDs {
		var (
			folderID int64
			dir      string
		)
		found, err := b.get(ctx, []any{&folderID, &dir}, `SELECT d.music_folder_id, d.path FROM tracks t JOIN directories d ON d.id = t.directory_id
			WHERE t.id = ? AND t.raw_tags <> ''`, id)
		if err != nil {
			return err
		}
		place := songsAround(folderID, dir)
		if !found || done[place] {
			continue
		}
		done[place] = true
		changed, err := b.repairAround(ctx, place, nil, nil)
		if err != nil {
			return err
		}
		if err := b.saveAgain(ctx, folderID, changed); err != nil {
			return err
		}
	}
	return nil
}
