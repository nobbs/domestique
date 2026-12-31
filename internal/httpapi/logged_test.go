package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

// loggedAnswer serves one request, whose browser may have left already, and
// answers what was logged above Debug.
func loggedAnswer(t *testing.T, handler *Handler, request *http.Request, status int, left bool) string {
	t.Helper()
	output := captureLog(t, slog.LevelInfo)
	ctx, cancel := context.WithCancel(request.Context())
	defer cancel()
	if left {
		cancel()
	}

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request.WithContext(ctx))
	require.Equal(t, status, response.Code, response.Body.String())

	return output.String()
}

// Silence takes both a browser that left and a failure that is nothing but its
// leaving. Either one alone is a fault worth a line.
func TestOnlyAnAbandonedRequestIsNotLoggedAsAFailure(t *testing.T) {
	cancelled := fmt.Errorf("reading: %w", context.Canceled)
	for name, test := range map[string]struct {
		handler func(*testing.T, error) *Handler
		target  string
		path    string
		status  int
	}{
		"place": {
			handler: func(t *testing.T, err error) *Handler {
				t.Helper()

				return placesHandler(t, newFakeSessions(), &fakePlaces{err: err})
			},
			target: reversePath, path: "/v1/places", status: http.StatusBadGateway,
		},
		"weather": {
			handler: func(t *testing.T, err error) *Handler {
				t.Helper()

				return newHandlerWithWeather(t, &fakeWeather{ForecastFunc: func(
					context.Context, []float64, []float64, time.Time, time.Time,
				) ([]WeatherSeries, error) {
					return nil, err
				}})
			},
			target: "/v1/weather?point=50.11,8.68,2026-08-24T06:00:00Z",
			path:   "/v1/weather", status: http.StatusBadGateway,
		},
		"rider": {
			handler: func(t *testing.T, err error) *Handler {
				t.Helper()
				riders := riderState()
				riders.riderSuggestionErr = err

				return riderHandler(t, riders, "rider-a")
			},
			target: riderPath, path: "/v1/settings/rider", status: http.StatusServiceUnavailable,
		},
		"session": {
			handler: func(t *testing.T, err error) *Handler {
				t.Helper()
				sessions := newFakeSessions()
				sessions.verifyErr = err

				return placesHandler(t, sessions, &fakePlaces{})
			},
			target: reversePath, path: "/v1/places", status: http.StatusServiceUnavailable,
		},
	} {
		t.Run(name, func(t *testing.T) {
			answer := func(cause error, left bool) string {
				return loggedAnswer(t, test.handler(t, cause),
					authenticatedRequest(http.MethodGet, test.target), test.status, left)
			}

			assert.Empty(t, answer(cancelled, true), "an abandoned request")
			for when, logged := range map[string]string{
				"a failure after the browser left": answer(errors.New("HTTP 500"), true),
				"a timeout after the browser left": answer(context.DeadlineExceeded, true),
				"a cancellation nobody asked for":  answer(cancelled, false),
				"a failure the browser waits for":  answer(errors.New("HTTP 500"), false),
			} {
				assert.Contains(t, logged, `"level":"ERROR","msg":"request failed"`, when)
				assert.Contains(t, logged, `"path":"`+test.path+`"`, when)
			}
		})
	}
}

func TestAFailedPlaceLookupLogsItsCauseAfterTheBrowserLeft(t *testing.T) {
	handler := placesHandler(t, newFakeSessions(), &fakePlaces{err: errors.New("photon: geocoder error")})

	logged := loggedAnswer(t, handler, authenticatedRequest(http.MethodGet, reversePath), http.StatusBadGateway, true)

	assert.Contains(t, logged, "photon: geocoder error")
}

// A handler that never says why it failed is logged, or a lost save would pass
// in silence.
func TestAFailedSaveIsLoggedAfterTheBrowserLeft(t *testing.T) {
	riders := riderState()
	riders.riderProfileWriteErr = context.Canceled
	request := authenticatedRequestWithBody(http.MethodPut, riderPath, riderSubmission)

	logged := loggedAnswer(t, riderHandler(t, riders, "rider-a"), request, http.StatusServiceUnavailable, true)

	assert.Contains(t, logged, `"level":"ERROR","msg":"request failed"`)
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
