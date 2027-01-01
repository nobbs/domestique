package mywhoosh

import (
	"encoding/json"
	"math"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// rideAlong is an invented ride over the longest road of one built-in world,
// a position about every 20 m, moved by the given metres.
func rideAlong(t *testing.T, roads *Roads, world string, east, north float64) []LonLat {
	t.Helper()
	for index := range roads.worlds {
		if roads.worlds[index].name != world {
			continue
		}
		var longest []LonLat
		for _, line := range roads.worlds[index].lines {
			if len(line) > len(longest) {
				longest = line
			}
		}
		origin := longest[0]
		to := LonLat{origin[0] + east/degreeOfLongitude(origin[1]), origin[1] + north/metresPerDegree}
		points := localPoints(longest, origin)
		var ride []LonLat
		for at := 1; at < len(points); at++ {
			from, until := points[at-1], points[at]
			steps := int(math.Hypot(until.x-from.x, until.y-from.y)/20) + 1
			for step := range steps {
				share := float64(step) / float64(steps)
				ride = append(ride, LonLat{
					to[0] + (from.x+share*(until.x-from.x))/degreeOfLongitude(to[1]),
					to[1] + (from.y+share*(until.y-from.y))/metresPerDegree,
				})
			}
		}

		return ride
	}
	t.Fatalf("no world %q", world)

	return nil
}

// drawn is a made-up line of count positions, at a number of metres from origin.
func drawn(origin LonLat, count int, at func(share float64) point) []LonLat {
	line := make([]LonLat, count)
	for step := range line {
		p := at(float64(step) / float64(count-1))
		line[step] = LonLat{origin[0] + p.x/degreeOfLongitude(origin[1]), origin[1] + p.y/metresPerDegree}
	}

	return line
}

// medianToRoads is how far the ride runs from the roads found under it.
func medianToRoads(ride []LonLat, under WorldRoads) float64 {
	plane := planeOf(under.Lines)

	return plane.median(plane.points(ride), point{})
}

func TestUnderFindsARideWhereItsWorldIs(t *testing.T) {
	t.Parallel()
	roads, err := NewRoads()
	require.NoError(t, err)

	ride := rideAlong(t, roads, "France", 0, 0)
	under, found := roads.Under(ride)
	require.True(t, found)
	assert.Equal(t, "France", under.World)
	assert.Equal(t, roads.worlds[9].lines, under.Lines, "roads already in place are not moved")
}

// Some rides are recorded hundreds of kilometres from the rest of their world,
// at a latitude where a degree of longitude has another length.
func TestUnderMovesTheRoadsToARideRecordedElsewhere(t *testing.T) {
	t.Parallel()
	roads, err := NewRoads()
	require.NoError(t, err)

	ride := rideAlong(t, roads, "France", 310_000, 420_000)
	under, found := roads.Under(ride)
	require.True(t, found)
	assert.Equal(t, "France", under.World)
	assert.Less(t, medianToRoads(ride, under), 10.0)

	again, found := roads.Under(ride)
	require.True(t, found)
	assert.Equal(t, under, again, "the remembered answer is the same one")
}

// A wrong world under a ride would be worse than none.
func TestUnderFindsNoWorldForARideThatFitsNone(t *testing.T) {
	t.Parallel()
	roads, err := NewRoads()
	require.NoError(t, err)

	centre := LonLat{30, 10}
	line := func(at func(share float64) point) []LonLat { return drawn(centre, 1000, at) }
	for name, ride := range map[string][]LonLat{
		"nothing": nil,
		"a stop":  {centre, centre},
		"short":   rideAlong(t, roads, "France", 310_000, 420_000)[:150],
		"straight, which fits several worlds": line(func(share float64) point {
			return point{share * 5000, 0}
		}),
		"a spiral no world has": line(func(share float64) point {
			sin, cos := math.Sincos(share * 8 * math.Pi)

			return point{share * 2500 * cos, share * 2500 * sin}
		}),
	} {
		_, found := roads.Under(ride)
		assert.False(t, found, name)
	}
}

// Laps make a ride long without giving it a shape to know a world by.
func TestUnderFindsNoWorldForLapsOfAShortRoad(t *testing.T) {
	t.Parallel()
	roads, err := NewRoads()
	require.NoError(t, err)

	for _, leg := range []float64{1000, 1500, 2000, 3000} {
		for turn := range 24 {
			sin, cos := math.Sincos(float64(turn) * math.Pi / 24)
			ride := drawn(LonLat{30, 10}, 1000, func(share float64) point {
				_, lap := math.Modf(share * 3)
				along := leg * (1 - math.Abs(2*lap-1))

				return point{along * cos, along * sin}
			})
			_, found := roads.Under(ride)
			assert.False(t, found, "%.0f m legs, turned %d", leg, turn)
		}
	}
}

// snaking is a made-up road whose bends grow tighter, off by the given metres in its bends.
func snaking(off float64) func(share float64) point {
	return func(share float64) point {
		return point{share * 8000, 900*math.Sin(25*share*share) + off*math.Sin(share*80)}
	}
}

func worldsOf(t *testing.T, worlds map[string][][]LonLat) *Roads {
	t.Helper()
	type world struct {
		Name  string     `json:"name"`
		Roads [][]LonLat `json:"roads"`
	}
	var stored []world
	for name, lines := range worlds {
		stored = append(stored, world{name, lines})
	}
	document, err := json.Marshal(stored)
	require.NoError(t, err)
	roads, err := newRoads(document)
	require.NoError(t, err)

	return roads
}

func TestUnderFindsNoWorldWhereAnotherPositionFitsAboutAsWell(t *testing.T) {
	t.Parallel()
	ride := drawn(LonLat{30, 10}, 1000, snaking(0))
	road := drawn(LonLat{50, 20}, 400, snaking(0))

	_, found := worldsOf(t, map[string][][]LonLat{"One": {road}}).Under(ride)
	assert.True(t, found, "a single road of its shape")

	_, found = worldsOf(t, map[string][][]LonLat{
		"One": {road}, "Two": {drawn(LonLat{50, 20}, 400, snaking(14))},
	}).Under(ride)
	assert.False(t, found, "a second world only a few metres farther off")

	_, found = worldsOf(t, map[string][][]LonLat{
		"One": {road, drawn(LonLat{50, 20.03}, 400, snaking(0))},
	}).Under(ride)
	assert.False(t, found, "the same shape twice in one world")
}

// The roads are coarse, so a ride keeps a few metres off them, but no more.
func TestUnderAllowsForCoarseRoads(t *testing.T) {
	t.Parallel()
	roads := worldsOf(t, map[string][][]LonLat{"One": {drawn(LonLat{50, 20}, 400, snaking(0))}})
	for off, want := range map[float64]bool{70: true, 100: false} {
		_, found := roads.Under(drawn(LonLat{50, 20}, 1000, snaking(off)))
		assert.Equal(t, want, found, "%.0f m off in its bends", off)
	}
}

// MyWhoosh World and Endurance Climb share some ground.
func TestUnderPrefersTheNearestOfTwoWorldsInPlace(t *testing.T) {
	t.Parallel()
	ride := drawn(LonLat{50, 20}, 1000, snaking(0))
	worlds := worldsOf(t, map[string][][]LonLat{
		"Near": {drawn(LonLat{50, 20}, 400, snaking(0))},
		"Off":  {drawn(LonLat{50, 20}, 400, snaking(14))},
	})
	for range 2 {
		under, found := worlds.Under(ride)
		require.True(t, found)
		assert.Equal(t, "Near", under.World)
		slices.Reverse(worlds.worlds)
		clear(worlds.fits)
	}
}

func TestUnderForgetsOldAnswersRatherThanGrowing(t *testing.T) {
	t.Parallel()
	roads, err := NewRoads()
	require.NoError(t, err)

	for index := range maxKeptFits + 1 {
		_, found := roads.Under([]LonLat{{0, 0}, {float64(index) * 1e-6, 0}})
		assert.False(t, found)
	}
	assert.Len(t, roads.fits, 1)
}

func TestNewRoadsRefusesADocumentItCannotUse(t *testing.T) {
	t.Parallel()
	for name, document := range map[string]string{
		"no JSON":      `{`,
		"no name":      `[{"roads":[[[1,2],[1,3]]]}]`,
		"no roads":     `[{"name":"Nowhere"}]`,
		"a lone point": `[{"name":"Nowhere","roads":[[[1,2]]]}]`,
	} {
		_, err := newRoads([]byte(document))
		assert.ErrorContains(t, err, "reading the MyWhoosh roads", name)
	}
}

func BenchmarkUnder(b *testing.B) {
	roads, err := NewRoads()
	require.NoError(b, err)
	var ride []LonLat
	for step := range 3600 {
		sin, cos := math.Sincos(float64(step) / 200)
		ride = append(ride, LonLat{30 + 0.03*cos, 10 + 0.03*sin})
	}
	for b.Loop() {
		clear(roads.fits)
		roads.Under(ride)
	}
}
