package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/nobbs/domestique/internal/activity"
	"github.com/nobbs/domestique/internal/auth0"
	"github.com/nobbs/domestique/internal/claude"
	"github.com/nobbs/domestique/internal/config"
	"github.com/nobbs/domestique/internal/httpapi"
	"github.com/nobbs/domestique/internal/komoot"
	"github.com/nobbs/domestique/internal/mywhoosh"
	"github.com/nobbs/domestique/internal/ridemodel"
	"github.com/nobbs/domestique/internal/rider"
	"github.com/nobbs/domestique/internal/route"
	"github.com/nobbs/domestique/internal/runtimeconfig"
	"github.com/nobbs/domestique/internal/session"
	"github.com/nobbs/domestique/internal/sqlite"
	syncservice "github.com/nobbs/domestique/internal/sync"
	"github.com/nobbs/domestique/internal/task"
	"github.com/nobbs/domestique/internal/veloplanner"
	"github.com/nobbs/domestique/internal/wahoo"
	"github.com/nobbs/domestique/internal/wahoodevice"
	"github.com/nobbs/domestique/internal/zwift"
)

// oauthCallbackPath is where this service receives a Wahoo authorization. It is
// fixed rather than configurable because the Wahoo application registers one
// redirect URL and this binary serves exactly this path.
const oauthCallbackPath = "/oauth/wahoo/callback"

// signInCallbackPath is where the sign-in provider returns a browser. Fixed for
// the same reason: the Auth0 application registers one redirect URL.
const signInCallbackPath = "/auth/callback"

// newSignInClient builds the configured Auth0 tenant as a sign-in provider.
func newSignInClient(settings *config.Settings) (*auth0.Client, error) {
	client, err := auth0.New(&auth0.Options{
		Domain:       settings.Auth.Auth0.Domain,
		ClientID:     settings.Auth.Auth0.ClientID,
		Connection:   settings.Auth.Auth0.Connection,
		ClientSecret: settings.Auth.Auth0.ClientSecret(),
		RedirectURL:  settings.HTTP.BrowserOriginURL + signInCallbackPath,
	})
	if err != nil {
		return nil, fmt.Errorf("building the auth0 client: %w", err)
	}

	return client, nil
}

// signInProvider adapts the Auth0 client to session.Provider, which is kept to
// primitives so that package never imports this adapter.
type signInProvider struct{ client *auth0.Client }

func (p signInProvider) AuthorizationURL(ctx context.Context, state, nonce, codeVerifier string) (string, error) {
	return p.client.AuthorizationURL(ctx, state, nonce, codeVerifier) //nolint:wrapcheck // forwarding to the client this holds
}

func (p signInProvider) Exchange(
	ctx context.Context, code, codeVerifier, nonce string,
) (session.ExchangedIdentity, error) {
	identity, err := p.client.Exchange(ctx, code, codeVerifier, nonce)
	if err != nil {
		return session.ExchangedIdentity{}, err //nolint:wrapcheck // forwarding to the client this holds
	}

	return exchangedIdentityFrom(identity), nil
}

// exchangedIdentityFrom narrows an Auth0 identity to what session.Provider
// needs, split out from Exchange so the field mapping is directly testable
// without a live or fake token exchange.
func exchangedIdentityFrom(identity auth0.Identity) session.ExchangedIdentity {
	return session.ExchangedIdentity{
		Subject: identity.Subject, Email: identity.Email, Name: identity.Name, Nickname: identity.Nickname,
		Access: identity.Access, Admin: identity.Admin,
	}
}

// sessionStore tells the session service which of the store's errors mean the
// token names no live session, as opposed to a read that failed.
type sessionStore struct{ *sqlite.Store }

func (s sessionStore) Session(
	ctx context.Context, tokenDigest []byte, now time.Time,
) (subject, display, nickname string, admin bool, err error) {
	subject, display, nickname, admin, err = s.Store.Session(ctx, tokenDigest, now)
	if errors.Is(err, sqlite.ErrSessionNotFound) || errors.Is(err, sqlite.ErrSessionExpired) {
		err = fmt.Errorf("%w: %w", session.ErrInvalid, err)
	}

	return subject, display, nickname, admin, err
}

// webhookTokens answers whether an inbound notification carries the configured
// token. Kept here rather than in the HTTP surface, which is never handed a
// credential's value.
type webhookTokens struct{ settings *runtimeconfig.Current }

// VerifyWahooWebhookToken compares digests of a fixed length, so a refusal
// costs the same however much of the token, or of its length, was right. An
// unconfigured token verifies nothing.
func (w webhookTokens) VerifyWahooWebhookToken(_ context.Context, presented string) (bool, error) {
	configured := w.settings.Secret(runtimeconfig.SecretWahooWebhookToken)
	if !configured.IsSet() {
		return false, nil
	}
	expected := sha256.Sum256(configured.Bytes())
	offered := sha256.Sum256([]byte(presented))

	return subtle.ConstantTimeCompare(expected[:], offered[:]) == 1, nil
}

// targetIDsTimeout bounds the one local read targetIDs performs. A stuck read
// must not stall whatever task-scheduling path asked for the target list.
const targetIDsTimeout = 3 * time.Second

// errNotConfigured reports that the settings an upstream client is built from
// have not been entered yet. It is deliberately not an upstream failure: a
// service that has never been configured is doing exactly what it was deployed
// to do, and the settings page is where it is fixed.
var errNotConfigured = errors.New("the Wahoo application is not configured yet")

// wahooProvider hands out the Wahoo client the settings in force describe. The
// client carries the request budget observed from Wahoo's own responses, so it is
// rebuilt only when those settings change: a fresh one believes it has a full
// daily quota and spends real requests finding out otherwise.
type wahooProvider struct {
	settings    *runtimeconfig.Current
	store       *sqlite.Store
	client      *wahoo.Client
	redirectURL string
	built       wahooApplication
	generation  uint64
	mutex       sync.Mutex
}

// wahooApplication is the whole of what a client is built from, compared so
// that an edit to a setting the client never reads keeps the one already built.
// The secret is held as a digest because the only question ever asked of it
// here is whether it is still the one the client holds.
type wahooApplication struct {
	apiBaseURL   string
	oauthBaseURL string
	clientID     string
	secret       [sha256.Size]byte
}

// newWahooProvider builds the provider for one browser origin. The redirect URL
// is derived rather than configured: it is this service's own callback path on
// the origin a browser reaches it at, which is the only URL Wahoo may send an
// authorization back to.
func newWahooProvider(settings *runtimeconfig.Current, store *sqlite.Store, browserOriginURL string) *wahooProvider {
	return &wahooProvider{settings: settings, store: store, redirectURL: browserOriginURL + oauthCallbackPath}
}

func (p *wahooProvider) current() (*wahoo.Client, error) {
	p.mutex.Lock()
	defer p.mutex.Unlock()

	snapshot := p.settings.Snapshot()
	generation := snapshot.Generation()
	if p.client != nil && p.generation == generation {
		return p.client, nil
	}
	values := snapshot.Values().Wahoo
	secret := snapshot.Secret(runtimeconfig.SecretWahooClientSecret)
	if values.APIBaseURL == "" || values.OAuthBaseURL == "" || values.ClientID == "" ||
		!secret.IsSet() {
		return nil, errNotConfigured
	}
	application := wahooApplication{
		apiBaseURL:   values.APIBaseURL,
		oauthBaseURL: values.OAuthBaseURL,
		clientID:     values.ClientID,
		secret:       sha256.Sum256(secret.Bytes()),
	}
	if p.client != nil && p.built == application {
		p.generation = generation

		return p.client, nil
	}
	client, err := wahoo.New(&wahoo.Options{
		APIBaseURL:   values.APIBaseURL,
		OAuthBaseURL: values.OAuthBaseURL,
		ClientID:     values.ClientID,
		RedirectURL:  p.redirectURL,
		ClientSecret: secret.Bytes(),
		QuotaStore:   wahooQuotaStore{store: p.store},
		Spender:      task.Running,
	})
	if err != nil {
		return nil, fmt.Errorf("creating Wahoo client: %w", err)
	}
	p.client, p.built, p.generation = client, application, generation

	return client, nil
}

// targetIDs are every self-service target's slot, unfiltered by owner: none
// at all until the Wahoo application itself is configured, so an incomplete
// setup makes runs report they are not ready rather than fail against an
// application that does not exist. Background reconciliation has no notion
// of ownership — it reconciles whatever rows exist, the same as it always
// has; only the HTTP surface a rider or admin actually sees is scoped.
func (p *wahooProvider) targetIDs() []string {
	if _, err := p.current(); err != nil {
		return nil
	}

	// Best effort: the sync service's own targetIDs has no error channel, so a
	// read failure here is reported as no targets — the "not ready" state a
	// caller already handles — but logged first, so it is not read as the
	// ordinary "nothing configured yet" case an operator need not act on. The
	// read is bounded so a stuck store cannot stall this call forever.
	ctx, cancel := context.WithTimeout(context.Background(), targetIDsTimeout)
	defer cancel()
	ids := []string{}
	if err := p.store.ForEachTarget(ctx, func(id, _, _ string) error {
		ids = append(ids, id)

		return nil
	}); err != nil {
		slog.Error("reading target IDs", "error", err)

		return nil
	}

	return ids
}

func (p *wahooProvider) AuthorizationURL(state string) (string, error) {
	client, err := p.current()
	if err != nil {
		return "", err
	}

	return client.AuthorizationURL(state) //nolint:wrapcheck // forwarding to the client this holds
}

func (p *wahooProvider) ExchangeAuthorizationCode(ctx context.Context, code string) (accessToken, refreshToken string, err error) {
	client, err := p.current()
	if err != nil {
		return "", "", err
	}

	return client.ExchangeAuthorizationCode(ctx, code) //nolint:wrapcheck // forwarding to the client this holds
}

func (p *wahooProvider) AuthenticatedUser(ctx context.Context, accessToken string) (string, error) {
	client, err := p.current()
	if err != nil {
		return "", err
	}

	return client.AuthenticatedUser(ctx, accessToken) //nolint:wrapcheck // forwarding to the client this holds
}

func (p *wahooProvider) Deauthorize(ctx context.Context, accessToken string) error {
	client, err := p.current()
	if err != nil {
		return err
	}

	return client.Deauthorize(ctx, accessToken) //nolint:wrapcheck // forwarding to the client this holds
}

func (p *wahooProvider) RefreshAccessToken(ctx context.Context, refreshToken string) (accessToken, replacementRefreshToken string, err error) {
	client, err := p.current()
	if err != nil {
		return "", "", err
	}

	return client.RefreshAccessToken(ctx, refreshToken) //nolint:wrapcheck // forwarding to the client this holds
}

func (p *wahooProvider) ListOwnedRoutes(ctx context.Context, accessToken string) (map[string]int64, error) {
	client, err := p.current()
	if err != nil {
		return nil, err
	}

	return client.ListOwnedRoutes(ctx, accessToken) //nolint:wrapcheck // forwarding to the client this holds
}

func (p *wahooProvider) DeleteOwnedRoutes(ctx context.Context, accessToken string) (int, error) {
	client, err := p.current()
	if err != nil {
		return 0, err
	}

	return client.DeleteOwnedRoutes(ctx, accessToken) //nolint:wrapcheck // forwarding to the client this holds
}

func (p *wahooProvider) CreateRoute(ctx context.Context, accessToken string, stage *route.Route, fitData []byte) (routeID int64, err error) {
	client, err := p.current()
	if err != nil {
		return 0, err
	}

	return client.CreateRoute(ctx, accessToken, stage, fitData) //nolint:wrapcheck // forwarding to the client this holds
}

func (p *wahooProvider) UpdateRoute(ctx context.Context, routeID int64, accessToken string, stage *route.Route, fitData []byte) (updatedRouteID int64, err error) {
	client, err := p.current()
	if err != nil {
		return 0, err
	}

	return client.UpdateRoute(ctx, routeID, accessToken, stage, fitData) //nolint:wrapcheck // forwarding to the client this holds
}

func (p *wahooProvider) DeleteRoute(ctx context.Context, routeID int64, accessToken string) error {
	client, err := p.current()
	if err != nil {
		return err
	}

	return client.DeleteRoute(ctx, routeID, accessToken) //nolint:wrapcheck // forwarding to the client this holds
}

// ListActivities reads the rider's recorded activities in this service's own
// vocabulary, so the activity package never learns Wahoo's word for them.
func (p *wahooProvider) ListActivities(
	ctx context.Context, accessToken string,
) (listings []activity.Listing, requests int, err error) {
	client, err := p.current()
	if err != nil {
		return nil, 0, err
	}
	workouts, requests, err := client.ListWorkouts(ctx, accessToken)
	if err != nil {
		return nil, requests, fmt.Errorf("listing Wahoo workouts: %w", err)
	}

	return activityListings(workouts), requests, nil
}

// ActivityListingHead reads the account's first page of activities and how many
// it holds, which is what tells a poll whether the whole list is worth reading.
func (p *wahooProvider) ActivityListingHead(ctx context.Context, accessToken string) (listings []activity.Listing, total int, err error) {
	client, err := p.current()
	if err != nil {
		return nil, 0, err
	}
	workouts, total, err := client.WorkoutListingHead(ctx, accessToken)
	if err != nil {
		return nil, 0, fmt.Errorf("reading the Wahoo workout listing head: %w", err)
	}

	return activityListings(workouts), total, nil
}

// activityListings narrows Wahoo's workouts to what the activity package reads,
// split out so the field mapping is directly testable without a live client.
// Every workout is mapped, cycling or not: a reading of the account has to
// count what the account holds, or it cannot be compared with the account's own
// total again. IsRecordable is what decides which of them this service stores.
func activityListings(workouts []wahoo.Workout) []activity.Listing {
	listings := make([]activity.Listing, len(workouts))
	for index, workout := range workouts {
		listings[index] = activity.Listing{
			ID:         workout.ID,
			TypeID:     workout.WorkoutTypeID,
			LocationID: workout.WorkoutTypeLocationID,
			Starts:     workout.Starts,
		}
		if workout.Summary != nil {
			summary := activitySummaryOf(*workout.Summary)
			listings[index].Summary = &summary
		}
	}

	return listings
}

// Activity reads one workout's own listing entry, which is how a notification's
// workout id is verified against the account rather than trusted.
func (p *wahooProvider) Activity(ctx context.Context, accessToken string, id int64) (activity.Listing, error) {
	client, err := p.current()
	if err != nil {
		return activity.Listing{}, err
	}
	workout, err := client.Workout(ctx, accessToken, id)
	if err != nil {
		return activity.Listing{}, fmt.Errorf("reading a Wahoo workout: %w", err)
	}

	return activityListings([]wahoo.Workout{workout})[0], nil
}

// IsRecordable reports whether a listed activity is one this service records.
// Wahoo lists whatever a rider's device captured; domestique keeps cycling, so
// a run, a walk, a swim or a strength session is passed over rather than read.
func (p *wahooProvider) IsRecordable(listing activity.Listing) bool {
	return wahoo.IsBikingWorkout(listing.TypeID)
}

// DownloadActivityFIT reads the FIT file a stored summary names, from Wahoo's
// CDN. Where the URL sits in that document is Wahoo's shape, so it is read here.
func (p *wahooProvider) DownloadActivityFIT(ctx context.Context, summary activity.Summary) ([]byte, error) {
	client, err := p.current()
	if err != nil {
		return nil, err
	}
	fileURL, err := summaryFileURL(summary.Raw)
	if err != nil {
		return nil, err
	}
	data, err := client.DownloadWorkoutFIT(ctx, fileURL)
	if errors.Is(err, wahoo.ErrWorkoutFileRefused) {
		return nil, fmt.Errorf("%w: %w", activity.ErrNoActivityFile, err)
	}
	if err != nil {
		return nil, fmt.Errorf("downloading a Wahoo workout file: %w", err)
	}

	return data, nil
}

// summaryFileURL is the FIT file URL inside Wahoo's own summary document.
func summaryFileURL(raw []byte) (string, error) {
	var summary struct {
		File struct {
			URL string `json:"url"`
		} `json:"file"`
	}
	if err := json.Unmarshal(raw, &summary); err != nil {
		// The cause names a field or a token, never the file URL, so it may travel.
		return "", fmt.Errorf("%w: stored Wahoo workout summary could not be read as one: %w", activity.ErrNoActivityFile, err)
	}
	if summary.File.URL == "" {
		return "", fmt.Errorf("%w: stored Wahoo workout summary does not name a file", activity.ErrNoActivityFile)
	}

	return summary.File.URL, nil
}

// ActivitySummary reads one activity's totals and Wahoo's own summary document.
// The FIT file the summary names is downloaded separately, by the records phase.
func (p *wahooProvider) ActivitySummary(
	ctx context.Context, accessToken string, id int64,
) (activity.Summary, error) {
	client, err := p.current()
	if err != nil {
		return activity.Summary{}, err
	}
	summary, err := client.WorkoutSummary(ctx, accessToken, id)
	if err != nil {
		return activity.Summary{}, fmt.Errorf("reading a Wahoo workout summary: %w", err)
	}

	return activitySummaryOf(summary), nil
}

// activitySummaryOf maps one Wahoo summary to the totals this service stores.
// Wahoo's active and total durations are this service's moving and elapsed ones.
func activitySummaryOf(summary wahoo.WorkoutSummary) activity.Summary {
	return activity.Summary{
		Raw:            summary.Raw,
		DistanceMetres: summary.DistanceMetres,
		MovingSeconds:  summary.ActiveSeconds,
		ElapsedSeconds: summary.TotalSeconds,
		AscentMetres:   summary.AscentMetres,
	}
}

// IsUnauthorized classifies an error this provider returned. It answers without
// a client, because the sentinel belongs to the package rather than to any one
// client built from it.
func (p *wahooProvider) IsUnauthorized(err error) bool {
	return errors.Is(err, wahoo.ErrUnauthorized)
}

// IsUnreadable reports a summary rejection that belongs to one workout alone.
func (p *wahooProvider) IsUnreadable(err error) bool {
	return errors.Is(err, wahoo.ErrWorkoutUnreadable)
}

// IsRejected reports a refusal that belongs to the connection rather than to the
// resource asked for, and so applies to every request a poll would go on to make.
func (p *wahooProvider) IsRejected(err error) bool {
	return errors.Is(err, wahoo.ErrRequestRejected)
}

// RateLimit reports the budget the current client observed, and when it read it.
// An unconfigured service has spent nothing and knows nothing.
func (p *wahooProvider) RateLimit() (remaining int, resetAt, observedAt time.Time, ok bool) {
	client, err := p.current()
	if err != nil {
		return 0, time.Time{}, time.Time{}, false
	}

	return client.RateLimit()
}

// wahooQuotaStore carries the observed quota to and from the state store. The
// two adapters do not know about each other, so the translation lives here.
type wahooQuotaStore struct {
	store *sqlite.Store
}

func (q wahooQuotaStore) LoadQuota(ctx context.Context) (wahoo.Quota, bool, error) {
	stored, found, err := q.store.WahooQuota(ctx)
	if err != nil {
		return wahoo.Quota{}, false, fmt.Errorf("reading the stored Wahoo quota: %w", err)
	}

	return wahoo.Quota{
		ObservedAt: stored.ObservedAt,
		ExpiresAt:  stored.ExpiresAt,
		ResetAt:    stored.ResetAt,
		NotBefore:  stored.NotBefore,
		Remaining:  stored.Remaining,
	}, found, nil
}

func (q wahooQuotaStore) SaveQuota(ctx context.Context, quota *wahoo.Quota) error {
	if err := q.store.StoreWahooQuota(ctx, &sqlite.WahooQuota{
		ObservedAt: quota.ObservedAt,
		ExpiresAt:  quota.ExpiresAt,
		ResetAt:    quota.ResetAt,
		NotBefore:  quota.NotBefore,
		Remaining:  quota.Remaining,
	}); err != nil {
		return fmt.Errorf("storing the observed Wahoo quota: %w", err)
	}

	return nil
}

// sourceApplication is everything a source client is built from; an unchanged
// one keeps the built client and the session it holds.
type sourceApplication struct {
	baseURL  string
	email    []byte
	password []byte
}

func (a sourceApplication) equal(other sourceApplication) bool {
	return a.baseURL == other.baseURL &&
		bytes.Equal(a.email, other.email) && bytes.Equal(a.password, other.password)
}

// sourceCache keeps the last client built per provider across runs, so the
// session it caches outlives the per-run rebuild that lets credential edits apply.
type sourceCache struct {
	entries map[route.Provider]sourceCacheEntry
	// local is the plan service, present only when [planning] is configured. It
	// has no credentials and is never rebuilt, unlike the cached upstream clients.
	local syncservice.Source
	mutex sync.Mutex
}

type sourceCacheEntry struct {
	client      syncservice.Source
	application sourceApplication
}

func newSourceCache() *sourceCache {
	return &sourceCache{entries: make(map[route.Provider]sourceCacheEntry)}
}

// setLocal registers the plan service as the local source. Called once at
// startup, only when [planning] is configured.
func (c *sourceCache) setLocal(local syncservice.Source) {
	c.mutex.Lock()
	defer c.mutex.Unlock()

	c.local = local
}

// get returns the cached client while its base URL and credentials are
// unchanged, and otherwise builds a fresh one in its place.
func (c *sourceCache) get(entry runtimeconfig.Source, email, password []byte) (syncservice.Source, error) {
	application := sourceApplication{baseURL: entry.BaseURL, email: email, password: password}

	c.mutex.Lock()
	defer c.mutex.Unlock()

	if cached, ok := c.entries[entry.Provider]; ok && cached.application.equal(application) {
		return cached.client, nil
	}

	client, err := newSource(entry, email, password)
	if err != nil {
		return nil, err
	}
	c.entries[entry.Provider] = sourceCacheEntry{application: application, client: client}

	return client, nil
}

// sources builds the library clients a run reads, in configured order, reused
// from the cache while unchanged, plus the local plan source when configured.
// A source whose credentials are not entered is not skipped: reading part of
// a library and calling it the whole inventory is what the deletion gate
// exists to prevent. The local source has no credentials and never refuses.
func (c *sourceCache) sources(settings *runtimeconfig.Current) ([]syncservice.Source, error) {
	snapshot := settings.Snapshot()
	configured := snapshot.Values().Sources
	built := make([]syncservice.Source, 0, len(configured)+1)
	for _, source := range configured {
		emailName, passwordName, known := runtimeconfig.SourceSecretNames(source.Provider)
		if !known {
			return nil, fmt.Errorf("unknown source provider %q", source.Provider)
		}
		email := snapshot.Secret(emailName).Bytes()
		password := snapshot.Secret(passwordName).Bytes()
		if len(email) == 0 || len(password) == 0 {
			return nil, fmt.Errorf("%s credentials are not configured yet", source.Provider)
		}
		client, err := c.get(source, email, password)
		if err != nil {
			return nil, err
		}
		built = append(built, client)
	}
	c.mutex.Lock()
	local := c.local
	c.mutex.Unlock()
	if local != nil {
		built = append(built, local)
	}

	return built, nil
}

// sourceFor builds one library's client, reused from the cache while
// unchanged. Unlike sources it never refuses for another library's missing
// credentials; an unconfigured provider returns no client rather than an error.
// The local source, when configured, has no credentials to be missing.
func (c *sourceCache) sourceFor(
	settings *runtimeconfig.Current, provider route.Provider,
) (source syncservice.Source, configured bool, err error) {
	if provider == route.ProviderLocal {
		c.mutex.Lock()
		local := c.local
		c.mutex.Unlock()

		return local, local != nil, nil
	}
	snapshot := settings.Snapshot()
	for _, entry := range snapshot.Values().Sources {
		if entry.Provider != provider {
			continue
		}
		emailName, passwordName, known := runtimeconfig.SourceSecretNames(entry.Provider)
		if !known {
			return nil, false, fmt.Errorf("unknown source provider %q", entry.Provider)
		}
		email := snapshot.Secret(emailName).Bytes()
		password := snapshot.Secret(passwordName).Bytes()
		if len(email) == 0 || len(password) == 0 {
			return nil, false, nil
		}
		client, err := c.get(entry, email, password)
		if err != nil {
			return nil, false, err
		}

		return client, true, nil
	}

	return nil, false, nil
}

func newSource(source runtimeconfig.Source, email, password []byte) (syncservice.Source, error) {
	switch source.Provider {
	case route.ProviderVeloPlanner:
		client, err := veloplanner.New(&veloplanner.Options{BaseURL: source.BaseURL, Email: email, Password: password})
		if err != nil {
			return nil, fmt.Errorf("creating VeloPlanner client: %w", err)
		}

		return client, nil
	case route.ProviderKomoot:
		client, err := komoot.New(&komoot.Options{BaseURL: source.BaseURL, Email: email, Password: password})
		if err != nil {
			return nil, fmt.Errorf("creating Komoot client: %w", err)
		}

		return client, nil
	}

	return nil, fmt.Errorf("unknown source provider %q", source.Provider)
}

// rideModelProvider predicts moving time from the coefficient pair stored in
// the state database, or from the built-in default until a calibration replaces
// it. Nothing here re-reads the row: whatever stores a new pair calls reload.
type rideModelProvider struct {
	store      *sqlite.Store
	predictor  *ridemodel.Predictor
	validation *httpapi.RideModelValidation
	// fingerprintInForce is what a calibration compares its own fit against, so
	// an unchanged pair is not stored and does not drop cached predictions.
	fingerprintInForce string
	status             httpapi.RideModelStatus
	coefficients       ridemodel.Coefficients
	mutex              sync.Mutex
}

// newRideModelProvider reports the built-in pair until reload has read the row,
// so a startup that fails to read it still shows what prediction would use.
func newRideModelProvider(store *sqlite.Store) *rideModelProvider {
	defaults := ridemodel.Default()

	return &rideModelProvider{
		store:              store,
		fingerprintInForce: defaults.Fingerprint,
		coefficients:       defaults,
		status: httpapi.RideModelStatus{
			SecondsPerKM: defaults.SecondsPerKM, SecondsPerAscentM: defaults.SecondsPerAscentM,
		},
	}
}

// reload reads the stored pair and rebuilds the predictor around it. Predictions
// cached against a different pair are dropped as part of the swap.
func (p *rideModelProvider) reload(ctx context.Context) error {
	coefficients, calibrated, err := p.store.RideModelCoefficients(ctx)
	if err != nil {
		return fmt.Errorf("reading ride model coefficients: %w", err)
	}
	if !calibrated {
		coefficients = ridemodel.Default()
	}
	if validateErr := coefficients.Validate(); validateErr != nil {
		return fmt.Errorf("ride model coefficients: %w", validateErr)
	}

	p.mutex.Lock()
	defer p.mutex.Unlock()

	if err := p.store.PruneStageDurationsWithDifferentFingerprint(ctx, coefficients.Fingerprint); err != nil {
		return fmt.Errorf("pruning stale ride model predictions: %w", err)
	}
	p.predictor = ridemodel.NewPredictor(p.store, coefficients)
	p.coefficients = coefficients
	p.validation = nil
	if coefficients.HasValidation() {
		p.validation = &httpapi.RideModelValidation{
			BiasPercent:    coefficients.BiasPercent,
			MAEPercent:     coefficients.MAEPercent,
			P90Percent:     coefficients.P90Percent,
			EvaluatedRides: coefficients.EvaluatedRides,
		}
	}
	p.fingerprintInForce = coefficients.Fingerprint
	p.status = httpapi.RideModelStatus{
		CalibrationCutoff: coefficients.CalibrationCutoff,
		SecondsPerKM:      coefficients.SecondsPerKM,
		SecondsPerAscentM: coefficients.SecondsPerAscentM,
		EvaluatedRides:    coefficients.EvaluatedRides,
		Calibrated:        calibrated,
	}

	return nil
}

// pair is the coefficients in force, for a caller predicting a line the stage
// cache knows nothing about.
func (p *rideModelProvider) pair() ridemodel.Coefficients {
	p.mutex.Lock()
	defer p.mutex.Unlock()

	return p.coefficients
}

func (p *rideModelProvider) current() *ridemodel.Predictor {
	p.mutex.Lock()
	defer p.mutex.Unlock()

	return p.predictor
}

// validationView is what the stage endpoint reports about the model's measured
// accuracy, or nothing when the pair in force carries none.
func (p *rideModelProvider) validationView() *httpapi.RideModelValidation {
	p.mutex.Lock()
	defer p.mutex.Unlock()

	return p.validation
}

// fingerprint identifies the pair predictions are made with, which is how a
// calibration tells a new fit from the one already in force.
func (p *rideModelProvider) fingerprint() string {
	p.mutex.Lock()
	defer p.mutex.Unlock()

	return p.fingerprintInForce
}

// statusView is the coefficient pair the settings page shows.
func (p *rideModelProvider) statusView() httpapi.RideModelStatus {
	p.mutex.Lock()
	defer p.mutex.Unlock()

	return p.status
}

// predictorFor hides the provider behind the one method synchronization needs.
// It predicts with the pair the last reload put in force, never re-reading it.
func predictorFor(provider *rideModelProvider) syncservice.Predictor {
	return predictorFunc(func(ctx context.Context, stages []route.Route) (predicted, failed int, err error) {
		predictor := provider.current()
		if predictor == nil {
			return 0, 0, nil
		}

		return predictor.Predict(ctx, stages)
	})
}

type predictorFunc func(ctx context.Context, stages []route.Route) (predicted, failed int, err error)

func (f predictorFunc) Predict(ctx context.Context, stages []route.Route) (predicted, failed int, err error) {
	return f(ctx, stages)
}

// wahooDeviceProvider adapts the device API client to the sync service's
// vocabulary, which never names the adapter's own route type.
type wahooDeviceProvider struct{ client *wahoodevice.Client }

func (p wahooDeviceProvider) SignIn(ctx context.Context, email, password []byte) (string, error) {
	return p.client.SignIn(ctx, email, password) //nolint:wrapcheck // the adapter names its own failure
}

func (p wahooDeviceProvider) Routes(ctx context.Context, token string) ([]syncservice.DeviceRoute, error) {
	listed, err := p.client.Routes(ctx, token)
	if err != nil {
		return nil, err //nolint:wrapcheck // the adapter names its own failure
	}
	routes := make([]syncservice.DeviceRoute, 0, len(listed))
	for _, one := range listed {
		routes = append(routes, syncservice.DeviceRoute{ID: one.ID, ExternalID: one.ExternalID, ProviderID: one.ProviderID})
	}

	return routes, nil
}

func (p wahooDeviceProvider) SetProviderID(ctx context.Context, token string, routeID int64, value string) error {
	return p.client.SetProviderID(ctx, token, routeID, value) //nolint:wrapcheck // the adapter names its own failure
}

func (p wahooDeviceProvider) IsUnauthorized(err error) bool { return p.client.IsUnauthorized(err) }

// zwiftProvider adapts the Zwift client to activity.ZwiftSource. It is the only
// place that knows both vocabularies, exactly as the Wahoo mapping above is.
type zwiftProvider struct{ client *zwift.Client }

// zwiftWorldOf adapts the Zwift adapter's world table to the HTTP surface,
// which is told a world's bounds and name but never how they are looked up.
func zwiftWorldOf(summary []byte) (httpapi.ZwiftWorld, bool) {
	world, found := zwift.WorldOf(summary)
	if !found {
		return httpapi.ZwiftWorld{}, false
	}

	return httpapi.ZwiftWorld{
		ID: world.ID, Name: world.Name,
		North: world.North, West: world.West, South: world.South, East: world.East,
		ImageQuarterTurns: world.ImageQuarterTurns,
	}, true
}

// virtualRoads adapts the MyWhoosh adapter's road finder to the HTTP surface.
func virtualRoads(roads *mywhoosh.Roads) httpapi.VirtualRoads {
	return func(line [][2]float64) (httpapi.WorldRoads, bool) {
		under, found := roads.Under(line)

		return httpapi.WorldRoads(under), found
	}
}

// SignIn signs in with a rider's own credentials and resolves their player id,
// the handle every listing request addresses them by. The grant lives in the
// reader for the length of one poll and reaches no store.
func (p zwiftProvider) SignIn(ctx context.Context, email, password []byte) (activity.ZwiftReader, error) {
	grant, err := p.client.Session(ctx, email, password)
	if err != nil {
		return nil, fmt.Errorf("signing in to Zwift: %w", err)
	}
	profile, err := p.client.Profile(ctx, grant)
	if err != nil {
		return nil, fmt.Errorf("reading the Zwift profile: %w", err)
	}

	return &zwiftReader{client: p.client, session: grant, playerID: profile.ID, ftpWatts: profile.FTPWatts}, nil
}

// DownloadActivityFIT reads the file a stored Zwift summary names. Where that
// URL sits in the document is this service's own shape, written by the adapter.
func (p zwiftProvider) DownloadActivityFIT(ctx context.Context, summary activity.Summary) ([]byte, error) {
	var stored zwift.Activity
	if err := json.Unmarshal(summary.Raw, &stored); err != nil {
		// The cause names a field, never the file URL, so it may travel.
		return nil, fmt.Errorf("%w: stored Zwift activity summary could not be read as one: %w", activity.ErrNoActivityFile, err)
	}
	fileURL, ok := stored.FITURL()
	if !ok {
		return nil, fmt.Errorf("%w: stored Zwift activity summary does not name a file", activity.ErrNoActivityFile)
	}
	data, err := p.client.DownloadFIT(ctx, fileURL)
	if err != nil {
		return nil, fmt.Errorf("downloading a Zwift activity file: %w", err)
	}

	return data, nil
}

func (p zwiftProvider) IsUnauthorized(err error) bool { return p.client.IsUnauthorized(err) }

func (p zwiftProvider) IsSignInRefused(err error) bool { return p.client.IsGrantRefused(err) }

func (p zwiftProvider) IsUnreadable(err error) bool { return p.client.IsUnreadable(err) }

// zwiftReader lists one signed-in rider's own activities.
type zwiftReader struct {
	client   *zwift.Client
	session  zwift.Session
	playerID int64
	ftpWatts float64
}

// FunctionalThresholdPowerWatts is Zwift's own FTP off the profile SignIn
// already read, false when Zwift sent none or a value that is not positive.
func (r *zwiftReader) FunctionalThresholdPowerWatts() (float64, bool) {
	return r.ftpWatts, r.ftpWatts > 0
}

func (r *zwiftReader) ListActivities(
	ctx context.Context, start, limit int,
) (listings []activity.Listing, held int, err error) {
	activities, err := r.client.Activities(ctx, r.session, r.playerID, start, limit)
	if err != nil {
		return nil, 0, fmt.Errorf("listing Zwift activities: %w", err)
	}

	return zwiftListings(activities), len(activities), nil
}

// ActivityWorkout reads the name Zwift lists a ride under, with its hash and
// completion. found is false when the document named nothing, which is unexpected.
func (r *zwiftReader) ActivityWorkout(ctx context.Context, id int64) (activity.Workout, bool, error) {
	detail, err := r.client.Activity(ctx, r.session, id)
	if err != nil {
		return activity.Workout{}, false, fmt.Errorf("reading a Zwift activity's workout: %w", err)
	}
	if detail.Name == "" {
		return activity.Workout{}, false, nil
	}

	return activity.Workout{
		Name: detail.Name, Hash: detail.WorkoutHash, Completion: detail.PercentageCompleted,
	}, true, nil
}

// zwiftListings narrows Zwift's activities to the rides this service records,
// each carrying the summary its listing entry already held: unlike Wahoo, a
// Zwift listing needs no second request to be storable.
//
// Every ride is stored under Wahoo's own virtual-cycling workout type, which is
// what the weather, route-match and map guards read: a Zwift ride is ridden
// over no ground, exactly as a Wahoo trainer ride is.
func zwiftListings(activities []zwift.Activity) []activity.Listing {
	listings := make([]activity.Listing, 0, len(activities))
	for index := range activities {
		ride := &activities[index]
		if !strings.EqualFold(ride.Sport, zwiftCyclingSport) {
			continue
		}
		raw, err := ride.Summary()
		if err != nil {
			continue
		}
		summary := activity.Summary{
			Raw:            raw,
			DistanceMetres: ride.DistanceMeters,
			MovingSeconds:  float64(ride.MovingTimeMs) / 1000,
			ElapsedSeconds: ride.EndDate.Sub(ride.StartDate).Seconds(),
			AscentMetres:   ride.TotalElevation,
		}
		listings = append(listings, activity.Listing{
			ID:         ride.ID,
			TypeID:     wahoo.WorkoutTypeBikingIndoorVirtual,
			LocationID: 0,
			Starts:     ride.StartDate,
			Summary:    &summary,
			Provider:   activity.ProviderZwift,
		})
	}

	return listings
}

// zwiftCyclingSport is the sport Zwift names a ride; a run on the treadmill is
// listed by the same account and is not one this service records.
const zwiftCyclingSport = "CYCLING"

// myWhooshProvider adapts the MyWhoosh client to activity.MyWhooshSource.
type myWhooshProvider struct{ client *mywhoosh.Client }

func (p myWhooshProvider) NewDeviceID() string { return mywhoosh.NewDeviceID() }

func (p myWhooshProvider) SignIn(
	ctx context.Context, deviceID string, email, password []byte,
) (rider.MyWhooshSession, error) {
	grant, err := p.client.SignIn(ctx, deviceID, email, password)
	if err != nil {
		return rider.MyWhooshSession{}, fmt.Errorf("signing in to MyWhoosh: %w", err)
	}

	return rider.MyWhooshSession(grant), nil
}

func (p myWhooshProvider) Refresh(
	ctx context.Context, grant rider.MyWhooshSession,
) (rider.MyWhooshSession, error) {
	refreshed, err := p.client.Refresh(ctx, mywhoosh.Session(grant))
	if err != nil {
		return rider.MyWhooshSession{}, fmt.Errorf("refreshing the MyWhoosh session: %w", err)
	}

	return rider.MyWhooshSession(refreshed), nil
}

func (p myWhooshProvider) ListActivities(
	ctx context.Context, grant rider.MyWhooshSession, page, limit int,
) (activity.MyWhooshPage, error) {
	listed, err := p.client.Activities(ctx, mywhoosh.Session(grant), page, limit)
	if err != nil {
		return activity.MyWhooshPage{}, fmt.Errorf("listing MyWhoosh activities: %w", err)
	}

	return activity.MyWhooshPage{Rides: myWhooshRides(listed.Activities), Last: listed.Last}, nil
}

// DownloadActivityFIT reads the file a stored MyWhoosh summary names.
func (p myWhooshProvider) DownloadActivityFIT(
	ctx context.Context, grant rider.MyWhooshSession, summary activity.Summary,
) ([]byte, error) {
	fileID, found := mywhoosh.FileIDOf(summary.Raw)
	if !found {
		return nil, fmt.Errorf("%w: stored MyWhoosh summary does not name a file", activity.ErrNoActivityFile)
	}
	data, err := p.client.DownloadFIT(ctx, mywhoosh.Session(grant), fileID)
	if err != nil {
		return nil, fmt.Errorf("downloading a MyWhoosh activity file: %w", err)
	}

	return data, nil
}

func (p myWhooshProvider) ProblemOf(err error) activity.MyWhooshProblem {
	switch {
	case errors.Is(err, mywhoosh.ErrUnauthorized):
		return activity.MyWhooshUnauthorized
	case errors.Is(err, mywhoosh.ErrSessionBusy):
		return activity.MyWhooshBusy
	case errors.Is(err, mywhoosh.ErrDeviceApproval):
		return activity.MyWhooshUnapproved
	case errors.Is(err, mywhoosh.ErrActivityRefused):
		return activity.MyWhooshUnreadable
	case errors.Is(err, mywhoosh.ErrUnexpected):
		return activity.MyWhooshChanged
	default:
		return activity.MyWhooshUnreachable
	}
}

// myWhooshRides narrows MyWhoosh's activities to the rides this service
// records, under the same virtual-cycling workout type a Zwift ride is stored as.
func myWhooshRides(activities []mywhoosh.Activity) []activity.MyWhooshRide {
	rides := make([]activity.MyWhooshRide, 0, len(activities))
	for index := range activities {
		ride := &activities[index]
		if !ride.IsRide() {
			continue
		}
		raw, err := ride.Summary()
		if err != nil {
			continue
		}
		rides = append(rides, activity.MyWhooshRide{
			HasFile: ride.FileID != "",
			Listing: activity.Listing{
				ID:       ride.ID(),
				TypeID:   wahoo.WorkoutTypeBikingIndoorVirtual,
				Starts:   ride.StartedAt,
				Provider: activity.ProviderMyWhoosh,
				// MyWhoosh lists one duration, so moving and elapsed time agree.
				Summary: &activity.Summary{
					Raw:            raw,
					DistanceMetres: ride.DistanceMetres,
					MovingSeconds:  ride.RideSeconds,
					ElapsedSeconds: ride.RideSeconds,
					AscentMetres:   ride.AscentMetres,
				},
			},
		})
	}

	return rides
}

// claudeAsker adapts the shared claude client to activity.Asker: it asks for
// the ride analysis' schema and maps failures onto the activity vocabulary.
type claudeAsker struct{ client *claude.Client }

func (a claudeAsker) Ask(ctx context.Context, prompt string) (text, model string, err error) {
	answer, err := a.client.Ask(ctx, &claude.Request{
		Prompt: prompt, Effort: claude.EffortMedium, Schema: activity.AnalysisSchema(),
	})
	if err != nil {
		// A refused request needs someone to act, and its status says on what.
		var failure *claude.Error
		if errors.As(err, &failure) && failure.Status != 0 {
			slog.Warn("claude refused the request", "feature", "ride analysis",
				"category", string(failure.Category), "status", failure.Status)
		} else if ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded) {
			slog.Warn("claude did not answer in time", "feature", "ride analysis")
		}

		return "", "", err //nolint:wrapcheck // FailureOf reads the adapter's own error type.
	}
	slog.Info("claude answered", "feature", "ride analysis",
		"input_tokens", answer.InputTokens, "output_tokens", answer.OutputTokens)

	return answer.Text, answer.Model, nil
}

func (claudeAsker) FailureOf(err error) activity.Failure {
	var failure *claude.Error
	if !errors.As(err, &failure) {
		return activity.FailureExecutable
	}
	switch failure.Category {
	case claude.CategoryKey:
		return activity.FailureToken
	case claude.CategoryLimit:
		return activity.FailureAllowance
	case claude.CategoryUnusable:
		return activity.FailureUnusable
	case claude.CategoryUnavailable:
	}

	return activity.FailureExecutable
}
