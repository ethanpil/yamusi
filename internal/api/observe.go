package api

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strings"
	"time"
)

type logKey struct{}

// logFrom returns the request's logger.
func logFrom(ctx context.Context) *slog.Logger {
	if log, ok := ctx.Value(logKey{}).(*slog.Logger); ok {
		return log
	}
	return slog.Default()
}

// observe logs each request at debug level and turns a panic into an error response, so that one
// broken request can't stop the music.
func observe(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &recorder{ResponseWriter: w}
		log := log.With("method", r.Method, "path", loggedPath(r.URL.Path))
		r = r.WithContext(context.WithValue(r.Context(), logKey{}, log))
		defer func() {
			if cause := recover(); cause != nil {
				recovered(log, rec, cause)
			}
			log.Debug("request", "status", rec.status, "bytes", rec.bytes,
				"duration", time.Since(start), "remote", r.RemoteAddr)
		}()
		next.ServeHTTP(rec, r)
	})
}

// recovered handles a panic. If the response has already begun, it can only be cut off, which
// tells the client that it is incomplete.
func recovered(log *slog.Logger, rec *recorder, cause any) {
	if cause == http.ErrAbortHandler { //nolint:errorlint // A panic value, compared as net/http does.
		panic(cause)
	}
	log.Error("request crashed", "panic", cause, "stack", string(debug.Stack()))
	if rec.status != 0 {
		panic(http.ErrAbortHandler)
	}
	writeProblem(rec, http.StatusInternalServerError, internalProblem)
}

// loggedPath hides media paths, which contain signatures. Query strings are never logged.
func loggedPath(path string) string {
	if strings.HasPrefix(path, "/media/") {
		return "/media/[hidden]"
	}
	return path
}

// recorder notes what was sent. Unwrap gives http.ResponseController and Huma access to flushing
// and deadlines.
type recorder struct {
	http.ResponseWriter
	status int
	bytes  int64
}

func (r *recorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

func (r *recorder) WriteHeader(status int) {
	// 1xx responses are followed by the real one.
	if r.status == 0 && status >= http.StatusOK {
		r.status = status
	}
	r.ResponseWriter.WriteHeader(status)
}

func (r *recorder) Write(p []byte) (int, error) {
	r.begin()
	n, err := r.ResponseWriter.Write(p)
	r.bytes += int64(n)
	return n, err
}

// ReadFrom keeps the system's fast path for sending files, which matters for media.
func (r *recorder) ReadFrom(src io.Reader) (int64, error) {
	r.begin()
	n, err := io.Copy(r.ResponseWriter, src)
	r.bytes += n
	return n, err
}

func (r *recorder) begin() {
	if r.status == 0 {
		r.status = http.StatusOK
	}
}
