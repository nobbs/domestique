package sync

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nobbs/domestique/internal/region"
	"github.com/nobbs/domestique/internal/route"
)

func TestServiceImportsNewRoutesOnlyFromTheEnabledRegions(t *testing.T) {
	inside := stageAlong(t, route.ProviderVeloPlanner, 1, 1, "inside", "frankfurt", "giessen")
	outside := stageAlong(t, route.ProviderVeloPlanner, 2, 1, "outside", "munich", "augsburg")
	crossing := stageAlong(t, route.ProviderVeloPlanner, 3, 1, "crossing", "frankfurt", "munich")
	// The first stage alone would make this a known route on the next read.
	tourStart := stageAlong(t, route.ProviderVeloPlanner, 4, 1, "tour-1", "frankfurt", "giessen")
	tourEnd := stageAlong(t, route.ProviderVeloPlanner, 4, 2, "tour-2", "giessen", "munich")
	state := newFakeState("a")
	// Another library's route of the same number is not this one's.
	state.trusted = []route.Route{stageAlong(t, testProviderStage2, 2, 1, "other", "munich", "augsburg")}
	source := &fakeSource{stages: []route.Route{inside, outside, crossing, tourStart, tourEnd}}
	service := newLimitedService(t, state, newFakeTarget(), hesse(t), source)

	for range 2 {
		result := service.RunSource(t.Context())
		require.Equal(t, OutcomeSucceeded, result.Outcome)
		assert.Equal(t, 1, result.SourceStages)
		assert.Equal(t, providerShare([]route.Route{inside}, route.ProviderVeloPlanner),
			providerShare(state.trusted, route.ProviderVeloPlanner))
	}
}

// Nothing the limit does may read as a route having left its library, since
// that is what deletes one from the riders' accounts.
func TestServiceKeepsStoredRoutesThatLieOutside(t *testing.T) {
	stored := stageAlong(t, route.ProviderVeloPlanner, 1, 1, "stored", "munich", "augsburg")
	movedOut := stageAlong(t, route.ProviderVeloPlanner, 2, 1, "before", "frankfurt", "giessen")
	state := newFakeState("a")
	state.trusted = []route.Route{stored, movedOut}
	target := newFakeTarget()
	for _, stage := range state.trusted {
		seedMapping(state, "a", &stage, stage.Key().SourceRouteID())
		target.seedRoute("a", &stage, stage.Key().SourceRouteID())
	}
	moved := stageAlong(t, route.ProviderVeloPlanner, 2, 1, "after", "frankfurt", "munich")
	added := stageAlong(t, route.ProviderVeloPlanner, 2, 2, "added", "munich", "augsburg")
	source := &fakeSource{stages: []route.Route{stored, moved, added}}
	service := newLimitedService(t, state, target, hesse(t), source)

	require.Equal(t, OutcomeSucceeded, service.RunSource(t.Context()).Outcome)
	require.Equal(t, OutcomeSucceeded, service.RunTargets(t.Context()).Outcome)

	assert.Equal(t, []route.Route{stored, moved, added}, state.trusted)
	assert.Empty(t, target.deletedRouteIDs)
}

// A route is new once. One that left the library for a single read, for whatever
// reason, returns to it, or the next target run would delete it for good.
func TestServiceTakesBackARouteOutsideThatLeftTheLibrary(t *testing.T) {
	kept := stageAlong(t, route.ProviderVeloPlanner, 1, 1, "kept", "frankfurt", "giessen")
	outside := stageAlong(t, route.ProviderVeloPlanner, 2, 1, "outside", "munich", "augsburg")
	never := stageAlong(t, route.ProviderVeloPlanner, 3, 1, "never", "munich", "augsburg")
	full := []route.Route{kept, outside, never}
	for name, leave := range map[string]func(source *fakeSource, options *Options){
		"a listing that came back short": func(source *fakeSource, _ *Options) {
			source.stages = []route.Route{kept}
		},
		"a source switched off and on": func(_ *fakeSource, options *Options) {
			options.Sources = func() ([]Source, error) { return nil, nil }
			options.Unread = func() []route.Provider { return []route.Provider{route.ProviderVeloPlanner} }
		},
	} {
		for _, synced := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, on Wahoo %t", name, synced), func(t *testing.T) {
				state := newFakeState("a")
				state.trusted = []route.Route{kept, outside}
				target := newFakeTarget()
				if synced {
					for _, stage := range state.trusted {
						seedMapping(state, "a", &stage, stage.Key().SourceRouteID())
						target.seedRoute("a", &stage, stage.Key().SourceRouteID())
					}
				}
				source := &fakeSource{stages: full}
				options := syncOptions(false, []Source{source}, "a")
				options.Enabled = func() *region.Area { return hesse(t) }
				away := *options
				leave(source, &away)
				service, err := New(&away, state, identityProcessor{}, &fakeEncoder{}, target, nil, nil)
				require.NoError(t, err)
				require.Equal(t, FailureNone, service.RunSource(t.Context()).Failure)
				require.NotContains(t, state.trusted, outside)

				source.stages = full
				service, err = New(options, state, identityProcessor{}, &fakeEncoder{}, target, nil, nil)
				require.NoError(t, err)
				require.Equal(t, OutcomeSucceeded, service.RunSource(t.Context()).Outcome)
				require.Equal(t, OutcomeSucceeded, service.RunTargets(t.Context()).Outcome)

				assert.Equal(t, []route.Route{kept, outside}, state.trusted)
				assert.Empty(t, target.deletedRouteIDs)
			})
		}
	}
}

// The listing is not empty, but the library would be: every stored route has
// gone from it, and what it lists instead is skipped.
func TestServiceBlocksAnEmptyLibraryWhenEveryNewRouteIsSkipped(t *testing.T) {
	stored := stageAlong(t, route.ProviderVeloPlanner, 1, 1, "stored", "frankfurt", "giessen")
	state := newFakeState("a")
	state.trusted = []route.Route{stored}
	source := &fakeSource{stages: []route.Route{stageAlong(t, route.ProviderVeloPlanner, 2, 1, "new", "munich", "augsburg")}}
	service := newLimitedService(t, state, newFakeTarget(), hesse(t), source)

	result := service.RunSource(t.Context())

	assert.Equal(t, OutcomeBlocked, result.Outcome)
	assert.Equal(t, FailureEmptySource, result.Failure)
	assert.Equal(t, []route.Route{stored}, state.trusted)
}

func TestServiceSkipsEveryRouteOfANewLibraryOutside(t *testing.T) {
	state := newFakeState("a")
	source := &fakeSource{stages: []route.Route{stageAlong(t, route.ProviderVeloPlanner, 1, 1, "new", "munich", "augsburg")}}
	service := newLimitedService(t, state, newFakeTarget(), hesse(t), source)

	result := service.RunSource(t.Context())

	assert.Equal(t, OutcomeSucceeded, result.Outcome, "a library that never had a route has none to protect")
	assert.Empty(t, state.trusted)
}

func TestServiceFailsRatherThanSkipWhenTheLibraryCannotBeRead(t *testing.T) {
	stored := stageAlong(t, route.ProviderVeloPlanner, 1, 1, "stored", "munich", "augsburg")
	state := newFakeState("a")
	state.trusted = []route.Route{stored}
	state.knownRoutesErr = errors.New("disk")
	service := newLimitedService(t, state, newFakeTarget(), hesse(t), &fakeSource{stages: []route.Route{stored}})

	result := service.RunSource(t.Context())

	assert.Equal(t, OutcomeFailed, result.Outcome)
	assert.Equal(t, FailureState, result.Failure)
	assert.Equal(t, []route.Route{stored}, state.trusted)
}

func TestServiceLimitsNeitherPlansNorAnUnlimitedLibrary(t *testing.T) {
	published := stageAlong(t, route.ProviderLocal, 1, 1, "plan", "munich", "augsburg")
	upstream := stageAlong(t, route.ProviderVeloPlanner, 1, 1, "new", "munich", "augsburg")
	for name, test := range map[string]struct {
		area  *region.Area
		stage route.Route
	}{
		"a published plan":   {area: hesse(t), stage: published},
		"no regions enabled": {stage: upstream},
	} {
		t.Run(name, func(t *testing.T) {
			state := newFakeState("a")
			source := &fakeSource{provider: test.stage.Key().Provider(), stages: []route.Route{test.stage}}
			service := newLimitedService(t, state, newFakeTarget(), test.area, source)

			require.Equal(t, OutcomeSucceeded, service.RunSource(t.Context()).Outcome)
			assert.Equal(t, []route.Route{test.stage}, state.trusted)
		})
	}
}

func hesse(t *testing.T) *region.Area {
	t.Helper()
	borders, err := region.Load()
	require.NoError(t, err)
	area, unknown := borders.Area([]string{"europe/germany/hessen"})
	require.Empty(t, unknown)

	return area
}

func newLimitedService(
	t *testing.T, state *fakeState, target *fakeTarget, area *region.Area, source *fakeSource,
) *Service {
	t.Helper()
	options := syncOptions(false, []Source{source}, "a")
	options.Enabled = func() *region.Area { return area }
	service, err := New(options, state, identityProcessor{}, &fakeEncoder{}, target, nil, nil)
	require.NoError(t, err, "New()")

	return service
}

// stageAlong runs straight between towns: Frankfurt and Giessen in Hesse, with
// nothing but Hesse between them, Munich and Augsburg outside it.
func stageAlong(
	t *testing.T, provider route.Provider, routeID int64, stageOrder int, contentHash string, towns ...string,
) route.Route {
	t.Helper()
	places := map[string]route.Point{
		"frankfurt": {Longitude: 8.6821, Latitude: 50.1109},
		"giessen":   {Longitude: 8.6784, Latitude: 50.5841},
		"munich":    {Longitude: 11.5755, Latitude: 48.1374},
		"augsburg":  {Longitude: 10.8978, Latitude: 48.3705},
	}
	points := make([]route.Point, 0, len(towns))
	for _, town := range towns {
		require.Contains(t, places, town)
		points = append(points, places[town])
	}
	stage, err := route.NewRoute(provider, routeID, stageOrder, contentHash, "Route", "", points, contentHash)
	require.NoError(t, err, "NewRoute()")

	return stage
}
