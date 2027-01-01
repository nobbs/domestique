package httpapi

import (
	"net/http"
	"slices"
	"strconv"
	"time"

	openapi "github.com/nobbs/domestique/internal/httpapi/contract"
)

// TaskSyncSource is the registered name of the task that reads the source
// libraries, also used by the reprocess route in routes_library.go.
const TaskSyncSource = "sync:source"

// TaskSyncTarget and TaskSyncClear are the registered names of the tasks that
// write to and clear a target. RunTask checks their argument against the
// caller's own subject: unlike TaskSyncSource, these name one rider's target.
const (
	TaskSyncTarget = "sync:target"
	TaskSyncClear  = "sync:clear"
)

// TaskSyncPlan is the registered name of the task that pushes plans alone. A
// plan's replace and delete start it over the plan's id.
const TaskSyncPlan = "sync:plan"

// TaskActivityPoll is the registered name of the task that reads a rider's
// recorded activities. Like TaskSyncTarget it names one rider's own target, and
// RunTask checks its argument the same way.
const TaskActivityPoll = "activity:poll"

// TaskZwiftPoll is the registered name of the task that reads a rider's own
// Zwift rides. Like TaskActivityPoll it names one rider's own target, and
// RunTask checks its argument the same way.
const TaskZwiftPoll = "zwift:poll"

// TaskMyWhooshPoll is the registered name of the task that reads a rider's own
// MyWhoosh rides, on the same terms. Saving the account starts it.
const TaskMyWhooshPoll = "mywhoosh:poll"

// TaskActivityDerive works out what each stored ride says about how hard it
// was. Named here because a rider's own profile write starts it.
const TaskActivityDerive = "activity:derive"

// TaskActivityRecord is the registered name of the task that reads one notified
// workout of one rider. Only the Wahoo receiver starts it, so RunTask refuses
// it: its argument names a workout a browser has no way to know about.
const TaskActivityRecord = "activity:record"

// TaskActivityReanalyse asks once more about one ride. Only its own activity
// endpoint starts it, so RunTask refuses it the way it refuses TaskActivityRecord.
const TaskActivityReanalyse = "activity:reanalyse"

// ActivityRecordArgument is how TaskActivityRecord's target slot and workout id
// travel as one task argument, and the only place that form is written.
func ActivityRecordArgument(targetID string, workoutID int64) string {
	return targetID + "/" + strconv.FormatInt(workoutID, 10)
}

// TaskSurfaceIndex is the registered name of the task that rebuilds the
// surface index, also used by the surface settings route below.
const TaskSurfaceIndex = "surface:index"

// TaskRideModelPredict is the registered name of the task that predicts moving
// time over the stored inventory, also used by the ride-model settings route.
const TaskRideModelPredict = "ridemodel:predict"

// TaskRideModelCalibrate is the registered name of the task that fits the
// coefficient pair from every target's recorded activities.
const TaskRideModelCalibrate = "ridemodel:calibrate"

const (
	// codeTaskInProgress is what a refused attempt is told.
	codeTaskInProgress = "task_in_progress"
	// taskInProgress is why. A task refuses for one of two reasons — this exact
	// work is already happening, or something else holds what it needs — and
	// neither is a fault, so both read the same from here.
	taskInProgress = "the task is already running, or something it needs is held by another run"
)

// accepted reports what an attempt came to: 202 when the layer took the work,
// 409 when it refused.
func (h *Handler) accepted(writer http.ResponseWriter, start func() bool) {
	if !start() {
		h.error(writer, http.StatusConflict, codeTaskInProgress, taskInProgress)

		return
	}
	h.writeJSON(writer, http.StatusAccepted, openapi.Accepted{Status: "accepted"})
}

// ListTasks reports every background activity this build registers.
func (h *Handler) ListTasks(writer http.ResponseWriter, _ *http.Request) {
	h.writeJSON(writer, http.StatusOK, h.taskList())
}

// taskList is what this build registers, as the surface reports it.
func (h *Handler) taskList() openapi.TaskList {
	registered := h.tasks.Registered()
	tasks := make([]openapi.Task, 0, len(registered))
	for _, task := range registered {
		tasks = append(tasks, openapi.Task{
			Name:            task.Name,
			Scheduled:       task.Scheduled,
			Enabled:         task.Enabled,
			Running:         task.Running,
			IntervalSeconds: optionalIntervalSeconds(task.Interval),
			NextRunAt:       optionalTime(task.NextRunAt),
		})
	}
	return openapi.TaskList{Tasks: tasks}
}

// SetTaskSchedule sets whether the schedule may start one task, and answers
// with the list as it now stands.
func (h *Handler) SetTaskSchedule(writer http.ResponseWriter, request *http.Request) {
	name := request.PathValue("name")
	if !h.registers(name) {
		h.notFound(writer)

		return
	}
	body, ok := settingsBody[openapi.TaskScheduleUpdate](h, writer, request)
	if !ok {
		return
	}
	if err := h.tasks.Schedule(request.Context(), name, body.Enabled); err != nil {
		h.unavailable(writer)

		return
	}
	h.writeJSON(writer, http.StatusOK, h.taskList())
}

// registers reports whether this build has a task of that name. A name it does
// not is refused, so a page built against another build asks for nothing that
// silently does nothing.
func (h *Handler) registers(name string) bool {
	return slices.ContainsFunc(h.tasks.Registered(), func(task RegisteredTask) bool {
		return task.Name == name
	})
}

// RunTask starts one attempt of a named task, over an argument when the path
// carries one. A non-admin may run four things, each over their own subject:
// sync:target, activity:poll, zwift:poll and mywhoosh:poll. Naming another
// subject's target, or none, stays not found rather than forbidden, so the surface never confirms
// which targets exist. An admin may name any target, and may leave the argument
// of those four empty to mean every target; sync:clear has no such meaning and
// is refused as invalid without one. No API token may start sync:clear.
func (h *Handler) RunTask(writer http.ResponseWriter, request *http.Request) {
	name := request.PathValue("name")
	if !h.registers(name) {
		h.notFound(writer)

		return
	}
	// Each names one workout and has its own caller, the Wahoo receiver or the
	// activity endpoint, so by name it is not found rather than forbidden.
	if name == TaskActivityRecord || name == TaskActivityReanalyse {
		h.notFound(writer)

		return
	}
	argument := request.PathValue("argument")
	identity := identityOf(request.Context())
	if name == TaskSyncClear && identity.Token != nil {
		h.tokenNotAdmitted(writer)

		return
	}
	ownTarget := name == TaskSyncTarget || name == TaskActivityPoll || name == TaskZwiftPoll || name == TaskMyWhooshPoll
	if ownTarget || name == TaskSyncClear {
		if !identity.Admin && argument != identity.Subject {
			h.notFound(writer)

			return
		}
		if name == TaskSyncClear && argument == "" {
			h.error(writer, http.StatusBadRequest, "invalid_request", "sync:clear requires a target")

			return
		}
	}
	// Every other task is service administration, and so is clearing a target.
	if !identity.Admin && !ownTarget {
		h.forbidden(writer)

		return
	}
	h.accepted(writer, func() bool { return h.tasks.Run(name, argument) })
}

// GetTaskRuns serves one page of what the background activities have been doing,
// newest first, with the cursor for the next. Local records only: the aggregate
// each attempt was recorded as, and nothing about what it touched.
func (h *Handler) GetTaskRuns(writer http.ResponseWriter, request *http.Request) {
	query := request.URL.Query()
	// A name this build does not register is refused rather than answered with an
	// empty page, which reads as a task that has never run.
	if task := query.Get("task"); task != "" && !h.registers(task) {
		h.error(writer, http.StatusBadRequest, "invalid_request", "no task of that name is registered")

		return
	}
	limit, ok := h.pageLimit(writer, query)
	if !ok {
		return
	}
	// An empty history is an empty list rather than a null one: the page is the
	// answer either way.
	view := openapi.TaskRunPage{Runs: []openapi.TaskRun{}}
	next, usable, err := h.state.ForEachTaskRunPage(
		request.Context(), query.Get("task"), query.Get("after"), limit,
		func(
			task, argument, trigger string, startedAt, finishedAt time.Time, outcome, detail, reference string,
		) error {
			view.Runs = append(view.Runs, openapi.TaskRun{
				Task:       task,
				Argument:   optionalString(argument),
				Trigger:    optionalString(trigger),
				StartedAt:  wireTime(startedAt),
				FinishedAt: wireTime(finishedAt),
				Outcome:    outcome,
				Detail:     optionalString(detail),
				Reference:  reference,
			})

			return nil
		})
	if err != nil {
		h.unavailable(writer)

		return
	}
	if !usable {
		h.error(writer, http.StatusBadRequest, "invalid_request",
			"the history cursor is not one this service could have issued")

		return
	}
	view.Next = optionalString(next)
	h.writeJSON(writer, http.StatusOK, view)
}
