package plan

import (
	"context"
	"testing"

	"github.com/nobbs/domestique/internal/measure"
	"github.com/nobbs/domestique/internal/route"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeNamer answers fixed names and keeps the spots it was asked about.
type fakeNamer struct {
	names []string
	spots []Spot
}

func (n *fakeNamer) WayNames(_ context.Context, spots []Spot) []string {
	n.spots = spots

	return n.names
}

// northward is a line with a vertex every ten metres due north.
func northward(vertices int) []route.Point {
	points := make([]route.Point, vertices)
	for index := range points {
		points[index] = route.Point{Longitude: 8.4, Latitude: 49 + float64(index)*10/111_195}
	}

	return points
}

// metresAlong is how far up northward's line a spot is read.
func metresAlong(spot Spot) float64 {
	return measure.HaversineMetres(measure.Coordinate{Longitude: 8.4, Latitude: 49}, spot.At)
}

func TestCueSpotsReadTheStreetBeyondEachTurn(t *testing.T) {
	t.Parallel()
	cues := []route.Cue{
		{Turn: route.TurnLeft, Metres: 100},
		{Turn: route.TurnRight, Metres: 300},
		{Turn: route.TurnLeft, Metres: 340},
		{Turn: route.TurnRight, Metres: 980},
	}

	spots := cueSpots(northward(101), nil, cues, 1000)

	require.Len(t, spots, 4)
	assert.InDelta(t, 150, metresAlong(spots[0]), 0.5, "fifty metres on")
	assert.InDelta(t, 320, metresAlong(spots[1]), 0.5, "halfway to a turn that comes sooner")
	assert.InDelta(t, 390, metresAlong(spots[2]), 0.5, "fifty metres on again")
	assert.InDelta(t, 990, metresAlong(spots[3]), 0.5, "halfway to the finish")
	for index, spot := range spots {
		assert.Greaterf(t, spot.Towards.Latitude, spot.At.Latitude, "spot %d looks ahead", index)
	}
}

// A cue's distance is on the normalised line, the spot on the engine's.
func TestCueSpotsScaleBackOntoTheEnginesLine(t *testing.T) {
	t.Parallel()
	spots := cueSpots(northward(101), nil, []route.Cue{{Turn: route.TurnLeft, Metres: 200}}, 2000)

	require.Len(t, spots, 1)
	assert.InDelta(t, 150, metresAlong(spots[0]), 0.5)
}

func TestCueSpotsReadPastARoundabout(t *testing.T) {
	t.Parallel()
	round := map[string]string{"highway": "primary", "junction": "roundabout"}
	road := map[string]string{"highway": "primary"}
	// The turn at 300 m enters the second roundabout, reported in two stretches.
	ways := []RoutedWay{
		{EndMetres: 100, Tags: road},
		{EndMetres: 130, Tags: round},
		{EndMetres: 310, Tags: road},
		{EndMetres: 340, Tags: round},
		{EndMetres: 370, Tags: round},
		{EndMetres: 1000, Tags: road},
	}
	at := func(turn route.Turn, ways []RoutedWay) float64 {
		spots := cueSpots(northward(101), ways, []route.Cue{{Turn: turn, Metres: 300}}, 1000)
		require.Len(t, spots, 1)

		return metresAlong(spots[0])
	}

	assert.InDelta(t, 410, at(route.TurnRoundabout, ways), 0.5, "sixty metres round, fifty beyond")
	assert.InDelta(t, 350, at(route.TurnLeft, ways), 0.5, "another turn has no roundabout to pass")
	assert.InDelta(t, 350, at(route.TurnRoundabout, ways[:1]), 0.5, "the engine names no roundabout")
	assert.InDelta(t, 350, at(route.TurnRoundabout, nil), 0.5, "the engine names no ways")
}

func TestSpotAtSurvivesRepeatedVertices(t *testing.T) {
	t.Parallel()
	point := route.Point{Longitude: 8.4, Latitude: 49}

	spot := spotAt([]route.Point{point, point}, []float64{0, 0}, 0)

	assert.Equal(t, Spot{At: point.Coordinate(), Towards: point.Coordinate()}, spot)
}

func namingService(namer WayNamer) *Service {
	router := &fakeRouter{geometry: testGeometry(), turns: []RoutedTurn{{Turn: route.TurnLeft, Index: 1}}}

	return NewService(newFakeStore(), router, testPace{}, namer, everywhere, fixedNow, sequentialID())
}

func TestAPreviewAndASavedPlanNameTheirTurns(t *testing.T) {
	t.Parallel()
	namer := &fakeNamer{names: []string{"Kaiserstraße"}}
	service := namingService(namer)

	previewed, err := service.Route(t.Context(), testWaypoints(), Trekking, nil)
	require.NoError(t, err, "Route()")
	require.Len(t, previewed.Turns, 1)
	assert.Equal(t, "Kaiserstraße", previewed.Turns[0].Name, "previewed")

	created, err := service.Create(t.Context(), "Plan", Trekking, testWaypoints(), nil, true)
	require.NoError(t, err, "Create()")
	require.Len(t, created.Turns, 1)
	assert.Equal(t, "Kaiserstraße", created.Turns[0].Name, "created")
	assert.Len(t, namer.spots, 1, "one spot per turn")

	namer.names = []string{"Karlstraße"}
	replaced, err := service.Replace(t.Context(), created.ID, 1, "Plan", Trekking, testWaypoints(), nil, true, true)
	require.NoError(t, err, "Replace()")
	require.Len(t, replaced.Turns, 1)
	assert.Equal(t, "Karlstraße", replaced.Turns[0].Name, "replaced")
}

func TestTurnsStayUnnamedWithoutNames(t *testing.T) {
	t.Parallel()
	for name, namer := range map[string]WayNamer{
		"no namer":       nil,
		"nothing read":   &fakeNamer{},
		"too many names": &fakeNamer{names: []string{"a", "b"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			created, err := namingService(namer).Create(t.Context(), "Plan", Trekking, testWaypoints(), nil, true)

			require.NoError(t, err, "Create()")
			require.Len(t, created.Turns, 1)
			assert.Empty(t, created.Turns[0].Name)
		})
	}
}
