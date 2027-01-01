// Package httpapi owns identity-gated JSON, OAuth, and browser UI HTTP handling.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	openapi "github.com/nobbs/domestique/internal/httpapi/contract"
	"github.com/nobbs/domestique/internal/route"
	"github.com/nobbs/domestique/internal/runtimeconfig"
	"github.com/nobbs/domestique/internal/session"
)

// The cookies this service sets. The `__Host-` prefix is enforced by the
// browser only, so Secure, Path=/ and the absent Domain are set by hand too.
const (
	sessionCookie = "__Host-domestique_session"
	loginCookie   = "__Host-domestique_login"
	// impersonatorCookie holds an admin's own session token while it browses
	// as another subject, so stopping restores it without a sign-in.
	impersonatorCookie = "__Host-domestique_impersonator"
)

// loginCookieSeconds bounds a sign-in that was started and never finished. It
// matches internal/session's own login lifetime.
const loginCookieSeconds = 600

// maximumRequestBytes bounds the only request bodies this service reads. They
// carry two booleans, so anything larger is a mistake or an attempt.
const maximumRequestBytes = 1 << 10

// maximumSettingsBytes bounds the one body that is larger by design: the basemap
// list carries two URLs per entry.
const maximumSettingsBytes = 16 << 10

// maximumPlanBytes bounds a plan body: up to 200 waypoints and 20 avoided
// areas at full float64 precision, plus a name and a profile.
const maximumPlanBytes = 24 << 10

// maximumWebhookBytes bounds an inbound provider notification. A workout summary
// is small, and the three fields this service reads of one are smaller.
const maximumWebhookBytes = 64 << 10

const (
	cacheAPI       = "no-store"
	cacheDocument  = "no-cache"
	cacheImmutable = "public, max-age=31536000, immutable"
	// cacheImmutableGated is cacheImmutable for an artefact behind the identity
	// gate. A shared cache must not hold one at all: what it would store depends
	// on the session that asked for it, and a stored copy served on to a caller
	// without one would hand out an answer the gate exists to withhold.
	cacheImmutableGated = "private, max-age=31536000, immutable"
	// cacheWeatherGridObject: private for the same identity-gate reason as
	// above, a week rather than a year.
	cacheWeatherGridObject = "private, max-age=604800, immutable"
	// cacheWeatherGridLatest matches the browser reader's own 60s manifest TTL.
	cacheWeatherGridLatest = "private, max-age=60"
)

// The shapes a build stamp may have before this package will serve it: only a
// full commit object name and a `sha256:` digest leave the service.
const (
	revisionLength = 40
	digestPrefix   = "sha256:"
	digestLength   = 64
)

// Options carries the non-secret settings the HTTP surface needs.
type Options struct {
	// Sessions is who is signed in, and the sign-in flow that creates a
	// session. Required: without it the service has no gate at all.
	Sessions Sessions

	// Tokens issues and admits API tokens. Optional: without it no bearer token
	// is admitted and the /v1/tokens addresses are unregistered.
	Tokens Tokens

	// contract is the parsed document and its compiled schemas. Building one
	// costs seconds under the race detector, so the tests share a single one.
	contract *servedContract

	// SurfaceIndexFunc reports the map build classifications are read from, false
	// when off or still building. It asks the live index, not the state file.
	SurfaceIndexFunc func() (generation string, builtAt time.Time, ok bool)

	// SurfaceRegionsFunc names the regions that map build covers, none when there
	// is no build.
	SurfaceRegionsFunc func() []string

	// RideModelValidation is the loaded profile's measured unseen-route error. One
	// value per profile, so every stage carries the same. Nil when absent.
	RideModelValidationFunc func() *RideModelValidation

	// RideModelStatusFunc reports the coefficient pair in force, so the settings
	// page can show what a prediction was priced with. Optional.
	RideModelStatusFunc func() RideModelStatus

	// Settings are the runtime settings this handler serves and edits. Required.
	// Read per request, never held: an edit reaches the page and the CSP at once.
	Settings SettingsState

	// StyleOrigins reports the further origins the configured styles name for
	// their glyphs, sprites, and tiles. Optional: a nil one leaves the policy
	// naming the configured style origins alone, which is every host a provider
	// serving all four from one place needs.
	StyleOrigins StyleOrigins

	// Alerts are what this service can announce and what an operator has decided
	// about each. Required.
	Alerts Alerts

	// Tasks are the background activities this handler lists and starts.
	// Required.
	Tasks Tasks

	// Plans is the admin-composed local route source. Optional: nil leaves the
	// whole /v1/plans group unregistered, answering 404, and reports planning
	// as unconfigured — the shape a build with no routing engine takes.
	Plans Plans

	// CuePoints optionally words and places a plan's turns as its course does. Nil
	// leaves them out of every plan answer.
	CuePoints CuePoints

	// PlanDeliveries optionally reports each rider's copy of a plan. Nil leaves
	// the address unregistered.
	PlanDeliveries PlanDeliveries

	// Snapper optionally moves a plan's waypoints onto the nearest way. Nil
	// leaves the address unregistered, as a build with no planner has it.
	Snapper Snapper

	// RegionBorders optionally answers regions' outlines. Nil leaves the address
	// unregistered.
	RegionBorders RegionBorders

	// Places optionally names a plan's waypoints and finds places by name. Nil
	// leaves both addresses unregistered, answering 404, and reports place names
	// as unconfigured: the shape a build with no geocoder takes.
	Places Places

	// SurfaceClassifier optionally classifies plan geometry against the current
	// local map. A missing classifier leaves plan responses unclassified.
	SurfaceClassifier SurfaceClassifier

	// WebhookTokens verifies the token an inbound provider notification carries.
	// Optional: without it, or until a webhook token is stored, POST
	// /webhooks/wahoo answers not found.
	WebhookTokens WebhookTokens

	// ZwiftWorldMaps relays Zwift's world map artwork. Absent leaves the asset
	// route answering not found, which is what a build with no Zwift source
	// should answer.
	ZwiftWorldMaps ZwiftWorldMaps

	// ZwiftWorldOf names the world a stored Zwift summary was ridden in. Absent
	// leaves every indoor ride served with no world, as before there were any.
	ZwiftWorldOf ZwiftWorldOf

	// VirtualRoads finds the roads under a MyWhoosh ride. Absent leaves every
	// such ride on a plain background.
	VirtualRoads VirtualRoads

	// BuildRevision and BuildImageDigest name the source commit and the image
	// running it. Both optional, and published only when well-formed.
	BuildRevision string

	// BuildImageDigest is the digest alone. Whatever registry and repository the
	// host pulls it from is deployment topology and stays on the host.
	BuildImageDigest string

	// BrowserOriginURL is an absolute HTTPS URL on the hostname a browser reaches
	// this service at. Only scheme and host are read; it is the one allowed origin.
	BrowserOriginURL string

	// StoppingTypes are the provider workout types a rider's own stopping habit
	// is read from: the rides that stop for something. Empty offers no habit.
	StoppingTypes []int

	// IndoorTypes are the provider workout types ridden over no ground, served
	// with no map regardless of what coordinates they stored.
	IndoorTypes []int
}

// RideModelValidation is the frozen coefficient profile's measured
// unseen-route error, from the same route-disjoint benchmark that froze it.
type RideModelValidation struct {
	BiasPercent    float64
	MAEPercent     float64
	P90Percent     float64
	EvaluatedRides int
}

// RideModelStatus is the coefficient pair predictions are priced with, and
// whether it came from a calibration or is still the built-in one.
type RideModelStatus struct {
	CalibrationCutoff string
	SecondsPerKM      float64
	SecondsPerAscentM float64
	EvaluatedRides    int
	Calibrated        bool
}

// Handler enforces browser-session identity and exposes the v1 HTTP surface.
type Handler struct {
	oauth       OAuth
	syncRuns    Sync
	state       State
	assets      Assets
	weather     Weather
	weatherGrid WeatherGrid
	// validate holds every request to the document before it reaches a
	// handler: parameter bounds, request bodies, and provenance.
	validate     func(http.Handler) http.Handler
	sessions     Sessions
	tokens       Tokens
	surfaceIndex func() (string, time.Time, bool)
	// surfaceRegions names the regions that map build covers.
	surfaceRegions func() []string
	now            func() time.Time
	mux            *http.ServeMux
	// entry is serve wrapped in the request log, composed once at construction
	// rather than on every request.
	entry               http.Handler
	rideModelValidation func() *RideModelValidation
	rideModelStatus     func() RideModelStatus
	settings            SettingsState
	styleOrigins        StyleOrigins
	alerts              Alerts
	tasks               Tasks
	plans               Plans
	cuePoints           CuePoints
	planDeliveries      PlanDeliveries
	places              Places
	snapper             Snapper
	regionBorders       RegionBorders
	surface             SurfaceClassifier
	webhookTokens       WebhookTokens
	zwiftWorldMaps      ZwiftWorldMaps
	zwiftWorldOf        ZwiftWorldOf
	virtualRoads        VirtualRoads
	buildRevision       string
	buildImageDigest    string
	browserOrigin       string
	stoppingTypes       []int
	indoorTypes         []int
}

// New creates a handler. Health checks are intentionally unauthenticated;
// deployment must keep the listener private to the local Tailscale proxy.
func New(
	options *Options,
	oauthService OAuth,
	state State,
	syncRuns Sync,
	assets Assets,
	weather Weather,
	weatherGrid WeatherGrid,
) (*Handler, error) {
	if options == nil || oauthService == nil || state == nil || syncRuns == nil || assets == nil ||
		weather == nil || weatherGrid == nil {
		return nil, errors.New(
			"http options, oauth service, state, sync process, assets, weather, and weather grid are required",
		)
	}
	if options.Sessions == nil {
		return nil, errors.New("a session service is required")
	}
	if options.Alerts == nil {
		return nil, errors.New("the alert matrix is required")
	}
	if options.Tasks == nil {
		return nil, errors.New("the task list is required")
	}
	browserOrigin, err := browserOriginOf(options.BrowserOriginURL)
	if err != nil {
		return nil, err
	}
	// The settings are not re-checked here: they arrive already validated by the
	// same rules an edit through this handler is held to.
	if options.Settings == nil {
		return nil, errors.New("the runtime settings are required")
	}

	handler := &Handler{
		mux:                 http.NewServeMux(),
		oauth:               oauthService,
		state:               state,
		syncRuns:            syncRuns,
		assets:              assets,
		weather:             weather,
		weatherGrid:         weatherGrid,
		settings:            options.Settings,
		styleOrigins:        options.StyleOrigins,
		alerts:              options.Alerts,
		tasks:               options.Tasks,
		webhookTokens:       options.WebhookTokens,
		stoppingTypes:       slices.Clone(options.StoppingTypes),
		indoorTypes:         slices.Clone(options.IndoorTypes),
		zwiftWorldMaps:      options.ZwiftWorldMaps,
		zwiftWorldOf:        options.ZwiftWorldOf,
		virtualRoads:        options.VirtualRoads,
		buildRevision:       publishableRevision(options.BuildRevision),
		buildImageDigest:    publishableDigest(options.BuildImageDigest),
		browserOrigin:       browserOrigin,
		surfaceIndex:        options.SurfaceIndexFunc,
		surfaceRegions:      options.SurfaceRegionsFunc,
		rideModelValidation: options.RideModelValidationFunc,
		rideModelStatus:     options.RideModelStatusFunc,
		now:                 time.Now,
		plans:               options.Plans,
		cuePoints:           options.CuePoints,
		planDeliveries:      options.PlanDeliveries,
		places:              options.Places,
		snapper:             options.Snapper,
		regionBorders:       options.RegionBorders,
		surface:             options.SurfaceClassifier,

		sessions: options.Sessions,
		tokens:   options.Tokens,
	}
	if err := handler.useContractValidation(options.contract); err != nil {
		return nil, err
	}
	handler.routes()
	handler.entry = handler.logged(http.HandlerFunc(handler.serve))

	return handler, nil
}

// routes registers the API and browser surfaces. The identity gate sits outside
// both, while the document validator applies only to API and OAuth requests.
func (h *Handler) routes() {
	h.mux.HandleFunc("GET /healthz", h.GetHealth)
	h.mux.HandleFunc("GET /v1/status", h.GetStatus)
	h.mux.HandleFunc("GET /v1/sync/runs", h.GetSyncRuns)
	h.mux.HandleFunc("GET /v1/routes", h.GetRoutes)
	h.mux.HandleFunc("GET /v1/activities", h.whileRides(h.GetActivities))
	h.mux.HandleFunc("GET /v1/activities/fitness", h.whileRides(h.GetFitness))
	h.mux.HandleFunc("GET /v1/activities/{activityId}/track", h.whileRides(h.GetActivityTrack))
	h.mux.HandleFunc("POST /v1/activities/{activityId}/reanalyse", h.whileRides(h.adminOnly(h.ReanalyseActivity)))
	h.mux.HandleFunc("GET /v1/activities/{activityId}/series/{series}", h.whileRides(h.GetActivitySeries))
	h.mux.HandleFunc("GET /v1/activities/{activityId}/splits", h.whileRides(h.GetActivitySplits))
	h.mux.HandleFunc(
		"GET /v1/activities/{activityId}/heartRateDistribution", h.whileRides(h.GetActivityHeartRateDistribution),
	)
	h.mux.HandleFunc("GET /v1/providers/{provider}/sourceRoutes/{sourceRouteId}/routes/{stageOrder}", h.GetRoute)
	h.mux.HandleFunc(
		"GET /v1/providers/{provider}/sourceRoutes/{sourceRouteId}/routes/{stageOrder}/geometry",
		h.GetRouteGeometry)
	h.mux.HandleFunc(
		"GET /v1/providers/{provider}/sourceRoutes/{sourceRouteId}/routes/{stageOrder}/activities",
		h.whileRides(h.GetRouteActivities))
	h.mux.HandleFunc(
		"GET /v1/providers/{provider}/sourceRoutes/{sourceRouteId}/routes/{stageOrder}/climbs",
		h.GetRouteClimbs)
	h.mux.HandleFunc(
		"POST /v1/providers/{provider}/sourceRoutes/{sourceRouteId}/routes/{stageOrder}/reprocess",
		h.adminOnly(h.ReprocessRoute))
	h.mux.HandleFunc("GET /v1/providers/{provider}/routes/{routeId}/stages/{stage}", h.RedirectStageRoute)
	h.mux.HandleFunc(
		"GET /v1/providers/{provider}/routes/{routeId}/stages/{stage}/geometry", h.RedirectStageGeometry)
	h.mux.HandleFunc(
		"POST /v1/providers/{provider}/routes/{routeId}/stages/{stage}/reprocess", h.adminOnly(h.RedirectStageReprocess))
	h.mux.HandleFunc("GET /v1/routes/{routeId}/stages/{stage}", h.RedirectLegacyRoute)
	h.mux.HandleFunc("GET /v1/routes/{routeId}/stages/{stage}/geometry", h.RedirectLegacyGeometry)
	h.mux.HandleFunc("POST /v1/routes/{routeId}/stages/{stage}/reprocess", h.adminOnly(h.RedirectLegacyReprocess))
	h.mux.HandleFunc("GET /v1/settings", h.adminOnly(h.GetSettings))
	h.mux.HandleFunc("PUT /v1/settings/wahoo", h.adminOnly(h.SetWahooApplication))
	h.mux.HandleFunc("PUT /v1/settings/sources/{provider}", h.adminOnly(h.SetSource))
	h.mux.HandleFunc("PUT /v1/settings/notifications", h.adminOnly(h.SetNotifications))
	h.mux.HandleFunc("PUT /v1/settings/alerts", h.adminOnly(h.SetAlerts))
	h.mux.HandleFunc("PUT /v1/settings/timezone", h.adminOnly(h.SetTimezone))
	h.mux.HandleFunc("GET /v1/tasks", h.adminOnly(h.ListTasks))
	h.mux.HandleFunc("GET /v1/tasks/runs", h.adminOnly(h.GetTaskRuns))
	h.mux.HandleFunc("PUT /v1/tasks/{name}/schedule", h.adminOnly(h.SetTaskSchedule))
	h.mux.HandleFunc("POST /v1/tasks/{name}/run", h.RunTask)
	h.mux.HandleFunc("POST /v1/tasks/{name}/run/{argument}", h.RunTask)
	h.mux.HandleFunc("PUT /v1/settings/basemaps", h.adminOnly(h.SetBasemaps))
	h.mux.HandleFunc("PUT /v1/settings/surface", h.adminOnly(h.SetSurface))
	h.mux.HandleFunc("PUT /v1/settings/sync", h.adminOnly(h.SetSync))
	h.mux.HandleFunc("PUT /v1/settings/features", h.adminOnly(h.SetFeatures))
	if h.regionBorders != nil {
		h.mux.HandleFunc("GET /v1/regions/borders", h.adminOnly(h.GetRegionBorders))
	}
	if h.plans != nil {
		h.mux.HandleFunc("POST /v1/plans/route", h.whilePlanner(h.adminOnly(h.PreviewPlanRoute)))
		h.mux.HandleFunc("GET /v1/plans", h.whilePlanner(h.adminOnly(h.ListPlans)))
		h.mux.HandleFunc("POST /v1/plans", h.whilePlanner(h.adminOnly(h.CreatePlan)))
		h.mux.HandleFunc("GET /v1/plans/{planId}", h.whilePlanner(h.adminOnly(h.GetPlan)))
		h.mux.HandleFunc("PUT /v1/plans/{planId}", h.whilePlanner(h.adminOnly(h.ReplacePlan)))
		h.mux.HandleFunc("DELETE /v1/plans/{planId}", h.whilePlanner(h.adminOnly(h.DeletePlan)))
		if h.planDeliveries != nil {
			h.mux.HandleFunc("GET /v1/plans/{planId}/delivery", h.whilePlanner(h.adminOnly(h.GetPlanDelivery)))
		}
		if h.places != nil {
			h.mux.HandleFunc("GET /v1/places/reverse", h.whilePlanner(h.adminOnly(h.ReversePlace)))
			h.mux.HandleFunc("GET /v1/places/search", h.whilePlanner(h.adminOnly(h.SearchPlaces)))
		}
		if h.snapper != nil {
			h.mux.HandleFunc("GET /v1/places/snap", h.whilePlanner(h.adminOnly(h.SnapPlace)))
		}
		h.mux.HandleFunc("GET /plan", h.GetPlanPage)
		h.mux.HandleFunc("GET /plan/{planId}", h.GetPlanPage)
	}
	if h.tokens != nil {
		h.mux.HandleFunc("GET /v1/tokens", h.adminOnly(h.browserOnly(h.ListAPITokens)))
		h.mux.HandleFunc("POST /v1/tokens", h.adminOnly(h.browserOnly(h.CreateAPIToken)))
		h.mux.HandleFunc("DELETE /v1/tokens/{tokenId}", h.adminOnly(h.browserOnly(h.RevokeAPIToken)))
	}
	// Not admin-gated: this section is the rider's own, read and written over
	// their own subject and no other's.
	h.mux.HandleFunc("GET /v1/settings/rider", h.GetRiderProfile)
	h.mux.HandleFunc("PUT /v1/settings/rider", h.SetRiderProfile)
	h.mux.HandleFunc("PUT /v1/settings/rider/credentials/zwift", h.SetRiderZwiftCredentials)
	h.mux.HandleFunc("DELETE /v1/settings/rider/credentials/zwift", h.DeleteRiderZwiftCredentials)
	h.mux.HandleFunc("PUT /v1/settings/rider/credentials/mywhoosh", h.SetRiderMyWhooshCredentials)
	h.mux.HandleFunc("DELETE /v1/settings/rider/credentials/mywhoosh", h.DeleteRiderMyWhooshCredentials)
	h.mux.HandleFunc("PUT /v1/settings/rider/credentials/wahoo", h.SetRiderWahooCredentials)
	h.mux.HandleFunc("DELETE /v1/settings/rider/credentials/wahoo", h.DeleteRiderWahooCredentials)
	h.mux.HandleFunc("DELETE /v1/settings/rider/connections/wahoo", h.DisconnectWahoo)
	h.mux.HandleFunc("GET /v1/webui/config", h.GetWebUIConfig)
	h.mux.HandleFunc("GET /v1/weather", h.GetWeather)
	h.mux.HandleFunc("GET /v1/zwift/worlds/{worldId}/map", h.whileRides(h.GetZwiftWorldMap))
	h.mux.HandleFunc("GET /v1/weather-grid/latest", h.GetWeatherGridLatest)
	h.mux.HandleFunc("GET /v1/weather-grid/object", h.GetWeatherGridObject)
	h.mux.HandleFunc("GET /auth/login", h.GetLoginPage)
	h.mux.HandleFunc("POST /auth/start", h.StartLogin)
	h.mux.HandleFunc("GET /auth/callback", h.CompleteLogin)
	h.mux.HandleFunc("POST /auth/logout", h.Logout)
	h.mux.HandleFunc("POST /auth/impersonate", h.StartImpersonation)
	h.mux.HandleFunc("POST /auth/impersonate/stop", h.StopImpersonation)
	// The bare path is a rider connecting their own account: the browser is
	// never told its own subject, so this is the only way a caller with no
	// target yet can start one at all.
	h.mux.HandleFunc("GET /oauth/wahoo/start", h.StartOAuth)
	h.mux.HandleFunc("GET /oauth/wahoo/start/{target}", h.StartOAuth)
	h.mux.HandleFunc("GET /oauth/wahoo/callback", h.CompleteOAuth)
	// Not under /v1/: that prefix is the session-gated, OpenAPI-described API,
	// and this is a provider posting with a shared token of its own.
	h.mux.HandleFunc("POST "+webhookWahooPath, h.ReceiveWahooWebhook)
	h.mux.HandleFunc("GET /assets/{asset}", h.GetAsset)
	h.mux.HandleFunc("GET /worker/{asset}", h.GetWorkerAsset)
	h.mux.HandleFunc("GET /favicon.svg", h.GetFavicon)
	h.mux.HandleFunc("GET /icon-256.png", h.GetIcon256)
	h.mux.HandleFunc("GET /icon-512.png", h.GetIcon512)
	h.mux.HandleFunc("GET /manifest.webmanifest", h.GetManifest)
	h.mux.HandleFunc("GET /{$}", h.GetIndex)
	h.mux.HandleFunc("GET /routes", h.GetRoutesPage)
	h.mux.HandleFunc("GET /routes/{provider}/{routeId}/{stage}", h.GetRoutePage)
	h.mux.HandleFunc("GET /routes/{routeId}/{stage}", h.RedirectLegacyRoutePage)
	h.mux.HandleFunc("GET /catalogue", h.GetCataloguePage)
	h.mux.HandleFunc("GET /activities", h.GetActivitiesPage)
	h.mux.HandleFunc("GET /activities/{activityId}", h.GetActivityPage)
	h.mux.HandleFunc("GET /account", h.GetAccountPage)
	h.mux.HandleFunc("GET /account/{section}", h.GetAccountPage)
	h.mux.HandleFunc("GET /admin", h.GetAdminPage)
	h.mux.HandleFunc("GET /admin/{section}", h.GetAdminPage)
	// Browser routes are explicit application navigation, not OpenAPI operations.
	// Separate because ServeMux has no pattern for the unmatched-path fallback.
	h.mux.HandleFunc("/", func(writer http.ResponseWriter, _ *http.Request) {
		h.notFound(writer)
	})
}

// ServeHTTP applies the shared response headers and dispatches.
func (h *Handler) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	h.entry.ServeHTTP(writer, request)
}

func (h *Handler) serve(writer http.ResponseWriter, request *http.Request) {
	header := writer.Header()
	// Composed without the configured map: no identity has been established yet,
	// and a request refused below is answered from here. The gate names the
	// origins once it has admitted somebody.
	header.Set("Content-Security-Policy", h.contentSecurityPolicy(request.URL.Path, false))
	header.Set("Referrer-Policy", "no-referrer")
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Cache-Control", cacheAPI)
	// Set on every answer, not only the ones that read the cookie: a blanket
	// Vary is what keeps a shared cache from reusing one caller's page for
	// another, and /healthz below is static enough not to mind.
	header.Set("Vary", "Cookie, Authorization")
	// HEAD as well as GET: Go's "GET /healthz" pattern answers both, and a
	// liveness probe that sends HEAD must not be told it needs an identity.
	if (request.Method == http.MethodGet || request.Method == http.MethodHead) &&
		request.URL.Path == "/healthz" {
		h.mux.ServeHTTP(writer, request)

		return
	}
	// The sign-in routes are how a caller becomes an identity, so gating them
	// would leave no way in. Their own guards are the login state and Origin.
	if strings.HasPrefix(request.URL.Path, "/auth/") {
		h.bounded(h.mux).ServeHTTP(writer, request)

		return
	}
	// Wahoo holds no session: the shared token in the body is the receiver's
	// whole authentication, see ReceiveWahooWebhook.
	if request.URL.Path == webhookWahooPath {
		h.bounded(h.mux).ServeHTTP(writer, request)

		return
	}
	// The sign-in page is the application bundle, so the artefacts it names are
	// fetched before any identity exists. They carry build output and no state.
	// Reads only: nothing else about these paths is served without a session.
	if (request.Method == http.MethodGet || request.Method == http.MethodHead) &&
		publicAsset(request.URL.Path) {
		// One answer for every caller, so the blanket Vary above is not true of
		// these: leaving it makes a cache re-fetch the whole bundle whenever the
		// cookie appears or goes, which is exactly at sign-in and sign-out.
		header.Del("Vary")
		h.mux.ServeHTTP(writer, request)

		return
	}
	if strings.HasPrefix(request.URL.Path, "/v1/") {
		h.tokenGated(h.bounded(h.validate(h.mux))).ServeHTTP(writer, request)

		return
	}
	if strings.HasPrefix(request.URL.Path, "/oauth/") {
		h.gated(h.bounded(h.validate(h.mux))).ServeHTTP(writer, request)

		return
	}
	h.gated(h.mux).ServeHTTP(writer, request)
}

// publicAsset reports a path served to anyone: the bundle and stylesheet the
// sign-in page loads, and the icons a browser asks for without being told to.
//
// The map's worker is deliberately not among them, and is emitted outside
// `assets/` so it cannot become one by accident: see GetWorkerAsset.
func publicAsset(path string) bool {
	switch path {
	case "/favicon.svg", "/icon-256.png", "/icon-512.png", "/manifest.webmanifest":
		return true
	}

	return strings.HasPrefix(path, "/assets/")
}

// bounded caps the body before the validator reads it. The validator reads a
// declared body whole, without a limit of its own.
func (h *Handler) bounded(next http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Body != nil && request.Body != http.NoBody {
			request.Body = http.MaxBytesReader(writer, request.Body, requestLimit(request.URL.Path))
		}
		next.ServeHTTP(writer, request)
	})
}

// plansPath is the prefix of every plan address, whose bodies carry up to 200
// waypoints and so outgrow every other request this service reads.
const plansPath = "/v1/plans"

// requestLimit is how large a body one path may carry.
func requestLimit(path string) int64 {
	if path == basemapsPath {
		return maximumSettingsBytes
	}
	if path == webhookWahooPath {
		return maximumWebhookBytes
	}
	if strings.HasPrefix(path, plansPath) {
		return maximumPlanBytes
	}

	return maximumRequestBytes
}

// identityKey addresses the signed-in caller in a request context.
type identityKey struct{}

// identityOf is who the gate admitted. Its zero value never reaches a handler:
// everything behind gated() runs only after a session was verified.
func identityOf(ctx context.Context) session.Identity {
	identity, ok := ctx.Value(identityKey{}).(session.Identity)
	if !ok {
		return session.Identity{}
	}

	return identity
}

// gated admits a caller holding a valid session cookie and puts the identity
// in the request context.
func (h *Handler) gated(next http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		cookie, err := request.Cookie(sessionCookie)
		if err != nil {
			h.unauthenticated(writer, request)

			return
		}
		identity, err := h.sessions.Verify(request.Context(), cookie.Value)
		if err != nil && !errors.Is(err, session.ErrInvalid) {
			failedBy(request, err)
			h.unavailable(writer)

			return
		}
		if err != nil {
			// The reason stays here. Telling an unauthenticated caller why its
			// session failed describes the check it has to defeat.
			h.clearCookie(writer, sessionCookie)
			h.unauthenticated(writer, request)

			return
		}

		// Composed again now that there is somebody to compose it for. The one set
		// before this gate names no tile origin, because every answer this gate
		// refuses is served to a caller that has proved nothing.
		writer.Header().Set("Content-Security-Policy", h.contentSecurityPolicy(request.URL.Path, true))
		next.ServeHTTP(writer, request.WithContext(
			context.WithValue(request.Context(), identityKey{}, identity)))
	})
}

// adminOnly refuses a session without the administrator claim. It wraps the
// shared reads and writes: settings, task administration, and reprocess.
func (h *Handler) adminOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		if !identityOf(request.Context()).Admin {
			h.forbidden(writer)

			return
		}
		next(writer, request)
	}
}

// whileRides answers not found while recorded rides are switched off, which is
// read per request so an edit needs no restart.
func (h *Handler) whileRides(next http.HandlerFunc) http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		if h.settings.Values().Features.RidesOff {
			h.notFound(writer)

			return
		}
		next(writer, request)
	}
}

// whilePlanner answers not found while the planner is switched off, as a build
// with no routing engine does.
func (h *Handler) whilePlanner(next http.HandlerFunc) http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		if h.settings.Values().Features.PlannerOff {
			h.notFound(writer)

			return
		}
		next(writer, request)
	}
}

// forbidden is what a session without the rights an operation needs is told.
func (h *Handler) forbidden(writer http.ResponseWriter) {
	h.error(writer, http.StatusForbidden, "forbidden", "an administrator identity is required")
}

// unauthenticated answers a caller with no usable session: a browser asking for
// a page is sent to sign in, everything else is told in this service's own
// error shape.
func (h *Handler) unauthenticated(writer http.ResponseWriter, request *http.Request) {
	if (request.Method == http.MethodGet || request.Method == http.MethodHead) &&
		strings.Contains(request.Header.Get("Accept"), "text/html") {
		http.Redirect(writer, request, "/auth/login", http.StatusFound)

		return
	}
	h.error(writer, http.StatusUnauthorized, "unauthorized", "an authenticated identity is required")
}

// setSessionCookie issues the session cookie. Every attribute the `__Host-`
// prefix requires is set by hand: the prefix is a browser-side check, not a
// browser-side default.
func (h *Handler) setSessionCookie(writer http.ResponseWriter, token string, expiresAt time.Time) {
	h.setTokenCookie(writer, sessionCookie, token, expiresAt)
}

// setTokenCookie issues one session-bearing cookie; a zero expiresAt makes it
// last as long as the browser session.
func (h *Handler) setTokenCookie(writer http.ResponseWriter, name, token string, expiresAt time.Time) {
	http.SetCookie(writer, &http.Cookie{
		Name:     name,
		Value:    token,
		Path:     "/",
		Expires:  expiresAt,
		Secure:   true,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}

// setLoginCookie carries the pending sign-in state. Lax rather than Strict: the
// callback is a top-level cross-site navigation, and Strict would withhold this
// cookie exactly there.
func (h *Handler) setLoginCookie(writer http.ResponseWriter, state string) {
	http.SetCookie(writer, &http.Cookie{
		Name:     loginCookie,
		Value:    state,
		Path:     "/",
		MaxAge:   loginCookieSeconds,
		Secure:   true,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}

// clearCookie expires one of this service's cookies, spelled with the same
// attributes it was set with so the browser replaces rather than adds.
func (h *Handler) clearCookie(writer http.ResponseWriter, name string) {
	http.SetCookie(writer, &http.Cookie{
		Name:     name,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		Secure:   true,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}

// contentSecurityPolicy confines the page to this service's origin plus each
// configured basemap's. Five allowances are not the operator's own choice:
//   - worker-src and child-src 'self' and blob: MapLibre loads a bundled worker and spawns blob ones;
//   - connect-src blob: a scalar weather overlay is painted to a canvas and
//     handed to MapLibre as an object URL, which MapLibre then fetches itself;
//   - style-src 'unsafe-inline': MapLibre styles its own controls inline;
//   - img-src and connect-src tile origins: sprites, glyphs, and tiles;
//   - script-src 'wasm-unsafe-eval': the weather-grid overlay's reader decodes
//     Open-Meteo's spatial files with a WebAssembly module. This names no
//     third party — every byte it decodes was already relayed through this
//     service's own /v1/weather-grid/* routes, never fetched by the browser
//     from Open-Meteo directly — so unlike a tile origin it is fixed here
//     rather than following what an operator configured. Like a tile origin,
//     though, it is only granted once identified: the overlay never renders
//     before then, so the pre-gate policy has no reason to carry it.
//
// A worker does not read this header from the document that started it: it is
// governed by the policy on its own response. The map's worker is therefore
// served from behind the identity gate, so that it is sent this policy rather
// than the one a public asset gets — see GetWorkerAsset.
//
// A basemap's own origin is only the host the style document is read from. The
// document is free to name another for its glyphs, its sprite, or its tiles,
// and a provider that splits them is common; those hosts are read from the
// style itself rather than configured, and are added here.
//
// Nothing served before an identity exists names a tile origin — the sign-in
// routes, a build artefact, or a request this service refused. The sign-in
// routes also allow one form, posted to /auth/start on this origin.
func (h *Handler) contentSecurityPolicy(path string, identified bool) string {
	formAction := "form-action 'none'"
	scriptSrc := "script-src 'self'"
	var tileOrigins []string
	if strings.HasPrefix(path, "/auth/") {
		formAction = "form-action 'self'"
	}
	// The configured map is named to a caller whose identity has been established
	// and to no other. Everything else — a build artefact, a sign-in page, a
	// refused request — is answered before there is anyone to name it to, and the
	// header would otherwise hand the origins to whoever asked.
	if identified {
		// A list that cannot be reduced to origins was never allowed to be stored, so
		// this is a bug. The header then names no tile origin, blanking the map.
		origins, err := tileOriginsOf(h.settings.Values().Basemaps)
		if err == nil {
			tileOrigins = origins
		}
		if h.styleOrigins != nil {
			tileOrigins = append(tileOrigins, h.styleOrigins.Origins()...)
			slices.Sort(tileOrigins)
			tileOrigins = slices.Compact(tileOrigins)
		}
		// The weather-grid overlay only ever renders behind the identity gate,
		// so the WASM grant has no reason to reach a sign-in page or a public
		// asset request.
		scriptSrc += " 'wasm-unsafe-eval'"
	}

	return strings.Join([]string{
		"default-src 'self'",
		"base-uri 'none'",
		"object-src 'none'",
		"frame-ancestors 'none'",
		formAction,
		scriptSrc,
		"style-src 'self' 'unsafe-inline'",
		"font-src 'self'",
		"worker-src 'self' blob:",
		"child-src 'self' blob:",
		strings.TrimSpace("img-src 'self' data: blob: " + strings.Join(tileOrigins, " ")),
		strings.TrimSpace("connect-src 'self' blob: " + strings.Join(tileOrigins, " ")),
	}, "; ")
}

// GetHealth answers the liveness probe: this process is answering HTTP. It
// reads nothing, so it stays outside the identity gate.
func (h *Handler) GetHealth(writer http.ResponseWriter, _ *http.Request) {
	h.writeJSON(writer, http.StatusOK, openapi.Health{Status: "ok"})
}

func (h *Handler) error(writer http.ResponseWriter, status int, code, message string) {
	body := openapi.Error{}
	body.Error.Code, body.Error.Message = code, message
	h.writeJSON(writer, status, body)
}

func (h *Handler) writeJSON(writer http.ResponseWriter, status int, value any) {
	if writer.Header().Get("Content-Type") == "" {
		writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	}
	writer.WriteHeader(status)
	if err := json.NewEncoder(writer).Encode(value); err != nil {
		return
	}
}

// browserOriginOf reduces a URL to the origin a browser names in an Origin
// header: lowercase scheme and host, default HTTPS port dropped.
func browserOriginOf(value string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(value))
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return "", errors.New("browser origin URL must be an absolute HTTPS URL")
	}

	return "https://" + strings.TrimSuffix(strings.ToLower(parsed.Host), ":443"), nil
}

// publishableRevision returns the commit object name this build may claim, or
// empty. Dropped rather than refused, so a bad stamp cannot stop the service.
func publishableRevision(value string) string {
	trimmed := strings.TrimSpace(value)
	if len(trimmed) != revisionLength || !isLowerHex(trimmed) {
		return ""
	}

	return trimmed
}

// publishableDigest returns the image digest this build may claim, or empty. A
// reference still carrying a registry and repository is refused, not trimmed.
func publishableDigest(value string) string {
	trimmed := strings.TrimSpace(value)
	hex, found := strings.CutPrefix(trimmed, digestPrefix)
	if !found || len(hex) != digestLength || !isLowerHex(hex) {
		return ""
	}

	return trimmed
}

// isLowerHex reports whether value is a non-empty run of lowercase hex digits,
// which is the shape both a commit object name and a digest have to have.
func isLowerHex(value string) bool {
	if value == "" {
		return false
	}
	for _, character := range value {
		switch {
		case character >= '0' && character <= '9':
		case character >= 'a' && character <= 'f':
		default:
			return false
		}
	}

	return true
}

// targetIDs are the targets this caller may see: every one for an admin, or
// the caller's own — at most one — for anyone else. Read per request against
// the store rather than held, since a target can appear the moment its
// owner first connects.
func (h *Handler) targetIDs(ctx context.Context) ([]string, error) {
	identity := identityOf(ctx)
	ids := []string{}
	if err := h.state.ForEachTarget(ctx, func(id, _, ownerSubject string) error {
		if identity.Admin || ownerSubject == identity.Subject {
			ids = append(ids, id)
		}

		return nil
	}); err != nil {
		return nil, fmt.Errorf("listing targets: %w", err)
	}

	return ids, nil
}

// sourceBaseURL is one provider's own web application, or empty when that
// provider is not configured.
func sourceBaseURL(sources []runtimeconfig.Source, provider route.Provider) string {
	for _, source := range sources {
		if source.Provider == provider {
			return source.BaseURL
		}
	}

	return ""
}

// tileOriginsOf reduces the basemaps to the distinct origins the page may reach,
// sorted. A dark style is held to its own entry's origin here too.
func tileOriginsOf(basemaps []runtimeconfig.Basemap) ([]string, error) {
	if len(basemaps) == 0 {
		return nil, errors.New("at least one basemap is required")
	}

	origins := make([]string, 0, len(basemaps))
	for _, basemap := range basemaps {
		origin, err := originOf(basemap.StyleURL)
		if err != nil {
			return nil, err
		}
		if basemap.StyleURLDark != "" {
			darkOrigin, darkErr := originOf(basemap.StyleURLDark)
			if darkErr != nil || darkOrigin != origin {
				return nil, errors.New("dark tile style URL must be on its basemap's style URL origin")
			}
		}
		origins = append(origins, origin)
	}
	slices.Sort(origins)

	return slices.Compact(origins), nil
}

// originOf reduces a URL to its scheme and host for use in a CSP source list.
func originOf(value string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(value))
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return "", errors.New("tile style URL must be an absolute HTTPS URL")
	}

	// Lowercased because a host is not case-sensitive, matching the configuration
	// layer's provenance comparison.
	return parsed.Scheme + "://" + strings.ToLower(parsed.Host), nil
}
