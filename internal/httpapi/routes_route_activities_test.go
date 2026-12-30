package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	activities "github.com/nobbs/domestique/internal/activity"
	openapi "github.com/nobbs/domestique/internal/httpapi/contract"
	"github.com/nobbs/domestique/internal/route"
	"github.com/nobbs/domestique/internal/session"
)

func testRouteKey() route.Key {
	return route.NewKey(route.ProviderVeloPlanner, 7, 1)
}

const routeActivitiesPath = "/v1/providers/veloplanner/sourceRoutes/7/routes/1/activities"

// libraryRoute is one route the library holds, so an address under it is a
// route that exists rather than one this fixture never heard of.
func libraryRoute(sourceRouteID int64) route.Summary {
	return route.Summary{
		Provider: route.ProviderVeloPlanner, SourceRouteID: sourceRouteID, StageOrder: 1,
		RouteName: "Alpine loop", SourceRouteName: "Alpine loop", ContentHash: "hash",
		DistanceMetres: 40000, PointCount: 2,
	}
}

// riddenState is one rider's target holding two rides on the route, and another
// rider's target holding one of its own on the same route. Route 9 is in the
// library and has been ridden by nobody.
func riddenState(subject string) *fakeState {
	state := activityState(subject, time.Hour, 2*time.Hour)
	state.summaries = []route.Summary{libraryRoute(7), libraryRoute(8), libraryRoute(9)}
	state.routeMatches = map[string]map[int64]activities.RouteMatch{
		subject: {
			// Both shares clear the gate the matcher applies, so nothing here is a
			// state the service could not have stored.
			1: {
				Key: testRouteKey(), RouteCoverage: 0.98, RideCoverage: 0.95,
				Direction: activities.DirectionReverse,
			},
			2: {Key: route.NewKey(route.ProviderVeloPlanner, 8, 1), RouteCoverage: 0.94, RideCoverage: 0.93},
		},
		"rider-b": {99: {
			Key: testRouteKey(), RouteCoverage: 1, RideCoverage: 1, Direction: activities.DirectionForward,
		}},
	}

	return state
}

func getRouteActivities(t *testing.T, handler *Handler, path string) (int, openapi.RouteActivityList) {
	t.Helper()
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, authenticatedRequest(http.MethodGet, path))
	var list openapi.RouteActivityList
	if response.Code == http.StatusOK {
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &list), "decoding the route activity list")
	}

	return response.Code, list
}

func TestGetRouteActivitiesServesOnlyTheCallersOwnRides(t *testing.T) {
	t.Parallel()

	handler := activityHandler(t, riddenState("rider-a"), nonAdminSessions("rider-a"))

	code, list := getRouteActivities(t, handler, routeActivitiesPath)

	require.Equal(t, http.StatusOK, code)
	require.Len(t, list.Activities, 1, "another rider's ride on this route is not this rider's history")
	assert.Equal(t, "1", string(list.Activities[0].ID))
	assert.InDelta(t, 0.98, list.Activities[0].RouteCoverage, 1e-9)
	assert.InDelta(t, 0.95, list.Activities[0].RideCoverage, 1e-9)
	assert.Equal(t, openapi.RouteRideDirectionReverse, list.Activities[0].Direction,
		"a route's history says which way round each ride went")
}

// A route nobody rode is an empty history, not a missing page: the route exists
// and the answer about it is "none".
func TestGetRouteActivitiesIsEmptyForARouteNobodyRode(t *testing.T) {
	t.Parallel()

	handler := activityHandler(t, riddenState("rider-a"), nonAdminSessions("rider-a"))

	code, list := getRouteActivities(
		t, handler, "/v1/providers/veloplanner/sourceRoutes/9/routes/1/activities")

	require.Equal(t, http.StatusOK, code)
	assert.Empty(t, list.Activities)
}

// An address for a route the library does not hold is missing, as it is on
// every other address under a route. Answering it with an empty history would
// tell a caller a mistyped route had simply never been ridden.
func TestGetRouteActivitiesIsNotFoundForARouteTheLibraryLacks(t *testing.T) {
	t.Parallel()

	handler := activityHandler(t, riddenState("rider-a"), nonAdminSessions("rider-a"))

	code, _ := getRouteActivities(
		t, handler, "/v1/providers/veloplanner/sourceRoutes/404/routes/1/activities")

	assert.Equal(t, http.StatusNotFound, code)
}

// The inventory read is itself a stored read, and a route's history must not be
// served at all when it fails.
func TestGetRouteActivitiesReportsAnUnreadableInventory(t *testing.T) {
	t.Parallel()

	state := riddenState("rider-a")
	state.summariesErr = errors.New("unavailable")
	handler := activityHandler(t, state, nonAdminSessions("rider-a"))

	code, _ := getRouteActivities(t, handler, routeActivitiesPath)

	assert.Equal(t, http.StatusServiceUnavailable, code)
}

// Naming a target the caller may not read is not found rather than forbidden,
// so the surface never confirms which targets exist.
func TestGetRouteActivitiesHidesAnotherRidersTarget(t *testing.T) {
	t.Parallel()

	handler := activityHandler(t, riddenState("rider-a"), nonAdminSessions("rider-a"))

	code, _ := getRouteActivities(t, handler, routeActivitiesPath+"?target=rider-b")

	assert.Equal(t, http.StatusNotFound, code)
}

// An admin reads the target they name, which is how one rider's history of a
// route is read at all from outside their own session.
func TestGetRouteActivitiesLetsAnAdminNameATarget(t *testing.T) {
	t.Parallel()

	sessions := newFakeSessions()
	sessions.identity = session.Identity{Subject: "rider-a", Display: "rider-a", Admin: true}
	handler := activityHandler(t, riddenState("rider-a"), sessions)

	code, list := getRouteActivities(t, handler, routeActivitiesPath+"?target=rider-b")

	require.Equal(t, http.StatusOK, code)
	require.Len(t, list.Activities, 1)
	assert.Equal(t, "99", string(list.Activities[0].ID))
}

func TestGetRouteActivitiesReportsAnUnreadableStore(t *testing.T) {
	t.Parallel()

	state := riddenState("rider-a")
	state.routeRidesErr = errors.New("unavailable")
	handler := activityHandler(t, state, nonAdminSessions("rider-a"))

	code, _ := getRouteActivities(t, handler, routeActivitiesPath)

	assert.Equal(t, http.StatusServiceUnavailable, code)
}

// The match travels with the ride, so a ride page says which route it was
// without a second read.
func TestGetActivitiesCarriesTheRouteEachRideWasRiddenOn(t *testing.T) {
	t.Parallel()

	handler := activityHandler(t, riddenState("rider-a"), nonAdminSessions("rider-a"))

	code, list := getActivities(t, handler, "/v1/activities")

	require.Equal(t, http.StatusOK, code)
	require.Len(t, list.Activities, 2)
	matched := list.Activities[0]
	require.NotNil(t, matched.RouteMatch)
	assert.Equal(t, "veloplanner", matched.RouteMatch.Provider)
	assert.Equal(t, int64(7), matched.RouteMatch.SourceRouteID)
	assert.Equal(t, 1, matched.RouteMatch.StageOrder)
	assert.InDelta(t, 0.98, matched.RouteMatch.RouteCoverage, 1e-9)
	assert.Equal(t, openapi.RouteRideDirectionReverse, matched.RouteMatch.Direction)
}

// A ride on no library route carries no match rather than an empty one.
func TestGetActivitiesOmitsTheMatchForARideOnNoRoute(t *testing.T) {
	t.Parallel()

	state := activityState("rider-a", time.Hour)
	handler := activityHandler(t, state, nonAdminSessions("rider-a"))

	code, list := getActivities(t, handler, "/v1/activities")

	require.Equal(t, http.StatusOK, code)
	require.Len(t, list.Activities, 1)
	assert.Nil(t, list.Activities[0].RouteMatch)
}

func TestGetActivitiesReportsAnUnreadableRouteMatchStore(t *testing.T) {
	t.Parallel()

	state := activityState("rider-a", time.Hour)
	state.routeMatchErr = errors.New("unavailable")
	handler := activityHandler(t, state, nonAdminSessions("rider-a"))

	code, _ := getActivities(t, handler, "/v1/activities")

	assert.Equal(t, http.StatusServiceUnavailable, code)
}

// The served contract refuses a route address that is not numeric before the
// handler is reached, so no store is asked about a route that cannot exist.
func TestGetRouteActivitiesRefusesAMalformedRouteAddress(t *testing.T) {
	t.Parallel()

	handler := activityHandler(t, riddenState("rider-a"), nonAdminSessions("rider-a"))

	code, _ := getRouteActivities(
		t, handler, "/v1/providers/veloplanner/sourceRoutes/not-a-number/routes/1/activities")

	assert.Equal(t, http.StatusBadRequest, code)
}

// Which targets the caller may read is itself a stored read, and a route's
// history must not be served at all when that read fails.
func TestGetRouteActivitiesReportsAnUnreadableTargetList(t *testing.T) {
	t.Parallel()

	state := riddenState("rider-a")
	state.targetErr = errors.New("unavailable")
	handler := activityHandler(t, state, nonAdminSessions("rider-a"))

	code, _ := getRouteActivities(t, handler, routeActivitiesPath)

	assert.Equal(t, http.StatusServiceUnavailable, code)
}

// A caller with no target of their own has ridden nothing, which is an empty
// history rather than a missing route.
func TestGetRouteActivitiesIsEmptyForACallerWithNoTarget(t *testing.T) {
	t.Parallel()

	state := riddenState("rider-a")
	handler := activityHandler(t, state, nonAdminSessions("rider-nobody"))

	code, list := getRouteActivities(t, handler, routeActivitiesPath)

	require.Equal(t, http.StatusOK, code)
	assert.Empty(t, list.Activities)
}

// A route's history reads newest first, as the ride list does. The ids these
// fixtures hand out run the other way, so ordering by them would pass while
// serving the history backwards.
func TestGetRouteActivitiesServesTheNewestRideFirst(t *testing.T) {
	t.Parallel()

	state := riddenState("rider-a")
	// Ride 1 is an hour old and ride 2 two hours old; both were ridden here.
	state.routeMatches["rider-a"][2] = activities.RouteMatch{
		Key: testRouteKey(), RouteCoverage: 0.96, RideCoverage: 0.94,
	}
	handler := activityHandler(t, state, nonAdminSessions("rider-a"))

	code, list := getRouteActivities(t, handler, routeActivitiesPath)

	require.Equal(t, http.StatusOK, code)
	require.Len(t, list.Activities, 2)
	assert.Equal(t, "1", string(list.Activities[0].ID), "the ride an hour old")
	assert.Equal(t, "2", string(list.Activities[1].ID), "then the one two hours old")
}
