package playlist

import (
	"cmp"
	"math"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/ethanpil/yamusi/internal/store"
)

// maxLengthGap is how many seconds two files of the same song can differ. Playlists have whole seconds, and formats add
// silence.
const maxLengthGap = 3

// plainName matches file names that many albums have, such as "01" and "Track 01".
var plainName = regexp.MustCompile(`^(audio ?track|track|titel|piste|pista)?[\s\d._-]*$`)

// matcher finds the songs of a playlist in the library.
//
// Playlists come from other computers, where the music is at another place, so only the end of a path counts. Letter case and
// accents don't, and neither does the extension, because people convert their music.
type matcher struct {
	wanted []wantedFile
	// songs are those with a file name that is wanted, by that name. Its keys are all wanted names. inFolder has them by folder and name, because
	// thousands of songs can be called "01".
	songs    map[string][]*candidate
	inFolder map[string][]*candidate
	// titled has the songs with plain names by name and title. Only a title can tell them apart without a folder, and
	// comparing each entry with thousands of songs would take minutes.
	titled map[titledName][]*candidate
}

type titledName struct{ name, title string }

// wantedFile is an entry with the ways to read its path.
type wantedFile struct {
	entry
	paths []filePlace
	// wantedTitle is the title in the form that candidates have.
	wantedTitle string
}

// filePlace is the path of a file, as names that can be compared. The last one has no extension.
type filePlace struct {
	names []string
	// exact is the path as people see it. raw is what the disk has, which can write accents in another way.
	exact, raw string
}

// maxDepth is how many names at the end of a path count. A hostile file can have millions.
const maxDepth = 100

func placeOf(p string) filePlace {
	p = path.Clean(p)
	for strings.HasPrefix(p, "../") {
		p = p[3:]
	}
	place := filePlace{exact: strings.TrimPrefix(readablePath(p), "/"), raw: strings.TrimPrefix(p, "/")}
	rest := strings.TrimSuffix(p, path.Ext(p))
	for rest != "" && len(place.names) < maxDepth {
		slash := strings.LastIndexByte(rest, '/')
		if name := rest[slash+1:]; name != "" {
			place.names = append(place.names, store.SameText(name))
		}
		rest = rest[:max(slash, 0)]
	}
	slices.Reverse(place.names)
	return place
}

func (p filePlace) name() string {
	if len(p.names) == 0 {
		return ""
	}
	return p.names[len(p.names)-1]
}

// inFolder is the end of the path, or empty if there is no folder.
func (p filePlace) inFolder() string {
	if len(p.names) < 2 {
		return ""
	}
	return p.names[len(p.names)-2] + "/" + p.name()
}

type candidate struct {
	store.SongFile
	titles [3]string // the ways in which playlists write it
	place  filePlace // in the music folder
	full   filePlace
}

func newMatcher(entries []entry) *matcher {
	m := &matcher{songs: map[string][]*candidate{}, inFolder: map[string][]*candidate{}, titled: map[titledName][]*candidate{}}
	for _, e := range entries {
		file := filePath(e.location)
		w := wantedFile{e, []filePlace{placeOf(file)}, store.SameText(e.title)}
		// Some programs write paths like addresses, with %20 for a space.
		if decoded, err := url.PathUnescape(file); err == nil && decoded != file {
			w.paths = append(w.paths, placeOf(decoded))
		}
		for _, p := range w.paths {
			m.songs[p.name()] = nil
		}
		m.wanted = append(m.wanted, w)
	}
	return m
}

// offer adds a song of the library. The matcher keeps it only if an entry can mean it.
func (m *matcher) offer(f store.SongFile) {
	inside := strings.ReplaceAll(f.Path, `\`, "/")
	name := path.Base(inside)
	name = store.SameText(strings.TrimSuffix(name, path.Ext(name)))
	if _, ok := m.songs[name]; !ok {
		return
	}
	root := strings.ReplaceAll(f.MusicFolder, `\`, "/")
	title, artist := store.SameText(f.Title), store.SameText(f.Artist)
	c := &candidate{
		SongFile: f, titles: [3]string{title, artist + " - " + title, title + " - " + artist},
		place: placeOf(inside), full: placeOf(root + "/" + inside),
	}
	if plainName.MatchString(name) {
		for i, title := range c.titles {
			if key := (titledName{name, title}); !slices.Contains(c.titles[:i], title) {
				m.titled[key] = append(m.titled[key], c)
			}
		}
	} else {
		m.songs[name] = append(m.songs[name], c)
	}
	m.inFolder[c.full.inFolder()] = append(m.inFolder[c.full.inFolder()], c)
}

// find returns the song that an entry means.
func (m *matcher) find(w wantedFile) (trackID string, ok bool) {
	for _, p := range w.paths {
		// What shares the folder, too, is always the better match.
		if folder := p.inFolder(); folder != "" {
			if matches := w.matches(p, m.inFolder[folder]); len(matches) > 0 {
				return choose(matches)
			}
		}
		others := m.songs[p.name()]
		if plainName.MatchString(p.name()) {
			others = m.titled[titledName{p.name(), w.wantedTitle}]
		}
		if matches := w.matches(p, others); len(matches) > 0 {
			return choose(matches)
		}
	}
	return "", false
}

// match is how well a candidate fits.
type match struct {
	*candidate
	// shared is how many names the paths have in common, from the end.
	shared     int
	exact, raw bool
	// known says what else fits.
	known evidence
}

// evidence is what an entry says about a song besides the path.
type evidence int

const (
	fitsNothing evidence = iota
	fitsLength
	fitsTitle
)

// matches returns the candidates that an entry can mean.
func (w wantedFile) matches(p filePlace, candidates []*candidate) []match {
	var matches []match
	informative, plain := w.isInformative(p), plainName.MatchString(p.name())
	for _, c := range candidates {
		got := match{candidate: c, shared: sharedNames(p.names, c.full.names), known: w.compare(c)}
		if got.enough(p, informative, plain) {
			got.exact = strings.HasSuffix("/"+p.exact, "/"+c.place.exact) || strings.HasSuffix("/"+c.full.exact, "/"+p.exact)
			got.raw = strings.HasSuffix("/"+p.raw, "/"+c.place.raw) || strings.HasSuffix("/"+c.full.raw, "/"+p.raw)
			matches = append(matches, got)
		}
	}
	return matches
}

// choose returns the best match, unless that would be a guess.
func choose(matches []match) (trackID string, ok bool) {
	order := func(a, b match) int {
		return cmp.Or(yesFirst(a.known > fitsNothing, b.known > fitsNothing),
			cmp.Compare(b.shared, a.shared), yesFirst(a.exact, b.exact), yesFirst(a.raw, b.raw), cmp.Compare(b.known, a.known))
	}
	slices.SortStableFunc(matches, func(a, b match) int { return cmp.Or(order(a, b), yesFirst(!a.Missing, !b.Missing)) })
	best := matches[0]
	for _, other := range matches[1:] {
		// Without a title, a guess between two would often be wrong. Copies in two music folders are fine.
		if best.known < fitsTitle && order(best, other) == 0 && !slices.Equal(best.place.names, other.place.names) {
			return "", false
		}
	}
	return best.TrackID, true
}

// isInformative reports whether an entry says more about its song than the path. Some programs write the file name as title.
func (w wantedFile) isInformative(p filePlace) bool {
	withoutExtension := strings.TrimSuffix(w.wantedTitle, path.Ext(w.wantedTitle))
	return w.duration > 0 || w.wantedTitle != "" && w.wantedTitle != p.name() && withoutExtension != p.name()
}

// enough reports whether an entry can mean this song at all. informative is as in isInformative, and plain is true if many
// songs have such a file name.
func (got match) enough(p filePlace, informative, plain bool) bool {
	switch {
	case got.known == fitsNothing && informative:
		return got.samePath(p) // Otherwise, it is another song with the same file name.
	case got.shared > 1 && (got.shared == len(p.names) || got.shared >= len(got.place.names)):
		return true // One path is the end of the other.
	case got.known == fitsTitle, got.known == fitsLength && !plain:
		return true
	case len(p.names) == 1:
		return !plain
	default:
		return got.shared > 1
	}
}

// samePath reports whether an entry means the file of a song even if title and length changed since. Playlists that
// yamusi exported have its path in the music folder, or all of it. Two names such as "Greatest Hits/01" are in many
// libraries, so then the rest must be the same, too. With more, the music folder may have moved, or the music been
// converted.
func (got match) samePath(p filePlace) bool {
	if names := len(got.place.names); names > 2 && got.shared >= names {
		return true
	}
	return got.shared > 1 && (p.exact == got.place.exact || p.exact == got.full.exact)
}

func yesFirst(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return -1
	}
	return 1
}

func sharedNames(a, b []string) int {
	n := 0
	for n < len(a) && n < len(b) && a[len(a)-1-n] == b[len(b)-1-n] {
		n++
	}
	return n
}

// compare finds out what an entry has in common with a song, best first.
func (w wantedFile) compare(c *candidate) evidence {
	switch {
	case w.wantedTitle != "" && slices.Contains(c.titles[:], w.wantedTitle):
		return fitsTitle
	case w.duration > 0 && c.Duration > 0 && math.Abs(w.duration-c.Duration) <= maxLengthGap:
		return fitsLength
	}
	return fitsNothing
}
