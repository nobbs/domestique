package main

import (
	"context"
	"errors"
	"os"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nobbs/domestique/internal/measure"
	"github.com/nobbs/domestique/internal/osmindex"
	"github.com/nobbs/domestique/internal/region"
	"github.com/nobbs/domestique/internal/route"
	"github.com/nobbs/domestique/internal/runtimeconfig"
	"github.com/nobbs/domestique/internal/surface"
)

func TestEnabledRegionsFollowTheSetting(t *testing.T) {
	t.Parallel()
	frankfurt := measure.Coordinate{Longitude: 8.6821, Latitude: 50.1109}
	munich := measure.Coordinate{Longitude: 11.5755, Latitude: 48.1374}
	var values runtimeconfig.Values
	regions := newEnabledRegions(region.Load, func() []string { return values.Surface.Regions })

	assert.True(t, regions.current().Unlimited(), "no region chosen limits nothing")

	values.Surface.Regions = []string{"europe/germany/hessen"}
	assert.True(t, regions.current().Contains(frankfurt))
	assert.False(t, regions.current().Contains(munich))
	joined := regions.current()
	assert.Same(t, joined, regions.current(), "an unchanged setting is not joined again")

	values.Surface.Regions = []string{"europe/germany/hessen", "europe/germany/bayern", "europe/atlantis"}
	assert.True(t, regions.current().Contains(munich))
	assert.False(t, regions.current().Contains(measure.Coordinate{}), "an unknown region does not lift the limit")

	// The settings list once offered this borough, which Geofabrik's index no longer has.
	values.Surface.Regions = []string{"europe/united-kingdom/england/london/enfield"}
	assert.False(t, regions.current().Unlimited(), "a setting of regions without a border is not an empty one")
	assert.False(t, regions.current().Contains(frankfurt))

	values.Surface.Regions = nil
	assert.True(t, regions.current().Unlimited(), "clearing the setting lifts the limit")
}

func TestEnabledRegionsWithoutBordersHoldNothing(t *testing.T) {
	t.Parallel()
	var values runtimeconfig.Values
	values.Surface.Regions = []string{"europe/germany/hessen"}
	regions := newEnabledRegions(
		func() (*region.Borders, error) { return nil, errors.New("damaged") },
		func() []string { return values.Surface.Regions },
	)

	assert.False(t, regions.current().Unlimited())
	assert.False(t, regions.current().Contains(measure.Coordinate{Longitude: 8.6821, Latitude: 50.1109}))
}

// What a map covers is decided by its build: the setting may name a region
// again, or none at all, long before an index follows it.
func TestSurfaceAnnotatorKeepsWhatTheLiveIndexDoesNotCover(t *testing.T) {
	t.Parallel()
	const hesse, bavaria = "europe/germany/hessen", "europe/germany/bayern"
	for name, line := range map[string][]route.Point{
		"outside":        {{Longitude: 11.5755, Latitude: 48.1374}, {Longitude: 11.5855, Latitude: 48.1374}},
		"partly outside": {{Longitude: 8.6821, Latitude: 50.1109}, {Longitude: 9.1490, Latitude: 49.9770}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			store := testStore(t, t.TempDir())
			index := &builtIndex{generation: "both", regions: []string{hesse, bavaria}}
			annotator := newSurfaceAnnotator(index, store, region.Load)
			// matched stores the route under a hash, runs a pass, and answers
			// the metres then known for it.
			matched := func(hash string) float64 {
				stage, err := route.NewRoute(route.ProviderLocal, 1, 1, hash, "Route "+hash, "", line, hash)
				require.NoError(t, err)
				require.NoError(t, store.StoreTrustedInventory(t.Context(), route.ProviderLocal, []route.Route{stage}))
				_, failed, err := annotator.Annotate(t.Context(), []route.Route{stage})
				require.NoError(t, err)
				require.Zero(t, failed)
				_, metres, found, err := store.StageSurface(t.Context(), route.ProviderLocal, 1, 1, hash)
				require.NoError(t, err)
				require.True(t, found)

				return metres
			}
			measured := matched("first")
			require.Positive(t, measured)

			index.generation, index.regions = "hesse", []string{hesse}
			assert.InDelta(t, measured, matched("first"), 0.001, "the index lost the region")
			assert.InDelta(t, measured, matched("renamed"), 0.001, "a new name lost the surface")
			assert.Equal(t, 1, index.asked, "an index that does not cover the route was asked")

			index.generation, index.regions = "both again", []string{bavaria, hesse}
			assert.InDelta(t, measured, matched("renamed"), 0.001)
			assert.Equal(t, 2, index.asked, "a route covered again is measured again")
		})
	}
}

// builtIndex knows the ground under every route only when two regions built it.
type builtIndex struct {
	generation string
	regions    []string
	asked      int
}

func (i *builtIndex) Generation() string { return i.generation }

func (i *builtIndex) Metadata() (osmindex.Metadata, bool) {
	return osmindex.Metadata{Generation: i.generation, Regions: i.regions}, true
}

func (i *builtIndex) Ways(_ context.Context, points []route.Point) ([]surface.Way, error) {
	i.asked++
	if len(i.regions) < 2 {
		return nil, nil
	}

	return []surface.Way{{ID: 1, Kind: surface.KindAsphalt, Line: route.Line(points)}}, nil
}

func TestRegionBordersAnswersTheOutlinesHeld(t *testing.T) {
	t.Parallel()

	borders, err := regionBorders(region.Load)([]string{"europe/germany/hessen", "europe/atlantis"})
	require.NoError(t, err)
	require.Len(t, borders, 1, "a region without a border is left out")
	assert.Equal(t, "europe/germany/hessen", borders[0].Region)
	assert.NotEmpty(t, borders[0].Polygons)

	_, err = regionBorders(func() (*region.Borders, error) { return nil, assert.AnError })(nil)
	require.ErrorIs(t, err, assert.AnError)
}

// The settings page offers a generated catalogue, and an edit naming a region
// without a border is refused.
func TestEveryRegionTheSettingsOfferHasABorder(t *testing.T) {
	t.Parallel()
	catalogue, err := os.ReadFile("../../internal/webui/app/src/features/settings/regions/catalogue.generated.ts")
	require.NoError(t, err)
	offered := regexp.MustCompile(`slug: "([^"]+)"`).FindAllStringSubmatch(string(catalogue), -1)
	require.NotEmpty(t, offered)
	borders, err := region.Load()
	require.NoError(t, err)

	for _, entry := range offered {
		assert.True(t, borders.Known(entry[1]), entry[1])
	}
}
