package main

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nobbs/domestique/internal/brouter"
	"github.com/nobbs/domestique/internal/demo"
	"github.com/nobbs/domestique/internal/plan"
	"github.com/nobbs/domestique/internal/region"
	"github.com/nobbs/domestique/internal/route"
)

type testRouter struct{}

func (testRouter) Route(context.Context, []plan.Waypoint, plan.Profile, []plan.Avoid) (plan.Routed, error) {
	return plan.Routed{Points: []route.Point{{Longitude: 8.4, Latitude: 49}, {Longitude: 8.5, Latitude: 49.1}}}, nil
}

type noPlans struct{}

func (noPlans) Inventory(context.Context) ([]route.Route, error) { return []route.Route{}, nil }

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func TestBrouterRouterConvertsWaypointsAndProfile(t *testing.T) {
	client, err := brouter.New(&brouter.Options{
		BaseURL: "https://brouter.de",
		Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			assert.Equal(t, "gravel", request.URL.Query().Get("profile"))

			return &http.Response{
				StatusCode: http.StatusOK,
				Body: io.NopCloser(strings.NewReader(`{"type":"FeatureCollection","features":[{"type":"Feature",` +
					`"geometry":{"type":"LineString","coordinates":[[8.68,50.11],[8.70,50.12]]}}]}`)),
			}, nil
		}),
	})
	require.NoError(t, err)
	routed, err := (brouterRouter{client: client}).Route(
		t.Context(), []plan.Waypoint{{Longitude: 8.68, Latitude: 50.11}, {Longitude: 8.70, Latitude: 50.12}}, plan.Gravel, nil,
	)
	require.NoError(t, err)
	assert.Len(t, routed.Points, 2)
}

func TestStraightRouterJoinsTheWaypointsWithoutANetwork(t *testing.T) {
	t.Parallel()

	service, err := newDemoPlanService(demoStore(t), true, func() *region.Area { return nil })
	require.NoError(t, err)
	waypoints := []plan.Waypoint{
		{Longitude: 8.4, Latitude: 49}, {Longitude: 8.5, Latitude: 49.1}, {Longitude: 8.6, Latitude: 49},
	}

	created, err := service.Create(t.Context(), "Straight", plan.Gravel, waypoints, nil, false)

	require.NoError(t, err)
	require.Len(t, created.Geometry, 2*straightLegSteps+1)
	for index, waypoint := range waypoints {
		vertex := created.Geometry[index*straightLegSteps]
		assert.InDelta(t, waypoint.Longitude, vertex.Longitude, 1e-9)
		assert.InDelta(t, waypoint.Latitude, vertex.Latitude, 1e-9)
	}
	for _, point := range created.Geometry {
		assert.NotNil(t, point.Elevation)
	}
	assert.Positive(t, created.AscentMetres)
	require.Len(t, created.Turns, 1, "the ends are no turns")
	assert.Equal(t, route.TurnSharpRight, created.Turns[0].Turn)
	points := courseCuePoints(created.Geometry, created.Turns)
	require.Len(t, points, 1)
	assert.Equal(t, "Sharp right onto Mill Lane", points[0].Text)
	assert.Equal(t, straightLegSteps, points[0].Index, "the turn sits on its waypoint")
}

func TestStraightRouterStopsForACancelledRequest(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := (straightRouter{}).Route(ctx, nil, plan.Gravel, nil)

	require.ErrorIs(t, err, context.Canceled)
}

func TestSeedAddsPublishedPlansToTheDemoInventory(t *testing.T) {
	t.Parallel()

	store := demoStore(t)
	planService := plan.NewService(
		planStore{store: store},
		testRouter{},
		demoPace{}, nil, func() *region.Area { return nil },
		func() time.Time { return time.Date(2026, time.September, 15, 12, 0, 0, 0, time.UTC) },
		func() (int64, error) { return 42, nil },
	)
	created, err := planService.Create(
		t.Context(), "Demo plan", plan.Gravel,
		[]plan.Waypoint{{Longitude: 8.4, Latitude: 49}, {Longitude: 8.5, Latitude: 49.1}}, nil, false,
	)
	require.NoError(t, err)
	_, err = planService.Replace(
		t.Context(), created.ID, created.Version, created.Name, created.Profile, created.Waypoints, nil, true, false,
	)
	require.NoError(t, err)

	require.NoError(t, seed(t.Context(), store, []demo.Slot{{ID: demoSubject, State: demo.SlotCurrent}}, planService))
	stages, err := store.TrustedInventory(t.Context())
	require.NoError(t, err)

	var local []route.Route
	for index := range stages {
		if stages[index].Key().Provider() == route.ProviderLocal {
			local = append(local, stages[index])
		}
	}
	require.Len(t, local, 1)
	assert.Equal(t, created.ID, local[0].Key().SourceRouteID())
}

func TestDemoSurfaceClassifierProvidesDeterministicBands(t *testing.T) {
	points := make([]route.Point, 12)
	for index := range points {
		points[index] = route.Point{Longitude: 8 + float64(index)/1000, Latitude: 49}
	}

	first, err := (demoSurfaceClassifier{}).Classify(t.Context(), points)
	require.NoError(t, err)
	second, err := (demoSurfaceClassifier{}).Classify(t.Context(), points)
	require.NoError(t, err)

	assert.Equal(t, first, second)
	require.Len(t, first.Ranges, 4)
	assert.Equal(t, "asphalt", first.Ranges[0].Kind)
	assert.Equal(t, "gravel", first.Ranges[1].Kind)
	assert.Equal(t, "ground", first.Ranges[2].Kind)
	assert.Equal(t, "paving", first.Ranges[3].Kind)
	assert.Greater(t, first.MatchedMetres, 0.0)
}

// A demo plan keeps its cue switch, turns, straight legs and avoided areas through the store.
func TestPlanRecordKeepsRoutingOptions(t *testing.T) {
	stored := plan.Plan{
		ID: 1, Name: "Loop", Profile: plan.Gravel, Cues: true,
		Waypoints: []plan.Waypoint{{Longitude: 8, Latitude: 49}, {Longitude: 8.1, Latitude: 49.1, Straight: true}},
		Avoid:     []plan.Avoid{{Longitude: 8.05, Latitude: 49.05, RadiusMetres: 250}},
		Turns:     []route.Cue{{Turn: route.TurnLeft, Metres: 120}},
	}

	record := planRecordOf(&stored)
	read, err := planOf(&record)

	require.NoError(t, err)
	assert.Equal(t, stored.Waypoints, read.Waypoints)
	assert.Equal(t, stored.Avoid, read.Avoid)
	assert.Equal(t, stored.Turns, read.Turns)
	assert.True(t, read.Cues)
}

func TestDemoRegionsFollowTheSetting(t *testing.T) {
	t.Parallel()
	borders, err := region.Load()
	require.NoError(t, err)
	var slugs []string
	regions := demoRegions{borders: borders, slugs: func() []string { return slugs }}
	assert.True(t, regions.current().Unlimited())

	slugs = []string{"europe/germany/hessen", "europe/atlantis"}
	assert.False(t, regions.current().Unlimited())
	outlines, err := regions.outlines(slugs)
	require.NoError(t, err)
	require.Len(t, outlines, 1)
	assert.Equal(t, "europe/germany/hessen", outlines[0].Region)
}
