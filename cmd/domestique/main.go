// Package main hosts the Domestique service binary.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/nobbs/domestique/internal/activity"
	"github.com/nobbs/domestique/internal/basemap"
	"github.com/nobbs/domestique/internal/build"
	"github.com/nobbs/domestique/internal/claude"
	"github.com/nobbs/domestique/internal/config"
	"github.com/nobbs/domestique/internal/elevation"
	"github.com/nobbs/domestique/internal/httpapi"
	"github.com/nobbs/domestique/internal/mywhoosh"
	"github.com/nobbs/domestique/internal/oauth"
	"github.com/nobbs/domestique/internal/openmeteo"
	"github.com/nobbs/domestique/internal/openmeteogrid"
	"github.com/nobbs/domestique/internal/osmindex"
	"github.com/nobbs/domestique/internal/readiness"
	"github.com/nobbs/domestique/internal/region"
	"github.com/nobbs/domestique/internal/route"
	"github.com/nobbs/domestique/internal/runtimeconfig"
	"github.com/nobbs/domestique/internal/session"
	"github.com/nobbs/domestique/internal/sqlite"
	syncservice "github.com/nobbs/domestique/internal/sync"
	"github.com/nobbs/domestique/internal/task"
	"github.com/nobbs/domestique/internal/wahoo"
	"github.com/nobbs/domestique/internal/wahoodevice"
	"github.com/nobbs/domestique/internal/webui"
	"github.com/nobbs/domestique/internal/zwift"
)

const (
	shutdownTimeout        = 15 * time.Second
	httpIdleTimeout        = 60 * time.Second
	httpReadHeaderTimeout  = 10 * time.Second
	httpReadTimeout        = 15 * time.Second
	httpWriteTimeout       = 75 * time.Second
	httpMaximumHeaderBytes = 8 << 10
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	if err := run(ctx); err != nil {
		stop()
		slog.Error("domestique stopped", "error", err)
		os.Exit(1)
	}
	stop()
}

func run(ctx context.Context) error {
	level := installLogging(os.Stderr)
	settings, err := config.Load()
	if err != nil {
		return fmt.Errorf("loading configuration: %w", err)
	}
	level.Set(settings.Log.Level)
	store, err := sqlite.Open(ctx, settings.State.DatabasePath, settings.State.EncryptionKey())
	if err != nil {
		return fmt.Errorf("opening state: %w", err)
	}
	defer func() {
		if closeErr := store.Close(); closeErr != nil {
			slog.Error("closing state store", "error", closeErr)
		}
	}()
	// Everything an operator edits from the web UI. Only the listeners, the
	// identity gate and the state file come from the configuration file; each
	// component below reads the rest through a function, so an edit reaches the
	// next run or the next request instead of the next restart.
	runtimeSettings, err := runtimeconfig.Load(ctx, store)
	if err != nil {
		return fmt.Errorf("loading runtime settings: %w", err)
	}
	if missing := runtimeSettings.Missing(); len(missing) > 0 {
		slog.Warn("settings are still needed before anything will run", "settings", missing)
	}

	destination := newWahooProvider(runtimeSettings, store, settings.HTTP.BrowserOriginURL)
	oauthService, err := oauth.New(store, destination)
	if err != nil {
		return fmt.Errorf("creating oauth service: %w", err)
	}
	notifier, err := newPhoneAlerts(runtimeSettings)
	if err != nil {
		return fmt.Errorf("creating Pushover client: %w", err)
	}
	// There is no API key to configure: the free forecast endpoint needs none.
	weatherProvider, err := openmeteo.New(&openmeteo.Options{
		Timezone: func() string { return runtimeSettings.Values().Timezone },
	})
	if err != nil {
		return fmt.Errorf("creating Open-Meteo client: %w", err)
	}
	// Relays the spatial data files the map's own weather overlays read, so
	// the browser never reaches Open-Meteo's bucket directly. No API key
	// either: the bucket is public.
	weatherGrid, err := openmeteogrid.New(&openmeteogrid.Options{})
	if err != nil {
		return fmt.Errorf("creating Open-Meteo grid relay: %w", err)
	}
	// Adapted rather than passed directly: httpapi.Weather is kept to
	// primitive types so that package never imports this adapter.
	weather := httpapi.WeatherFunc(func(
		ctx context.Context, latitudes, longitudes []float64, from, to time.Time,
	) ([]httpapi.WeatherSeries, error) {
		hourlies, forecastErr := weatherProvider.Forecast(ctx, weatherCoordinates(latitudes, longitudes), from, to)
		if forecastErr != nil {
			return nil, forecastErr //nolint:wrapcheck // the adapter names its own failure, logs it, and httpapi never reflects it
		}

		return weatherSeriesOf(hourlies), nil
	})

	// Read before anything registers a task, so every definition can carry its
	// own switch.
	switches, err := newTaskSwitches(ctx, store)
	if err != nil {
		return err
	}

	// Surface enrichment is built whether or not a region is named, since naming
	// the first one is an edit rather than a restart. With no regions the holder
	// stays empty, every build returns without work, and stages are served without
	// a surface.
	surfaceIndex, indexTask, err := startSurfaceIndex(ctx, settings, runtimeSettings, store, switches.enabledFor)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := surfaceIndex.Close(); closeErr != nil {
			slog.Error("closing the surface index", "error", closeErr)
		}
	}()
	borders := sync.OnceValues(region.Load)
	regions := newEnabledRegions(borders, func() []string { return runtimeSettings.Values().Surface.Regions })
	annotator := newSurfaceAnnotator(surfaceIndex, store, borders)

	// A pair that cannot be read leaves prediction off rather than keeping the
	// service from starting; every other page is still worth serving.
	rideModel := newRideModelProvider(store)
	if reloadErr := rideModel.reload(ctx); reloadErr != nil {
		slog.Error("the ride model could not be loaded", "error", reloadErr)
	}
	sourceClients := newSourceCache()
	// [planning] absent switches the planner off: no local source, and the
	// plan endpoints stay unregistered.
	planService, _, wireErr := wireLocalSource(settings, store, sourceClients, modelPace{model: rideModel},
		surfaceNamer{source: surfaceIndex}, regions.current)
	if wireErr != nil {
		return wireErr
	}
	// The device API is the only way to give a route the provider_id an ELEMNT
	// keys it by; its host is compiled in like Zwift's.
	wahooDeviceClient, err := wahoodevice.New(&wahoodevice.Options{})
	if err != nil {
		return fmt.Errorf("creating the Wahoo device client: %w", err)
	}
	deviceLabeler, err := syncservice.NewDeviceLabeler(wahooDeviceProvider{client: wahooDeviceClient}, store)
	if err != nil {
		return fmt.Errorf("creating the device route labeler: %w", err)
	}
	reconciler, err := syncservice.New(&syncservice.Options{
		TargetIDs: destination.targetIDs,
		Sources:   func() ([]syncservice.Source, error) { return sourceClients.sources(runtimeSettings) },
		SourceFor: func(provider route.Provider) (syncservice.Source, bool, error) {
			return sourceClients.sourceFor(runtimeSettings, provider)
		},
		AllowEmptySourceDeletion: func() bool {
			return runtimeSettings.Values().Sync.AllowEmptySourceDeletion
		},
		Withheld: runtimeSettings.WithheldProviders,
		Unread:   runtimeSettings.UnreadProviders,
		Enabled:  regions.current,
		Labeler:  deviceLabeler,
	}, store, elevation.New(), courseEncoder(planService), destination, annotator, predictorFor(rideModel))
	if err != nil {
		return fmt.Errorf("creating sync service: %w", err)
	}
	reporter, err := syncservice.NewReporter(reconciler, store)
	if err != nil {
		return fmt.Errorf("creating sync reporter: %w", err)
	}
	alerts, err := newAlertDecisions(ctx, store)
	if err != nil {
		return fmt.Errorf("reading alert decisions: %w", err)
	}
	// Recorded activities are read from the same Wahoo account the routes are
	// written to, but into rows of their own, so this runs beside a reconciliation.
	activityPoller, err := activity.NewPoller(destination, store, wahoo.IndoorWorkoutTypes(), time.Now)
	if err != nil {
		return fmt.Errorf("creating the activity poller: %w", err)
	}
	// A rider's own Zwift account, read with the credentials they entered. The
	// endpoints are compiled in: there is no second Zwift host to point at.
	zwiftClient, err := zwift.New(&zwift.Options{})
	if err != nil {
		return fmt.Errorf("creating the Zwift client: %w", err)
	}
	myWhooshRoads, err := mywhoosh.NewRoads()
	if err != nil {
		return fmt.Errorf("loading the MyWhoosh roads: %w", err)
	}
	// The world map relay reads Zwift's CDN rather than its API, so it is a
	// client of its own.
	zwiftWorldMaps, err := zwift.NewWorldMaps(&zwift.WorldMapOptions{})
	if err != nil {
		return fmt.Errorf("creating the Zwift world map relay: %w", err)
	}
	zwiftActivityPoller, err := activity.NewZwiftPoller(zwiftProvider{client: zwiftClient}, store, wahoo.IndoorWorkoutTypes(), time.Now)
	if err != nil {
		return fmt.Errorf("creating the Zwift activity poller: %w", err)
	}
	// A rider's own MyWhoosh account, on the same terms as Zwift's, except that
	// its session is kept between polls.
	myWhooshClient, err := mywhoosh.New(&mywhoosh.Options{})
	if err != nil {
		return fmt.Errorf("creating the MyWhoosh client: %w", err)
	}
	myWhooshPoller, err := activity.NewMyWhooshPoller(
		myWhooshProvider{client: myWhooshClient}, store, wahoo.IndoorWorkoutTypes(), time.Now)
	if err != nil {
		return fmt.Errorf("creating the MyWhoosh activity poller: %w", err)
	}
	// No upstream of its own: it reads the samples the three above stored and the
	// rider's own profile, which is why a profile edit can start it directly.
	rideWeather := rideWeatherAdapter(weatherProvider)
	activityDeriver, err := activity.NewDeriver(store, store, rideWeather, wahoo.IndoorWorkoutTypes(), time.Now)
	if err != nil {
		return fmt.Errorf("creating the activity deriver: %w", err)
	}
	claudeClient, err := newClaudeClient(settings)
	if err != nil {
		return err
	}
	analysisTasks, err := startAnalysis(ctx, claudeClient, runtimeSettings, store, switches.enabledFor, destination.targetIDs)
	if err != nil {
		return err
	}
	tasks, err := registerTasks(
		store, notifier, alerts,
		func() bool { return runtimeSettings.Values().Notifications.Enabled },
		pauseWithFeatures(append(append(
			inventoryTasks(reporter, runtimeSettings, switches.enabledFor, destination.targetIDs, planService != nil),
			indexTask,
			activityPollTask(activityPoller, switches.enabledFor, destination.targetIDs),
			activityRecordTask(activityPoller),
			zwiftPollTask(zwiftActivityPoller, switches.enabledFor, destination.targetIDs),
			myWhooshPollTask(myWhooshPoller, switches.enabledFor, destination.targetIDs),
			activityDeriveTask(activityDeriver, switches.enabledFor, destination.targetIDs),
			rideModelCalibrateTask(store, rideModel, switches.enabledFor, time.Now),
		), analysisTasks...), runtimeSettings.Features),
	)
	if err != nil {
		return err
	}
	assets, err := webui.New()
	if err != nil {
		return fmt.Errorf("loading browser UI: %w", err)
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	// The sign-in provider is the only gate, so this is not conditional: a
	// service that cannot authenticate anyone has no way in.
	provider, err := newSignInClient(settings)
	if err != nil {
		return fmt.Errorf("configuring the sign-in provider: %w", err)
	}
	sessions, err := session.New(sessionStore{Store: store}, signInProvider{client: provider}, nil)
	if err != nil {
		return fmt.Errorf("creating the session service: %w", err)
	}
	apiTokens, err := session.NewTokens(store, nil)
	if err != nil {
		return fmt.Errorf("creating the api token service: %w", err)
	}

	// Which source produced this binary, and which image carries it. The revision
	// is compiled in by CI; the image reference is what the deploying host pinned,
	// handed in through the environment because nothing inside an image knows its
	// own digest. Only the digest survives the read.
	buildInfo := build.Current(settings.ImageReference)

	// The configured styles' own hosts come from the settings; whatever else a
	// style names for its glyphs, sprite, or tiles is only in the document, and
	// is read from there so the Content-Security-Policy can admit it.
	styleOrigins, err := basemap.NewResolver(basemap.Options{
		Styles: func() []string { return configuredStyleURLs(runtimeSettings.Values().Basemaps) },
	})
	if err != nil {
		return fmt.Errorf("creating the basemap style reader: %w", err)
	}

	placeNamer, err := newPlaceNamer(settings, store, regions.current)
	if err != nil {
		return fmt.Errorf("configuring the geocoder: %w", err)
	}

	handler, err := httpapi.New(
		&httpapi.Options{
			Settings:         runtimeSettings,
			StyleOrigins:     styleOrigins,
			Alerts:           alertMatrix{decisions: alerts, declarations: tasks.Declarations(), paused: tasks.Paused},
			Tasks:            taskSurface{ctx: runCtx, manager: tasks, switches: switches},
			WebhookTokens:    webhookTokens{settings: runtimeSettings},
			StoppingTypes:    wahoo.OutdoorHumanPoweredWorkoutTypes(),
			IndoorTypes:      wahoo.IndoorWorkoutTypes(),
			ZwiftWorldMaps:   zwiftWorldMaps,
			ZwiftWorldOf:     zwiftWorldOf,
			VirtualRoads:     virtualRoads(myWhooshRoads),
			BuildRevision:    buildInfo.Revision,
			BuildImageDigest: buildInfo.ImageDigest,
			Sessions:         sessions,
			Tokens:           apiTokens,
			BrowserOriginURL: settings.HTTP.BrowserOriginURL,
			// What the page reports is the map build classifications are
			// actually being read from, not the one the state database last
			// wrote down — those differ exactly when a recorded build's file did
			// not survive to this start, which is the case worth seeing.
			SurfaceIndexFunc: func() (string, time.Time, bool) {
				metadata, ok := surfaceIndex.Metadata()

				return metadata.Generation, metadata.BuiltAt, ok
			},
			SurfaceRegionsFunc:      builtRegions(surfaceIndex),
			RideModelValidationFunc: rideModel.validationView,
			RideModelStatusFunc:     rideModel.statusView,
			Plans:                   httpapiPlans(planService),
			CuePoints:               courseCuePoints,
			PlanDeliveries:          httpapiPlanDeliveries(planService, reconciler),
			Places:                  placeNamer,
			SurfaceClassifier:       newSurfaceClassifier(surfaceIndex),
			Snapper:                 httpapiSnapper(planService, surfaceIndex, regions.current),
			RegionBorders:           regionBorders(borders),
		},
		oauthService,
		store,
		syncSurface(tasks, reporter, destination.RateLimit),
		assets,
		weather,
		weatherGrid,
	)
	if err != nil {
		return fmt.Errorf("creating HTTP handler: %w", err)
	}

	// Readiness answers on its own listener, with only local state behind it.
	// The served listener is what Tailscale Serve and the tunnel front, so a
	// probe on a second port is how readiness stays off the authenticated public
	// surface without a second gate to get wrong.
	readinessHandler, err := readiness.New(destination.targetIDs, store)
	if err != nil {
		return fmt.Errorf("creating readiness handler: %w", err)
	}

	server := newServer(settings.HTTP.ListenAddress, handler)
	readinessServer := newServer(settings.HTTP.ReadinessAddress, readinessHandler)

	return serve(runCtx, cancel, server, readinessServer, tasks, styleOrigins.Run)
}

// configuredStyleURLs is every style a browser may be told to load, which is
// every entry's own style and the dark one it may carry.
func configuredStyleURLs(basemaps []runtimeconfig.Basemap) []string {
	styles := make([]string, 0, 2*len(basemaps))
	for _, entry := range basemaps {
		styles = append(styles, entry.StyleURL)
		if entry.StyleURLDark != "" {
			styles = append(styles, entry.StyleURLDark)
		}
	}

	return styles
}

// newClaudeClient is the one client every feature that asks Claude is handed,
// nil when the operator configured no API key.
func newClaudeClient(settings *config.Settings) (client *claude.Client, err error) {
	if settings.RetiredAnalysis {
		slog.Warn("the analysis section is no longer read; configure claude.api_key_file instead")
	}
	if settings.Claude.Enabled() {
		client, err = claude.New(&claude.Options{APIKey: settings.Claude.APIKey()})
		if err != nil {
			return nil, fmt.Errorf("creating the claude client: %w", err)
		}
	}

	return client, nil
}

// startAnalysis registers the ride analysis only when there is a Claude client
// to ask, recording the instant it was first enabled.
func startAnalysis(
	ctx context.Context,
	client *claude.Client,
	runtimeSettings *runtimeconfig.Current,
	store *sqlite.Store,
	enabled func(string) func() bool,
	targetIDs func() []string,
) ([]task.Definition, error) {
	if client == nil {
		return nil, nil
	}
	since, err := store.RecordAnalysisEnabled(ctx, time.Now())
	if err != nil {
		return nil, fmt.Errorf("recording when the analysis was enabled: %w", err)
	}
	analyser, err := activity.NewAnalyser(store, claudeAsker{client: client}, since, wahoo.IndoorWorkoutTypes(),
		func() string { return runtimeSettings.Values().Timezone }, time.Now)
	if err != nil {
		return nil, fmt.Errorf("creating the activity analyser: %w", err)
	}

	return []task.Definition{activityAnalyseTask(analyser, enabled, targetIDs), activityReanalyseTask(analyser)}, nil
}

// startSurfaceIndex prepares the surface index and the schedule that rebuilds it.
// The last build's file is opened first, so a restart serves classifications
// immediately. A file the state database remembers but that is gone from disk is
// not an error. The index lives beside the state database, the one directory a
// deployment is guaranteed to have made durable.
func startSurfaceIndex(
	ctx context.Context,
	settings *config.Settings,
	runtimeSettings *runtimeconfig.Current,
	store *sqlite.Store,
	enabled func(string) func() bool,
) (*osmindex.Current, task.Definition, error) {
	directory := filepath.Dir(settings.State.DatabasePath)
	lastBuiltAt, generation, err := store.SurfaceIndexBuild(ctx)
	if err != nil {
		return nil, task.Definition{}, fmt.Errorf("reading the last surface index build: %w", err)
	}

	current := osmindex.NewCurrent()
	switch index, found, loadErr := osmindex.Load(ctx, directory, generation); {
	case loadErr != nil:
		slog.Warn("the last surface index could not be reopened", "error", loadErr)
	case found:
		current.Swap(index)
		// Another builder version's index is served, but its replacement is due now.
		if index.Outdated() {
			lastBuiltAt = time.Time{}
		}
		slog.Info("surface index loaded",
			"generation", index.Metadata().Generation,
			"built_at", index.Metadata().BuiltAt.Format(time.RFC3339),
		)
	}

	// A build for the saved regions that failed, or that a restart cut short, is
	// due now rather than a whole interval after the one before it.
	saved := runtimeSettings.Values().Surface.Regions
	if metadata, _ := current.Metadata(); len(saved) > 0 && !runtimeconfig.SameRegions(metadata.Regions, saved) {
		lastBuiltAt = time.Time{}
	}

	runner, err := osmindex.NewRunner(osmindex.Options{
		Directory:   directory,
		MemoryLimit: osmindex.DefaultMemoryLimit,
	}, func() []string {
		return runtimeSettings.Values().Surface.Regions
	}, current, store)
	if err != nil {
		return nil, task.Definition{}, fmt.Errorf("creating the surface index builder: %w", err)
	}

	return current, surfaceIndexTask(runner, runtimeSettings, enabled, lastBuiltAt), nil
}

// backgroundTasks is the task layer as this file uses it: run everything
// scheduled, and wait for everything triggered.
type backgroundTasks interface {
	Run(context.Context)
	Wait()
}

// installLogging makes the process write JSON lines to output. It starts at
// Info, before the configuration is read, so a failure to read it is JSON too.
func installLogging(output io.Writer) *slog.LevelVar {
	level := new(slog.LevelVar)
	slog.SetDefault(slog.New(slog.NewJSONHandler(output, &slog.HandlerOptions{Level: level})))

	return level
}

// newServer is one listener with the shared timeouts. net/http's own complaints
// join the JSON stream rather than the stdlib logger.
func newServer(address string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              address,
		Handler:           handler,
		ErrorLog:          slog.NewLogLogger(slog.Default().Handler(), slog.LevelWarn),
		IdleTimeout:       httpIdleTimeout,
		MaxHeaderBytes:    httpMaximumHeaderBytes,
		ReadHeaderTimeout: httpReadHeaderTimeout,
		ReadTimeout:       httpReadTimeout,
		WriteTimeout:      httpWriteTimeout,
	}
}

// serve runs both HTTP listeners and every scheduled job under one cancellation
// scope, waiting for cancelled runs to finish before its caller closes the state
// and index files they may still use. Either listener failing stops the process.
func serve(
	ctx context.Context,
	cancel context.CancelFunc,
	server, readinessServer *http.Server,
	tasks backgroundTasks,
	readStyles func(context.Context),
) error {
	defer cancel()
	serverErrors := make(chan error, 2)
	go func() { serverErrors <- server.ListenAndServe() }()
	go func() { serverErrors <- readinessServer.ListenAndServe() }()
	var scheduled sync.WaitGroup
	scheduled.Go(func() { tasks.Run(ctx) })
	scheduled.Go(func() { readStyles(ctx) })

	var servingErr error
	select {
	case err := <-serverErrors:
		if !errors.Is(err, http.ErrServerClosed) {
			servingErr = fmt.Errorf("serving HTTP: %w", err)
		}
	case <-ctx.Done():
	}
	cancel()
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer shutdownCancel()
	shutdownErr := errors.Join(server.Shutdown(shutdownCtx), readinessServer.Shutdown(shutdownCtx))
	scheduled.Wait()
	tasks.Wait()
	if shutdownErr != nil {
		shutdownErr = fmt.Errorf("shutting down HTTP: %w", shutdownErr)
	}

	return errors.Join(servingErr, shutdownErr)
}

// weatherCoordinates pairs the httpapi boundary's parallel latitude/longitude
// slices into the coordinate type openmeteo.Client.Forecast expects.
func weatherCoordinates(latitudes, longitudes []float64) []openmeteo.Coordinate {
	at := make([]openmeteo.Coordinate, len(latitudes))
	for i := range latitudes {
		at[i] = openmeteo.Coordinate{Latitude: latitudes[i], Longitude: longitudes[i]}
	}

	return at
}

// weatherSeriesOf converts openmeteo's hourly series into httpapi's own
// vocabulary, so that package never imports this adapter.
// rideWeatherSeriesOf is weatherSeriesOf for the activity package's own shape.
// The two are separate because the packages are: neither imports the other, and
// a shared type would have to live somewhere both could reach.
// rideWeatherAdapter adapts the Open-Meteo client the same way httpapi's
// forecast is adapted, and for the same reason: the activity package is kept to
// primitive types so it never imports this one. History rather than Forecast —
// a stored ride is in the past.
func rideWeatherAdapter(provider *openmeteo.Client) activity.WeatherAdapter {
	return activity.WeatherAdapter{
		Read: func(
			ctx context.Context, latitudes, longitudes []float64, from, to time.Time,
		) ([]activity.WeatherSeries, error) {
			series, historyErr := provider.History(ctx, weatherCoordinates(latitudes, longitudes), from, to)
			if historyErr != nil {
				return nil, historyErr //nolint:wrapcheck // the boundary discards the detail rather than reflecting it
			}

			return rideWeatherSeriesOf(series), nil
		},
		Step: provider.StepFor,
	}
}

func rideWeatherSeriesOf(hourlies []openmeteo.Series) []activity.WeatherSeries {
	series := make([]activity.WeatherSeries, len(hourlies))
	for index := range hourlies {
		series[index] = activity.WeatherSeries{
			Step:                            hourlies[index].Step,
			Time:                            hourlies[index].Time,
			TemperatureCelsius:              hourlies[index].TemperatureCelsius,
			ApparentTemperatureCelsius:      hourlies[index].ApparentTemperatureCelsius,
			PrecipitationMillimetres:        hourlies[index].PrecipitationMillimetres,
			PrecipitationProbabilityPercent: hourlies[index].PrecipitationProbabilityPercent,
			WindSpeedKMH:                    hourlies[index].WindSpeedKMH,
			WindDirectionDegrees:            hourlies[index].WindDirectionDegrees,
			WeatherCode:                     hourlies[index].WeatherCode,
			CloudCoverPercent:               hourlies[index].CloudCoverPercent,
		}
	}

	return series
}

func weatherSeriesOf(hourlies []openmeteo.Series) []httpapi.WeatherSeries {
	series := make([]httpapi.WeatherSeries, len(hourlies))
	for i := range hourlies {
		series[i] = httpapi.WeatherSeries{
			Time:                            hourlies[i].Time,
			TemperatureCelsius:              hourlies[i].TemperatureCelsius,
			ApparentTemperatureCelsius:      hourlies[i].ApparentTemperatureCelsius,
			PrecipitationMillimetres:        hourlies[i].PrecipitationMillimetres,
			PrecipitationProbabilityPercent: hourlies[i].PrecipitationProbabilityPercent,
			WindSpeedKMH:                    hourlies[i].WindSpeedKMH,
			WindDirectionDegrees:            hourlies[i].WindDirectionDegrees,
			WeatherCode:                     hourlies[i].WeatherCode,
			CloudCoverPercent:               hourlies[i].CloudCoverPercent,
		}
	}

	return series
}
