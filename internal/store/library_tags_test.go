package store

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"golang.org/x/text/encoding/charmap"
)

// garble returns text as it looks if a program takes it for Latin-1.
func garble(t *testing.T, encoding *charmap.Charmap, text string) string {
	t.Helper()
	raw, err := encoding.NewEncoder().String(text)
	must(t, err)
	var b strings.Builder
	for i := range len(raw) {
		b.WriteRune(rune(raw[i]))
	}
	return b.String()
}

// Whatever a scan reads first, the library ends up the same.
func TestGarbledTagsInAnyOrder(t *testing.T) {
	hebrew := func(text string) string { return garble(t, charmap.Windows1255, text) }
	russian := func(text string) string { return garble(t, charmap.Windows1251, text) }
	const (
		noi   = "\u05e0\u05d5\u05d9"                                // נוי
		gal   = "\u05d2\u05dc"                                      // גל
		from  = "\u05de\u05db\u05ea\u05d1 \u05de\u05d4\u05d9\u05dd" // מכתב מהים
		night = "\u0422\u0438\u0445\u0430\u044f \u043d\u043e\u0447\u044c"
		kit   = "\u041a\u0438\u0442" // Кит
	)
	files := []AudioFile{
		file("a/1", hebrew(noi), "Live", "One", 1),
		file("a/2", hebrew(noi), "Live", hebrew(from), 2),
		file("a/3", hebrew(noi), "Live", hebrew(gal), 3),
		file("a/CD 1/4", hebrew(noi), hebrew(gal), "Four", 4),
		file("a/CD 2/5", hebrew(noi), hebrew(gal), "Five", 5),
		file("b/1", hebrew(gal), "Live", "Six", 1), // Nothing here tells what that is.
		file("c/1", russian(kit), "Ici", russian(night), 1),
		file("c/2", russian(kit), "Ici", "Where", 2),
		file("c/3", hebrew(noi), "L\u00e0", "\u00d6\u00f6", 3),
		file("c/4", noi, "\u00c0", "Four", 4),
	}
	files[1].Genres = []string{hebrew(gal), "Pop"}
	const want = `a/1: One, נוי, Live
a/2: מכתב מהים, נוי, Live, גל; Pop
a/3: גל, נוי, Live
a/CD 1/4: Four, נוי, גל
a/CD 2/5: Five, נוי, גל
b/1: Six, âì, Live
c/1: Тихая ночь, Кит, Ici
c/2: Where, Кит, Ici
c/3: Öö, נוי, Là
c/4: Four, נוי, À`
	for seed := range uint64(12) {
		l := openLibrary(t)
		r := rand.New(rand.NewPCG(seed, 1)) //nolint:gosec // Test data must be the same every time.
		order := slices.Clone(files)
		if seed > 0 {
			r.Shuffle(len(order), func(i, k int) { order[i], order[k] = order[k], order[i] })
		}
		if seed == 0 {
			l.save(order...)
			order = nil
		}
		for len(order) > 0 {
			n := min(1+r.IntN(3), len(order))
			l.save(order[:n]...)
			if order = order[n:]; seed%2 == 0 || len(order) == 0 {
				continue
			}
			// Files that are gone while others come.
			l.save(order[0])
			gone := l.track(order[0].Path).ID
			l.setMissing(true, gone)
			l.save(order[len(order)-1])
			l.setMissing(false, gone)
		}
		got, err := queryAll(t.Context(), l.read, func(row scanner) (string, error) {
			var path, title, artist, album, genre string
			err := row.Scan(&path, &title, &artist, &album, &genre)
			return strings.TrimSuffix(fmt.Sprintf("%s: %s, %s, %s, %s", path, title, artist, album, genre), ", "), err
		}, "SELECT path, title, artist, album, genre FROM tracks WHERE missing = 0 ORDER BY path")
		must(t, err)
		equal(t, fmt.Sprint("library ", seed), strings.Join(got, "\n"), want)
	}
}

// A song that was missing hasn't changed, so no scan reads it again. It must still get what the library learned meanwhile.
func TestGarbledTagsOfSongThatIsBack(t *testing.T) {
	const noi, from = "\u05e0\u05d5\u05d9", "\u05de\u05db\u05ea\u05d1 \u05de\u05d4\u05d9\u05dd" // נוי and מכתב מהים
	artist := garble(t, charmap.Windows1255, noi)
	l := openLibrary(t)
	l.save(file("a/1", artist, "Live", "One", 1))
	id := l.track("a/1").ID
	l.setMissing(true, id)
	l.save(file("a/2", artist, "Live", garble(t, charmap.Windows1255, from), 2))
	l.setMissing(false, id)
	equal(t, "artist", l.track("a/1").Artist, noi)
}
