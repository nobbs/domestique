// Package task owns the service's background activities: what they are, what
// they may not run beside, and when they run.
package task

import (
	"context"
	"slices"
	"time"
)

// admission is why an attempt may or may not start. The two refusals are kept
// apart so a chain can coalesce onto work already happening while still
// recording one that genuinely lost a resource.
type admission int

const (
	// admitStarted means the attempt has taken what it needs.
	admitStarted admission = iota
	// admitWorking means this exact invocation is already being worked on.
	admitWorking
	// admitHeld means a resource or a concurrency slot was not free.
	admitHeld
	// admitParked means it was held and now waits to start on a release.
	admitParked
)

// detail is what a refused admission is recorded as.
func (a admission) detail() Detail {
	if a == admitWorking {
		return DetailWorking
	}

	return DetailHeld
}

// runReferenceBytes is how much randomness names one attempt. Twelve hex
// characters are readable aloud and leave a bounded history nowhere near a
// collision.
const runReferenceBytes = 6

// maxChainDepth bounds how far one attempt's consequences may reach, as a
// backstop behind the set of what a chain has already run.
const maxChainDepth = 8

// defaultRetainedRuns bounds a task's history when it names no bound of its
// own. An hourly task keeps roughly a week that way, and its faults for longer.
const defaultRetainedRuns = 200

// Outcome is the terminal result of one attempt.
type Outcome string

const (
	// Succeeded means the attempt did what it set out to do.
	Succeeded Outcome = "succeeded"
	// Failed means a safe failure stopped it.
	Failed Outcome = "failed"
	// Blocked means a safety gate refused the work.
	Blocked Outcome = "blocked"
	// NotReady means there was nothing it could safely do yet, because a
	// setting is unset or a target still awaits onboarding.
	NotReady Outcome = "not_ready"
	// Skipped means the attempt did no work, because a resource it needs was
	// held or the task was already running as many attempts as it may.
	Skipped Outcome = "skipped"
	// Cancelled means shutdown ended the attempt. It is never a fault.
	Cancelled Outcome = "cancelled"
	// Unchanged means the attempt ran, checked, and found nothing new.
	Unchanged Outcome = "unchanged"
)

// alerts reports whether an attempt with this outcome is worth announcing. A
// refusal is not: something else was working, which is not a fault.
func (o Outcome) alerts() bool {
	return o == Failed || o == Blocked
}

// recorded reports whether an attempt with this outcome is written down. A
// cancelled one cannot write during the shutdown that ended it.
func (o Outcome) recorded() bool {
	return o != Cancelled
}

// Detail is a stable, safe-to-display reason for an outcome. It never carries
// provider response text, a route name, or an upstream identifier.
type Detail string

// Why an attempt did no work: one is this service already busy with the same
// work, the other is it busy with something else.
const (
	// DetailWorking means the same task over the same argument was already
	// being worked on.
	DetailWorking Detail = "already_working"
	// DetailHeld means a resource or a concurrency slot was not free.
	DetailHeld Detail = "resource_held"
)

// What an attempt is announced for besides a fault. They are declared by the
// task and ruled on one at a time, so an operator can silence routine success
// without silencing a recovery or staleness.
const (
	// DetailSucceeded means the attempt did its work and nothing was wrong
	// before it. It is the routine traffic an operator most often switches off.
	DetailSucceeded Detail = "succeeded"
	// DetailRecovered means the attempt succeeded where the one before it did
	// not, ending an incident even for a task whose routine successes are
	// silenced.
	DetailRecovered Detail = "recovered"
	// DetailStale means the task has gone longer than its bound without
	// succeeding — worth raising on its own, since a stopped task otherwise
	// stays quiet once its first failure alert is suppressed.
	DetailStale Detail = "stale"
)

// Result is what one attempt came to.
type Result struct {
	Outcome Outcome
	Detail  Detail
	// Advances lets successors run even when Outcome is not Succeeded, for an
	// attempt whose failure was partial and still stored something worth
	// building on. The attempt's own outcome is unaffected.
	Advances bool
	// Changed reports that the attempt altered what a successor following it
	// through FollowsChanges reads; without it those successors do not run.
	Changed bool
}

// Trigger names what started an attempt. A task whose scheduled behaviour
// differs from what an operator asked for reads it; most do not.
type Trigger string

const (
	// TriggerSchedule is the task's own schedule.
	TriggerSchedule Trigger = "schedule"
	// TriggerManual is an operator asking for the task directly.
	TriggerManual Trigger = "manual"
	// TriggerChain is another attempt that finished and asked for this one.
	TriggerChain Trigger = "chain"
)

// Invocation is one attempt: which task, over which argument, and what started
// it. A task with no arguments is invoked with an empty one.
type Invocation struct {
	Task     string
	Argument string
	Trigger  Trigger
}

// runningKey addresses the name of the task an attempt belongs to.
type runningKey struct{}

// Running is the name of the task whose attempt ctx belongs to, empty outside
// one. It is for naming what work was done for, never for deciding anything.
func Running(ctx context.Context) string {
	name, ok := ctx.Value(runningKey{}).(string)
	if !ok {
		return ""
	}

	return name
}

// Runner performs one attempt.
type Runner interface {
	Run(ctx context.Context, invocation Invocation) Result
}

// RunnerFunc adapts a plain function to Runner.
type RunnerFunc func(ctx context.Context, invocation Invocation) Result

// Run calls f.
func (f RunnerFunc) Run(ctx context.Context, invocation Invocation) Result {
	return f(ctx, invocation)
}

// Notify is what the layer announces about one task. A task declares it once;
// which of its alerts actually reach anyone is a separate question.
type Notify struct {
	// Alerts are the reasons this task can be announced for, so an operator can
	// rule on each separately rather than discovering one by being woken by it.
	Alerts []Detail
	// Suppress is how long one alert silences the next for the same reason,
	// so a failing task doesn't repeat the same message every tick.
	Suppress time.Duration
}

// Announcement is one alert as it goes out, in the layer's own stable words.
type Announcement struct {
	Task     string
	Argument string
	// Outcome is what the attempt came to. Empty when no single attempt is
	// announced but how long the task has gone without succeeding.
	Outcome Outcome
	Alert   Detail
	// Reference names the recorded attempt. It is random and safe to send.
	Reference string
}

// Declaration is one alert a registered task can raise.
type Declaration struct {
	Task  string
	Alert Detail
}

// Backoff holds a failing task back from its own schedule, doubling the wait
// with each consecutive fault. It is a floor under the next attempt, never a
// ceiling: a schedule due after the backoff has expired still waits for its
// own time.
type Backoff struct {
	// Base is the wait after the first fault. Zero is a task with no backoff,
	// which retries on its ordinary schedule.
	Base time.Duration
	// Cap bounds the doubling and is never shorter than Base — registering a
	// backoff without one is refused, since uncapped doubling reaches days
	// within a morning.
	Cap time.Duration
}

// delay is how long a task with this many consecutive faults waits. The first
// fault waits Base, the second twice that, and so on to Cap.
func (b Backoff) delay(faults int) time.Duration {
	if b.Base <= 0 || faults <= 0 {
		return 0
	}
	wait := b.Base
	for range faults - 1 {
		wait *= 2
		if wait >= b.Cap {
			return b.Cap
		}
	}

	return min(wait, b.Cap)
}

// Resource is state an attempt needs before it may start. Two attempts wanting
// the same name serialize unless both want it shared.
type Resource struct {
	Name      string
	Exclusive bool
}

// Definition registers one task.
type Definition struct {
	Run Runner
	// Schedule is when the task runs unasked. Nil is a task only a trigger
	// starts.
	Schedule Schedule
	// Notify is what this task is announced for and how often it may be.
	// Nil is a task nothing is announced about.
	Notify *Notify
	// InitialDelay is how long the first scheduled run waits after start. It is
	// read once, when the schedule starts.
	InitialDelay func() time.Duration
	// StaleAfter is how long this task may go without succeeding before it is
	// announced as stale. Nil is a task nothing is expected of on a clock.
	StaleAfter func() time.Duration
	// Enabled is whether the schedule may start this task, read at each tick so
	// switching it off pauses the schedule rather than ending it. Nil is always.
	// It governs unattended runs only: an operator asking has already decided.
	Enabled func() bool
	// Paused is whether this task may not run at all: neither its schedule, a
	// chain nor an operator starts it, and nothing is recorded. Nil is never.
	Paused func() bool
	// Resources are what an attempt over this argument must hold before it may
	// start. Nil needs nothing, so nothing can refuse it.
	Resources func(argument string) []Resource
	// FanOut names the arguments a chain asking for this task fires it over,
	// one invocation each, instead of the single empty-argument invocation
	// every other task's successors get. It exists so backoff and history stay
	// keyed per argument, rather than one fault holding back every slot a task
	// with an empty argument would otherwise cover. Nil means one invocation,
	// the empty argument.
	FanOut func() []string
	// Name identifies the task and is what a trigger asks for.
	Name string
	// Follows names the tasks this one runs after, and is the whole graph: an
	// edge to a task nobody registered, or one that closes a cycle, is refused
	// at registration rather than found by a depth cap at runtime. Each edge
	// fires on its own — a task following two of them runs after either one.
	Follows []string
	// FollowsChanges are edges like Follows that fire only after an attempt
	// reporting Changed, for a successor with nothing to do when nothing moved.
	FollowsChanges []string
	// Backoff holds this task back from its own schedule while it keeps
	// faulting. Its zero value is a task that retries on schedule regardless.
	Backoff Backoff
	// Concurrency is how many attempts of this task may run at once. Zero means
	// one, so registering a task never introduces parallelism by accident.
	Concurrency int
	// ParkWhenHeld keeps an attempt the schedule, a chain or Request asked for
	// while what it needs is held, and starts it on a release. At most one waits
	// per argument, in memory only; Trigger is still refused at once.
	ParkWhenHeld bool
	// ParkRequests keeps an attempt Request asked for whatever is under way, the
	// same work included: that attempt may have read its inputs before they
	// changed. A schedule, a chain and Trigger are still refused.
	ParkRequests bool
	// Retain is how many of this task's attempts are kept. Zero means the
	// default; the store keeps some beyond that count, as RecordTaskRun says.
	Retain int
}

// declares reports whether this task said in advance that it could be
// announced for this reason.
func (d *Definition) declares(alert Detail) bool {
	return d.Notify != nil && slices.Contains(d.Notify.Alerts, alert)
}

// alerts reports whether anything is announced about this task.
func (d *Definition) alerts() bool {
	return d.Notify != nil
}

// staleAfter is how long this task may go without succeeding, zero when it is
// not expected to on a clock.
func (d *Definition) staleAfter() time.Duration {
	if d.StaleAfter == nil {
		return 0
	}

	return d.StaleAfter()
}

// enabled reports whether the schedule may start this task now.
func (d *Definition) enabled() bool {
	return d.Enabled == nil || d.Enabled()
}

// paused reports whether nothing may start this task now.
func (d *Definition) paused() bool {
	return d.Paused != nil && d.Paused()
}

// resources is the set this argument needs, empty when the task named none.
func (d *Definition) resources(argument string) []Resource {
	if d.Resources == nil {
		return nil
	}

	return d.Resources(argument)
}

// retain is how many of this task's attempts are kept.
func (d *Definition) retain() int {
	if d.Retain < 1 {
		return defaultRetainedRuns
	}

	return d.Retain
}

// limit is how many attempts may run at once.
func (d *Definition) limit() int {
	if d.Concurrency < 1 {
		return 1
	}

	return d.Concurrency
}
