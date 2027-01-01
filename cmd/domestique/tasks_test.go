package main

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nobbs/domestique/internal/activity"
	"github.com/nobbs/domestique/internal/httpapi"
	"github.com/nobbs/domestique/internal/osmindex"
	"github.com/nobbs/domestique/internal/ridemodel"
	"github.com/nobbs/domestique/internal/route"
	"github.com/nobbs/domestique/internal/runtimeconfig"
	syncservice "github.com/nobbs/domestique/internal/sync"
	"github.com/nobbs/domestique/internal/task"
	"github.com/nobbs/domestique/internal/wahoo"
)

func TestInventoryTasksAllHoldTheInventoryExclusively(t *testing.T) {
	t.Parallel()

	definitions := inventoryTasks(&fakeSynchronizer{}, liveSettings(t), allEnabled, twoTargets, true)

	names := make([]string, 0, len(definitions))
	for _, definition := range definitions {
		names = append(names, definition.Name)
		assert.Equal(t,
			[]task.Resource{{Name: resourceInventory, Exclusive: true}},
			definition.Resources(""),
			definition.Name+" resources",
		)
	}
	assert.Equal(t,
		[]string{taskSyncSource, taskSyncTarget, taskSyncClear, taskSyncPlan, taskSurfaceAnnotate, taskRideModelPredict},
		names, "registered tasks")
}

func TestOnlyTheReadDeclaresTheStaleAlert(t *testing.T) {
	t.Parallel()

	stale := map[string]bool{taskSyncSource: true}
	for _, definition := range inventoryTasks(&fakeSynchronizer{}, liveSettings(t), allEnabled, twoTargets, true) {
		if definition.Notify == nil {
			continue
		}
		assert.Equalf(t, stale[definition.Name],
			slices.Contains(definition.Notify.Alerts, task.DetailStale),
			"%s stale alert declared", definition.Name)
	}
}

func TestOnlyTheReadTheTargetsAndThePlanSweepAreScheduled(t *testing.T) {
	t.Parallel()

	scheduled := map[string]bool{taskSyncSource: true, taskSyncTarget: true, taskSyncPlan: true}
	for _, definition := range inventoryTasks(&fakeSynchronizer{}, liveSettings(t), allEnabled, twoTargets, true) {
		if scheduled[definition.Name] {
			assert.NotNilf(t, definition.Schedule, "%s is not scheduled", definition.Name)

			continue
		}
		assert.Nilf(t, definition.Schedule, "%s runs unasked", definition.Name)
	}
}

func TestEachInventoryTaskRunsItsOwnWork(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		expect   func(*testing.T, *fakeSynchronizer)
		task     string
		argument string
	}{
		"one target": {
			task: taskSyncTarget, argument: "rider-a",
			expect: func(t *testing.T, s *fakeSynchronizer) {
				assert.Equal(t, []string{"rider-a"}, s.reconciled, "reconciled targets")
			},
		},
		"one clear": {
			task: taskSyncClear, argument: "rider-b",
			expect: func(t *testing.T, s *fakeSynchronizer) {
				assert.Equal(t, []string{"rider-b"}, s.cleared, "cleared targets")
			},
		},
		"classification": {
			task: taskSurfaceAnnotate,
			expect: func(t *testing.T, s *fakeSynchronizer) {
				assert.Equal(t, 1, s.annotations, "annotation passes")
			},
		},
		"prediction": {
			task: taskRideModelPredict,
			expect: func(t *testing.T, s *fakeSynchronizer) {
				assert.Equal(t, 1, s.predictions, "prediction passes")
			},
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			synchronizer := &fakeSynchronizer{result: syncservice.Result{Outcome: syncservice.OutcomeSucceeded}}
			definition := definitionNamed(t, inventoryTasks(synchronizer, liveSettings(t), allEnabled, twoTargets, true), test.task)

			result := definition.Run.Run(t.Context(), task.Invocation{Task: test.task, Argument: test.argument})
			assert.Equal(t, task.Succeeded, result.Outcome, "outcome")
			test.expect(t, synchronizer)
		})
	}
}

// Without a planner nothing asks for a push, so nothing schedules one either.
func TestThePlanSweepIsUnscheduledWithoutAPlanner(t *testing.T) {
	t.Parallel()

	definitions := inventoryTasks(&fakeSynchronizer{}, liveSettings(t), allEnabled, twoTargets, false)

	assert.Nil(t, definitionNamed(t, definitions, taskSyncPlan).Schedule, "plan sweep schedule")
}

func TestThePlanSweepRunsEveryFifteenMinutes(t *testing.T) {
	t.Parallel()

	definition := definitionNamed(t, inventoryTasks(&fakeSynchronizer{}, liveSettings(t), allEnabled, twoTargets, true), taskSyncPlan)
	start := time.Date(2026, 9, 18, 10, 0, 0, 0, time.UTC)

	assert.Equal(t, planSweepInterval, definition.InitialDelay(), "InitialDelay()")
	assert.Equal(t, start.Add(planSweepInterval), definition.Schedule.NextFire(start), "NextFire()")
}

func TestPlanPushNamesItsPlanOrEveryPlan(t *testing.T) {
	t.Parallel()

	synchronizer := &fakeSynchronizer{result: syncservice.Result{Outcome: syncservice.OutcomeSucceeded, SourceStored: true}}
	definition := definitionNamed(t, inventoryTasks(synchronizer, liveSettings(t), allEnabled, twoTargets, true), taskSyncPlan)

	named := definition.Run.Run(t.Context(), task.Invocation{Task: taskSyncPlan, Argument: "42"})
	every := definition.Run.Run(t.Context(), task.Invocation{Task: taskSyncPlan})

	assert.Equal(t, []int64{42, 0}, synchronizer.pushed, "plans pushed")
	assert.Equal(t, task.Succeeded, named.Outcome, "outcome")
	assert.True(t, every.Advances, "a push that changed the stored plans asks for enrichment")
	assert.True(t, every.Changed, "a push that changed the stored plans changed the library")
}

// A plan that changed but reached no rider still wants classifying.
func TestAPlanPushThatReachedNoOneStillAsksForEnrichment(t *testing.T) {
	t.Parallel()

	synchronizer := &fakeSynchronizer{result: syncservice.Result{Outcome: syncservice.OutcomeSkipped, SourceStored: true}}
	definition := definitionNamed(t, inventoryTasks(synchronizer, liveSettings(t), allEnabled, twoTargets, true), taskSyncPlan)

	result := definition.Run.Run(t.Context(), task.Invocation{Task: taskSyncPlan})

	assert.Equal(t, task.Result{Outcome: task.Succeeded, Advances: true, Changed: true}, result, "result")
}

// A sweep with nothing to push is not news, and asks for no enrichment.
func TestAPlanPushWithNothingToDoIsUnchanged(t *testing.T) {
	t.Parallel()

	synchronizer := &fakeSynchronizer{result: syncservice.Result{Outcome: syncservice.OutcomeSkipped}}
	definition := definitionNamed(t, inventoryTasks(synchronizer, liveSettings(t), allEnabled, twoTargets, true), taskSyncPlan)

	result := definition.Run.Run(t.Context(), task.Invocation{Task: taskSyncPlan})

	assert.Equal(t, task.Unchanged, result.Outcome, "outcome")
	assert.False(t, result.Advances, "advances")
	assert.False(t, result.Changed, "changed")
}

func TestAPlanPushRefusesAnArgumentNamingNoPlan(t *testing.T) {
	t.Parallel()

	synchronizer := &fakeSynchronizer{}
	definition := definitionNamed(t, inventoryTasks(synchronizer, liveSettings(t), allEnabled, twoTargets, true), taskSyncPlan)

	for _, argument := range []string{"plan", "0", "-3"} {
		result := definition.Run.Run(t.Context(), task.Invocation{Task: taskSyncPlan, Argument: argument})
		assert.Equalf(t, task.Result{Outcome: task.Failed, Detail: detailPlanArgument}, result, "argument %q", argument)
	}
	assert.Empty(t, synchronizer.pushed, "plans pushed")
}

func TestClassificationRecordsFailureWhenStagesAreLeftUnclassified(t *testing.T) {
	t.Parallel()

	synchronizer := &fakeSynchronizer{annotationFailed: 2}
	definition := definitionNamed(t, inventoryTasks(synchronizer, liveSettings(t), allEnabled, twoTargets, true), taskSurfaceAnnotate)

	result := definition.Run.Run(t.Context(), task.Invocation{Task: taskSurfaceAnnotate})
	assert.Equal(t, task.Failed, result.Outcome, "outcome")
	assert.Equal(t, detailIncomplete, result.Detail, "detail")
	// A partial classification still advances to prediction, rather than
	// silencing it over stages that did classify.
	assert.True(t, result.Advances, "advances")
}

// A pass that stops before it can name a single failed stage — a state read
// error, say — is still a failure the history and backoff have to see, not a
// silent success that happens to have found nothing wrong.
func TestClassificationRecordsFailureWhenThePassStopsEarly(t *testing.T) {
	t.Parallel()

	synchronizer := &fakeSynchronizer{annotationErr: errors.New("index unavailable")}
	definition := definitionNamed(t, inventoryTasks(synchronizer, liveSettings(t), allEnabled, twoTargets, true), taskSurfaceAnnotate)

	result := definition.Run.Run(t.Context(), task.Invocation{Task: taskSurfaceAnnotate})
	assert.Equal(t, task.Failed, result.Outcome, "outcome")
	assert.Equal(t, detailStoppedEarly, result.Detail, "detail")
	// Whatever the pass did manage is still worth predicting over.
	assert.True(t, result.Advances, "advances")
}

func TestPredictionRecordsFailureWhenStagesAreLeftUnpredicted(t *testing.T) {
	t.Parallel()

	synchronizer := &fakeSynchronizer{predictionFailed: 2}
	definition := definitionNamed(t, inventoryTasks(synchronizer, liveSettings(t), allEnabled, twoTargets, true), taskRideModelPredict)

	result := definition.Run.Run(t.Context(), task.Invocation{Task: taskRideModelPredict})
	assert.Equal(t, task.Failed, result.Outcome, "outcome")
	assert.Equal(t, detailIncomplete, result.Detail, "detail")
}

// Same as classification: a stopped-early pass has to fail the run even with
// nothing individually counted as failed.
func TestPredictionRecordsFailureWhenThePassStopsEarly(t *testing.T) {
	t.Parallel()

	synchronizer := &fakeSynchronizer{predictionErr: errors.New("coefficients unavailable")}
	definition := definitionNamed(t, inventoryTasks(synchronizer, liveSettings(t), allEnabled, twoTargets, true), taskRideModelPredict)

	result := definition.Run.Run(t.Context(), task.Invocation{Task: taskRideModelPredict})
	assert.Equal(t, task.Failed, result.Outcome, "outcome")
	assert.Equal(t, detailStoppedEarly, result.Detail, "detail")
}

func TestSyncResultCarriesEveryOutcomeAcross(t *testing.T) {
	t.Parallel()

	tests := map[syncservice.Outcome]task.Outcome{
		syncservice.OutcomeSucceeded: task.Succeeded,
		syncservice.OutcomeFailed:    task.Failed,
		syncservice.OutcomeBlocked:   task.Blocked,
		syncservice.OutcomeNotReady:  task.NotReady,
		syncservice.OutcomeSkipped:   task.Skipped,
	}
	for outcome, want := range tests {
		t.Run(string(outcome), func(t *testing.T) {
			t.Parallel()

			result := syncResult(&syncservice.Result{Outcome: outcome, Failure: syncservice.FailureState})
			assert.Equal(t, want, result.Outcome, "outcome")
			assert.Equal(t, task.Detail(syncservice.FailureState), result.Detail, "detail")
		})
	}
}

// A read reports a change only when the library it stored differs, so the
// rides' rematch does not follow every hourly read.
func TestSyncResultCarriesWhetherTheLibraryChanged(t *testing.T) {
	t.Parallel()

	assert.True(t, syncResult(&syncservice.Result{Outcome: syncservice.OutcomeSucceeded, LibraryChanged: true}).Changed)
	assert.False(t, syncResult(&syncservice.Result{Outcome: syncservice.OutcomeSucceeded}).Changed)
}

func TestSyncResultTreatsAnUnknownOutcomeAsAFailure(t *testing.T) {
	t.Parallel()

	assert.Equal(t, task.Failed, syncResult(&syncservice.Result{Outcome: "invented"}).Outcome, "outcome")
}

func TestSurfaceIndexTaskHoldsOnlyItsOwnIndex(t *testing.T) {
	t.Parallel()

	builder := &fakeIndexBuilder{outcome: osmindex.Rebuilt}
	definition := surfaceIndexTask(builder, liveSettings(t), allEnabled, time.Time{})

	assert.Equal(t, taskSurfaceIndex, definition.Name, "name")
	assert.Equal(t,
		[]task.Resource{{Name: resourceSurfaceIndex, Exclusive: true}},
		definition.Resources(""),
		"resources",
	)
	require.NotNil(t, definition.Schedule, "the rebuild is not scheduled")

	result := definition.Run.Run(t.Context(), task.Invocation{Task: taskSurfaceIndex})
	assert.Equal(t, task.Succeeded, result.Outcome, "outcome")
	assert.Equal(t, 1, builder.builds, "builds")
}

// A list saved while the index is being rebuilt is built once that ends, going
// back to the earlier list included.
func TestARebuildUnderWayIsFollowedByOneOverTheLastRegionsSaved(t *testing.T) {
	t.Parallel()

	settings := liveSettings(t)
	builder := &regionBuilder{settings: settings, building: make(chan struct{}, 4), released: make(chan struct{})}
	manager, err := registerTasks(&countingStore{}, &silentNotifier{}, undecided{}, alwaysOn,
		[]task.Definition{surfaceIndexTask(builder, settings, allEnabled, time.Time{})})
	require.NoError(t, err, "registerTasks()")
	tasks := taskSurface{ctx: t.Context(), manager: manager}
	save := func(region string) {
		values := settings.Values()
		values.Surface.Regions = []string{region}
		storeSettings(t, settings, values)
		assert.True(t, tasks.Request(taskSurfaceIndex, ""), "the rebuild was refused")
	}

	save("europe/germany/hessen")
	<-builder.building
	save("europe/germany/bayern")
	save("europe/germany/hessen")
	save("europe/germany/saarland")
	close(builder.released)
	manager.Wait()

	assert.Equal(t, [][]string{{"europe/germany/hessen"}, {"europe/germany/saarland"}}, builder.built)
}

// regionBuilder records the regions saved when each build starts.
type regionBuilder struct {
	settings *runtimeconfig.Current
	building chan struct{}
	released chan struct{}
	built    [][]string
}

func (b *regionBuilder) Run(context.Context) (osmindex.Outcome, error) {
	b.built = append(b.built, b.settings.Values().Surface.Regions)
	b.building <- struct{}{}
	<-b.released

	return osmindex.Rebuilt, nil
}

// A host that has never built waits out the floor rather than starting a
// memory-hungry build behind a process that has only just come up.
func TestSurfaceIndexTaskDelaysTheFirstBuildOfAHostThatHasNeverBuilt(t *testing.T) {
	t.Parallel()

	definition := surfaceIndexTask(&fakeIndexBuilder{}, liveSettings(t), allEnabled, time.Time{})

	assert.Equal(t, osmindex.InitialBuildDelay, definition.InitialDelay(), "InitialDelay()")
}

// liveSettings is what a service that has never been configured starts with,
// which is all these definitions read.
func liveSettings(t *testing.T) *runtimeconfig.Current {
	t.Helper()

	return testSettings(t, testStore(t, t.TempDir()))
}

func definitionNamed(t *testing.T, definitions []task.Definition, name string) task.Definition {
	t.Helper()

	for index := range definitions {
		if definitions[index].Name == name {
			return definitions[index]
		}
	}
	t.Fatalf("no task named %q was registered", name)

	return task.Definition{}
}

type fakeSynchronizer struct {
	annotationErr    error
	predictionErr    error
	cleared          []string
	providers        []route.Provider
	reconciled       []string
	pushed           []int64
	phases           []syncservice.Phase
	result           syncservice.Result
	scheduled        int
	both             int
	annotations      int
	annotationFailed int
	predictions      int
	predictionFailed int
}

func (s *fakeSynchronizer) PushPlans(_ context.Context, planID int64) syncservice.Result {
	s.pushed = append(s.pushed, planID)

	return s.result
}

func (s *fakeSynchronizer) Run(context.Context) syncservice.Result {
	s.scheduled++

	return s.result
}

func (s *fakeSynchronizer) RunBoth(context.Context) syncservice.Result {
	s.both++

	return s.result
}

func (s *fakeSynchronizer) RunSourceProvider(_ context.Context, provider route.Provider) syncservice.Result {
	s.providers = append(s.providers, provider)

	return s.result
}

func (s *fakeSynchronizer) RunPhase(_ context.Context, phase syncservice.Phase) syncservice.Result {
	s.phases = append(s.phases, phase)

	return s.result
}

func (s *fakeSynchronizer) ReconcileTarget(_ context.Context, targetID string) syncservice.Result {
	s.reconciled = append(s.reconciled, targetID)

	return s.result
}

func (s *fakeSynchronizer) ClearTarget(_ context.Context, targetID string) syncservice.Result {
	s.cleared = append(s.cleared, targetID)

	return s.result
}

func (s *fakeSynchronizer) Annotate(context.Context) (failed int, err error) {
	s.annotations++

	return s.annotationFailed, s.annotationErr
}

func (s *fakeSynchronizer) Predict(context.Context) (failed int, err error) {
	s.predictions++

	return s.predictionFailed, s.predictionErr
}

type fakeIndexBuilder struct {
	err     error
	outcome osmindex.Outcome
	builds  int
}

func (b *fakeIndexBuilder) Run(context.Context) (osmindex.Outcome, error) {
	b.builds++

	return b.outcome, b.err
}

// The synchronization cadence is fixed by the rate limits it has to live
// within; only how long the first run waits after start is an operator's.
func TestSyncTaskRunsOnAFixedCadenceAfterASettingsDrivenFirstDelay(t *testing.T) {
	t.Parallel()

	settings := liveSettings(t)
	definition := definitionNamed(t, inventoryTasks(&fakeSynchronizer{}, settings, allEnabled, twoTargets, true), taskSyncSource)

	at := time.Date(2026, time.August, 30, 9, 0, 0, 0, time.UTC)
	assert.Equal(t, at.Add(syncservice.Interval), definition.Schedule.NextFire(at), "NextFire()")
	assert.Equal(t, settings.Values().Sync.InitialDelay, definition.InitialDelay(), "InitialDelay()")
}

func TestSurfaceIndexTaskReadsItsCadenceFromSettings(t *testing.T) {
	t.Parallel()

	settings := liveSettings(t)
	definition := surfaceIndexTask(&fakeIndexBuilder{}, settings, allEnabled, time.Time{})

	at := time.Date(2026, time.August, 30, 9, 0, 0, 0, time.UTC)
	assert.Equal(t, at.Add(settings.Values().Surface.RebuildInterval), definition.Schedule.NextFire(at), "NextFire()")
}

func TestSyncTaskRunsWhatWasAskedOfIt(t *testing.T) {
	t.Parallel()

	synchronizer := &fakeSynchronizer{result: syncservice.Result{Outcome: syncservice.OutcomeSucceeded}}
	definition := definitionNamed(t, inventoryTasks(synchronizer, liveSettings(t), allEnabled, twoTargets, true), taskSyncSource)

	result := definition.Run.Run(t.Context(), task.Invocation{Task: taskSyncSource, Trigger: task.TriggerSchedule})
	assert.Equal(t, task.Succeeded, result.Outcome, "outcome")
	assert.Equal(t, []syncservice.Phase{syncservice.PhaseSource}, synchronizer.phases, "phases run")
}

func TestSyncSurfaceReportsActivityFromBothHalves(t *testing.T) {
	t.Parallel()

	due := time.Date(2026, time.August, 30, 9, 5, 0, 0, time.UTC)
	starter := &fakeStarter{holding: true, firstRunAt: due, held: true}
	reporter := &fakeSyncReporter{phase: syncservice.PhaseTargets, incomplete: 3}
	surface := syncSurface(starter, reporter, nil)

	assert.Equal(t, httpapi.SyncActivityState{
		StartsAt: due,
		Phase:    httpapi.SyncPhase(syncservice.PhaseTargets),
		Running:  true,
	}, surface.Activity(), "Activity()")
	assert.Equal(t, resourceInventory, starter.askedAbout, "the resource activity was read from")
	assert.Equal(t, 3, surface.SurfaceIncomplete(), "SurfaceIncomplete()")
}

// The wait between two hourly runs is not a run held back: reported as one, it
// hides how the last run ended.
func TestSyncSurfaceReportsNothingUnderWayBetweenScheduledRuns(t *testing.T) {
	t.Parallel()

	manager, err := registerTasks(&countingStore{}, &silentNotifier{}, undecided{}, alwaysOn, []task.Definition{{
		Name: taskSyncSource,
		Run: task.RunnerFunc(func(context.Context, task.Invocation) task.Result {
			return task.Result{Outcome: task.Succeeded}
		}),
		Schedule:     task.Every(func() time.Duration { return time.Hour }),
		InitialDelay: func() time.Duration { return 0 },
	}})
	require.NoError(t, err, "registerTasks()")

	begun := time.Now()
	ctx, cancel := context.WithCancel(t.Context())
	stopped := make(chan struct{})
	go func() { defer close(stopped); manager.Run(ctx) }()
	defer func() { cancel(); <-stopped }()

	require.Eventually(t, func() bool {
		return manager.Tasks()[0].NextRunAt.After(begun.Add(30 * time.Minute))
	}, 5*time.Second, time.Millisecond, "the hourly run was never scheduled")

	surface := syncSurface(manager, &fakeSyncReporter{}, nil)
	assert.Equal(t, httpapi.SyncActivityState{}, surface.Activity(), "Activity() between runs")
}

type started struct {
	name     string
	argument string
}

type fakeStarter struct {
	firstRunAt time.Time
	askedAbout string
	starts     []started
	accept     bool
	holding    bool
	held       bool
}

func (s *fakeStarter) Trigger(_ context.Context, name, argument string) bool {
	if !s.accept {
		return false
	}
	s.starts = append(s.starts, started{name: name, argument: argument})

	return true
}

func (s *fakeStarter) Holding(resource string) bool {
	s.askedAbout = resource

	return s.holding
}

func (s *fakeStarter) FirstRunAt(string) (time.Time, bool) { return s.firstRunAt, s.held }

type fakeSyncReporter struct {
	phase      syncservice.Phase
	incomplete int
}

func (r *fakeSyncReporter) Running() (syncservice.Phase, bool) { return r.phase, r.phase != "" }
func (r *fakeSyncReporter) SurfaceIncomplete() int             { return r.incomplete }

func TestIndexResultSeparatesABuildFromAnUpstreamThatHadNothingNew(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		outcome osmindex.Outcome
		err     error
		want    task.Result
	}{
		"rebuilt": {
			outcome: osmindex.Rebuilt,
			want:    task.Result{Outcome: task.Succeeded},
		},
		"nothing new upstream": {
			outcome: osmindex.Unchanged, want: task.Result{Outcome: task.Unchanged},
		},
		"no region configured": {
			outcome: osmindex.NoRegions, want: task.Result{Outcome: task.NotReady, Detail: detailNoRegions},
		},
		"failed": {
			err: errors.New("extract unreachable"), want: task.Result{Outcome: task.Failed, Detail: detailBuild},
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, test.want, indexResult(test.outcome, test.err), "indexResult()")
		})
	}
}

func TestRegisterTasksRefusesADefinitionTheLayerCannotRun(t *testing.T) {
	t.Parallel()

	_, err := registerTasks(&countingStore{}, &silentNotifier{}, undecided{}, alwaysOn, []task.Definition{{Name: "", Run: nil}})
	require.Error(t, err, "registerTasks()")
}

func TestRegisterTasksNeedsSomewhereToRecord(t *testing.T) {
	t.Parallel()

	_, err := registerTasks(nil, &silentNotifier{}, undecided{}, alwaysOn, nil)
	require.Error(t, err, "registerTasks()")
}

func TestRegisterTasksTakesEveryDefinitionItIsGiven(t *testing.T) {
	t.Parallel()

	definitions := append(inventoryTasks(&fakeSynchronizer{}, liveSettings(t), allEnabled, twoTargets, true),
		surfaceIndexTask(&fakeIndexBuilder{}, liveSettings(t), allEnabled, time.Time{}),
		rideModelCalibrateTask(&fakeRideCorpus{}, &fakeCoefficients{}, allEnabled, calibrationClock))

	manager, err := registerTasks(&countingStore{}, &silentNotifier{}, undecided{}, alwaysOn, definitions)
	require.NoError(t, err, "registerTasks()")
	for _, definition := range definitions {
		_, known := manager.NextRunAt(definition.Name)
		assert.False(t, known, definition.Name+" is holding a first run before anything started")
	}
}

func TestIndexResultTreatsAnUnknownOutcomeAsAFailure(t *testing.T) {
	t.Parallel()

	assert.Equal(t,
		task.Result{Outcome: task.Failed, Detail: detailBuild},
		indexResult("invented", nil),
		"indexResult()",
	)
}

type countingStore struct{ runs int }

func (s *countingStore) RecordTaskRun(
	context.Context, string, string, string, time.Time, time.Time, string, string, string, int,
) error {
	s.runs++

	return nil
}

func (*countingStore) LastTaskOutcome(context.Context, string, string) (outcome string, found bool, err error) {
	return "", false, nil
}

func (*countingStore) LastTaskSuccess(context.Context, string, string) (finishedAt time.Time, found bool, err error) {
	return time.Time{}, false, nil
}

func (*countingStore) TaskFaultStreak(
	context.Context, string, string,
) (faults int, lastAt time.Time, err error) {
	return 0, time.Time{}, nil
}

func (*countingStore) LastFailureNotification(context.Context, string) (time.Time, bool, error) {
	return time.Time{}, false, nil
}

func (*countingStore) RecordFailureNotification(context.Context, string, time.Time) error { return nil }

// Classification follows the read and the rebuild alike, because each on its
// own leaves stages wanting it.
func TestTheGraphDeclaresWhatFollowsEveryRead(t *testing.T) {
	t.Parallel()

	definitions := append(
		inventoryTasks(&fakeSynchronizer{}, liveSettings(t), allEnabled, twoTargets, true),
		surfaceIndexTask(&fakeIndexBuilder{}, liveSettings(t), allEnabled, time.Time{}),
	)

	targets := definitionNamed(t, definitions, taskSyncTarget)
	assert.Equal(t, []string{taskSyncSource}, targets.Follows, "what the targets follow")

	annotate := definitionNamed(t, definitions, taskSurfaceAnnotate)
	assert.Equal(t, []string{taskSyncSource, taskSyncPlan, taskSurfaceIndex}, annotate.Follows,
		"what classification follows")

	predict := definitionNamed(t, definitions, taskRideModelPredict)
	assert.Equal(t, []string{taskSyncSource, taskSyncPlan, taskRideModelCalibrate}, predict.Follows,
		"what prediction follows")
}

func alwaysOn() bool { return true }

type silentNotifier struct{}

func (*silentNotifier) Notify(context.Context, *task.Announcement) error { return nil }

// undecided stands in for an operator who has ruled on nothing.
type undecided struct{}

func (undecided) Wanted(context.Context, string, task.Detail) (enabled, decided bool) {
	return false, false
}

// A task added to the layer appears without anybody writing an endpoint for it.
func TestTaskSurfaceListsWhatTheManagerRegisters(t *testing.T) {
	t.Parallel()

	manager, err := registerTasks(
		&countingStore{}, &silentNotifier{}, undecided{}, alwaysOn,
		[]task.Definition{
			{
				Name:         "scheduled",
				Run:          task.RunnerFunc(func(context.Context, task.Invocation) task.Result { return task.Result{Outcome: task.Succeeded} }),
				Schedule:     task.Every(func() time.Duration { return time.Hour }),
				InitialDelay: func() time.Duration { return time.Minute },
			},
			{
				Name: "asked for",
				Run:  task.RunnerFunc(func(context.Context, task.Invocation) task.Result { return task.Result{Outcome: task.Succeeded} }),
			},
		},
	)
	require.NoError(t, err, "registerTasks()")

	surface := taskSurface{ctx: t.Context(), manager: manager}
	listed := surface.Registered()

	require.Len(t, listed, 2, "listed tasks")
	assert.Equal(t, "scheduled", listed[0].Name, "the first task")
	assert.True(t, listed[0].Scheduled, "a scheduled task did not read as one")
	assert.Equal(t, "asked for", listed[1].Name, "the second task")
	assert.False(t, listed[1].Scheduled, "a task nothing schedules read as scheduled")
}

func TestTaskSurfaceRunsThroughTheManager(t *testing.T) {
	t.Parallel()

	ran := make(chan task.Invocation, 1)
	manager, err := registerTasks(
		&countingStore{}, &silentNotifier{}, undecided{}, alwaysOn,
		[]task.Definition{{
			Name: "sync:target",
			Run: task.RunnerFunc(func(_ context.Context, invocation task.Invocation) task.Result {
				ran <- invocation

				return task.Result{Outcome: task.Succeeded}
			}),
		}},
	)
	require.NoError(t, err, "registerTasks()")

	surface := taskSurface{ctx: t.Context(), manager: manager}
	require.True(t, surface.Run("sync:target", "rider-a"), "Run()")
	manager.Wait()

	invocation := <-ran
	assert.Equal(t, "rider-a", invocation.Argument, "the argument reached the runner")
	assert.Equal(t, task.TriggerManual, invocation.Trigger, "an operator's attempt was not recorded as one")

	assert.False(t, surface.Run("invented", ""), "a name nothing registers was accepted")
}

func TestTaskSurfaceRunsUnderTheServiceContext(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		stopService bool
		wantErr     bool
	}{
		"while the service runs": {},
		"once the service stops": {stopService: true, wantErr: true},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			started := make(chan struct{})
			observed := make(chan error, 1)
			manager, err := registerTasks(
				&countingStore{}, &silentNotifier{}, undecided{}, alwaysOn,
				[]task.Definition{{
					Name: "slow",
					Run: task.RunnerFunc(func(ctx context.Context, _ task.Invocation) task.Result {
						close(started)
						select {
						case <-ctx.Done():
						case <-time.After(50 * time.Millisecond):
						}
						observed <- ctx.Err()

						return task.Result{Outcome: task.Succeeded}
					}),
				}},
			)
			require.NoError(t, err, "registerTasks()")

			service, stopService := context.WithCancel(t.Context())
			defer stopService()
			require.True(t, taskSurface{ctx: service, manager: manager}.Run("slow", ""), "Run()")

			<-started
			if test.stopService {
				stopService()
			}
			manager.Wait()

			if test.wantErr {
				assert.Error(t, <-observed, "the attempt outlived the service that started it")

				return
			}
			assert.NoError(t, <-observed, "the attempt was cancelled while the service was still running")
		})
	}
}

// allEnabled is a service where nobody has switched anything off.
func allEnabled(string) func() bool { return func() bool { return true } }

// twoTargets is a service configured with two destination slots.
func twoTargets() []string { return []string{"rider-a", "rider-b"} }

func TestTaskSurfaceSwitchesATaskAndReportsIt(t *testing.T) {
	t.Parallel()

	store := testStore(t, t.TempDir())
	switches, err := newTaskSwitches(t.Context(), store)
	require.NoError(t, err, "newTaskSwitches()")
	manager, err := registerTasks(
		&countingStore{}, &silentNotifier{}, undecided{}, alwaysOn,
		[]task.Definition{{Name: "sync:target", Run: task.RunnerFunc(func(context.Context, task.Invocation) task.Result {
			return task.Result{Outcome: task.Succeeded}
		})}},
	)
	require.NoError(t, err, "registerTasks()")
	surface := taskSurface{ctx: t.Context(), manager: manager, switches: switches}

	require.True(t, surface.Registered()[0].Enabled, "a task nobody ruled on read as switched off")
	require.NoError(t, surface.Schedule(t.Context(), "sync:target", false), "Schedule()")
	assert.False(t, surface.Registered()[0].Enabled, "the switch did not reach the list")
}

func TestTaskSurfaceRefusesToSwitchWithoutASchedule(t *testing.T) {
	t.Parallel()

	manager, err := registerTasks(&countingStore{}, &silentNotifier{}, undecided{}, alwaysOn, nil)
	require.NoError(t, err, "registerTasks()")
	surface := taskSurface{ctx: t.Context(), manager: manager}

	assert.NotPanics(t, func() { _ = surface.Registered() }, "listing without a schedule panicked")
	require.Error(t, surface.Schedule(t.Context(), "sync:target", false), "Schedule() without a schedule")
}

func TestTheReadTakesOneLibraryOrEveryOne(t *testing.T) {
	t.Parallel()

	synchronizer := &fakeSynchronizer{result: syncservice.Result{Outcome: syncservice.OutcomeSucceeded}}
	definition := definitionNamed(t, inventoryTasks(synchronizer, liveSettings(t), allEnabled, twoTargets, true), taskSyncSource)

	definition.Run.Run(t.Context(), task.Invocation{Task: taskSyncSource})
	assert.Equal(t, []syncservice.Phase{syncservice.PhaseSource}, synchronizer.phases, "phases run")
	assert.Empty(t, synchronizer.providers, "reading everything named a library")

	definition.Run.Run(t.Context(), task.Invocation{
		Task: taskSyncSource, Argument: string(route.ProviderKomoot),
	})
	assert.Equal(t, []route.Provider{route.ProviderKomoot}, synchronizer.providers, "the library read")
}

// Polling a rider's activities reads their Wahoo account but writes only
// activity rows, so it holds its own resource and runs beside a reconciliation.
func TestActivityPollTaskHoldsOnlyTheActivities(t *testing.T) {
	t.Parallel()

	poller := &fakePoller{results: map[string]activity.Result{"rider-a": {Outcome: activity.Polled, Stored: 2}}}
	definition := activityPollTask(poller, allEnabled, func() []string { return []string{"rider-a"} })

	assert.Equal(t, taskActivityPoll, definition.Name, "name")
	assert.True(t, definition.ParkWhenHeld, "a held run must wait for the activities, not be dropped")
	assert.Equal(t,
		[]task.Resource{{Name: resourceActivities, Exclusive: true}},
		definition.Resources(""),
		"resources",
	)
	assert.Equal(t, []string{"rider-a"}, definition.FanOut(), "fan-out")
	assert.Equal(t, activityPollInterval, definition.InitialDelay(), "InitialDelay()")
	at := time.Date(2026, time.August, 30, 9, 0, 0, 0, time.UTC)
	assert.Equal(t, at.Add(activityPollInterval), definition.Schedule.NextFire(at), "NextFire()")

	result := definition.Run.Run(t.Context(), task.Invocation{Task: taskActivityPoll, Argument: "rider-a"})
	assert.Equal(t, task.Succeeded, result.Outcome, "outcome")
	assert.Equal(t, []string{"rider-a"}, poller.polled, "polled")
}

// The Zwift poll writes the same activity rows the Wahoo one does, and removes
// the head unit's copy of a ride it stores, so it holds the same resource.
func TestZwiftPollTaskHoldsTheActivitiesExclusively(t *testing.T) {
	t.Parallel()

	poller := &fakePoller{results: map[string]activity.Result{"rider-a": {Outcome: activity.Polled, Stored: 1}}}
	definition := zwiftPollTask(poller, allEnabled, func() []string { return []string{"rider-a"} })

	assert.Equal(t, taskZwiftPoll, definition.Name, "name")
	assert.True(t, definition.ParkWhenHeld, "a held run must wait for the activities, not be dropped")
	assert.Equal(t,
		[]task.Resource{{Name: resourceActivities, Exclusive: true}},
		definition.Resources(""),
		"resources",
	)
	assert.Equal(t, []string{"rider-a"}, definition.FanOut(), "fan-out")
	assert.Equal(t, zwiftPollInterval, definition.InitialDelay(), "InitialDelay()")
	at := time.Date(2026, time.August, 30, 9, 0, 0, 0, time.UTC)
	assert.Equal(t, at.Add(zwiftPollInterval), definition.Schedule.NextFire(at), "NextFire()")

	result := definition.Run.Run(t.Context(), task.Invocation{Task: taskZwiftPoll, Argument: "rider-a"})
	assert.Equal(t, task.Succeeded, result.Outcome, "outcome")
	assert.Equal(t, []string{"rider-a"}, poller.polled, "polled")
}

// No argument is every slot, exactly as the Wahoo poll's is.
func TestZwiftPollTaskWithoutAnArgumentPollsEveryTarget(t *testing.T) {
	t.Parallel()

	poller := &fakePoller{results: map[string]activity.Result{
		"rider-a": {Outcome: activity.Polled},
		"rider-b": {Outcome: activity.NotReady},
	}}
	definition := zwiftPollTask(poller, allEnabled, func() []string { return []string{"rider-a", "rider-b"} })

	result := definition.Run.Run(t.Context(), task.Invocation{Task: taskZwiftPoll})
	assert.Equal(t, task.Succeeded, result.Outcome, "outcome")
	assert.Equal(t, []string{"rider-a", "rider-b"}, poller.polled, "every slot was polled")
}

// A rider who has entered no Zwift credentials is skipped rather than failed.
func TestZwiftPollTaskReportsARiderWithNoCredentialsAsNotReady(t *testing.T) {
	t.Parallel()

	poller := &fakePoller{results: map[string]activity.Result{"rider-a": {Outcome: activity.NotReady}}}
	definition := zwiftPollTask(poller, allEnabled, func() []string { return []string{"rider-a"} })

	result := definition.Run.Run(t.Context(), task.Invocation{Task: taskZwiftPoll, Argument: "rider-a"})
	assert.Equal(t, task.NotReady, result.Outcome, "outcome")
}

// No argument is every slot, and one slot's failure neither hides the others nor
// is hidden by them.
func TestActivityPollTaskWithoutAnArgumentPollsEveryTarget(t *testing.T) {
	t.Parallel()

	poller := &fakePoller{results: map[string]activity.Result{
		"rider-a": {Outcome: activity.Polled},
		"rider-b": {Outcome: activity.Failed, Failure: activity.FailureUpstream},
		"rider-c": {Outcome: activity.Unchanged},
	}}
	definition := activityPollTask(poller, allEnabled, func() []string { return []string{"rider-a", "rider-b", "rider-c"} })

	result := definition.Run.Run(t.Context(), task.Invocation{Task: taskActivityPoll})
	assert.Equal(t, task.Failed, result.Outcome, "outcome")
	assert.Equal(t, detailActivityUpstream, result.Detail, "detail")
	assert.Equal(t, []string{"rider-a", "rider-b", "rider-c"}, poller.polled, "every slot was polled")
}

// One slot's skip is reported whichever side of a clean success it polled on.
func TestActivityPollTaskReportsASkipAcrossEverySlot(t *testing.T) {
	t.Parallel()

	for _, order := range [][]string{{"rider-a", "rider-b"}, {"rider-b", "rider-a"}} {
		poller := &fakePoller{results: map[string]activity.Result{
			"rider-a": {Outcome: activity.Polled},
			"rider-b": {Outcome: activity.Polled, Skipped: 1},
		}}
		definition := activityPollTask(poller, allEnabled, func() []string { return order })

		result := definition.Run.Run(t.Context(), task.Invocation{Task: taskActivityPoll})
		assert.Equal(t, task.Result{Outcome: task.Succeeded, Detail: detailActivitySkipped}, result, "%v", order)
	}
}

// With nothing connected there is nothing to poll, which is not a failure.
func TestActivityPollTaskWithoutATargetIsNotReady(t *testing.T) {
	t.Parallel()

	definition := activityPollTask(&fakePoller{}, allEnabled, func() []string { return nil })

	result := definition.Run.Run(t.Context(), task.Invocation{Task: taskActivityPoll})
	assert.Equal(t, task.NotReady, result.Outcome, "outcome")
}

func TestActivityResultCarriesEveryOutcomeAcross(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		want    task.Outcome
		detail  task.Detail
		failure activity.Failure
		outcome activity.Outcome
		skipped int
	}{
		"polled":        {want: task.Succeeded, outcome: activity.Polled},
		"skipped":       {want: task.Succeeded, detail: detailActivitySkipped, outcome: activity.Polled, skipped: 1},
		"unchanged":     {want: task.Unchanged, outcome: activity.Unchanged},
		"not ready":     {want: task.NotReady, outcome: activity.NotReady},
		"authorization": {want: task.Failed, detail: detailActivityAuthorization, failure: activity.FailureAuthorization},
		"state":         {want: task.Failed, detail: detailActivityState, failure: activity.FailureState},
		"upstream":      {want: task.Failed, detail: detailActivityUpstream, failure: activity.FailureUpstream},
		"changed":       {want: task.Failed, detail: "changed", failure: activity.FailureChanged},
		"rejected":      {want: task.Failed, detail: detailActivityRejected, failure: activity.FailureRejected},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			outcome := activity.Result{Outcome: test.outcome, Failure: test.failure, Skipped: test.skipped}
			result := activityResult(&outcome)
			assert.Equal(t, test.want, result.Outcome, "outcome")
			assert.Equal(t, test.detail, result.Detail, "detail")
		})
	}
}

type recordedWorkout struct {
	targetID  string
	workoutID int64
}

type fakePoller struct {
	results  map[string]activity.Result
	holds    map[string]bool
	holdErr  error
	polled   []string
	recorded []recordedWorkout
}

func (p *fakePoller) HoldsTrainerCopy(_ context.Context, targetID string) (bool, error) {
	return p.holds[targetID], p.holdErr
}

func (p *fakePoller) Poll(_ context.Context, targetID string) activity.Result {
	p.polled = append(p.polled, targetID)

	return p.results[targetID]
}

func (p *fakePoller) Record(_ context.Context, targetID string, workoutID int64) activity.Result {
	p.recorded = append(p.recorded, recordedWorkout{targetID: targetID, workoutID: workoutID})

	return p.results[targetID]
}

// The webhook's hand-off arrives as one argument and is read back as the slot
// and the workout the receiver wrote.
func TestActivityRecordTaskReadsBackTheHandOff(t *testing.T) {
	t.Parallel()

	poller := &fakePoller{results: map[string]activity.Result{"rider-a": {Outcome: activity.Polled, Stored: 1}}}
	definition := activityRecordTask(poller)

	assert.Equal(t, taskActivityRecord, definition.Name, "name")
	assert.True(t, definition.ParkWhenHeld, "a held run must wait for the activities, not be dropped")
	assert.Equal(t,
		[]task.Resource{{Name: resourceActivities, Exclusive: true}},
		definition.Resources(""),
		"resources",
	)
	assert.Nil(t, definition.Schedule, "a notification is what starts this, not a clock")

	result := definition.Run.Run(t.Context(), task.Invocation{
		Task: taskActivityRecord, Argument: httpapi.ActivityRecordArgument("rider-a", 56519),
	})
	assert.Equal(t, task.Succeeded, result.Outcome, "outcome")
	assert.Equal(t, []recordedWorkout{{targetID: "rider-a", workoutID: 56519}}, poller.recorded, "recorded")
}

// An argument no receiver wrote names no workout to read, and is a failure with
// its own word rather than a read of something else.
func TestActivityRecordTaskRefusesAMalformedArgument(t *testing.T) {
	t.Parallel()

	for _, argument := range []string{"", "rider-a", "rider-a/", "/56519", "rider-a/0", "rider-a/soon"} {
		t.Run(argument, func(t *testing.T) {
			t.Parallel()

			poller := &fakePoller{}
			result := activityRecordTask(poller).Run.Run(t.Context(), task.Invocation{
				Task: taskActivityRecord, Argument: argument,
			})

			assert.Equal(t, task.Result{Outcome: task.Failed, Detail: detailActivityArgument}, result)
			assert.Empty(t, poller.recorded, "a malformed argument reached the poller")
		})
	}
}

// A slot holding a separator still names itself: the workout id is what follows
// the last one.
func TestActivityRecordArgumentSurvivesASlotWithASeparator(t *testing.T) {
	t.Parallel()

	targetID, workoutID, ok := parseActivityRecordArgument(httpapi.ActivityRecordArgument("auth0|a/b", 7))

	require.True(t, ok)
	assert.Equal(t, "auth0|a/b", targetID)
	assert.Equal(t, int64(7), workoutID)
}

// Calibration reads the same rows an activity poll writes, so it takes the
// activities exclusively rather than the inventory a prediction holds.
func TestRideModelCalibrateTaskHoldsTheActivities(t *testing.T) {
	t.Parallel()

	definition := rideModelCalibrateTask(&fakeRideCorpus{}, &fakeCoefficients{}, allEnabled, calibrationClock)

	assert.Equal(t, taskRideModelCalibrate, definition.Name, "name")
	assert.True(t, definition.ParkWhenHeld, "a held run must wait for the activities, not be dropped")
	assert.Equal(t,
		[]task.Resource{{Name: resourceActivities, Exclusive: true}},
		definition.Resources(""),
		"resources",
	)
	assert.Nil(t, definition.Notify, "a refused fit is not worth waking anybody")
	assert.Equal(t, calibrationInitialDelay, definition.InitialDelay(), "InitialDelay()")
	at := time.Date(2026, time.August, 30, 9, 0, 0, 0, time.UTC)
	assert.Equal(t, at.Add(calibrationInterval), definition.Schedule.NextFire(at), "NextFire()")
}

// A weekly tick refused for a held resource would wait a whole week to try again.
func TestRideModelCalibrateTickHeldBackRunsOnceTheActivitiesAreFree(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		corpus := &fakeRideCorpus{rides: calibrationRides(14)}
		calibration := rideModelCalibrateTask(corpus, &fakeCoefficients{}, allEnabled, calibrationClock)
		holder := task.Definition{
			Name:      "holder",
			Resources: calibration.Resources,
			Run: task.RunnerFunc(func(context.Context, task.Invocation) task.Result {
				time.Sleep(calibrationInitialDelay + time.Minute)
				assert.Empty(t, corpus.stored, "a calibration ran while the activities were held")

				return task.Result{Outcome: task.Succeeded}
			}),
		}
		manager, err := registerTasks(
			&countingStore{}, &silentNotifier{}, undecided{}, alwaysOn, []task.Definition{holder, calibration},
		)
		require.NoError(t, err, "registerTasks()")
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		require.True(t, manager.Trigger(ctx, "holder", ""), "Trigger(holder)")
		go manager.Run(ctx)

		time.Sleep(calibrationInitialDelay + 2*time.Minute)
		synctest.Wait()
		assert.Len(t, corpus.stored, 1, "the held calibration never ran")
	})
}

func TestRideModelCalibrateStoresAFittedPairAndReloadsThePredictor(t *testing.T) {
	t.Parallel()

	corpus := &fakeRideCorpus{rides: calibrationRides(14)}
	model := &fakeCoefficients{inForce: "an-older-pair"}
	definition := rideModelCalibrateTask(corpus, model, allEnabled, calibrationClock)

	result := definition.Run.Run(t.Context(), task.Invocation{Task: taskRideModelCalibrate})
	assert.Equal(t, task.Succeeded, result.Outcome, "outcome")
	require.Len(t, corpus.stored, 1, "stored pairs")
	assert.InDelta(t, 150.0, corpus.stored[0].SecondsPerKM, 1e-6, "seconds per km")
	assert.Equal(t, 1, model.reloads, "reloads")
	assert.Equal(t, []time.Time{calibrationClock().AddDate(0, -ridemodel.TrainingWindowMonths, 0)}, corpus.read,
		"a corpus that fills its window is read once, bounded to it")
	assert.Equal(t, [][]int{wahoo.OutdoorHumanPoweredWorkoutTypes()}, corpus.readTypes,
		"an indoor or motor-assisted ride prices no outdoor pace, so the fit never reads one")
}

// A rider whose last year is thin is fit from further back rather than never,
// so the window being too thin costs a second read instead of the calibration.
func TestRideModelCalibrateReadsPastTheWindowWhenItIsThin(t *testing.T) {
	t.Parallel()

	rides := calibrationRides(14)
	for index := range rides[:10] {
		rides[index].StartedAt = rides[index].StartedAt.AddDate(-2, 0, 0)
	}
	corpus := &fakeRideCorpus{rides: rides}
	model := &fakeCoefficients{inForce: "an-older-pair"}
	definition := rideModelCalibrateTask(corpus, model, allEnabled, calibrationClock)

	result := definition.Run.Run(t.Context(), task.Invocation{Task: taskRideModelCalibrate})
	assert.Equal(t, task.Succeeded, result.Outcome, "outcome")
	require.Len(t, corpus.read, 2, "the window was not read before all history")
	assert.True(t, corpus.read[1].IsZero(), "the second read is not bounded")
	require.Len(t, corpus.stored, 1, "stored pairs")
	assert.Equal(t, ridemodel.MinRides, corpus.stored[0].EvaluatedRides, "evaluated rides")
	assert.Greater(t, corpus.stored[0].TrainingWindowMonths, ridemodel.TrainingWindowMonths,
		"the stored window states the reach the fit really needed")
}

// The pair already in force is the pair predictions are cached against, so
// refitting it must not be recorded as a change.
func TestRideModelCalibrateLeavesAnUnchangedPairAlone(t *testing.T) {
	t.Parallel()

	fitted, err := ridemodel.Fit(calibrationRides(14), calibrationClock())
	require.NoError(t, err, "Fit()")

	corpus := &fakeRideCorpus{rides: calibrationRides(14)}
	model := &fakeCoefficients{inForce: fitted.Fingerprint}
	definition := rideModelCalibrateTask(corpus, model, allEnabled, calibrationClock)

	result := definition.Run.Run(t.Context(), task.Invocation{Task: taskRideModelCalibrate})
	assert.Equal(t, task.Unchanged, result.Outcome, "outcome")
	assert.Empty(t, corpus.stored, "stored pairs")
	assert.Equal(t, 0, model.reloads, "reloads")
}

func TestRideModelCalibrateReportsWhyItDeclined(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		corpus  *fakeRideCorpus
		detail  task.Detail
		outcome task.Outcome
	}{
		"too few rides": {
			corpus:  &fakeRideCorpus{rides: calibrationRides(ridemodel.MinRides - 1)},
			outcome: task.NotReady, detail: detailTooFewRides,
		},
		"degenerate": {
			corpus:  &fakeRideCorpus{rides: flatRides(14)},
			outcome: task.NotReady, detail: detailDegenerate,
		},
		"unreadable corpus": {
			corpus:  &fakeRideCorpus{readErr: errors.New("no")},
			outcome: task.Failed, detail: detailModelState,
		},
		"corpus unreadable past the window": {
			corpus: &fakeRideCorpus{
				rides: calibrationRides(ridemodel.MinRides - 1), pastWindowErr: errors.New("no"),
			},
			outcome: task.Failed, detail: detailModelState,
		},
		"unwritable corpus": {
			corpus:  &fakeRideCorpus{rides: calibrationRides(14), storeErr: errors.New("no")},
			outcome: task.Failed, detail: detailModelState,
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			model := &fakeCoefficients{inForce: "an-older-pair"}
			definition := rideModelCalibrateTask(test.corpus, model, allEnabled, calibrationClock)

			result := definition.Run.Run(t.Context(), task.Invocation{Task: taskRideModelCalibrate})
			assert.Equal(t, test.outcome, result.Outcome, "outcome")
			assert.Equal(t, test.detail, result.Detail, "detail")
			assert.Equal(t, 0, model.reloads, "nothing is reloaded without a stored pair")
		})
	}
}

// A pair stored but never loaded would leave prediction on the old one without
// anything saying so, so the reload's failure is the task's.
func TestRideModelCalibrateFailsWhenThePredictorCannotBeReloaded(t *testing.T) {
	t.Parallel()

	corpus := &fakeRideCorpus{rides: calibrationRides(14)}
	model := &fakeCoefficients{inForce: "an-older-pair", reloadErr: errors.New("no")}
	definition := rideModelCalibrateTask(corpus, model, allEnabled, calibrationClock)

	result := definition.Run.Run(t.Context(), task.Invocation{Task: taskRideModelCalibrate})
	assert.Equal(t, task.Failed, result.Outcome, "outcome")
	assert.Equal(t, detailModelState, result.Detail, "detail")
	assert.Len(t, corpus.stored, 1, "the pair was stored before the reload failed")
}

func calibrationClock() time.Time {
	return time.Date(2026, time.September, 5, 12, 0, 0, 0, time.UTC)
}

// calibrationRides are rides whose moving time is exactly 150 s/km and 4 s per
// ascent metre, so a stored pair can be checked against known values.
func calibrationRides(count int) []ridemodel.Ride {
	rides := make([]ridemodel.Ride, 0, count)
	for index := range count {
		distance := float64(20_000 + 3_000*index)
		ascent := float64(100 + 90*(count-index))
		rides = append(rides, ridemodel.Ride{
			StartedAt:      calibrationClock().AddDate(0, 0, -count+index),
			DistanceMetres: distance,
			AscentMetres:   ascent,
			MovingSeconds:  150*(distance/1000) + 4*ascent,
		})
	}

	return rides
}

func flatRides(count int) []ridemodel.Ride {
	rides := calibrationRides(count)
	for index := range rides {
		rides[index].MovingSeconds -= 4 * rides[index].AscentMetres
		rides[index].AscentMetres = 0
	}

	return rides
}

type fakeRideCorpus struct {
	readErr       error
	pastWindowErr error
	storeErr      error
	rides         []ridemodel.Ride
	read          []time.Time
	readTypes     [][]int
	stored        []ridemodel.Coefficients
}

// The bound is honoured rather than recorded only, so a calibration that reads
// past its own window is the reason a thin corpus still fits.
func (c *fakeRideCorpus) ActivityRides(
	_ context.Context, since time.Time, workoutTypeIDs []int,
) ([]ridemodel.Ride, error) {
	c.read = append(c.read, since)
	c.readTypes = append(c.readTypes, workoutTypeIDs)
	if c.readErr != nil {
		return nil, c.readErr
	}
	if len(c.read) > 1 && c.pastWindowErr != nil {
		return nil, c.pastWindowErr
	}
	rides := make([]ridemodel.Ride, 0, len(c.rides))
	for _, ride := range c.rides {
		if !ride.StartedAt.Before(since) {
			rides = append(rides, ride)
		}
	}

	return rides, nil
}

//nolint:gocritic // value param: matches the store's own signature.
func (c *fakeRideCorpus) StoreRideModelCoefficients(
	_ context.Context, coefficients ridemodel.Coefficients, _ time.Time,
) error {
	if c.storeErr != nil {
		return c.storeErr
	}
	c.stored = append(c.stored, coefficients)

	return nil
}

type fakeCoefficients struct {
	reloadErr error
	inForce   string
	reloads   int
}

func (c *fakeCoefficients) fingerprint() string { return c.inForce }

func (c *fakeCoefficients) reload(context.Context) error {
	if c.reloadErr != nil {
		return c.reloadErr
	}
	c.reloads++

	return nil
}

// fakeDeriver records which slots a derivation was asked about and what each
// one came to.
type fakeDeriver struct {
	results map[string]activity.Result
	derived []string
}

func (d *fakeDeriver) Derive(_ context.Context, targetID string) activity.Result {
	d.derived = append(d.derived, targetID)

	return d.results[targetID]
}

// The derivation follows every reader of recorded samples and holds the same
// resource, so a ride whose FIT has just landed is derived on the same cycle
// and never while the rows it reads are being written.
func TestActivityDeriveTaskFollowsBothReadersUnderTheSameResource(t *testing.T) {
	t.Parallel()

	deriver := &fakeDeriver{results: map[string]activity.Result{"rider-a": {Outcome: activity.Polled, Derived: 3}}}
	definition := activityDeriveTask(deriver, allEnabled, func() []string { return []string{"rider-a"} })

	assert.Equal(t, taskActivityDerive, definition.Name, "name")
	assert.True(t, definition.ParkWhenHeld, "a held run must wait for the activities, not be dropped")
	assert.ElementsMatch(t,
		[]string{taskActivityPoll, taskActivityRecord, taskZwiftPoll, taskMyWhooshPoll}, definition.Follows, "follows")
	assert.ElementsMatch(t, []string{taskSyncSource, taskSyncPlan}, definition.FollowsChanges, "follows changes")
	assert.Equal(t,
		[]task.Resource{{Name: resourceActivities, Exclusive: true}},
		definition.Resources(""),
		"resources",
	)
	assert.Equal(t, []string{"rider-a"}, definition.FanOut(), "fan-out")
	assert.Equal(t, activityDeriveInitialDelay, definition.InitialDelay(), "InitialDelay()")
	at := time.Date(2026, time.August, 30, 9, 0, 0, 0, time.UTC)
	assert.Equal(t, at.Add(activityDeriveInterval), definition.Schedule.NextFire(at), "NextFire()")

	result := definition.Run.Run(t.Context(), task.Invocation{Task: taskActivityDerive, Argument: "rider-a"})
	assert.Equal(t, task.Succeeded, result.Outcome, "outcome")
	assert.Equal(t, []string{"rider-a"}, deriver.derived, "derived")
}

// The hourly pass is the only thing that reaches a stored history, so an
// operator has to be able to switch it off from the task list like any other.
func TestActivityDeriveTaskReadsItsScheduleSwitch(t *testing.T) {
	t.Parallel()

	definition := activityDeriveTask(
		&fakeDeriver{},
		func(name string) func() bool { return func() bool { return name != taskActivityDerive } },
		func() []string { return nil },
	)

	assert.False(t, definition.Enabled(), "the switch decides whether the schedule may start it")
}

func TestActivityDeriveTaskWithoutAnArgumentDerivesEveryTarget(t *testing.T) {
	t.Parallel()

	deriver := &fakeDeriver{results: map[string]activity.Result{
		"rider-a": {Outcome: activity.Polled},
		"rider-b": {Outcome: activity.Failed, Failure: activity.FailureState},
		"rider-c": {Outcome: activity.Unchanged},
	}}
	definition := activityDeriveTask(
		deriver, allEnabled, func() []string { return []string{"rider-a", "rider-b", "rider-c"} },
	)

	result := definition.Run.Run(t.Context(), task.Invocation{Task: taskActivityDerive})
	assert.Equal(t, task.Failed, result.Outcome, "the most serious thing that happened")
	assert.Equal(t, detailActivityState, result.Detail, "detail")
	assert.Equal(t, []string{"rider-a", "rider-b", "rider-c"}, deriver.derived, "every slot was derived")
}

// A rider who has entered no profile leaves the whole fan-out not ready, which
// is what says "nothing to do yet" rather than "something went wrong".
func TestActivityDeriveTaskIsNotReadyWithNoTargets(t *testing.T) {
	t.Parallel()

	definition := activityDeriveTask(&fakeDeriver{}, allEnabled, func() []string { return nil })

	result := definition.Run.Run(t.Context(), task.Invocation{Task: taskActivityDerive})
	assert.Equal(t, task.NotReady, result.Outcome)
}

// A recorded ride asks for a Zwift poll, which reads Zwift only for a target
// still holding a head unit's indoor ride; the schedule polls regardless.
func TestZwiftPollTaskFollowsARecordedRideOnlyForAHeldRide(t *testing.T) {
	t.Parallel()

	poller := &fakePoller{
		results: map[string]activity.Result{"rider-a": {Outcome: activity.Polled}, "rider-b": {Outcome: activity.Polled}},
		holds:   map[string]bool{"rider-a": true},
	}
	definition := zwiftPollTask(poller, allEnabled, twoTargets)
	assert.Equal(t, []string{taskActivityRecord}, definition.Follows, "follows")

	chained := func(argument string) task.Result {
		return definition.Run.Run(t.Context(), task.Invocation{Task: taskZwiftPoll, Argument: argument, Trigger: task.TriggerChain})
	}
	assert.Equal(t, task.Succeeded, chained("rider-a").Outcome, "a held ride")
	assert.Equal(t, task.Unchanged, chained("rider-b").Outcome, "nothing held")
	assert.Equal(t, []string{"rider-a"}, poller.polled, "only the held target reached Zwift")

	scheduled := definition.Run.Run(t.Context(), task.Invocation{Task: taskZwiftPoll, Argument: "rider-b", Trigger: task.TriggerSchedule})
	assert.Equal(t, task.Succeeded, scheduled.Outcome, "the schedule polls regardless")

	poller.holdErr = errors.New("unreadable")
	assert.Equal(t, task.Result{Outcome: task.Failed, Detail: detailActivityState}, chained("rider-a"))
}

// The MyWhoosh poll runs on the Zwift one's terms, under its own name.
func TestMyWhooshPollTaskFollowsARecordedRideOnlyForAHeldRide(t *testing.T) {
	t.Parallel()

	poller := &fakePoller{
		results: map[string]activity.Result{"rider-a": {Outcome: activity.Polled}, "rider-b": {Outcome: activity.Polled}},
		holds:   map[string]bool{"rider-a": true},
	}
	definition := myWhooshPollTask(poller, allEnabled, twoTargets)
	assert.Equal(t, taskMyWhooshPoll, definition.Name, "name")
	assert.Equal(t, []string{taskActivityRecord}, definition.Follows, "follows")
	assert.Equal(t, []task.Resource{{Name: resourceActivities, Exclusive: true}}, definition.Resources(""), "resources")
	at := time.Date(2026, time.August, 30, 9, 0, 0, 0, time.UTC)
	assert.Equal(t, at.Add(myWhooshPollInterval), definition.Schedule.NextFire(at), "NextFire()")
	assert.Equal(t, myWhooshPollInterval, definition.InitialDelay(), "InitialDelay()")

	for _, target := range twoTargets() {
		definition.Run.Run(t.Context(), task.Invocation{Task: taskMyWhooshPoll, Argument: target, Trigger: task.TriggerChain})
	}
	assert.Equal(t, []string{"rider-a"}, poller.polled, "only the held target reached MyWhoosh")
}

type fakeAnalyser struct {
	results  map[string]activity.Result
	analysed []string
}

func (a *fakeAnalyser) Reanalyse(_ context.Context, targetID string, workoutID int64) activity.Result {
	a.analysed = append(a.analysed, targetID+"/"+strconv.FormatInt(workoutID, 10))

	return a.results[targetID]
}

func (a *fakeAnalyser) Analyse(_ context.Context, targetID string) activity.Result {
	a.analysed = append(a.analysed, targetID)

	return a.results[targetID]
}

func TestActivityAnalyseTaskFollowsDeriveUnderTheSameResource(t *testing.T) {
	t.Parallel()

	analyser := &fakeAnalyser{results: map[string]activity.Result{
		"rider-a": {Outcome: activity.Polled, Analysed: 1},
		"rider-b": {Outcome: activity.Failed, Failure: activity.FailureAllowance},
	}}
	definition := activityAnalyseTask(analyser, allEnabled, twoTargets)

	assert.Equal(t, taskActivityAnalyse, definition.Name, "name")
	assert.True(t, definition.ParkWhenHeld, "a held run must wait for the activities, not be dropped")
	assert.Equal(t, []string{taskActivityDerive}, definition.Follows, "follows")
	assert.Equal(t, []task.Resource{{Name: resourceActivities, Exclusive: true}}, definition.Resources(""), "resources")
	assert.Equal(t, twoTargets(), definition.FanOut(), "fan-out")
	assert.Equal(t, activityAnalyseInitialDelay, definition.InitialDelay(), "InitialDelay()")
	at := time.Date(2026, time.September, 13, 9, 0, 0, 0, time.UTC)
	assert.Equal(t, at.Add(activityAnalyseInterval), definition.Schedule.NextFire(at), "NextFire()")
	require.NotNil(t, definition.Notify, "Notify")
	assert.Subset(t, definition.Notify.Alerts, []task.Detail{"token", "allowance", "executable", "unusable"}, "alerts")

	one := definition.Run.Run(t.Context(), task.Invocation{Task: taskActivityAnalyse, Argument: "rider-a"})
	assert.Equal(t, task.Succeeded, one.Outcome, "one target")
	every := definition.Run.Run(t.Context(), task.Invocation{Task: taskActivityAnalyse})
	assert.Equal(t, task.Result{Outcome: task.Failed, Detail: "allowance"}, every, "the worst target is reported")
	assert.Equal(t, []string{"rider-a", "rider-a", "rider-b"}, analyser.analysed)
}

// An alert is offered only for what its task can report: reading the library
// never reaches Wahoo, and an index with no region to build is not a fault.
func TestTasksDeclareOnlyAlertsTheyCanRaise(t *testing.T) {
	t.Parallel()

	definitions := append(inventoryTasks(&fakeSynchronizer{}, liveSettings(t), allEnabled, twoTargets, true),
		surfaceIndexTask(&fakeIndexBuilder{}, liveSettings(t), allEnabled, time.Time{}))
	declared := make(map[string][]task.Detail)
	for index := range definitions {
		if definitions[index].Notify != nil {
			declared[definitions[index].Name] = definitions[index].Notify.Alerts
		}
	}

	assert.Equal(t, map[string][]task.Detail{
		taskSyncSource: {"succeeded", "recovered", "state", "source", "empty_source", "stale"},
		taskSyncTarget: {
			"succeeded", "recovered", "state", "authorization", "destination", "course", "deletion_limit",
		},
		taskSyncClear: {"succeeded", "recovered", "state", "authorization", "destination"},
		taskSyncPlan: {
			"succeeded", "recovered", "state", "source", "authorization", "destination", "course", "deletion_limit",
		},
		taskSurfaceIndex: {"build"},
	}, declared, "declared alerts")
}

// The analysis and its edge are registered together or not at all, and the
// activity graph resolves either way beside the library writers it follows.
func TestTheActivityGraphResolvesWithAndWithoutTheAnalysis(t *testing.T) {
	t.Parallel()

	activities := func() []task.Definition {
		poller := &fakePoller{}
		return append(inventoryTasks(&fakeSynchronizer{}, liveSettings(t), allEnabled, twoTargets, true),
			surfaceIndexTask(&fakeIndexBuilder{}, liveSettings(t), allEnabled, time.Time{}),
			activityPollTask(poller, allEnabled, twoTargets),
			activityRecordTask(poller),
			zwiftPollTask(poller, allEnabled, twoTargets),
			myWhooshPollTask(poller, allEnabled, twoTargets),
			activityDeriveTask(&fakeDeriver{}, allEnabled, twoTargets),
			rideModelCalibrateTask(&fakeRideCorpus{}, &fakeCoefficients{}, allEnabled, calibrationClock),
		)
	}
	_, err := registerTasks(&countingStore{}, &silentNotifier{}, undecided{}, alwaysOn, activities())
	require.NoError(t, err, "without the analysis")
	_, err = registerTasks(&countingStore{}, &silentNotifier{}, undecided{}, alwaysOn,
		append(activities(), activityAnalyseTask(&fakeAnalyser{}, allEnabled, twoTargets)))
	assert.NoError(t, err, "with the analysis")
}

// Targets share one key: a run over all of them stops at a failure the next
// target would only meet again, but not at one target's own.
func TestActivityAnalyseTaskStopsEveryTargetAtASharedFailure(t *testing.T) {
	t.Parallel()

	three := func() []string { return []string{"rider-a", "rider-b", "rider-c"} }
	shared := &fakeAnalyser{results: map[string]activity.Result{
		"rider-a": {Outcome: activity.Failed, Failure: activity.FailureAllowance},
	}}
	activityAnalyseTask(shared, allEnabled, three).Run.Run(t.Context(), task.Invocation{Task: taskActivityAnalyse})
	assert.Equal(t, []string{"rider-a"}, shared.analysed)

	after := &fakeAnalyser{results: map[string]activity.Result{
		"rider-a": {Outcome: activity.Failed, Failure: activity.FailureState},
		"rider-b": {Outcome: activity.Failed, Failure: activity.FailureAllowance},
	}}
	result := activityAnalyseTask(after, allEnabled, three).Run.Run(t.Context(), task.Invocation{Task: taskActivityAnalyse})
	assert.Equal(t, task.Detail("allowance"), result.Detail, "the failure that ended the run is the one reported")

	local := &fakeAnalyser{results: map[string]activity.Result{
		"rider-a": {Outcome: activity.Failed, Failure: activity.FailureState},
		"rider-b": {Outcome: activity.Failed, Failure: activity.FailureUnusable},
		"rider-c": {Outcome: activity.Unchanged},
	}}
	activityAnalyseTask(local, allEnabled, three).Run.Run(t.Context(), task.Invocation{Task: taskActivityAnalyse})
	assert.Equal(t, []string{"rider-a", "rider-b", "rider-c"}, local.analysed)
}

// The re-analysis is one ride's, named in its argument, under the same resource
// as every other activity task; a malformed argument asks nothing.
func TestActivityReanalyseTaskAsksAboutTheRideItsArgumentNames(t *testing.T) {
	t.Parallel()

	analyser := &fakeAnalyser{results: map[string]activity.Result{"rider-a": {Outcome: activity.Polled, Analysed: 1}}}
	definition := activityReanalyseTask(analyser)

	assert.Equal(t, taskActivityReanalyse, definition.Name, "name")
	assert.Nil(t, definition.Schedule, "only the activity endpoint starts it")
	assert.Equal(t, []task.Resource{{Name: resourceActivities, Exclusive: true}}, definition.Resources(""), "resources")

	result := definition.Run.Run(t.Context(), task.Invocation{Task: taskActivityReanalyse, Argument: "rider-a/42"})
	assert.Equal(t, task.Succeeded, result.Outcome, "outcome")
	assert.Equal(t, []string{"rider-a/42"}, analyser.analysed)

	malformed := definition.Run.Run(t.Context(), task.Invocation{Task: taskActivityReanalyse, Argument: "rider-a"})
	assert.Equal(t, task.Result{Outcome: task.Failed, Detail: detailActivityArgument}, malformed)
	assert.Len(t, analyser.analysed, 1)
}

// Reading the library, writing it to Wahoo and what a route is enriched with
// are what the switches must never reach.
func TestAFeatureSwitchedOffPausesItsOwnTasksAlone(t *testing.T) {
	t.Parallel()

	rides := []string{
		taskActivityPoll, taskActivityRecord, taskZwiftPoll, taskMyWhooshPoll, taskActivityDerive,
		taskActivityAnalyse, taskActivityReanalyse, taskRideModelCalibrate,
	}
	tests := map[string]struct {
		want     []string
		features runtimeconfig.Features
	}{
		"everything in use": {},
		"the planner off":   {features: runtimeconfig.Features{PlannerOff: true}, want: []string{taskSyncPlan}},
		"rides off":         {features: runtimeconfig.Features{RidesOff: true}, want: rides},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			names := append([]string{
				taskSyncSource, taskSyncTarget, taskSyncClear, taskSyncPlan,
				taskSurfaceAnnotate, taskSurfaceIndex, taskRideModelPredict,
			}, rides...)
			definitions := make([]task.Definition, 0, len(names))
			for _, each := range names {
				definitions = append(definitions, task.Definition{
					Name: each,
					Run: task.RunnerFunc(func(context.Context, task.Invocation) task.Result {
						return task.Result{Outcome: task.Succeeded}
					}),
				})
			}
			manager, err := registerTasks(&countingStore{}, &silentNotifier{}, undecided{}, alwaysOn,
				pauseWithFeatures(definitions, func() runtimeconfig.Features { return test.features }))
			require.NoError(t, err, "registerTasks()")

			listed := make([]string, 0, len(names))
			for _, entry := range (taskSurface{ctx: t.Context(), manager: manager}).Registered() {
				listed = append(listed, entry.Name)
			}
			var paused []string
			for _, each := range names {
				if manager.Paused(each) {
					paused = append(paused, each)
					assert.NotContains(t, listed, each, "a paused task was listed")
				} else {
					assert.Contains(t, listed, each, "a task in use was left out")
				}
			}
			assert.Equal(t, test.want, paused, "paused tasks")
		})
	}
}
