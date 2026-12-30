package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"reflect"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ethanpil/yamusi/internal/announce"
	"github.com/ethanpil/yamusi/internal/house"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/radio"
	"github.com/ethanpil/yamusi/internal/store"
)

const internalProblem = "Yamusi couldn't do that. Try again, or check the server log."

// statusClientClosed is the customary status for a client that left. Nobody receives it, but it
// keeps the access log honest.
const statusClientClosed = 499

func init() {
	// Huma offers these only as package variables. They must be set before any route is
	// registered, and yamusi has one API, so init is the safe place.
	huma.NewErrorWithContext = newError
	// Yamusi sends [] and never null, and clients shouldn't have to handle both.
	huma.DefaultArrayNullable = false
}

// conflictError makes a conflict an HTTP 409 whose body is the conflict itself.
type conflictError struct{ *model.Conflict }

func (conflictError) GetStatus() int { return http.StatusConflict }

// WithConflict documents that an operation can answer with a model.Conflict. Such an operation
// takes a "resolve" field that holds the ID of the chosen option.
func WithConflict(api huma.API, op huma.Operation) huma.Operation {
	schemas := api.OpenAPI().Components.Schemas
	op.Responses = map[string]*huma.Response{
		"409": {
			Description: "The request would change zones that weren't asked for. Repeat it with a choice",
			Content: map[string]*huma.MediaType{
				"application/json": {Schema: schemas.Schema(reflect.TypeFor[model.Conflict](), true, "Conflict")},
			},
		},
		"default": errorResponse(api),
	}
	return op
}

// errorResponse documents ordinary errors. Huma leaves them out when an operation lists responses.
func errorResponse(api huma.API) *huma.Response {
	schema := api.OpenAPI().Components.Schemas.Schema(reflect.TypeFor[huma.ErrorModel](), true, "Error")
	return &huma.Response{
		Description: "Error",
		Content:     map[string]*huma.MediaType{"application/problem+json": {Schema: schema}},
	}
}

// newError replaces Huma's error constructor for everything Huma reports by itself: invalid
// requests, and errors from handlers that carry no status.
func newError(ctx huma.Context, status int, msg string, errs ...error) huma.StatusError {
	if status == http.StatusInternalServerError && len(errs) == 1 {
		return translate(requestLog(ctx), errs[0])
	}
	// These two happen to people who choose the wrong file.
	switch {
	case status == http.StatusRequestEntityTooLarge:
		msg = "This is too big. Choose a smaller file."
	case msg == "request body is required":
		msg = "This is empty. Choose something else."
	}
	problem := huma.NewError(status, msg, errs...)
	if m, ok := problem.(*huma.ErrorModel); ok {
		for _, detail := range m.Errors {
			// Huma echoes the rejected value, which can be a password.
			if detail != nil {
				detail.Value = nil
			}
		}
	}
	return problem
}

// requestLog returns the logger that observe put in the request.
func requestLog(ctx huma.Context) *slog.Logger {
	if ctx == nil {
		return slog.Default()
	}
	op := ctx.Operation()
	return logFrom(ctx.Context()).With("operation", op.OperationID)
}

// translate turns an error from another package into a response that is fit for people.
func translate(log *slog.Logger, err error) huma.StatusError {
	if conflict, ok := errors.AsType[*model.Conflict](err); ok {
		return conflictError{conflict}
	}
	switch {
	case errors.Is(err, house.ErrTesting):
		return huma.NewError(http.StatusLocked, "A receiver test is running. Stop it, or wait until it ends.")
	case errors.Is(err, store.ErrNotFound):
		return huma.Error404NotFound("This was deleted. Reload the page.")
	case errors.Is(err, store.ErrInvalid):
		return huma.Error422UnprocessableEntity(invalidReason(err))
	case errors.Is(err, announce.ErrCutOff):
		return huma.Error400BadRequest("The upload stopped halfway. Try again.")
	case errors.Is(err, radio.ErrUnavailable):
		return huma.Error503ServiceUnavailable("Radio Browser doesn't answer. Try again later.")
	case errors.Is(err, context.Canceled):
		return huma.NewError(statusClientClosed, "The request was canceled.")
	default:
		log.Error("request failed", "error", err)
		return huma.Error500InternalServerError(internalProblem)
	}
}

// invalidReason keeps the part of a store.ErrInvalid that is written for people.
func invalidReason(err error) string {
	_, reason, ok := strings.Cut(err.Error(), store.ErrInvalid.Error()+": ")
	if !ok {
		return "Check what you entered and try again."
	}
	return model.Sentence(reason)
}

// writeProblem sends an error from outside of Huma in the same format.
func writeProblem(w http.ResponseWriter, status int, detail string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	// A failed write means that the client left.
	_ = json.NewEncoder(w).Encode(huma.NewError(status, detail))
}
