package api

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/danielgtaylor/huma/v2/sse"

	"github.com/ethanpil/yamusi/internal/model"
)

// collect follows the hub and returns the messages it got so far. Call it in a synctest bubble.
func collect(ctx context.Context, hub *Hub) *[]any {
	var got []any
	go follow(ctx, hub, nil, nil, func(m sse.Message) error {
		got = append(got, m.Data)
		return nil
	})
	return &got
}

func countStates(messages []any) (n int, last string) {
	for _, m := range messages {
		if state, ok := m.(model.State); ok {
			n++
			last = state.Notices[0].Text
		}
	}
	return n, last
}

func TestHubMergesFastChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		var version atomic.Int64
		hub := NewHub(func(context.Context) (model.State, error) {
			return testState(fmt.Sprint(version.Load())), nil
		}, slog.New(slog.DiscardHandler))
		go hub.Run(ctx)
		got := collect(ctx, hub)
		synctest.Wait()
		if n, last := countStates(*got); n != 1 || last != "0" {
			t.Fatalf("a new client got %d states, last %q; want the current one at once", n, last)
		}

		// One second of changes, 100 per second.
		*got = nil
		for range 100 {
			version.Add(1)
			hub.StateChanged()
			hub.Changed("playlists")
			time.Sleep(10 * time.Millisecond)
			synctest.Wait()
		}
		time.Sleep(sendInterval)
		synctest.Wait()
		n, last := countStates(*got)
		if n < 4 || n > 6 {
			t.Errorf("got %d states in a second, want about 5", n)
		}
		if last != "100" {
			t.Errorf("last state = %q, want the newest", last)
		}
		stop()
		synctest.Wait()
	})
}

func TestHubSendsScanProgressToNewClients(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		hub := NewHub(func(context.Context) (model.State, error) { return testState(""), nil }, slog.New(slog.DiscardHandler))
		go hub.Run(ctx)
		hub.Scan(model.ScanProgress{Running: true, Checked: 7})
		synctest.Wait()
		got := collect(ctx, hub)
		synctest.Wait()
		found := false
		for _, m := range *got {
			if scan, ok := m.(model.ScanProgress); ok && scan.Checked == 7 {
				found = true
			}
		}
		if !found {
			t.Errorf("messages = %v", *got)
		}
		if _, ok := (*got)[0].(model.State); !ok {
			t.Errorf("the first message is %T, want the state", (*got)[0])
		}
		stop()
		synctest.Wait()
	})
}

func TestHubRetriesAfterAStateError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		var failing atomic.Bool
		failing.Store(true)
		hub := NewHub(func(context.Context) (model.State, error) {
			if failing.Load() {
				return model.State{}, errors.New("busy")
			}
			return testState("fine"), nil
		}, slog.New(slog.DiscardHandler))
		go hub.Run(ctx)
		got := collect(ctx, hub)
		synctest.Wait()
		failing.Store(false)
		time.Sleep(snapshotRetry)
		synctest.Wait()
		if n, last := countStates(*got); n != 1 || last != "fine" {
			t.Errorf("got %d states, last %q", n, last)
		}
		stop()
		synctest.Wait()
	})
}

func TestSlowClientSkipsToTheNewestState(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		var version atomic.Int64
		hub := NewHub(func(context.Context) (model.State, error) {
			return testState(fmt.Sprint(version.Load())), nil
		}, slog.New(slog.DiscardHandler))
		go hub.Run(ctx)

		release := make(chan struct{})
		var slow []any
		go follow(ctx, hub, nil, nil, func(m sse.Message) error {
			<-release
			slow = append(slow, m.Data)
			return nil
		})
		fast := collect(ctx, hub)
		for range 10 {
			time.Sleep(sendInterval)
			synctest.Wait()
			version.Add(1)
			hub.StateChanged()
			hub.Changed(fmt.Sprint("topic", version.Load()%2))
		}
		time.Sleep(sendInterval)
		synctest.Wait()
		if n, _ := countStates(*fast); n < 10 {
			t.Errorf("a slow client held up the others: they got %d states", n)
		}
		close(release)
		synctest.Wait()
		n, last := countStates(slow)
		if n != 2 || last != "10" {
			t.Errorf("the slow client got %d states, last %q; want the first and the newest", n, last)
		}
		if topics := len(slow) - n; topics != 2 {
			t.Errorf("the slow client got %d topics, want both", topics)
		}
		stop()
		synctest.Wait()
	})
}

func TestFollowEnds(t *testing.T) {
	quiet := func(sse.Message) error { return nil }
	tests := map[string]func(ctx context.Context, hub *Hub){
		"when access is lost": func(ctx context.Context, hub *Hub) {
			ticks := make(chan time.Time, 1)
			ticks <- time.Time{}
			follow(ctx, hub, ticks, func() bool { return false }, quiet)
		},
		"when sending fails": func(ctx context.Context, hub *Hub) {
			follow(ctx, hub, nil, nil, func(sse.Message) error { return errors.New("gone") })
		},
		"when the hub stops": func(_ context.Context, hub *Hub) {
			follow(context.Background(), hub, nil, nil, quiet)
		},
	}
	for name, run := range tests {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, stop := context.WithCancel(t.Context())
				defer stop()
				hub := NewHub(func(context.Context) (model.State, error) { return testState(""), nil }, slog.New(slog.DiscardHandler))
				go hub.Run(ctx)
				time.AfterFunc(time.Minute, stop)
				run(t.Context(), hub) // synctest reports a deadlock if it doesn't return.
				if len(hub.clients) != 0 {
					t.Error("the client is still subscribed")
				}
				stop()
				synctest.Wait()
			})
		})
	}
}

func TestEventsOverHTTP(t *testing.T) {
	for _, protocol := range []string{"HTTP/1.1", "HTTP/2.0"} {
		t.Run(protocol, func(t *testing.T) { testEvents(t, protocol) })
	}
}

func testEvents(t *testing.T, protocol string) {
	timeout := sse.WriteTimeout
	sse.WriteTimeout = 100 * time.Millisecond
	defer func() { sse.WriteTimeout = timeout }()

	h := newHarness(t)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	go h.hub.Run(ctx)
	server := httptest.NewUnstartedServer(h.handler)
	server.EnableHTTP2 = protocol == "HTTP/2.0"
	server.StartTLS()
	defer server.Close()

	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, server.URL+"/api/v1/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.Proto != protocol {
		t.Fatalf("protocol = %q", response.Proto)
	}
	if ct := response.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Errorf("content type = %q", ct)
	}
	if got := response.Header.Get("X-Accel-Buffering"); got != "no" {
		t.Errorf("X-Accel-Buffering = %q", got)
	}

	lines := bufio.NewScanner(response.Body)
	next := func(want string) {
		t.Helper()
		for lines.Scan() {
			if strings.HasPrefix(lines.Text(), want) {
				return
			}
		}
		t.Fatalf("the stream ended before %q: %v", want, lines.Err())
	}
	next("event: state")
	next(`data: {"receivers":[]`)
	time.Sleep(3 * sse.WriteTimeout) // A quiet stream must outlive the time limit for one message.
	h.want(200, h.do("PUT", "/api/v1/settings", `{"scanEvery":"weekly","onlineArt":true,"radioSearch":false}`))
	next("event: changed")
	next(`data: {"topic":"settings"}`)

	time.Sleep(3 * sse.WriteTimeout)
	stop()
	for lines.Scan() { // Ends only if the server ends the stream.
	}
	if err := lines.Err(); err != nil {
		t.Errorf("the stream didn't end cleanly: %v", err)
	}
}
