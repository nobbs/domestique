package main

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nobbs/domestique/internal/activity"
	"github.com/nobbs/domestique/internal/claude"
	"github.com/nobbs/domestique/internal/config"
	"github.com/nobbs/domestique/internal/httpapi"
	"github.com/nobbs/domestique/internal/openmeteo"
	"github.com/nobbs/domestique/internal/osmindex"
	"github.com/nobbs/domestique/internal/ridemodel"
	"github.com/nobbs/domestique/internal/route"
	"github.com/nobbs/domestique/internal/runtimeconfig"
	"github.com/nobbs/domestique/internal/sqlite"
	"github.com/nobbs/domestique/internal/sqlite/sqlitetest"
	"github.com/nobbs/domestique/internal/wahoo"
)

// A run reads the libraries that are configured now, with the credentials that
// are stored now, so adding a library is an edit rather than a restart.
func TestSourcesFollowTheConfiguredLibraries(t *testing.T) {
	t.Parallel()

	current := testSettings(t, testStore(t, t.TempDir()))
	cache := newSourceCache()
	built, err := cache.sources(current)
	require.NoError(t, err, "sources() with nothing configured")
	assert.Empty(t, built, "a client was built for a library that has not been configured")

	values := current.Values()
	values.Sources = []runtimeconfig.Source{
		{Provider: route.ProviderVeloPlanner, BaseURL: "https://veloplanner.example.test"},
		{Provider: route.ProviderKomoot, BaseURL: "https://komoot.example.test"},
	}
	storeSettings(t, current, values)

	// Reading part of a library and calling it the whole inventory is what the
	// deletion gate exists to prevent, so a source missing its credentials
	// fails the lot rather than quietly dropping itself.
	_, err = cache.sources(current)
	require.Error(t, err, "sources() with no credentials stored")

	require.NoError(t, current.SetSecrets(t.Context(), map[runtimeconfig.SecretName]runtimeconfig.Secret{
		runtimeconfig.SecretVeloPlannerEmail:    runtimeconfig.NewSecret([]byte("rider@example.test")),
		runtimeconfig.SecretVeloPlannerPassword: runtimeconfig.NewSecret([]byte("secret")),
		runtimeconfig.SecretKomootEmail:         runtimeconfig.NewSecret([]byte("rider@example.test")),
		runtimeconfig.SecretKomootPassword:      runtimeconfig.NewSecret([]byte("secret")),
	}), "SetSecrets()")

	built, err = cache.sources(current)
	require.NoError(t, err, "sources()")
	require.Len(t, built, 2, "sources()")
	assert.Equal(t, route.ProviderVeloPlanner, built[0].Provider(), "first source")
	assert.Equal(t, route.ProviderKomoot, built[1].Provider(), "second source")
}

func TestSourceForBuildsOneLibraryWhateverTheOthersAreMissing(t *testing.T) {
	t.Parallel()

	current := testSettings(t, testStore(t, t.TempDir()))
	values := current.Values()
	values.Sources = []runtimeconfig.Source{
		{Provider: route.ProviderVeloPlanner, BaseURL: "https://veloplanner.example.test"},
		{Provider: route.ProviderKomoot, BaseURL: "https://komoot.example.test"},
	}
	storeSettings(t, current, values)
	require.NoError(t, current.SetSecrets(t.Context(), map[runtimeconfig.SecretName]runtimeconfig.Secret{
		runtimeconfig.SecretKomootEmail:    runtimeconfig.NewSecret([]byte("rider@example.test")),
		runtimeconfig.SecretKomootPassword: runtimeconfig.NewSecret([]byte("secret")),
	}), "SetSecrets()")

	cache := newSourceCache()
	_, err := cache.sources(current)
	require.Error(t, err, "sources() with one library missing its credentials")

	built, configured, err := cache.sourceFor(current, route.ProviderKomoot)
	require.NoError(t, err, "sourceFor(komoot)")
	require.True(t, configured, "a configured library reported itself unconfigured")
	require.NotNil(t, built, "no client was built for a configured library")
	assert.Equal(t, route.ProviderKomoot, built.Provider(), "the library that was built")

	half, configured, err := cache.sourceFor(current, route.ProviderVeloPlanner)
	require.NoError(t, err, "sourceFor() with the credentials not entered")
	assert.False(t, configured, "a library without credentials reported itself configured")
	assert.Nil(t, half, "a client was built without credentials")
}

// The composition root rebuilds its source list on every run so a credential
// edit takes effect; the cache is what keeps that from discarding the session
// a client caches between calls to Inventory.
func TestSourceCacheRebuildsOnlyWhenALibrarysOwnCredentialsChange(t *testing.T) {
	t.Parallel()

	current := testSettings(t, testStore(t, t.TempDir()))
	values := current.Values()
	values.Sources = []runtimeconfig.Source{
		{Provider: route.ProviderKomoot, BaseURL: "https://komoot.example.test"},
	}
	storeSettings(t, current, values)
	require.NoError(t, current.SetSecrets(t.Context(), map[runtimeconfig.SecretName]runtimeconfig.Secret{
		runtimeconfig.SecretKomootEmail:    runtimeconfig.NewSecret([]byte("rider@example.test")),
		runtimeconfig.SecretKomootPassword: runtimeconfig.NewSecret([]byte("secret")),
	}), "SetSecrets()")

	cache := newSourceCache()
	first, configured, err := cache.sourceFor(current, route.ProviderKomoot)
	require.NoError(t, err, "sourceFor()")
	require.True(t, configured)

	again, configured, err := cache.sourceFor(current, route.ProviderKomoot)
	require.NoError(t, err, "sourceFor()")
	require.True(t, configured)
	assert.Same(t, first, again, "the client was rebuilt with unchanged credentials")

	require.NoError(t, current.SetSecrets(t.Context(), map[runtimeconfig.SecretName]runtimeconfig.Secret{
		runtimeconfig.SecretKomootPassword: runtimeconfig.NewSecret([]byte("a-rotated-password")),
	}), "SetSecrets()")

	rebuilt, configured, err := cache.sourceFor(current, route.ProviderKomoot)
	require.NoError(t, err, "sourceFor()")
	require.True(t, configured)
	assert.NotSame(t, first, rebuilt, "a changed password was still served by the old client")
}

// The local source has no credentials and never refuses: setLocal alone makes
// it appear, both in the full listing and by itself.
func TestSourceCacheOffersTheLocalSourceOnceSet(t *testing.T) {
	t.Parallel()

	current := testSettings(t, testStore(t, t.TempDir()))
	cache := newSourceCache()

	_, configured, err := cache.sourceFor(current, route.ProviderLocal)
	require.NoError(t, err, "sourceFor(local) before setLocal")
	assert.False(t, configured, "the local source reported itself configured before setLocal")

	local := &fakeLocalSource{}
	cache.setLocal(local)

	built, err := cache.sources(current)
	require.NoError(t, err, "sources()")
	require.Len(t, built, 1, "sources()")
	assert.Same(t, local, built[0], "sources() did not include the local source")

	source, configured, err := cache.sourceFor(current, route.ProviderLocal)
	require.NoError(t, err, "sourceFor(local)")
	assert.True(t, configured, "sourceFor(local) after setLocal")
	assert.Same(t, local, source, "sourceFor(local)")
}

type fakeLocalSource struct{}

func (fakeLocalSource) Provider() route.Provider { return route.ProviderLocal }

func (fakeLocalSource) Inventory(context.Context) ([]route.Route, error) { return nil, nil }

// Until the Wahoo application is entered there is nothing to reconcile against,
// so a run is told it has no targets instead of failing against an application
// that does not exist.
func TestWahooProviderOffersNoTargetsUntilItsApplicationIsConfigured(t *testing.T) {
	t.Parallel()

	store := testStore(t, t.TempDir())
	current := testSettings(t, store)
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider"), "EnsureTargetOwner()")

	provider := newWahooProvider(current, store, "https://domestique.example.test")
	assert.Empty(t, provider.targetIDs(), "a target was offered before the Wahoo application was configured")
	_, err := provider.current()
	require.ErrorIs(t, err, errNotConfigured, "current()")

	configureWahoo(t, current)

	assert.Equal(t, []string{"rider"}, provider.targetIDs(), "targetIDs()")
	client, err := provider.current()
	require.NoError(t, err, "current()")
	assert.NotNil(t, client, "no client was built from a configured application")
}

// The client carries the request budget observed from Wahoo's own responses, so
// it survives every use that did not change the settings it was built from.
func TestWahooProviderRebuildsOnlyWhenItsSettingsChange(t *testing.T) {
	t.Parallel()

	store := testStore(t, t.TempDir())
	current := testSettings(t, store)
	configureWahoo(t, current)
	provider := newWahooProvider(current, store, "https://domestique.example.test")

	first, err := provider.current()
	require.NoError(t, err, "current()")
	again, err := provider.current()
	require.NoError(t, err, "current()")
	assert.Same(t, first, again, "the client was rebuilt without a settings change")

	// An edit anywhere else on the settings page is not a reason to throw the
	// observed budget away.
	values := current.Values()
	values.Surface.Regions = []string{"europe/germany"}
	storeSettings(t, current, values)

	kept, err := provider.current()
	require.NoError(t, err, "current()")
	assert.Same(t, first, kept, "an unrelated settings edit discarded the client")

	values.Wahoo.ClientID = "another-application"
	storeSettings(t, current, values)

	rebuilt, err := provider.current()
	require.NoError(t, err, "current()")
	assert.NotSame(t, first, rebuilt, "an edited application was still served by the old client")

	require.NoError(t, current.SetSecrets(t.Context(), map[runtimeconfig.SecretName]runtimeconfig.Secret{
		runtimeconfig.SecretWahooClientSecret: runtimeconfig.NewSecret([]byte("a-rotated-secret")),
	}), "SetSecrets()")

	rotated, err := provider.current()
	require.NoError(t, err, "current()")
	assert.NotSame(t, rebuilt, rotated, "a rotated client secret was still served by the old client")
}

func configureWahoo(t *testing.T, current *runtimeconfig.Current) {
	t.Helper()

	values := current.Values()
	values.Wahoo.APIBaseURL = "https://api.wahoo.example.test"
	values.Wahoo.OAuthBaseURL = "https://oauth.wahoo.example.test"
	values.Wahoo.ClientID = "an-application"
	storeSettings(t, current, values)
	require.NoError(t, current.SetSecrets(t.Context(), map[runtimeconfig.SecretName]runtimeconfig.Secret{
		runtimeconfig.SecretWahooClientSecret: runtimeconfig.NewSecret([]byte("a-client-secret")),
	}), "SetSecrets()")
}

// A library client is only ever built from settings that describe one: a
// provider nothing reads, and an origin no client would accept, are refused
// here rather than by the first run that tried to read from them.
func TestNoSourceIsBuiltFromSettingsNoClientAccepts(t *testing.T) {
	t.Parallel()

	email, password := []byte("rider@example.test"), []byte("secret")
	_, err := newSource(runtimeconfig.Source{Provider: "nowhere", BaseURL: "https://example.test"}, email, password)
	require.Error(t, err, "newSource() for a provider nothing reads")

	for _, provider := range []route.Provider{route.ProviderVeloPlanner, route.ProviderKomoot} {
		_, err := newSource(runtimeconfig.Source{Provider: provider, BaseURL: "http://example.test"}, email, password)
		require.Error(t, err, string(provider))
	}
}

// Nothing this provider hands out is answered by the provider itself, so every
// call an unconfigured service makes reports that rather than failing against
// an application that does not exist.
func TestWahooProviderRefusesEveryCallUntilItsApplicationIsConfigured(t *testing.T) {
	t.Parallel()

	store := testStore(t, t.TempDir())
	provider := newWahooProvider(testSettings(t, store), store, "https://domestique.example.test")
	calls := map[string]func() error{
		"AuthorizationURL":          func() error { _, err := provider.AuthorizationURL("state"); return err },
		"ExchangeAuthorizationCode": func() error { _, _, err := provider.ExchangeAuthorizationCode(t.Context(), "code"); return err },
		"AuthenticatedUser":         func() error { _, err := provider.AuthenticatedUser(t.Context(), "token"); return err },
		"Deauthorize":               func() error { return provider.Deauthorize(t.Context(), "token") },
		"RefreshAccessToken":        func() error { _, _, err := provider.RefreshAccessToken(t.Context(), "token"); return err },
		"ListOwnedRoutes":           func() error { _, err := provider.ListOwnedRoutes(t.Context(), "token"); return err },
		"DeleteOwnedRoutes":         func() error { _, err := provider.DeleteOwnedRoutes(t.Context(), "token"); return err },
		"CreateRoute":               func() error { _, err := provider.CreateRoute(t.Context(), "token", nil, nil); return err },
		"UpdateRoute":               func() error { _, err := provider.UpdateRoute(t.Context(), 1, "token", nil, nil); return err },
		"DeleteRoute":               func() error { return provider.DeleteRoute(t.Context(), 1, "token") },
		"ListActivities":            func() error { _, _, err := provider.ListActivities(t.Context(), "token"); return err },
		"ActivityListingHead":       func() error { _, _, err := provider.ActivityListingHead(t.Context(), "token"); return err },
		"ActivitySummary":           func() error { _, err := provider.ActivitySummary(t.Context(), "token", 42); return err },
		"Activity":                  func() error { _, err := provider.Activity(t.Context(), "token", 42); return err },
	}
	for name, call := range calls {
		require.ErrorIs(t, call(), errNotConfigured, name)
	}

	_, _, _, ok := provider.RateLimit()
	assert.False(t, ok, "a request budget was reported for an application that does not exist")
	assert.True(t, provider.IsUnauthorized(wahoo.ErrUnauthorized), "IsUnauthorized()")
	assert.True(t, provider.IsUnreadable(wahoo.ErrWorkoutUnreadable), "IsUnreadable()")
	assert.False(t, provider.IsUnreadable(wahoo.ErrUnauthorized), "IsUnreadable() took a rejected grant for a dead workout")
	assert.True(t, provider.IsRejected(wahoo.ErrRequestRejected), "IsRejected()")
	assert.False(t, provider.IsRejected(wahoo.ErrWorkoutUnreadable), "IsRejected() took one dead workout for a refused request")
}

func TestWeatherCoordinatesPairsParallelSlices(t *testing.T) {
	t.Parallel()

	at := weatherCoordinates([]float64{50.11, 50.25}, []float64{8.68, 8.51})
	assert.Equal(t, []openmeteo.Coordinate{
		{Latitude: 50.11, Longitude: 8.68},
		{Latitude: 50.25, Longitude: 8.51},
	}, at)
}

func TestWeatherSeriesOfConvertsEveryField(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 8, 24, 6, 0, 0, 0, time.UTC)
	series := weatherSeriesOf([]openmeteo.Series{
		{
			Time:                            []time.Time{now},
			TemperatureCelsius:              []float64{18.4},
			ApparentTemperatureCelsius:      []float64{17.1},
			PrecipitationMillimetres:        []float64{0.2},
			PrecipitationProbabilityPercent: []float64{10},
			WindSpeedKMH:                    []float64{12.3},
			WindDirectionDegrees:            []float64{240},
			WeatherCode:                     []int{1},
			CloudCoverPercent:               []float64{62},
		},
	})
	require.Len(t, series, 1)
	assert.Equal(t, httpapi.WeatherSeries{
		Time:                            []time.Time{now},
		TemperatureCelsius:              []float64{18.4},
		ApparentTemperatureCelsius:      []float64{17.1},
		PrecipitationMillimetres:        []float64{0.2},
		PrecipitationProbabilityPercent: []float64{10},
		WindSpeedKMH:                    []float64{12.3},
		WindDirectionDegrees:            []float64{240},
		WeatherCode:                     []int{1},
		CloudCoverPercent:               []float64{62},
	}, series[0])
}

// The adapter is what the deriver actually calls: it must hand the coordinates
// to the client, carry the step back, and pass a provider failure through
// rather than reporting an empty answer.
func TestRideWeatherAdapterAsksTheClientAndCarriesTheStep(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		assert.Equal(t, "50.11,49.2", request.URL.Query().Get("latitude"), "both coordinates, in order")
		writer.Header().Set("Content-Type", "application/json")
		_, writeErr := writer.Write([]byte(`[
			{"minutely_15":{"time":["2026-08-24T08:15"],
				"temperature_2m":[18.4],"apparent_temperature":[17.1],"precipitation":[0],
				"precipitation_probability":[10],"wind_speed_10m":[12.3],
				"wind_direction_10m":[240],"weather_code":[1],"cloud_cover":[50]}},
			{"minutely_15":{"time":["2026-08-24T08:15"],
				"temperature_2m":[17.0],"apparent_temperature":[16.0],"precipitation":[0],
				"precipitation_probability":[5],"wind_speed_10m":[10.0],
				"wind_direction_10m":[200],"weather_code":[0],"cloud_cover":[20]}}
		]`))
		assert.NoError(t, writeErr, "writing the response")
	}))
	defer server.Close()

	now := time.Date(2026, 8, 24, 12, 0, 0, 0, time.UTC)
	provider, err := openmeteo.New(&openmeteo.Options{
		BaseURL: server.URL, ArchiveBaseURL: server.URL, Timeout: time.Second,
		Transport: server.Client().Transport, Now: func() time.Time { return now },
	})
	require.NoError(t, err, "New()")
	adapter := rideWeatherAdapter(provider)

	from := now.Add(-2 * time.Hour)
	series, err := adapter.History(t.Context(), []float64{50.11, 49.2}, []float64{8.68, 8.6}, from, now)
	require.NoError(t, err)
	require.Len(t, series, 2)
	assert.Equal(t, []float64{18.4}, series[0].TemperatureCelsius)
	assert.Equal(t, 15*time.Minute, series[0].Step, "the step the provider answered at")

	assert.Equal(t, 15*time.Minute, adapter.StepFor(from), "a recent ride, by the quarter hour")
	assert.Equal(t, time.Hour, adapter.StepFor(now.AddDate(0, 0, -30)), "an old one, by the hour")
}

// A provider failure is the deriver's cue to try again rather than to record an
// answer, so it must not arrive as an empty set of series.
func TestRideWeatherAdapterPassesAProviderFailureThrough(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusBadGateway)
	}))
	defer server.Close()

	provider, err := openmeteo.New(&openmeteo.Options{
		BaseURL: server.URL, ArchiveBaseURL: server.URL, Timeout: time.Second,
		Transport: server.Client().Transport,
	})
	require.NoError(t, err, "New()")

	_, err = rideWeatherAdapter(provider).History(
		t.Context(), []float64{50.11}, []float64{8.68}, time.Now().Add(-time.Hour), time.Now())
	require.Error(t, err)
}

// The activity package has its own shape for the same eight series, because
// neither package imports the other.
func TestRideWeatherSeriesOfConvertsEveryField(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 8, 24, 6, 0, 0, 0, time.UTC)
	series := rideWeatherSeriesOf([]openmeteo.Series{
		{
			Time:                            []time.Time{now},
			TemperatureCelsius:              []float64{18.4},
			ApparentTemperatureCelsius:      []float64{17.1},
			PrecipitationMillimetres:        []float64{0.2},
			PrecipitationProbabilityPercent: []float64{10},
			WindSpeedKMH:                    []float64{12.3},
			WindDirectionDegrees:            []float64{240},
			WeatherCode:                     []int{1},
			CloudCoverPercent:               []float64{62},
		},
	})
	require.Len(t, series, 1)
	assert.Equal(t, activity.WeatherSeries{
		Time:                            []time.Time{now},
		TemperatureCelsius:              []float64{18.4},
		ApparentTemperatureCelsius:      []float64{17.1},
		PrecipitationMillimetres:        []float64{0.2},
		PrecipitationProbabilityPercent: []float64{10},
		WindSpeedKMH:                    []float64{12.3},
		WindDirectionDegrees:            []float64{240},
		WeatherCode:                     []int{1},
		CloudCoverPercent:               []float64{62},
	}, series[0])
}

// The reanalysis carries no probability of precipitation, and an absent series
// must stay absent across the boundary rather than becoming a column of zeroes.
func TestRideWeatherSeriesOfKeepsAnAbsentProbabilityAbsent(t *testing.T) {
	t.Parallel()

	series := rideWeatherSeriesOf([]openmeteo.Series{{
		Time:               []time.Time{time.Date(2026, 8, 24, 6, 0, 0, 0, time.UTC)},
		TemperatureCelsius: []float64{18.4},
	}})
	require.Len(t, series, 1)
	assert.Empty(t, series[0].PrecipitationProbabilityPercent)
}

func TestServeWaitsForTheCancelledTaskLayerBeforeReturning(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	tasks := &blockingTasks{
		started:   make(chan struct{}),
		cancelled: make(chan struct{}),
		release:   make(chan struct{}),
	}
	server := newTestServer()
	readinessServer := newTestServer()
	result := make(chan error, 1)
	go func() {
		result <- serve(ctx, cancel, server, readinessServer, tasks, func(context.Context) {})
	}()

	<-tasks.started
	cancel()
	<-tasks.cancelled

	select {
	case err := <-result:
		t.Fatalf("serve returned before the task layer finished: %v", err)
	case <-time.After(50 * time.Millisecond):
	}

	close(tasks.release)
	require.NoError(t, <-result)
}

func TestServeStopsBothListeners(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	tasks := &blockingTasks{
		started:   make(chan struct{}),
		cancelled: make(chan struct{}),
		release:   make(chan struct{}),
	}
	server, readinessServer := newTestServer(), newTestServer()
	result := make(chan error, 1)
	go func() {
		result <- serve(ctx, cancel, server, readinessServer, tasks, func(context.Context) {})
	}()

	<-tasks.started
	cancel()
	<-tasks.cancelled
	close(tasks.release)
	require.NoError(t, <-result)

	for name, server := range map[string]*http.Server{"served": server, "readiness": readinessServer} {
		assert.ErrorIsf(t, server.ListenAndServe(), http.ErrServerClosed, "the %s listener is still open", name)
	}
}

// A readiness listener that cannot bind stops the process, and the error it
// stops with is the bind failure itself. Shutdown contributes nothing here: it
// returns a listener-close error or the context's, never ErrServerClosed, so
// there is no second error to join onto the real one.
func TestServeStopsWhenTheReadinessListenerCannotBind(t *testing.T) {
	t.Parallel()

	var listenConfig net.ListenConfig
	occupied, err := listenConfig.Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err, "reserving a port")
	t.Cleanup(func() {
		if closeErr := occupied.Close(); closeErr != nil {
			t.Logf("closing the reserved port: %v", closeErr)
		}
	})

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	tasks := &blockingTasks{
		started:   make(chan struct{}),
		cancelled: make(chan struct{}),
		release:   make(chan struct{}),
	}
	readinessServer := newTestServer()
	readinessServer.Addr = occupied.Addr().String()
	result := make(chan error, 1)
	go func() {
		result <- serve(ctx, cancel, newTestServer(), readinessServer, tasks, func(context.Context) {})
	}()

	<-tasks.started
	<-tasks.cancelled
	close(tasks.release)

	err = <-result
	require.Error(t, err, "serve returned no error for a readiness listener that cannot bind")
	require.ErrorContains(t, err, "serving HTTP")
	require.ErrorContains(t, err, "address already in use")
	assert.NotErrorIs(t, err, http.ErrServerClosed, "ErrServerClosed is not a failure")
}

func newTestServer() *http.Server {
	return &http.Server{
		Addr:              "127.0.0.1:0",
		Handler:           http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}),
		ReadHeaderTimeout: time.Second,
	}
}

type blockingTasks struct {
	started   chan struct{}
	cancelled chan struct{}
	release   chan struct{}
}

func (b *blockingTasks) Run(ctx context.Context) {
	close(b.started)
	<-ctx.Done()
	close(b.cancelled)
	<-b.release
}

func (*blockingTasks) Wait() {}

// A restart has to serve classifications immediately rather than going blind
// until the next rebuild. These are the states a host can restart into: never
// built, and a state database remembering a build whose file is gone. Neither is
// an error, and both end with a schedule.
func TestStartSurfaceIndexOnAHostThatHasNeverBuilt(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	store := testStore(t, directory)

	current, definition, err := startSurfaceIndex(t.Context(), stateSettings(directory), surfaceSettings(t, store), store, allEnabled)
	require.NoError(t, err, "startSurfaceIndex()")
	t.Cleanup(func() { assert.NoError(t, current.Close(), "Close()") })

	assert.NotNil(t, definition.Schedule, "no rebuild was scheduled")
	assert.Empty(t, current.Generation(), "an index was served by a host that has never built")
}

// An index from before a builder change is served while its replacement, due at
// once rather than a rebuild interval away, is built.
func TestStartSurfaceIndexRebuildsAnOutdatedIndexSoon(t *testing.T) {
	t.Parallel()

	const generation = "abcdef012345"
	directory := t.TempDir()
	store := testStore(t, directory)
	writeIndex(t, directory, generation, "1")
	require.NoError(t, store.RecordSurfaceIndexBuild(t.Context(), time.Now().UTC(), generation))

	current, definition, err := startSurfaceIndex(t.Context(), stateSettings(directory), surfaceSettings(t, store), store, allEnabled)
	require.NoError(t, err, "startSurfaceIndex()")
	t.Cleanup(func() { assert.NoError(t, current.Close(), "Close()") })

	assert.Equal(t, generation, current.Generation(), "the old index is not served")
	assert.Equal(t, osmindex.InitialBuildDelay, definition.InitialDelay(), "InitialDelay()")
}

// A restart forgets a rebuild that waited and cuts short one under way.
func TestStartSurfaceIndexSoonRebuildsAnIndexOfOtherRegions(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		saved []string
		soon  bool
	}{
		"the regions it was built from": {saved: []string{"europe/germany"}},
		"other regions":                 {saved: []string{"europe/germany/hessen"}, soon: true},
		"no regions":                    {},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			const generation = "abcdef012345"
			directory := t.TempDir()
			store := testStore(t, directory)
			writeIndex(t, directory, generation, "2")
			require.NoError(t, store.RecordSurfaceIndexBuild(t.Context(), time.Now().UTC(), generation))
			settings := surfaceSettings(t, store)
			values := settings.Values()
			values.Surface.Regions = test.saved
			storeSettings(t, settings, values)

			current, definition, err := startSurfaceIndex(t.Context(), stateSettings(directory), settings, store, allEnabled)
			require.NoError(t, err, "startSurfaceIndex()")
			t.Cleanup(func() { assert.NoError(t, current.Close(), "Close()") })

			assert.Equal(t, generation, current.Generation(), "the index is not served")
			assert.Equal(t, test.soon, definition.InitialDelay() == osmindex.InitialBuildDelay, "due soon")
		})
	}
}

// writeIndex writes an empty index of Germany, as the named builder left it.
func writeIndex(t *testing.T, directory, generation, builder string) {
	t.Helper()
	database, err := sql.Open("sqlite", osmindex.IndexPath(directory, generation))
	require.NoError(t, err)
	for _, statement := range []string{
		`CREATE TABLE cell (x INTEGER NOT NULL, y INTEGER NOT NULL, ways BLOB NOT NULL, PRIMARY KEY (x, y)) WITHOUT ROWID`,
		`CREATE TABLE name (id INTEGER PRIMARY KEY, text TEXT NOT NULL)`,
		`CREATE TABLE way_name (way INTEGER PRIMARY KEY, name INTEGER NOT NULL)`,
		`CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL)`,
		`INSERT INTO meta (key, value) VALUES ('generation', '` + generation + `'), ('regions', 'europe/germany'),
			('built_at', '2026-12-31T13:42:55Z'), ('cell_degrees', '0.01'), ('coordinate_scale', '1e+06'),
			('builder_version', '` + builder + `')`,
	} {
		_, err = database.ExecContext(t.Context(), statement)
		require.NoError(t, err, "writing the index")
	}
	require.NoError(t, database.Close())
}

func TestStartSurfaceIndexWhenTheRememberedIndexIsGone(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	store := testStore(t, directory)
	require.NoError(t, store.RecordSurfaceIndexBuild(t.Context(), time.Now().UTC(), "abcdef012345"))

	current, definition, err := startSurfaceIndex(t.Context(), stateSettings(directory), surfaceSettings(t, store), store, allEnabled)
	require.NoError(t, err, "a remembered index that is no longer on disk is not an error")
	t.Cleanup(func() { assert.NoError(t, current.Close(), "Close()") })

	assert.NotNil(t, definition.Schedule, "no rebuild was scheduled")
	assert.Empty(t, current.Generation(), "a generation was served from a file that does not exist")
}

func stateSettings(directory string) *config.Settings {
	return &config.Settings{State: config.State{DatabasePath: filepath.Join(directory, "state.db")}}
}

// surfaceSettings publishes a live snapshot naming one region, which is the
// state a host that builds an index restarts into. An interval the scheduler
// could not keep is not among the states reachable here: it is refused where the
// settings are written and again where they are read back.
func surfaceSettings(t *testing.T, store *sqlite.Store) *runtimeconfig.Current {
	t.Helper()
	current := testSettings(t, store)

	values := current.Values()
	values.Surface.Regions = []string{"europe/germany"}
	storeSettings(t, current, values)

	return current
}

// testSettings publishes what a service that has never been configured starts
// with. storeSettings replaces the settings whole, which is what a test holding
// a complete set of values wants; the service replaces one section at a time.
//
//nolint:gocritic // value param: mirrors Update's own copy-in.
func storeSettings(t *testing.T, current *runtimeconfig.Current, values runtimeconfig.Values) {
	t.Helper()
	require.NoError(t, current.Update(t.Context(), func(runtimeconfig.Values) runtimeconfig.Values {
		return values
	}), "Update()")
}

func testSettings(t *testing.T, store *sqlite.Store) *runtimeconfig.Current {
	t.Helper()
	current, err := runtimeconfig.Load(t.Context(), store)
	require.NoError(t, err, "runtimeconfig.Load()")

	return current
}

func testStore(t *testing.T, directory string) *sqlite.Store {
	t.Helper()

	return sqlitetest.Open(t, directory)
}

// A service nobody has calibrated still predicts: the built-in pair is what
// makes a first deploy show a moving time at all.
func TestRideModelFallsBackToTheBuiltInPair(t *testing.T) {
	t.Parallel()

	store := testStore(t, t.TempDir())
	provider := newRideModelProvider(store)

	require.NoError(t, provider.reload(t.Context()), "reload()")
	assert.NotNil(t, provider.current(), "no predictor was built from the built-in pair")
	assert.Nil(t, provider.validationView(), "the built-in pair has never been measured")
	status := provider.statusView()
	assert.False(t, status.Calibrated, "nothing has calibrated this service")
	assert.InDelta(t, ridemodel.Default().SecondsPerKM, status.SecondsPerKM, 0, "seconds per km")
}

// A stored pair that carries the optional benchmark fields makes its measured
// unseen-route error available to the HTTP layer.
func TestRideModelSurfacesAStoredPairAndItsValidation(t *testing.T) {
	t.Parallel()

	store := testStore(t, t.TempDir())
	require.NoError(t, store.StoreRideModelCoefficients(t.Context(), ridemodel.Coefficients{
		CalibrationCutoff: "2025-08-01", SecondsPerKM: 145.3578, SecondsPerAscentM: 3.2190,
		EvaluatedRides: 42, BiasPercent: -1.20, MAEPercent: 6.80, P90Percent: 14.10,
	}, time.Unix(1700000000, 0)), "storing a calibrated pair")
	provider := newRideModelProvider(store)

	require.NoError(t, provider.reload(t.Context()), "reload()")
	assert.NotNil(t, provider.current(), "no predictor was built from the stored pair")
	validation := provider.validationView()
	require.NotNil(t, validation, "no validation metadata was built from a pair that carries it")
	assert.Equal(t, 42, validation.EvaluatedRides, "EvaluatedRides")
	assert.InDelta(t, -1.20, validation.BiasPercent, 1e-9, "BiasPercent")
	assert.InDelta(t, 6.80, validation.MAEPercent, 1e-9, "MAEPercent")
	assert.InDelta(t, 14.10, validation.P90Percent, 1e-9, "P90Percent")
	status := provider.statusView()
	assert.True(t, status.Calibrated, "a stored pair is a calibrated one")
	assert.Equal(t, "2025-08-01", status.CalibrationCutoff, "the cutoff")
}

// A stored pair that could not have come from a real fit is refused rather
// than predicted with: nothing is served that the model does not stand behind.
func TestRideModelNeverStoresAnImplausiblePair(t *testing.T) {
	t.Parallel()

	store := testStore(t, t.TempDir())
	require.Error(t, store.StoreRideModelCoefficients(t.Context(), ridemodel.Coefficients{
		SecondsPerKM: -1, SecondsPerAscentM: 3.2190,
	}, time.Unix(1700000000, 0)), "an implausible pair must be refused at the store")
	provider := newRideModelProvider(store)

	require.NoError(t, provider.reload(t.Context()), "reload() after a refused store")
	status := provider.statusView()
	assert.False(t, status.Calibrated, "the default pair stays in force")
	assert.InDelta(t, ridemodel.Default().SecondsPerKM, status.SecondsPerKM, 0)
}

// A calibration that changes the pair must not leave the previous pair's
// predictions being served as current: nothing else would ever notice they no
// longer match, since they still address the same, unchanged geometry.
func TestRideModelPrunesPredictionsFromADifferentPair(t *testing.T) {
	t.Parallel()

	store := testStore(t, t.TempDir())
	seconds := 123.0
	require.NoError(t, store.StoreStageDuration(
		t.Context(), route.ProviderVeloPlanner, 1, 1, "hash", "", "an-earlier-fingerprint", &seconds, nil,
	), "seeding a stale prediction")

	provider := newRideModelProvider(store)
	require.NoError(t, provider.reload(t.Context()), "reload()")

	_, _, _, found, err := store.StageDurationFingerprint(t.Context(), route.ProviderVeloPlanner, 1, 1)
	require.NoError(t, err, "StageDurationFingerprint()")
	assert.False(t, found, "a prediction from a different coefficient pair was still being served")
}

// Synchronization sees nothing but Predict, and predicts with whatever the
// last reload put in force.
func TestPredictorFollowsTheLoadedPair(t *testing.T) {
	t.Parallel()

	store := testStore(t, t.TempDir())
	provider := newRideModelProvider(store)
	predictor := predictorFor(provider)

	predicted, failed, err := predictor.Predict(t.Context(), nil)
	require.NoError(t, err, "Predict() before any reload")
	assert.Zero(t, predicted, "a stage was predicted before a pair was loaded")
	assert.Zero(t, failed, "a prediction failed before a pair was loaded")

	require.NoError(t, provider.reload(t.Context()), "reload()")
	_, _, err = predictor.Predict(t.Context(), nil)
	require.NoError(t, err, "Predict() with the built-in pair loaded")
}

// Every style a browser may be told to load has to be read, or the policy is
// complete for a reader on one colour scheme and short for a reader on the
// other.
func TestConfiguredStyleURLsCoversBothColourSchemes(t *testing.T) {
	styles := configuredStyleURLs([]runtimeconfig.Basemap{
		{Name: "Streets", StyleURL: "https://tiles.example.test/bright", StyleURLDark: "https://tiles.example.test/dark"},
		{Name: "Satellite", StyleURL: "https://imagery.example.test/satellite", DarkCartography: true},
	})

	assert.Equal(t, []string{
		"https://tiles.example.test/bright",
		"https://tiles.example.test/dark",
		"https://imagery.example.test/satellite",
	}, styles, "the styles a browser may load")
	assert.Empty(t, configuredStyleURLs(nil), "an unconfigured list")
}

func TestStartAnalysisRegistersNothingWithoutAClient(t *testing.T) {
	t.Parallel()

	definitions, err := startAnalysis(t.Context(), nil, nil, nil, allEnabled, twoTargets)
	require.NoError(t, err)
	assert.Empty(t, definitions)
}

// configureForTest points config.Load at a complete configuration in directory.
func configureForTest(t *testing.T, directory string) {
	t.Helper()

	keyPath := filepath.Join(directory, "state-key")
	secretPath := filepath.Join(directory, "client-secret")
	require.NoError(t, os.WriteFile(keyPath, []byte(strings.Repeat("A", 43)+"\n"), 0o600))
	require.NoError(t, os.WriteFile(secretPath, []byte("client-secret\n"), 0o600))
	configPath := filepath.Join(directory, "config.toml")
	require.NoError(t, os.WriteFile(configPath, []byte(fmt.Sprintf(`
[http]
listen_address = ":8080"
browser_origin_url = "https://domestique.example.test"
[auth.auth0]
domain = "tenant.eu.auth0.com"
client_id = "client-id"
client_secret_file = %q
[state]
database_path = %q
encryption_key_file = %q
`, secretPath, filepath.Join(directory, "state.db"), keyPath)), 0o600))
	t.Setenv("DOMESTIQUE_CONFIG_FILE", configPath)
}

// The configured connection has to survive the wiring to reach the browser.
func TestSignInClientGoesToTheConfiguredConnection(t *testing.T) {
	configureForTest(t, t.TempDir())
	t.Setenv("DOMESTIQUE_AUTH__AUTH0__CONNECTION", "example-social")
	settings, err := config.Load()
	require.NoError(t, err, "config.Load()")

	client, err := newSignInClient(settings)
	require.NoError(t, err)
	location, err := client.AuthorizationURL(t.Context(), "state", "nonce", "verifier")
	require.NoError(t, err)
	assert.Contains(t, location, "connection=example-social")

	_, err = newSignInClient(&config.Settings{})
	require.Error(t, err, "a service that cannot authenticate anyone was still built")
}

func TestNewClaudeClientNeedsAKey(t *testing.T) {
	configureForTest(t, t.TempDir())
	settings, err := config.Load()
	require.NoError(t, err, "config.Load()")
	settings.RetiredAnalysis = true
	client, err := newClaudeClient(settings)
	require.NoError(t, err, "a file still naming the retired section starts")
	assert.Nil(t, client)

	configureForTest(t, t.TempDir())
	t.Setenv("DOMESTIQUE_CLAUDE__API_KEY", "claude-key")
	settings, err = config.Load()
	require.NoError(t, err, "config.Load()")
	client, err = newClaudeClient(settings)
	require.NoError(t, err)
	assert.NotNil(t, client)
}

// The analysis registers both its tasks and records the instant it was first
// enabled once.
func TestStartAnalysisRegistersItsTasks(t *testing.T) {
	store := testStore(t, t.TempDir())
	client, err := claude.New(&claude.Options{APIKey: []byte("claude-key")})
	require.NoError(t, err)

	before := time.Now().Add(-time.Minute)
	definitions, err := startAnalysis(t.Context(), client, testSettings(t, store), store, allEnabled, twoTargets)
	require.NoError(t, err)
	require.Len(t, definitions, 2)
	assert.Equal(t, taskActivityAnalyse, definitions[0].Name)
	assert.Equal(t, taskActivityReanalyse, definitions[1].Name, "registered with the analysis, or not at all")

	since, err := store.RecordAnalysisEnabled(t.Context(), time.Now().Add(time.Hour))
	require.NoError(t, err)
	assert.True(t, since.After(before) && since.Before(time.Now()), "the first start recorded the instant")
}
