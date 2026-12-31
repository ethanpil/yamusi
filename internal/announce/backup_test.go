package announce

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"github.com/ethanpil/yamusi/internal/backup"
	"github.com/ethanpil/yamusi/internal/playlist"
	"github.com/ethanpil/yamusi/internal/store"
)

func (l *lab) backups() *backup.Service {
	return backup.New(backup.Options{
		Store: l.Store, Dir: l.t.TempDir(), Version: "1", Log: slog.New(slog.DiscardHandler),
		FindSongs: func(context.Context, []playlist.Wanted) ([]string, error) { return nil, nil },
		Parts:     []backup.Part{l.Backup()},
	})
}

func TestBackup(t *testing.T) {
	t.Parallel()
	old, l := newLab(t), newLab(t)
	dinner := old.add("Dinner", sound(t, "a.wav", "sine=d=2"))
	old.add("", sound(t, "b.wav", "sine=d=1"))
	file, err := old.backups().Create(t.Context())
	must(t, err)
	defer file.Close()

	l.add("Lunch", sound(t, "c.wav", "sine=d=1"))
	draft := l.add("", sound(t, "d.wav", "sine=d=1"))
	for range 2 { // The second time, there is the same one already.
		_, err = l.backups().Restore(t.Context(), file.File)
		must(t, err)
		list, err := l.List(t.Context())
		must(t, err)
		if len(list) != 1 || list[0].ID != dinner.ID || list[0].Name != "Dinner" || math.Abs(list[0].Duration-2) > 0.01 {
			t.Errorf("list %+v", list)
		}
		audio, _, err := l.Open(t.Context(), dinner.ID)
		must(t, err)
		content, err := io.ReadAll(audio)
		must(t, errors.Join(err, audio.Close()))
		if len(content) < 1000 || string(content[:4]) != "fLaC" {
			t.Errorf("%d bytes", len(content))
		}
		if _, err := l.Get(t.Context(), draft.ID); err != nil {
			t.Errorf("what nobody saved is gone: %v", err)
		}
		if n := len(l.files()); n != 2 {
			t.Errorf("files %v", l.files())
		}
	}

	// A damaged file inside a backup is no upload that stopped halfway.
	content, err := os.ReadFile(file.Name())
	must(t, err)
	content[len(content)/2] ^= 0xff
	must(t, writeFile(old, "damaged.zip", string(content)))
	damaged, err := os.Open(filepath.Join(old.dir, "damaged.zip"))
	must(t, err)
	defer damaged.Close()
	if _, err := l.backups().Restore(t.Context(), damaged); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("restored a damaged file: %v", err)
	}

	// A file that isn't audio changes nothing, and leaves nothing behind.
	stored, err := old.Store.Announcement(t.Context(), dinner.ID)
	must(t, err)
	must(t, writeFile(old, stored.File, "nonsense"))
	bad, err := old.backups().Create(t.Context())
	must(t, err)
	defer bad.Close()
	if _, err := l.backups().Restore(t.Context(), bad.File); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("restored nonsense: %v", err)
	}
	if n := len(l.files()); n != 2 {
		t.Errorf("files %v", l.files())
	}
}

// An announcement whose file is gone must not stop backups, and with them every restore.
func TestBackupWithoutAFile(t *testing.T) {
	t.Parallel()
	l := newLab(t)
	l.add("Dinner", sound(t, "a.wav", "sine=d=1"))
	lost, err := l.Store.Announcement(t.Context(), l.add("Lost", sound(t, "b.wav", "sine=d=1")).ID)
	must(t, err)
	l.remove(lost.File)
	file, err := l.backups().Create(t.Context())
	must(t, err)
	defer file.Close()
	_, err = l.backups().Restore(t.Context(), file.File)
	must(t, err)
	if list, err := l.List(t.Context()); err != nil || len(list) != 1 || list[0].Name != "Dinner" {
		t.Errorf("list %+v, %v", list, err)
	}
}

func writeFile(l *lab, name, content string) error {
	return os.WriteFile(filepath.Join(l.dir, name), []byte(content), 0o600)
}

// A full disk isn't the fault of the recording, so nobody must hear that a backup is damaged.
func TestFullDisk(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" {
		t.Skip("only Linux has /dev/full")
	}
	l := newLab(t)
	l.add("Dinner", sound(t, "a.wav", "sine=d=1"))
	file, err := l.backups().Create(t.Context())
	must(t, err)
	defer file.Close()
	// This FFmpeg writes every recording to a full disk.
	script := "#!/bin/sh\nfor last; do :; done\ncase $last in *.flac) set -- \"$@\" -c:a flac -f flac -y file:/dev/full;; esac\nexec ffmpeg \"$@\"\n"
	l.FFmpeg = filepath.Join(t.TempDir(), "ffmpeg")
	must(t, os.WriteFile(l.FFmpeg, []byte(script), 0o700)) //nolint:gosec // It has to run.
	if _, err := l.backups().Restore(t.Context(), file.File); !errors.Is(err, syscall.ENOSPC) || errors.Is(err, store.ErrInvalid) {
		t.Errorf("restore: %v", err)
	}
	if _, err := l.Add(t.Context(), "Lunch", bytes.NewReader(sound(t, "b.wav", "sine=d=1"))); !errors.Is(err, syscall.ENOSPC) {
		t.Errorf("add: %v", err)
	}
	if left := l.files(); len(left) != 1 {
		t.Errorf("files %v", left)
	}
}

// JSON can't have the year 10000, so such a time would make every later backup fail.
func TestBackupWithATimeTooLate(t *testing.T) {
	t.Parallel()
	l := newLab(t)
	file, err := os.Create(filepath.Join(l.t.TempDir(), "late.zip"))
	must(t, err)
	defer file.Close()
	w := zip.NewWriter(file)
	for name, content := range map[string]string{
		"manifest.json":      `{"format":"yamusi-backup","version":1,"createdAt":"2026-01-02T03:04:05Z","parts":["announcements"]}`,
		"announcements.json": `[{"id":"a","name":"Dinner","file":"a.flac","createdAt":"9999-12-31T23:59:59-23:00"}]`,
	} {
		out, err := w.Create(name)
		must(t, err)
		_, err = io.WriteString(out, content)
		must(t, err)
	}
	must(t, w.Close())
	log := &strings.Builder{}
	s := l.backups()
	s.Log = slog.New(slog.NewTextHandler(log, nil))
	if _, err := s.Restore(t.Context(), file); !errors.Is(err, store.ErrInvalid) || !strings.Contains(log.String(), "wrong time") {
		t.Errorf("got %v and %s", err, log)
	}
}
