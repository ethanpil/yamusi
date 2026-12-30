package media

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
)

// errReceiverGone means that the receiver stopped reading.
var errReceiverGone = errors.New("the receiver closed the connection")

// response counts what is sent. Unwrap gives http.ResponseController access to flushing and
// deadlines.
type response struct {
	http.ResponseWriter
	started bool
	failed  bool
	bytes   int64
}

func (r *response) Unwrap() http.ResponseWriter { return r.ResponseWriter }

func (r *response) WriteHeader(status int) {
	r.started = true
	// ServeContent refuses a range after the end by itself.
	r.failed = r.failed || status >= http.StatusBadRequest
	r.ResponseWriter.WriteHeader(status)
}

func (r *response) Write(p []byte) (int, error) {
	r.started = true
	n, err := r.ResponseWriter.Write(p)
	r.bytes += int64(n)
	return n, err
}

// ReadFrom keeps the system's fast path for sending files.
func (r *response) ReadFrom(src io.Reader) (int64, error) {
	r.started = true
	n, err := io.Copy(r.ResponseWriter, src)
	r.bytes += n
	return n, err
}

// complete reports whether everything was sent, as far as the server can know.
func (r *response) complete(ctx context.Context) bool {
	if r.failed {
		return false
	}
	if length, err := strconv.ParseInt(r.Header().Get("Content-Length"), 10, 64); err == nil {
		return r.bytes == length
	}
	return ctx.Err() == nil
}
