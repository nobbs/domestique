package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

// slowRequest is how long an answer may take before it is worth a log line.
const slowRequest = 2 * time.Second

// logged reports failed, slow and refused answers. Every other request passes
// in silence: the path is cut to its first two segments so no route ID reaches
// a log, and the query string is never read.
func (h *Handler) logged(next http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		start := h.now()
		recorder := &statusRecorder{ResponseWriter: writer, status: http.StatusOK}
		next.ServeHTTP(recorder, request)
		duration := h.now().Sub(start)

		var level slog.Level
		var message string
		switch {
		case recorder.status >= http.StatusInternalServerError && abandoned(request):
			level, message = slog.LevelDebug, "request abandoned"
		case recorder.status >= http.StatusInternalServerError:
			level, message = slog.LevelError, "request failed"
		case duration > slowRequest:
			level, message = slog.LevelWarn, "request slow"
		case recorder.status == http.StatusUnauthorized || recorder.status == http.StatusForbidden:
			level, message = slog.LevelDebug, "request refused"
		default:
			return
		}
		slog.Log(request.Context(), level, message,
			"method", request.Method,
			"path", pathClass(request.URL.Path),
			"status", recorder.status,
			"duration_ms", duration.Milliseconds(),
		)
	})
}

// abandoned reports a request whose browser is no longer waiting. Whatever then
// failed did so because the request was cancelled, and nobody read the answer.
func abandoned(request *http.Request) bool {
	return errors.Is(request.Context().Err(), context.Canceled)
}

// logFailure reports why a request failed, unless the browser gave up on it.
func logFailure(request *http.Request, message string, err error) {
	if !abandoned(request) {
		slog.Error(message, "error", err)
	}
}

// pathClass is the path with every identifier cut off: the first segment, plus
// the second under the prefixes whose second segment names a resource kind
// rather than an instance, and the third under "/v1/settings", which names a
// section. "/v1/routes/abc/geometry" becomes "/v1/routes"; "/routes/abc/view"
// becomes "/routes".
func pathClass(path string) string {
	segments := strings.SplitN(strings.TrimPrefix(path, "/"), "/", 4)
	keep := 1
	switch segments[0] {
	case "v1", "auth", "oauth", "account", "admin":
		keep = 2
	}
	if strings.HasPrefix(path, "/v1/settings/") {
		keep = 3
	}
	if len(segments) > keep {
		segments = segments[:keep]
	}

	return "/" + strings.Join(segments, "/")
}

// statusRecorder keeps the status net/http honours: the first one written.
type statusRecorder struct {
	http.ResponseWriter
	status  int
	written bool
}

func (r *statusRecorder) WriteHeader(status int) {
	if !r.written {
		r.status, r.written = status, true
	}
	r.ResponseWriter.WriteHeader(status)
}

// Write commits an implicit 200 when no status was written, as net/http does.
func (r *statusRecorder) Write(body []byte) (int, error) {
	r.written = true

	return r.ResponseWriter.Write(body) //nolint:wrapcheck // A pass-through; the caller sees the writer's own error.
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (r *statusRecorder) Unwrap() http.ResponseWriter {
	return r.ResponseWriter
}
