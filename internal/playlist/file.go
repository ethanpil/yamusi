package playlist

import (
	"context"
	"fmt"
	"path"
	"slices"
	"strings"
	"unicode"

	"github.com/ethanpil/yamusi/internal/charset"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/store"
)

const (
	// MaxFileSize is how many bytes an imported file can have. That is enough for the largest playlist.
	MaxFileSize = 16 << 20
	// maxReported is how many entries of each kind an import returns.
	maxReported = 500
	// maxReportedText is the most characters of a title or location in an answer.
	maxReportedText = 1000
)

// Import makes a playlist from an M3U file. fileName gives it a name if the file has none, and may be empty. If the library
// has none of the songs, there is no new playlist, and the result says what was looked for.
func (s *Service) Import(ctx context.Context, fileName string, data []byte) (model.PlaylistImport, error) {
	result := model.PlaylistImport{NotFound: []model.ImportEntry{}, Stations: []model.ImportEntry{}}
	name, entries := parse(data)
	switch {
	case len(entries) == 0 || !isText(entries):
		return result, fmt.Errorf("import a playlist: %w: this file has no songs. Choose an M3U file", store.ErrInvalid)
	case len(entries) > store.MaxPlaylistSongs:
		return result, fmt.Errorf("import a playlist: %w: this file has more than 50,000 songs. Split it first", store.ErrInvalid)
	}

	files := entries[:0]
	for _, e := range entries {
		if isAddress(e.location) {
			report(&result.Stations, &result.StationsTotal, e)
		} else {
			files = append(files, e)
		}
	}
	tracks, missing, err := s.find(ctx, files)
	if err != nil {
		return result, err
	}
	for _, e := range missing {
		report(&result.NotFound, &result.NotFoundTotal, e)
	}
	if result.Found = len(tracks); result.Found == 0 {
		return result, nil
	}
	playlist, err := s.create(ctx, importName(name, fileName), tracks)
	result.Playlist = &playlist
	return result, err
}

func (s *Service) find(ctx context.Context, files []entry) (tracks []string, missing []entry, err error) {
	if len(files) == 0 {
		return nil, nil, nil
	}
	s.importing.Lock()
	defer s.importing.Unlock()
	m := newMatcher(files)
	if err := s.Store.EachSongFile(ctx, m.offer); err != nil {
		return nil, nil, err
	}
	for _, w := range m.wanted {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		if id, ok := m.find(w); ok {
			tracks = append(tracks, id)
		} else {
			missing = append(missing, w.entry)
		}
	}
	return tracks, missing, nil
}

// isText tells playlists from songs and pictures, which someone may choose by mistake.
func isText(entries []entry) bool {
	first := entries[:min(len(entries), 20)]
	odd := 0
	for _, e := range first {
		if strings.ContainsFunc(e.location, func(r rune) bool { return unicode.IsControl(r) && r != '\t' }) {
			odd++ // A few names of real files are like that.
		}
	}
	return odd <= len(first)/2
}

func report(list *[]model.ImportEntry, total *int, e entry) {
	*total++
	if len(*list) < maxReported {
		*list = append(*list, model.ImportEntry{Line: e.line, Location: shorten(e.location), Title: shorten(e.title)})
	}
}

func shorten(text string) string {
	if short := charset.Cut(text, maxReportedText); short != text {
		return short + "…"
	}
	return text
}

func importName(name, fileName string) string {
	fileName = path.Base(strings.ReplaceAll(fileName, `\`, "/"))
	if ext := strings.ToLower(path.Ext(fileName)); ext == ".m3u" || ext == ".m3u8" {
		fileName = fileName[:len(fileName)-len(ext)]
	}
	for _, name := range []string{name, fileName} {
		if name = store.CleanPlaylistName(name); name != "" && !slices.Contains([]string{".", "..", "/"}, name) {
			return name
		}
	}
	return "Imported playlist"
}

// Export writes a playlist as an M3U file in UTF-8, and returns its name, too. With full, the file has the full paths on this
// server. Otherwise, they start in the music folder.
func (s *Service) Export(ctx context.Context, id string, full bool) (name string, data []byte, err error) {
	name, files, err := s.Store.PlaylistFiles(ctx, id)
	if err != nil {
		return "", nil, err
	}
	return name, format(name, files, full), nil
}

// Wanted is a song from another installation of yamusi.
type Wanted struct {
	// Path is the full path of its file there.
	Path     string
	Title    string
	Artist   string
	Duration float64 // seconds
}

// FindSongs finds songs from a backup in the library, like those of an imported playlist. The result has a track ID for
// each, or "" for those that aren't there.
func (s *Service) FindSongs(ctx context.Context, wanted []Wanted) ([]string, error) {
	ids := make([]string, len(wanted))
	if len(wanted) == 0 {
		return ids, nil
	}
	entries := make([]entry, len(wanted))
	for i, w := range wanted {
		entries[i] = entry{location: w.Path, title: w.Title, duration: w.Duration}
		if w.Artist != "" && w.Title != "" {
			entries[i].title = w.Artist + " - " + w.Title
		}
	}
	s.importing.Lock()
	defer s.importing.Unlock()
	m := newMatcher(entries)
	if err := s.Store.EachSongFile(ctx, m.offer); err != nil {
		return nil, err
	}
	for i, w := range m.wanted {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		ids[i], _ = m.find(w)
	}
	return ids, nil
}
