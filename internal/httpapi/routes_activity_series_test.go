package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	activities "github.com/nobbs/domestique/internal/activity"
	"github.com/nobbs/domestique/internal/measure"
	"github.com/nobbs/domestique/internal/route"
)

// seriesState is trackState with samples beside the positions: a ride carrying
// a heart rate throughout, a cadence that dropped out on the first sample, and
// nothing else.
func seriesState(subject string) *fakeState {
	state := trackState(subject)
	state.sampleRows = map[string][]activities.SampleRow{
		subject + "/1": {
			{
				Time:           activityClock(),
				DistanceMetres: activities.Reading{Value: 0, Known: true},
				HeartRateBPM:   activities.Reading{Value: 128, Known: true},
			},
			{
				Time:           activityClock().Add(time.Minute),
				DistanceMetres: activities.Reading{Value: 600, Known: true},
				HeartRateBPM:   activities.Reading{Value: 141, Known: true},
				CadenceRPM:     activities.Reading{Value: 84, Known: true},
			},
		},
		"rider-b/1": {{Time: activityClock(), HeartRateBPM: activities.Reading{Value: 90, Known: true}}},
	}

	return state
}

func getSeries(t *testing.T, handler *Handler, target string) (int, activitySeriesView) {
	t.Helper()
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, authenticatedRequest(http.MethodGet, target))
	var view activitySeriesView
	if response.Code == http.StatusOK {
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &view), "decoding the series")
	}

	return response.Code, view
}

// The series is indexed with the track's coordinates, so a chart can lay it
// over the profile without knowing anything about how it was recorded.
func TestGetActivitySeriesIsIndexedWithTheTrack(t *testing.T) {
	t.Parallel()

	handler := activityHandler(t, seriesState("rider-a"), nonAdminSessions("rider-a"))

	code, view := getSeries(t, handler, "/v1/activities/1/series/heartRate")
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, "heartRate", view.Series)
	require.Len(t, view.Values, 2, "one value per coordinate")
	require.NotNil(t, view.Values[0])
	assert.InDelta(t, 128.0, *view.Values[0], 1e-9)
}

// A sample the sensor missed is a null in place, not a dropped entry: dropping
// it would slide every later value onto the wrong coordinate.
func TestGetActivitySeriesKeepsAGapAsANull(t *testing.T) {
	t.Parallel()

	handler := activityHandler(t, seriesState("rider-a"), nonAdminSessions("rider-a"))

	code, view := getSeries(t, handler, "/v1/activities/1/series/cadence")
	require.Equal(t, http.StatusOK, code)
	require.Len(t, view.Values, 2)
	assert.Nil(t, view.Values[0], "the sample before the sensor read")
	require.NotNil(t, view.Values[1])
	assert.InDelta(t, 84.0, *view.Values[1], 1e-9)
}

// A bicycle with no meter is not found, rather than a column of nulls the page
// would have to look through to learn there was nothing.
func TestGetActivitySeriesIsNotFoundWhenTheRideRecordedNone(t *testing.T) {
	t.Parallel()

	handler := activityHandler(t, seriesState("rider-a"), nonAdminSessions("rider-a"))

	code, _ := getSeries(t, handler, "/v1/activities/1/series/power")
	assert.Equal(t, http.StatusNotFound, code)
}

// Speed is derived rather than recorded: no sample carries it, and the ride
// still answers with one.
func TestGetActivitySeriesDerivesSpeedFromTheDistanceCovered(t *testing.T) {
	t.Parallel()

	handler := activityHandler(t, seriesState("rider-a"), nonAdminSessions("rider-a"))

	code, view := getSeries(t, handler, "/v1/activities/1/series/speed")
	require.Equal(t, http.StatusOK, code)
	require.Len(t, view.Values, 2)
	assert.Nil(t, view.Values[0], "nothing behind the first sample to measure")
	require.NotNil(t, view.Values[1])
	assert.InDelta(t, 36.0, *view.Values[1], 1e-9, "600 m in a minute")
}

// Scoped exactly as the track is: another rider's activity id reads as a ride
// that is not there, and an admin may name any target.
func TestGetActivitySeriesRefusesAnotherRidersActivity(t *testing.T) {
	t.Parallel()

	handler := activityHandler(t, seriesState("rider-a"), nonAdminSessions("rider-a"))

	code, _ := getSeries(t, handler, "/v1/activities/1/series/heartRate?target=rider-b")
	assert.Equal(t, http.StatusNotFound, code)
}

func TestGetActivitySeriesServesAnyTargetToAnAdmin(t *testing.T) {
	t.Parallel()

	handler := activityHandler(t, seriesState(testSubject), newFakeSessions())

	code, view := getSeries(t, handler, "/v1/activities/1/series/heartRate?target=rider-b")
	require.Equal(t, http.StatusOK, code)
	assert.Len(t, view.Values, 1)
}

// predictionState is seriesState with ride 1 matched forward to a route drawn
// along its own track, predicted at fifty minutes end to end.
func predictionState(subject string) *fakeState {
	state := seriesState(subject)
	track := state.tracks[subject+"/1"]
	// Eight seconds apart, inside a recording gap, so the step counts as moving.
	track[1].Time = activityClock().Add(8 * time.Second)
	state.sampleRows[subject+"/1"][1].Time = track[1].Time
	line := []measure.Coordinate{
		{Latitude: track[0].Latitude, Longitude: track[0].Longitude},
		{Latitude: track[1].Latitude, Longitude: track[1].Longitude},
	}
	state.coordinates = json.RawMessage(fmt.Sprintf(`[[%v, %v, 110], [%v, %v]]`,
		line[0].Longitude, line[0].Latitude, line[1].Longitude, line[1].Latitude))
	state.summaries = []route.Summary{{Provider: route.ProviderVeloPlanner, SourceRouteID: 7, StageOrder: 1}}
	state.cumulativeSeconds = json.RawMessage(`[0, 3000]`)
	state.routeClocks = map[string]fakeRouteClock{subject + "/1": {
		key:   testRouteKey(),
		clock: activities.ReadRouteClock(line, track, state.sampleRows[subject+"/1"], activities.DirectionForward),
	}}

	return state
}

// The ride took eight moving seconds over what was predicted at fifty minutes.
func TestGetActivitySeriesServesTheRideAheadOfItsPrediction(t *testing.T) {
	t.Parallel()

	handler := activityHandler(t, predictionState("rider-a"), nonAdminSessions("rider-a"))

	code, view := getSeries(t, handler, "/v1/activities/1/series/aheadOfPrediction")
	require.Equal(t, http.StatusOK, code)
	require.Len(t, view.Values, 2, "one value per coordinate")
	require.NotNil(t, view.Values[0])
	assert.InDelta(t, 0.0, *view.Values[0], 1e-9, "both clocks start where the ride joined the route")
	require.NotNil(t, view.Values[1])
	assert.InDelta(t, 2992.0, *view.Values[1], 1e-6)
}

func TestGetActivitySeriesHasNoPredictionComparisonWithoutOne(t *testing.T) {
	t.Parallel()

	t.Run("no clock", func(t *testing.T) {
		state := predictionState("rider-a")
		state.routeClocks = nil
		handler := activityHandler(t, state, nonAdminSessions("rider-a"))

		code, _ := getSeries(t, handler, "/v1/activities/1/series/aheadOfPrediction")
		assert.Equal(t, http.StatusNotFound, code)
	})
	t.Run("no prediction", func(t *testing.T) {
		state := predictionState("rider-a")
		state.cumulativeSeconds = nil
		handler := activityHandler(t, state, nonAdminSessions("rider-a"))

		code, _ := getSeries(t, handler, "/v1/activities/1/series/aheadOfPrediction")
		assert.Equal(t, http.StatusNotFound, code)
	})
	t.Run("route gone from the library", func(t *testing.T) {
		state := predictionState("rider-a")
		state.summaries = nil
		handler := activityHandler(t, state, nonAdminSessions("rider-a"))

		code, _ := getSeries(t, handler, "/v1/activities/1/series/aheadOfPrediction")
		assert.Equal(t, http.StatusNotFound, code)
	})
}

func TestGetActivitySeriesReportsAnUnreadableRouteClockOrStage(t *testing.T) {
	t.Parallel()

	for name, spoil := range map[string]func(*fakeState){
		"clock":    func(state *fakeState) { state.routeClockErr = assert.AnError },
		"geometry": func(state *fakeState) { state.stageGeometryErr = assert.AnError },
	} {
		t.Run(name, func(t *testing.T) {
			state := predictionState("rider-a")
			spoil(state)
			handler := activityHandler(t, state, nonAdminSessions("rider-a"))

			code, _ := getSeries(t, handler, "/v1/activities/1/series/aheadOfPrediction")
			assert.Equal(t, http.StatusServiceUnavailable, code)
		})
	}
}

// What the track names is what the series endpoint answers: a name for every
// series it would serve, and none for one it would call not found.
func TestGetActivityTrackNamesTheSeriesTheRideHolds(t *testing.T) {
	t.Parallel()

	everySeries := []activities.SeriesName{
		activities.SeriesHeartRate, activities.SeriesCadence, activities.SeriesSpeed,
		activities.SeriesTemperature, activities.SeriesPower, activities.SeriesTargetPower,
		activities.SeriesAheadOfPrediction,
	}
	for name, test := range map[string]struct {
		state *fakeState
		want  []activities.SeriesName
	}{
		"sensors and a prediction": {
			state: predictionState("rider-a"),
			want: []activities.SeriesName{
				activities.SeriesHeartRate, activities.SeriesCadence, activities.SeriesSpeed,
				activities.SeriesAheadOfPrediction,
			},
		},
		"no prediction": {
			state: seriesState("rider-a"),
			want: []activities.SeriesName{
				activities.SeriesHeartRate, activities.SeriesCadence, activities.SeriesSpeed,
			},
		},
		"positions alone": {state: trackState("rider-a"), want: []activities.SeriesName{}},
	} {
		t.Run(name, func(t *testing.T) {
			handler := activityHandler(t, test.state, nonAdminSessions("rider-a"))

			code, view := getTrack(t, handler, "/v1/activities/1/track")
			require.Equal(t, http.StatusOK, code)
			assert.Equal(t, test.want, view.Properties.AvailableSeries, "empty is served, never omitted")
			for _, series := range everySeries {
				code, _ := getSeries(t, handler, "/v1/activities/1/series/"+string(series))
				assert.Equal(t, slices.Contains(test.want, series), code == http.StatusOK, string(series))
			}
		})
	}
}

// Left out, it would read as a route with no prediction; named, the page can
// ask and say that it could not be read. The map is served either way.
func TestGetActivityTrackNamesAPredictionItCouldNotRead(t *testing.T) {
	t.Parallel()

	state := predictionState("rider-a")
	state.routeClockErr = assert.AnError
	handler := activityHandler(t, state, nonAdminSessions("rider-a"))

	code, view := getTrack(t, handler, "/v1/activities/1/track")
	require.Equal(t, http.StatusOK, code)
	assert.Contains(t, view.Properties.AvailableSeries, activities.SeriesAheadOfPrediction)
}

func TestGetActivityTrackReportsUnreadableSamples(t *testing.T) {
	t.Parallel()

	state := seriesState("rider-a")
	state.sampleRowsErr = assert.AnError
	handler := activityHandler(t, state, nonAdminSessions("rider-a"))

	code, _ := getTrack(t, handler, "/v1/activities/1/track")
	assert.Equal(t, http.StatusServiceUnavailable, code)
}

func TestGetActivitySeriesReportsAnUnreadableStage(t *testing.T) {
	t.Parallel()

	for name, spoil := range map[string]func(*fakeState){
		"prediction": func(state *fakeState) { state.cumulativeSeconds = json.RawMessage(`{"not":"an array"}`) },
		"line":       func(state *fakeState) { state.coordinates = json.RawMessage(`{"not":"an array"}`) },
		"position":   func(state *fakeState) { state.coordinates = json.RawMessage(`[[8.4], [8.5, 49.2]]`) },
	} {
		t.Run(name, func(t *testing.T) {
			state := predictionState("rider-a")
			spoil(state)
			handler := activityHandler(t, state, nonAdminSessions("rider-a"))

			code, _ := getSeries(t, handler, "/v1/activities/1/series/aheadOfPrediction")
			assert.Equal(t, http.StatusServiceUnavailable, code)
		})
	}
}

// Another rider's ride is not found here either, whatever clock it carries.
func TestGetActivitySeriesRefusesAnotherRidersPredictionComparison(t *testing.T) {
	t.Parallel()

	state := predictionState("rider-a")
	state.routeClocks["rider-b/1"] = state.routeClocks["rider-a/1"]
	handler := activityHandler(t, state, nonAdminSessions("rider-a"))

	code, _ := getSeries(t, handler, "/v1/activities/1/series/aheadOfPrediction?target=rider-b")
	assert.Equal(t, http.StatusNotFound, code)
}

// A ride this target has no summary for is not found, on the same terms the
// track endpoint uses.
func TestGetActivitySeriesIsNotFoundForARideThisTargetDoesNotHave(t *testing.T) {
	t.Parallel()

	handler := activityHandler(t, seriesState("rider-a"), nonAdminSessions("rider-a"))

	code, _ := getSeries(t, handler, "/v1/activities/99/series/heartRate")
	assert.Equal(t, http.StatusNotFound, code)
}

// A series name the contract does not carry never reaches the handler.
func TestGetActivitySeriesRefusesAnUnknownSeries(t *testing.T) {
	t.Parallel()

	handler := activityHandler(t, seriesState("rider-a"), nonAdminSessions("rider-a"))

	code, _ := getSeries(t, handler, "/v1/activities/1/series/latitude")
	assert.Equal(t, http.StatusBadRequest, code)
}

func TestGetActivitySeriesReportsAnUnreadableTargetList(t *testing.T) {
	t.Parallel()

	state := seriesState("rider-a")
	state.targetErr = assert.AnError
	handler := activityHandler(t, state, nonAdminSessions("rider-a"))

	code, _ := getSeries(t, handler, "/v1/activities/1/series/heartRate")
	assert.Equal(t, http.StatusServiceUnavailable, code)
}

func TestGetActivitySeriesReportsAnUnreadableStore(t *testing.T) {
	t.Parallel()

	state := seriesState("rider-a")
	state.sampleRowsErr = assert.AnError
	handler := activityHandler(t, state, nonAdminSessions("rider-a"))

	code, _ := getSeries(t, handler, "/v1/activities/1/series/heartRate")
	assert.Equal(t, http.StatusServiceUnavailable, code)
}

func TestGetActivitySeriesReportsAnUnreadableRecordsState(t *testing.T) {
	t.Parallel()

	state := seriesState("rider-a")
	state.recordsStateErr = assert.AnError
	handler := activityHandler(t, state, nonAdminSessions("rider-a"))

	code, _ := getSeries(t, handler, "/v1/activities/1/series/heartRate")
	assert.Equal(t, http.StatusServiceUnavailable, code)
}

// droppedState is a ride whose power was lost for one sample and, later, its
// cadence for another, while the other sensor read on.
func droppedState() *fakeState {
	state := trackState("rider-a")
	power, cadence := []float64{180, 0, 180, 180, 180}, []float64{85, 85, 85, 0, 85}
	rows := make([]activities.SampleRow, len(power))
	for index := range rows {
		rows[index] = activities.SampleRow{
			Time:       activityClock().Add(time.Duration(index) * time.Second),
			PowerWatts: activities.Reading{Value: power[index], Known: true},
			CadenceRPM: activities.Reading{Value: cadence[index], Known: true},
		}
	}
	state.sampleRows = map[string][]activities.SampleRow{"rider-a/1": rows}

	return state
}

func TestGetActivitySeriesNamesAnIndoorRidesShortDrops(t *testing.T) {
	t.Parallel()

	state := droppedState()
	state.recordsStateTypes = map[string]int{"rider-a/1": 68}
	handler := activityHandler(t, state, nonAdminSessions("rider-a"))
	handler.indoorTypes = []int{68}

	code, power := getSeries(t, handler, "/v1/activities/1/series/power")
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, []sensorDropView{{From: 1, To: 1}}, power.ShortDrops)
	require.NotNil(t, power.Values[1])
	assert.Zero(t, *power.Values[1], "the values stay as recorded")

	code, cadence := getSeries(t, handler, "/v1/activities/1/series/cadence")
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, []sensorDropView{{From: 3, To: 3}}, cadence.ShortDrops)
}

// A drop too long to join is named apart from the short ones.
func TestGetActivitySeriesNamesAnIndoorRidesLongDrops(t *testing.T) {
	t.Parallel()

	state := trackState("rider-a")
	rows := make([]activities.SampleRow, 22)
	for index := range rows {
		rows[index] = activities.SampleRow{
			Time:       activityClock().Add(time.Duration(index) * time.Second),
			PowerWatts: activities.Reading{Known: true},
			CadenceRPM: activities.Reading{Value: 85, Known: true},
		}
	}
	rows[0].PowerWatts.Value, rows[21].PowerWatts.Value = 180, 180
	state.sampleRows = map[string][]activities.SampleRow{"rider-a/1": rows}
	state.recordsStateTypes = map[string]int{"rider-a/1": 68}
	handler := activityHandler(t, state, nonAdminSessions("rider-a"))
	handler.indoorTypes = []int{68}

	code, power := getSeries(t, handler, "/v1/activities/1/series/power")
	require.Equal(t, http.StatusOK, code)
	assert.Empty(t, power.ShortDrops)
	assert.Equal(t, []sensorDropView{{From: 1, To: 20}}, power.LongDrops)
}

// Outdoors the same readings may be a rider who coasted for a moment.
func TestGetActivitySeriesNamesNoShortDropsOutdoors(t *testing.T) {
	t.Parallel()

	handler := activityHandler(t, droppedState(), nonAdminSessions("rider-a"))
	handler.indoorTypes = []int{68}

	code, power := getSeries(t, handler, "/v1/activities/1/series/power")
	require.Equal(t, http.StatusOK, code)
	assert.Empty(t, power.ShortDrops)
	assert.Empty(t, power.LongDrops)
}
