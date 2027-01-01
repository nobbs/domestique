package httpapi

import (
	"encoding/json"
	"time"

	activities "github.com/nobbs/domestique/internal/activity"
	openapi "github.com/nobbs/domestique/internal/httpapi/contract"
)

// wireTime renders an instant the way the contract declares every timestamp:
// UTC, at second resolution, so one instant has one spelling regardless of the
// timezone the service runs in.
func wireTime(at time.Time) time.Time {
	return at.UTC().Truncate(time.Second)
}

// optionalTime is wireTime for a field the contract marks optional. A zero
// instant is the absent case, which is a different fact from an instant that
// happens to be the epoch.
func optionalTime(at time.Time) *time.Time {
	if at.IsZero() {
		return nil
	}
	rendered := wireTime(at)

	return &rendered
}

// optionalBool omits a false rather than serving it, which is what the
// ",omitempty" on a plain bool field used to do. Absent and false mean the
// same thing to the page in every place this is used.
func optionalBool(value bool) *bool {
	if !value {
		return nil
	}

	return &value
}

// optionalString omits an empty string rather than serving one, which is what
// the ",omitempty" on a plain string field used to do before these shapes came
// from the contract.
func optionalString(value string) *string {
	if value == "" {
		return nil
	}

	return &value
}

// optionalIntervalSeconds omits a task with no fixed gap between runs rather
// than serving a zero that would read as one running every instant.
func optionalIntervalSeconds(interval time.Duration) *int {
	seconds := int(interval.Round(time.Second) / time.Second)
	if seconds <= 0 {
		return nil
	}

	return &seconds
}

// boolValue and stringValue read an omitted field back as the value its
// absence stands for, which is the direction a submitted body travels.
func boolValue(value *bool) bool {
	return value != nil && *value
}

func stringValue(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}

// The wire shapes come from api/openapi.yaml through the generated contract
// package. What stays here is the geometry Feature, whose coordinates, surface
// ranges and cumulative seconds are served as json.RawMessage straight from
// storage rather than decoded and re-encoded on every request.

// geometryView is a GeoJSON Feature carrying one stage's stored geometry. The
// coordinates pass through as stored, so no decode and re-encode is needed.
type geometryView struct {
	Type       string               `json:"type"`
	BBox       []float64            `json:"bbox"`
	Geometry   lineStringView       `json:"geometry"`
	Properties geometryPropertyView `json:"properties"`
}

// activityTrackView is a GeoJSON Feature carrying one activity's recorded
// track. A ride has none of a route's library metadata, so it has its own.
type activityTrackView struct {
	Type string `json:"type"`
	// A ride with no line to draw is the unlocated Feature GeoJSON allows rather
	// than a degenerate line: the box is left out and the geometry is null.
	BBox       []float64                 `json:"bbox,omitempty"`
	Geometry   *trackLineStringView      `json:"geometry"`
	Properties activityTrackPropertyView `json:"properties"`
}

// The states a track is served in: the line is here, its samples are not
// downloaded yet, too few of them carried a position, the file did not
// decode, or the ride was recorded indoors and so was never given a line.
const (
	trackStateStored     = "stored"
	trackStatePending    = "pending"
	trackStateEmpty      = "empty"
	trackStateUnreadable = "unreadable"
	trackStateIndoor     = "indoor"
)

type trackLineStringView struct {
	Type        string       `json:"type"`
	Coordinates [][2]float64 `json:"coordinates"`
}

type activityTrackPropertyView struct {
	// World is the virtual world an indoor ride was ridden in, present only for
	// one this service knows the map of. Its line is a world's coordinates, not
	// the ground's, so it is drawn over that world's artwork and nothing else.
	World *activityWorldView `json:"world,omitempty"`
	// Roads are those of a world without artwork, in the line's own coordinates.
	Roads *activityRoadsView `json:"roads,omitempty"`
	// State is why a ride carries no line, and is "stored" where it carries one.
	State string `json:"state"`
	// AltitudeMetres is the altitude at each coordinate, indexed 1:1 with them;
	// nil where that sample recorded none. Absent unless at least one did.
	AltitudeMetres []*float64 `json:"altitudeMetres,omitempty"`
	// EstimatedPowerWatts is what this service worked out from the track, for a
	// bicycle carrying no meter, indexed the same way. Its own field rather than
	// a power field, so nothing can serve it as a measurement.
	EstimatedPowerWatts []*float64 `json:"estimatedPowerWatts,omitempty"`
	// AvailableSeries names the series the series endpoint would serve for this
	// ride: empty for none, and nil, which omits it, for a ride with no line.
	AvailableSeries []activities.SeriesName `json:"availableSeries,omitzero"`
	// Weather is what the ride was actually ridden through, one row per step of
	// it rather than one per coordinate: the provider answers by the hour or the
	// quarter hour, and a ride keeps whichever step it was first given.
	Weather []openapi.RideWeatherStep `json:"weather,omitempty"`
}

// activityRoadsView is the roads of one virtual world, longitude first.
type activityRoadsView struct {
	World string         `json:"world"`
	Lines [][][2]float64 `json:"lines"`
}

// activityWorldView names one virtual world, the box its coordinates fall in,
// and where this service serves its map artwork from.
type activityWorldView struct {
	Name   string                  `json:"name"`
	MapURL string                  `json:"mapUrl"`
	Bounds activityWorldBoundsView `json:"bounds"`
	ID     int64                   `json:"id"`
	// ImageQuarterTurns is how many quarter turns clockwise the reader has to
	// turn the artwork by before the bounds above describe it.
	ImageQuarterTurns int `json:"imageQuarterTurns"`
}

// activityWorldBoundsView is a world's corners, in degrees.
type activityWorldBoundsView struct {
	North float64 `json:"north"`
	West  float64 `json:"west"`
	South float64 `json:"south"`
	East  float64 `json:"east"`
}

// activitySeriesView is one named series of one ride's samples, indexed 1:1
// with the coordinates its track is served as; nil where that sample recorded
// nothing. A ride carrying nothing of the series is not found rather than
// served as a column of nulls.
type activitySeriesView struct {
	Series     string           `json:"series"`
	Values     []*float64       `json:"values"`
	ShortDrops []sensorDropView `json:"shortDrops,omitempty"`
	LongDrops  []sensorDropView `json:"longDrops,omitempty"`
}

// sensorDropView is a stretch of samples a sensor dropped out over, by index,
// both ends included.
type sensorDropView struct {
	From int `json:"from"`
	To   int `json:"to"`
}

// activitySplitView is one kilometre of a ride. Heart rate and power are
// pointers because a stretch whose samples carried neither has neither, which
// is not the same as having nought of them.
type activitySplitView struct {
	HeartRateBPM   *float64 `json:"heartRateBpm,omitempty"`
	PowerWatts     *float64 `json:"powerWatts,omitempty"`
	DistanceMetres float64  `json:"distanceMetres"`
	MovingSeconds  float64  `json:"movingSeconds"`
	AscentMetres   float64  `json:"ascentMetres"`
}

type activitySplitsView struct {
	Splits []activitySplitView `json:"splits"`
}

// activityHeartRateDistributionView is how long a ride held each whole heart
// rate, lowest first, contiguous from FromBpm.
type activityHeartRateDistributionView struct {
	Seconds []float64 `json:"seconds"`
	FromBpm int       `json:"fromBpm"`
}

type lineStringView struct {
	Type        string          `json:"type"`
	Coordinates json.RawMessage `json:"coordinates"`
}

// geometrySurfaceView reports what is known about the ground a stage covers. It
// is one nullable group rather than loose fields so a client can tell "not
// classified" from "classified and nothing matched": the group is absent in the
// first case, and present with a matched length of zero in the second.
type geometrySurfaceView struct {
	// Ranges are index spans into this feature's coordinates, passed through as
	// stored. They tile the whole geometry rather than only its surveyed parts: an
	// unsurveyed stretch travels as an `unknown` range in its own place.
	// MatchedMetres alone answers how much of the stage the classes describe.
	Ranges        json.RawMessage `json:"ranges"`
	MatchedMetres float64         `json:"matchedMetres"`
}

type geometryPropertyView struct {
	Surface         *geometrySurfaceView `json:"surface,omitempty"`
	Provider        string               `json:"provider"`
	Title           string               `json:"title"`
	SourceRouteName string               `json:"sourceRouteName"`
	RouteName       string               `json:"routeName"`
	// CumulativeSeconds is the predicted moving time at each coordinate, indexed
	// 1:1 with the feature's coordinates and passed through as stored. Absent —
	// never zero-filled — whenever nothing has predicted this exact geometry.
	CumulativeSeconds  json.RawMessage `json:"cumulativeSeconds,omitempty"`
	DistanceMetres     float64         `json:"distanceMetres"`
	AscentMetres       float64         `json:"ascentMetres"`
	DescentMetres      float64         `json:"descentMetres"`
	MaxGradientPercent float64         `json:"maxGradientPercent"`
	SourceRouteID      int64           `json:"sourceRouteId"`
	PointCount         int             `json:"pointCount"`
	StageOrder         int             `json:"stageOrder"`
}
