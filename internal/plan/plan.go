// Package plan owns the admin-composed local route source: waypoints and a
// routing profile, measured through the same path a preview and a save both
// use, and the published subset that becomes this service's own route
// inventory. It never persists anything itself; a Store implementation does.
package plan

import (
	"context"
	cryptorand "crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"math/big"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nobbs/domestique/internal/elevation"
	"github.com/nobbs/domestique/internal/measure"
	"github.com/nobbs/domestique/internal/region"
	"github.com/nobbs/domestique/internal/route"
)

// Profile is a routing engine profile a plan is drawn against.
type Profile string

// The routing profiles the engine accepts; no others are valid.
const (
	Trekking Profile = "trekking"
	Fastbike Profile = "fastbike"
	Gravel   Profile = "gravel"
)

// ParseProfile validates a stored or submitted profile string.
func ParseProfile(value string) (Profile, error) {
	switch profile := Profile(value); profile {
	case Trekking, Fastbike, Gravel:
		return profile, nil
	default:
		return "", fmt.Errorf("%w: unknown profile %q", ErrInvalid, value)
	}
}

const (
	minWaypoints = 2
	// maxWaypoints must match the contract's maxItems and fit httpapi's
	// maximumPlanBytes; the routing engine itself accepts far more.
	maxWaypoints  = 200
	maxNameLength = 120
	// maxAvoid bounds how many areas one plan may route around.
	maxAvoid = 20
	// minAvoidRadiusMetres and maxAvoidRadiusMetres bound an area's size: a few
	// metres is one junction, a few kilometres is a town.
	minAvoidRadiusMetres = 10.0
	maxAvoidRadiusMetres = 5000.0
)

// ErrVersionMismatch reports a replace or delete whose expected version no
// longer matches what is stored.
var ErrVersionMismatch = errors.New("plan: version does not match")

// ErrNotFound reports an operation against a plan ID that does not exist.
var ErrNotFound = errors.New("plan: not found")

// ErrRouting reports that the routing engine could not route a set of
// waypoints. Route wraps it around the engine's own error, so a caller can
// test for it with errors.Is without seeing what the engine said.
var ErrRouting = errors.New("plan: routing failed")

// ErrRoutingLimited reports a routing failure the engine asked to be retried
// later. A Router wraps it; it always arrives inside ErrRouting as well.
var ErrRoutingLimited = errors.New("plan: routing engine asked to be retried later")

// ErrInvalid reports that a plan's own fields did not pass validation: its
// name, profile, waypoint count, or a waypoint's coordinates.
var ErrInvalid = errors.New("plan: invalid")

// Waypoint is one point an admin placed while drawing a plan.
type Waypoint struct {
	Longitude float64
	Latitude  float64
	// Straight is whether the leg arriving here is a straight line rather
	// than routed; never true for the first waypoint.
	Straight bool
}

// Avoid is a circle a plan's route keeps out of.
type Avoid struct {
	Longitude    float64
	Latitude     float64
	RadiusMetres float64
}

// Plan is an admin-composed route, from its waypoints to its routed geometry,
// exactly as a Store persists it.
type Plan struct {
	CreatedAt time.Time
	UpdatedAt time.Time
	Name      string
	Profile   Profile
	Waypoints []Waypoint
	// Avoid are the areas the route is kept out of, re-applied on every route.
	Avoid    []Avoid
	Geometry []route.Point
	// Progress and MovingSeconds are predicted on read, never stored: the
	// coefficients they are predicted with are replaced by a calibration.
	Progress []Progress
	// Pushing is measured when the plan is routed and stored with it: only the
	// engine's answer says which ways a rider walks.
	Pushing []Window
	// Turns are the engine's turn instructions, stored with the line they
	// were measured against; Cues is whether a course carries them.
	Turns []route.Cue
	// Outside is where the stored line leaves the enabled area, read against the
	// regions in force and never stored.
	Outside        []Excursion
	DistanceMetres float64
	AscentMetres   float64
	DescentMetres  float64
	MovingSeconds  float64
	ID             int64
	Version        int64
	Published      bool
	Cues           bool
}

// Revision is the source revision a published plan is synchronised under:
// the instant of its last replace.
func (p *Plan) Revision() string {
	return p.UpdatedAt.UTC().Format(revisionLayout)
}

// Router routes an ordered set of waypoints over a bike-preferring road
// network for one profile, returning the snapped line with an elevation per
// point.
type Router interface {
	Route(ctx context.Context, waypoints []Waypoint, profile Profile, avoid []Avoid) (Routed, error)
}

// Pace predicts a routed line's moving time, as this service predicts a
// stage's. A line whose elevation is incomplete has no prediction, which ok
// reports; that is not a failure.
type Pace interface {
	Predict(points []route.Point) (movingSeconds float64, cumulativeSeconds []float64, ok bool)
}

// Progress is how far into a plan one waypoint is, measured along the routed
// line rather than between waypoints. MovingSeconds is zero where the line
// carries no prediction.
type Progress struct {
	DistanceMetres float64
	MovingSeconds  float64
}

// Store owns plan persistence. ReplacePlan and DeletePlan report false,
// without writing anything, when expectedVersion no longer matches what is
// stored.
type Store interface {
	InsertPlan(ctx context.Context, plan *Plan) error
	GetPlan(ctx context.Context, id int64) (plan Plan, found bool, err error)
	ListPlans(ctx context.Context) ([]Plan, error)
	ListPublishedPlans(ctx context.Context) ([]Plan, error)
	ReplacePlan(ctx context.Context, plan *Plan, expectedVersion int64) (bool, error)
	DeletePlan(ctx context.Context, id, expectedVersion int64) (bool, error)
}

// Measured is a plan's routed and measured geometry, produced by the one path
// both a preview and a save use.
type Measured struct {
	Geometry []route.Point
	// Progress carries one entry per waypoint, in the order they were routed.
	Progress []Progress
	// Pushing is where the line runs along a way bicycles are refused and a
	// rider walks.
	Pushing []Window
	// Turns are the engine's turn instructions along the line, not yet named.
	Turns []route.Cue
	// Outside is where the line leaves the enabled area. One that does is
	// answered to a preview and never stored.
	Outside []Excursion
	// spots is where to read the street each turn leads onto, one per turn.
	spots          []Spot
	DistanceMetres float64
	AscentMetres   float64
	DescentMetres  float64
	// MovingSeconds is the whole line's predicted time, zero where the model
	// has no prediction for it.
	MovingSeconds float64
}

// Service composes a Router and a Store into plan validation, routing,
// measurement, and persistence.
type Service struct {
	store   Store
	router  Router
	pace    Pace
	namer   WayNamer
	enabled func() *region.Area
	now     func() time.Time
	newID   func() (int64, error)
}

// NewService builds a Service. now and newID are clock and ID seams: a
// caller running the service for real passes time.Now and RandomID. A nil
// pace leaves every plan unpredicted, and a nil namer every turn unnamed. enabled
// answers the area plans are routed in.
func NewService(
	store Store, router Router, pace Pace, namer WayNamer, enabled func() *region.Area, now func() time.Time,
	newID func() (int64, error),
) *Service {
	return &Service{store: store, router: router, pace: pace, namer: namer, enabled: enabled, now: now, newID: newID}
}

// maxID bounds a plan identifier below 2^53, the largest integer a browser's
// JSON number carries exactly; the id travels as sourceRouteId.
const maxID = 1 << 53

// RandomID draws a plan identifier at random from [1, 2^53), never in
// sequence, so a database rebuilt after state loss cannot reissue one.
func RandomID() (int64, error) {
	drawn, err := cryptorand.Int(cryptorand.Reader, big.NewInt(maxID-1))
	if err != nil {
		return 0, fmt.Errorf("plan: drawing a plan id: %w", err)
	}

	return drawn.Int64() + 1, nil
}

// revisionLayout is RFC 3339 with a fixed nine-digit fraction, so a whole
// second still carries one and every replace instant renders the same width.
const revisionLayout = "2006-01-02T15:04:05.000000000Z07:00"

// previewRevision is a non-empty placeholder for route.NewRoute: Route builds
// no stored identity, so any fixed value satisfies it.
const previewRevision = "preview"

// Route is the one measuring path: it asks the router for the snapped line,
// then normalizes and measures it exactly as a stored stage is. A waypoint
// outside the enabled area is refused before the router is asked.
func (s *Service) Route(ctx context.Context, waypoints []Waypoint, profile Profile, avoid []Avoid) (Measured, error) {
	if err := validateRouting(profile, waypoints, avoid); err != nil {
		return Measured{}, err
	}
	area := s.enabled()
	if err := waypointsInside(area, waypoints); err != nil {
		return Measured{}, err
	}
	routed, err := s.router.Route(ctx, waypoints, profile, avoid)
	if err != nil {
		return Measured{}, fmt.Errorf("plan: routing waypoints: %w: %w", ErrRouting, err)
	}
	built, err := route.NewRoute(route.ProviderLocal, 1, 1, previewRevision, "", "", routed.Points, previewRevision)
	if err != nil {
		return Measured{}, fmt.Errorf("plan: building routed geometry: %w", err)
	}
	normalized, err := elevation.New().Process(&built)
	if err != nil {
		return Measured{}, fmt.Errorf("plan: normalizing elevation: %w", err)
	}

	geometry := normalized.Geometry()
	movingSeconds, cumulative := s.predict(geometry)
	turns := cuesOf(routed.Points, routed.Turns, normalized.DistanceMetres())
	progress := progressAt(waypoints, geometry, cumulative)

	return Measured{
		Geometry:       geometry,
		Progress:       progress,
		Outside:        excursionsOf(area, geometry, progress),
		Pushing:        pushingOf(routed.Ways, normalized.DistanceMetres()),
		Turns:          turns,
		spots:          cueSpots(routed.Points, routed.Ways, turns, normalized.DistanceMetres()),
		DistanceMetres: normalized.DistanceMetres(),
		AscentMetres:   normalized.ElevationGainMetres(),
		DescentMetres:  normalized.ElevationLossMetres(),
		MovingSeconds:  movingSeconds,
	}, nil
}

// predict asks the pace for a line's moving time, answering zero and no series
// where none is configured or the line cannot be predicted.
func (s *Service) predict(geometry []route.Point) (movingSeconds float64, cumulative []float64) {
	if s.pace == nil {
		return 0, nil
	}
	movingSeconds, cumulative, ok := s.pace.Predict(geometry)
	if !ok {
		return 0, nil
	}

	return movingSeconds, cumulative
}

// progressAt reads the line at each waypoint: the point of the routed line
// nearest to it, and the distance and time the line has run by then. A routed
// line passes through its waypoints in order, so each search starts where the
// last one ended and a loop cannot match its own start twice.
func progressAt(waypoints []Waypoint, geometry []route.Point, cumulative []float64) []Progress {
	if len(geometry) < 2 {
		return nil
	}
	distances := cumulativeMetres(geometry)
	progress := make([]Progress, len(waypoints))
	from := 0
	for index, waypoint := range waypoints {
		nearest := nearestIndex(geometry, from, waypoint)
		from = nearest
		progress[index] = Progress{DistanceMetres: distances[nearest]}
		if nearest < len(cumulative) {
			progress[index].MovingSeconds = cumulative[nearest]
		}
	}

	return progress
}

func cumulativeMetres(geometry []route.Point) []float64 {
	metres := make([]float64, len(geometry))
	for index := 1; index < len(geometry); index++ {
		metres[index] = metres[index-1] +
			measure.HaversineMetres(geometry[index-1].Coordinate(), geometry[index].Coordinate())
	}

	return metres
}

// nearestIndex is the index of the point nearest waypoint at or after from,
// compared over squared degrees with longitude scaled by the latitude, which
// orders the same as distance without a trigonometric call per point.
func nearestIndex(geometry []route.Point, from int, waypoint Waypoint) int {
	scale := math.Cos(waypoint.Latitude * math.Pi / 180)
	nearest, nearestDistance := from, math.Inf(1)
	for index := from; index < len(geometry); index++ {
		east := (geometry[index].Longitude - waypoint.Longitude) * scale
		north := geometry[index].Latitude - waypoint.Latitude
		if distance := east*east + north*north; distance < nearestDistance {
			nearest, nearestDistance = index, distance
		}
	}

	return nearest
}

// Create validates, routes, and stores a new draft plan.
func (s *Service) Create(
	ctx context.Context, name string, profile Profile, waypoints []Waypoint, avoid []Avoid, cues bool,
) (Plan, error) {
	trimmedName, err := validate(name, profile, waypoints, avoid)
	if err != nil {
		return Plan{}, err
	}
	measured, err := s.Route(ctx, waypoints, profile, avoid)
	if err != nil {
		return Plan{}, err
	}
	if outside := measured.staysInside(); outside != nil {
		return Plan{}, outside
	}
	id, err := s.newID()
	if err != nil {
		return Plan{}, fmt.Errorf("plan: generating a plan id: %w", err)
	}
	now := s.now().UTC()
	created := Plan{
		ID: id, Name: trimmedName, Profile: profile, Waypoints: slices.Clone(waypoints), Avoid: slices.Clone(avoid),
		Geometry: measured.Geometry, DistanceMetres: measured.DistanceMetres, AscentMetres: measured.AscentMetres,
		DescentMetres: measured.DescentMetres, Pushing: measured.Pushing, Turns: s.namedTurns(ctx, &measured), Cues: cues,
		Progress: measured.Progress, MovingSeconds: measured.MovingSeconds,
		Published: false, Version: 1, CreatedAt: now, UpdatedAt: now,
	}
	if err := s.store.InsertPlan(ctx, &created); err != nil {
		return Plan{}, fmt.Errorf("plan: storing plan: %w", err)
	}

	return created, nil
}

// Replace validates, routes, and overwrites an existing plan's waypoints,
// profile, name, and published state. expectedVersion must match the
// currently stored version, or nothing is stored and ErrVersionMismatch is
// returned; a missing plan returns ErrNotFound. A plan outside the enabled area
// keeps its line, and asks the router nothing, while its routing is unchanged.
func (s *Service) Replace(
	ctx context.Context, id, expectedVersion int64, name string, profile Profile, waypoints []Waypoint,
	avoid []Avoid, published, cues bool,
) (Plan, error) {
	trimmedName, err := validate(name, profile, waypoints, avoid)
	if err != nil {
		return Plan{}, err
	}
	existing, found, err := s.store.GetPlan(ctx, id)
	if err != nil {
		return Plan{}, fmt.Errorf("plan: reading plan: %w", err)
	}
	if !found {
		return Plan{}, ErrNotFound
	}
	if existing.Version != expectedVersion {
		return Plan{}, ErrVersionMismatch
	}
	if s.keepsLine(&existing, waypoints, profile, avoid) {
		if published && !existing.Published {
			return Plan{}, &OutsideError{Reason: "a draft outside the enabled regions cannot be published"}
		}

		return s.relabel(ctx, &existing, trimmedName, published, cues)
	}
	measured, err := s.Route(ctx, waypoints, profile, avoid)
	if err != nil {
		return Plan{}, err
	}
	if err := measured.staysInside(); err != nil {
		return Plan{}, err
	}
	replaced := Plan{
		ID: id, Name: trimmedName, Profile: profile, Waypoints: slices.Clone(waypoints), Avoid: slices.Clone(avoid),
		Geometry: measured.Geometry, DistanceMetres: measured.DistanceMetres, AscentMetres: measured.AscentMetres,
		DescentMetres: measured.DescentMetres, Pushing: measured.Pushing, Turns: s.namedTurns(ctx, &measured), Cues: cues,
		Progress: measured.Progress, MovingSeconds: measured.MovingSeconds,
		Published: published, Version: expectedVersion + 1, CreatedAt: existing.CreatedAt, UpdatedAt: s.now().UTC(),
	}

	return s.put(ctx, &replaced, expectedVersion)
}

// put overwrites the plan expectedVersion still names.
func (s *Service) put(ctx context.Context, replaced *Plan, expectedVersion int64) (Plan, error) {
	ok, err := s.store.ReplacePlan(ctx, replaced, expectedVersion)
	if err != nil {
		return Plan{}, fmt.Errorf("plan: replacing plan: %w", err)
	}
	if !ok {
		return Plan{}, ErrVersionMismatch
	}

	return *replaced, nil
}

// keepsLine reports whether a replace leaves the stored line as it is: the plan
// lies outside the enabled area, so it is never routed again, and what it is
// routed from has not changed.
func (s *Service) keepsLine(existing *Plan, waypoints []Waypoint, profile Profile, avoid []Avoid) bool {
	if existing.Profile != profile || !slices.Equal(existing.Waypoints, waypoints) || !slices.Equal(existing.Avoid, avoid) {
		return false
	}
	area := s.enabled()

	return waypointsInside(area, existing.Waypoints) != nil || len(area.Outside(route.Line(existing.Geometry))) > 0
}

// relabel stores a plan's name and switches over the line it already has.
func (s *Service) relabel(ctx context.Context, existing *Plan, name string, published, cues bool) (Plan, error) {
	relabelled := *existing
	relabelled.Name, relabelled.Published, relabelled.Cues = name, published, cues
	relabelled.Version, relabelled.UpdatedAt = existing.Version+1, s.now().UTC()
	relabelled.MovingSeconds, relabelled.Progress = s.progressOf(existing.Waypoints, existing.Geometry)
	relabelled.DescentMetres = descentOf(existing.Geometry)
	relabelled.Outside = excursionsOf(s.enabled(), existing.Geometry, relabelled.Progress)

	return s.put(ctx, &relabelled, existing.Version)
}

// Delete removes a plan whose expectedVersion still matches what is stored;
// otherwise it returns ErrVersionMismatch, or ErrNotFound for an unknown ID,
// and stores nothing.
func (s *Service) Delete(ctx context.Context, id, expectedVersion int64) error {
	existing, found, err := s.store.GetPlan(ctx, id)
	if err != nil {
		return fmt.Errorf("plan: reading plan: %w", err)
	}
	if !found {
		return ErrNotFound
	}
	if existing.Version != expectedVersion {
		return ErrVersionMismatch
	}
	ok, err := s.store.DeletePlan(ctx, id, expectedVersion)
	if err != nil {
		return fmt.Errorf("plan: deleting plan: %w", err)
	}
	if !ok {
		return ErrVersionMismatch
	}

	return nil
}

// Get returns one plan, found reporting whether it exists.
func (s *Service) Get(ctx context.Context, id int64) (result Plan, found bool, err error) {
	result, found, err = s.store.GetPlan(ctx, id)
	if err != nil {
		return Plan{}, false, fmt.Errorf("plan: reading plan: %w", err)
	}
	if !found {
		return Plan{}, false, nil
	}
	result.MovingSeconds, result.Progress = s.progressOf(result.Waypoints, result.Geometry)
	result.DescentMetres = descentOf(result.Geometry)
	result.Outside = excursionsOf(s.enabled(), result.Geometry, result.Progress)

	return result, true, nil
}

// descentOf measures a stored plan's descent, which no column holds: the
// ascent beside it was measured when the plan was routed, and this is the same
// sum over the same normalised altitudes.
func descentOf(geometry []route.Point) float64 {
	altitudes := make([]float64, 0, len(geometry))
	for _, point := range geometry {
		if point.Elevation == nil {
			return 0
		}
		altitudes = append(altitudes, *point.Elevation)
	}

	return measure.DescentMetres(altitudes)
}

// progressOf predicts a stored plan's time on read, so a plan always reports
// what the coefficients in force now say rather than what they said when it
// was saved.
func (s *Service) progressOf(waypoints []Waypoint, geometry []route.Point) (float64, []Progress) {
	movingSeconds, cumulative := s.predict(geometry)

	return movingSeconds, progressAt(waypoints, geometry, cumulative)
}

// List returns every plan, draft and published, ordered by id.
func (s *Service) List(ctx context.Context) ([]Plan, error) {
	plans, err := s.store.ListPlans(ctx)
	if err != nil {
		return nil, fmt.Errorf("plan: listing plans: %w", err)
	}

	return plans, nil
}

// Provider names the local source's provider, for a caller wiring plan into
// the multi-source inventory alongside veloplanner and komoot.
func (s *Service) Provider() route.Provider {
	return route.ProviderLocal
}

// Inventory returns one route.Route per published plan, built from the
// geometry each plan stored when it was saved: it never asks the router. A
// draft contributes nothing.
func (s *Service) Inventory(ctx context.Context) ([]route.Route, error) {
	plans, err := s.store.ListPublishedPlans(ctx)
	if err != nil {
		return nil, fmt.Errorf("plan: listing published plans: %w", err)
	}
	routes := make([]route.Route, 0, len(plans))
	for index := range plans {
		plan := &plans[index]
		built, err := route.NewRoute(
			route.ProviderLocal, plan.ID, 1, plan.Revision(), plan.Name, "",
			plan.Geometry, contentHash(plan.ID, plan.Name, plan.Geometry),
		)
		if err != nil {
			return nil, fmt.Errorf("plan: building route for plan %d: %w", plan.ID, err)
		}
		routes = append(routes, built)
	}

	return routes, nil
}

func validate(name string, profile Profile, waypoints []Waypoint, avoid []Avoid) (string, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return "", fmt.Errorf("%w: name is required", ErrInvalid)
	}
	if utf8.RuneCountInString(trimmed) > maxNameLength {
		return "", fmt.Errorf("%w: name exceeds %d characters", ErrInvalid, maxNameLength)
	}
	if err := validateRouting(profile, waypoints, avoid); err != nil {
		return "", err
	}

	return trimmed, nil
}

// validateRouting is the part of validation a preview shares with a save: what
// may be sent to the router at all.
func validateRouting(profile Profile, waypoints []Waypoint, avoid []Avoid) error {
	if _, err := ParseProfile(string(profile)); err != nil {
		return err
	}
	if len(waypoints) < minWaypoints || len(waypoints) > maxWaypoints {
		return fmt.Errorf("%w: waypoints must number between %d and %d", ErrInvalid, minWaypoints, maxWaypoints)
	}
	for index, waypoint := range waypoints {
		if !inRange(waypoint.Longitude, 180) {
			return fmt.Errorf("%w: waypoint %d longitude is out of range", ErrInvalid, index)
		}
		if !inRange(waypoint.Latitude, 90) {
			return fmt.Errorf("%w: waypoint %d latitude is out of range", ErrInvalid, index)
		}
	}
	if waypoints[0].Straight {
		return fmt.Errorf("%w: the first waypoint has no leg to draw straight", ErrInvalid)
	}

	return validateAvoid(avoid)
}

func validateAvoid(avoid []Avoid) error {
	if len(avoid) > maxAvoid {
		return fmt.Errorf("%w: at most %d areas may be avoided", ErrInvalid, maxAvoid)
	}
	for index, area := range avoid {
		if !inRange(area.Longitude, 180) || !inRange(area.Latitude, 90) {
			return fmt.Errorf("%w: avoided area %d is out of range", ErrInvalid, index)
		}
		if !(area.RadiusMetres >= minAvoidRadiusMetres && area.RadiusMetres <= maxAvoidRadiusMetres) {
			return fmt.Errorf("%w: avoided area %d radius must be between %.0f and %.0f metres",
				ErrInvalid, index, minAvoidRadiusMetres, maxAvoidRadiusMetres)
		}
	}

	return nil
}

func inRange(value, limit float64) bool {
	return !math.IsNaN(value) && value >= -limit && value <= limit
}

// contentHash is a stable digest of everything a published plan's route is
// made of, in the style of internal/demo's, but over a plan's own identity.
func contentHash(id int64, name string, geometry []route.Point) string {
	payload := fmt.Appendf(nil, "local\x00%d\x00%s\x00", id, name)
	for index := range geometry {
		point := &geometry[index]
		height := math.NaN()
		if point.Elevation != nil {
			height = *point.Elevation
		}
		payload = fmt.Appendf(payload, "%.6f,%.6f,%.1f;", point.Longitude, point.Latitude, height)
	}
	digest := sha256.Sum256(payload)

	return hex.EncodeToString(digest[:])
}
