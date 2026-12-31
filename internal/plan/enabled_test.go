package plan

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nobbs/domestique/internal/region"
	"github.com/nobbs/domestique/internal/route"
)

// everywhere is the area of a deployment that limits nothing.
func everywhere() *region.Area { return nil }

// areaOf answers one German state; testGeometry lies in Baden-Württemberg.
func areaOf(t *testing.T, state string) func() *region.Area {
	t.Helper()
	borders, err := region.Load()
	require.NoError(t, err)
	area, unknown := borders.Area([]string{"europe/germany/" + state})
	require.Empty(t, unknown)

	return func() *region.Area { return area }
}

// storedOutside is a plan saved with a turn before Hesse became the only region.
func storedOutside(t *testing.T, state string) (service *Service, router *fakeRouter, created Plan) {
	t.Helper()
	store := newFakeStore()
	router = &fakeRouter{geometry: testGeometry(), turns: []RoutedTurn{{Turn: route.TurnLeft, Index: 1}}}
	before := NewService(store, router, testPace{}, nil, everywhere, fixedNow, sequentialID())
	created, err := before.Create(t.Context(), "Before", Gravel, testWaypoints(), nil, false)
	require.NoError(t, err)
	router.calls = 0

	return NewService(store, router, testPace{}, nil, areaOf(t, state), fixedNow, sequentialID()), router, created
}

func TestReplaceKeepsTheLineOfAPlanOutside(t *testing.T) {
	t.Parallel()
	service, router, created := storedOutside(t, "hessen")

	renamed, err := service.Replace(
		t.Context(), created.ID, created.Version, "After", Gravel, testWaypoints(), nil, false, true,
	)

	require.NoError(t, err)
	assert.Zero(t, router.calls, "routed a plan outside again")
	assert.Equal(t, "After", renamed.Name)
	assert.True(t, renamed.Cues)
	assert.Equal(t, created.Version+1, renamed.Version)
	assert.Equal(t, created.Geometry, renamed.Geometry)
	assert.Equal(t, created.Turns, renamed.Turns)
	assert.Equal(t, created.Progress, renamed.Progress)
	assert.InDelta(t, created.MovingSeconds, renamed.MovingSeconds, 0)
	read, found, err := service.Get(t.Context(), created.ID)
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, "After", read.Name)
	assert.NotEmpty(t, read.Outside, "does not say that the plan lies outside")
	assert.Equal(t, read.Outside, renamed.Outside)
}

func TestReplaceRefusesANewRouteForAPlanOutside(t *testing.T) {
	t.Parallel()
	moved := testWaypoints()
	moved[1].Latitude += 0.01
	for name, change := range map[string]struct {
		profile   Profile
		waypoints []Waypoint
		avoid     []Avoid
	}{
		"waypoints": {profile: Gravel, waypoints: moved},
		"profile":   {profile: Trekking, waypoints: testWaypoints()},
		"avoid": {
			profile: Gravel, waypoints: testWaypoints(),
			avoid: []Avoid{{Longitude: 8.41, Latitude: 49.01, RadiusMetres: 50}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			service, router, created := storedOutside(t, "hessen")
			_, err := service.Replace(
				t.Context(), created.ID, created.Version, "After", change.profile, change.waypoints, change.avoid, false, false,
			)
			requireOutside(t, err, "waypoint 1 is outside the enabled regions")
			assert.Zero(t, router.calls, "asked the router about a place outside")
		})
	}
}

func TestReplaceRoutesAPlanInsideAgain(t *testing.T) {
	t.Parallel()
	service, router, created := storedOutside(t, "baden-wuerttemberg")
	_, err := service.Replace(
		t.Context(), created.ID, created.Version, "After", Gravel, testWaypoints(), nil, true, false,
	)
	require.NoError(t, err)
	assert.Equal(t, 1, router.calls)
}

func TestReplacePublishesNoDraftOutside(t *testing.T) {
	t.Parallel()
	service, _, created := storedOutside(t, "hessen")

	_, err := service.Replace(
		t.Context(), created.ID, created.Version, "After", Gravel, testWaypoints(), nil, true, false,
	)

	requireOutside(t, err, "a draft outside the enabled regions cannot be published")
}

// A published plan stays with its riders until somebody unpublishes it.
func TestReplaceKeepsAPublishedPlanOutsidePublished(t *testing.T) {
	t.Parallel()
	store := newFakeStore()
	router := &fakeRouter{geometry: testGeometry()}
	before := NewService(store, router, testPace{}, nil, everywhere, fixedNow, sequentialID())
	created, err := before.Create(t.Context(), "Before", Gravel, testWaypoints(), nil, false)
	require.NoError(t, err)
	published, err := before.Replace(t.Context(), created.ID, created.Version, "Before", Gravel, testWaypoints(), nil, true, false)
	require.NoError(t, err)

	after := NewService(store, router, testPace{}, nil, areaOf(t, "hessen"), fixedNow, sequentialID())
	renamed, err := after.Replace(t.Context(), created.ID, published.Version, "After", Gravel, testWaypoints(), nil, true, false)

	require.NoError(t, err)
	assert.True(t, renamed.Published)
}

// Every waypoint lies in Hesse; only the routed line, by way of Würzburg, shows
// that the last leg does not.
func TestARouteThatLeavesBetweenTwoWaypointsIsDrawnButNotStored(t *testing.T) {
	t.Parallel()
	frankfurt, fulda, giessen := [2]float64{8.6821, 50.1109}, [2]float64{9.6757, 50.5528}, [2]float64{8.6784, 50.5841}
	wuerzburg := [2]float64{9.9294, 49.7913}
	var waypoints []Waypoint
	for _, at := range [][2]float64{giessen, frankfurt, fulda} {
		waypoints = append(waypoints, Waypoint{Longitude: at[0], Latitude: at[1]})
	}
	var geometry []route.Point
	for _, at := range [][2]float64{giessen, frankfurt, wuerzburg, fulda} {
		geometry = append(geometry, route.Point{Longitude: at[0], Latitude: at[1]})
	}
	router := &fakeRouter{geometry: geometry}
	service := NewService(newFakeStore(), router, nil, nil, areaOf(t, "hessen"), fixedNow, sequentialID())

	preview, err := service.Route(t.Context(), waypoints, Gravel, nil)
	require.NoError(t, err)
	require.Len(t, preview.Outside, 1)
	outside := preview.Outside[0]
	assert.Equal(t, 1, outside.FromWaypoint)
	assert.Equal(t, 2, outside.ToWaypoint)
	assert.Less(t, outside.StartIndex, outside.EndIndex)

	_, err = service.Create(t.Context(), "Detour", Gravel, waypoints, nil, false)
	requireOutside(t, err, "the route leaves the enabled regions between waypoints 2 and 3")
	plans, err := service.List(t.Context())
	require.NoError(t, err)
	assert.Empty(t, plans)

	router.geometry = geometry[:2]
	stored, err := service.Create(t.Context(), "Direct", Gravel, waypoints[:2], nil, false)
	require.NoError(t, err)
	router.geometry = geometry
	_, err = service.Replace(t.Context(), stored.ID, stored.Version, "Detour", Gravel, waypoints, nil, false, false)
	requireOutside(t, err, "the route leaves the enabled regions between waypoints 2 and 3")
	kept, _, err := service.Get(t.Context(), stored.ID)
	require.NoError(t, err)
	assert.Equal(t, "Direct", kept.Name)
}

// The router moves a waypoint to the nearest way, which may lie across the border.
func TestReplaceKeepsTheLineInsideOfAWaypointOutside(t *testing.T) {
	t.Parallel()
	store := newFakeStore()
	router := &fakeRouter{geometry: []route.Point{
		{Longitude: 8.6821, Latitude: 50.1109}, {Longitude: 8.6784, Latitude: 50.5841},
	}}
	waypoints := testWaypoints()
	before := NewService(store, router, nil, nil, everywhere, fixedNow, sequentialID())
	created, err := before.Create(t.Context(), "Before", Gravel, waypoints, nil, false)
	require.NoError(t, err)
	router.calls = 0

	after := NewService(store, router, nil, nil, areaOf(t, "hessen"), fixedNow, sequentialID())
	renamed, err := after.Replace(t.Context(), created.ID, created.Version, "After", Gravel, waypoints, nil, false, false)

	require.NoError(t, err)
	assert.Equal(t, "After", renamed.Name)
	assert.Zero(t, router.calls)
}

func requireOutside(t *testing.T, err error, reason string) {
	t.Helper()
	var outside *OutsideError
	require.ErrorAs(t, err, &outside)
	assert.Equal(t, reason, outside.Reason)
}
