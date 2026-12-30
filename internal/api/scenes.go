package api

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/scene"
)

type sceneList struct {
	Items []model.Scene `json:"items"`
}

// SceneInput describes a scene.
type SceneInput struct {
	Name  string            `json:"name" minLength:"1" maxLength:"60"`
	Icon  Icon              `json:"icon"`
	Zones []model.SceneZone `json:"zones" minItems:"1" maxItems:"200"`
	Item  *model.PlayItem   `json:"item,omitempty" doc:"What to start in the zones that aren't turned off: anything but an announcement. Leave it out to leave the music alone"`
}

func (in SceneInput) scene(id string) model.Scene {
	return model.Scene{ID: id, Name: in.Name, Icon: string(in.Icon), Zones: in.Zones, Item: in.Item}
}

func sceneOp(method, path, id, summary string) huma.Operation {
	return houseOp("Scenes", method, "/scenes"+path, id, summary)
}

// Scenes registers the routes for scenes.
func Scenes(s *scene.Service) Feature {
	return func(api huma.API) {
		huma.Register(api, sceneOp(http.MethodGet, "", "list-scenes", "List the scenes in the order they were made"),
			func(ctx context.Context, _ *struct{}) (*body[sceneList], error) {
				scenes, err := s.List(ctx)
				return answer(sceneList{scenes}, err)
			})
		huma.Register(api, sceneOp(http.MethodGet, "/{id}", "get-scene", "Get a scene"),
			func(ctx context.Context, in *ItemInput) (*body[model.Scene], error) { return answer(s.Get(ctx, in.ID)) })

		create := sceneOp(http.MethodPost, "", "create-scene", "Save a scene")
		create.DefaultStatus = http.StatusCreated
		huma.Register(api, create, func(ctx context.Context, in *body[SceneInput]) (*body[model.Scene], error) {
			return answer(s.Create(ctx, in.Body.scene("")))
		})
		huma.Register(api, sceneOp(http.MethodPut, "/{id}", "update-scene", "Replace a scene"),
			func(ctx context.Context, in *struct {
				ItemInput
				Body SceneInput
			}) (*body[model.Scene], error) {
				return answer(s.Update(ctx, in.Body.scene(in.ID)))
			})
		huma.Register(api, sceneOp(http.MethodDelete, "/{id}", "delete-scene", "Delete a scene. Its zones aren't affected"),
			func(ctx context.Context, in *ItemInput) (*struct{}, error) { return nil, s.Delete(ctx, in.ID) })

		capture := sceneOp(http.MethodPost, "/capture", "capture-scene", "Describe what zones do now, to save it as a scene")
		capture.Description = "This saves nothing. Add a name and an icon, and create the scene with the answer."
		huma.Register(api, capture, func(ctx context.Context, in *body[ZonesInput]) (*body[model.SceneDraft], error) {
			return answer(s.Capture(ctx, in.Body.ZoneIDs))
		})

		run := sceneOp(http.MethodPost, "/{id}/run", "run-scene", "Run a scene")
		run.Description = "One undo takes back everything, volumes included. " +
			"A scene without an item turns no zone on, and sets volumes only in zones that are on."
		huma.Register(api, WithConflict(api, run), func(ctx context.Context, in *struct {
			ItemInput
			Body ResolveInput
		}) (*body[Outcome], error) {
			if err := in.Body.check(); err != nil {
				return nil, err
			}
			return outcome(s.Run(context.WithoutCancel(ctx), in.ID, in.Body.Resolve))
		})
	}
}
