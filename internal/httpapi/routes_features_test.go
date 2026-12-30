package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	openapi "github.com/nobbs/domestique/internal/httpapi/contract"
	"github.com/nobbs/domestique/internal/runtimeconfig"
)

// withFeatures sets which areas a built handler's settings switch off.
func withFeatures(t *testing.T, handler *Handler, features runtimeconfig.Features) *Handler {
	t.Helper()
	settings, ok := handler.settings.(*staticSettings)
	require.True(t, ok, "the handler was not built over static settings")
	settings.values.Features = features

	return handler
}

func webUIConfigOf(t *testing.T, handler *Handler) openapi.WebUIConfig {
	t.Helper()
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, authenticatedRequest(http.MethodGet, "/v1/webui/config"))
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var view openapi.WebUIConfig
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &view), "decoding the page configuration")

	return view
}

func TestRidesSwitchedOffAreNotFound(t *testing.T) {
	t.Parallel()

	handler := activityHandler(t, climbState("rider-a"), nonAdminSessions("rider-a"))
	withFeatures(t, handler, runtimeconfig.Features{RidesOff: true})

	for _, path := range []string{
		"/v1/activities",
		"/v1/activities/fitness",
		"/v1/activities/1/track",
		"/v1/activities/1/series/heartRate",
		"/v1/activities/1/splits",
		"/v1/activities/1/heartRateDistribution",
		"/v1/zwift/worlds/1/map",
		"/v1/providers/veloplanner/sourceRoutes/12/routes/1/activities",
	} {
		t.Run(path, func(t *testing.T) {
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, authenticatedRequest(http.MethodGet, path))

			assert.Equal(t, http.StatusNotFound, response.Code, response.Body.String())
		})
	}
}

// The climbs belong to the route, so they outlive the rides over them.
func TestRidesSwitchedOffLeaveTheRoutesClimbsWithoutAttempts(t *testing.T) {
	t.Parallel()

	state := climbState("rider-a")
	handler := activityHandler(t, state, nonAdminSessions("rider-a"))
	withFeatures(t, handler, runtimeconfig.Features{RidesOff: true})

	code, list := getRouteClimbs(t, handler, routeClimbsPath)

	require.Equal(t, http.StatusOK, code)
	require.Len(t, list.Climbs, 1, "the route's climb")
	assert.Empty(t, list.Climbs[0].Attempts, "a ride was served")
	assert.Empty(t, state.climbAttemptsFor, "the attempts were read")
}

func TestAPlannerSwitchedOffIsNotFoundAndNotOffered(t *testing.T) {
	t.Parallel()

	handler := plansHandler(t, newFakeSessions(), &fakePlans{})
	require.NotNil(t, webUIConfigOf(t, handler).Planning, "the planner was not offered to begin with")

	withFeatures(t, handler, runtimeconfig.Features{PlannerOff: true})

	for _, operation := range planOperations() {
		t.Run(operation.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			handler.ServeHTTP(response,
				planRequest(operation.method, operation.path, operation.body, operation.ifMatch))

			assert.Equal(t, http.StatusNotFound, response.Code, response.Body.String())
		})
	}
	view := webUIConfigOf(t, handler)
	assert.Nil(t, view.Planning, "a switched-off planner was offered")
	require.NotNil(t, view.Rides)
	assert.True(t, *view.Rides, "the rides went with the planner")
}

func TestThePageIsToldRidesAreSwitchedOff(t *testing.T) {
	t.Parallel()

	handler := withFeatures(t, newTestHandler(t), runtimeconfig.Features{RidesOff: true})

	view := webUIConfigOf(t, handler)

	require.NotNil(t, view.Rides, "an absent answer reads as on")
	assert.False(t, *view.Rides)
}

func TestTheRouteListServesTheApplicationDocument(t *testing.T) {
	t.Parallel()

	response := httptest.NewRecorder()
	newTestHandler(t).ServeHTTP(response, authenticatedRequest(http.MethodGet, "/routes"))

	assert.Equal(t, http.StatusOK, response.Code, response.Body.String())
}
