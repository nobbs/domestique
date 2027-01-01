package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"time"

	activities "github.com/nobbs/domestique/internal/activity"
	openapi "github.com/nobbs/domestique/internal/httpapi/contract"
	"github.com/nobbs/domestique/internal/measure"
	"github.com/nobbs/domestique/internal/trainingload"
)

// weatherSummary is the wire form of what a ride's steps came to. A ride nobody
// has asked about, and one that was asked and had nothing to answer, carry none
// at all rather than a row of zeroes.
func weatherSummary(summary activities.WeatherSummary) *openapi.ActivityWeatherSummary {
	return &openapi.ActivityWeatherSummary{
		TemperatureMinCelsius:    summary.TemperatureMinCelsius,
		TemperatureMaxCelsius:    summary.TemperatureMaxCelsius,
		WindSpeedKmh:             summary.WindSpeedKMH,
		PrecipitationMillimetres: summary.PrecipitationMillimetres,
		WeatherCode:              summary.WeatherCode,
	}
}

// activityAnalysisDocument is the wire form of a ride's structured analysis.
// Rows written before prompt revision 3 carry a zero-value Document and serve
// none.
func activityAnalysisDocument(analysis *activities.Analysis) *openapi.ActivityAnalysis_Document {
	if analysis.PromptRevision < 3 {
		return nil
	}
	document := &analysis.Document

	return &openapi.ActivityAnalysis_Document{
		RideType:   openapi.ActivityAnalysis_Document_RideType(document.RideType),
		Headline:   document.Headline,
		Summary:    document.Summary,
		LoadEffect: document.LoadEffect,
		Highlights: document.Highlights,
		Concerns:   document.Concerns,
		NextSession: openapi.ActivityAnalysis_Document_NextSession{
			Advice:            document.NextSession.Advice,
			SuggestedRestDays: document.NextSession.SuggestedRestDays,
		},
		DataGaps: document.DataGaps,
	}
}

// rideWeatherSteps is the wire form of one ride's steps.
func rideWeatherSteps(steps []activities.WeatherStep) []openapi.RideWeatherStep {
	if len(steps) == 0 {
		return nil
	}
	view := make([]openapi.RideWeatherStep, 0, len(steps))
	for index := range steps {
		step := &steps[index]
		one := openapi.RideWeatherStep{
			Time:                       wireTime(step.At),
			StepSeconds:                int(step.Step / time.Second),
			TemperatureCelsius:         step.TemperatureCelsius,
			ApparentTemperatureCelsius: step.ApparentTemperatureCelsius,
			PrecipitationMillimetres:   step.PrecipitationMillimetres,
			WindSpeedKmh:               step.WindSpeedKMH,
			WindDirectionDegrees:       step.WindDirectionDegrees,
			WeatherCode:                step.WeatherCode,
			CloudCoverPercent:          step.CloudCoverPercent,
		}
		if step.HasPrecipitationProbability {
			one.PrecipitationProbabilityPercent = &steps[index].PrecipitationProbabilityPercent
		}
		view = append(view, one)
	}

	return view
}

// activityMetrics is the wire form of one ride's derived numbers, with the
// device's own session figures applied over them where the file declared any.
// Each part is omitted where the ride, the file or the profile did not allow
// it, rather than sent as a zero the page would have to read as "not worked
// out".
//
//nolint:gocritic // value param: metrics are plain numbers, copied as cheaply as a pointer.
func activityMetrics(stored activities.RideMetrics, session *activities.Session, movingSeconds float64) *openapi.ActivityMetrics {
	metrics, averages := stored.Load, stored.Averages
	view := &openapi.ActivityMetrics{}
	if metrics.HasZones {
		view.ZoneSeconds = metrics.Zones[:]
		if bounds, ok := trainingload.BoundsFrom(
			metrics.Inputs.ThresholdHeartRateBPM, metrics.Inputs.MaxHeartRateBPM,
		); ok {
			view.ZoneBoundsBpm = bounds[:]
		}
	}
	if metrics.HasTRIMP {
		view.Trimp = &metrics.TRIMP
	}
	if metrics.HasHeartRateTSS {
		view.HeartRateTss = &metrics.HeartRateTSS
	}
	if metrics.HasPower {
		view.NormalizedPowerWatts = &metrics.Power.NormalizedWatts
		view.IntensityFactor = &metrics.Power.IntensityFactor
		view.PowerTss = &metrics.Power.TSS
	}
	if metrics.HasHeartRateCoverage {
		view.HeartRateCoverage = &metrics.HeartRateCoverage
	}
	if metrics.HasPowerCoverage {
		view.PowerCoverage = &metrics.PowerCoverage
	}
	if metrics.HasEstimatedPower {
		view.EstimatedPowerWatts = &metrics.EstimatedPowerWatts
	}
	if metrics.HasEstimatedPower && stored.HasEstimatedPedallingShare {
		view.EstimatedPedallingShare = &stored.EstimatedPedallingShare
	}
	if averages.HasHeartRate {
		view.AverageHeartRateBpm = &averages.HeartRateBPM
		view.MaxHeartRateBpm = &averages.MaxHeartRateBPM
	}
	if averages.HasCadence {
		view.AverageCadenceRpm = &averages.CadenceRPM
	}
	if averages.HasPower {
		view.AveragePowerWatts = &averages.PowerWatts
	}
	if averages.HasSpeed {
		view.MaxSpeedKmh = &averages.MaxSpeedKmh
	}
	if stored.Decoupling.Known {
		view.DecouplingPercent = &stored.Decoupling.Percent
	}
	if stored.HeatDrift.Known {
		view.HeatDrift = &openapi.HeatDrift{
			HeartRateBpm:       stored.HeatDrift.HeartRateBPM,
			TemperatureCelsius: stored.HeatDrift.TemperatureCelsius,
			Samples:            stored.HeatDrift.Samples,
		}
	}
	if session != nil {
		applySession(view, session)
	}
	// Measured power over the whole moving time, else the estimate — which
	// is a mean over the pedalling samples only, so it needs the pedalling
	// share back out of movingSeconds to land on the same energy. A
	// comparison figure only, never stored, never mixed with the device's
	// own reported calories; absent below a positive wattage, moving time
	// or pedalling share, rather than served as a false zero.
	switch {
	case view.AveragePowerWatts != nil && *view.AveragePowerWatts > 0 && movingSeconds > 0:
		kcal := measure.EstimatedCalories(*view.AveragePowerWatts, movingSeconds)
		view.EstimatedCaloriesKcal = &kcal
	case view.EstimatedPowerWatts != nil && *view.EstimatedPowerWatts > 0 && movingSeconds > 0 &&
		view.EstimatedPedallingShare != nil && *view.EstimatedPedallingShare > 0:
		pedallingSeconds := movingSeconds * *view.EstimatedPedallingShare
		kcal := measure.EstimatedCalories(*view.EstimatedPowerWatts, pedallingSeconds)
		view.EstimatedCaloriesKcal = &kcal
	}

	return view
}

// sessionOverride is one plain figure the device's own session takes
// precedence over when the file declared it.
type sessionOverride struct {
	into    **float64
	reading activities.Reading
}

// applySession lays the device's own session figures over the derived ones:
// each reading above nought overrides its plain-average counterpart, and fills
// the fields the derived rows have no equivalent for at all.
func applySession(view *openapi.ActivityMetrics, session *activities.Session) {
	for _, override := range []sessionOverride{
		{&view.MaxSpeedKmh, session.MaxSpeedKmh},
		{&view.AverageHeartRateBpm, session.AverageHeartRateBPM},
		{&view.MaxHeartRateBpm, session.MaxHeartRateBPM},
		{&view.AverageCadenceRpm, session.AverageCadenceRPM},
		{&view.AveragePowerWatts, session.AveragePowerWatts},
	} {
		if override.reading.Positive() {
			*override.into = new(override.reading.Value)
		}
	}
	if session.AverageSpeedKmh.Positive() {
		view.AverageSpeedKmh = new(session.AverageSpeedKmh.Value)
	}
	if session.MinHeartRateBPM.Positive() {
		view.MinHeartRateBpm = new(session.MinHeartRateBPM.Value)
	}
	if session.MaxCadenceRPM.Positive() {
		view.MaxCadenceRpm = new(session.MaxCadenceRPM.Value)
	}
	if session.MaxPowerWatts.Positive() {
		view.MaxPowerWatts = new(session.MaxPowerWatts.Value)
	}
	if session.ThresholdPowerWatts.Positive() {
		view.ThresholdPowerWatts = new(session.ThresholdPowerWatts.Value)
	}
	if session.Sport != "" {
		view.Sport = new(session.Sport)
	}
	// The bounds go only with the times: a zone table without its seconds is
	// half a figure.
	if len(session.HeartRateZoneSeconds) > 0 {
		view.DeviceZoneSeconds = session.HeartRateZoneSeconds
		if bounds := len(session.HeartRateZoneHighBPM); bounds >= 2 {
			view.DeviceZoneBoundsBpm = session.HeartRateZoneHighBPM[:bounds-1]
		}
	}
}

// activityRouteMatch is the wire form of the route a ride was ridden on. A ride
// matched to none carries none: the page has no route to show, and no way to
// tell "ridden nowhere in the library" from "not matched yet" that it could act
// on differently.
func activityRouteMatch(match *activities.RouteMatch) *openapi.ActivityRouteMatch {
	return &openapi.ActivityRouteMatch{
		Provider:      string(match.Key.Provider()),
		SourceRouteID: match.Key.SourceRouteID(),
		StageOrder:    match.Key.StageOrder(),
		RouteCoverage: match.RouteCoverage,
		RideCoverage:  match.RideCoverage,
		Direction:     openapi.RouteRideDirection(match.Direction.String()),
	}
}

// maximumActivities bounds one response. A rider who has ridden more than
// this in the window sees the most recent of them.
const maximumActivities = 5000

// GetActivities serves one target's recorded activities, newest first. A
// non-admin reads only the target they own; naming another's is not found
// rather than forbidden, so the surface never confirms which targets exist.
func (h *Handler) GetActivities(writer http.ResponseWriter, request *http.Request) {
	query := request.URL.Query()
	from, to, ok := h.activityWindow(writer, query.Get("from"), query.Get("to"))
	if !ok {
		return
	}
	requested := query.Get("target")
	targetID, found, err := h.readableTarget(request.Context(), requested)
	if err != nil {
		h.unavailable(writer)

		return
	}
	// A named target the caller may not read is refused; a caller who simply has
	// no target of their own has an empty history, not a missing page.
	if !found && requested != "" {
		h.notFound(writer)

		return
	}
	view := openapi.ActivityList{Activities: []openapi.Activity{}}
	if found {
		stored, activitiesErr := h.state.ActivitiesBetween(request.Context(), targetID, from, to, maximumActivities)
		if activitiesErr != nil {
			h.unavailable(writer)

			return
		}
		// One read for the whole target rather than one per ride: the rows are
		// small, and the list is what the ride page and the volume page both work
		// from.
		derived, metricsErr := h.state.ActivityMetrics(request.Context(), targetID)
		if metricsErr != nil {
			h.unavailable(writer)

			return
		}
		sessions, sessionsErr := h.state.ActivitySessions(request.Context(), targetID)
		if sessionsErr != nil {
			h.unavailable(writer)

			return
		}
		summaries, weatherErr := h.state.ActivityWeatherSummaries(request.Context(), targetID)
		if weatherErr != nil {
			h.unavailable(writer)

			return
		}
		matches, matchErr := h.state.ActivityRouteMatches(request.Context(), targetID)
		if matchErr != nil {
			h.unavailable(writer)

			return
		}
		analyses, analysisErr := h.state.ActivityAnalyses(request.Context(), targetID, from, to)
		if analysisErr != nil {
			h.unavailable(writer)

			return
		}
		view.Activities = make([]openapi.Activity, 0, len(stored))
		for index := range stored {
			recorded := &stored[index]
			activity := openapi.Activity{
				ID:             openapi.ActivityID(strconv.FormatInt(recorded.ID, 10)),
				StartedAt:      wireTime(recorded.StartedAt),
				DistanceMetres: recorded.DistanceMetres,
				MovingSeconds:  recorded.MovingSeconds,
				ElapsedSeconds: recorded.ElapsedSeconds,
				AscentMetres:   recorded.AscentMetres,
				TypeID:         recorded.TypeID,
				LocationID:     recorded.LocationID,
				Indoor:         slices.Contains(h.indoorTypes, recorded.TypeID),
				Provider:       openapi.Activity_Provider(recorded.Provider),
			}
			if recorded.HasWorkout {
				name, hash, completion := recorded.WorkoutName, recorded.WorkoutHash, recorded.WorkoutCompletion
				activity.WorkoutName, activity.WorkoutHash, activity.WorkoutCompletion = &name, &hash, &completion
			}
			metrics, hasMetrics := derived[recorded.ID]
			session, hasSession := sessions[recorded.ID]
			if hasMetrics || hasSession {
				var sessionArg *activities.Session
				if hasSession {
					sessionArg = &session
				}
				activity.Metrics = activityMetrics(metrics, sessionArg, recorded.MovingSeconds)
			}
			if hasSession {
				if session.DescentMetres.Known {
					activity.DescentMetres = new(session.DescentMetres.Value)
				}
				if session.CaloriesKcal.Positive() {
					activity.CaloriesKcal = new(session.CaloriesKcal.Value)
				}
			}
			if summary, ok := summaries[recorded.ID]; ok {
				activity.Weather = weatherSummary(summary)
			}
			if match, ok := matches[recorded.ID]; ok {
				activity.RouteMatch = activityRouteMatch(&match)
			}
			if analysis, ok := analyses[recorded.ID]; ok {
				activity.Analysis = &openapi.ActivityAnalysis{
					Text: analysis.Text, Model: analysis.Model, PromptRevision: analysis.PromptRevision,
					AnalysedAt: wireTime(analysis.AnalysedAt),
					Document:   activityAnalysisDocument(&analysis),
				}
			}
			view.Activities = append(view.Activities, activity)
		}
	}
	h.writeJSON(writer, http.StatusOK, view)
}

// GetActivityTrack serves one activity's recorded track as a GeoJSON Feature,
// scoped exactly as the activity list is. An activity with fewer than two
// positioned samples is served with a null geometry and the state that says
// why; only one this target has no summary for is not found.
func (h *Handler) GetActivityTrack(writer http.ResponseWriter, request *http.Request) {
	// The served surface refuses a non-numeric id before it reaches here.
	id, idErr := strconv.ParseInt(request.PathValue("activityId"), 10, 64)
	if idErr != nil {
		h.notFound(writer)

		return
	}
	requested := request.URL.Query().Get("target")
	targetID, found, err := h.readableTarget(request.Context(), requested)
	if err != nil {
		h.unavailable(writer)

		return
	}
	if !found {
		h.notFound(writer)

		return
	}
	recordsState, typeID, stored, stateErr := h.state.ActivityRecordsState(request.Context(), targetID, id)
	if stateErr != nil {
		h.unavailable(writer)

		return
	}
	// Only a ride this service holds no summary for is missing: one whose
	// samples are merely absent answers with the state that says so.
	if !stored {
		h.notFound(writer)

		return
	}
	// An indoor ride was ridden over no ground, so it stays "indoor" whatever
	// follows. One a virtual platform recorded is still served its line, with
	// the world to draw it over where this service knows its map; any other
	// gets the same no-geometry shape as a ride whose samples are not stored.
	var (
		world    *activityWorldView
		platform string
	)
	if slices.Contains(h.indoorTypes, typeID) {
		ridden, recordedBy, worldErr := h.rideWorld(request.Context(), targetID, id)
		if worldErr != nil {
			h.unavailable(writer)

			return
		}
		if recordedBy == "" {
			writer.Header().Set("Content-Type", "application/geo+json")
			h.writeJSON(writer, http.StatusOK, activityTrackView{
				Type:       "Feature",
				Properties: activityTrackPropertyView{State: trackStateIndoor},
			})

			return
		}
		platform, world = recordedBy, ridden
	}
	track, trackErr := h.state.ActivityTrack(request.Context(), targetID, id)
	if trackErr != nil {
		h.unavailable(writer)

		return
	}
	steps, weatherErr := h.state.ActivityWeatherSteps(request.Context(), targetID, id)
	if weatherErr != nil {
		h.unavailable(writer)

		return
	}

	feature := activityTrackFeature(track, recordsState, steps)
	if feature.Geometry != nil {
		available, seriesErr := h.availableSeries(request.Context(), targetID, id)
		if seriesErr != nil {
			h.unavailable(writer)

			return
		}
		feature.Properties.AvailableSeries = available
	}
	if platform != "" {
		feature.Properties.State = trackStateIndoor
		// A world is only worth naming beside a line to draw over it.
		if feature.Geometry != nil {
			feature.Properties.World = world
			feature.Properties.Roads = h.rideRoads(platform, feature.Geometry.Coordinates)
		}
	}
	writer.Header().Set("Content-Type", "application/geo+json")
	h.writeJSON(writer, http.StatusOK, feature)
}

// rideRoads are the roads of the MyWhoosh world a line was ridden in, or nil
// where no world is found under it: a MyWhoosh summary names none.
func (h *Handler) rideRoads(platform string, line [][2]float64) *activityRoadsView {
	if platform != activities.ProviderMyWhoosh || h.virtualRoads == nil {
		return nil
	}
	roads, found := h.virtualRoads(line)
	if !found {
		return nil
	}

	return &activityRoadsView{World: roads.World, Lines: roads.Lines}
}

// rideWorld names the virtual platform that recorded one indoor ride, empty for
// none, and the world it was ridden in. view is nil for a world this service
// has no artwork of, which is every MyWhoosh one.
func (h *Handler) rideWorld(
	ctx context.Context, targetID string, id int64,
) (view *activityWorldView, platform string, err error) {
	provider, summary, err := h.state.ActivityProviderSummary(ctx, targetID, id)
	if err != nil {
		return nil, "", fmt.Errorf("reading which provider recorded a ride: %w", err)
	}
	if provider != activities.ProviderZwift && provider != activities.ProviderMyWhoosh {
		return nil, "", nil
	}
	if provider == activities.ProviderMyWhoosh || h.zwiftWorldOf == nil {
		return nil, provider, nil
	}
	world, found := h.zwiftWorldOf(summary)
	if !found {
		return nil, provider, nil
	}

	return &activityWorldView{
		ID:   world.ID,
		Name: world.Name,
		Bounds: activityWorldBoundsView{
			North: world.North, West: world.West, South: world.South, East: world.East,
		},
		MapURL:            "/v1/zwift/worlds/" + strconv.FormatInt(world.ID, 10) + "/map",
		ImageQuarterTurns: world.ImageQuarterTurns,
	}, provider, nil
}

// GetActivitySeries serves one named series of one activity's samples, scoped
// exactly as its track is and indexed 1:1 with the coordinates that track
// carries. A series no sample of the ride recorded is not found, so a page can
// tell a bicycle with no meter from one whose meter dropped out.
func (h *Handler) GetActivitySeries(writer http.ResponseWriter, request *http.Request) {
	// The served surface refuses a non-numeric id and an unnamed series before
	// they reach here.
	id, idErr := strconv.ParseInt(request.PathValue("activityId"), 10, 64)
	if idErr != nil {
		h.notFound(writer)

		return
	}
	name := activities.SeriesName(request.PathValue("series"))
	targetID, found, err := h.readableTarget(request.Context(), request.URL.Query().Get("target"))
	if err != nil {
		h.unavailable(writer)

		return
	}
	if !found {
		h.notFound(writer)

		return
	}
	_, typeID, stored, stateErr := h.state.ActivityRecordsState(request.Context(), targetID, id)
	if stateErr != nil {
		h.unavailable(writer)

		return
	}
	if !stored {
		h.notFound(writer)

		return
	}
	rows, rowsErr := h.state.ActivitySeries(request.Context(), targetID, id)
	if rowsErr != nil {
		h.unavailable(writer)

		return
	}
	readings, present := activities.Series(rows, name)
	if name == activities.SeriesAheadOfPrediction {
		readings, present, err = h.aheadOfPrediction(request.Context(), targetID, id, len(rows))
		if err != nil {
			h.unavailable(writer)

			return
		}
	}
	if !present {
		h.notFound(writer)

		return
	}
	view := activitySeriesView{Series: string(name), Values: seriesValues(readings)}
	// Outdoors a moment of coasting or soft pedalling reads like a lost sensor.
	if slices.Contains(h.indoorTypes, typeID) {
		short, long := activities.SensorDrops(rows, name)
		view.ShortDrops, view.LongDrops = sensorDropViews(short), sensorDropViews(long)
	}
	h.writeJSON(writer, http.StatusOK, view)
}

// availableSeries names the series GetActivitySeries would serve for one ride.
// A prediction that cannot be read is still named, so a reader who asks for it
// learns that it failed rather than that the ride has none.
func (h *Handler) availableSeries(
	ctx context.Context, targetID string, id int64,
) ([]activities.SeriesName, error) {
	rows, err := h.state.ActivitySeries(ctx, targetID, id)
	if err != nil {
		return nil, fmt.Errorf("reading which series a ride holds: %w", err)
	}
	available := activities.RecordedSeries(rows)
	_, present, predictionErr := h.aheadOfPrediction(ctx, targetID, id, len(rows))
	if present || predictionErr != nil {
		available = append(available, activities.SeriesAheadOfPrediction)
	}

	return available, nil
}

func sensorDropViews(drops []activities.Drop) []sensorDropView {
	views := make([]sensorDropView, len(drops))
	for index, drop := range drops {
		views[index] = sensorDropView(drop)
	}

	return views
}

// aheadOfPrediction reads one ride's clock along its matched route against that
// route's current prediction. A ride with no clock, or a route with no
// prediction for its stored line, has no such series. The line and prediction
// are read from one row, so they cannot come from two library states.
func (h *Handler) aheadOfPrediction(
	ctx context.Context, targetID string, id int64, samples int,
) ([]activities.Reading, bool, error) {
	key, clock, found, err := h.state.ActivityRouteClock(ctx, targetID, id)
	if err != nil {
		return nil, false, fmt.Errorf("reading a ride's route clock: %w", err)
	}
	if !found {
		return nil, false, nil
	}
	_, coordinates, encoded, known, err := h.state.StageGeometry(
		ctx, key.Provider(), key.SourceRouteID(), key.StageOrder())
	if err != nil {
		return nil, false, fmt.Errorf("reading a stage's predicted moving time: %w", err)
	}
	if !known || len(encoded) == 0 {
		return nil, false, nil
	}
	var positions [][]float64
	var cumulative []float64
	if err := json.Unmarshal(coordinates, &positions); err != nil {
		return nil, false, fmt.Errorf("reading a stage's line: %w", err)
	}
	if err := json.Unmarshal(encoded, &cumulative); err != nil {
		return nil, false, fmt.Errorf("reading a stage's predicted moving time: %w", err)
	}
	line := make([]measure.Coordinate, 0, len(positions))
	for _, position := range positions {
		if len(position) < 2 {
			return nil, false, errors.New("reading a stage's line: a position needs a longitude and a latitude")
		}
		line = append(line, measure.Coordinate{Longitude: position[0], Latitude: position[1]})
	}
	readings, ok := activities.AheadOfPrediction(line, cumulative, clock, samples)

	return readings, ok, nil
}

// GetActivitySplits serves one activity cut into kilometres, scoped exactly as
// its track is. A ride whose samples are not stored, or that recorded no
// distance to cut by, is served an empty list: a splits table with no rows says
// what it needs to, and there is no error to report.
func (h *Handler) GetActivitySplits(writer http.ResponseWriter, request *http.Request) {
	// The served surface refuses a non-numeric id before it reaches here.
	id, idErr := strconv.ParseInt(request.PathValue("activityId"), 10, 64)
	if idErr != nil {
		h.notFound(writer)

		return
	}
	targetID, found, err := h.readableTarget(request.Context(), request.URL.Query().Get("target"))
	if err != nil {
		h.unavailable(writer)

		return
	}
	if !found {
		h.notFound(writer)

		return
	}
	_, _, stored, stateErr := h.state.ActivityRecordsState(request.Context(), targetID, id)
	if stateErr != nil {
		h.unavailable(writer)

		return
	}
	// Only a ride this service holds no summary for is missing.
	if !stored {
		h.notFound(writer)

		return
	}
	rows, rowsErr := h.state.ActivitySeries(request.Context(), targetID, id)
	if rowsErr != nil {
		h.unavailable(writer)

		return
	}
	h.writeJSON(writer, http.StatusOK, activitySplitsView{
		Splits: splitViews(activities.Splits(rows, splitMetres)),
	})
}

// splitMetres is the stretch a ride is cut into. This service reads in
// kilometres everywhere a rider sees a distance, and splits are no exception.
const splitMetres = 1000

// splitViews is the wire form of a ride's splits: a mean where the stretch
// carried the series, absent where it carried none.
func splitViews(splits []activities.Split) []activitySplitView {
	views := make([]activitySplitView, len(splits))
	for index, split := range splits {
		views[index] = activitySplitView{
			DistanceMetres: split.DistanceMetres,
			MovingSeconds:  split.MovingSeconds,
			AscentMetres:   split.AscentMetres,
			HeartRateBPM:   known(split.HeartRateBPM),
			PowerWatts:     known(split.PowerWatts),
		}
	}

	return views
}

// GetActivityHeartRateDistribution serves how long one activity held each
// whole heart rate, scoped exactly as its zones are: a ride whose zones are
// withheld below the coverage floor, or that has no derived row, is `404`.
func (h *Handler) GetActivityHeartRateDistribution(writer http.ResponseWriter, request *http.Request) {
	// The served surface refuses a non-numeric id before it reaches here.
	id, idErr := strconv.ParseInt(request.PathValue("activityId"), 10, 64)
	if idErr != nil {
		h.notFound(writer)

		return
	}
	targetID, found, err := h.readableTarget(request.Context(), request.URL.Query().Get("target"))
	if err != nil {
		h.unavailable(writer)

		return
	}
	if !found {
		h.notFound(writer)

		return
	}
	// ponytail: reads every derived row for the target to reach one ride's;
	// a single-ride metrics query is the upgrade once this endpoint matters.
	metricsByID, metricsErr := h.state.ActivityMetrics(request.Context(), targetID)
	if metricsErr != nil {
		h.unavailable(writer)

		return
	}
	metrics, ok := metricsByID[id]
	if !ok || !metrics.Load.HasZones {
		h.notFound(writer)

		return
	}
	samples, samplesErr := h.state.ActivityRideSamples(request.Context(), targetID, id)
	if samplesErr != nil {
		h.unavailable(writer)

		return
	}
	heartRate := measure.CapHeartRate(samples.HeartRate, metrics.Load.Inputs.MaxHeartRateBPM)
	distribution := trainingload.TimeAtHeartRate(heartRate)
	if len(distribution.Seconds) == 0 {
		h.notFound(writer)

		return
	}
	h.writeJSON(writer, http.StatusOK, activityHeartRateDistributionView{
		FromBpm: distribution.FromBPM,
		Seconds: distribution.Seconds,
	})
}

// known is a reading's value where it has one, and nothing at all where it does
// not.
func known(reading activities.Reading) *float64 {
	if !reading.Known {
		return nil
	}

	return &reading.Value
}

// seriesValues is the wire form of one series: a value where the sample carried
// one, null where it carried none.
func seriesValues(readings []activities.Reading) []*float64 {
	values := make([]*float64, len(readings))
	// One backing array for the whole series, rather than one allocation per
	// sample; a ride can hold twenty thousand of them.
	known := make([]float64, len(readings))
	for index := range readings {
		if readings[index].Known {
			known[index] = readings[index].Value
			values[index] = &known[index]
		}
	}

	return values
}

// activityTrackFeature draws the Feature one track is served as: the line, the
// box around it, and the altitudes beside it — null where a sample recorded
// none, absent only when none did. A ride with no line carries only its state.
func activityTrackFeature(
	track []activities.TrackPoint, state activities.RecordsState, steps []activities.WeatherStep,
) activityTrackView {
	if len(track) < 2 {
		// No line to draw, but a ride sampled at one point still has weather, and
		// the page can still say what it was ridden through.
		return activityTrackView{
			Type: "Feature",
			Properties: activityTrackPropertyView{
				State:   absentTrackState(state),
				Weather: rideWeatherSteps(steps),
			},
		}
	}
	coordinates := make([][2]float64, 0, len(track))
	altitudes := make([]*float64, 0, len(track))
	estimates := make([]*float64, 0, len(track))
	// One backing array per series, rather than one allocation per sample.
	recorded := make([]float64, len(track))
	estimated := make([]float64, len(track))
	anyAltitude, anyEstimate := false, false
	west, south := track[0].Longitude, track[0].Latitude
	east, north := west, south
	for index, point := range track {
		coordinates = append(coordinates, [2]float64{point.Longitude, point.Latitude})
		if point.HasAltitude {
			recorded[index] = point.AltitudeMetres
			altitudes = append(altitudes, &recorded[index])
			anyAltitude = true
		} else {
			altitudes = append(altitudes, nil)
		}
		if point.HasEstimatedPower {
			estimated[index] = point.EstimatedPowerWatts
			estimates = append(estimates, &estimated[index])
			anyEstimate = true
		} else {
			estimates = append(estimates, nil)
		}
		west, east = min(west, point.Longitude), max(east, point.Longitude)
		south, north = min(south, point.Latitude), max(north, point.Latitude)
	}
	view := activityTrackView{
		Type:       "Feature",
		BBox:       []float64{west, south, east, north},
		Geometry:   &trackLineStringView{Type: "LineString", Coordinates: coordinates},
		Properties: activityTrackPropertyView{State: trackStateStored},
	}
	if anyAltitude {
		view.Properties.AltitudeMetres = altitudes
	}
	if anyEstimate {
		view.Properties.EstimatedPowerWatts = estimates
	}
	view.Properties.Weather = rideWeatherSteps(steps)

	return view
}

// absentTrackState tells the three reasons a stored ride has no line apart: its
// samples are still awaited, its file did not decode, or too few of them
// carried a position to draw one.
func absentTrackState(state activities.RecordsState) string {
	switch state {
	case activities.RecordsPending:
		return trackStatePending
	case activities.RecordsUnreadable:
		return trackStateUnreadable
	case activities.RecordsStored:
	}

	return trackStateEmpty
}

// activityWindow reads the requested window. An unset from is no lower bound
// at all; an unset to defaults to now.
func (h *Handler) activityWindow(writer http.ResponseWriter, rawFrom, rawTo string) (from, to time.Time, ok bool) {
	// Stored start times are whole UTC seconds, so the window is read as such:
	// a fractional second or an offset must not move a ride across its edge.
	to = h.now().UTC().Truncate(time.Second)
	if rawTo != "" {
		parsed, err := time.Parse(time.RFC3339Nano, rawTo)
		if err != nil {
			h.error(writer, http.StatusBadRequest, "invalid_request", "to is not an RFC3339 timestamp")

			return time.Time{}, time.Time{}, false
		}
		to = parsed.UTC().Truncate(time.Second)
	}
	if rawFrom != "" {
		parsed, err := time.Parse(time.RFC3339Nano, rawFrom)
		if err != nil {
			h.error(writer, http.StatusBadRequest, "invalid_request", "from is not an RFC3339 timestamp")

			return time.Time{}, time.Time{}, false
		}
		from = parsed.UTC().Truncate(time.Second)
	}
	if from.After(to) {
		h.error(writer, http.StatusBadRequest, "invalid_request", "the window must not end before it starts")

		return time.Time{}, time.Time{}, false
	}

	return from, to, true
}

// readableTarget resolves the target a caller may read: the one they named
// when they may see it, otherwise their own. Ownership is the rule the status
// view uses — the subject the target records as its owner. found is false for
// a caller with no target of their own, and for a named target they may not
// read.
func (h *Handler) readableTarget(ctx context.Context, requested string) (targetID string, found bool, err error) {
	identity := identityOf(ctx)
	if visitErr := h.state.ForEachTarget(ctx, func(id, _, ownerSubject string) error {
		own := ownerSubject == identity.Subject
		if requested == "" && own && !found {
			targetID, found = id, true
		}
		if requested != "" && id == requested && (identity.Admin || own) {
			targetID, found = id, true
		}

		return nil
	}); visitErr != nil {
		return "", false, fmt.Errorf("listing targets: %w", visitErr)
	}

	return targetID, found, nil
}

// ReanalyseActivity starts a fresh analysis of one ride of the target the list
// would serve. Not found when analysis is off, and for a ride with no figures.
func (h *Handler) ReanalyseActivity(writer http.ResponseWriter, request *http.Request) {
	id, idErr := strconv.ParseInt(request.PathValue("activityId"), 10, 64)
	if idErr != nil || !h.registers(TaskActivityReanalyse) {
		h.notFound(writer)

		return
	}
	targetID, found, err := h.readableTarget(request.Context(), request.URL.Query().Get("target"))
	if err != nil {
		h.unavailable(writer)

		return
	}
	if found {
		derived, metricsErr := h.state.ActivityMetrics(request.Context(), targetID)
		if metricsErr != nil {
			h.unavailable(writer)

			return
		}
		_, found = derived[id]
	}
	if !found {
		h.notFound(writer)

		return
	}
	h.accepted(writer, func() bool { return h.tasks.Run(TaskActivityReanalyse, ActivityRecordArgument(targetID, id)) })
}
