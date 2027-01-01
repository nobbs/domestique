package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"

	openapi "github.com/nobbs/domestique/internal/httpapi/contract"
	"github.com/nobbs/domestique/internal/plan"
	"github.com/nobbs/domestique/internal/route"
)

// The refusals only the plan endpoints answer with.
const (
	codePreconditionFailed = "precondition_failed"
	codeRoutingFailed      = "routing_failed"
	codeRoutingBusy        = "routing_busy"
	codeOutsideRegions     = "outside_regions"
)

// PreviewPlanRoute routes a set of waypoints over the configured engine and
// measures the result, storing nothing: the same path a save routes and
// measures through, so the two agree.
func (h *Handler) PreviewPlanRoute(writer http.ResponseWriter, request *http.Request) {
	body, ok := settingsBody[openapi.PlanRouteRequest](h, writer, request)
	if !ok {
		return
	}
	measured, err := h.plans.Route(
		request.Context(), waypointsOf(body.Waypoints), plan.Profile(body.Profile), avoidOf(body.Avoid),
	)
	if h.planFailed(writer, err) {
		return
	}
	h.writeJSON(writer, http.StatusOK, openapi.PlanRoutePreview{
		Geometry:         lineStringOf(measured.Geometry),
		DistanceMetres:   measured.DistanceMetres,
		AscentMetres:     measured.AscentMetres,
		DescentMetres:    &measured.DescentMetres,
		MovingSeconds:    optionalSeconds(measured.MovingSeconds),
		WaypointProgress: progressOf(measured.Progress),
		Pushing:          windowsOf(measured.Pushing),
		Outside:          excursionsOf(measured.Outside),
		Turns:            h.turnsOf(measured.Geometry, measured.Turns),
		Surface:          h.planSurface(request.Context(), measured.Geometry),
	})
}

// ListPlans lists every plan, draft and published, with no geometry: a
// plan's geometry is served only by GetPlan.
func (h *Handler) ListPlans(writer http.ResponseWriter, request *http.Request) {
	plans, err := h.plans.List(request.Context())
	if err != nil {
		h.unavailable(writer)

		return
	}
	views := make([]openapi.PlanSummary, len(plans))
	for index := range plans {
		views[index] = planSummaryOf(&plans[index])
	}
	h.writeJSON(writer, http.StatusOK, openapi.PlanList{Plans: views})
}

// CreatePlan routes the waypoints server-side and stores a new plan as a
// draft, regardless of the published field the request carries.
func (h *Handler) CreatePlan(writer http.ResponseWriter, request *http.Request) {
	body, ok := settingsBody[openapi.PlanWrite](h, writer, request)
	if !ok {
		return
	}
	created, err := h.plans.Create(
		request.Context(), body.Name, plan.Profile(body.Profile), waypointsOf(body.Waypoints), avoidOf(body.Avoid),
		switchOf(body.Cues),
	)
	if h.planFailed(writer, err) {
		return
	}
	h.writeJSON(writer, http.StatusCreated, h.planOf(request.Context(), &created))
}

// GetPlan returns one plan whole, including its stored geometry: a draft is
// in no inventory for the route geometry endpoint to serve it instead.
func (h *Handler) GetPlan(writer http.ResponseWriter, request *http.Request) {
	id, ok := planID(request)
	if !ok {
		h.notFound(writer)

		return
	}
	found, exists, err := h.plans.Get(request.Context(), id)
	if err != nil {
		h.unavailable(writer)

		return
	}
	if !exists {
		h.notFound(writer)

		return
	}
	h.writeJSON(writer, http.StatusOK, h.planOf(request.Context(), &found))
}

// ReplacePlan overwrites one plan whole, published state included, routing
// the waypoints server-side again. A stale If-Match is refused with 412 so
// one admin cannot overwrite what another has just changed.
func (h *Handler) ReplacePlan(writer http.ResponseWriter, request *http.Request) {
	id, ok := planID(request)
	if !ok {
		h.notFound(writer)

		return
	}
	version, ok := ifMatch(request)
	if !ok {
		h.error(writer, http.StatusBadRequest, "invalid_request", "If-Match must be the plan's version, as a plain decimal string")

		return
	}
	body, ok := settingsBody[openapi.PlanWrite](h, writer, request)
	if !ok {
		return
	}
	replaced, err := h.plans.Replace(
		request.Context(), id, version, body.Name, plan.Profile(body.Profile), waypointsOf(body.Waypoints),
		avoidOf(body.Avoid), body.Published, switchOf(body.Cues),
	)
	if h.planFailed(writer, err) {
		return
	}
	h.pushPlan(id)
	h.writeJSON(writer, http.StatusOK, h.planOf(request.Context(), &replaced))
}

// DeletePlan removes one plan. A stale If-Match is refused with 412 on the
// same terms as ReplacePlan.
func (h *Handler) DeletePlan(writer http.ResponseWriter, request *http.Request) {
	id, ok := planID(request)
	if !ok {
		h.notFound(writer)

		return
	}
	version, ok := ifMatch(request)
	if !ok {
		h.error(writer, http.StatusBadRequest, "invalid_request", "If-Match must be the plan's version, as a plain decimal string")

		return
	}
	if err := h.plans.Delete(request.Context(), id, version); h.planFailed(writer, err) {
		return
	}
	h.pushPlan(id)
	writer.WriteHeader(http.StatusNoContent)
}

// pushPlan asks for the plan's copies to follow what was just stored. A draft
// that was never published has none, so the push finds nothing to do. A
// refused start is left to the push's own schedule.
func (h *Handler) pushPlan(id int64) {
	started := h.tasks.Run(TaskSyncPlan, strconv.FormatInt(id, 10))
	slog.Info("plan push requested", "started", started)
}

// GetPlanDelivery reports each connected rider's copy of one plan, read from
// stored state alone.
func (h *Handler) GetPlanDelivery(writer http.ResponseWriter, request *http.Request) {
	id, ok := planID(request)
	if !ok {
		h.notFound(writer)

		return
	}
	found, exists, err := h.plans.Get(request.Context(), id)
	if err != nil {
		h.unavailable(writer)

		return
	}
	if !exists {
		h.notFound(writer)

		return
	}
	revision := ""
	if found.Published {
		revision = found.Revision()
	}
	deliveries, err := h.planDeliveries.PlanDelivery(request.Context(), id, revision)
	if err != nil {
		h.unavailable(writer)

		return
	}
	owners, nicknames, err := h.targetOwners(request.Context())
	if err != nil {
		h.unavailable(writer)

		return
	}
	subject := identityOf(request.Context()).Subject
	targets := make([]openapi.PlanTargetDelivery, len(deliveries))
	for index, delivery := range deliveries {
		owner := owners[delivery.TargetID]
		targets[index] = openapi.PlanTargetDelivery{
			ID:            delivery.TargetID,
			Own:           owner != "" && owner == subject,
			OwnerNickname: optionalString(nicknames[owner]),
			State:         openapi.PlanTargetDelivery_State(delivery.State),
			Failure:       optionalString(delivery.Failure),
		}
		if !delivery.DeliveredAt.IsZero() {
			deliveredAt := delivery.DeliveredAt.UTC()
			targets[index].DeliveredAt = &deliveredAt
		}
	}
	h.writeJSON(writer, http.StatusOK, openapi.PlanDelivery{Targets: targets})
}

// targetOwners maps each target to its owning subject, and each subject to
// the nickname its latest sign-in carried.
func (h *Handler) targetOwners(ctx context.Context) (owners, nicknames map[string]string, err error) {
	owners = make(map[string]string)
	err = h.state.ForEachTarget(ctx, func(id, _, ownerSubject string) error {
		owners[id] = ownerSubject

		return nil
	})
	if err != nil {
		return nil, nil, fmt.Errorf("listing targets: %w", err)
	}
	nicknames, err = h.state.RiderNicknames(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("reading nicknames: %w", err)
	}

	return owners, nicknames, nil
}

// switchOf reads an optional switch, off when absent.
func switchOf(value *bool) bool {
	return value != nil && *value
}

// planID reads the path's planId. A value the contract validator did not
// already refuse but this cannot parse is answered not found, the same as an
// address naming a plan that was never stored.
func planID(request *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(request.PathValue("planId"), 10, 64)

	return id, err == nil
}

// ifMatch reads the required If-Match header as the plain decimal version it
// carries.
func ifMatch(request *http.Request) (int64, bool) {
	version, err := strconv.ParseInt(request.Header.Get("If-Match"), 10, 64)
	if err != nil || version < 1 {
		return 0, false
	}

	return version, true
}

// planFailed answers a plan operation's error in the shape the contract
// names, and reports whether it already wrote a response. Every sentinel the
// plan package declares maps to its own status; anything else is unavailable.
func (h *Handler) planFailed(writer http.ResponseWriter, err error) bool {
	var outside *plan.OutsideError
	switch {
	case err == nil:
		return false
	case errors.As(err, &outside):
		h.error(writer, http.StatusBadRequest, codeOutsideRegions, outside.Reason)
	case errors.Is(err, plan.ErrNotFound):
		h.notFound(writer)
	case errors.Is(err, plan.ErrVersionMismatch):
		h.error(writer, http.StatusPreconditionFailed, codePreconditionFailed, "the plan has changed since it was last read")
	case errors.Is(err, plan.ErrRoutingLimited):
		slog.Warn("the routing engine asked to be retried later", "error", err)
		h.error(writer, http.StatusBadGateway, codeRoutingBusy, "the routing engine is busy; try again in a moment")
	case errors.Is(err, plan.ErrRouting):
		// The engine's own error, and any coordinate, stay in the log: nothing
		// about what was asked to route ever reaches a caller.
		slog.Error("routing a plan failed", "error", err)
		h.error(writer, http.StatusBadGateway, codeRoutingFailed, "the routing engine could not route these waypoints")
	case errors.Is(err, plan.ErrInvalid):
		h.error(writer, http.StatusBadRequest, "invalid_request", err.Error())
	default:
		h.unavailable(writer)
	}

	return true
}

// waypointsOf converts the wire waypoints to the plan package's own type.
func waypointsOf(waypoints []openapi.PlanWaypoint) []plan.Waypoint {
	converted := make([]plan.Waypoint, len(waypoints))
	for index, waypoint := range waypoints {
		converted[index] = plan.Waypoint{
			Longitude: waypoint.Longitude, Latitude: waypoint.Latitude, Straight: switchOf(waypoint.Straight),
		}
	}

	return converted
}

// avoidOf reads the optional list of avoided areas.
func avoidOf(avoid *openapi.PlanAvoidList) []plan.Avoid {
	if avoid == nil || len(*avoid) == 0 {
		return nil
	}
	converted := make([]plan.Avoid, len(*avoid))
	for index, area := range *avoid {
		converted[index] = plan.Avoid{Longitude: area.Longitude, Latitude: area.Latitude, RadiusMetres: area.RadiusMetres}
	}

	return converted
}

// openapiAvoidOf writes a plan's avoided areas, absent when there are none.
func openapiAvoidOf(avoid []plan.Avoid) *openapi.PlanAvoidList {
	if len(avoid) == 0 {
		return nil
	}
	converted := make(openapi.PlanAvoidList, len(avoid))
	for index, area := range avoid {
		converted[index] = openapi.PlanAvoid{
			Longitude: area.Longitude, Latitude: area.Latitude, RadiusMetres: area.RadiusMetres,
		}
	}

	return &converted
}

// openapiWaypointsOf is waypointsOf's inverse, for serving a stored plan back.
func openapiWaypointsOf(waypoints []plan.Waypoint) []openapi.PlanWaypoint {
	converted := make([]openapi.PlanWaypoint, len(waypoints))
	for index, waypoint := range waypoints {
		converted[index] = openapi.PlanWaypoint{Longitude: waypoint.Longitude, Latitude: waypoint.Latitude}
		if waypoint.Straight {
			converted[index].Straight = new(true)
		}
	}

	return converted
}

// lineStringOf renders a routed geometry as a GeoJSON LineString, elevation
// included only where the point carries one — the same shape the stored
// library's own geometry is served in.
func lineStringOf(points []route.Point) openapi.GeoJSONLineString {
	coordinates := make([][]float64, len(points))
	for index, point := range points {
		if point.Elevation == nil {
			coordinates[index] = []float64{point.Longitude, point.Latitude}

			continue
		}
		coordinates[index] = []float64{point.Longitude, point.Latitude, *point.Elevation}
	}

	return openapi.GeoJSONLineString{Type: "LineString", Coordinates: coordinates}
}

// planOf renders a stored plan whole, waypoints and geometry included.
func (h *Handler) planOf(ctx context.Context, p *plan.Plan) openapi.Plan {
	return openapi.Plan{
		ID: p.ID, Name: p.Name, Profile: openapi.PlanProfile(p.Profile), Published: p.Published, Version: p.Version,
		Waypoints: openapiWaypointsOf(p.Waypoints), Geometry: lineStringOf(p.Geometry),
		DistanceMetres: p.DistanceMetres, AscentMetres: p.AscentMetres,
		DescentMetres: &p.DescentMetres,
		MovingSeconds: optionalSeconds(p.MovingSeconds), WaypointProgress: progressOf(p.Progress),
		Pushing: windowsOf(p.Pushing), Outside: excursionsOf(p.Outside),
		Cues: p.Cues, TurnCount: new(len(p.Turns)), Avoid: openapiAvoidOf(p.Avoid),
		Turns:     h.turnsOf(p.Geometry, p.Turns),
		Surface:   h.planSurface(ctx, p.Geometry),
		CreatedAt: wireTime(p.CreatedAt), UpdatedAt: wireTime(p.UpdatedAt),
	}
}

// optionalSeconds omits an unpredicted time rather than reporting it as zero,
// which is a plan of no length rather than one the model cannot read.
func optionalSeconds(seconds float64) *float64 {
	if seconds <= 0 {
		return nil
	}

	return &seconds
}

// windowsOf renders stretches of a plan, absent where there are none.
func windowsOf(windows []plan.Window) []openapi.PlanWindow {
	if len(windows) == 0 {
		return nil
	}
	views := make([]openapi.PlanWindow, len(windows))
	for index, window := range windows {
		views[index] = openapi.PlanWindow{StartMetres: window.StartMetres, EndMetres: window.EndMetres}
	}

	return views
}

// excursionsOf renders where a line leaves the enabled regions, absent where
// it does not.
func excursionsOf(excursions []plan.Excursion) []openapi.PlanExcursion {
	if len(excursions) == 0 {
		return nil
	}
	views := make([]openapi.PlanExcursion, len(excursions))
	for index, excursion := range excursions {
		views[index] = openapi.PlanExcursion{
			StartIndex: excursion.StartIndex, EndIndex: excursion.EndIndex,
			FromWaypoint: excursion.FromWaypoint, ToWaypoint: excursion.ToWaypoint,
		}
	}

	return views
}

// turnsOf renders a plan's turns as its course carries them, absent where there
// are none.
func (h *Handler) turnsOf(geometry []route.Point, cues []route.Cue) []openapi.PlanTurn {
	if h.cuePoints == nil {
		return nil
	}
	points := h.cuePoints(geometry, cues)
	if len(points) == 0 {
		return nil
	}
	views := make([]openapi.PlanTurn, len(points))
	for index, point := range points {
		at := geometry[point.Index]
		views[index] = openapi.PlanTurn{
			Turn: openapi.PlanTurn_Turn(point.Turn), Text: point.Text, DistanceMetres: point.Metres,
			Longitude: at.Longitude, Latitude: at.Latitude,
		}
	}

	return views
}

// progressOf renders each waypoint's place along the line, leaving its time
// absent where the line carries no prediction.
func progressOf(progress []plan.Progress) []openapi.PlanProgress {
	if len(progress) == 0 {
		return nil
	}
	views := make([]openapi.PlanProgress, len(progress))
	for index, at := range progress {
		views[index] = openapi.PlanProgress{
			DistanceMetres: at.DistanceMetres,
			MovingSeconds:  optionalSeconds(at.MovingSeconds),
		}
	}

	return views
}

func (h *Handler) planSurface(ctx context.Context, geometry []route.Point) *openapi.SurfaceClassification {
	if h.surface == nil {
		return nil
	}
	classification, err := h.surface.Classify(ctx, geometry)
	if err != nil || classification == nil {
		return nil
	}
	ranges := make([]openapi.SurfaceRange, len(classification.Ranges))
	for index, band := range classification.Ranges {
		ranges[index] = openapi.SurfaceRange{
			Kind:       openapi.SurfaceRange_Kind(band.Kind),
			StartIndex: band.StartIndex,
			EndIndex:   band.EndIndex,
		}
	}

	return &openapi.SurfaceClassification{Ranges: ranges, MatchedMetres: classification.MatchedMetres}
}

// planSummaryOf renders a plan's summary, carrying no geometry.
func planSummaryOf(p *plan.Plan) openapi.PlanSummary {
	return openapi.PlanSummary{
		ID: p.ID, Name: p.Name, Profile: openapi.PlanProfile(p.Profile), Published: p.Published, Version: p.Version,
		DistanceMetres: p.DistanceMetres, AscentMetres: p.AscentMetres, WaypointCount: len(p.Waypoints),
		UpdatedAt: wireTime(p.UpdatedAt),
	}
}
