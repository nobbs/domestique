package main

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/nobbs/domestique/internal/brouter"
	"github.com/nobbs/domestique/internal/fit"
	"github.com/nobbs/domestique/internal/httpapi"
	"github.com/nobbs/domestique/internal/plan"
	"github.com/nobbs/domestique/internal/region"
	"github.com/nobbs/domestique/internal/ridemodel"
	"github.com/nobbs/domestique/internal/route"
	"github.com/nobbs/domestique/internal/sqlite"
	"github.com/nobbs/domestique/internal/surface"
)

const demoBRouterURL = "https://brouter.de"

type demoSurfaceClassifier struct{}

var _ httpapi.SurfaceClassifier = demoSurfaceClassifier{}

func (demoSurfaceClassifier) Classify(
	ctx context.Context, points []route.Point,
) (*httpapi.SurfaceClassification, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("classifying demo surface: %w", err)
	}
	if len(points) == 0 {
		return nil, fmt.Errorf("classifying demo surface: geometry is empty")
	}

	kinds := make([]surface.Kind, len(points))
	classes := []surface.Kind{surface.KindAsphalt, surface.KindGravel, surface.KindGround, surface.KindPaving}
	for index := range kinds {
		classIndex := index * len(classes) / len(kinds)
		if classIndex >= len(classes) {
			classIndex = len(classes) - 1
		}
		kinds[index] = classes[classIndex]
	}
	ranges := surface.Compress(kinds)
	classification := &httpapi.SurfaceClassification{
		Ranges:        make([]httpapi.SurfaceRange, len(ranges)),
		MatchedMetres: surface.MatchedMetres(points, kinds),
	}
	for index, band := range ranges {
		classification.Ranges[index] = httpapi.SurfaceRange{
			Kind:       band.Kind.String(),
			StartIndex: band.StartIndex,
			EndIndex:   band.EndIndex,
		}
	}

	return classification, nil
}

// newDemoPlanService builds the one planner used by the demo API and its
// reseed path. It builds no map to name turns from, so only straight routes,
// whose turns are invented, name any. BRouter's client owns the
// 20-second timeout and context flow; straightRoutes leaves it out and routes
// without a network.
func newDemoPlanService(
	store *sqlite.Store, straightRoutes bool, enabled func() *region.Area,
) (*plan.Service, error) {
	if straightRoutes {
		return plan.NewService(
			planStore{store: store}, straightRouter{}, demoPace{}, demoNamer{}, enabled, time.Now, plan.RandomID,
		), nil
	}
	client, err := brouter.New(&brouter.Options{BaseURL: demoBRouterURL})
	if err != nil {
		return nil, fmt.Errorf("creating demo BRouter client: %w", err)
	}

	return plan.NewService(
		planStore{store: store}, brouterRouter{client: client}, demoPace{}, nil, enabled, time.Now, plan.RandomID,
	), nil
}

// demoRegions follows the region setting as the service does, so the demo shows
// the limit once a region is chosen. None is until then.
type demoRegions struct {
	borders *region.Borders
	slugs   func() []string
}

func (d demoRegions) current() *region.Area {
	area, _ := d.borders.Area(d.slugs())

	return area
}

func (d demoRegions) outlines(slugs []string) ([]httpapi.RegionBorder, error) {
	held := make([]httpapi.RegionBorder, 0, len(slugs))
	for _, slug := range slugs {
		if d.borders.Known(slug) {
			held = append(held, httpapi.RegionBorder{Region: slug, Polygons: d.borders.Outline(slug)})
		}
	}

	return held, nil
}

// straightLegSteps is how many segments straightRouter cuts a leg into: enough
// for an elevation profile, and for a line to be cut at a waypoint.
const straightLegSteps = 20

// straightRouter joins the waypoints with straight lines over invented hills,
// for a demo that must not reach a routing engine.
type straightRouter struct{}

var _ plan.Router = straightRouter{}

func (straightRouter) Route(
	ctx context.Context, waypoints []plan.Waypoint, _ plan.Profile, _ []plan.Avoid,
) (plan.Routed, error) {
	if err := ctx.Err(); err != nil {
		return plan.Routed{}, fmt.Errorf("routing waypoints: %w", err)
	}
	points := make([]route.Point, 0, len(waypoints)*straightLegSteps)
	turns := make([]plan.RoutedTurn, 0, len(waypoints))
	for index, to := range waypoints {
		if index == 0 {
			points = append(points, hillPoint(to.Longitude, to.Latitude))

			continue
		}
		from := waypoints[index-1]
		if index > 1 {
			turns = append(turns, plan.RoutedTurn{
				Turn: turnBetween(waypoints[index-2], from, to), Index: (index - 1) * straightLegSteps,
			})
		}
		for step := 1; step <= straightLegSteps; step++ {
			along := float64(step) / straightLegSteps
			points = append(points, hillPoint(
				from.Longitude+(to.Longitude-from.Longitude)*along,
				from.Latitude+(to.Latitude-from.Latitude)*along,
			))
		}
	}

	return plan.Routed{Points: points, Turns: turns}, nil
}

// turnBetween is the turn a rider makes at one waypoint on the way to the next.
func turnBetween(from, at, to plan.Waypoint) route.Turn {
	heading := func(a, b plan.Waypoint) float64 {
		east := (b.Longitude - a.Longitude) * math.Cos(a.Latitude*math.Pi/180)

		return math.Atan2(east, b.Latitude-a.Latitude) * 180 / math.Pi
	}
	angle := math.Remainder(heading(at, to)-heading(from, at), 360)
	turns := [...]route.Turn{
		route.TurnUTurn, route.TurnSharpLeft, route.TurnLeft, route.TurnSlightLeft, route.TurnStraight,
		route.TurnSlightRight, route.TurnRight, route.TurnSharpRight, route.TurnUTurn,
	}

	return turns[int(math.Round(angle/45))+4]
}

// demoNamer names the turns of a straight route from a fixed list, one of them
// longer than a course file takes and one way without a name.
type demoNamer struct{}

var _ plan.WayNamer = demoNamer{}

func (demoNamer) WayNames(_ context.Context, spots []plan.Spot) []string {
	streets := [...]string{"Mill Lane", "Station Road", "", "Old Coach Road to Upper Example Heath", "High Street"}
	names := make([]string, len(spots))
	for index := range names {
		names[index] = streets[index%len(streets)]
	}

	return names
}

// hillPoint is a position with a height that depends on nothing else, so the
// same waypoints always climb the same.
func hillPoint(longitude, latitude float64) route.Point {
	const (
		baseMetres   = 200
		heightMetres = 80
		perDegree    = 60
	)
	elevation := baseMetres + heightMetres*math.Sin(longitude*perDegree)*math.Cos(latitude*perDegree)

	return route.Point{Longitude: longitude, Latitude: latitude, Elevation: &elevation}
}

// demoPace predicts the demo's plans with the built-in coefficient pair: the
// demo calibrates nothing, so there is no stored pair to read.
type demoPace struct{}

func (demoPace) Predict(points []route.Point) (movingSeconds float64, cumulative []float64, ok bool) {
	result, ok := ridemodel.Predict(points, ridemodel.Default())
	if !ok {
		return 0, nil, false
	}

	return result.MovingSeconds, result.CumulativeSeconds, true
}

// brouterRouter adapts *brouter.Client to plan.Router: the brouter package
// knows nothing about plan.Waypoint or plan.Profile, so this is the one place
// that converts between them.
type brouterRouter struct{ client *brouter.Client }

var _ plan.Router = brouterRouter{}

func (r brouterRouter) Route(
	ctx context.Context, waypoints []plan.Waypoint, profile plan.Profile, avoid []plan.Avoid,
) (plan.Routed, error) {
	converted := make([]brouter.Waypoint, len(waypoints))
	for index, waypoint := range waypoints {
		converted[index] = brouter.Waypoint{
			Longitude: waypoint.Longitude, Latitude: waypoint.Latitude, Straight: waypoint.Straight,
		}
	}
	nogos := make([]brouter.Nogo, len(avoid))
	for index, area := range avoid {
		nogos[index] = brouter.Nogo{Longitude: area.Longitude, Latitude: area.Latitude, RadiusMetres: area.RadiusMetres}
	}

	answer, err := r.client.Route(ctx, converted, string(profile), nogos)
	if failure := (*brouter.Error)(nil); errors.As(err, &failure) && failure.Category == brouter.FailureLimited {
		return plan.Routed{}, fmt.Errorf("routing waypoints: %w: %w", plan.ErrRoutingLimited, err)
	}
	if err != nil {
		return plan.Routed{}, fmt.Errorf("routing waypoints: %w", err)
	}
	ways := make([]plan.RoutedWay, len(answer.Ways))
	for index, way := range answer.Ways {
		ways[index] = plan.RoutedWay{EndMetres: way.EndMetres, Tags: way.Tags}
	}

	turns := make([]plan.RoutedTurn, len(answer.Turns))
	for index, turn := range answer.Turns {
		turns[index] = plan.RoutedTurn{Turn: turn.Turn, Index: turn.Index, Exit: turn.Exit}
	}

	return plan.Routed{Points: answer.Points, Ways: ways, Turns: turns}, nil
}

// courseCuePoints answers the plan endpoints with the very points the encoder
// writes into a course.
func courseCuePoints(geometry []route.Point, cues []route.Cue) []httpapi.CuePoint {
	points := fit.CoursePoints(geometry, cues)
	converted := make([]httpapi.CuePoint, len(points))
	for index, point := range points {
		converted[index] = httpapi.CuePoint{Turn: point.Turn, Text: point.Text, Index: point.Index, Metres: point.Metres}
	}

	return converted
}

// planStore adapts the SQLite plan records to the plan service used by the
// demo. The shipped composition root has the same adapter for its BRouter
// source; this one keeps the demo independent of that production binary.
type planStore struct{ store *sqlite.Store }

func (s planStore) InsertPlan(ctx context.Context, p *plan.Plan) error {
	record := planRecordOf(p)
	if err := s.store.InsertPlan(ctx, &record); err != nil {
		return fmt.Errorf("storing plan: %w", err)
	}

	return nil
}

func (s planStore) GetPlan(ctx context.Context, id int64) (plan.Plan, bool, error) {
	record, found, err := s.store.GetPlan(ctx, id)
	if err != nil {
		return plan.Plan{}, false, fmt.Errorf("reading plan: %w", err)
	}
	if !found {
		return plan.Plan{}, false, nil
	}
	converted, err := planOf(&record)
	if err != nil {
		return plan.Plan{}, false, err
	}

	return converted, true, nil
}

func (s planStore) ListPlans(ctx context.Context) ([]plan.Plan, error) {
	records, err := s.store.ListPlans(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing plans: %w", err)
	}

	return plansOf(records)
}

func (s planStore) ListPublishedPlans(ctx context.Context) ([]plan.Plan, error) {
	records, err := s.store.ListPublishedPlans(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing published plans: %w", err)
	}

	return plansOf(records)
}

func (s planStore) ReplacePlan(ctx context.Context, p *plan.Plan, expectedVersion int64) (bool, error) {
	record := planRecordOf(p)
	ok, err := s.store.ReplacePlan(ctx, &record, expectedVersion)
	if err != nil {
		return false, fmt.Errorf("replacing plan: %w", err)
	}

	return ok, nil
}

func (s planStore) DeletePlan(ctx context.Context, id, expectedVersion int64) (bool, error) {
	ok, err := s.store.DeletePlan(ctx, id, expectedVersion)
	if err != nil {
		return false, fmt.Errorf("deleting plan: %w", err)
	}

	return ok, nil
}

func planRecordOf(p *plan.Plan) sqlite.PlanRecord {
	waypoints := make([][2]float64, len(p.Waypoints))
	var straight []int
	for index, waypoint := range p.Waypoints {
		waypoints[index] = [2]float64{waypoint.Longitude, waypoint.Latitude}
		if waypoint.Straight {
			straight = append(straight, index)
		}
	}
	var avoid [][3]float64
	for _, area := range p.Avoid {
		avoid = append(avoid, [3]float64{area.Longitude, area.Latitude, area.RadiusMetres})
	}

	pushing := make([][2]float64, len(p.Pushing))
	for index, window := range p.Pushing {
		pushing[index] = [2]float64{window.StartMetres, window.EndMetres}
	}

	return sqlite.PlanRecord{
		ID: p.ID, Name: p.Name, Profile: string(p.Profile), Waypoints: waypoints, Geometry: p.Geometry,
		Pushing: pushing, Turns: p.Turns, Cues: p.Cues, Straight: straight, Avoid: avoid,
		DistanceMetres: p.DistanceMetres, AscentMetres: p.AscentMetres, Published: p.Published,
		Version: p.Version, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt,
	}
}

func planOf(record *sqlite.PlanRecord) (plan.Plan, error) {
	profile, err := plan.ParseProfile(record.Profile)
	if err != nil {
		return plan.Plan{}, fmt.Errorf("stored plan %d: %w", record.ID, err)
	}
	waypoints := make([]plan.Waypoint, len(record.Waypoints))
	for index, coordinate := range record.Waypoints {
		waypoints[index] = plan.Waypoint{Longitude: coordinate[0], Latitude: coordinate[1]}
	}
	for _, index := range record.Straight {
		if index > 0 && index < len(waypoints) {
			waypoints[index].Straight = true
		}
	}
	var avoid []plan.Avoid
	for _, area := range record.Avoid {
		avoid = append(avoid, plan.Avoid{Longitude: area[0], Latitude: area[1], RadiusMetres: area[2]})
	}

	pushing := make([]plan.Window, len(record.Pushing))
	for index, pair := range record.Pushing {
		pushing[index] = plan.Window{StartMetres: pair[0], EndMetres: pair[1]}
	}

	return plan.Plan{
		ID: record.ID, Name: record.Name, Profile: profile, Waypoints: waypoints, Geometry: record.Geometry,
		Pushing: pushing, Turns: record.Turns, Cues: record.Cues, Avoid: avoid,
		DistanceMetres: record.DistanceMetres, AscentMetres: record.AscentMetres, Published: record.Published,
		Version: record.Version, CreatedAt: record.CreatedAt, UpdatedAt: record.UpdatedAt,
	}, nil
}

func plansOf(records []sqlite.PlanRecord) ([]plan.Plan, error) {
	plans := make([]plan.Plan, len(records))
	for index := range records {
		converted, err := planOf(&records[index])
		if err != nil {
			return nil, err
		}
		plans[index] = converted
	}

	return plans, nil
}
