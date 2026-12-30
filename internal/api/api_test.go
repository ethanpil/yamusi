package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"golang.org/x/crypto/bcrypt"

	"github.com/ethanpil/yamusi/internal/announce"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/store"
)

const testPassword = "correct horse"

// clock is a time that only tests move.
type clock struct {
	mu sync.Mutex
	at time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(d)
}

// safeBuffer collects logs from several goroutines.
type safeBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *safeBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *safeBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// harness is the whole API on a real database.
type harness struct {
	t       *testing.T
	handler http.Handler
	path    string
	store   *store.Store
	hub     *Hub
	clock   *clock
	logs    *safeBuffer
}

func newHarness(t *testing.T, features ...Feature) *harness {
	t.Helper()
	return newHarnessWith(t, func(*harness) []Feature { return features })
}

// newHarnessWith is for features whose services use the harness's database or hub.
func newHarnessWith(t *testing.T, features func(*harness) []Feature) *harness {
	t.Helper()
	h := &harness{t: t, clock: &clock{at: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}, logs: &safeBuffer{}}
	h.path = filepath.Join(t.TempDir(), store.FileName)
	var err error
	h.store, err = store.Open(t.Context(), h.path, store.WithClock(h.clock.now))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.store.Close() })
	log := slog.New(slog.NewTextHandler(h.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	h.hub = NewHub(func(context.Context) (model.State, error) { return testState(""), nil }, log)
	h.handler, err = New(Options{
		Store: h.store, Log: log, Hub: h.hub, Version: "1.2.3",
		Web: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "web app") }),
		Media: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, "music")
		}),
		Features: features(h),

		AllowedHosts:   []string{"music.example.com"},
		TrustedProxies: []netip.Prefix{netip.MustParsePrefix("198.51.100.0/28"), netip.MustParsePrefix("2001:db8:f::/64")},

		now:      h.clock.now,
		hashCost: bcrypt.MinCost,
	})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func testState(notice string) model.State {
	return model.State{
		Receivers: []model.Receiver{}, Groups: []model.Group{}, Streams: []model.Stream{},
		Resumable: []model.Resumable{}, Notices: []model.Notice{{Text: notice}},
	}
}

// requestOption changes a request before it is sent.
type requestOption func(*http.Request)

func withCookie(c *http.Cookie) requestOption { return func(r *http.Request) { r.AddCookie(c) } }

func withHeader(name, value string) requestOption {
	return func(r *http.Request) { r.Header.Set(name, value) }
}

func withBearer(secret string) requestOption { return withHeader("Authorization", "Bearer "+secret) }

func from(addr string) requestOption { return func(r *http.Request) { r.RemoteAddr = addr } }

func (h *harness) do(method, path, body string, options ...requestOption) *httptest.ResponseRecorder {
	h.t.Helper()
	r := httptest.NewRequestWithContext(h.t.Context(), method, path, strings.NewReader(body))
	r.Host = "yamusi.local:8480"
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	for _, option := range options {
		option(r)
	}
	w := httptest.NewRecorder()
	h.handler.ServeHTTP(w, r)
	return w
}

func (h *harness) want(status int, w *httptest.ResponseRecorder) *httptest.ResponseRecorder {
	h.t.Helper()
	if w.Code != status {
		h.t.Fatalf("got status %d, want %d; body: %s", w.Code, status, w.Body)
	}
	return w
}

func decode[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var value T
	if err := json.Unmarshal(w.Body.Bytes(), &value); err != nil {
		t.Fatalf("decode %q: %v", w.Body, err)
	}
	return value
}

func TestHealthAndFallbacks(t *testing.T) {
	h := newHarness(t)
	if got := h.want(200, h.do("GET", HealthPath, "")).Body.String(); !strings.Contains(got, `"status":"ok"`) {
		t.Errorf("health body = %s", got)
	}
	if got := h.want(200, h.do("GET", "/library", "")).Body.String(); got != "web app" {
		t.Errorf("other paths must reach the web app, got %q", got)
	}
	w := h.want(404, h.do("GET", "/api/v1/nothing", ""))
	if ct := w.Header().Get("Content-Type"); ct != "application/problem+json" {
		t.Errorf("content type = %q", ct)
	}
	if doc := decode[map[string]any](t, h.want(200, h.do("GET", "/api/v1/openapi.json", ""))); doc["openapi"] == nil {
		t.Error("no OpenAPI document")
	}

	if err := h.store.Close(); err != nil {
		t.Fatal(err)
	}
	if w := h.do("GET", HealthPath, ""); w.Code < 500 {
		t.Errorf("health is %d with a broken database", w.Code)
	}
}

func TestErrorTranslation(t *testing.T) {
	conflict := &model.Conflict{Kind: "shared", Title: "Also plays elsewhere", Options: []model.ConflictOption{{ID: "add", Label: "Add", ZoneIDs: []string{"a.main"}}}}
	failures := map[string]error{
		"conflict": errors.Join(errors.New("play"), conflict),
		"missing":  store.ErrNotFound,
		"secret":   errors.New("open /private/path: denied"),
		"cut off":  fmt.Errorf("upload: %w", announce.ErrCutOff),
		"teapot":   huma.Error418Teapot("short and stout"),
	}
	h := newHarness(t, func(api huma.API) {
		huma.Register(api, WithConflict(api, huma.Operation{OperationID: "fail", Method: "GET", Path: "/fail/{how}"}),
			func(_ context.Context, in *struct {
				How string `path:"how"`
			}) (*struct{}, error) {
				if in.How == "panic" {
					panic("kaboom")
				}
				return nil, failures[in.How]
			})
	})

	got := decode[model.Conflict](t, h.want(409, h.do("GET", "/api/v1/fail/conflict", "")))
	if got.Title != conflict.Title || len(got.Options) != 1 || got.Options[0].ID != "add" {
		t.Errorf("conflict body = %+v", got)
	}
	h.want(404, h.do("GET", "/api/v1/fail/missing", ""))
	h.want(418, h.do("GET", "/api/v1/fail/teapot", ""))
	h.want(400, h.do("GET", "/api/v1/fail/cut%20off", "")) // Not 422, because sending the same again can work.

	for _, how := range []string{"secret", "panic"} {
		w := h.want(500, h.do("GET", "/api/v1/fail/"+how, ""))
		if body := w.Body.String(); strings.Contains(body, "private") || strings.Contains(body, "kaboom") {
			t.Errorf("the response leaks the cause: %s", body)
		}
	}
	for _, cause := range []string{"/private/path", "kaboom"} {
		if !strings.Contains(h.logs.String(), cause) {
			t.Errorf("the log lacks %q", cause)
		}
	}

	doc := h.do("GET", "/api/v1/openapi.json", "").Body.String()
	if !strings.Contains(doc, "#/components/schemas/Conflict") {
		t.Error("the conflict response isn't documented")
	}
}

func TestInvalidRequestsDontEchoValues(t *testing.T) {
	h := newHarness(t)
	w := h.want(422, h.do("PUT", "/api/v1/password", `{"new":"short1"}`))
	if strings.Contains(w.Body.String(), "short1") {
		t.Errorf("the response repeats the password: %s", w.Body)
	}
	if problem := decode[huma.ErrorModel](t, w); len(problem.Errors) == 0 || problem.Errors[0].Message == "" {
		t.Errorf("the response doesn't say what is wrong: %s", w.Body)
	}
	w = h.want(422, h.do("POST", "/api/v1/tokens", `{"name":"  "}`))
	if got := decode[huma.ErrorModel](t, w).Detail; got != "Enter a token name." {
		t.Errorf("detail = %q", got)
	}
}

func TestRequestSizeLimit(t *testing.T) {
	h := newHarness(t)
	h.want(413, h.do("POST", "/api/v1/tokens", `{"name":"`+strings.Repeat("x", maxBody)+`"}`))
}

func TestMultipartSizeLimit(t *testing.T) {
	h := newHarness(t, func(api huma.API) {
		huma.Register(api, huma.Operation{OperationID: "upload", Method: "POST", Path: "/upload"},
			func(context.Context, *struct {
				RawBody huma.MultipartFormFiles[struct {
					File huma.FormFile `form:"file" required:"true"`
				}]
			}) (*struct{}, error) {
				return nil, nil
			})
	})
	form := func(size int) string {
		return "--b\r\nContent-Disposition: form-data; name=\"file\"; filename=\"f\"\r\n" +
			"Content-Type: application/octet-stream\r\n\r\n" + strings.Repeat("x", size) + "\r\n--b--\r\n"
	}
	multipart := withHeader("Content-Type", "multipart/form-data; boundary=b")
	h.want(204, h.do("POST", "/api/v1/upload", form(10), multipart))
	if w := h.do("POST", "/api/v1/upload", form(maxBody), multipart); w.Code < 400 {
		t.Errorf("a too large upload got status %d", w.Code)
	}
}

func TestSettings(t *testing.T) {
	h := newHarness(t)
	got := decode[model.Settings](t, h.want(200, h.do("GET", "/api/v1/settings", "")))
	if want := (model.Settings{ScanEvery: "daily", RadioSearch: true}); got != want {
		t.Errorf("default settings = %+v, want %+v", got, want)
	}
	h.want(200, h.do("PUT", "/api/v1/settings", `{"scanEvery":"weekly","onlineArt":true,"radioSearch":false}`))
	got = decode[model.Settings](t, h.do("GET", "/api/v1/settings", ""))
	if want := (model.Settings{ScanEvery: "weekly", OnlineArt: true}); got != want {
		t.Errorf("saved settings = %+v, want %+v", got, want)
	}
	h.want(422, h.do("PUT", "/api/v1/settings", `{"scanEvery":"yearly","onlineArt":true,"radioSearch":false}`))

	h.want(200, h.do("PATCH", "/api/v1/settings", `{"scanEvery":"hourly"}`))
	h.want(200, h.do("PATCH", "/api/v1/settings", `{"onlineArt":false}`))
	got = decode[model.Settings](t, h.want(200, h.do("PATCH", "/api/v1/settings", `{"radioSearch":true}`)))
	if want := (model.Settings{ScanEvery: "hourly", RadioSearch: true}); got != want {
		t.Errorf("settings after three changes = %+v, want %+v", got, want)
	}
	h.want(422, h.do("PATCH", "/api/v1/settings", `{"scanEvery":"yearly"}`))
}

func TestLogsHideSignaturesAndQueries(t *testing.T) {
	h := newHarness(t)
	if got := h.want(200, h.do("GET", "/media/SIGNATURE/track/1", "")).Body.String(); got != "music" {
		t.Errorf("media got %q", got)
	}
	h.do("GET", "/api/v1/settings?token=QUERY", "")
	logs := h.logs.String()
	if strings.Contains(logs, "SIGNATURE") || strings.Contains(logs, "QUERY") {
		t.Errorf("the log leaks secrets:\n%s", logs)
	}
	if !strings.Contains(logs, "path=/api/v1/settings status=200") {
		t.Errorf("the log lacks the request:\n%s", logs)
	}
}

func TestPanicAfterTheResponseBeganCutsItOff(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	server := httptest.NewServer(observe(log, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, strings.Repeat("x", 10_000))
		panic("halfway")
	})))
	defer server.Close()
	response, err := http.Get(server.URL)
	if err != nil {
		return // Also a cut-off response.
	}
	defer response.Body.Close()
	if _, err := io.ReadAll(response.Body); err == nil {
		t.Error("the client can't tell that the response is incomplete")
	}
}

func TestDocumentNeedsNoServices(t *testing.T) {
	document, err := Document()
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Paths map[string]any
	}
	if err := json.Unmarshal(document, &doc); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/v1/session", "/api/v1/login", "/api/v1/logout", "/api/v1/events", "/api/v1/state"} {
		if doc.Paths[path] == nil {
			t.Errorf("%s isn't documented", path)
		}
	}
	if bytes.Contains(document, []byte(`"null"`)) {
		t.Error("the document allows null for a list")
	}
}
