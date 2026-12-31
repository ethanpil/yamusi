package backup

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/ethanpil/yamusi/internal/store"
)

// A backup is a ZIP file:
//
//	manifest.json              the format, its version, and the parts
//	songs.json                 all songs that the parts mention, by their place in this list
//	<part>.json                the data of a part
//	<part>/<name>              its files
const (
	format = "yamusi-backup"
	// version goes up when older versions of yamusi would read a backup wrongly. New parts and fields don't need that.
	version = 1

	manifestName = "manifest.json"
	songsName    = "songs.json"
)

// Limits of a backup. Yamusi doesn't write one that it couldn't read.
const (
	// MaxSize is the size of the file.
	MaxSize = 1 << 30
	// maxContent is the size of everything inside, unpacked, and maxJSON that of each JSON file.
	maxContent = 4 << 30
	maxJSON    = 64 << 20
	maxSongs   = 500_000
	// maxValues is about how many values a JSON file can have. Each can need a lot more memory than its 2 bytes in a
	// hostile file. The songs and the library may have more, and are read piece by piece.
	maxValues  = 400_000
	maxEntries = 10_000
	// maxDirectory is the size of the list of files at the end of a ZIP file.
	maxDirectory = 4 << 20
)

type manifest struct {
	Format    string    `json:"format"`
	Version   int       `json:"version"`
	Yamusi    string    `json:"yamusi"`
	CreatedAt time.Time `json:"createdAt"`
	Parts     []string  `json:"parts"`
}

// entryName is what files in a backup are called. So there is no way out of a directory.
var (
	partName  = regexp.MustCompile(`^[a-z]{1,40}$`)
	entryName = regexp.MustCompile(`^[a-z]{1,40}(\.json|/` + filePattern + `)$`)
	fileName  = regexp.MustCompile(`^` + filePattern + `$`)
)

const filePattern = `[A-Za-z0-9][A-Za-z0-9.-]{0,199}`

var (
	errNoBackup = fmt.Errorf("%w: this isn't a yamusi backup. Choose another file", store.ErrInvalid)
	errNewer    = fmt.Errorf("%w: this backup is from a newer yamusi. Update yamusi first", store.ErrInvalid)
	errTooBig   = fmt.Errorf("%w: this backup is too large. Choose another file", store.ErrInvalid)
	// errTooMuch is for a new backup.
	errTooMuch = fmt.Errorf("%w: there is too much for a backup. Delete some announcements or playlists", store.ErrInvalid)
)

// writer writes a backup.
type writer struct {
	zip *zip.Writer
	now time.Time
	// left is how much more fits.
	left    int64
	entries int
}

func (w *writer) create(name string, method uint16) (io.Writer, error) {
	if w.entries++; w.entries > maxEntries {
		return nil, errTooMuch
	}
	return w.zip.CreateHeader(&zip.FileHeader{Name: name, Method: method, Modified: w.now})
}

func (w *writer) json(name string, v any) error {
	out, err := w.create(name, zip.Deflate)
	if err != nil {
		return err
	}
	limited := &limitedWriter{out, min(maxJSON, w.left)}
	before := limited.left
	values := valuesIn(name)
	if err := json.NewEncoder(io.MultiWriter(limited, &values)).Encode(v); err != nil {
		return fmt.Errorf("write %s to a backup: %w", name, err)
	}
	w.left -= before - limited.left
	return nil
}

// file doesn't compress, because audio is compressed already.
func (w *writer) file(name string, content io.Reader) error {
	out, err := w.create(name, zip.Store)
	if err != nil {
		return err
	}
	limited := &limitedWriter{out, w.left}
	if _, err := io.Copy(limited, content); err != nil {
		return fmt.Errorf("write %s to a backup: %w", name, err)
	}
	w.left = limited.left
	return nil
}

// valueCounter counts commas and fails if there are too many. It is how many it still allows.
type valueCounter int

func valuesIn(name string) valueCounter {
	if name == songsName || name == libraryName+".json" {
		return maxJSON
	}
	return maxValues
}

func (c *valueCounter) Write(p []byte) (int, error) {
	if *c -= valueCounter(bytes.Count(p, []byte(","))); *c < 0 {
		return 0, errTooMuch
	}
	return len(p), nil
}

type limitedWriter struct {
	io.Writer
	left int64
}

func (w *limitedWriter) Write(p []byte) (int, error) {
	if w.left -= int64(len(p)); w.left < 0 {
		return 0, errTooMuch
	}
	return w.Writer.Write(p)
}

// archive is an opened backup. Its names are checked, and its sizes are what it claims.
type archive struct {
	manifest manifest
	files    map[string]*zip.File
}

func openArchive(file *os.File) (*archive, error) {
	info, err := file.Stat()
	if err != nil {
		return nil, fmt.Errorf("open a backup: %w", err)
	}
	if info.Size() > MaxSize {
		return nil, errTooBig
	}
	if err := checkDirectory(file, info.Size()); err != nil {
		return nil, err
	}
	content, err := zip.NewReader(file, info.Size())
	if err != nil {
		return nil, errNoBackup
	}
	a := &archive{files: map[string]*zip.File{}}
	total := uint64(0)
	for _, f := range content.File {
		switch size := f.UncompressedSize64; {
		case !entryName.MatchString(f.Name), a.files[f.Name] != nil, !f.Mode().IsRegular():
			return nil, Damaged(fmt.Sprintf("unexpected file %.100q", f.Name))
		case size > maxContent, strings.HasSuffix(f.Name, ".json") && !strings.Contains(f.Name, "/") && size > maxJSON:
			return nil, errTooBig
		}
		if total += f.UncompressedSize64; total > maxContent {
			return nil, errTooBig
		}
		a.files[f.Name] = f
	}
	if a.files[manifestName] == nil {
		return nil, errNoBackup
	}
	if err := a.json(manifestName, &a.manifest); err != nil || a.manifest.Format != format {
		return nil, errNoBackup
	}
	switch {
	case a.manifest.Version > version:
		return nil, errNewer
	case a.manifest.Version < 1:
		return nil, Damaged("it has no version")
	}
	if err := CheckTimes(a.manifest.CreatedAt); err != nil {
		return nil, err
	}
	for _, part := range a.manifest.Parts {
		if !partName.MatchString(part) || a.files[part+".json"] == nil {
			return nil, Damaged(fmt.Sprintf("part %.40q is missing", part))
		}
	}
	return a, nil
}

// checkDirectory looks at the list of files before archive/zip reads all of it into memory.
func checkDirectory(file io.ReaderAt, size int64) error {
	const endSize = 22
	if size < endSize {
		return errNoBackup
	}
	tail := make([]byte, min(size, endSize+1<<16))
	if _, err := file.ReadAt(tail, size-int64(len(tail))); err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("open a backup: %w", err)
	}
	at := strings.LastIndex(string(tail[:len(tail)-endSize+4]), "PK\x05\x06")
	if at < 0 {
		return errNoBackup
	}
	end := tail[at:]
	entries, length, offset := binary.LittleEndian.Uint16(end[10:]), int64(binary.LittleEndian.Uint32(end[12:])), int64(binary.LittleEndian.Uint32(end[16:]))
	// Larger ones have these numbers elsewhere. Yamusi writes none.
	if entries > maxEntries || length > maxDirectory || offset+length != size-int64(len(end)) {
		return Damaged("its list of files is wrong")
	}
	return nil
}

// open returns a file that has exactly the size that it claims, or fails.
func (a *archive) open(name string) (io.ReadCloser, int64, error) {
	f := a.files[name]
	if f == nil {
		return nil, 0, Damaged(fmt.Sprintf("%.100q is missing", name))
	}
	content, err := f.Open()
	if err != nil {
		return nil, 0, Damaged(err.Error())
	}
	size := int64(f.UncompressedSize64) //nolint:gosec // openArchive checked it.
	return &exactReader{content, size}, size, nil
}

type exactReader struct {
	io.ReadCloser
	left int64
}

func (r *exactReader) Read(p []byte) (int, error) {
	// One more byte finds out if there is more. It also makes archive/zip check the content.
	n, err := r.ReadCloser.Read(p[:min(int64(len(p)), r.left+1)])
	if r.left -= int64(n); r.left < 0 {
		return 0, Damaged("a file is larger than it claims")
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return n, Damaged(err.Error())
	}
	if err != nil && r.left > 0 {
		return n, Damaged("a file is shorter than it claims")
	}
	return n, err
}

func (a *archive) json(name string, v any) error {
	content, _, err := a.open(name)
	if err != nil {
		return err
	}
	defer content.Close()
	values := valuesIn(name)
	decoder := json.NewDecoder(io.TeeReader(content, &values))
	if err := decoder.Decode(v); errors.Is(err, errTooMuch) {
		return errTooBig
	} else if err != nil {
		return Damaged(name + ": " + err.Error())
	}
	return endOf(name, decoder)
}

// longList is a list that is read one entry after the other, and only up to maxSongs or the first wrong one. Otherwise, a
// few kilobytes of zeros, packed in a ZIP file, could need gigabytes.
type longList[T any] []T

func (l *longList[T]) UnmarshalJSON(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	if start, err := decoder.Token(); err != nil || start != json.Delim('[') {
		return errors.New("not a list")
	}
	*l = nil
	for decoder.More() {
		var one T
		if err := decoder.Decode(&one); err != nil {
			return err
		}
		if len(*l) == maxSongs {
			return errors.New("too many entries")
		}
		*l = append(*l, one)
	}
	return nil
}

// endOf reads the rest, so that the checksum counts.
func endOf(name string, decoder *json.Decoder) error {
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return Damaged(name + " goes on after its end")
	}
	return nil
}

// songs reads one song after the other, because a hostile list could need a lot more memory than its size.
func (a *archive) songs() ([]store.BackupSong, error) {
	if a.files[songsName] == nil {
		return nil, nil
	}
	content, _, err := a.open(songsName)
	if err != nil {
		return nil, err
	}
	defer content.Close()
	decoder := json.NewDecoder(content)
	if start, err := decoder.Token(); err != nil || start != json.Delim('[') {
		return nil, Damaged("the songs aren't a list")
	}
	var songs []store.BackupSong
	for decoder.More() {
		var song store.BackupSong
		if err := decoder.Decode(&song); err != nil {
			return nil, Damaged("songs: " + err.Error())
		}
		if len(songs) == maxSongs || len(song.Content) != store.ContentSize || song.Path == "" || song.Duration < 0 {
			return nil, Damaged("a song is incomplete")
		}
		songs = append(songs, song)
	}
	if _, err := decoder.Token(); err != nil {
		return nil, Damaged("songs: " + err.Error())
	}
	return songs, endOf(songsName, decoder)
}

// filesOf lists the files of a part.
func (a *archive) filesOf(part string) []string {
	names := []string{}
	for name := range a.files {
		if file, ok := strings.CutPrefix(name, part+"/"); ok {
			names = append(names, file)
		}
	}
	slices.Sort(names)
	return names
}
