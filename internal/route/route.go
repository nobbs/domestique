// Package route owns validated route values. A route is one ride's worth of
// geometry: a whole Komoot tour, or one stage of a VeloPlanner source route.
package route

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/nobbs/domestique/internal/measure"
)

// gradientWindowMetres is the shortest span a gradient is measured over. It
// matches the elevation normalizer's median window.
const gradientWindowMetres = 100.0

// Provider names which upstream issued a route's source route ID. Two providers
// may issue the same numeric ID, so that ID alone is not unique.
type Provider string

// ProviderVeloPlanner names the original upstream source. Naming it does not
// change what a VeloPlanner route's ExternalID renders as.
const ProviderVeloPlanner Provider = "veloplanner"

// ProviderKomoot names the second source the webui and its demo library
// distinguish. No adapter reads Komoot yet; only the demo library sets it.
const ProviderKomoot Provider = "komoot"

// ProviderLocal names the plan source: routes this service composes itself
// from an admin-drawn plan, with no upstream account behind them.
const ProviderLocal Provider = "local"

// Key is the stable identity of one route.
type Key struct {
	provider      Provider
	sourceRouteID int64
	stageOrder    int
}

// NewKey builds a route identity from its parts, for a caller that has not
// constructed a Route — a stored mapping row, or a served address.
func NewKey(provider Provider, sourceRouteID int64, stageOrder int) Key {
	return Key{provider: provider, sourceRouteID: sourceRouteID, stageOrder: stageOrder}
}

// Provider returns which upstream source issued the route's source route ID.
func (k Key) Provider() Provider {
	return k.provider
}

// SourceRouteID returns the immutable source route identifier.
func (k Key) SourceRouteID() int64 {
	return k.sourceRouteID
}

// StageOrder returns the route's one-based order within its source route.
func (k Key) StageOrder() int {
	return k.stageOrder
}

// ExternalID returns the deterministic Wahoo external identifier for the route,
// and is the only place one is rendered: it is the string that proves ownership
// before a delete. The `stage` segment is frozen — ownership is matched against
// it, so respelling it would orphan the library rather than rename anything.
func (k Key) ExternalID() string {
	return externalIDPrefix + fmt.Sprintf("%s:%d:stage:%d", k.provider, k.sourceRouteID, k.stageOrder)
}

// externalIDPrefix is what every external ID this service issues begins with,
// and the whole of what distinguishes a route it owns from one it must not touch.
const externalIDPrefix = "domestique:"

// OwnsExternalID reports whether an external ID read back from a destination was
// issued by this service. The prefix is the entire evidence of ownership: a
// destination route carrying none, or another tool's, is not ours to touch.
func OwnsExternalID(externalID string) bool {
	return strings.HasPrefix(externalID, externalIDPrefix)
}

// Line is a geometry's positions without their elevations.
func Line(points []Point) []measure.Coordinate {
	line := make([]measure.Coordinate, len(points))
	for index := range points {
		line[index] = points[index].Coordinate()
	}

	return line
}

// Point is one geographic point in a route geometry.
type Point struct {
	Elevation *float64
	Longitude float64
	Latitude  float64
}

// Coordinate returns the point's position on the sphere, without its elevation.
func (p Point) Coordinate() measure.Coordinate {
	return measure.Coordinate{Latitude: p.Latitude, Longitude: p.Longitude}
}

// Bounds is the axis-aligned geographic extent of a route geometry.
type Bounds struct {
	MinLongitude float64
	MinLatitude  float64
	MaxLongitude float64
	MaxLatitude  float64
}

// Summary is stored, display-oriented metadata for one route: a read model
// shared between the persistence adapter and the HTTP layer. It carries no
// geometry.
type Summary struct {
	// MovingSeconds is the predicted moving time, nil when no coefficient file is
	// configured, the route has no usable elevation, or nothing has predicted it.
	MovingSeconds      *float64
	SourceRevision     string
	RouteName          string
	Provider           Provider
	ContentHash        string
	SourceRouteName    string
	Bounds             Bounds
	DistanceMetres     float64
	AscentMetres       float64
	DescentMetres      float64
	MaxGradientPercent float64
	SourceRouteID      int64
	PointCount         int
	StageOrder         int
}

// Title returns the device-facing title for the summarised route.
func (s *Summary) Title() string {
	if s.RouteName == "" {
		return s.SourceRouteName
	}

	return s.SourceRouteName + " — " + s.RouteName
}

// Route is a validated, immutable route.
type Route struct {
	revision        string
	sourceRouteName string
	routeName       string
	contentHash     string
	geometry        []Point
	key             Key
}

// NewRoute validates and copies a route.
func NewRoute(
	provider Provider,
	sourceRouteID int64,
	stageOrder int,
	revision string,
	sourceRouteName string,
	routeName string,
	geometry []Point,
	contentHash string,
) (Route, error) {
	if provider == "" {
		return Route{}, errors.New("provider is required")
	}
	if sourceRouteID <= 0 {
		return Route{}, errors.New("source route ID must be positive")
	}
	if stageOrder <= 0 {
		return Route{}, errors.New("stage order must be positive")
	}
	if revision == "" {
		return Route{}, errors.New("source revision is required")
	}
	if contentHash == "" {
		return Route{}, errors.New("content hash is required")
	}
	if len(geometry) < 2 {
		return Route{}, errors.New("route requires at least two points")
	}

	copied := slices.Clone(geometry)
	for index, point := range copied {
		if err := validatePoint(point); err != nil {
			return Route{}, fmt.Errorf("geometry point %d: %w", index, err)
		}
		if point.Elevation != nil {
			elevation := *point.Elevation
			copied[index].Elevation = &elevation
		}
	}

	return Route{
		key:             Key{provider: provider, sourceRouteID: sourceRouteID, stageOrder: stageOrder},
		revision:        revision,
		sourceRouteName: sourceRouteName,
		routeName:       routeName,
		geometry:        copied,
		contentHash:     contentHash,
	}, nil
}

// Key returns the stable identity of the route.
func (s *Route) Key() Key {
	return s.key
}

// Revision returns the source revision for change detection.
func (s *Route) Revision() string {
	return s.revision
}

// SourceRouteName returns the mutable source route title.
func (s *Route) SourceRouteName() string {
	return s.sourceRouteName
}

// RouteName returns the mutable route title, as the source spells it.
func (s *Route) RouteName() string {
	return s.routeName
}

// Title returns the device-facing title for the route.
func (s *Route) Title() string {
	if s.routeName == "" {
		return s.sourceRouteName
	}

	return s.sourceRouteName + " — " + s.routeName
}

// ContentHash returns the deterministic route-content hash.
func (s *Route) ContentHash() string {
	return s.contentHash
}

// Geometry returns a defensive copy of the validated route geometry.
func (s *Route) Geometry() []Point {
	points := slices.Clone(s.geometry)
	for index, point := range points {
		if point.Elevation != nil {
			elevation := *point.Elevation
			points[index].Elevation = &elevation
		}
	}

	return points
}

// DistanceMetres returns the cumulative great-circle length of the route
// geometry. A route with fewer than two points has zero length.
func (s *Route) DistanceMetres() float64 {
	total := 0.0
	for index := 1; index < len(s.geometry); index++ {
		total += measure.HaversineMetres(s.geometry[index-1].Coordinate(), s.geometry[index].Coordinate())
	}

	return total
}

// Bounds returns the extent of the route geometry for map framing; zero without
// geometry. A route crossing the antimeridian reports a box spanning most of the
// globe, which is a wide viewport rather than incorrect geometry.
func (s *Route) Bounds() Bounds {
	if len(s.geometry) == 0 {
		return Bounds{}
	}

	first := s.geometry[0]
	bounds := Bounds{
		MinLongitude: first.Longitude,
		MinLatitude:  first.Latitude,
		MaxLongitude: first.Longitude,
		MaxLatitude:  first.Latitude,
	}
	for _, point := range s.geometry[1:] {
		bounds.MinLongitude = min(bounds.MinLongitude, point.Longitude)
		bounds.MinLatitude = min(bounds.MinLatitude, point.Latitude)
		bounds.MaxLongitude = max(bounds.MaxLongitude, point.Longitude)
		bounds.MaxLatitude = max(bounds.MaxLatitude, point.Latitude)
	}

	return bounds
}

// ElevationGainMetres returns the total ascent in the route profile, summing the
// positive steps as stored. Only meaningful on a smoothed profile: raw satellite
// altitude noise summed over thousands of points inflates the total badly. A
// route without full elevation reports zero.
func (s *Route) ElevationGainMetres() float64 {
	if !s.hasCompleteElevation() {
		return 0
	}

	return measure.AscentMetres(s.altitudes())
}

// ElevationLossMetres returns the total descent in the route profile, summing
// the negative steps as stored. Same profile, same guard as
// ElevationGainMetres — see its comment for why raw altitude cannot be summed
// directly.
func (s *Route) ElevationLossMetres() float64 {
	if !s.hasCompleteElevation() {
		return 0
	}

	return measure.DescentMetres(s.altitudes())
}

// MaxGradientPercent returns the steepest sustained gradient, measured across a
// window of at least gradientWindowMetres rather than between adjacent points,
// where altitude error dominates. Zero without a complete profile.
func (s *Route) MaxGradientPercent() float64 {
	profile, ok := s.profile()
	if !ok {
		return 0
	}

	return profile.MaxGradientPercent(gradientWindowMetres)
}

func (s *Route) hasCompleteElevation() bool {
	if len(s.geometry) < 2 {
		return false
	}
	for _, point := range s.geometry {
		if point.Elevation == nil {
			return false
		}
	}

	return true
}

// altitudes is the route's elevation series, for a route known to carry one at
// every point.
func (s *Route) altitudes() []float64 {
	altitudes := make([]float64, len(s.geometry))
	for index, point := range s.geometry {
		altitudes[index] = *point.Elevation
	}

	return altitudes
}

// profile is the route's altitude against its cumulative distance, built on
// each call; only the gradient needs the distances, so only it pays for them.
func (s *Route) profile() (measure.Profile, bool) {
	if !s.hasCompleteElevation() {
		return measure.Profile{}, false
	}

	return measure.ProfileOf(CumulativeMetres(s.geometry), s.altitudes())
}

// CumulativeMetres returns the running great-circle distance along points,
// one entry per point with the first at zero. Nil for empty input.
//
// See docs/specs/measurement.md §Spherical distance.
func CumulativeMetres(points []Point) []float64 {
	if len(points) == 0 {
		return nil
	}
	coordinates := make([]measure.Coordinate, len(points))
	for index, point := range points {
		coordinates[index] = point.Coordinate()
	}

	return measure.CumulativeMetres(coordinates)
}

func validatePoint(point Point) error {
	if math.IsNaN(point.Longitude) || math.IsInf(point.Longitude, 0) ||
		point.Longitude < -180 || point.Longitude > 180 {
		return errors.New("longitude is outside the valid range")
	}
	if math.IsNaN(point.Latitude) || math.IsInf(point.Latitude, 0) ||
		point.Latitude < -90 || point.Latitude > 90 {
		return errors.New("latitude is outside the valid range")
	}
	if point.Elevation != nil && (math.IsNaN(*point.Elevation) ||
		math.IsInf(*point.Elevation, 0)) {
		return errors.New("elevation is not finite")
	}

	return nil
}
