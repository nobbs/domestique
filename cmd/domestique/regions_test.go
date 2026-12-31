package main

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/nobbs/domestique/internal/measure"
	"github.com/nobbs/domestique/internal/region"
	"github.com/nobbs/domestique/internal/runtimeconfig"
)

func TestEnabledRegionsFollowTheSetting(t *testing.T) {
	t.Parallel()
	frankfurt := measure.Coordinate{Longitude: 8.6821, Latitude: 50.1109}
	munich := measure.Coordinate{Longitude: 11.5755, Latitude: 48.1374}
	var values runtimeconfig.Values
	regions := newEnabledRegions(region.Load, func() runtimeconfig.Values { return values })

	assert.True(t, regions.current().Unlimited(), "no region chosen limits nothing")

	values.Surface.Regions = []string{"europe/germany/hessen"}
	assert.True(t, regions.current().Contains(frankfurt))
	assert.False(t, regions.current().Contains(munich))
	joined := regions.current()
	assert.Same(t, joined, regions.current(), "an unchanged setting is not joined again")

	values.Surface.Regions = []string{"europe/germany/hessen", "europe/germany/bayern", "europe/atlantis"}
	assert.True(t, regions.current().Contains(munich))
	assert.False(t, regions.current().Contains(measure.Coordinate{}), "an unknown region does not lift the limit")

	// The settings list offers this borough, which Geofabrik's index no longer has.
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
		func() runtimeconfig.Values { return values },
	)

	assert.False(t, regions.current().Unlimited())
	assert.False(t, regions.current().Contains(measure.Coordinate{Longitude: 8.6821, Latitude: 50.1109}))
}
