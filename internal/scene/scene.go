// Package scene looks after scenes: zones with their volumes, and what starts there.
package scene

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/ethanpil/yamusi/internal/house"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/player"
	"github.com/ethanpil/yamusi/internal/store"
)

// Runner is what schedules need of scenes. *Service is one.
type Runner interface {
	// Run does what a scene says. resolve is the ID of the chosen option of an earlier *model.Conflict, or
	// house.ResolveAuto. It leaves the zones in without alone.
	Run(ctx context.Context, id, resolve string, without ...string) (*player.Outcome, error)
	// Zones are the IDs of all zones of a scene, also those that it turns off.
	Zones(ctx context.Context, id string) ([]string, error)
	// Content is what a scene starts, or nil if it leaves the music alone.
	Content(ctx context.Context, id string) (*model.PlayItem, error)
}

var _ Runner = (*Service)(nil)

// Options are what the service needs.
type Options struct {
	Store  *store.Store
	House  *house.House
	Player *player.Player
	// OnChange is called when the list of scenes changed.
	OnChange func()
}

// Service manages scenes. It is safe for concurrent use.
type Service struct{ Options }

// New returns a service.
func New(o Options) *Service { return &Service{o} }

// foundStation starts the IDs of stations that aren't saved. They can't be deleted.
const foundStation = "rb-"

// List returns the scenes in the order they were made.
func (s *Service) List(ctx context.Context) ([]model.Scene, error) {
	scenes, err := s.Store.Scenes(ctx)
	for i := range scenes {
		if err := s.describe(ctx, &scenes[i]); err != nil {
			return nil, err
		}
	}
	return scenes, err
}

// Search returns the scenes whose names match a text, the best first and up to limit, and how many match.
func (s *Service) Search(ctx context.Context, text string, limit int) (model.Page[model.Scene], error) {
	page, err := s.Store.SearchScenes(ctx, text, limit)
	for i := range page.Items {
		if err := s.describe(ctx, &page.Items[i]); err != nil {
			return model.Page[model.Scene]{}, err
		}
	}
	return page, err
}

// Get returns a scene.
func (s *Service) Get(ctx context.Context, id string) (model.Scene, error) {
	scene, err := s.Store.Scene(ctx, id)
	if err == nil {
		err = s.describe(ctx, &scene)
	}
	return scene, err
}

// describe updates the name of the item, if that takes no request to anyone.
func (s *Service) describe(ctx context.Context, scene *model.Scene) error {
	if scene.Item == nil || strings.HasPrefix(scene.Item.ID, foundStation) ||
		slices.Contains([]string{"input", "tuner", "preset"}, scene.Item.Kind) {
		return nil
	}
	name, err := s.Store.ItemName(ctx, *scene.Item)
	switch {
	case errors.Is(err, store.ErrNotFound):
		scene.Missing = true
	case err != nil:
		return err
	default:
		scene.ItemName = name
	}
	return nil
}

// Create saves a new scene and returns it with its ID.
func (s *Service) Create(ctx context.Context, scene model.Scene) (model.Scene, error) {
	if err := s.nameItem(ctx, &scene); err != nil {
		return model.Scene{}, err
	}
	if err := s.checkZones(ctx, scene); err != nil {
		return model.Scene{}, err
	}
	scene, err := s.Store.CreateScene(ctx, scene)
	return scene, s.tell(err)
}

// Update replaces a scene. Its item may be gone if it was in there before.
func (s *Service) Update(ctx context.Context, scene model.Scene) (model.Scene, error) {
	old, err := s.Store.Scene(ctx, scene.ID)
	if err != nil {
		return model.Scene{}, err
	}
	sameItem := scene.Item != nil && old.Item != nil && *scene.Item == *old.Item
	if sameItem {
		scene.ItemName = old.ItemName
	} else if err := s.nameItem(ctx, &scene); err != nil {
		return model.Scene{}, err
	}
	if !sameItem || !slices.Equal(playsIn(scene), playsIn(old)) { // Older scenes can still be renamed.
		if err := s.checkZones(ctx, scene); err != nil {
			return model.Scene{}, err
		}
	}
	if scene, err = s.Store.UpdateScene(ctx, scene); err == nil {
		err = s.describe(ctx, &scene)
	}
	return scene, s.tell(err)
}

// Delete deletes a scene.
func (s *Service) Delete(ctx context.Context, id string) error {
	return s.tell(s.Store.DeleteScene(ctx, id))
}

func (s *Service) tell(err error) error {
	if err == nil {
		s.OnChange()
	}
	return err
}

func (s *Service) nameItem(ctx context.Context, scene *model.Scene) (err error) {
	scene.ItemName, scene.Missing = "", false
	if scene.Item == nil {
		return nil
	}
	scene.ItemName, err = s.Player.Name(ctx, *scene.Item)
	if errors.Is(err, store.ErrNotFound) {
		return errGone
	}
	return err
}

// checkZones returns an error if zones can never hear what a scene plays.
func (s *Service) checkZones(ctx context.Context, scene model.Scene) error {
	if scene.Item == nil {
		return nil
	}
	return s.Player.CheckZones(ctx, *scene.Item, scene.ItemName, playsIn(scene))
}

// playsIn returns the zones that a scene doesn't turn off, in an order that doesn't depend on the scene's.
func playsIn(scene model.Scene) []string {
	var ids []string
	for _, z := range scene.Zones {
		if !z.Off {
			ids = append(ids, z.ZoneID)
		}
	}
	slices.Sort(ids)
	return ids
}

var errGone = fmt.Errorf("find what a scene plays: %w: this music was deleted. Choose something else", store.ErrInvalid)

// Capture describes what zones do now, to save it as a scene.
func (s *Service) Capture(ctx context.Context, zoneIDs []string) (model.SceneDraft, error) {
	draft := model.SceneDraft{Zones: []model.SceneZone{}}
	var on []string
	for _, id := range zoneIDs {
		zone, err := s.House.Zone(id)
		if err != nil {
			return draft, err
		}
		receiver, err := s.House.Receiver(zone.ReceiverID)
		if err != nil {
			return draft, err
		}
		if !receiver.Online {
			return draft, fmt.Errorf("save zones as a scene: %w: %s doesn't answer. Check its power and network", store.ErrInvalid, model.Isolated(receiver.Name))
		}
		one := model.SceneZone{ZoneID: id, Off: !zone.Power}
		if zone.Power {
			on = append(on, id)
			if slices.Contains(zone.Features, model.FeatureVolume) {
				one.Volume = &zone.Volume
			}
		}
		draft.Zones = append(draft.Zones, one)
	}
	if len(on) == 0 {
		return draft, nil
	}
	playing, err := s.Player.Current(ctx, on)
	switch {
	case err != nil || len(playing) == 0:
		return draft, err
	case len(playing) > 1:
		draft.Problem = "These zones play different things. Choose what to play."
	case playing[0].Item == nil:
		draft.Problem = "Scenes can't start " + model.Isolated(playing[0].Name) + ". Choose something else."
	default:
		draft.Item, draft.ItemName = playing[0].Item, playing[0].Name
	}
	return draft, nil
}

// Run turns zones off, starts the content in the others, and sets volumes. It asks before it changes anything. It
// leaves the zones in without alone.
func (s *Service) Run(ctx context.Context, id, resolve string, without ...string) (*player.Outcome, error) {
	scene, err := s.Store.Scene(ctx, id)
	if err != nil {
		return nil, err
	}
	var on, off []string
	volumes := map[string]int{}
	for _, z := range scene.Zones {
		if slices.Contains(without, z.ZoneID) {
			continue
		}
		if z.Off {
			off = append(off, z.ZoneID)
			continue
		}
		on = append(on, z.ZoneID)
		if z.Volume != nil {
			volumes[z.ZoneID] = *z.Volume
		}
	}
	if scene.Item == nil || len(on) == 0 && len(without) > 0 {
		return s.Player.Arrange(ctx, player.ArrangeRequest{Off: off, Volumes: volumes, Resolve: resolve})
	}
	if len(on) == 0 { // Their receiver was removed.
		return nil, fmt.Errorf("run a scene: %w: this scene has no zone to play in. Choose one", store.ErrInvalid)
	}
	out, err := s.Player.Play(ctx, player.PlayRequest{ZoneIDs: on, Off: off, Volumes: volumes, Item: *scene.Item, Resolve: resolve})
	if errors.Is(err, store.ErrNotFound) {
		if _, nameErr := s.Player.Name(ctx, *scene.Item); errors.Is(nameErr, store.ErrNotFound) {
			return nil, errGone
		}
	}
	return out, err
}

// Zones implements Runner.
func (s *Service) Zones(ctx context.Context, id string) ([]string, error) {
	scene, err := s.Store.Scene(ctx, id)
	ids := make([]string, len(scene.Zones))
	for i, z := range scene.Zones {
		ids[i] = z.ZoneID
	}
	return ids, err
}

// Content implements Runner.
func (s *Service) Content(ctx context.Context, id string) (*model.PlayItem, error) {
	scene, err := s.Store.Scene(ctx, id)
	return scene.Item, err
}
