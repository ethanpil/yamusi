package announce

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/ethanpil/yamusi/internal/backup"
	"github.com/ethanpil/yamusi/internal/store"
)

// Backup is the part for the saved announcements.
func (s *Service) Backup() backup.Part { return backupPart{s} }

type backupPart struct{ *Service }

type savedAnnouncement struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	File      string    `json:"file"`
	CreatedAt time.Time `json:"createdAt"`
}

func (backupPart) Name() string { return "announcements" }

func (p backupPart) Export(ctx context.Context, out backup.Out) error {
	all, err := p.Store.Announcements(ctx)
	if err != nil {
		return err
	}
	list := []savedAnnouncement{}
	for _, a := range all {
		if a.Name == "" {
			continue
		}
		saved := savedAnnouncement{ID: a.ID, Name: a.Name, File: a.ID + extension, CreatedAt: a.CreatedAt}
		err := p.exportFile(out, a, saved.File)
		if errors.Is(err, fs.ErrNotExist) {
			p.Log.Warn("an announcement has lost its file and isn't in the backup", "announcement", a.ID)
			continue // Otherwise, there could be no backup and no restore anymore.
		}
		if err != nil {
			return err
		}
		list = append(list, saved)
	}
	return out.JSON(list)
}

func (p backupPart) exportFile(out backup.Out, a store.Announcement, name string) error {
	file, err := os.Open(filepath.Join(p.dir, a.File))
	if err != nil {
		return err
	}
	defer file.Close()
	return out.File(name, file)
}

func (p backupPart) Prepare(ctx context.Context, in backup.In) (_ backup.Restore, err error) {
	var list []savedAnnouncement
	if err := in.JSON(&list); err != nil {
		return backup.Restore{}, err
	}
	if len(list) > store.MaxAnnouncements {
		return backup.Restore{}, backup.Damaged("too many announcements")
	}
	old, err := p.Store.Announcements(ctx)
	if err != nil {
		return backup.Restore{}, err
	}
	var restored []store.Announcement
	removeAll := func(list []store.Announcement) {
		for _, a := range list {
			p.remove(a.File)
		}
	}
	defer func() {
		if err != nil {
			removeAll(restored)
		}
	}()
	ids := map[string]bool{}
	for _, saved := range list {
		if err := backup.CheckID(saved.ID, ids); err != nil {
			return backup.Restore{}, err
		}
		name, err := store.CheckAnnouncementName(saved.Name)
		if err != nil || name == "" {
			return backup.Restore{}, backup.Damaged("wrong name of an announcement")
		}
		if err := backup.CheckTimes(saved.CreatedAt); err != nil {
			return backup.Restore{}, err
		}
		a, err := p.importFile(ctx, in, saved.File)
		if err != nil {
			return backup.Restore{}, err
		}
		a.ID, a.Name, a.CreatedAt = saved.ID, name, saved.CreatedAt
		restored = append(restored, a)
	}
	return backup.Restore{
		Apply: func(ctx context.Context, tx *store.Tx) error { return p.Store.ReplaceAnnouncements(ctx, tx, restored) },
		Finish: func(ok bool) {
			if !ok {
				removeAll(restored)
				return
			}
			for _, a := range old {
				if a.Name != "" {
					p.remove(a.File)
				}
			}
			p.OnChange()
		},
	}, nil
}

// importFile converts a recording again, because it can come from anyone.
func (p backupPart) importFile(ctx context.Context, in backup.In, name string) (store.Announcement, error) {
	file, _, err := in.File(name)
	if err != nil {
		return store.Announcement{}, err
	}
	defer file.Close()
	a, err := p.convert(ctx, file, maxStored, false)
	if errors.Is(err, store.ErrInvalid) || errors.Is(err, ErrCutOff) {
		return a, backup.Damaged("can't read the file of an announcement")
	}
	return a, err
}
