package api

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/schedule"
)

type scheduleList struct {
	Items []model.Schedule `json:"items"`
	Now   time.Time        `json:"now" doc:"The server's time in the time zone of the schedules, to show when it differs"`
}

func scheduleOp(method, path, id, summary string) huma.Operation {
	return houseOp("Schedules", method, "/schedules"+path, id, summary)
}

// Schedules registers the routes for schedules.
func Schedules(s *schedule.Service) Feature {
	return func(api huma.API) {
		huma.Register(api, scheduleOp(http.MethodGet, "", "list-schedules", "List the schedules by the time of day"),
			func(ctx context.Context, _ *struct{}) (*body[scheduleList], error) {
				items, err := s.List(ctx)
				return answer(scheduleList{items, s.Now()}, err)
			})
		huma.Register(api, scheduleOp(http.MethodGet, "/{id}", "get-schedule", "Get a schedule"),
			func(ctx context.Context, in *ItemInput) (*body[model.Schedule], error) {
				return answer(s.Get(ctx, in.ID))
			})

		const rules = "A schedule that is on can't overlap with others in the same zones, or in zones that share one network " +
			"player. Announcements can. What plays without an end time counts with its length."
		create := scheduleOp(http.MethodPost, "", "create-schedule", "Save a schedule")
		create.DefaultStatus, create.Description = http.StatusCreated, rules
		huma.Register(api, create, func(ctx context.Context, in *body[model.SchedulePlan]) (*body[model.Schedule], error) {
			return answer(s.Create(ctx, in.Body))
		})
		update := scheduleOp(http.MethodPut, "/{id}", "update-schedule", "Replace a schedule")
		update.Description = rules + " If it runs now, a new end counts at once, and the rest from the next time on."
		huma.Register(api, update, func(ctx context.Context, in *struct {
			ItemInput
			Body model.SchedulePlan
		}) (*body[model.Schedule], error) {
			return answer(s.Update(ctx, in.ID, in.Body))
		})
		huma.Register(api, scheduleOp(http.MethodPatch, "/{id}", "switch-schedule", "Turn a schedule on or off. If it runs now, it goes on until its end"),
			func(ctx context.Context, in *struct {
				ItemInput
				Body struct {
					Enabled bool `json:"enabled"`
				}
			}) (*body[model.Schedule], error) {
				return answer(s.SetEnabled(ctx, in.ID, in.Body.Enabled))
			})
		huma.Register(api, scheduleOp(http.MethodDelete, "/{id}", "delete-schedule", "Delete a schedule. If it runs now, it goes on until its end"),
			func(ctx context.Context, in *ItemInput) (*struct{}, error) { return nil, s.Delete(ctx, in.ID) })

		huma.Register(api, scheduleOp(http.MethodPost, "/{id}/skip", "skip-schedule", "Leave out the next start"),
			func(ctx context.Context, in *ItemInput) (*body[model.Schedule], error) {
				return answer(s.SetSkip(ctx, in.ID, true))
			})
		huma.Register(api, scheduleOp(http.MethodDelete, "/{id}/skip", "unskip-schedule", "Don't leave out the next start"),
			func(ctx context.Context, in *ItemInput) (*body[model.Schedule], error) {
				return answer(s.SetSkip(ctx, in.ID, false))
			})

		run := scheduleOp(http.MethodPost, "/{id}/run", "run-schedule", "Start a schedule now")
		run.Description = "It lasts as long as planned. This also works for a schedule that is off, and doesn't change its next start."
		huma.Register(api, WithConflict(api, run), func(ctx context.Context, in *struct {
			ItemInput
			Body ResolveInput
		}) (*body[Outcome], error) {
			if err := in.Body.check(); err != nil {
				return nil, err
			}
			return outcome(s.RunNow(context.WithoutCancel(ctx), in.ID, in.Body.Resolve))
		})
	}
}
