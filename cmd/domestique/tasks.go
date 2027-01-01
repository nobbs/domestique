package main

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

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

// The background activities this service runs.
const (
	taskSyncSource         = httpapi.TaskSyncSource
	taskSyncTarget         = httpapi.TaskSyncTarget
	taskSyncClear          = httpapi.TaskSyncClear
	taskSyncPlan           = httpapi.TaskSyncPlan
	taskSurfaceAnnotate    = "surface:annotate"
	taskSurfaceIndex       = httpapi.TaskSurfaceIndex
	taskRideModelPredict   = httpapi.TaskRideModelPredict
	taskRideModelCalibrate = httpapi.TaskRideModelCalibrate
	taskActivityPoll       = httpapi.TaskActivityPoll
	taskActivityRecord     = httpapi.TaskActivityRecord
	taskActivityDerive     = httpapi.TaskActivityDerive
	taskZwiftPoll          = httpapi.TaskZwiftPoll
	taskMyWhooshPoll       = httpapi.TaskMyWhooshPoll
	taskActivityAnalyse    = "activity:analyse"
	taskActivityReanalyse  = httpapi.TaskActivityReanalyse
)

// Everything reading or writing the trusted inventory takes resourceInventory
// so none overlap; a surface index build takes neither and runs beside them.
// Recorded activities are neither, so polling them runs beside both.
const (
	resourceInventory    = "inventory"
	resourceSurfaceIndex = "surface-index"
	resourceActivities   = "activities"
)

// A failing library is worth hearing about the same morning; a failing weekly
// rebuild is not worth hearing about more than once between builds.
const (
	syncAlertSuppression  = 6 * time.Hour
	indexAlertSuppression = 7 * 24 * time.Hour
)

// Reaching an upstream and reading the ground under a stage fail for different
// reasons and recover on different timescales, hence different bases; both cap
// at six hours, a morning's quiet rather than giving up.
const (
	syncBackoffBase       = 30 * time.Second
	targetBackoffBase     = time.Hour
	enrichmentBackoffBase = 5 * time.Minute
	backoffCap            = 6 * time.Hour
)

// planSweepInterval is how often plans are pushed unasked. A save asks at once;
// this catches a push refused because the inventory was busy, and costs no
// Wahoo request while every target is current.
const planSweepInterval = 15 * time.Minute

// targetBackstopInterval is how often targets are reconciled unasked; a
// successful source read already asks for them at once, so this only catches a
// slot that failed alone or an operator with the read switched off.
const targetBackstopInterval = 6 * time.Hour

// activityPollInterval is how often a target's recorded activities are read. A
// ride is finished long before anybody asks about it, and each poll spends from
// the same daily Wahoo budget the reconciliation does.
const activityPollInterval = 12 * time.Hour

// zwiftPollInterval is how often a rider's own Zwift account is read. Zwift
// publishes no quota, and a poll is a sign-in and a handful of pages; six hours
// is often enough that an evening's ride is derived the same night.
const zwiftPollInterval = 6 * time.Hour

// myWhooshPollInterval is how often a rider's own MyWhoosh account is read, on
// the same terms. The analysis hold (activity.trainerCopyHold) covers both.
const myWhooshPollInterval = 6 * time.Hour

// The weather half of a derivation pass is bounded per target per run, so a
// stored history needs several to be asked about; hourly drains one in a day at
// a cost of that bound times the number of targets an hour.
const (
	activityDeriveInterval     = time.Hour
	activityDeriveInitialDelay = time.Hour
)

// An analysis run is bounded per target, so a week's rides take a few runs; the
// schedule is also what retries a ride a failed request left owed.
const (
	activityAnalyseInterval     = time.Hour
	activityAnalyseInitialDelay = time.Hour
	analysisAlertSuppression    = 6 * time.Hour
)

// A rider's form moves over months, so the pair is refitted weekly; the first
// fit waits an hour rather than spending a restart on regression.
const (
	calibrationInterval     = 7 * 24 * time.Hour
	calibrationInitialDelay = time.Hour
)

// The reasons a surface index rebuild reports. Both are stable words a status
// page may show; neither carries an upstream URL or a local path.
const (
	detailBuild     task.Detail = "build"
	detailNoRegions task.Detail = "no_regions"
)

// The reasons a calibration declines, and the one it fails on. Each is a stable
// word a status page may show, and none names a ride.
const (
	detailTooFewRides task.Detail = "too_few_rides"
	detailDegenerate  task.Detail = "degenerate"
	detailModelState  task.Detail = "state"
)

// detailIncomplete is why a classification or prediction pass that left stages
// unfinished is recorded as failed rather than succeeded. detailStoppedEarly is
// why one is failed even with nothing named unfinished: it never got far enough
// to say, the same word the pass's own log line already uses for this.
const (
	detailIncomplete   task.Detail = "incomplete"
	detailStoppedEarly task.Detail = "stopped_early"
)

// The reasons an activity poll reports. Each is a stable word a status page may
// show; none carries a ride, a name or a credential.
const (
	detailActivityAuthorization task.Detail = "authorization"
	detailActivityUpstream      task.Detail = "upstream"
	detailActivityState         task.Detail = "state"
	// detailActivityRejected marks a poll the source refused outright rather than
	// for the activity it asked about, so a run history shows a connection that
	// stopped the poll apart from one ride that would not read.
	detailActivityRejected task.Detail = "rejected"
	// detailActivitySkipped marks a poll that set an unreadable activity aside,
	// so an account quietly missing rides is visible in its run record.
	detailActivitySkipped task.Detail = "skipped"
	// detailActivityArgument marks a record attempt whose argument named no
	// target and workout, which only a caller other than the receiver produces.
	detailActivityArgument task.Detail = "argument"
)

// detailPlanArgument marks a push whose argument named no plan.
const detailPlanArgument task.Detail = "argument"

// synchronizer is the sync work the task layer starts; indexBuilder is the
// surface index rebuild. Both live here so definitions can be read without a
// reporter or builder behind them.
type synchronizer interface {
	RunPhase(ctx context.Context, phase syncservice.Phase) syncservice.Result
	RunSourceProvider(ctx context.Context, provider route.Provider) syncservice.Result
	ReconcileTarget(ctx context.Context, targetID string) syncservice.Result
	ClearTarget(ctx context.Context, targetID string) syncservice.Result
	PushPlans(ctx context.Context, planID int64) syncservice.Result
	Annotate(ctx context.Context) (failed int, err error)
	Predict(ctx context.Context) (failed int, err error)
}

// activityPoller is the activity work the task layer starts; indoorPoller is
// the reading of a rider's own Zwift or MyWhoosh account, which has no notification to
// serve and so no single-ride read.
type activityPoller interface {
	targetPoller
	Record(ctx context.Context, targetID string, workoutID int64) activity.Result
}

type targetPoller interface {
	Poll(ctx context.Context, targetID string) activity.Result
}

type indoorPoller interface {
	targetPoller
	HoldsTrainerCopy(ctx context.Context, targetID string) (bool, error)
}

// activityAnalyser asks about one target's rides owed an analysis, or once
// more about one ride.
type activityAnalyser interface {
	Analyse(ctx context.Context, targetID string) activity.Result
	Reanalyse(ctx context.Context, targetID string, workoutID int64) activity.Result
}

// activityDeriver works out what one target's rides say about how hard they
// were, from samples already stored.
type activityDeriver interface {
	Derive(ctx context.Context, targetID string) activity.Result
}

// rideCorpus is the stored corpus a calibration fits and where the pair it
// finds is kept; coefficientHolder is what predicts with the pair in force.
type rideCorpus interface {
	ActivityRides(ctx context.Context, since time.Time, workoutTypeIDs []int) ([]ridemodel.Ride, error)
	StoreRideModelCoefficients(ctx context.Context, coefficients ridemodel.Coefficients, now time.Time) error
}

type coefficientHolder interface {
	fingerprint() string
	reload(ctx context.Context) error
}

type indexBuilder interface {
	Run(ctx context.Context) (osmindex.Outcome, error)
}

// registerTasks registers every activity this service runs unasked, over the
// store their attempts are recorded in.
func registerTasks(
	store task.Store, notifier task.Notifier, alerts task.Alerts,
	enabled func() bool, definitions []task.Definition,
) (*task.Manager, error) {
	manager, err := task.NewManager(store, notifier, alerts, enabled)
	if err != nil {
		return nil, fmt.Errorf("creating the task manager: %w", err)
	}
	for index := range definitions {
		if err := manager.Register(&definitions[index]); err != nil {
			return nil, fmt.Errorf("registering background tasks: %w", err)
		}
	}
	// The graph is settled before anything runs: an edge naming a task this
	// build lacks, or closing a cycle, refuses the start instead of surfacing at
	// four in the morning.
	if err := manager.Resolve(); err != nil {
		return nil, fmt.Errorf("resolving what follows what: %w", err)
	}

	return manager, nil
}

// pauseWithFeatures stops each task that only serves an area an operator has
// switched off. ridemodel:predict is not among them: routes carry its times.
func pauseWithFeatures(definitions []task.Definition, features func() runtimeconfig.Features) []task.Definition {
	planner := func() bool { return features().PlannerOff }
	rides := func() bool { return features().RidesOff }
	for index := range definitions {
		switch definitions[index].Name {
		case taskSyncPlan:
			definitions[index].Paused = planner
		case taskActivityPoll, taskActivityRecord, taskZwiftPoll, taskMyWhooshPoll, taskActivityDerive,
			taskActivityAnalyse, taskActivityReanalyse, taskRideModelCalibrate:
			definitions[index].Paused = rides
		}
	}

	return definitions
}

// syncAlerts declares a sync task's two successes and the failures that task can
// reach. One it cannot reach is left out: a switch for an alert that can never
// fire is a decoration, not a decision.
func syncAlerts(failures ...syncservice.FailureCategory) *task.Notify {
	alerts := make([]task.Detail, 0, len(failures)+2)
	alerts = append(alerts, task.DetailSucceeded, task.DetailRecovered)
	for _, failure := range failures {
		alerts = append(alerts, task.Detail(failure))
	}

	return &task.Notify{Suppress: syncAlertSuppression, Alerts: alerts}
}

// sourceAlerts are the library read's, the one sync task expected on a clock.
func sourceAlerts() *task.Notify {
	notify := syncAlerts(syncservice.FailureState, syncservice.FailureSource, syncservice.FailureEmptySource)
	notify.Alerts = append(notify.Alerts, task.DetailStale)

	return notify
}

// inventoryTasks are the activities that reconcile the library, in the order a
// status page reads best.
func inventoryTasks(
	reporter synchronizer, settings *runtimeconfig.Current, enabled func(string) func() bool,
	targetIDs func() []string, planning bool,
) []task.Definition {
	inventory := func(string) []task.Resource {
		return []task.Resource{{Name: resourceInventory, Exclusive: true}}
	}
	// Registered either way, because enrichment follows it; without a planner
	// nothing asks for it and nothing schedules it.
	var planSweep task.Schedule
	if planning {
		planSweep = task.Every(func() time.Duration { return planSweepInterval })
	}

	return []task.Definition{
		{
			Name:      taskSyncSource,
			Resources: inventory,
			Notify:    sourceAlerts(),
			Schedule:  task.Every(func() time.Duration { return syncservice.Interval }),
			InitialDelay: func() time.Duration {
				return settings.Values().Sync.InitialDelay
			},
			Enabled: enabled(taskSyncSource),
			// Only the scheduled read is expected on a clock. A library an
			// operator reads by hand is stale the moment they stop asking.
			StaleAfter: func() time.Duration {
				return settings.Values().Sync.StaleAfter
			},
			Backoff: task.Backoff{Base: syncBackoffBase, Cap: backoffCap},
			Run: task.RunnerFunc(func(ctx context.Context, invocation task.Invocation) task.Result {
				// No argument is every configured library. One names the library
				// alone, the same shape the targets take a slot in.
				if invocation.Argument == "" {
					result := reporter.RunPhase(ctx, syncservice.PhaseSource)

					return syncResult(&result)
				}
				result := reporter.RunSourceProvider(ctx, route.Provider(invocation.Argument))

				return syncResult(&result)
			}),
		},
		{
			Name:      taskSyncTarget,
			Resources: inventory,
			Notify: syncAlerts(
				syncservice.FailureState, syncservice.FailureAuthorization, syncservice.FailureDestination,
				syncservice.FailureCourse, syncservice.FailureDeletionLimit,
			),
			// A backstop, not the timely path: a successful source read already
			// asks for this immediately.
			Schedule:     task.Every(func() time.Duration { return targetBackstopInterval }),
			InitialDelay: func() time.Duration { return targetBackstopInterval },
			Enabled:      enabled(taskSyncTarget),
			Follows:      []string{taskSyncSource},
			// Backoff runs per slot, not for all at once, so one slot's fault
			// doesn't hold the rest back for as long as the backoff cap.
			FanOut:  targetIDs,
			Backoff: task.Backoff{Base: targetBackoffBase, Cap: backoffCap},
			Run: task.RunnerFunc(func(ctx context.Context, invocation task.Invocation) task.Result {
				if invocation.Argument == "" {
					result := reporter.RunPhase(ctx, syncservice.PhaseTargets)

					return syncResult(&result)
				}
				result := reporter.ReconcileTarget(ctx, invocation.Argument)

				return syncResult(&result)
			}),
		},
		{
			Name:      taskSyncClear,
			Resources: inventory,
			Notify: syncAlerts(
				syncservice.FailureState, syncservice.FailureAuthorization, syncservice.FailureDestination,
			),
			Run: task.RunnerFunc(func(ctx context.Context, invocation task.Invocation) task.Result {
				result := reporter.ClearTarget(ctx, invocation.Argument)

				return syncResult(&result)
			}),
		},
		{
			Name:      taskSyncPlan,
			Resources: inventory,
			Notify: syncAlerts(
				syncservice.FailureState, syncservice.FailureSource, syncservice.FailureAuthorization,
				syncservice.FailureDestination, syncservice.FailureCourse, syncservice.FailureDeletionLimit,
			),
			Schedule:     planSweep,
			InitialDelay: func() time.Duration { return planSweepInterval },
			Enabled:      enabled(taskSyncPlan),
			Backoff:      task.Backoff{Base: targetBackoffBase, Cap: backoffCap},
			Run: task.RunnerFunc(func(ctx context.Context, invocation task.Invocation) task.Result {
				return pushPlans(ctx, reporter, invocation.Argument)
			}),
		},
		{
			Name:      taskSurfaceAnnotate,
			Resources: inventory,
			Follows:   []string{taskSyncSource, taskSyncPlan, taskSurfaceIndex},
			Backoff:   task.Backoff{Base: enrichmentBackoffBase, Cap: backoffCap},
			Run: task.RunnerFunc(func(ctx context.Context, _ task.Invocation) task.Result {
				failed, err := reporter.Annotate(ctx)
				if err != nil {
					return task.Result{Outcome: task.Failed, Detail: detailStoppedEarly, Advances: true}
				}
				if failed > 0 {
					return task.Result{Outcome: task.Failed, Detail: detailIncomplete, Advances: true}
				}

				return task.Result{Outcome: task.Succeeded}
			}),
		},
		{
			Name:      taskRideModelPredict,
			Resources: inventory,
			Follows:   []string{taskSyncSource, taskSyncPlan, taskRideModelCalibrate},
			Backoff:   task.Backoff{Base: enrichmentBackoffBase, Cap: backoffCap},
			Run: task.RunnerFunc(func(ctx context.Context, _ task.Invocation) task.Result {
				failed, err := reporter.Predict(ctx)
				if err != nil {
					return task.Result{Outcome: task.Failed, Detail: detailStoppedEarly}
				}
				if failed > 0 {
					return task.Result{Outcome: task.Failed, Detail: detailIncomplete}
				}

				return task.Result{Outcome: task.Succeeded}
			}),
		},
	}
}

// pushPlans pushes the plan the argument names, or every plan for none. A push
// that changed no stored plan and contacted no target is unchanged; one that
// changed the stored plans asks for enrichment even when it failed.
func pushPlans(ctx context.Context, reporter synchronizer, argument string) task.Result {
	var planID int64
	if argument != "" {
		parsed, err := strconv.ParseInt(argument, 10, 64)
		if err != nil || parsed <= 0 {
			return task.Result{Outcome: task.Failed, Detail: detailPlanArgument}
		}
		planID = parsed
	}
	result := reporter.PushPlans(ctx, planID)
	if result.Outcome == syncservice.OutcomeSkipped {
		if !result.SourceStored {
			return task.Result{Outcome: task.Unchanged}
		}

		return task.Result{Outcome: task.Succeeded, Advances: true, Changed: true}
	}
	converted := syncResult(&result)
	converted.Advances = result.SourceStored
	converted.Changed = result.SourceStored

	return converted
}

// activityPollTask reads each target's recorded activities into the store. It
// takes its own resource rather than the inventory: it reads a rider's Wahoo
// account and writes only activity rows, so it runs beside a reconciliation.
func activityPollTask(
	poller activityPoller, enabled func(string) func() bool, targetIDs func() []string,
) task.Definition {
	return task.Definition{
		Name:         taskActivityPoll,
		ParkWhenHeld: true,
		Enabled:      enabled(taskActivityPoll),
		Resources: func(string) []task.Resource {
			return []task.Resource{{Name: resourceActivities, Exclusive: true}}
		},
		Schedule:     task.Every(func() time.Duration { return activityPollInterval }),
		InitialDelay: func() time.Duration { return activityPollInterval },
		FanOut:       targetIDs,
		Backoff:      task.Backoff{Base: targetBackoffBase, Cap: backoffCap},
		Run: task.RunnerFunc(func(ctx context.Context, invocation task.Invocation) task.Result {
			if invocation.Argument != "" {
				polled := poller.Poll(ctx, invocation.Argument)

				return activityResult(&polled)
			}

			return pollEveryTarget(ctx, poller, targetIDs())
		}),
	}
}

// zwiftPollTask reads each target owner's own Zwift rides into the store.
func zwiftPollTask(
	poller indoorPoller, enabled func(string) func() bool, targetIDs func() []string,
) task.Definition {
	return indoorPollTask(taskZwiftPoll, zwiftPollInterval, poller, enabled, targetIDs)
}

// myWhooshPollTask reads each target owner's own MyWhoosh rides into the store.
func myWhooshPollTask(
	poller indoorPoller, enabled func(string) func() bool, targetIDs func() []string,
) task.Definition {
	return indoorPollTask(taskMyWhooshPoll, myWhooshPollInterval, poller, enabled, targetIDs)
}

// indoorPollTask reads each target owner's own account at an indoor platform. It
// takes the same exclusive resource the Wahoo poll does — it writes the same
// rows, and removes the head unit's copy of a ride it stores.
//
// It follows a recorded ride so the platform's copy can replace the head unit's
// before either is analysed; a chained run reads only for a target holding one.
func indoorPollTask(
	name string, interval time.Duration,
	poller indoorPoller, enabled func(string) func() bool, targetIDs func() []string,
) task.Definition {
	return task.Definition{
		Name:         name,
		ParkWhenHeld: true,
		Enabled:      enabled(name),
		Resources: func(string) []task.Resource {
			return []task.Resource{{Name: resourceActivities, Exclusive: true}}
		},
		Schedule:     task.Every(func() time.Duration { return interval }),
		InitialDelay: func() time.Duration { return interval },
		FanOut:       targetIDs,
		Follows:      []string{taskActivityRecord},
		Backoff:      task.Backoff{Base: targetBackoffBase, Cap: backoffCap},
		Run: task.RunnerFunc(func(ctx context.Context, invocation task.Invocation) task.Result {
			if invocation.Trigger == task.TriggerChain {
				held, err := poller.HoldsTrainerCopy(ctx, invocation.Argument)
				if err != nil {
					return task.Result{Outcome: task.Failed, Detail: detailActivityState}
				}
				if !held {
					return task.Result{Outcome: task.Unchanged}
				}
			}
			if invocation.Argument != "" {
				polled := poller.Poll(ctx, invocation.Argument)

				return activityResult(&polled)
			}

			return pollEveryTarget(ctx, poller, targetIDs())
		}),
	}
}

// activityAnalyseTask asks a language model about each derived ride owed an
// analysis. Registered only with a Claude API key, together with its edge.
func activityAnalyseTask(
	analyser activityAnalyser, enabled func(string) func() bool, targetIDs func() []string,
) task.Definition {
	return task.Definition{
		Name:         taskActivityAnalyse,
		ParkWhenHeld: true,
		Enabled:      enabled(taskActivityAnalyse),
		Follows:      []string{taskActivityDerive},
		Schedule:     task.Every(func() time.Duration { return activityAnalyseInterval }),
		InitialDelay: func() time.Duration { return activityAnalyseInitialDelay },
		Resources: func(string) []task.Resource {
			return []task.Resource{{Name: resourceActivities, Exclusive: true}}
		},
		Notify: &task.Notify{
			Suppress: analysisAlertSuppression,
			Alerts: []task.Detail{
				task.DetailRecovered,
				task.Detail(activity.FailureToken),
				task.Detail(activity.FailureAllowance),
				task.Detail(activity.FailureExecutable),
				task.Detail(activity.FailureUnusable),
				detailActivityState,
			},
		},
		FanOut:  targetIDs,
		Backoff: task.Backoff{Base: targetBackoffBase, Cap: backoffCap},
		Run: task.RunnerFunc(func(ctx context.Context, invocation task.Invocation) task.Result {
			if invocation.Argument != "" {
				analysed := analyser.Analyse(ctx, invocation.Argument)

				return activityResult(&analysed)
			}
			aggregate := task.Result{Outcome: task.NotReady}
			for _, targetID := range targetIDs() {
				analysed := analyser.Analyse(ctx, targetID)
				result := activityResult(&analysed)
				// A later equally severe failure is the one that ended the run.
				if severity(result.Outcome) >= severity(aggregate.Outcome) {
					aggregate = result
				}
				// Every target shares one key and one API, so a failure of either
				// would only be met again by the next target. An unreadable state or
				// an unusable answer is one target's own.
				if analysed.Outcome == activity.Failed && analysed.Failure != activity.FailureState &&
					analysed.Failure != activity.FailureUnusable {
					break
				}
			}

			return aggregate
		}),
	}
}

// activityReanalyseTask asks once more about the one ride its argument names.
// Only the activity endpoint starts it, so it has no schedule and no alerts.
func activityReanalyseTask(analyser activityAnalyser) task.Definition {
	return task.Definition{
		Name: taskActivityReanalyse,
		Resources: func(string) []task.Resource {
			return []task.Resource{{Name: resourceActivities, Exclusive: true}}
		},
		Run: task.RunnerFunc(func(ctx context.Context, invocation task.Invocation) task.Result {
			targetID, workoutID, ok := parseActivityRecordArgument(invocation.Argument)
			if !ok {
				return task.Result{Outcome: task.Failed, Detail: detailActivityArgument}
			}
			analysed := analyser.Reanalyse(ctx, targetID, workoutID)

			return activityResult(&analysed)
		}),
	}
}

// activityDeriveTask works out what each of a target's rides says about how
// hard it was. It follows both readers of recorded samples, so a ride whose
// FIT has just landed is derived on the same cycle rather than the next one,
// and it holds the same resource as they do: it reads the rows they write. It
// follows changes of both library writers too, so the rides are rematched at once.
//
// It also runs on its own clock, because the edges alone never reach a stored
// history: a poll over rides already synced reports unchanged, so nothing
// follows it, and the weather it asks about is bounded per target per run.
func activityDeriveTask(
	deriver activityDeriver, enabled func(string) func() bool, targetIDs func() []string,
) task.Definition {
	return task.Definition{
		Name:           taskActivityDerive,
		ParkWhenHeld:   true,
		Enabled:        enabled(taskActivityDerive),
		Follows:        []string{taskActivityPoll, taskActivityRecord, taskZwiftPoll, taskMyWhooshPoll},
		FollowsChanges: []string{taskSyncSource, taskSyncPlan},
		Schedule:       task.Every(func() time.Duration { return activityDeriveInterval }),
		InitialDelay:   func() time.Duration { return activityDeriveInitialDelay },
		Resources: func(string) []task.Resource {
			return []task.Resource{{Name: resourceActivities, Exclusive: true}}
		},
		FanOut:  targetIDs,
		Backoff: task.Backoff{Base: targetBackoffBase, Cap: backoffCap},
		Run: task.RunnerFunc(func(ctx context.Context, invocation task.Invocation) task.Result {
			if invocation.Argument != "" {
				derived := deriver.Derive(ctx, invocation.Argument)

				return activityResult(&derived)
			}

			return deriveEveryTarget(ctx, deriver, targetIDs())
		}),
	}
}

// activityRecordTask reads one notified workout of one target. It has no
// schedule: the poll is the schedule, and this is what a Wahoo notification
// buys ahead of it, under the same exclusivity so the two never overlap.
func activityRecordTask(poller activityPoller) task.Definition {
	return task.Definition{
		Name:         taskActivityRecord,
		ParkWhenHeld: true,
		Resources: func(string) []task.Resource {
			return []task.Resource{{Name: resourceActivities, Exclusive: true}}
		},
		Backoff: task.Backoff{Base: targetBackoffBase, Cap: backoffCap},
		Run: task.RunnerFunc(func(ctx context.Context, invocation task.Invocation) task.Result {
			targetID, workoutID, ok := parseActivityRecordArgument(invocation.Argument)
			if !ok {
				return task.Result{Outcome: task.Failed, Detail: detailActivityArgument}
			}

			recorded := poller.Record(ctx, targetID, workoutID)

			return activityResult(&recorded)
		}),
	}
}

// parseActivityRecordArgument reads back what httpapi.ActivityRecordArgument
// wrote. The workout id is after the last separator, so a slot holding one of
// its own still names itself.
func parseActivityRecordArgument(argument string) (targetID string, workoutID int64, ok bool) {
	separator := strings.LastIndex(argument, "/")
	if separator <= 0 {
		return "", 0, false
	}
	workoutID, err := strconv.ParseInt(argument[separator+1:], 10, 64)
	if err != nil || workoutID <= 0 {
		return "", 0, false
	}

	return argument[:separator], workoutID, true
}

// pollEveryTarget polls every slot, reporting the most serious thing that
// happened: one rider's dead token must not stop another's rides being read.
func pollEveryTarget(ctx context.Context, poller targetPoller, targetIDs []string) task.Result {
	aggregate := task.Result{Outcome: task.NotReady}
	for _, targetID := range targetIDs {
		polled := poller.Poll(ctx, targetID)
		result := activityResult(&polled)
		// At equal severity only a result with a detail displaces the aggregate,
		// so one slot's skip is not hidden behind another's clean success.
		if severity(result.Outcome) > severity(aggregate.Outcome) ||
			(severity(result.Outcome) == severity(aggregate.Outcome) && result.Detail != "") {
			aggregate = result
		}
	}

	return aggregate
}

// deriveEveryTarget derives every slot, reporting the most serious thing that
// happened, exactly as pollEveryTarget does over a poll.
func deriveEveryTarget(ctx context.Context, deriver activityDeriver, targetIDs []string) task.Result {
	aggregate := task.Result{Outcome: task.NotReady}
	for _, targetID := range targetIDs {
		derived := deriver.Derive(ctx, targetID)
		result := activityResult(&derived)
		if severity(result.Outcome) > severity(aggregate.Outcome) {
			aggregate = result
		}
	}

	return aggregate
}

// severity orders what one slot came to, worst highest, so an aggregate over
// every slot reports the outcome an operator would act on first.
func severity(outcome task.Outcome) int {
	switch outcome {
	case task.Failed:
		return 3
	case task.Succeeded:
		return 2
	case task.Unchanged:
		return 1
	default:
		return 0
	}
}

// activityResult carries a poll's outcome into the task layer's vocabulary.
func activityResult(result *activity.Result) task.Result {
	switch result.Outcome {
	case activity.Polled:
		if result.Skipped > 0 {
			return task.Result{Outcome: task.Succeeded, Detail: detailActivitySkipped}
		}

		return task.Result{Outcome: task.Succeeded}
	case activity.Unchanged:
		return task.Result{Outcome: task.Unchanged}
	case activity.NotReady:
		return task.Result{Outcome: task.NotReady}
	case activity.Failed:
	}

	return task.Result{Outcome: task.Failed, Detail: activityDetail(result.Failure)}
}

func activityDetail(failure activity.Failure) task.Detail {
	switch failure {
	case activity.FailureAuthorization:
		return detailActivityAuthorization
	case activity.FailureState:
		return detailActivityState
	case activity.FailureRejected:
		return detailActivityRejected
	case activity.FailureToken, activity.FailureAllowance, activity.FailureExecutable, activity.FailureUnusable,
		activity.FailureChanged:
		return task.Detail(failure)
	case activity.FailureUpstream, activity.FailureNone:
	}

	return detailActivityUpstream
}

// rideModelCalibrateTask refits the coefficient pair from every target's
// recorded activities of the last ridemodel.TrainingWindowMonths months. It
// holds the activities so a poll cannot write into the corpus mid-fit, and
// leaves the pair in force alone when the fit is refused.
func rideModelCalibrateTask(
	corpus rideCorpus, model coefficientHolder, enabled func(string) func() bool, now func() time.Time,
) task.Definition {
	return task.Definition{
		Name:         taskRideModelCalibrate,
		ParkWhenHeld: true,
		Enabled:      enabled(taskRideModelCalibrate),
		Resources: func(string) []task.Resource {
			return []task.Resource{{Name: resourceActivities, Exclusive: true}}
		},
		Schedule:     task.Every(func() time.Duration { return calibrationInterval }),
		InitialDelay: func() time.Duration { return calibrationInitialDelay },
		Backoff:      task.Backoff{Base: enrichmentBackoffBase, Cap: backoffCap},
		Run: task.RunnerFunc(func(ctx context.Context, _ task.Invocation) task.Result {
			return calibrate(ctx, corpus, model, now())
		}),
	}
}

func calibrate(ctx context.Context, corpus rideCorpus, model coefficientHolder, now time.Time) task.Result {
	// Only outdoor human-powered rides price a rider's own pace: an indoor
	// trainer's distance is virtual, and a motor is not the rider.
	eligible := wahoo.OutdoorHumanPoweredWorkoutTypes()
	rides, err := corpus.ActivityRides(ctx, now.AddDate(0, -ridemodel.TrainingWindowMonths, 0), eligible)
	if err != nil {
		return task.Result{Outcome: task.Failed, Detail: detailModelState}
	}
	fitted, err := ridemodel.Fit(rides, now)
	if errors.Is(err, ridemodel.ErrTooFewRides) {
		// The window is a bound rather than a guillotine, and only a corpus too
		// thin to fit from pays for reading past it.
		if rides, err = corpus.ActivityRides(ctx, time.Time{}, eligible); err != nil {
			return task.Result{Outcome: task.Failed, Detail: detailModelState}
		}
		fitted, err = ridemodel.Fit(rides, now)
	}
	switch {
	case errors.Is(err, ridemodel.ErrTooFewRides):
		// Both branches are the corpus's own shape rather than a fault: nothing
		// is wrong, there is just not enough of it yet, or not ever for a rider
		// whose rides cannot separate distance from ascent.
		return task.Result{Outcome: task.NotReady, Detail: detailTooFewRides}
	case err != nil:
		return task.Result{Outcome: task.NotReady, Detail: detailDegenerate}
	}
	// Storing the same pair again would drop every cached prediction for nothing.
	if fitted.Fingerprint == model.fingerprint() {
		return task.Result{Outcome: task.Unchanged}
	}
	if err := corpus.StoreRideModelCoefficients(ctx, fitted, now); err != nil {
		return task.Result{Outcome: task.Failed, Detail: detailModelState}
	}
	if err := model.reload(ctx); err != nil {
		return task.Result{Outcome: task.Failed, Detail: detailModelState}
	}

	return task.Result{Outcome: task.Succeeded}
}

// surfaceIndexTask rebuilds the surface index; its initial delay counts from
// the last build, not from process start, so a restart doesn't restart it.
func surfaceIndexTask(
	runner indexBuilder,
	settings *runtimeconfig.Current,
	enabled func(string) func() bool,
	lastBuiltAt time.Time,
) task.Definition {
	return task.Definition{
		Name:    taskSurfaceIndex,
		Enabled: enabled(taskSurfaceIndex),
		Notify: &task.Notify{
			Suppress: indexAlertSuppression,
			Alerts:   []task.Detail{detailBuild},
		},
		Resources: func(string) []task.Resource {
			return []task.Resource{{Name: resourceSurfaceIndex, Exclusive: true}}
		},
		// A build reads its regions when it starts, so a list saved meanwhile
		// needs one of its own.
		ParkRequests: true,
		Schedule: task.Every(func() time.Duration {
			return settings.Values().Surface.RebuildInterval
		}),
		InitialDelay: func() time.Duration {
			return osmindex.InitialDelay(
				lastBuiltAt, settings.Values().Surface.RebuildInterval,
				osmindex.InitialBuildDelay, time.Now().UTC(),
			)
		},
		Run: task.RunnerFunc(func(ctx context.Context, _ task.Invocation) task.Result {
			return indexResult(runner.Run(ctx))
		}),
	}
}

// indexResult carries a rebuild's outcome into the task layer's vocabulary. A
// build that found nothing new still reached its upstream, so it reports
// unchanged rather than failed.
func indexResult(outcome osmindex.Outcome, err error) task.Result {
	if err != nil {
		return task.Result{Outcome: task.Failed, Detail: detailBuild}
	}
	switch outcome {
	case osmindex.Rebuilt:
		// A new generation makes every stored classification stale, and nothing
		// else notices that.
		return task.Result{Outcome: task.Succeeded}
	case osmindex.Unchanged:
		return task.Result{Outcome: task.Unchanged}
	case osmindex.NoRegions:
		return task.Result{Outcome: task.NotReady, Detail: detailNoRegions}
	}

	// An outcome this binary has not heard of must not read as a success: the
	// history would say the map moved when nothing here knows whether it did.
	return task.Result{Outcome: task.Failed, Detail: detailBuild}
}

// syncResult carries a synchronization outcome into the task layer's vocabulary,
// the failure category travelling as the detail.
func syncResult(result *syncservice.Result) task.Result {
	outcome := task.Failed
	switch result.Outcome {
	case syncservice.OutcomeSucceeded:
		outcome = task.Succeeded
	case syncservice.OutcomeBlocked:
		outcome = task.Blocked
	case syncservice.OutcomeNotReady:
		outcome = task.NotReady
	case syncservice.OutcomeSkipped:
		outcome = task.Skipped
	case syncservice.OutcomeFailed:
		outcome = task.Failed
	}

	return task.Result{
		Outcome: outcome,
		Detail:  task.Detail(result.Failure),
		// Worth reconciling and classifying once any provider stored inventory,
		// even if another provider failed and dragged the aggregate outcome down.
		Advances: result.AnySourceStored(),
		Changed:  result.LibraryChanged,
	}
}

// taskSurface adapts the manager to what the HTTP surface reads, starts and
// switches.
type taskSurface struct {
	ctx      context.Context
	manager  *task.Manager
	switches *taskSwitches
}

// Registered lists what this build registers, in registration order, leaving out
// a task whose area is switched off.
func (s taskSurface) Registered() []httpapi.RegisteredTask {
	decided := s.switches.snapshot()
	registered := s.manager.Tasks()
	tasks := make([]httpapi.RegisteredTask, 0, len(registered))
	for _, entry := range registered {
		if entry.Paused {
			continue
		}
		tasks = append(tasks, httpapi.RegisteredTask{
			Name:      entry.Name,
			Scheduled: entry.Scheduled,
			Enabled:   enabledOf(decided, entry.Name),
			Running:   entry.Running,
			Interval:  entry.Interval,
			NextRunAt: entry.NextRunAt,
		})
	}

	return tasks
}

// Schedule records whether the schedule may start one task.
func (s taskSurface) Schedule(ctx context.Context, name string, enabled bool) error {
	return s.switches.Set(ctx, name, enabled)
}

// enabledOf is what has been decided about one task, defaulting to on: a task
// nobody has ruled on runs.
func enabledOf(decided map[string]bool, name string) bool {
	enabled, ruled := decided[name]

	return !ruled || enabled
}

// Run starts one attempt under the service's own context, not the request's —
// so it ends when the service does, not when the request that asked for it does.
func (s taskSurface) Run(name, argument string) bool {
	return s.manager.Trigger(s.ctx, name, argument)
}

// Request starts one attempt like Run, but a task that parks waits for what it
// needs instead of being refused.
func (s taskSurface) Request(name, argument string) bool {
	return s.manager.Request(s.ctx, name, argument)
}

// taskStarter is the task layer as the HTTP boundary needs it; syncReporter is
// what only the reporter can answer.
type taskStarter interface {
	Trigger(ctx context.Context, name, argument string) bool
	Holding(resource string) bool
	FirstRunAt(name string) (time.Time, bool)
}

type syncReporter interface {
	Running() (syncservice.Phase, bool)
	SurfaceIncomplete() int
}

// syncSurface says what is under way. Starting work is the task layer's, asked
// for by name; what is left here is the part only the reporter can answer.
func syncSurface(
	tasks taskStarter,
	reporter syncReporter,
	rateLimit func() (int, time.Time, time.Time, bool),
) httpapi.SyncFuncs {
	return httpapi.SyncFuncs{
		// Two halves of one answer: the reporter knows which half is in flight,
		// and the task layer knows whether anything holds the inventory at all.
		ActivityFunc: func() httpapi.SyncActivityState {
			phase, _ := reporter.Running()
			startsAt, _ := tasks.FirstRunAt(taskSyncSource)

			return httpapi.SyncActivityState{
				StartsAt: startsAt,
				Phase:    httpapi.SyncPhase(phase),
				Running:  tasks.Holding(resourceInventory),
			}
		},
		SurfaceIncompleteFunc: reporter.SurfaceIncomplete,
		RateLimitFunc:         rateLimit,
	}
}
