package region

import (
	"bytes"
	"compress/gzip"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nobbs/domestique/internal/measure"
)

// synthetic holds four shapes: a square, its overlapping neighbour to the east,
// a square with a hole, and a U open to the north.
const synthetic = `{
	"west": [[[[0,0],[10,0],[10,10],[0,10],[0,0]]]],
	"east": [[[[9,0],[20,0],[20,10],[9,10],[9,0]]]],
	"holed": [[[[0,0],[10,0],[10,10],[0,10],[0,0]],[[4,4],[6,4],[6,6],[4,6],[4,4]]]],
	"notched": [[[[0,0],[10,0],[10,10],[7,10],[7,3],[3,3],[3,10],[0,10],[0,0]]]]
}`

func compressed(t *testing.T, content string) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := gzip.NewWriter(&buffer)
	_, err := writer.Write([]byte(content))
	require.NoError(t, err)
	require.NoError(t, writer.Close())

	return buffer.Bytes()
}

func areaOf(t *testing.T, slugs ...string) *Area {
	t.Helper()
	borders, err := decode(compressed(t, synthetic))
	require.NoError(t, err)
	area, unknown := borders.Area(slugs)
	require.Empty(t, unknown)

	return area
}

func line(points ...[2]float64) []measure.Coordinate {
	coordinates := make([]measure.Coordinate, len(points))
	for index, point := range points {
		coordinates[index] = measure.Coordinate{Longitude: point[0], Latitude: point[1]}
	}

	return coordinates
}

func TestNoRegionsIsUnlimited(t *testing.T) {
	t.Parallel()
	area := areaOf(t)
	_, bounded := area.Bounds()

	assert.True(t, area.Unlimited())
	assert.True(t, (*Area)(nil).Unlimited())
	assert.False(t, bounded)
	assert.True(t, area.Contains(measure.Coordinate{Longitude: 100, Latitude: 50}))
	assert.Empty(t, area.Outside(line([2]float64{100, 50}, [2]float64{-100, -50})))
}

func TestAnUnknownRegionIsLeftOutAndNamed(t *testing.T) {
	t.Parallel()
	borders, err := decode(compressed(t, synthetic))
	require.NoError(t, err)
	area, unknown := borders.Area([]string{"west", "atlantis"})

	assert.Equal(t, []string{"atlantis"}, unknown)
	assert.True(t, area.Contains(measure.Coordinate{Longitude: 5, Latitude: 5}))
	assert.False(t, area.Contains(measure.Coordinate{Longitude: 15, Latitude: 5}))
	assert.False(t, borders.Known("atlantis"))
	assert.True(t, borders.Known("west"))
}

func TestContains(t *testing.T) {
	t.Parallel()
	both := areaOf(t, "west", "east")
	assert.True(t, both.Contains(measure.Coordinate{Longitude: 1, Latitude: 5}))
	assert.True(t, both.Contains(measure.Coordinate{Longitude: 9.5, Latitude: 5}), "the overlap belongs to both")
	assert.True(t, both.Contains(measure.Coordinate{Longitude: 19, Latitude: 5}))
	assert.False(t, both.Contains(measure.Coordinate{Longitude: 21, Latitude: 5}))
	assert.False(t, both.Contains(measure.Coordinate{Longitude: 5, Latitude: 11}))

	holed := areaOf(t, "holed")
	assert.True(t, holed.Contains(measure.Coordinate{Longitude: 3, Latitude: 5}))
	assert.False(t, holed.Contains(measure.Coordinate{Longitude: 5, Latitude: 5}))
}

func TestBoundsSpanEveryRegion(t *testing.T) {
	t.Parallel()
	bounds, bounded := areaOf(t, "west", "east").Bounds()

	assert.True(t, bounded)
	assert.Equal(t, Bounds{West: 0, South: 0, East: 20, North: 10}, bounds)
}

func TestOutsideFindsEachStretch(t *testing.T) {
	t.Parallel()
	west := areaOf(t, "west")

	assert.Empty(t, west.Outside(nil))
	assert.Empty(t, west.Outside(line([2]float64{1, 1})))
	assert.Equal(t, []Stretch{{}}, west.Outside(line([2]float64{11, 1})))
	assert.Empty(t, west.Outside(line([2]float64{1, 1}, [2]float64{9, 9})))
	assert.Equal(t,
		[]Stretch{{StartIndex: 1, EndIndex: 4}, {StartIndex: 5, EndIndex: 6}},
		west.Outside(line(
			[2]float64{1, 1}, [2]float64{9, 1}, [2]float64{12, 1}, [2]float64{12, 5}, [2]float64{9, 5},
			[2]float64{5, 5}, [2]float64{5, 12},
		)),
	)
}

func TestOutsideSeesBetweenTwoPointsInside(t *testing.T) {
	t.Parallel()
	across := line([2]float64{1, 8}, [2]float64{9, 8})

	assert.Equal(t, []Stretch{{StartIndex: 0, EndIndex: 1}}, areaOf(t, "notched").Outside(across))
	assert.Equal(t, []Stretch{{StartIndex: 0, EndIndex: 1}},
		areaOf(t, "holed").Outside(line([2]float64{1, 5}, [2]float64{9, 5})))
	assert.Empty(t, areaOf(t, "notched", "west").Outside(across), "another region fills the gap")
}

func TestOutsideCrossesAnOverlapWithoutAGap(t *testing.T) {
	t.Parallel()
	assert.Empty(t, areaOf(t, "west", "east").Outside(line([2]float64{1, 5}, [2]float64{19, 5})))
}

func TestDecodeRefusesDamagedBorders(t *testing.T) {
	t.Parallel()
	_, err := decode([]byte("not gzip"))
	require.Error(t, err)
	_, err = decode(compressed(t, "not json"))
	require.Error(t, err)
}

func TestThePublishedBordersKnowTheirPlaces(t *testing.T) {
	t.Parallel()
	borders, err := Load()
	require.NoError(t, err)
	hesse, unknown := borders.Area([]string{"europe/germany/hessen"})
	require.Empty(t, unknown)
	mainz := measure.Coordinate{Longitude: 8.2711, Latitude: 49.9999}
	frankfurt := measure.Coordinate{Longitude: 8.6821, Latitude: 50.1109}

	assert.True(t, hesse.Contains(frankfurt))
	assert.False(t, hesse.Contains(mainz))
	assert.Equal(t, []Stretch{{StartIndex: 0, EndIndex: 1}}, hesse.Outside([]measure.Coordinate{frankfurt, mainz}))

	both, unknown := borders.Area([]string{"europe/germany/hessen", "europe/germany/rheinland-pfalz"})
	require.Empty(t, unknown)
	assert.Empty(t, both.Outside([]measure.Coordinate{frankfurt, mainz}), "neighbours leave no gap at their border")
}

func TestAreaOfOnlyUnknownRegionsHoldsNothing(t *testing.T) {
	t.Parallel()
	borders, err := Load()
	require.NoError(t, err)

	area, unknown := borders.Area([]string{"europe/atlantis"})
	assert.Equal(t, []string{"europe/atlantis"}, unknown)
	assert.False(t, area.Unlimited())
	assert.False(t, area.Contains(measure.Coordinate{Longitude: 8.6821, Latitude: 50.1109}))
	assert.Len(t, area.Outside([]measure.Coordinate{{Longitude: 8, Latitude: 50}, {Longitude: 9, Latitude: 50}}), 1)
	_, bounded := area.Bounds()
	assert.False(t, bounded)
}

func TestOutlineAnswersABorderWithItsHoles(t *testing.T) {
	t.Parallel()
	borders, err := decode(compressed(t, synthetic))
	require.NoError(t, err)

	assert.Equal(t, [][][][]float64{{
		{{0, 0}, {10, 0}, {10, 10}, {0, 10}, {0, 0}},
		{{4, 4}, {6, 4}, {6, 6}, {4, 6}, {4, 4}},
	}}, borders.Outline("holed"))
	assert.Empty(t, borders.Outline("atlantis"))
}
