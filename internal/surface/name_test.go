package surface

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nobbs/domestique/internal/measure"
)

// namedSource is a waysSource whose ways have names.
type namedSource struct {
	names    map[int64]string
	namesErr error
	waysSource
}

func (s *namedSource) Names(context.Context, []int64) (map[int64]string, error) {
	return s.names, s.namesErr
}

func namedWays(names map[int64]string, generation string, ways ...Way) *namedSource {
	source := &namedSource{names: names}
	source.generation, source.ways = generation, ways

	return source
}

func wayAt(id int64, line ...measure.Coordinate) Way { return Way{ID: id, Line: line} }

func TestWayNamesReadTheWayTheRouteRunsOn(t *testing.T) {
	t.Parallel()
	at := measure.Coordinate{Longitude: 8.4, Latitude: 49}
	east := measure.Coordinate{Longitude: 8.401, Latitude: 49}
	north := measure.Coordinate{Longitude: 8.4, Latitude: 49.001}
	// Two ways cross at the spot; a third runs beside the northbound one.
	source := namedWays(map[int64]string{1: "Kaiserstraße", 2: "Karlstraße", 3: "Nebenweg"}, "g1",
		wayAt(1, measure.Coordinate{Longitude: 8.399, Latitude: 49}, east),
		wayAt(2, measure.Coordinate{Longitude: 8.4, Latitude: 48.999}, north),
		wayAt(3, measure.Coordinate{Longitude: 8.40003, Latitude: 48.999}, measure.Coordinate{Longitude: 8.40003, Latitude: 49.001}),
	)

	names, err := WayNames(t.Context(), source, []Spot{{At: at, Towards: east}, {At: at, Towards: north}})

	require.NoError(t, err)
	assert.Equal(t, []string{"Kaiserstraße", "Karlstraße"}, names)
}

func TestWayNamesLeaveASpotUnnamed(t *testing.T) {
	t.Parallel()
	at := measure.Coordinate{Longitude: 8.4, Latitude: 49}
	spots := []Spot{{At: at, Towards: measure.Coordinate{Longitude: 8.401, Latitude: 49}}}
	named := map[int64]string{0: "Kaiserstraße"}

	beside := roadNorthOf(at, 10)
	beside.ID = 7
	tests := map[string]*namedSource{
		// Within the matcher's reach, but not the way the line is drawn on.
		"beside a named road": namedWays(map[int64]string{7: "Kaiserstraße"}, "g1", beside),
		"on an unnamed track": namedWays(nil, "g1", roadNorthOf(at, 0)),
		"no map built":        namedWays(named, "", roadNorthOf(at, 0)),
	}
	for name, source := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			names, err := WayNames(t.Context(), source, spots)

			require.NoError(t, err)
			assert.Equal(t, []string{""}, names)
		})
	}
}

func TestWayNamesReportAMapThatCannotBeRead(t *testing.T) {
	t.Parallel()
	spots := []Spot{{}}

	source := namedWays(nil, "g1")

	source.namesErr = errors.New("disk")
	_, err := WayNames(t.Context(), source, spots)
	require.Error(t, err, "names")
	source.err = errors.New("disk")
	_, err = WayNames(t.Context(), source, spots)
	require.Error(t, err, "ways")
}
