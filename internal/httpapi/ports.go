package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	activities "github.com/nobbs/domestique/internal/activity"
	"github.com/nobbs/domestique/internal/measure"
	"github.com/nobbs/domestique/internal/plan"
	"github.com/nobbs/domestique/internal/rider"
	"github.com/nobbs/domestique/internal/route"
	"github.com/nobbs/domestique/internal/runtimeconfig"
	"github.com/nobbs/domestique/internal/session"
	"github.com/nobbs/domestique/internal/trainingload"
)

// Plans is the admin-composed local route source as the plan endpoints need
// it. Satisfied structurally by *plan.Service; this package consumes plan's
// value types rather than adapting them, since plan owns no adapter boundary.
type Plans interface {
	// Route previews waypoints against the routing engine, storing nothing.
	Route(ctx context.Context, waypoints []plan.Waypoint, profile plan.Profile, avoid []plan.Avoid) (plan.Measured, error)
	// Create routes and stores a new draft plan.
	Create(
		ctx context.Context, name string, profile plan.Profile, waypoints []plan.Waypoint, avoid []plan.Avoid, cues bool,
	) (plan.Plan, error)
	// Replace overwrites an existing plan whole, refusing a stale
	// expectedVersion with plan.ErrVersionMismatch.
	Replace(
		ctx context.Context, id, expectedVersion int64, name string, profile plan.Profile,
		waypoints []plan.Waypoint, avoid []plan.Avoid, published, cues bool,
	) (plan.Plan, error)
	// Delete removes a plan whose expectedVersion still matches what is stored.
	Delete(ctx context.Context, id, expectedVersion int64) error
	// Get returns one plan, found reporting whether it exists.
	Get(ctx context.Context, id int64) (plan.Plan, bool, error)
	// List returns every plan, draft and published.
	List(ctx context.Context) ([]plan.Plan, error)
}

// PlanDeliveries reports where each target stands with one plan, against the
// revision it should hold: empty for a plan it should hold no copy of.
type PlanDeliveries interface {
	PlanDelivery(ctx context.Context, planID int64, revision string) ([]PlanDelivery, error)
}

// PlanDelivery is one target's standing with one plan. State and Failure are
// the stable words the contract's PlanTargetDelivery carries.
type PlanDelivery struct {
	// DeliveredAt is zero when unknown.
	DeliveredAt time.Time
	TargetID    string
	State       string
	Failure     string
}

// Places names a coordinate, for a planner that would otherwise show a route
// as pairs of numbers, and finds places by name to plan through. An empty name
// with no error means the geocoder knows of no place there; no match is an
// empty slice, not an error.
type Places interface {
	Reverse(ctx context.Context, latitude, longitude float64) (string, error)
	// Search biases towards near where it is non-nil.
	Search(ctx context.Context, query string, near *PlaceNear) ([]PlaceMatch, error)
}

// PlacesPausedError is a Places call refused because the geocoder asked for
// fewer: it will be asked nothing before RetryAfter has passed.
type PlacesPausedError struct {
	Cause      error
	RetryAfter time.Duration
}

func (e *PlacesPausedError) Error() string {
	return fmt.Sprintf("the geocoder is paused for %s: %v", e.RetryAfter.Round(time.Second), e.Cause)
}

func (e *PlacesPausedError) Unwrap() error { return e.Cause }

// PlaceNear is the point a place search is biased towards.
type PlaceNear struct {
	Latitude  float64
	Longitude float64
}

// PlaceMatch is one place a search found. Kind is one of the words the
// contract's PlaceMatch kind carries; Context is empty where nothing wider is
// known.
type PlaceMatch struct {
	Name      string
	Context   string
	Kind      string
	Latitude  float64
	Longitude float64
}

// Snapper moves a planned waypoint onto the nearest way the local map holds.
// moved is false, with the coordinate as given, where no way is close enough or
// no map is built.
type Snapper interface {
	Snap(ctx context.Context, latitude, longitude float64) (snapLatitude, snapLongitude float64, moved bool, err error)
}

// RegionBorder is one region's outline: polygons of rings of [longitude,
// latitude], each polygon its outline and then its holes.
type RegionBorder struct {
	Region   string
	Polygons [][][][]float64
}

// RegionBorders answers the outlines of the regions named, leaving out those
// this build holds none for.
type RegionBorders func(regions []string) ([]RegionBorder, error)

// SurfaceClassification is the current local map's reading of one routed
// geometry. A nil result means that no classification is available.
type SurfaceClassification struct {
	Ranges        []SurfaceRange
	MatchedMetres float64
}

// SurfaceRange is one contiguous surface class in geometry point indices.
type SurfaceRange struct {
	Kind       string
	StartIndex int
	EndIndex   int
}

// SurfaceClassifier enriches plan responses without making plan persistence
// depend on a particular map index or storage implementation.
type SurfaceClassifier interface {
	Classify(ctx context.Context, points []route.Point) (*SurfaceClassification, error)
}

// CuePoint is one turn instruction as a course file carries it: on a geometry
// point, in the file's own words.
type CuePoint struct {
	Turn   route.Turn
	Text   string
	Index  int
	Metres float64
}

// CuePoints answers what a course over geometry would carry for cues.
type CuePoints func(geometry []route.Point, cues []route.Cue) []CuePoint

// OAuth performs the protected Wahoo onboarding flow.
type OAuth interface {
	Start(ctx context.Context, callerLogin, targetID string) (string, error)
	Complete(ctx context.Context, callerLogin, state, code string) error
	Disconnect(ctx context.Context, targetID string) error
}

// SyncPhase names the half of a synchronization a manual trigger asks for, or
// both. Declared here so this package knows nothing about the implementation.
type SyncPhase string

const (
	// SyncPhaseSource reads the source library into stored state.
	SyncPhaseSource SyncPhase = "source"
	// SyncPhaseTargets reconciles stored state onto the targets.
	SyncPhaseTargets SyncPhase = "targets"
)

// Sync is what only the synchronization process can answer about itself. What
// starts a run is the task layer's; this is what has not finished, which a run
// that has not finished has recorded nowhere else.
type Sync interface {
	// Activity reports the run that has not finished, if there is one.
	Activity() SyncActivityState
	// SurfaceIncomplete reports how many stages the most recently completed
	// classification pass could not classify.
	SurfaceIncomplete() int
	// RateLimit reports Wahoo's most recently advertised request quota, when it
	// next refills, and when it was read. ok is false until a request has carried
	// a quota header.
	RateLimit() (remaining int, resetAt, observedAt time.Time, ok bool)
}

// Tasks is the background activities as this surface needs them: what this
// build registers, and a way to start one.
type Tasks interface {
	// Registered lists every task, in a stable order, with what is known about
	// each right now.
	Registered() []RegisteredTask
	// Run starts one attempt and reports whether it was accepted. It takes no
	// context: an accepted attempt outlives the request that asked for it, and a
	// request context is cancelled the moment its handler returns.
	Run(name, argument string) bool
	// Request starts one attempt like Run, except that a task declaring it
	// waits for what is under way rather than being refused. It is for the
	// service's own requests; a person asking is answered at once by Run.
	Request(name, argument string) bool
	// Schedule records whether the schedule may start one task. It governs
	// unattended runs only: a task switched off still runs when asked for.
	Schedule(ctx context.Context, name string, enabled bool) error
}

// RegisteredTask is one background activity and what is true of it now.
type RegisteredTask struct {
	// NextRunAt is when the next scheduled run is due, zero for a task nothing
	// schedules and while the schedule's own attempt runs.
	NextRunAt time.Time
	Name      string
	// Interval is the gap between runs for a task on a fixed schedule, zero for
	// one with no schedule or a calendar one.
	Interval time.Duration
	// Running is how many attempts are in flight.
	Running int
	// Scheduled reports whether the task has a schedule at all.
	Scheduled bool
	// Enabled reports whether the schedule may start it. A task nobody has ruled
	// on runs.
	Enabled bool
}

// WebhookTokens verifies the shared token an inbound notification carries. The
// comparison lives behind this port because this package is never told a
// credential's value, only that one is stored.
type WebhookTokens interface {
	// VerifyWahooWebhookToken compares presented against the configured token in
	// constant time. It reports false, not an error, when none is configured.
	VerifyWahooWebhookToken(ctx context.Context, presented string) (bool, error)
}

// Alerts is the alert matrix as this surface needs it: what this service can
// raise, what an operator has decided about each, and a way to decide.
type Alerts interface {
	// Catalogue lists every alert this service can raise, in a stable order,
	// with what has been decided about each.
	Catalogue() []AlertSetting
	// Decide records what an operator decided. An alert left out keeps whatever
	// it had, because deciding is what creates a record.
	Decide(ctx context.Context, decisions []AlertDecision) error
}

// AlertSetting is one alert and what is currently true of it.
type AlertSetting struct {
	Task    string
	Alert   string
	Enabled bool
	Decided bool
}

// AlertDecision is one alert an operator has ruled on.
type AlertDecision struct {
	Task    string
	Alert   string
	Enabled bool
}

// SyncActivityState is what the process knows about a run that has not
// finished. Its zero value says nothing is under way.
type SyncActivityState struct {
	// StartsAt is when a run being held back by the initial delay is due. Zero
	// when nothing is being held.
	StartsAt time.Time
	// Phase names the half in flight. Empty while a run has been accepted but
	// no half of it has started.
	Phase SyncPhase
	// Running is true from the moment a run is accepted until its last half has
	// finished.
	Running bool
}

// SyncFuncs adapts functions to Sync for manual wiring. An unset ActivityFunc
// reports no work under way.
type SyncFuncs struct {
	ActivityFunc          func() SyncActivityState
	SurfaceIncompleteFunc func() int
	RateLimitFunc         func() (remaining int, resetAt, observedAt time.Time, ok bool)
}

// Activity reports the adapted process state.
func (f SyncFuncs) Activity() SyncActivityState {
	if f.ActivityFunc == nil {
		return SyncActivityState{}
	}

	return f.ActivityFunc()
}

// SurfaceIncomplete reports the adapted process's incomplete count. Zero when
// unset, which is the honest answer from a process that tracks none.
func (f SyncFuncs) SurfaceIncomplete() int {
	if f.SurfaceIncompleteFunc == nil {
		return 0
	}

	return f.SurfaceIncompleteFunc()
}

// RateLimit reports the adapted quota. Unknown when unset, the honest answer
// from a wiring with no Wahoo client behind it.
func (f SyncFuncs) RateLimit() (remaining int, resetAt, observedAt time.Time, ok bool) {
	if f.RateLimitFunc == nil {
		return 0, time.Time{}, time.Time{}, false
	}

	return f.RateLimitFunc()
}

// Assets serves the embedded browser UI. It is declared here so this package
// stays independent of how the UI is built or embedded.
type Assets interface {
	// Index writes the application entry document.
	Index(writer http.ResponseWriter, request *http.Request)
	// Static serves one hashed, immutable build artefact.
	Static(writer http.ResponseWriter, request *http.Request)
}

// State provides only non-secret metadata and stored geometry for the read
// model. It never exposes tokens or upstream response bodies.
type State interface {
	TargetState
	StageState
	RunState
	TaskRunState
	ActivityState
	AnalysisState
	RiderProfileState
}

// AnalysisState is what a language model said about each stored ride.
type AnalysisState interface {
	// ActivityAnalyses is what was said about each of one target's rides that
	// started in [from, to), keyed by ride. A ride not analysed is absent.
	ActivityAnalyses(ctx context.Context, targetID string, from, to time.Time) (map[int64]activities.Analysis, error)
}

// RiderProfileState is one rider's own parameters, and the best efforts their
// stored rides hold. Keyed by subject rather than by target: a rider has these
// numbers whether or not they have connected an account.
type RiderProfileState interface {
	// RiderProfile reads one subject's parameters. A subject who has entered
	// none has an empty profile, not a missing one.
	RiderProfile(ctx context.Context, subject string) (rider.Profile, error)
	// SetRiderProfile replaces one subject's parameters whole.
	SetRiderProfile(ctx context.Context, subject string, profile rider.Profile) error
	// RiderSuggestions reports what the given targets' rides since a cutoff
	// suggest, leaving absent whatever no ride carried a sensor for.
	RiderSuggestions(
		ctx context.Context, targetIDs []string, workoutTypeIDs []int, since time.Time,
	) (rider.Suggestions, error)
	// PowerCurve folds the stored per-ride bests of the given targets since a
	// half-open window into one curve, leaving absent whatever no ride was long
	// enough for. A rider's own figure, like the suggestions beside it.
	PowerCurve(ctx context.Context, targetIDs []string, from, to time.Time) (rider.PowerCurve, error)
	// RiderCredentials reads every credential the subject has entered. A name
	// never stored is absent from the map.
	RiderCredentials(ctx context.Context, subject string) (map[rider.CredentialName]rider.Credential, error)
	// SetRiderCredentials writes only the names it is given; an unset value
	// removes that name.
	SetRiderCredentials(ctx context.Context, subject string, credentials map[rider.CredentialName]rider.Credential) error
	// RiderZwiftFTP reads the FTP the last Zwift poll found in the rider's own
	// profile, and when it read it. Unset when the rider has never connected
	// Zwift or Zwift sent none.
	RiderZwiftFTP(ctx context.Context, subject string) (watts rider.Value, readAt time.Time, err error)
}

// ActivityState is what a poll recorded about each target's rides. The
// provider's own summary document stays in the store.
type ActivityState interface {
	// ActivitiesBetween lists one target's activities that started within the
	// half-open window [from, to), newest first, at most limit of them.
	ActivitiesBetween(ctx context.Context, targetID string, from, to time.Time, limit int) ([]activities.Stored, error)
	// ActivityTrack lists the positioned samples of one target's activity, in
	// the order they were recorded.
	ActivityTrack(ctx context.Context, targetID string, id int64) ([]activities.TrackPoint, error)
	// ActivitySeries lists the non-positional part of one target's activity's
	// positioned samples, indexed 1:1 with what ActivityTrack returns for it.
	ActivitySeries(ctx context.Context, targetID string, id int64) ([]activities.SampleRow, error)
	// ActivityProviderSummary is which provider recorded one target's activity
	// and the summary document that provider wrote for it. Both are empty for an
	// activity the target does not have.
	ActivityProviderSummary(ctx context.Context, targetID string, id int64) (provider string, summary []byte, err error)
	// ActivityRecordsState reports how far one target's activity has got in
	// storing its recorded samples, its recorded workout type, and whether that
	// target has the activity at all.
	ActivityRecordsState(ctx context.Context, targetID string, id int64) (activities.RecordsState, int, bool, error)
	// ActivityMetrics is every derived row one target holds, keyed by ride. A
	// ride with none is absent from the map rather than present and empty.
	ActivityMetrics(ctx context.Context, targetID string) (map[int64]activities.RideMetrics, error)
	// ActivitySessions is every device-declared session row one target holds,
	// keyed by ride. A ride with none is absent from the map.
	ActivitySessions(ctx context.Context, targetID string) (map[int64]activities.Session, error)
	// ActivityWeatherSummaries is what each of one target's rides came to, keyed
	// by ride. Summed by the store rather than here: the listing wants one line
	// about each ride, not every hour of every one of them.
	ActivityWeatherSummaries(ctx context.Context, targetID string) (map[int64]activities.WeatherSummary, error)
	// ActivityRideLoads is every derived ride of one target with the moment it
	// was ridden, oldest first: the whole of what a fitness timeline folds.
	ActivityRideLoads(ctx context.Context, targetID string) ([]trainingload.RideLoad, error)
	// ActivityRideSamples reads one target's ride's recorded series, split by
	// what each is for: the same rows a derivation reads.
	ActivityRideSamples(ctx context.Context, targetID string, id int64) (activities.RideSamples, error)
	// ActivityWeatherSteps is one ride's own steps, in order.
	ActivityWeatherSteps(ctx context.Context, targetID string, id int64) ([]activities.WeatherStep, error)
	// ActivityRouteMatches is the library route each of one target's rides was
	// ridden on, keyed by ride. A ride matched to none is absent from the map.
	ActivityRouteMatches(ctx context.Context, targetID string) (map[int64]activities.RouteMatch, error)
	// RouteActivities is the rides one target rode on one route, newest first.
	RouteActivities(ctx context.Context, targetID string, key route.Key) ([]activities.RouteRide, error)
}

// TargetState is what is known locally about each self-service Wahoo target.
// Every read is local: a status request never asks Wahoo what it holds.
type TargetState interface {
	// EnsureTargetOwner creates a subject's own target if this is the first
	// time they have been seen, and leaves an existing one alone. The one
	// self-service creation point: a target's identity is its owning
	// subject's own value, so this is safe on every "Connect" attempt.
	EnsureTargetOwner(ctx context.Context, subject string) error
	// ForEachTarget visits every target, unfiltered by owner — scoping to what
	// one caller may see is this package's job, not the store's.
	ForEachTarget(ctx context.Context, visit func(id, authorizationState, ownerSubject string) error) error
	// ForEachPendingAuthorization visits the slots with an authorization in
	// flight. Stored state holds what a slot durably is, which this is not.
	ForEachPendingAuthorization(ctx context.Context, visit func(targetID string) error) error
	// TargetByWahooUser is the slot one Wahoo user authorized, and whether there
	// is one. A user this deployment does not know is not a failure: only the
	// webhook receiver asks, and it answers such a delivery as if it had acted.
	TargetByWahooUser(ctx context.Context, wahooUserID string) (targetID string, found bool, err error)
	ForEachTargetStage(ctx context.Context, targetID string, visit func(provider route.Provider, routeID int64, stageOrder int, sourceRevision, contentHash string, wahooRouteID int64) error) error
	ForEachTargetRun(ctx context.Context, visit func(targetID string, finishedAt time.Time, outcome, detail string) error) error
	// RiderNicknames returns the nickname each subject last signed in with,
	// keyed by subject — a display label for an owner already known,
	// never a way to find one.
	RiderNicknames(ctx context.Context) (map[string]string, error)
}

// StageState is the stored library: what each stage is, its revision, and what
// is derived from it. That revision against TargetState's is all convergence is.
type StageState interface {
	ForEachSourceStage(ctx context.Context, visit func(provider route.Provider, routeID int64, stageOrder int, sourceRevision, contentHash string) error) error
	ForEachStageSummary(ctx context.Context, visit func(summary route.Summary) error) error
	// StageExists answers whether the library holds one route, for an address
	// under it that needs no more than that.
	StageExists(ctx context.Context, provider route.Provider, routeID int64, stageOrder int) (bool, error)
	StageGeometry(ctx context.Context, provider route.Provider, routeID int64, stageOrder int) (route.Summary, json.RawMessage, json.RawMessage, bool, error)
	// StageProfile is one stage's stored line and the height along it, for
	// finding the climbs on it. The elevations are nil where the geometry
	// carries no height.
	StageProfile(ctx context.Context, key route.Key) (
		line []measure.Coordinate, elevations []float64, found bool, err error)
	// ActivityRouteClock is one ride's moving time along the route it was matched
	// to, and that route; found is false for a ride with no clock.
	ActivityRouteClock(ctx context.Context, targetID string, id int64) (
		key route.Key, clock *activities.RouteClock, found bool, err error)
	// RouteClimbAttempts is every attempt one target's rides made at one of
	// this stage's climbs.
	RouteClimbAttempts(ctx context.Context, targetID string, key route.Key) (
		[]activities.StoredClimbAttempt, error)
	StageSurface(ctx context.Context, provider route.Provider, routeID int64, stageOrder int, contentHash string) (json.RawMessage, float64, bool, error)
	SurfaceCoverage(ctx context.Context) (classified, total int, err error)
	RequestStageReprocess(ctx context.Context, provider route.Provider, routeID int64, stageOrder int) (found bool, err error)
	CountStageEnrichmentFailures(ctx context.Context) (count int, err error)
}

// RunState is what the last synchronization runs recorded, in aggregate and per
// half.
type RunState interface {
	LastSyncRun(ctx context.Context) (completedAt time.Time, outcome, detail string, sourceStages, created, updated, deleted int, found bool, err error)
	ForEachPhaseRun(ctx context.Context, visit func(phase string, completedAt time.Time, outcome, detail string, sourceStages, created, updated, deleted int) error) error
	ForEachSyncRun(ctx context.Context, after string, limit int, visit func(reference, phase string, completedAt time.Time, outcome, detail string, sourceStages, created, updated, deleted int) error) (next string, usable bool, err error)
	// LastSuccessfulPhaseCompletion returns when a phase last recorded a success,
	// which the trusted inventory's reported age is measured against.
	LastSuccessfulPhaseCompletion(ctx context.Context, phase string) (completedAt time.Time, found bool, err error)
}

// TaskRunState is what the background task layer recorded about its own
// attempts. Read a page at a time, because the retained history spans every
// registered task.
type TaskRunState interface {
	// ForEachTaskRunPage visits one page of recorded attempts, newest first, and
	// returns the cursor for the page after it. An empty task is every task; a
	// cursor this store did not issue is unusable rather than a failure.
	ForEachTaskRunPage(ctx context.Context, task, after string, limit int, visit func(task, argument, trigger string, startedAt, finishedAt time.Time, outcome, detail, reference string) error) (next string, usable bool, err error)
}

// StyleOrigins reports the origins the configured basemap styles name for
// their glyphs, sprites, and tiles. A style document is free to point at hosts
// its own URL does not name, and a policy that omits them leaves the reader a
// map with no labels or no streets. Satisfied by *basemap.Resolver.
type StyleOrigins interface {
	// Origins answers from what was last read, never from the network: it is
	// called while a response header is being composed.
	Origins() []string

	// Refresh reads the configured styles again, so a basemap saved on the
	// settings page is admitted by the responses that follow the save rather
	// than at the next scheduled read.
	Refresh(ctx context.Context)
}

// SettingsState is the settings an operator edits while the service runs, held
// live and replaced a section at a time. Satisfied by *runtimeconfig.Current.
type SettingsState interface {
	Values() runtimeconfig.Values

	// Update replaces the part of the settings one edit names. The change is
	// handed the settings as they are at the moment of the write, so two
	// sections saved at once do not each undo the other.
	Update(ctx context.Context, change func(runtimeconfig.Values) runtimeconfig.Values) error
	UpdateWithSecrets(ctx context.Context, change func(runtimeconfig.Values) runtimeconfig.Values, secrets map[runtimeconfig.SecretName]runtimeconfig.Secret) error

	// SecretIsSet is all this handler is ever told about a credential. The
	// value itself is never read here, so it cannot reach a response by
	// accident.
	SecretIsSet(name runtimeconfig.SecretName) bool

	// Missing names the settings a run still needs, so the page can say what is
	// left rather than leaving an operator to find out from a failed run.
	Missing() []string
}

// Sessions is who is signed in, as this surface needs it; *session.Service
// satisfies it.
type Sessions interface {
	// Verify admits a caller.
	Verify(ctx context.Context, token string) (session.Identity, error)
	Begin(ctx context.Context) (session.Login, error)
	Complete(ctx context.Context, state, cookieState, code string) (session.Completion, error)
	Revoke(ctx context.Context, token string) error
	// Impersonate mints a non-admin session for subject; the caller has
	// already verified an admin session.
	Impersonate(ctx context.Context, subject, display, nickname string) (session.Completion, error)
}

// Tokens is the API token half of who may call, as the gate and the token
// endpoints need it.
type Tokens interface {
	// Verify admits a caller, answering an identity whose Token is set.
	Verify(ctx context.Context, wire string) (session.Identity, error)
	Create(
		ctx context.Context, owner session.Identity, name string, writable bool, lifetime time.Duration,
	) (wire string, token session.Token, err error)
	List(ctx context.Context) ([]session.Token, error)
	Revoke(ctx context.Context, id int64) (bool, error)
}

// WeatherSeries is one coordinate's hourly forecast, column-oriented: index i
// across every slice describes the same hour.
type WeatherSeries struct {
	Time                            []time.Time
	TemperatureCelsius              []float64
	ApparentTemperatureCelsius      []float64
	PrecipitationMillimetres        []float64
	PrecipitationProbabilityPercent []float64
	WindSpeedKMH                    []float64
	WindDirectionDegrees            []float64
	WeatherCode                     []int
	CloudCoverPercent               []float64
}

// Weather asks a forecast provider for an hourly series at each of a set of
// coordinates, over one shared time window. It is satisfied by
// internal/openmeteo through WeatherFunc, kept to primitive parameter and
// return types so this package never imports that adapter.
type Weather interface {
	// Forecast returns one hourly series per coordinate, in the order the
	// coordinates are given.
	Forecast(ctx context.Context, latitudes, longitudes []float64, from, to time.Time) ([]WeatherSeries, error)
}

// WeatherFunc adapts a function to Weather.
type WeatherFunc func(ctx context.Context, latitudes, longitudes []float64, from, to time.Time) ([]WeatherSeries, error)

// Forecast calls f.
func (f WeatherFunc) Forecast(ctx context.Context, latitudes, longitudes []float64, from, to time.Time) ([]WeatherSeries, error) {
	return f(ctx, latitudes, longitudes, from, to)
}

// WeatherGrid relays Open-Meteo's spatial data files to whoever asks, so the
// browser's own reader never reaches a third party directly. It is satisfied
// by internal/openmeteogrid's concrete client, which returns *http.Response —
// a stdlib type, so this package needs no adapter-specific type to declare it
// and no Func wrapper to adapt one, the way Weather needs WeatherFunc. The
// caller closes the returned response's body.
type WeatherGrid interface {
	// Latest returns the model's own capture manifest.
	Latest(ctx context.Context, conditional http.Header) (*http.Response, error)
	// Object returns one .om file's bytes, or answers a HEAD, for the run
	// named by referenceTime and the hour named by validTime. conditional is
	// forwarded to the adapter, which decides which of its entries apply.
	// method must be GET or HEAD.
	Object(
		ctx context.Context, referenceTime, validTime time.Time, method string, conditional http.Header,
	) (*http.Response, error)
}

// ZwiftWorld is the virtual world one indoor ride was ridden in: the corners
// its coordinates fall between, and the name to say. Declared here so this
// package needs no import of the Zwift adapter that knows the table.
type ZwiftWorld struct {
	Name  string
	ID    int64
	North float64
	West  float64
	South float64
	East  float64
	// ImageQuarterTurns is how many quarter turns clockwise the browser has to
	// turn the artwork by before the corners above describe it.
	ImageQuarterTurns int
}

// ZwiftWorldOf reads a stored Zwift summary and reports the world it names, if
// the world is one this service knows. The composition root supplies it.
type ZwiftWorldOf func(summary []byte) (ZwiftWorld, bool)

// WorldRoads are the roads of one virtual world, longitude first, in the frame of
// the line they were asked for.
type WorldRoads struct {
	World string
	Lines [][][2]float64
}

// VirtualRoads finds the roads of the world a MyWhoosh line was ridden in.
type VirtualRoads func(line [][2]float64) (WorldRoads, bool)

// ZwiftWorldMaps serves Zwift's published world map artwork from this origin,
// so the browser never reaches a CDN that would refuse it anyway. Satisfied by
// internal/zwift's relay.
type ZwiftWorldMaps interface {
	// Image is one world's artwork, the content type to serve it as and its
	// entity tag. found is false for an id no world has, which is not a failure.
	Image(ctx context.Context, worldID int64) (data []byte, contentType, etag string, found bool, err error)
}
