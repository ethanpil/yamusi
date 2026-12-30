package api

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"
)

// shortDeadline makes every deadline for reading short.
type shortDeadline struct{ http.ResponseWriter }

const shortTime = 300 * time.Millisecond

func (w shortDeadline) SetReadDeadline(at time.Time) error {
	if !at.IsZero() {
		at = time.Now().Add(shortTime)
	}
	return http.NewResponseController(w.ResponseWriter).SetReadDeadline(at)
}

// What is made of an upload may take longer than the upload. The deadline for reading must not cancel it: over HTTP/1, Go
// clears the deadline at the end of the body, and over HTTP/2, only the body has one.
func TestSlowWorkAfterAnUpload(t *testing.T) {
	mux := http.NewServeMux()
	api := humago.New(mux, huma.DefaultConfig("Test", "1"))
	content := bytes.Repeat([]byte("x"), 100_000)
	work := func(ctx context.Context, got []byte) {
		if !bytes.Equal(got, content) {
			t.Errorf("got %d bytes", len(got))
		}
		select {
		case <-ctx.Done():
			t.Error("the request was canceled after the upload")
		case <-time.After(3 * shortTime):
		}
	}
	read := func(ctx context.Context, body io.Reader) {
		got, err := io.ReadAll(body)
		if err != nil {
			t.Error(err)
		}
		work(ctx, got)
	}
	huma.Post(api, "/recording", func(ctx context.Context, in *recordingUpload) (*struct{}, error) {
		read(ctx, in.body)
		return nil, nil
	})
	huma.Post(api, "/backup", func(ctx context.Context, in *backupUpload) (*struct{}, error) {
		read(ctx, in.body)
		return nil, nil
	})
	huma.Post(api, "/playlist", func(ctx context.Context, in *ImportInput) (*struct{}, error) {
		work(ctx, in.RawBody)
		return nil, nil
	})
	for major := 1; major <= 2; major++ {
		server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { mux.ServeHTTP(shortDeadline{w}, r) }))
		server.EnableHTTP2 = major == 2
		server.StartTLS()
		defer server.Close()
		for _, path := range []string{"/recording", "/backup", "/playlist"} {
			response, err := server.Client().Post(server.URL+path, "application/octet-stream", bytes.NewReader(content))
			if err != nil {
				t.Fatal(err)
			}
			if response.Body.Close(); response.StatusCode != http.StatusNoContent || response.ProtoMajor != major {
				t.Errorf("%s: %s over %s", path, response.Status, response.Proto)
			}
		}
	}
}
