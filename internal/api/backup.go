package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ethanpil/yamusi/internal/backup"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/store"
)

const (
	backupType = "application/zip"
	// backupTimeout is how long an upload can take. Announcements make backups large.
	backupTimeout = 30 * time.Minute
)

type copyList struct {
	Items []model.BackupCopy `json:"items"`
}

// CopyInput names a copy.
type CopyInput struct {
	Name string `path:"name" maxLength:"100"`
}

// backupUpload leaves the body to the handler, because Huma would read all of it into memory.
type backupUpload struct{ body io.Reader }

func (in *backupUpload) Resolve(ctx huma.Context) []error {
	if err := ctx.SetReadDeadline(time.Now().Add(backupTimeout)); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return []error{err}
	}
	in.body = ctx.BodyReader()
	return nil
}

func backupOp(method, path, id, summary string) huma.Operation {
	return houseOp("Backup", method, "/backup"+path, id, summary)
}

func zipContent() map[string]*huma.MediaType {
	return map[string]*huma.MediaType{backupType: {Schema: &huma.Schema{Type: huma.TypeString, Format: "binary"}}}
}

// Backup registers the routes for backups.
func Backup(s *backup.Service) Feature {
	return func(api huma.API) {
		files := map[string]*huma.Response{
			"200": {Description: "The file", Content: zipContent()}, "default": errorResponse(api),
		}
		create := backupOp(http.MethodGet, "", "create-backup", "Download a backup")
		create.Description = "It has settings, playlists, favorites, plays, groups, stations, schedules, scenes, announcements, and the names and " +
			"settings of receivers and zones. It has no music, password, or API tokens."
		create.Responses = files
		huma.Register(api, create, func(ctx context.Context, _ *struct{}) (*huma.StreamResponse, error) {
			file, err := s.Create(ctx)
			if err != nil {
				return nil, err
			}
			return sendFile(file, "yamusi-"+time.Now().Format("2006-01-02")+".zip")
		})

		restore := backupOp(http.MethodPost, "/restore", "restore-backup", "Restore a backup")
		restore.Description = "The body is the file, 1 GiB at most. This replaces everything that the backup has, all of it or nothing. " +
			"Receivers and music folders that aren't in the backup stay. Before that, yamusi keeps a copy of how everything was."
		restore.RequestBody = &huma.RequestBody{Required: true, Content: zipContent()}
		huma.Register(api, restore, func(ctx context.Context, in *backupUpload) (*body[model.RestoreResult], error) {
			file, err := s.Draft()
			if err != nil {
				return nil, err
			}
			defer file.Close()
			// One byte more, so that Restore sees that it is too large.
			if _, err := io.Copy(file, io.LimitReader(in.body, backup.MaxSize+1)); err != nil {
				return nil, uploadProblem(err)
			}
			return answer(s.Restore(context.WithoutCancel(ctx), file.File))
		})

		huma.Register(api, backupOp(http.MethodGet, "/copies", "list-backup-copies", "List the copies that yamusi made before restores, the latest first"),
			func(context.Context, *struct{}) (*body[copyList], error) {
				copies, err := s.Copies()
				return answer(copyList{copies}, err)
			})
		download := backupOp(http.MethodGet, "/copies/{name}", "download-backup-copy", "Download a copy")
		download.Responses = files
		huma.Register(api, download, func(_ context.Context, in *CopyInput) (*huma.StreamResponse, error) {
			file, err := s.Copy(in.Name)
			if err != nil {
				return nil, err
			}
			return sendFile(file, in.Name)
		})
		back := backupOp(http.MethodPost, "/copies/{name}/restore", "restore-backup-copy", "Go back to a copy")
		back.Description = "This is a restore like any other, so it makes a copy, too."
		huma.Register(api, back, func(ctx context.Context, in *CopyInput) (*body[model.RestoreResult], error) {
			file, err := s.Copy(in.Name)
			if err != nil {
				return nil, err
			}
			defer file.Close()
			return answer(s.Restore(context.WithoutCancel(ctx), file))
		})
	}
}

func uploadProblem(err error) error {
	// Only the database's disk can be full. Everything else is the connection.
	if _, ok := errors.AsType[*os.PathError](err); ok {
		return fmt.Errorf("save an uploaded backup: %w", err)
	}
	return fmt.Errorf("%w: the upload stopped halfway. Try again", store.ErrInvalid)
}

// sendFile sends a file from its start, and closes it.
func sendFile(file interface {
	io.ReadCloser
	Stat() (os.FileInfo, error)
}, name string,
) (*huma.StreamResponse, error) {
	info, err := file.Stat()
	if err != nil {
		return nil, errors.Join(err, file.Close())
	}
	return &huma.StreamResponse{Body: func(ctx huma.Context) {
		defer file.Close()
		ctx.SetHeader("Content-Type", backupType)
		ctx.SetHeader("Content-Length", strconv.FormatInt(info.Size(), 10))
		ctx.SetHeader("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
		_, _ = io.Copy(ctx.BodyWriter(), file) // A failed write means that the client left.
	}}, nil
}
