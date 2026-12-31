package task

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Store records what attempts came to. It is described here rather than taken
// as a concrete store so this package carries no storage concern, and it deals
// in strings so the store carries none of this package's vocabulary.
type Store interface {
	// RecordTaskRun writes one attempt down under the name a message about it
	// may carry, and prunes that task's history back to retain. Kept beyond that are
	// recent faults, and the last attempt and success over each argument.
	RecordTaskRun(
		ctx context.Context,
		task, argument, trigger string,
		startedAt, finishedAt time.Time,
		outcome, detail, reference string,
		retain int,
	) error
	// LastTaskOutcome reports what this task's most recent recorded attempt over
	// one argument came to.
	LastTaskOutcome(ctx context.Context, task, argument string) (outcome string, found bool, err error)
	// LastTaskSuccess reports when this task last succeeded over one argument.
	LastTaskSuccess(ctx context.Context, task, argument string) (finishedAt time.Time, found bool, err error)
	// TaskFaultStreak reports how many of this task's most recent attempts over
	// one argument ended in a fault, and when the last of them finished.
	TaskFaultStreak(ctx context.Context, task, argument string) (faults int, lastAt time.Time, err error)
	// LastFailureNotification reports when an alert of this kind last went out.
	LastFailureNotification(ctx context.Context, category string) (sentAt time.Time, found bool, err error)
	// RecordFailureNotification remembers that one did, or forgets that one ever
	// had when sentAt is the zero value. Forgetting is what ends an incident, so
	// the next alert of that kind is not held back by a window opened for it.
	RecordFailureNotification(ctx context.Context, category string, sentAt time.Time) error
}

// Alerts says which alerts an operator has ruled on. An alert nobody has ruled
// on is not in the map, which is not the same as one switched off.
type Alerts interface {
	Wanted(ctx context.Context, task string, alert Detail) (enabled, decided bool)
}

// Notifier delivers already-safe alert text.
type Notifier interface {
	Send(ctx context.Context, title, message string) error
}

// Manager owns every registered task: it runs them on their schedules, keeps
// them off each other's resources, and waits for them at shutdown.
type Manager struct {
	now      func() time.Time
	after    func(time.Duration) <-chan time.Time
	store    Store
	notifier Notifier
	alerts   Alerts
	enabled  func() bool

	shared     map[string]int
	exclusive  map[string]struct{}
	running    map[invocationKey]struct{}
	tasks      map[string]*registered
	undeclared map[declarationKey]struct{}
	order      []string
	parked     []parkedAttempt

	// mutex guards admission alone: a slot and a resource set are taken
	// together or not at all. undeclaredMutex is separate so that invariant
	// stays easy to reason about.
	mutex           sync.Mutex
	undeclaredMutex sync.Mutex
	triggered       sync.WaitGroup
}

// registered is one task and what the manager knows about it right now.
type registered struct {
	// successors are the tasks whose Follows or FollowsChanges name this one,
	// worked out afresh by each Resolve and settled before anything runs.
	successors []successor
	// nextDueAt holds the instant the next scheduled run is due, cleared while
	// the schedule's own attempt runs: one overrunning its gap moves it.
	nextDueAt nextDueAt
	// firstDueAt holds the end of the initial delay, and only while that delay
	// is being waited out.
	firstDueAt nextDueAt
	definition Definition
	inFlight   int
}

// parkedAttempt is one attempt waiting for what it needs to be released, with
// the context it would have run under.
type parkedAttempt struct {
	ctx        context.Context //nolint:containedctx // an attempt outlives the call that parked it.
	entry      *registered
	invocation Invocation
}

// successor is one edge out of a task; onChange is an edge declared through
// FollowsChanges.
type successor struct {
	name     string
	onChange bool
}

// NewManager creates an empty manager over the store its attempts are recorded
// in and the channel its alerts go out on. Nothing runs until Run is called.
// enabled is read at the moment a message would go out, not captured, so an
// operator's edit takes effect while the service runs.
func NewManager(store Store, notifier Notifier, alerts Alerts, enabled func() bool) (*Manager, error) {
	if store == nil || notifier == nil || alerts == nil || enabled == nil {
		return nil, errors.New("task: a run store, a notifier, alert decisions and a switch are required")
	}

	return &Manager{
		now:        time.Now,
		after:      time.After,
		store:      store,
		notifier:   notifier,
		alerts:     alerts,
		enabled:    enabled,
		shared:     make(map[string]int),
		exclusive:  make(map[string]struct{}),
		running:    make(map[invocationKey]struct{}),
		tasks:      make(map[string]*registered),
		undeclared: make(map[declarationKey]struct{}),
	}, nil
}

// Register adds a task. Registration order is the order Run starts schedules in.
func (m *Manager) Register(definition *Definition) error {
	if definition == nil {
		return errors.New("task: a definition is required")
	}
	if definition.Name == "" || definition.Run == nil {
		return errors.New("task: a name and a runner are required")
	}
	if definition.Schedule != nil && definition.InitialDelay == nil {
		return fmt.Errorf("task %q: a scheduled task needs an initial delay", definition.Name)
	}
	// A window left at zero would either silence the task or say the same thing
	// every tick, and neither is what leaving it out meant.
	if definition.Notify != nil && (definition.Notify.Title == "" || definition.Notify.Suppress <= 0) {
		return fmt.Errorf("task %q: an announced task needs a title and a suppression window", definition.Name)
	}
	// Uncapped doubling reaches days within a morning, which is a task that has
	// stopped rather than one waiting longer.
	if definition.Backoff.Base > 0 && definition.Backoff.Cap < definition.Backoff.Base {
		return fmt.Errorf("task %q: a backoff needs a cap no shorter than its base", definition.Name)
	}
	if _, exists := m.tasks[definition.Name]; exists {
		return fmt.Errorf("task %q is already registered", definition.Name)
	}
	m.tasks[definition.Name] = &registered{definition: *definition}
	m.order = append(m.order, definition.Name)

	return nil
}

// Resolve settles the graph the registrations declare: every edge names a task
// this build has, and no cycle closes. It is what makes the depth cap a
// backstop rather than the only protection, and must be called before Run.
func (m *Manager) Resolve() error {
	// Settled from the declarations each time, so resolving twice describes the
	// same graph rather than one with every edge doubled.
	for _, name := range m.order {
		m.tasks[name].successors = nil
	}
	for _, name := range m.order {
		entry := m.tasks[name]
		for _, follows := range entry.definition.Follows {
			predecessor, known := m.tasks[follows]
			if !known {
				return fmt.Errorf("task %q follows %q, which nothing registers", name, follows)
			}
			predecessor.successors = append(predecessor.successors, successor{name: name})
		}
		for _, follows := range entry.definition.FollowsChanges {
			predecessor, known := m.tasks[follows]
			if !known {
				return fmt.Errorf("task %q follows changes of %q, which nothing registers", name, follows)
			}
			predecessor.successors = append(predecessor.successors, successor{name: name, onChange: true})
		}
	}

	return m.refuseCycles()
}

// refuseCycles walks every task's successors and refuses a graph that comes
// back to where it started. A cycle would otherwise be found by the depth cap,
// once, at four in the morning.
func (m *Manager) refuseCycles() error {
	const (
		visiting = 1
		settled  = 2
	)
	state := make(map[string]int, len(m.order))

	var walk func(name string, path []string) error
	walk = func(name string, path []string) error {
		switch state[name] {
		case settled:
			return nil
		case visiting:
			return fmt.Errorf("task %q follows itself, through %s", name, strings.Join(path, " then "))
		}
		state[name] = visiting
		for _, next := range m.tasks[name].successors {
			// Cloned rather than appended in place: path's backing array is shared
			// across sibling successors, and appending onto it would let one
			// sibling's branch overwrite another's, naming a path in the cycle
			// message that was never actually walked.
			if err := walk(next.name, append(slices.Clone(path), next.name)); err != nil {
				return err
			}
		}
		state[name] = settled

		return nil
	}
	for _, name := range m.order {
		if err := walk(name, []string{name}); err != nil {
			return err
		}
	}

	return nil
}

// Run starts every scheduled task and returns once ctx is done and each has
// stopped. Tasks without a schedule wait for a trigger instead.
func (m *Manager) Run(ctx context.Context) {
	var scheduled sync.WaitGroup
	for _, name := range m.order {
		entry := m.tasks[name]
		if entry.definition.Schedule == nil {
			continue
		}
		scheduled.Go(func() { m.follow(ctx, entry) })
	}
	scheduled.Wait()
}

// Trigger starts one attempt in the background, reporting whether it was
// accepted. An accepted attempt outlives this call, is bounded by ctx, and is
// what Wait waits for. A service already shutting down accepts nothing.
func (m *Manager) Trigger(ctx context.Context, name, argument string) bool {
	entry, known := m.tasks[name]
	if !known || ctx.Err() != nil || entry.definition.paused() {
		return false
	}
	invocation := Invocation{Task: name, Argument: argument, Trigger: TriggerManual}
	release, outcome := m.admit(entry, invocation)
	if outcome != admitStarted {
		// Recorded off the caller's goroutine, the same as an admitted attempt
		// is: refusing is instant, but writing down that it happened is a SQLite
		// round trip a 409 response should not wait on.
		m.triggered.Go(func() { m.refused(ctx, entry, invocation, outcome.detail()) })

		return false
	}
	m.triggered.Go(func() { m.perform(ctx, entry, invocation, release, nil, 0) })

	return true
}

// Request starts one attempt like Trigger, except that a task declaring
// ParkWhenHeld or ParkRequests waits rather than being refused. It reports
// whether the attempt started or is waiting.
func (m *Manager) Request(ctx context.Context, name, argument string) bool {
	entry, known := m.tasks[name]
	if !known || ctx.Err() != nil || entry.definition.paused() {
		return false
	}
	invocation := Invocation{Task: name, Argument: argument, Trigger: TriggerManual}
	release, outcome := m.admitOrPark(ctx, entry, invocation)
	switch outcome {
	case admitStarted:
		m.triggered.Go(func() { m.perform(ctx, entry, invocation, release, nil, 0) })

		return true
	case admitParked:
		return true
	case admitWorking, admitHeld:
	}
	m.triggered.Go(func() { m.refused(ctx, entry, invocation, outcome.detail()) })

	return false
}

// Wait waits for every accepted trigger to finish, and for every parked attempt
// already started; one still parked has not started, and never will once its
// context has ended.
func (m *Manager) Wait() {
	m.triggered.Wait()
}

// NextRunAt reports when a task's next scheduled run is due. A manual or chain
// attempt leaves it standing: only the schedule's own run resets the gap.
func (m *Manager) NextRunAt(name string) (time.Time, bool) {
	entry, known := m.tasks[name]
	if !known {
		return time.Time{}, false
	}

	return entry.nextDueAt.load()
}

// FirstRunAt reports when the initial delay a task is waiting out ends. It
// answers nothing once that delay is over, so a later gap never reads as one.
func (m *Manager) FirstRunAt(name string) (time.Time, bool) {
	entry, known := m.tasks[name]
	if !known {
		return time.Time{}, false
	}

	return entry.firstDueAt.load()
}

// Registered is one task as a surface outside this package reads it.
type Registered struct {
	// NextRunAt is when the next scheduled run is due, zero for a task nothing
	// schedules and while the schedule's own attempt runs.
	NextRunAt time.Time
	// Name is what a trigger asks for.
	Name string
	// Interval is the gap between runs for a task on a fixed schedule, and zero
	// for a task with no schedule or a calendar one: a calendar's gap changes
	// with the wall clock, so no single duration describes it.
	Interval time.Duration
	// Running is how many attempts of this task are in flight.
	Running int
	// Scheduled reports whether the task runs unasked.
	Scheduled bool
	// Paused reports whether nothing may start the task now.
	Paused bool
}

// Tasks lists every registered task in registration order, with what the
// manager knows about each right now.
func (m *Manager) Tasks() []Registered {
	m.mutex.Lock()
	defer m.mutex.Unlock()

	tasks := make([]Registered, 0, len(m.order))
	for _, name := range m.order {
		entry := m.tasks[name]
		nextRunAt, _ := entry.nextDueAt.load()
		var interval time.Duration
		if every, ok := entry.definition.Schedule.(Every); ok {
			interval = every()
		}
		tasks = append(tasks, Registered{
			Name:      name,
			Scheduled: entry.definition.Schedule != nil,
			Paused:    entry.definition.paused(),
			Interval:  interval,
			Running:   entry.inFlight,
			NextRunAt: nextRunAt,
		})
	}

	return tasks
}

// Paused reports whether nothing may start the named task now.
func (m *Manager) Paused(name string) bool {
	entry, known := m.tasks[name]

	return known && entry.definition.paused()
}

// Declarations lists every alert the registered tasks can raise, in
// registration order. It is what an operator is offered a decision about:
// anything not here is something no task ever announces.
func (m *Manager) Declarations() []Declaration {
	declarations := make([]Declaration, 0, len(m.order))
	for _, name := range m.order {
		entry := m.tasks[name]
		if !entry.definition.alerts() {
			continue
		}
		for _, alert := range entry.definition.Notify.Alerts {
			declarations = append(declarations, Declaration{Task: name, Alert: alert})
		}
	}

	return declarations
}

// Holding reports whether any attempt currently holds the named resource, which
// is what makes "something is working on this state" answerable from outside.
func (m *Manager) Holding(resource string) bool {
	m.mutex.Lock()
	defer m.mutex.Unlock()

	if _, taken := m.exclusive[resource]; taken {
		return true
	}

	return m.shared[resource] > 0
}

// follow waits out the initial delay and then runs the task on its schedule
// until ctx is done. Only a tick it parks runs beside it, started by a release.
func (m *Manager) follow(ctx context.Context, entry *registered) {
	delay := entry.definition.InitialDelay()
	due := m.now().UTC().Add(delay)
	entry.nextDueAt.store(due)
	entry.firstDueAt.store(due)
	started := wait(ctx, m.after(delay))
	entry.firstDueAt.clear()
	entry.nextDueAt.clear()
	if !started {
		return
	}
	// A fixed gap runs and then counts. A calendar schedule waits for the time
	// it names: a restart at three on a Wednesday afternoon is not "every Monday
	// at two".
	if _, atStart := entry.definition.Schedule.(firesAtStart); atStart {
		m.scheduled(ctx, entry)
	}

	for {
		next, scheduled := nextDue(entry.definition.Schedule, due, m.now().UTC())
		if !scheduled {
			entry.nextDueAt.clear()

			return
		}
		entry.nextDueAt.store(next)
		if !wait(ctx, m.after(next.Sub(m.now().UTC()))) {
			entry.nextDueAt.clear()

			return
		}
		due = next
		// Cleared before the attempt starts: an attempt overrunning its own gap is
		// due again the moment it finishes, so a stored instant would be past.
		entry.nextDueAt.clear()
		m.scheduled(ctx, entry)
	}
}

// scheduled performs one attempt from the schedule, which is refused on the
// terms a trigger is unless its task parks. Cancellation is checked before starting work rather
// than left to the runner to notice.
func (m *Manager) scheduled(ctx context.Context, entry *registered) {
	if ctx.Err() != nil {
		return
	}
	// A switched-off task waits out its tick rather than leaving the loop, so
	// switching it back on needs no restart. Nothing is recorded: an operator
	// who turned it off is not waiting to be told it did not run.
	if !entry.definition.enabled() || entry.definition.paused() {
		return
	}
	invocation := Invocation{Task: entry.definition.Name, Trigger: TriggerSchedule}
	if m.backingOff(ctx, entry, invocation) {
		return
	}
	release, outcome := m.admitOrPark(ctx, entry, invocation)
	if outcome == admitParked {
		return
	}
	if outcome != admitStarted {
		m.refused(ctx, entry, invocation, outcome.detail())

		return
	}
	m.perform(ctx, entry, invocation, release, nil, 0)
}

// backingOff reports whether a failing task is still being held back from its
// own schedule. It is read from the recorded history rather than kept in
// memory, so a restart neither forgets a backoff nor needs to rebuild one.
func (m *Manager) backingOff(ctx context.Context, entry *registered, invocation Invocation) bool {
	if entry.definition.Backoff.Base <= 0 {
		return false
	}
	faults, lastAt, err := m.store.TaskFaultStreak(ctx, invocation.Task, invocation.Argument)
	if err != nil || faults == 0 {
		// A history that cannot be read must not hold a task back: not running is
		// the more expensive of the two ways to be wrong here.
		return false
	}
	wait := entry.definition.Backoff.delay(faults)
	if m.now().UTC().Sub(lastAt) >= wait {
		return false
	}
	slog.Info("task held back after repeated faults",
		"task", invocation.Task, "argument", invocation.Argument, "faults", faults, "wait", wait)

	return true
}

// perform runs one attempt and then whatever registration declared follows it.
// Resources release before the chain starts, so a successor wanting what its
// predecessor held is not refused by it.
func (m *Manager) perform(
	ctx context.Context,
	entry *registered,
	invocation Invocation,
	release func(),
	visited map[invocationKey]struct{},
	depth int,
) {
	if visited == nil {
		visited = make(map[invocationKey]struct{}, 1)
	}
	visited[keyOf(invocation)] = struct{}{}

	// What follows an attempt follows a successful one, or one that stored
	// something worth building on even though it did not fully succeed. A read
	// that stored nothing at all left every classification standing.
	result := m.attemptAndRelease(ctx, entry, invocation, release)
	if result.Outcome != Succeeded && !result.Advances {
		return
	}
	m.chain(ctx, entry, result.Changed, visited, depth+1)
}

// attemptAndRelease runs one attempt and gives back what it held, whatever
// becomes of the runner. Releasing before the chain is what lets a successor take
// what its parent was holding.
func (m *Manager) attemptAndRelease(
	ctx context.Context, entry *registered, invocation Invocation, release func(),
) Result {
	defer release()

	return m.attempt(ctx, entry, invocation)
}

// chain runs what follows this task, which its registration declared. The
// depth cap and the set of what this chain has run stay as belt and braces
// behind registration refusing a cycle.
func (m *Manager) chain(
	ctx context.Context, entry *registered, changed bool, visited map[invocationKey]struct{}, depth int,
) {
	if len(entry.successors) == 0 {
		return
	}
	if depth >= maxChainDepth {
		slog.Warn("task chain truncated", "depth", depth, "dropped", len(entry.successors))

		return
	}
	for _, next := range entry.successors {
		if next.onChange && !changed {
			continue
		}
		m.runSuccessor(ctx, next.name, visited, depth)
	}
}

// runSuccessor runs one successor, over the arguments its own definition fans
// out to when it declares one, or the single empty argument otherwise.
func (m *Manager) runSuccessor(
	ctx context.Context, name string, visited map[invocationKey]struct{}, depth int,
) {
	entry, known := m.tasks[name]
	if !known || ctx.Err() != nil || entry.definition.paused() {
		return
	}
	arguments := []string{""}
	if entry.definition.FanOut != nil {
		if fanned := entry.definition.FanOut(); len(fanned) > 0 {
			arguments = fanned
		}
	}
	for _, argument := range arguments {
		m.runSuccessorOver(ctx, entry, name, argument, visited, depth)
	}
}

// runSuccessorOver runs one successor over one argument. Work already under
// way is left to finish rather than refused: admission decides that, so
// nothing can change between asking and starting.
func (m *Manager) runSuccessorOver(
	ctx context.Context, entry *registered, name, argument string,
	visited map[invocationKey]struct{}, depth int,
) {
	invocation := Invocation{Task: name, Argument: argument, Trigger: TriggerChain}
	if _, seen := visited[keyOf(invocation)]; seen {
		slog.Warn("task chain asked again for what it had already run",
			"task", name, "argument", argument, "depth", depth)

		return
	}
	// A successor is asked for by something that succeeded, but a task that keeps
	// faulting is hammering whatever it cannot reach whether the asking came
	// from a schedule or from a chain.
	if m.backingOff(ctx, entry, invocation) {
		visited[keyOf(invocation)] = struct{}{}

		return
	}
	release, outcome := m.admitOrPark(ctx, entry, invocation)
	switch outcome {
	case admitWorking, admitParked:
		// The work is happening, which is what the edge asked for, so the rest
		// of the chain treats it as run rather than asking again once it ends.
		visited[keyOf(invocation)] = struct{}{}

		return
	case admitHeld:
		m.refused(ctx, entry, invocation, DetailHeld)

		return
	case admitStarted:
	}
	m.perform(ctx, entry, invocation, release, visited, depth)
}

// attempt runs the task, records what it came to, and reports it. Shutdown
// outranks whatever the runner returned: an attempt it ended did not finish.
func (m *Manager) attempt(ctx context.Context, entry *registered, invocation Invocation) Result {
	startedAt := m.now().UTC()
	result := entry.definition.Run.Run(context.WithValue(ctx, runningKey{}, invocation.Task), invocation)
	if ctx.Err() != nil {
		return Result{Outcome: Cancelled}
	}
	m.record(ctx, entry, invocation, startedAt, result)

	return result
}

// refused records an attempt that never started, saying which kind of busy
// stopped it. Recording it is what makes a task that keeps losing to something
// visible after the contention has passed.
func (m *Manager) refused(ctx context.Context, entry *registered, invocation Invocation, detail Detail) {
	m.record(ctx, entry, invocation, m.now().UTC(), Result{Outcome: Skipped, Detail: detail})
}

// record writes down what an attempt came to. A history that cannot be written
// is one stale line on a status page, so it is logged rather than raised.
func (m *Manager) record(
	ctx context.Context, entry *registered, invocation Invocation, startedAt time.Time, result Result,
) {
	if !result.Outcome.recorded() {
		return
	}
	// Asked before recording, because the question is what this task did last
	// and this attempt is about to become the answer to it.
	alert := m.alertFor(ctx, entry, invocation, result)
	// A wall clock that stepped backwards mid-attempt would leave the store
	// refusing a run that finished before it started, costing the row entirely.
	// No measurable time is the lesser wrong.
	finishedAt := m.now().UTC()
	if finishedAt.Before(startedAt) {
		finishedAt = startedAt
	}
	reference := newRunReference()
	if err := m.store.RecordTaskRun(
		ctx,
		invocation.Task,
		invocation.Argument,
		string(invocation.Trigger),
		startedAt,
		finishedAt,
		string(result.Outcome),
		string(result.Detail),
		reference,
		entry.definition.retain(),
	); err != nil {
		slog.Warn("task run not recorded", "task", invocation.Task, "error", err)

		return
	}
	m.announce(ctx, entry, invocation, alert, alertMessage(invocation, result.Outcome, alert, reference), finishedAt)
	m.checkStale(ctx, entry, invocation, result, reference, finishedAt)
}

// alertFor is what this attempt is announced as, empty when it is not
// announced at all. A fault is announced as the reason it gave; a success is
// a recovery when it ends a run of anything else, and routine otherwise.
func (m *Manager) alertFor(
	ctx context.Context, entry *registered, invocation Invocation, result Result,
) Detail {
	if result.Outcome.alerts() {
		return result.Detail
	}
	if result.Outcome != Succeeded {
		return ""
	}
	// A success is opt-in where a fault is not. A fault nobody declared is
	// still worth hearing about, but a routine success nobody asked for is
	// noise an operator could not have switched off in advance.
	if m.endsAnIncident(ctx, invocation) && entry.definition.declares(DetailRecovered) {
		return DetailRecovered
	}
	if entry.definition.declares(DetailSucceeded) {
		return DetailSucceeded
	}

	return ""
}

// endsAnIncident reports whether this success follows something that was not
// one. Anything else counts, including the not_ready a target awaiting
// authorization records.
func (m *Manager) endsAnIncident(ctx context.Context, invocation Invocation) bool {
	outcome, found, err := m.store.LastTaskOutcome(ctx, invocation.Task, invocation.Argument)
	if err != nil {
		// An unreadable history must not silence what may be the recovery: one
		// message too many costs a line, a withheld recovery costs an alert.
		return true
	}

	return found && outcome != string(Succeeded)
}

// checkStale announces a task that has gone too long without succeeding. A task
// that stopped succeeding raises no new fault once its first one is suppressed,
// so this is asked after every attempt rather than only after a failed one.
func (m *Manager) checkStale(
	ctx context.Context,
	entry *registered,
	invocation Invocation,
	result Result,
	reference string,
	now time.Time,
) {
	// Declared before it can be ruled on, for the same reason a success is: an
	// age nobody asked to hear about is not a fault anyone is waiting for.
	bound := entry.definition.staleAfter()
	if bound <= 0 || !entry.definition.declares(DetailStale) {
		return
	}
	// A success is what freshness is, so it ends the incident rather than being
	// measured against it.
	if result.Outcome == Succeeded {
		m.clearAlert(ctx, invocation, DetailStale)

		return
	}
	lastSuccess, found, err := m.store.LastTaskSuccess(ctx, invocation.Task, invocation.Argument)
	if err != nil || !found {
		return
	}
	// Compared in whole seconds, the same precision the status surface reports
	// an age in: a sub-second remainder must not let this alert and that
	// response disagree on whether the task is stale.
	if now.Sub(lastSuccess)/time.Second < bound/time.Second {
		return
	}
	// Named without an outcome: what is being announced is how long the task has
	// gone without succeeding, not what the attempt that noticed came to.
	m.announce(ctx, entry, invocation, DetailStale, alertMessage(invocation, "", DetailStale, reference), now)
}

// clearAlert forgets that an alert went out, so the next one is not held back
// by a window opened for an incident that is over.
func (m *Manager) clearAlert(ctx context.Context, invocation Invocation, alert Detail) {
	if err := m.store.RecordFailureNotification(ctx, alertCategory(invocation, alert), time.Time{}); err != nil {
		slog.Warn("alert suppression not cleared",
			"task", invocation.Task, "argument", invocation.Argument, "alert", alert, "error", err)
	}
}

// alertCategory names one task's suppression window for one alert, over one
// argument, matching how backoff and staleness are tracked: a fault on one
// target slot does not silence the same reason on another.
func alertCategory(invocation Invocation, alert Detail) string {
	return invocation.Task + ":" + invocation.Argument + ":" + string(alert)
}

// announce sends one alert, no more often than the task's own suppression
// window allows. The window is keyed by the reason and the argument as well
// as the task, so two targets failing for the same reason say so separately.
func (m *Manager) announce(
	ctx context.Context,
	entry *registered,
	invocation Invocation,
	alert Detail,
	message string,
	now time.Time,
) {
	if alert == "" || !entry.definition.alerts() || !m.enabled() {
		return
	}
	m.reportUndeclared(entry, invocation.Task, alert)
	if !m.wanted(ctx, invocation.Task, alert) {
		return
	}
	category := alertCategory(invocation, alert)
	lastSentAt, found, err := m.store.LastFailureNotification(ctx, category)
	if err != nil || (found && now.Sub(lastSentAt) < entry.definition.Notify.Suppress) {
		return
	}
	if err := m.notifier.Send(ctx, entry.definition.Notify.Title, message); err != nil {
		return
	}
	// Nothing is written down as sent until it has been, so a delivery that
	// failed is tried again rather than silenced by its own suppression.
	if err := m.store.RecordFailureNotification(ctx, category, now); err != nil {
		slog.Warn("alert suppression not recorded", "task", invocation.Task, "error", err)
	}
}

// newRunReference names one attempt, in the same twelve hex characters every
// other run in this service is named by. It is random and means nothing on its
// own, which is what makes it safe to send.
func newRunReference() string {
	reference := make([]byte, runReferenceBytes)
	// crypto/rand.Read never returns an error and always fills its argument
	// entirely: it crashes the program rather than answering short.
	_, _ = rand.Read(reference)

	return hex.EncodeToString(reference)
}

// reportUndeclared says once that a task raised something it never declared,
// whatever an operator has decided and whatever the suppression window
// allows — a missing declaration is a fact about this build, not this run.
func (m *Manager) reportUndeclared(entry *registered, task string, alert Detail) {
	if entry.definition.declares(alert) {
		return
	}

	key := declarationKey{task: task, alert: alert}
	m.undeclaredMutex.Lock()
	_, said := m.undeclared[key]
	m.undeclared[key] = struct{}{}
	m.undeclaredMutex.Unlock()

	if !said {
		slog.Warn("task announced something it had not declared", "task", task, "alert", alert)
	}
}

// wanted reports whether an operator wants this alert delivered. One they have
// ruled on is their decision; one nobody has ruled on is announced, because a
// fault nobody has heard of is the one worth hearing about.
func (m *Manager) wanted(ctx context.Context, task string, alert Detail) bool {
	enabled, decided := m.alerts.Wanted(ctx, task, alert)
	if !decided {
		return true
	}

	return enabled
}

// alertMessage says which task is being announced, over what, and why. The
// reason is left off when it only repeats the outcome, and the outcome is
// left off when what is announced is not one attempt's.
func alertMessage(invocation Invocation, outcome Outcome, alert Detail, reference string) string {
	message := invocation.Task
	if invocation.Argument != "" {
		message += " " + invocation.Argument
	}
	if outcome == "" {
		return message + " " + string(alert) + " run=" + reference
	}
	message += " " + string(outcome)
	if alert != "" && string(alert) != string(outcome) {
		message += ": " + string(alert)
	}

	return message + " run=" + reference
}

// admit takes a concurrency slot and the whole resource set together, returning
// what releases them. Nothing is taken unless all of it is available, so an
// attempt can never wait while holding part of what another one needs.
func (m *Manager) admit(entry *registered, invocation Invocation) (func(), admission) {
	m.mutex.Lock()
	defer m.mutex.Unlock()

	return m.admitLocked(entry, invocation)
}

// admitOrPark admits like admit, and parks a refused attempt when its task
// declares that it waits. Parking under the same lock as the refusal is
// what keeps a release from landing between the two and stranding it.
func (m *Manager) admitOrPark(ctx context.Context, entry *registered, invocation Invocation) (func(), admission) {
	m.mutex.Lock()
	defer m.mutex.Unlock()

	key := keyOf(invocation)
	// Joined before admission, so a request landing between a release and its
	// unpark cannot overtake the copy already waiting.
	for _, waiting := range m.parked {
		if keyOf(waiting.invocation) == key {
			return nil, admitParked
		}
	}
	release, outcome := m.admitLocked(entry, invocation)
	parks := outcome == admitHeld && entry.definition.ParkWhenHeld ||
		outcome != admitStarted && entry.definition.ParkRequests && invocation.Trigger == TriggerManual
	if !parks {
		return release, outcome
	}
	m.parked = append(m.parked, parkedAttempt{ctx: ctx, entry: entry, invocation: invocation})

	return nil, admitParked
}

// unpark starts every parked attempt that can now take what it needs, oldest
// first. One whose context has ended is dropped, and one whose work is already
// under way is recorded as refused, unless its task declares ParkRequests.
func (m *Manager) unpark() {
	m.mutex.Lock()
	type admitted struct {
		release func()
		parkedAttempt
	}
	var starting []admitted
	var working []parkedAttempt
	kept := m.parked[:0]
	for _, waiting := range m.parked {
		// A tick waits out a task switched off meanwhile, as it would have unparked.
		if waiting.ctx.Err() != nil || waiting.entry.definition.paused() ||
			waiting.invocation.Trigger == TriggerSchedule && !waiting.entry.definition.enabled() {
			continue
		}
		release, outcome := m.admitLocked(waiting.entry, waiting.invocation)
		switch outcome {
		case admitStarted:
			starting = append(starting, admitted{parkedAttempt: waiting, release: release})
		case admitHeld:
			kept = append(kept, waiting)
		case admitWorking:
			if waiting.entry.definition.ParkRequests {
				kept = append(kept, waiting)

				continue
			}
			working = append(working, waiting)
		case admitParked:
		}
	}
	clear(m.parked[len(kept):])
	m.parked = kept
	m.mutex.Unlock()

	for _, next := range starting {
		m.triggered.Go(func() { m.perform(next.ctx, next.entry, next.invocation, next.release, nil, 0) })
	}
	for _, next := range working {
		m.triggered.Go(func() { m.refused(next.ctx, next.entry, next.invocation, DetailWorking) })
	}
}

// admitLocked is admit for a caller already holding the mutex.
func (m *Manager) admitLocked(entry *registered, invocation Invocation) (func(), admission) {
	wanted := merge(entry.definition.resources(invocation.Argument))
	key := keyOf(invocation)

	if _, working := m.running[key]; working {
		return nil, admitWorking
	}
	if entry.inFlight >= entry.definition.limit() || !m.available(wanted) {
		return nil, admitHeld
	}
	m.running[key] = struct{}{}
	for _, resource := range wanted {
		if resource.Exclusive {
			m.exclusive[resource.Name] = struct{}{}

			continue
		}
		m.shared[resource.Name]++
	}
	entry.inFlight++

	return func() {
		m.release(entry, key, wanted)
		m.unpark()
	}, admitStarted
}

// declarationKey names one alert of one task, for the once-per-build report
// that its declaration does not mention it.
type declarationKey struct {
	task  string
	alert Detail
}

// invocationKey names one task's work over one argument. It is a pair rather
// than a joined string so that no argument can be spelled to collide with
// another task's.
type invocationKey struct {
	task     string
	argument string
}

func keyOf(invocation Invocation) invocationKey {
	return invocationKey{task: invocation.Task, argument: invocation.Argument}
}

// available reports whether every wanted resource is free to take.
func (m *Manager) available(wanted []Resource) bool {
	for _, resource := range wanted {
		if _, taken := m.exclusive[resource.Name]; taken {
			return false
		}
		if resource.Exclusive && m.shared[resource.Name] > 0 {
			return false
		}
	}

	return true
}

func (m *Manager) release(entry *registered, key invocationKey, wanted []Resource) {
	m.mutex.Lock()
	defer m.mutex.Unlock()

	delete(m.running, key)

	for _, resource := range wanted {
		if resource.Exclusive {
			delete(m.exclusive, resource.Name)

			continue
		}
		m.shared[resource.Name]--
		if m.shared[resource.Name] <= 0 {
			delete(m.shared, resource.Name)
		}
	}
	entry.inFlight--
}

// merge folds a wanted set so each name appears once and exclusive wins, which
// keeps a task that names one resource twice from taking it twice.
func merge(wanted []Resource) []Resource {
	if len(wanted) < 2 {
		return wanted
	}

	merged := make([]Resource, 0, len(wanted))
	at := make(map[string]int, len(wanted))
	for _, resource := range wanted {
		index, seen := at[resource.Name]
		if !seen {
			at[resource.Name] = len(merged)
			merged = append(merged, resource)

			continue
		}
		merged[index].Exclusive = merged[index].Exclusive || resource.Exclusive
	}

	return merged
}

func wait(ctx context.Context, signal <-chan time.Time) bool {
	select {
	case <-ctx.Done():
		return false
	case <-signal:
		return true
	}
}

// nextDueAt is when a task's next scheduled run is due, holding a value only
// while one is known. Each store keeps its own copy rather than rewriting a
// value a reader may already hold.
type nextDueAt struct {
	due atomic.Pointer[time.Time]
}

func (s *nextDueAt) store(due time.Time) { s.due.Store(&due) }
func (s *nextDueAt) clear()              { s.due.Store(nil) }

func (s *nextDueAt) load() (time.Time, bool) {
	due := s.due.Load()
	if due == nil {
		return time.Time{}, false
	}

	return *due, true
}
