package api

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"
	"github.com/danielgtaylor/huma/v2/sse"

	"github.com/ethanpil/yamusi/internal/model"
)

// heartbeat keeps proxies from closing a quiet stream, finds dead connections, and is how often a
// stream's login is checked again.
const heartbeat = 20 * time.Second

type stateOutput struct{ Body model.State }

func liveRoutes(hub *Hub, a *auth) Feature {
	return func(api huma.API) {
		huma.Register(api, huma.Operation{
			OperationID: "get-state", Method: http.MethodGet, Path: "/state",
			Summary: "Get the live state of all receivers, zones, and streams", Tags: []string{"Live"},
		}, func(ctx context.Context, _ *struct{}) (*stateOutput, error) {
			state, err := hub.snapshot(ctx)
			if err != nil {
				return nil, err
			}
			return &stateOutput{state}, nil
		})

		sse.Register(api, huma.Operation{
			OperationID: "stream-events", Method: http.MethodGet, Path: "/events",
			Summary: "Follow live updates",
			Description: "Server-sent events: `state` holds the whole state after each change, `library` the " +
				"progress of a library check, and `changed` names something to fetch again. The current " +
				"state comes first. Updates are merged to at most 5 per second.",
			Tags:        []string{"Live"},
			Middlewares: huma.Middlewares{unbuffered, withResponse},
		}, map[string]any{
			"state":   model.State{},
			"library": model.ScanProgress{},
			"changed": model.Changed{},
		}, func(ctx context.Context, _ *struct{}, send sse.Sender) {
			ticks := time.NewTicker(heartbeat)
			defer ticks.Stop()
			follow(ctx, hub, ticks.C, func() bool { return a.stillValid(ctx) }, untimed(ctx, send))
		})
	}
}

// unbuffered asks nginx to pass events on right away.
func unbuffered(ctx huma.Context, next func(huma.Context)) {
	ctx.SetHeader("X-Accel-Buffering", "no")
	next(ctx)
}

type responseKey struct{}

// withResponse gives untimed access to the connection, which Huma keeps from stream handlers.
func withResponse(ctx huma.Context, next func(huma.Context)) {
	_, w := humago.Unwrap(ctx)
	next(huma.WithValue(ctx, responseKey{}, http.NewResponseController(w)))
}

// untimed lifts Huma's time limit for a message once the message is sent. Huma leaves the limit
// in place, and HTTP/2 resets the stream when it passes, even if there was nothing to send.
func untimed(ctx context.Context, send sse.Sender) sse.Sender {
	response := ctx.Value(responseKey{}).(*http.ResponseController)
	return func(m sse.Message) error {
		if err := send(m); err != nil {
			return err
		}
		return response.SetWriteDeadline(time.Time{})
	}
}

// follow sends updates to one client until it leaves, falls too far behind, loses its access, or
// the server stops. A client that can't take an update within Huma's write timeout is cut off, and
// starts over with a full state when it connects again.
func follow(ctx context.Context, hub *Hub, ticks <-chan time.Time, stillValid func() bool, send sse.Sender) {
	c := hub.subscribe()
	defer hub.unsubscribe(c)
	for {
		var err error
		select {
		case <-ctx.Done():
			return
		case <-hub.done:
			return
		case <-ticks:
			if !stillValid() {
				return
			}
			err = send.Comment("still here")
		case <-c.wake:
			err = sendAll(send, hub.take(c))
		}
		if err != nil {
			return
		}
	}
}

func sendAll(send sse.Sender, u updates) error {
	if u.state != nil {
		if err := send.Data(*u.state); err != nil {
			return err
		}
	}
	if u.scan != nil {
		if err := send.Data(*u.scan); err != nil {
			return err
		}
	}
	for _, topic := range u.topics {
		if err := send.Data(model.Changed{Topic: topic}); err != nil {
			return err
		}
	}
	return nil
}
