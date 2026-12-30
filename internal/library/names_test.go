package library

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"golang.org/x/text/unicode/norm"

	"github.com/ethanpil/yamusi/internal/library/audiotest"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/store"
)

const (
	hebrewName = "\u05e9\u05c1\u05b8\u05dc\u05d5\u05b9\u05dd \u05dc\u05b7\u05e6\u05bc\u05b4\u05e4\u05bc\u05d5\u05b9\u05e8" // With niqqud.
	mixedName  = "Perch\u00e9 cos\u00ec \u0439\u0451\u0436 \u304c \ud55c\uae00 Vi\u1ec7t"
)

// names are files that yamusi must cope with, by the title that they get if they have no tags.
var names = map[string]string{
	"Perch\u00e9 cos\u00ec": "Perch\u00e9 cos\u00ec",
	hebrewName:              norm.NFC.String(hebrewName),
	"\u05e6\u05d4\u05f4\u05dc \u05d1\u05d9\u05ea\u05be\u05e1\u05e4\u05e8":                       "\u05e6\u05d4\u05f4\u05dc \u05d1\u05d9\u05ea\u05be\u05e1\u05e4\u05e8",
	"\u0623\u063a\u0646\u064a\u0629":                                                            "\u0623\u063a\u0646\u064a\u0629",
	"\u0130\u011fne I\u015f\u0131k stra\u00dfe \u0141\u00f3d\u017a":                             "\u0130\u011fne I\u015f\u0131k stra\u00dfe \u0141\u00f3d\u017a",
	"\u0427\u0430\u0439\u043a\u0430 \u039d\u03cd\u03c7\u03c4\u03b1\u03c2":                       "\u0427\u0430\u0439\u043a\u0430 \u039d\u03cd\u03c7\u03c4\u03b1\u03c2",
	"Ti\u1ebfng Vi\u1ec7t \u0e17\u0e35\u0e48\u0e23\u0e31\u0e01 \u6d77\u3068\u7a7a \ub0a0\uac1c": "Ti\u1ebfng Vi\u1ec7t \u0e17\u0e35\u0e48\u0e23\u0e31\u0e01 \u6d77\u3068\u7a7a \ub0a0\uac1c",
	"\U0001f469\u200d\U0001f680 \u2764\ufe0f":                                                   "\U0001f469\u200d\U0001f680 \u2764\ufe0f",
	"\u202egnp\u202c \u200fx":                                                                   "gnp \u200fx",
	"line\nbreak \x01\x7f end":                                                                  "line break  end",
	"\u200b\u200e":                                                                              "?",
	`back\slash "quotes" 'n' %41 #1? & <b> ; $(x) *`:                                            `back\slash "quotes" 'n' %41 #1? & <b> ; $(x) *`,
	"-y":                                    "-y",
	"file:http://a":                         "file:http:",
	"citt\xe0":                              "citt\u00e0",
	"\xf9\xec\xe5\xed \xf2\xec\xe9\xeb\xed": "\u05e9\u05dc\u05d5\u05dd \u05e2\u05dc\u05d9\u05db\u05dd",
	strings.Repeat("\u05d0", 125) + "z":     strings.Repeat("\u05d0", 125) + "z", // 255 bytes with .wav.
}

func TestNamesOfEveryKind(t *testing.T) {
	b := newBench(t)
	want := map[string]string{} // Titles by path.
	for name, title := range names {
		rel := name + ".wav"
		if name == "file:http://a" {
			rel = "file:http:.wav"
		}
		if !strings.HasPrefix(name, strings.Repeat("\u05d0", 9)) {
			rel = filepath.Join("in "+strings.ReplaceAll(name, "/", ""), rel)
		}
		if err := audiotest.TryFile(filepath.Join(b.music, rel), audiotest.WAV(400+len(want))); err != nil {
			t.Logf("this file system has no %q: %v", rel, err)
			continue
		}
		want[filepath.Join(b.music, rel)] = title
	}
	b.add()
	if p := b.scanNow(); p.Added != len(want) || p.Error != "" {
		t.Errorf("got %+v, want %d songs", p, len(want))
	}
	tracks, err := b.db.Tracks(t.Context(), store.SortTitle, store.Range{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	for _, track := range tracks.Items {
		file, err := b.db.TrackFile(t.Context(), track.ID)
		if err != nil {
			t.Fatal(err)
		}
		if title, ok := want[file.Path]; !ok || title != track.Title {
			t.Errorf("%q became %q, want %q", file.Path, track.Title, title)
		}
		if f, err := os.Open(file.Path); err != nil {
			t.Error(err)
		} else {
			_ = f.Close()
		}
		if text, err := json.Marshal(track); err != nil || strings.Contains(string(text), `\ufffd`) {
			t.Errorf("%s, %v", text, err)
		}
	}
	if p := b.scanNow(); p.Added+p.Updated+p.Removed != 0 {
		t.Errorf("the second scan found changes: %+v", p)
	}
}

// Some shares, and macOS, take accents apart, and others put them together.
func TestAccentsApartAndTogether(t *testing.T) {
	b := newBench(t)
	apart, together := norm.NFD.String(mixedName), norm.NFC.String(mixedName)
	if err := audiotest.TryFile(filepath.Join(b.music, apart, together+".wav"), audiotest.WAV(400)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(b.music, together)); err == nil {
		t.Skip("this file system doesn't tell them apart")
	}
	// Two files that differ only in this are two songs.
	audiotest.File(t, filepath.Join(b.music, apart, apart+".wav"), audiotest.WAV(500))
	b.song(filepath.Join(apart, "tagged "+apart+".wav"), "Tagged "+apart)
	b.add()
	b.scanNow()
	b.want(together, together, "Tagged "+together)
	song := b.id("Tagged " + together)
	if err := b.db.SetFavorite(t.Context(), song, true); err != nil {
		t.Fatal(err)
	}
	folderOf := func() (track, folder string) {
		page, err := b.db.Tracks(t.Context(), store.SortTitle, store.Range{Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		var ids, folders []string
		for _, track := range page.Items {
			ids, folders = append(ids, track.ID), append(folders, track.FolderID)
		}
		slices.Sort(ids)
		return strings.Join(ids, " "), strings.Join(slices.Compact(folders), " ")
	}
	ids, folder := folderOf()

	for _, form := range []norm.Form{norm.NFC, norm.NFD, norm.NFC} {
		entries, err := os.ReadDir(b.music)
		if err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(b.music, form.String(entries[0].Name()))
		if err := os.Rename(filepath.Join(b.music, entries[0].Name()), dir); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"tagged " + mixedName + ".wav"} {
			for _, old := range []norm.Form{norm.NFC, norm.NFD} {
				_ = os.Rename(filepath.Join(dir, old.String(name)), filepath.Join(dir, form.String(name)))
			}
		}
		b.scanNow()
		if nowIDs, nowFolder := folderOf(); nowIDs != ids || nowFolder != folder {
			t.Errorf("got songs %s in folder %s, want %s in %s", nowIDs, nowFolder, ids, folder)
		}
	}
	if track, err := b.db.Track(t.Context(), song); err != nil || !track.Favorite || track.Missing {
		t.Errorf("got %+v, %v", track, err)
	}
}

// Every part of a path can have its own form, also the music folder's.
func TestPathsOfMixedForms(t *testing.T) {
	b := newBench(t)
	const name = "\u00e9\u0439"
	apart := norm.NFD.String(name)
	root := filepath.Join(filepath.Dir(b.music), "root "+name)
	if err := audiotest.TryFile(filepath.Join(root, name, "b "+apart, "CD 1", "c "+name, "1.wav"), audiotest.WAV(400)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(norm.NFD.String(root)); err == nil {
		t.Skip("this file system doesn't tell them apart")
	}
	b.music = root
	b.add()
	b.scanNow()
	track := func() model.Track {
		t.Helper()
		page, err := b.db.Tracks(t.Context(), store.SortTitle, store.Range{Limit: 10})
		if err != nil || len(page.Items) != 1 {
			t.Fatalf("got %+v, %v", page, err)
		}
		return page.Items[0]
	}
	before := track()
	for _, form := range []norm.Form{norm.NFD, norm.NFC, norm.NFD} {
		at := filepath.Dir(root)
		for _, name := range []string{"root " + name, name, "b " + name, "CD 1", "c " + name} {
			for _, old := range []norm.Form{norm.NFC, norm.NFD} {
				_ = os.Rename(filepath.Join(at, old.String(name)), filepath.Join(at, form.String(name)))
			}
			at = filepath.Join(at, form.String(name))
		}
		if p := b.scanNow(); p.Error != "" {
			t.Fatal(p.Error)
		}
		if now := track(); now.ID != before.ID || now.FolderID != before.FolderID || now.Missing {
			t.Errorf("got %+v, want %+v", now, before)
		}
	}
}

func TestOneAlbumWithMixedForms(t *testing.T) {
	b := newBench(t)
	for i, form := range []norm.Form{norm.NFC, norm.NFD, norm.NFC} {
		audiotest.Song(t, filepath.Join(b.music, "a", string(rune('1'+i))+".wav"), map[string]string{
			"TITLE": string(rune('1' + i)), "ARTIST": form.String("Ni\u00f1o \u05e9\u05c1\u05b8\u05d9 \u304c"), "ALBUM": form.String(mixedName),
		})
	}
	b.add()
	b.scanNow()
	albums, err := b.db.Albums(t.Context(), store.SortTitle, store.Range{Limit: 10})
	if err != nil || albums.Total != 1 || albums.Items[0].TrackCount != 3 || albums.Items[0].Title != norm.NFC.String(mixedName) {
		t.Errorf("got %+v, %v", albums, err)
	}
	if artists, err := b.db.Artists(t.Context(), true, store.Range{Limit: 10}); err != nil || artists.Total != 1 {
		t.Errorf("got %+v, %v", artists, err)
	}
}

// Clients get names that aren't UTF-8 with U+FFFD in them, and send them back.
func TestPickFolderWithOldName(t *testing.T) {
	b := newBench(t)
	dir := filepath.Join(b.music, "\xf9\xec\xe5\xed", "citt\xe0")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Skip("this file system only has UTF-8:", err)
	}
	path := b.music
	for _, name := range []string{"\u05e9\u05dc\u05d5\u05dd", "citt\u00e0"} {
		list, err := b.Browse(t.Context(), path)
		if err != nil || len(list.Directories) != 1 {
			t.Fatalf("got %+v, %v", list, err)
		}
		if got := list.Directories[0].Name; got != name {
			t.Errorf("got the name %q, want %q", got, name)
		}
		text, err := json.Marshal(list)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(text, &list); err != nil {
			t.Fatal(err)
		}
		path = list.Directories[0].Path
	}
	folder, err := b.AddFolder(t.Context(), path, "")
	if err != nil || folder.Path != dir || folder.Name != "citt\u00e0" {
		t.Fatalf("got %+v, %v", folder, err)
	}
	if folder, err = b.UpdateFolder(t.Context(), folder.ID, path, "Old"); err != nil || folder.Path != dir || folder.Name != "Old" {
		t.Errorf("got %+v, %v", folder, err)
	}
}

func TestPickFolderTypedInAnotherForm(t *testing.T) {
	b := newBench(t)
	apart, together := norm.NFD.String(mixedName), norm.NFC.String(mixedName)
	if err := os.MkdirAll(filepath.Join(b.music, apart), 0o755); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "linux" {
		t.Skip("this file system finds both")
	}
	folder, err := b.AddFolder(t.Context(), filepath.Join(b.music, together), "")
	if err != nil || folder.Path != filepath.Join(b.music, apart) || folder.Name != together {
		t.Errorf("got %+v, %v", folder, err)
	}
	if _, err := b.AddFolder(t.Context(), filepath.Join(b.music, "\u05d0"), ""); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("got %v", err)
	}
}
