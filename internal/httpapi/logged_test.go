package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func captureLog(t *testing.T, level slog.Level) *bytes.Buffer {
	t.Helper()
	// Setenv panics in a parallel test, which would see other tests' log lines.
	t.Setenv("DOMESTIQUE_TEST_CAPTURES_LOG", "1")
	var buffer bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buffer, &slog.HandlerOptions{Level: level})))
	t.Cleanup(func() { slog.SetDefault(previous) })

	return &buffer
}

func serveLogged(t *testing.T, target string, status int, took time.Duration) {
	t.Helper()
	clock := time.Date(2026, 9, 5, 12, 0, 0, 0, time.UTC)
	handler := &Handler{now: func() time.Time {
		now := clock
		clock = clock.Add(took)

		return now
	}}
	recorder := httptest.NewRecorder()
	handler.logged(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(status)
	})).ServeHTTP(recorder, httptest.NewRequestWithContext(t.Context(), http.MethodGet, target, http.NoBody))
	require.Equal(t, status, recorder.Code)
}

func TestLoggedReportsFailuresWithoutRouteIDsOrQueries(t *testing.T) {
	output := captureLog(t, slog.LevelInfo)

	serveLogged(t, "/v1/routes/abc123/geometry?token=secret", http.StatusInternalServerError, 0)

	var line map[string]any
	require.NoError(t, json.Unmarshal(output.Bytes(), &line))
	assert.Equal(t, "ERROR", line["level"])
	assert.Equal(t, "request failed", line["msg"])
	assert.Equal(t, "/v1/routes", line["path"])
	assert.InDelta(t, http.StatusInternalServerError, line["status"], 0)
	assert.NotContains(t, output.String(), "abc123")
	assert.NotContains(t, output.String(), "secret")
}

// abandonable serves one request whose dependency fails, with or without the
// browser having given up on it, and answers what was logged above Debug.
func abandonable(t *testing.T, handler *Handler, target string, status int, abandon bool) string {
	t.Helper()
	output := captureLog(t, slog.LevelInfo)
	request := authenticatedRequest(http.MethodGet, target)
	ctx, cancel := context.WithCancel(request.Context())
	defer cancel()
	if abandon {
		cancel()
	}

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request.WithContext(ctx))
	require.Equal(t, status, response.Code, response.Body.String())

	return output.String()
}

// Only the browser giving up is silent. A dependency that timed out also
// reports a context error, and that one is a fault.
func TestAnAbandonedRequestIsNotLoggedAsAFailure(t *testing.T) {
	riders := riderState()
	riders.riderSuggestionErr = context.Canceled
	upstream := errors.New("upstream timed out")
	forecast := &fakeWeather{ForecastFunc: func(
		context.Context, []float64, []float64, time.Time, time.Time,
	) ([]WeatherSeries, error) {
		return nil, upstream
	}}

	for name, test := range map[string]struct {
		handler *Handler
		target  string
		path    string
		cause   string
		status  int
	}{
		"place": {
			handler: placesHandler(t, newFakeSessions(), &fakePlaces{err: upstream}),
			target:  reversePath, path: "/v1/places", cause: upstream.Error(), status: http.StatusBadGateway,
		},
		"weather": {
			handler: newHandlerWithWeather(t, forecast),
			target:  "/v1/weather?point=50.11,8.68,2026-08-24T06:00:00Z",
			path:    "/v1/weather", cause: upstream.Error(), status: http.StatusBadGateway,
		},
		"rider": {
			handler: riderHandler(t, riders, "rider-a"),
			target:  riderPath, path: "/v1/settings/rider", status: http.StatusServiceUnavailable,
		},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Empty(t, abandonable(t, test.handler, test.target, test.status, true), "an abandoned request")

			logged := abandonable(t, test.handler, test.target, test.status, false)
			assert.Contains(t, logged, `"level":"ERROR","msg":"request failed"`)
			assert.Contains(t, logged, `"path":"`+test.path+`"`)
			assert.Contains(t, logged, test.cause)
		})
	}
}

func TestLoggedReportsSlowAnswers(t *testing.T) {
	output := captureLog(t, slog.LevelInfo)

	serveLogged(t, "/v1/status", http.StatusOK, slowRequest+time.Millisecond)

	assert.Contains(t, output.String(), `"msg":"request slow"`)
	assert.Contains(t, output.String(), `"duration_ms":2001`)
}

func TestLoggedKeepsRefusalsAtDebug(t *testing.T) {
	output := captureLog(t, slog.LevelInfo)
	serveLogged(t, "/v1/status", http.StatusUnauthorized, 0)
	assert.Empty(t, output.String(), "a refusal at Info")

	output = captureLog(t, slog.LevelDebug)
	serveLogged(t, "/v1/status", http.StatusForbidden, 0)
	assert.Contains(t, output.String(), `"msg":"request refused"`)
}

func TestLoggedIsSilentOnSuccess(t *testing.T) {
	output := captureLog(t, slog.LevelDebug)

	serveLogged(t, "/healthz", http.StatusOK, time.Millisecond)

	assert.Empty(t, output.String())
}

func TestStatusRecorderKeepsTheFirstStatusLikeNetHTTP(t *testing.T) {
	t.Parallel()

	recorder := &statusRecorder{ResponseWriter: httptest.NewRecorder(), status: http.StatusOK}
	recorder.WriteHeader(http.StatusBadGateway)
	recorder.WriteHeader(http.StatusOK)
	assert.Equal(t, http.StatusBadGateway, recorder.status)

	recorder = &statusRecorder{ResponseWriter: httptest.NewRecorder(), status: http.StatusOK}
	_, err := recorder.Write([]byte("body"))
	require.NoError(t, err)
	recorder.WriteHeader(http.StatusBadGateway)
	assert.Equal(t, http.StatusOK, recorder.status, "a body write commits the implicit 200")
}

func TestStatusRecorderUnwrapsForTheResponseController(t *testing.T) {
	t.Parallel()

	recorder := httptest.NewRecorder()
	assert.Same(t, recorder, (&statusRecorder{ResponseWriter: recorder}).Unwrap())
}

func TestPathClass(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "/", pathClass("/"))
	assert.Equal(t, "/healthz", pathClass("/healthz"))
	assert.Equal(t, "/auth/callback", pathClass("/auth/callback"))
	assert.Equal(t, "/v1/routes", pathClass("/v1/routes/abc/geometry"))
	assert.Equal(t, "/v1/settings", pathClass("/v1/settings"))
	assert.Equal(t, "/v1/settings/rider", pathClass("/v1/settings/rider"))
	assert.Equal(t, "/v1/settings/rider", pathClass("/v1/settings/rider/credentials/zwift"))
	assert.Equal(t, "/v1/settings/sources", pathClass("/v1/settings/sources/veloplanner"))
	assert.Equal(t, "/account/profile", pathClass("/account/profile"))
	assert.Equal(t, "/admin/tasks", pathClass("/admin/tasks"))
	assert.Equal(t, "/routes", pathClass("/routes/abc123/view"))
	assert.Equal(t, "/routes", pathClass("/routes/veloplanner/abc123/view"))
	assert.Equal(t, "/worker", pathClass("/worker/map.js"))
}
