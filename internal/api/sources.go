package api

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ethanpil/yamusi/internal/library"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/store"
)

// Source is a music folder as the settings show it. The name tells it apart from model.Folder,
// which is any directory that people browse.
type Source struct {
	library.Folder
	ReadablePath string `json:"readablePath,omitempty" doc:"The path to show, if it isn't UTF-8"`
}

func sourceOf(folder library.Folder) Source {
	source := Source{Folder: folder}
	if readable := store.ReadablePath(folder.Path); readable != folder.Path {
		source.ReadablePath = readable
	}
	source.Path = library.PathText(folder.Path)
	return source
}

// SourceInput describes a music folder.
type SourceInput struct {
	Path string `json:"path" minLength:"1" maxLength:"4096" doc:"Full path on the server, as typed by someone or as received from here"`
	Name string `json:"name,omitempty" maxLength:"100" doc:"The folder's own name if empty"`
}

type sourceList struct {
	Items []Source `json:"items"`
}

func (s LibraryServices) sourceRoutes(api huma.API) {
	huma.Register(api, libraryOp(http.MethodGet, "list-sources", "sources", "List the music folders"),
		func(ctx context.Context, _ *struct{}) (*body[sourceList], error) {
			folders, err := s.Library.Folders(ctx)
			if err != nil {
				return nil, err
			}
			list := sourceList{Items: make([]Source, len(folders))}
			for i, folder := range folders {
				list.Items[i] = sourceOf(folder)
			}
			return &body[sourceList]{list}, nil
		})

	add := libraryOp(http.MethodPost, "add-source", "sources", "Add a music folder and scan it")
	add.DefaultStatus = http.StatusCreated
	huma.Register(api, add, func(ctx context.Context, in *body[SourceInput]) (*body[Source], error) {
		return s.savedSource(s.Library.AddFolder(ctx, library.PathOf(in.Body.Path), in.Body.Name))
	})

	update := libraryOp(http.MethodPut, "update-source", "sources/{id}", "Change a music folder's path or name")
	update.Description = "The songs keep their favorites and places in playlists, so this is how to follow a folder that was moved."
	huma.Register(api, update, func(ctx context.Context, in *struct {
		ItemInput
		Body SourceInput
	}) (*body[Source], error) {
		return s.savedSource(s.Library.UpdateFolder(ctx, in.ID, library.PathOf(in.Body.Path), in.Body.Name))
	})

	remove := libraryOp(http.MethodDelete, "remove-source", "sources/{id}", "Take a music folder and its songs out of the library")
	remove.Description = "Its files stay as they are. The favorites and plays of its songs are deleted. Playlists keep the " +
		"songs as missing, and get them back if the folder is added again. A large folder can take a minute, and the removal goes on if the client leaves."
	huma.Register(api, remove, func(ctx context.Context, in *ItemInput) (*struct{}, error) {
		return nil, s.Library.RemoveFolder(ctx, in.ID)
	})

	huma.Register(api, libraryOp(http.MethodGet, "browse-directories", "directories", "List the directories on the server, to pick a music folder"),
		func(ctx context.Context, in *struct {
			Path string `query:"path" maxLength:"4096" doc:"Directory to look into. Starts at the top if empty"`
		}) (*body[library.DirectoryList], error) {
			list, err := s.Library.Browse(ctx, library.PathOf(in.Path))
			if err != nil {
				return nil, err
			}
			list.Path = library.PathText(list.Path)
			if list.Parent != nil {
				parent := library.PathText(*list.Parent)
				list.Parent = &parent
			}
			for i := range list.Directories {
				list.Directories[i].Path = library.PathText(list.Directories[i].Path)
			}
			return &body[library.DirectoryList]{list}, nil
		})
}

// savedSource answers with a music folder that was added or changed. Its scan reports what is in
// it later.
func (s LibraryServices) savedSource(folder library.Folder, err error) (*body[Source], error) {
	if err != nil {
		return nil, err
	}
	s.Hub.Changed(model.TopicLibrary)
	return &body[Source]{sourceOf(folder)}, nil
}
