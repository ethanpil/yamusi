package api

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/player"
)

// Playback registers the routes for playing music, for transport buttons, and for queues. Those that silence
// zones or select inputs are in House.
//
// Every request that changes what is heard names the selected zones. If others would hear the change, the
// answer is a question.
func Playback(p *player.Player) Feature {
	return func(api huma.API) {
		r := playbackRoutes{p}
		r.playRoutes(api)
		r.streamRoutes(api)
		r.queueRoutes(api)
		r.noticeRoutes(api)
	}
}

type playbackRoutes struct{ *player.Player }

// PlayInput asks to play something.
type PlayInput struct {
	ZonesInput
	ResolveInput
	Item model.PlayItem `json:"item"`
	Mode string         `json:"mode,omitempty" enum:"replace,next,end" default:"replace" doc:"replace plays now. next and end add songs to the queue of the zones, or play now if nothing plays there"`
}

// ControlInput is a press of a transport button.
type ControlInput struct {
	ZonesInput
	ResolveInput
	Command  string  `json:"command" enum:"pause,resume,next,previous,seek,jump,shuffle,repeat" doc:"shuffle and repeat go to the next mode of a source that has shuffle or repeat in its stream. Yamusi's own streams have them in the queue"`
	Position float64 `json:"position,omitempty" minimum:"0" doc:"Where to seek to, in seconds"`
	EntryID  string  `json:"entryId,omitempty" doc:"The entry of the queue to jump to"`
}

// JoinInput names the zones to add to a stream.
type JoinInput struct {
	ZonesInput
	ResolveInput
}

// TransferInput names the zones that a stream moves to.
type TransferInput struct {
	ZonesInput
	ResolveInput
	To []string `json:"toZoneIds" minItems:"1" maxItems:"200" doc:"The zones that hear it from now on, also those that hear it already"`
}

// ContinueInput says where to go on with music that gave way.
type ContinueInput struct {
	ZoneIDs []string `json:"zoneIds,omitempty" maxItems:"200" doc:"Empty for the zones it had"`
	ResolveInput
}

func playbackOp(method, path, id, summary string) huma.Operation {
	return houseOp("Playback", method, path, id, summary)
}

// Like the other actions, these go on if the client leaves.
func (p playbackRoutes) playRoutes(api huma.API) {
	play := playbackOp(http.MethodPost, "/play", "play", "Play something in zones, or queue it")
	play.Description = "The answer comes when the zones are ready. Whether the music starts shows in the stream's state and error. " +
		"A song brings the rest of its album along if item is the album, and startTrackId the song."
	huma.Register(api, WithConflict(api, play), func(ctx context.Context, in *body[PlayInput]) (*body[Outcome], error) {
		if err := in.Body.check(); err != nil {
			return nil, err
		}
		return outcome(p.Play(context.WithoutCancel(ctx), player.PlayRequest{
			ZoneIDs: in.Body.ZoneIDs, Item: in.Body.Item, Mode: in.Body.Mode, Resolve: in.Body.Resolve,
		}))
	})

	control := playbackOp(http.MethodPost, "/control", "control", "Pause, resume, skip, or seek in zones")
	control.Description = "The answer comes at once, and the state shows the goal already. " +
		"Resuming where nothing plays goes on with what gave way there last."
	huma.Register(api, WithConflict(api, control), func(ctx context.Context, in *body[ControlInput]) (*body[Outcome], error) {
		if err := in.Body.check(); err != nil {
			return nil, err
		}
		return outcome(p.Control(context.WithoutCancel(ctx), player.ControlRequest{
			ZoneIDs: in.Body.ZoneIDs, Command: in.Body.Command, Position: in.Body.Position, EntryID: in.Body.EntryID,
			Resolve: in.Body.Resolve,
		}))
	})

	undo := playbackOp(http.MethodPost, "/undo/{id}", "undo", "Undo an action")
	undo.Description = "This takes the undoId of an Outcome, once. It puts back power, inputs, links, queue, and position. " +
		"Zones that someone changed since then stay as they are. A change of a queue is undone without touching the music, " +
		"and only as long as nobody changed the songs or shuffle since."
	huma.Register(api, undo, func(ctx context.Context, in *ItemInput) (*body[Outcome], error) {
		return outcome(p.Undo(context.WithoutCancel(ctx), in.ID))
	})
}

func (p playbackRoutes) streamRoutes(api huma.API) {
	join := playbackOp(http.MethodPost, "/streams/{id}/zones", "add-stream-zones", "Add zones to a stream")
	join.Description = "The music goes on without a break where that is possible. To take zones off a stream, stop them."
	huma.Register(api, WithConflict(api, join), func(ctx context.Context, in *struct {
		ItemInput
		Body JoinInput
	}) (*body[Outcome], error) {
		if err := in.Body.check(); err != nil {
			return nil, err
		}
		return outcome(p.Join(context.WithoutCancel(ctx), player.JoinRequest{
			StreamID: in.ID, ZoneIDs: in.Body.ZoneIDs, Resolve: in.Body.Resolve,
		}))
	})

	move := playbackOp(http.MethodPost, "/streams/{id}/move", "move-stream", "Move a stream to other zones")
	move.Description = "The music goes on in toZoneIds, with its queue and position. The zones in zoneIds that hear it now stop, unless they are in toZoneIds. " +
		"If it can't play in any new zone, it stays where it is. Only streams of yamusi can move, and no announcements."
	huma.Register(api, WithConflict(api, move), func(ctx context.Context, in *struct {
		ItemInput
		Body TransferInput
	}) (*body[Outcome], error) {
		if err := in.Body.check(); err != nil {
			return nil, err
		}
		return outcome(p.Transfer(context.WithoutCancel(ctx), player.TransferRequest{
			StreamID: in.ID, ZoneIDs: in.Body.ZoneIDs, To: in.Body.To, Resolve: in.Body.Resolve,
		}))
	})

	resume := playbackOp(http.MethodPost, "/resumable/{id}/resume", "resume-resumable", "Go on with music that gave way")
	huma.Register(api, WithConflict(api, resume), func(ctx context.Context, in *struct {
		ItemInput
		Body ContinueInput
	}) (*body[Outcome], error) {
		if err := in.Body.check(); err != nil {
			return nil, err
		}
		return outcome(p.Resume(context.WithoutCancel(ctx), player.ResumeRequest{
			ID: in.ID, ZoneIDs: in.Body.ZoneIDs, Resolve: in.Body.Resolve,
		}))
	})
	huma.Register(api, playbackOp(http.MethodDelete, "/resumable/{id}", "dismiss-resumable", "Give up music that gave way"),
		func(_ context.Context, in *ItemInput) (*struct{}, error) { return nil, p.Dismiss(in.ID) })
}

// QueuePage is a part of a queue in the order in which it plays.
type QueuePage struct {
	model.Page[model.QueueItem]
	Info model.QueueInfo `json:"info"`
}

// EditInput says for whom a queue changes. It belongs in a body.
type EditInput struct {
	ZonesInput
	ResolveInput
}

// OrderInput changes in which order a queue plays. What is missing stays.
type OrderInput struct {
	EditInput
	Shuffle *bool   `json:"shuffle,omitempty" doc:"The current song stays. Turning it off goes back to the original order"`
	Repeat  *string `json:"repeat,omitempty" enum:"off,all,one"`
}

// MoveInput moves an entry of a queue.
type MoveInput struct {
	EditInput
	EntryID string `json:"entryId" minLength:"1"`
	Before  string `json:"before,omitempty" doc:"The entry to put it in front of. Empty for the end"`
}

// RemoveInput takes entries off a queue.
type RemoveInput struct {
	EditInput
	EntryIDs []string `json:"entryIds" minItems:"1" maxItems:"10000"`
}

// queueEdit is a change of the queue of the stream in the path.
type queueEdit[T any] struct {
	ItemInput
	Body T
}

func (p playbackRoutes) queueRoutes(api huma.API) {
	const path = "/streams/{id}/queue"
	huma.Register(api, playbackOp(http.MethodGet, path, "get-queue", "Get the songs in a stream's queue, played ones included"),
		func(ctx context.Context, in *ItemPageInput) (*body[QueuePage], error) {
			page, info, err := p.Queue(ctx, in.ID, in.in())
			return answer(QueuePage{page, info}, err)
		})

	order := playbackOp(http.MethodPatch, path, "set-queue-order", "Turn shuffle on or off, or change what repeats")
	registerEdit(api, order, func(in OrderInput) EditInput { return in.EditInput }, func(e player.Edit, in OrderInput) (*struct{}, error) {
		if in.Shuffle != nil {
			if err := p.SetShuffle(e, *in.Shuffle); err != nil {
				return nil, err
			}
		}
		if in.Repeat != nil {
			return nil, p.SetRepeat(e, *in.Repeat)
		}
		return nil, nil
	})
	registerEdit(api, playbackOp(http.MethodPost, path+"/move", "move-in-queue", "Move a song in the queue"),
		func(in MoveInput) EditInput { return in.EditInput },
		func(e player.Edit, in MoveInput) (*body[Outcome], error) {
			return outcome(p.Move(e, in.EntryID, in.Before))
		})
	registerEdit(api, playbackOp(http.MethodPost, path+"/remove", "remove-from-queue", "Remove songs from the queue. The current one can only be skipped"),
		func(in RemoveInput) EditInput { return in.EditInput },
		func(e player.Edit, in RemoveInput) (*body[Outcome], error) { return outcome(p.Remove(e, in.EntryIDs)) })
	registerEdit(api, playbackOp(http.MethodPost, path+"/clear", "clear-queue", "Remove everything but the current song from the queue"),
		func(in EditInput) EditInput { return in },
		func(e player.Edit, _ EditInput) (*body[Outcome], error) { return outcome(p.Clear(e)) })
}

// registerEdit adds a route that changes a queue. who returns the part of the body that all of them have.
func registerEdit[T, O any](api huma.API, op huma.Operation, who func(T) EditInput, change func(player.Edit, T) (*O, error)) {
	op.Description = "The answer to a conflict is good for more changes, as long as no other zones hear the queue."
	huma.Register(api, WithConflict(api, op), func(_ context.Context, in *queueEdit[T]) (*O, error) {
		edit := who(in.Body)
		if err := edit.check(); err != nil {
			return nil, err
		}
		return change(player.Edit{StreamID: in.ID, ZoneIDs: edit.ZoneIDs, Resolve: edit.Resolve}, in.Body)
	})
}

func (p playbackRoutes) noticeRoutes(api huma.API) {
	huma.Register(api, playbackOp(http.MethodDelete, "/notices/{id}", "dismiss-notice", "Dismiss a notice"),
		func(_ context.Context, in *ItemInput) (*struct{}, error) { return nil, p.DismissNotice(in.ID) })
	huma.Register(api, playbackOp(http.MethodDelete, "/notices", "dismiss-notices", "Dismiss all notices"),
		func(context.Context, *struct{}) (*struct{}, error) { return nil, p.DismissNotice("") })
}
