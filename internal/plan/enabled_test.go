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
}

func TestReplaceRoutesWhenTheRoutingChangesOrThePlanIsInside(t *testing.T) {
	t.Parallel()
	moved := testWaypoints()
	moved[1].Latitude += 0.01
	for name, change := range map[string]struct {
		state     string
		profile   Profile
		waypoints []Waypoint
		avoid     []Avoid
	}{
		"inside":    {state: "baden-wuerttemberg", profile: Gravel, waypoints: testWaypoints()},
		"waypoints": {state: "hessen", profile: Gravel, waypoints: moved},
		"profile":   {state: "hessen", profile: Trekking, waypoints: testWaypoints()},
		"avoid": {
			state: "hessen", profile: Gravel, waypoints: testWaypoints(),
			avoid: []Avoid{{Longitude: 8.41, Latitude: 49.01, RadiusMetres: 50}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			service, router, created := storedOutside(t, change.state)
			_, err := service.Replace(
				t.Context(), created.ID, created.Version, "After", change.profile, change.waypoints, change.avoid, false, false,
			)
			require.NoError(t, err)
			assert.Equal(t, 1, router.calls)
		})
	}
}
