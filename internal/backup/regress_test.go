package backup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"golang.org/x/text/unicode/norm"

	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/store"
)

// Folders and songs are found again whose names a disk writes in another way now, or in an old encoding.
func TestRestoreNamesInEveryScript(t *testing.T) {
	ctx := t.Context()
	const (
		cafe   = "caff\u00e8 \u00e9t\u00e9"      // caffè été
		hebrew = "\xf9\xec\xe5\xed \xf2\xec\xe9" // As Windows once wrote it.
		grave  = "citt\xe0"                      // These two differ in one byte that isn't UTF-8.
		acute  = "citt\xe1"                      //
		root   = "/m\u00fasica/\xf9\xec\xe5\xed/pi\u00f9"
	)
	folders := []string{cafe, hebrew, grave, acute, hebrew + "/" + cafe}
	inFolders := func(form norm.Form) []store.AudioFile {
		files := []store.AudioFile{song("x/Changed.flac", "Else")}
		for i, folder := range folders {
			if form == norm.NFD {
				folder = norm.NFD.String(folder)
			}
			// The same song is everywhere, so only its place tells which one is meant.
			files = append(files, song(folder+"/Same.flac", "Same"), song(folder+"/"+string(rune('A'+i))+".flac", string(rune('A'+i))))
		}
		return files
	}
	written := func(form norm.Form, path string) string {
		if form == norm.NFD {
			return norm.NFD.String(path)
		}
		return path
	}

	old := newHome(t)
	old.add(root, append(inFolders(norm.NFC), song(hebrew+"/"+hebrew+".flac", "Converted"), song(hebrew+"/gone "+hebrew+".flac", "Gone"))...)
	var songs []string
	for _, folder := range folders {
		id := old.id(root + "/" + folder + "/Same.flac")
		track, err := old.Store.Track(ctx, id)
		must(t, err)
		songs = append(songs, id)
		old.notes.items = append(old.notes.items, model.PlayItem{Kind: "folder", ID: track.FolderID})
	}
	top, err := old.Store.Track(ctx, old.id(root+"/x/Changed.flac"))
	must(t, err)
	x, err := old.Store.Folder(ctx, top.FolderID)
	must(t, err)
	old.notes.items = append(old.notes.items, model.PlayItem{Kind: "folder", ID: x.Parents[0].ID})
	songs = append(songs, old.id(root+"/"+hebrew+"/"+hebrew+".flac"), old.id(root+"/"+hebrew+"/gone "+hebrew+".flac"))
	list, err := old.Store.CreatePlaylist(ctx, "Evening", songs)
	must(t, err)
	must(t, old.Store.SetFavorite(ctx, songs[2], true))
	must(t, old.Store.SetFavorite(ctx, songs[6], true))
	file := old.backup()

	for name, form := range map[string]norm.Form{"the same": norm.NFC, "accents apart": norm.NFD} {
		t.Run(name, func(t *testing.T) {
			here := newHome(t)
			file := file
			here.add("/another", song("b/Other.flac", "Other")) // So the IDs differ.
			converted := song(hebrew+"/"+hebrew+".mp3", "Converted")
			converted.Size, converted.Format = 77, "mp3"
			here.add(written(form, root), append(inFolders(form), converted)...)
			for round := range 2 {
				result := here.restore(file.File)
				if want := []string{"1 song isn't in the library. It comes back when a scan finds it."}; !slices.Equal(result.Warnings, want) {
					t.Errorf("warnings %q", result.Warnings)
				}
				known, err := here.Store.MusicFolders(ctx)
				if err != nil || len(known) != 2 {
					t.Errorf("music folders %+v, %v", known, err)
				}
				page, err := here.Store.PlaylistPage(ctx, list, store.Range{Limit: 100})
				must(t, err)
				if len(page.Items) != 7 {
					t.Fatalf("songs %+v", page.Items)
				}
				for i, folder := range folders {
					id := here.id(written(form, root+"/"+folder) + "/Same.flac")
					track, err := here.Store.Track(ctx, id)
					must(t, err)
					if got := page.Items[i].Track.ID; got != id {
						t.Errorf("round %d: song in %q has ID %s, want %s", round, folder, got, id)
					}
					if got := here.notes.items[i]; got.ID != track.FolderID {
						t.Errorf("round %d: folder %q is %s, want %s", round, folder, got.ID, track.FolderID)
					}
					if track.Favorite != (i == 2) {
						t.Errorf("round %d: favorite %v in %q", round, track.Favorite, folder)
					}
				}
				if got := here.notes.found; slices.Contains(got, false) {
					t.Errorf("round %d: found %v", round, got)
				}
				if got := page.Items[5].Track; got.Missing || got.ID != here.id(written(form, root)+"/"+hebrew+"/"+hebrew+".mp3") {
					t.Errorf("round %d: converted song %+v", round, got)
				}
				if !page.Items[6].Track.Missing {
					t.Errorf("round %d: %+v isn't lost", round, page.Items[6].Track)
				}
				file = here.backup() // Which knows as much.
			}
			// The lost song comes back in another form.
			gone := song(hebrew+"/gone "+hebrew+".mp3", "Gone")
			gone.Size, gone.Format = 78, "mp3"
			here.add(written(form, root), gone)
			here.restore(file.File)
			if got := here.titles(list); got != "Same Same Same Same Same Converted Gone" {
				t.Errorf("got %q", got)
			}
			track, err := here.Store.Track(ctx, here.id(written(form, root)+"/"+hebrew+"/gone "+hebrew+".mp3"))
			if err != nil || !track.Favorite {
				t.Errorf("got %+v, %v", track, err)
			}
		})
	}
}

// Old copies go only after a restore that worked, and the one that was restored stays.
func TestCopiesOutliveAFailedRestore(t *testing.T) {
	h := newHome(t)
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.Local)
	h.now = func() time.Time { return now }
	file := h.backup()
	for i := range maxCopies {
		result := h.restore(file.File)
		at := time.Date(2026, 1, i+1, 0, 0, 0, 0, time.Local)
		must(t, os.Chtimes(filepath.Join(h.Dir, result.Copy), at, at))
	}
	before, err := h.Copies()
	must(t, err)
	oldest := before[len(before)-1].Name
	restore := func() error {
		t.Helper()
		file, err := h.Copy(oldest)
		must(t, err)
		defer file.Close()
		_, err = h.Restore(t.Context(), file)
		return err
	}
	h.notes.fail = errors.New("no")
	for range 2 {
		if err := restore(); !errors.Is(err, h.notes.fail) {
			t.Fatal(err)
		}
	}
	if after, err := h.Copies(); err != nil || !slices.Equal(after, before) {
		t.Errorf("copies %+v, %v, want %+v", after, err, before)
	}
	h.notes.fail = nil
	must(t, restore())
	must(t, restore()) // It is still there.
	h.restore(file.File)
	after, err := h.Copies()
	if err != nil || len(after) != maxCopies || slices.ContainsFunc(after, func(c model.BackupCopy) bool { return c.Name == oldest }) {
		t.Errorf("copies %+v, %v", after, err)
	}
}

// Music folders can be on shares that don't answer, so they come after everything else.
func TestSlowMusicFoldersComeLast(t *testing.T) {
	old := newHome(t)
	old.add("/caf\xe9", song("One.flac", "One"))
	file := old.backup()
	h := newHome(t)
	added := ""
	h.Parts[1] = Folders(h.Store, func(_ context.Context, path, _ string) error {
		if added = path; !slices.Equal(h.notes.finished, []bool{true}) {
			t.Errorf("finished %v before the music folder", h.notes.finished)
		}
		return store.ErrInvalid
	})
	result := h.restore(file.File)
	if want := []string{"Yamusi can't use the music folder /caf\u00e9. Add its new place in the settings."}; added != "/caf\xe9" || !slices.Equal(result.Warnings, want) {
		t.Errorf("added %q, warnings %q", added, result.Warnings)
	}
}
