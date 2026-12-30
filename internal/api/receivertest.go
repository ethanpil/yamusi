package api

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/receivertest"
)

func testOp(method, path, id, summary string) huma.Operation {
	return houseOp("Receiver test", method, "/receiver-test"+path, id, summary)
}

// ReceiverTest registers the routes for the receiver test.
func ReceiverTest(s *receivertest.Service) Feature {
	return func(api huma.API) {
		get := testOp(http.MethodGet, "", "get-receiver-test", "Get the receiver test that runs, or the last one")
		get.Description = "Each change is announced as a changed event with the topic receiver-test."
		huma.Register(api, get, func(context.Context, *struct{}) (*body[model.ReceiverTest], error) { return answer(s.Now(), nil) })

		start := testOp(http.MethodPost, "", "start-receiver-test", "Test all receivers that are online")
		start.Description = "This stops the music and takes some minutes. It plays quiet beeps and changes inputs, volumes, and links, then puts " +
			"everything back. Until it ends, other requests that control zones get status 423. Queues can be resumed afterward."
		huma.Register(api, start, func(_ context.Context, in *struct {
			Body struct {
				Unattended bool `json:"unattended,omitempty" doc:"Ask nothing, because nobody can listen"`
			}
		}) (*body[model.ReceiverTest], error) {
			return answer(s.Start(in.Body.Unattended)) //nolint:contextcheck // The test outlives the request.
		})

		stop := testOp(http.MethodDelete, "", "stop-receiver-test", "Stop the receiver test")
		stop.Description = "The test then puts everything back, which can take a minute. Without a test, this does nothing."
		huma.Register(api, stop, func(context.Context, *struct{}) (*struct{}, error) {
			s.Stop()
			return nil, nil
		})

		reply := testOp(http.MethodPost, "/answer", "answer-receiver-test", "Answer the question of a receiver test")
		reply.Description = "An answer that comes too late does nothing. With nobody, the test asks no more."
		huma.Register(api, reply, func(_ context.Context, in *struct {
			Body struct {
				QuestionID string `json:"questionId" minLength:"1" maxLength:"100"`
				Answer     string `json:"answer" enum:"yes,no,nobody"`
			}
		}) (*struct{}, error) {
			s.Answer(in.Body.QuestionID, in.Body.Answer)
			return nil, nil
		})
	}
}
