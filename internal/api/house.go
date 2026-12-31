package api

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"

	"github.com/ethanpil/yamusi/internal/house"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/player"
	"github.com/ethanpil/yamusi/internal/store"
)

// HouseServices are what the routes for receivers and zones call.
type HouseServices struct {
	Store *store.Store
	House *house.House
	// Player does everything that changes what zones hear, because it looks after the music that they lose.
	Player *player.Player
}

// House registers the routes for receivers and zones.
func House(s HouseServices) Feature {
	return func(api huma.API) {
		r := houseRoutes{HouseServices: s, edits: new(sync.Mutex)}
		r.receiverRoutes(api)
		r.settingRoutes(api)
		r.powerRoutes(api)
		r.soundRoutes(api)
	}
}

type houseRoutes struct {
	HouseServices
	// edits is held from reading settings to saving them, so that no change gets lost.
	edits *sync.Mutex
}

// Icon is the name of a built-in icon in a request.
type Icon string

// Schema implements huma.SchemaProvider.
func (Icon) Schema(huma.Registry) *huma.Schema {
	names := make([]any, len(model.Icons))
	for i, name := range model.Icons {
		names[i] = name
	}
	schema := &huma.Schema{Type: huma.TypeString, Enum: names}
	schema.PrecomputeMessages()
	return schema
}

// ReceiverList holds receivers in an order that never changes.
type ReceiverList struct {
	Items []model.Receiver `json:"items"`
}

// SearchReport is what a search for receivers found.
type SearchReport struct {
	Items []model.Receiver `json:"items" doc:"All known receivers"`
	Added []string         `json:"added" doc:"The IDs of those that are new"`
}

// AddReceiverInput says where a receiver is.
type AddReceiverInput struct {
	Host string `json:"host" minLength:"1" maxLength:"260" doc:"IP address or host name, with a port if it isn't 80"`
}

// ReceiverPatch holds the settings to change. The others stay.
type ReceiverPatch struct {
	Name *string `json:"name,omitempty" maxLength:"60" doc:"Empty for the default, which is the model"`
	Icon *Icon   `json:"icon,omitempty"`
}

func houseOp(tag, method, path, id, summary string) huma.Operation {
	return huma.Operation{OperationID: id, Method: method, Path: path, Summary: summary, Tags: []string{tag}}
}

func receiverOp(method, path, id, summary string) huma.Operation {
	return houseOp("Receivers", method, "/receivers"+path, id, summary)
}

func (s houseRoutes) receiverRoutes(api huma.API) {
	huma.Register(api, receiverOp(http.MethodGet, "", "list-receivers", "List the receivers with their zones and what they do now"),
		func(context.Context, *struct{}) (*body[ReceiverList], error) {
			return &body[ReceiverList]{ReceiverList{Items: s.House.Receivers()}}, nil
		})
	huma.Register(api, receiverOp(http.MethodGet, "/{id}", "get-receiver", "Get a receiver"),
		func(_ context.Context, in *ItemInput) (*body[model.Receiver], error) {
			return answer(s.House.Receiver(in.ID))
		})

	addOp := receiverOp(http.MethodPost, "", "add-receiver", "Add the receiver at an address")
	addOp.Description = "If it is known already, the answer is that receiver. This also brings back one that was removed."
	addOp.DefaultStatus = http.StatusCreated
	huma.Register(api, addOp, func(ctx context.Context, in *body[AddReceiverInput]) (*body[model.Receiver], error) {
		return answer(s.House.Add(ctx, in.Body.Host))
	})

	search := receiverOp(http.MethodPost, "/search", "search-receivers", "Search the network for receivers now")
	search.Description = "This takes a few seconds. It doesn't bring back receivers that were removed: add them by address."
	huma.Register(api, search, func(ctx context.Context, _ *struct{}) (*body[SearchReport], error) {
		known := s.House.Receivers()
		if err := s.House.Search(ctx); err != nil {
			return nil, err
		}
		report := SearchReport{Items: s.House.Receivers(), Added: []string{}}
		for _, r := range report.Items {
			if !slices.ContainsFunc(known, func(old model.Receiver) bool { return old.ID == r.ID }) {
				report.Added = append(report.Added, r.ID)
			}
		}
		return &body[SearchReport]{report}, nil
	})

	huma.Register(api, receiverOp(http.MethodPatch, "/{id}", "update-receiver", "Change a receiver's name or icon"),
		func(ctx context.Context, in *struct {
			ItemInput
			Body ReceiverPatch
		}) (*body[model.Receiver], error) {
			if err := s.updateReceiver(ctx, in.ID, in.Body); err != nil {
				return nil, err
			}
			return answer(s.House.Receiver(in.ID))
		})

	remove := receiverOp(http.MethodDelete, "/{id}", "remove-receiver", "Remove a receiver")
	remove.Description = "Its settings and its places in groups are deleted, and so are groups without any zone left. " +
		"Searches ignore the receiver from then on. It comes back when it is added by address, and at the next start if it is in YAMUSI_RECEIVERS."
	huma.Register(api, remove, func(ctx context.Context, in *ItemInput) (*struct{}, error) {
		if err := s.House.Forget(context.WithoutCancel(ctx), in.ID); err != nil {
			return nil, err
		}
		s.Player.ReceiverRemoved(in.ID)
		return nil, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "get-receiver-art", Method: http.MethodGet, Path: "/receivers/{id}/art",
		Summary:     "Get the cover of what a receiver plays by itself",
		Description: "The `artUrl` of a stream leads here. The answer is 404 if there is no picture.",
		Tags:        []string{"Receivers"},
		Responses:   pictureResponses(api, "image/jpeg", "image/png", "image/gif", "image/webp"),
	}, func(ctx context.Context, in *struct {
		ItemInput
		Version string `query:"v" doc:"Part of the address in artUrl, which changes when the picture does. It selects nothing"`
	}) (*huma.StreamResponse, error) {
		picture, err := s.House.Art(ctx, in.ID)
		if errors.Is(err, store.ErrNotFound) {
			return nil, huma.Error404NotFound("There is no picture.")
		}
		if err != nil {
			return nil, err
		}
		return &huma.StreamResponse{Body: func(ctx huma.Context) {
			r, w := humago.Unwrap(ctx)
			w.Header().Set("Content-Type", picture.Type)
			w.Header().Set("ETag", `"`+picture.Version+`"`)
			w.Header().Set("Cache-Control", "no-store")
			if in.Version == picture.Version {
				// Otherwise, the music changed on the way, and this address belongs to another picture.
				w.Header().Set("Cache-Control", "private, max-age=86400, immutable")
			}
			http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(picture.Data))
		}}, nil
	})
}

// SourceArtURL returns the path of a source's cover on this server, or "" if there is none.
func SourceArtURL(source house.Source) string {
	if source.ArtVersion == "" {
		return ""
	}
	return BasePath + "/receivers/" + source.ReceiverID + "/art?v=" + source.ArtVersion
}

// answer sends a result, or its error.
func answer[T any](value T, err error) (*body[T], error) {
	if err != nil {
		return nil, err
	}
	return &body[T]{value}, nil
}

func (s houseRoutes) updateReceiver(ctx context.Context, id string, patch ReceiverPatch) error {
	s.edits.Lock()
	defer s.edits.Unlock()
	saved, err := s.saved(ctx, id)
	if err != nil {
		return err
	}
	if patch.Name != nil {
		saved.Name = *patch.Name
	}
	if patch.Icon != nil {
		saved.Icon = string(*patch.Icon)
	}
	return s.House.UpdateReceiver(ctx, id, saved.Name, saved.Icon)
}

// saved returns what people chose for a receiver, without the defaults that the house fills in.
func (s houseRoutes) saved(ctx context.Context, receiverID string) (store.Receiver, error) {
	receivers, err := s.Store.Receivers(ctx)
	if err != nil {
		return store.Receiver{}, err
	}
	for _, r := range receivers {
		if r.ID == receiverID {
			return r, nil
		}
	}
	return store.Receiver{}, store.ErrNotFound
}

// ZonePatch holds the settings to change. The others stay.
type ZonePatch struct {
	Name           *string `json:"name,omitempty" maxLength:"60" doc:"Empty for the name in the receiver"`
	MaxVolume      *int    `json:"maxVolume,omitempty" minimum:"1" maximum:"100" doc:"Nothing in yamusi makes the zone louder. A lower value counts from the next change of the volume on"`
	AnnounceVolume *int    `json:"announceVolume,omitempty" minimum:"1" maximum:"100"`
	DoNotDisturb   *bool   `json:"doNotDisturb,omitempty" doc:"Leave the zone out of announcements"`
}

func (p ZonePatch) apply(z *store.ZoneSettings) {
	if p.Name != nil {
		z.Name = *p.Name
	}
	if p.MaxVolume != nil {
		z.MaxVolume = *p.MaxVolume
	}
	if p.AnnounceVolume != nil {
		z.AnnounceVolume = *p.AnnounceVolume
	}
	if p.DoNotDisturb != nil {
		z.DoNotDisturb = *p.DoNotDisturb
	}
}

func zoneOp(method, path, id, summary string) huma.Operation {
	return houseOp("Zones", method, "/zones"+path, id, summary)
}

func (s houseRoutes) settingRoutes(api huma.API) {
	huma.Register(api, zoneOp(http.MethodGet, "/{id}", "get-zone", "Get a zone and what it does now"),
		func(_ context.Context, in *ItemInput) (*body[model.Zone], error) {
			return answer(s.House.Zone(in.ID))
		})
	huma.Register(api, zoneOp(http.MethodPatch, "/{id}", "update-zone", "Change a zone's settings"),
		func(ctx context.Context, in *struct {
			ItemInput
			Body ZonePatch
		}) (*body[model.Zone], error) {
			if err := s.updateZone(ctx, in.ID, in.Body); err != nil {
				return nil, err
			}
			return answer(s.House.Zone(in.ID))
		})
}

func (s houseRoutes) updateZone(ctx context.Context, id string, patch ZonePatch) error {
	s.edits.Lock()
	defer s.edits.Unlock()
	receiverID, _, _ := strings.Cut(id, ".")
	saved, err := s.saved(ctx, receiverID)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(saved.Zones, func(z store.Zone) bool { return z.ID == id })
	if i < 0 {
		return store.ErrNotFound
	}
	settings := saved.Zones[i].ZoneSettings
	patch.apply(&settings)
	return s.House.UpdateZone(ctx, id, settings)
}

// ZonesInput names zones that something is done to together. It belongs in a body.
type ZonesInput struct {
	ZoneIDs []string `json:"zoneIds" minItems:"1" maxItems:"200"`
}

// ResolveInput answers a conflict. It belongs in a body.
type ResolveInput struct {
	Resolve string `json:"resolve,omitempty" maxLength:"10000" doc:"After a conflict, the ID of the chosen option"`
}

// check keeps clients from answering every question in advance, which only automation may do.
func (r ResolveInput) check() error {
	if r.Resolve == house.ResolveAuto {
		return huma.Error422UnprocessableEntity("Choose one of the options in the conflict.")
	}
	return nil
}

// Outcome is what an action did, beyond what the live state shows.
type Outcome struct {
	StreamID string        `json:"streamId,omitempty" doc:"The stream that the zones hear now, if yamusi plays it"`
	UndoID   string        `json:"undoId,omitempty" doc:"Undoes the action, for about 30 seconds. Missing if there is nothing to undo"`
	Failed   []ZoneProblem `json:"failed" doc:"Zones that didn't do what was asked. The others did"`
	Added    bool          `json:"added,omitempty" doc:"The songs were added to a queue that plays. Missing if they play right away"`
	Late     []string      `json:"late" doc:"Zones whose receivers are still linking. They join by themselves"`
	// Superseded is no error: what the newer request asked for is what happens.
	Superseded bool `json:"superseded,omitempty" doc:"A newer request for these zones took over"`
}

// ZoneProblem says why a zone didn't take part.
type ZoneProblem struct {
	ZoneID string `json:"zoneId"`
	Text   string `json:"text"`
}

// outcome translates what the player reports.
func outcome(result *player.Outcome, err error) (*body[Outcome], error) {
	out := Outcome{Failed: []ZoneProblem{}, Late: []string{}}
	if errors.Is(err, house.ErrSuperseded) {
		out.Superseded = true
		return &body[Outcome]{out}, nil
	}
	if err != nil {
		return nil, err
	}
	out.StreamID, out.UndoID, out.Added = result.StreamID, result.UndoID, result.Added
	for _, problem := range result.Failed {
		out.Failed = append(out.Failed, ZoneProblem(problem))
	}
	out.Late = append(out.Late, result.Late...)
	return &body[Outcome]{out}, nil
}

// PowerInput turns zones on or off.
type PowerInput struct {
	On bool `json:"on"`
	ResolveInput
}

// ZonesPowerInput turns several zones on or off.
type ZonesPowerInput struct {
	ZonesInput
	PowerInput
}

// SourceChoice selects an input. The name tells it apart from SourceInput, which is about music folders.
type SourceChoice struct {
	Input string `json:"input" minLength:"1" maxLength:"100" doc:"ID of one of the zone's inputs. Not server, which is for yamusi's own music"`
	ResolveInput
}

// ZonesSourceChoice selects an input that several zones hear together.
type ZonesSourceChoice struct {
	ZonesInput
	SourceChoice
	ReceiverID string `json:"receiverId,omitempty" doc:"Whose input it is. One of that receiver's zones must be among the zones. If empty, yamusi chooses"`
}

// StopInput silences zones.
type StopInput struct {
	ZonesInput
	ResolveInput
}

// These actions go on if the client leaves, because half a change is worse than a whole one. The player
// ends them when yamusi stops.
func (s houseRoutes) powerRoutes(api huma.API) {
	power := func(ctx context.Context, zoneIDs []string, in PowerInput) (*body[Outcome], error) {
		if err := in.check(); err != nil {
			return nil, err
		}
		ctx = context.WithoutCancel(ctx)
		if in.On {
			return outcome(s.Player.PowerOn(ctx, zoneIDs, in.Resolve))
		}
		return outcome(s.Player.Stop(ctx, player.StopRequest{ZoneIDs: zoneIDs, Off: true, Resolve: in.Resolve}))
	}
	huma.Register(api, WithConflict(api, zoneOp(http.MethodPut, "/{id}/power", "set-zone-power", "Turn a zone on or off")),
		func(ctx context.Context, in *struct {
			ItemInput
			Body PowerInput
		}) (*body[Outcome], error) {
			return power(ctx, []string{in.ID}, in.Body)
		})
	huma.Register(api, WithConflict(api, zoneOp(http.MethodPut, "/power", "set-power", "Turn several zones on or off")),
		func(ctx context.Context, in *body[ZonesPowerInput]) (*body[Outcome], error) {
			return power(ctx, in.Body.ZoneIDs, in.Body.PowerInput)
		})
	huma.Register(api, zoneOp(http.MethodPost, "/all-off", "turn-all-off", "Turn off every zone"),
		func(ctx context.Context, _ *struct{}) (*body[Outcome], error) {
			return outcome(s.Player.AllOff(context.WithoutCancel(ctx)))
		})

	stop := zoneOp(http.MethodPost, "/stop", "stop-zones", "Stop what zones hear")
	stop.Description = "This also takes zones off a stream that others go on hearing. Zones stay on where that is possible. Linked zones get their earlier input back, and may play that. Those that yamusi woke are turned off instead."
	huma.Register(api, WithConflict(api, stop), func(ctx context.Context, in *body[StopInput]) (*body[Outcome], error) {
		if err := in.Body.check(); err != nil {
			return nil, err
		}
		return outcome(s.Player.Stop(context.WithoutCancel(ctx), player.StopRequest{ZoneIDs: in.Body.ZoneIDs, Resolve: in.Body.Resolve}))
	})

	choose := func(ctx context.Context, in ZonesSourceChoice) (*body[Outcome], error) {
		if err := in.check(); err != nil {
			return nil, err
		}
		item := model.PlayItem{Kind: "input", ID: in.Input}
		if in.ReceiverID != "" {
			item.ID = in.ReceiverID + "." + in.Input
		}
		return outcome(s.Player.Play(context.WithoutCancel(ctx), player.PlayRequest{ZoneIDs: in.ZoneIDs, Item: item, Resolve: in.Resolve}))
	}
	one := zoneOp(http.MethodPut, "/{id}/input", "set-zone-input", "Select an input in a zone, and turn it on if necessary")
	huma.Register(api, WithConflict(api, one), func(ctx context.Context, in *struct {
		ItemInput
		Body SourceChoice
	}) (*body[Outcome], error) {
		return choose(ctx, ZonesSourceChoice{ZonesInput: ZonesInput{[]string{in.ID}}, SourceChoice: in.Body})
	})
	many := zoneOp(http.MethodPut, "/input", "set-input", "Select an input that several zones hear together, and turn them on if necessary")
	huma.Register(api, WithConflict(api, many), func(ctx context.Context, in *body[ZonesSourceChoice]) (*body[Outcome], error) {
		return choose(ctx, in.Body)
	})
}

// VolumeInput sets a volume.
type VolumeInput struct {
	Volume int `json:"volume" minimum:"0" maximum:"100" doc:"Percent. The maximum of each zone applies"`
}

// ZonesVolumeInput sets the volume of several zones.
type ZonesVolumeInput struct {
	ZonesInput
	VolumeInput
}

// MuteInput mutes zones or ends that.
type MuteInput struct {
	Muted bool `json:"muted"`
}

// ZonesMuteInput mutes several zones or ends that.
type ZonesMuteInput struct {
	ZonesInput
	MuteInput
}

// SleepInput sets a sleep timer.
type SleepInput struct {
	Minutes    int  `json:"minutes" minimum:"0" maximum:"720" doc:"0 ends the timer, or means the end of this song with finishSong"`
	FinishSong bool `json:"finishSong,omitempty" doc:"Zones hear the song to the end that plays when the time is up, for up to 30 more minutes. With 0 minutes, they hear this one to the end, however long it is. If it is paused for 5 minutes or something without an end plays, they go off"`
}

// ZonesSleepInput sets the sleep timer of several zones.
type ZonesSleepInput struct {
	ZonesInput
	SleepInput
}

func (s houseRoutes) soundRoutes(api huma.API) {
	volume := zoneOp(http.MethodPut, "/{id}/volume", "set-zone-volume", "Set the volume of a zone")
	volume.Description = "Sliders can send every step without waiting for the answer. The latest one counts."
	huma.Register(api, volume, func(ctx context.Context, in *struct {
		ItemInput
		Body VolumeInput
	}) (*struct{}, error) {
		return nil, s.House.SetVolume(ctx, in.ID, in.Body.Volume)
	})
	volumes := zoneOp(http.MethodPut, "/volume", "set-volume", "Set the volume of several zones and keep the balance between them")
	volumes.Description = "The loudest zone gets this volume, and the others their share of it. Zones that are off stay as they are."
	huma.Register(api, volumes, func(ctx context.Context, in *body[ZonesVolumeInput]) (*struct{}, error) {
		return nil, s.House.SetVolumes(ctx, in.Body.ZoneIDs, in.Body.Volume)
	})

	huma.Register(api, zoneOp(http.MethodPut, "/{id}/mute", "set-zone-mute", "Mute a zone, or end that"),
		func(ctx context.Context, in *struct {
			ItemInput
			Body MuteInput
		}) (*struct{}, error) {
			return nil, s.House.SetMute(ctx, []string{in.ID}, in.Body.Muted)
		})
	mutes := zoneOp(http.MethodPut, "/mute", "set-mute", "Mute several zones, or end that")
	mutes.Description = "Zones that are off or can't be muted stay as they are."
	huma.Register(api, mutes, func(ctx context.Context, in *body[ZonesMuteInput]) (*struct{}, error) {
		return nil, s.House.SetMute(ctx, in.Body.ZoneIDs, in.Body.Muted)
	})

	huma.Register(api, zoneOp(http.MethodPut, "/{id}/sleep", "set-zone-sleep", "Turn off a zone after a time"),
		func(ctx context.Context, in *struct {
			ItemInput
			Body SleepInput
		}) (*struct{}, error) {
			return nil, s.setSleep(ctx, []string{in.ID}, in.Body)
		})
	huma.Register(api, zoneOp(http.MethodPut, "/sleep", "set-sleep", "Turn off several zones together after a time"),
		func(ctx context.Context, in *body[ZonesSleepInput]) (*struct{}, error) {
			return nil, s.setSleep(ctx, in.Body.ZoneIDs, in.Body.SleepInput)
		})
}

func (s houseRoutes) setSleep(ctx context.Context, zoneIDs []string, in SleepInput) error {
	if in.FinishSong {
		return s.House.SleepAfterSong(ctx, zoneIDs, in.Minutes)
	}
	return s.House.SetSleep(ctx, zoneIDs, in.Minutes)
}
