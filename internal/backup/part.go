// Package backup writes what people made and chose into one file, and brings it back, also on another computer.
//
// Each feature has a Part, which knows its own data. This package looks after the file, its limits, and that a restore
// happens completely or not at all.
package backup

import (
	"context"
	"io"

	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/store"
)

// Part is the share of one feature in a backup. To add a feature, implement Part in its package, and list it in
// newBackup in cmd/yamusi.
//
// The IDs of what people made must stay the same in a restore, because parts refer to each other with them: a schedule
// names a scene, a playlist, or an announcement. IDs of songs, albums, artists, genres, and folders differ on every
// installation. Out.Item and In.Item translate those.
//
// Never export passwords, tokens, or keys.
type Part interface {
	// Name is unique and never changes, such as "schedules". It has only lowercase letters.
	Name() string
	// Export writes the data with out.JSON, once, and out.File for each file.
	Export(ctx context.Context, out Out) error
	// Prepare reads and checks the data, and changes nothing that anyone can see. It isn't called if the backup doesn't
	// have this part, for example because it is older. Then, what is there stays.
	//
	// The data can come from anyone, so check it like input of the API. For data that yamusi can't have written, return
	// Damaged. Leave out what only doesn't fit here, and tell people with in.Warn.
	Prepare(ctx context.Context, in In) (Restore, error)
}

// Restore replaces the data of a part.
type Restore struct {
	// Begin is optional. It is called right before the transaction, and takes the locks that Apply needs. Whatever they hold
	// up must not wait for the slow steps before and after, so never take them in Prepare. Finish releases them.
	Begin func()
	// Apply replaces everything that the part has. All parts do this in one transaction. Use only methods of store that
	// take a *store.Tx here, because others would wait forever.
	Apply func(ctx context.Context, tx *store.Tx) error
	// Finish is optional. It is called once after the transaction, or if it never came to that. With ok, everything is
	// replaced: load the data again, tell clients, and delete old files. Without it, nothing has changed: delete the files
	// that Prepare made. It must be quick, because other parts may hold locks until theirs.
	Finish func(ok bool)
	// Last is optional. It is called after the Finish of all parts if everything is replaced, and may take long.
	Last func()
}

// Out takes the data of one part.
type Out interface {
	// JSON writes the data.
	JSON(v any) error
	// File adds a file, such as the audio of an announcement. The name has only letters, digits, dots, and hyphens.
	File(name string, content io.Reader) error
	// Item makes an item fit for other installations.
	Item(ctx context.Context, item model.PlayItem) (Item, error)
}

// In has the data of one part.
type In interface {
	// JSON reads what Out.JSON wrote. Its error is ready to return.
	JSON(v any) error
	// Files are the names of the files, sorted.
	Files() []string
	// File opens a file. It never returns more bytes than the file claims to have, and fails if the content is damaged.
	File(name string) (io.ReadCloser, int64, error)
	// Item returns the item as it is called here. If the library doesn't have it, found is false and the ID is one that
	// never exists, so keep the item: playing it says that it is gone.
	Item(item Item) (local model.PlayItem, found bool)
	// Warn tells people, in one or two short sentences, what wasn't restored completely.
	Warn(text string)
}

// Item is a PlayItem that can be found on other installations. Parts save it as it is.
type Item struct {
	model.PlayItem
	// Songs are examples of what an album has, or the one song. They are places in the list of songs of the backup.
	Songs []int `json:"songs,omitempty"`
	// Start is the song for StartTrackID.
	Start *int `json:"start,omitempty"`
	// Name is the name of an artist or a genre.
	Name string `json:"name,omitempty"`
	// Folder is the path of a folder, with slashes, and MusicFolder the full path of its music folder.
	Folder      store.DiskPath `json:"folder,omitempty"`
	MusicFolder store.DiskPath `json:"musicFolder,omitempty"`
}
