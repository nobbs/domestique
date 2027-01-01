# Domestique task layer specification

**Status:** accepted

This specification is subordinate to [the service contract](service.md). It
defines what the service runs in the background, what those activities may not
run beside, and when they run.

## Purpose

Every background activity in the service is a task. One layer owns registering
them, keeping them off each other's state, starting them on a schedule, and
waiting for them at shutdown. No package starts a goroutine of its own to do
recurring work.

## Vocabulary

A **task** is a named activity. An **argument** narrows one attempt to a part of
what the task covers — a target slot, for instance — and a task that covers only
one thing takes an empty argument. An **invocation** is one attempt: its task,
its argument, and what started it. An **outcome** is what an attempt came to; a
**detail** is a stable, safe-to-display reason for it, and never carries provider
response text, a route name, or an upstream identifier.

The outcomes are:

~~~text
succeeded   the attempt did what it set out to do
failed      a safe failure stopped it
blocked     a safety gate refused the work
not_ready   a setting is unset, or a target still awaits onboarding
skipped     it did no work: see its detail for which kind of busy stopped it
cancelled   shutdown ended it; never a fault
unchanged   it ran, checked, and found nothing new
~~~

## Run history

Every attempt is recorded, with one exception: one that shutdown `cancelled`
cannot write during the shutdown that ended it. A parked attempt is recorded
when it runs, or as refused when it finds its very work already under way; a
request that joins one already waiting is recorded by that one, and one still
waiting at shutdown is not recorded.

A refusal is recorded, and says which kind of busy stopped it: this service
working on the very same thing, or working on something else that held what the
attempt needed. They are the answer to why something did not run, and that is
only answerable afterwards if it was written down.

A chain successor is the exception. One asking for work already under way is
dropped rather than refused, because the work is happening — which is what the
successor wanted — and the rest of the chain counts it as run.

History is bounded per task, so a task running every few minutes cannot evict
the history of one running weekly. A task keeps its last 200 attempts. Beyond
those it keeps its failed and blocked attempts for 90 days, because a fault is
often looked into weeks after it happened, and at most 2160 of them, which is an
hourly task faulting on every run of those 90 days. A page that far back
therefore shows the faults without the attempts between them.

The most recent attempt over each argument is kept whatever its age: it is what
that argument last came to. So is its most recent success, which is what ends a
[fault streak](#backoff): without it, two faults weeks apart would read as
consecutive.

What started an attempt is written down with it — its own schedule, an operator,
or the attempt it followed. It is the difference between a run somebody asked for
and one nobody was watching, which is the first thing a reader of the history
wants to know. An attempt recorded before this was written down carries none, and
reads as unknown rather than as scheduled.

A history that cannot be written is logged and does not change what the attempt
came to. Losing a row costs a stale line on a status page.

## Mutual exclusion

A task declares the **resources** an attempt needs, each held either shared or
exclusively. Two attempts wanting the same resource run together only when both
want it shared. An attempt takes its whole set or none of it, so no attempt ever
waits while holding part of what another one needs.

A resource that is held refuses the attempt rather than queueing it, and a
refused attempt reports `skipped`. Most tasks here would rather run again later
than pile attempts on the same state.

The activity tasks (`activity:record`, `activity:poll`, `zwift:poll`, `mywhoosh:poll`,
`activity:derive`, `activity:analyse`) and `ridemodel:calibrate` are the
exception: their later is too far away. A rider's ride arrives once, by webhook,
and the schedules that would pick it up again start in the same instant as each
other. A calibration falls due in the same instant as an hourly derivation, and
one refused then would lose its week. So an attempt of theirs that
the schedule, a chain or the webhook asked for **parks** instead: it waits,
unrecorded, and starts as soon as a release leaves what it needs free. At most
one attempt waits per task and argument, a later request joining it. An operator
asking is still refused at once, so the answer to pressing Run is immediate.
Parked attempts live in memory only: a restart forgets them, and the next
scheduled poll is the backstop, which parking also keeps from losing its race.

`surface:index` parks only the rebuild a saved region list asks for, and parks it
even behind an attempt over the same argument: that build read its regions when
it started, so it is not the work the save wants. The schedule and an operator
are still refused. A restart that forgets the parked rebuild, or cuts one short,
finds the index built from other regions than the saved ones and treats it as
[overdue](configuration.md#surface-classification).

`ridemodel:predict` does not park. Its later is near, because every successful
source read asks for it again, and parked it would be offered that read's release
ahead of `sync:target`, which does not park and would be refused.

Resources describe state, not tasks. Everything that reads or writes the trusted
inventory takes `inventory`, whichever task asked, so no two of those overlap. A
surface index build takes `surface-index`, touches neither, and runs beside them.
A routing-segment refresh takes `segments`, the directory the routing engine
reads, and nothing this service itself reads: a plan's geometry is stored when
it is saved, and a source read of the local provider reads that store, never
the engine, so a tile replaced mid-read changes no route. The engine is asked
only by a preview and a save, which hold no resource; the download runs beside
everything and each tile is swapped by one rename at its end.
Reading a rider's recorded activities takes `activities`: it reaches the same
Wahoo account a reconciliation does, but writes only activity rows, so it runs
beside `inventory` rather than waiting behind it.

## Concurrency

A task's concurrency limit is how many of its attempts may run at once. It
defaults to one, so registering a task never introduces parallelism by accident.
The limit and the resource set are taken together or not at all.

## Chains

A task declares the tasks it follows, and that declaration is the whole graph:
an edge naming a task this build does not register, or one that closes a cycle,
is refused when the graph is resolved rather than found by a depth cap at four
in the morning.

An attempt releases its resources before its chain starts. A successor wanting
what its parent held would otherwise be refused by its own parent, which is the
usual case rather than the exception. A parked attempt is offered the release
first, so an activity task's successor can find it taken and park in turn.

A successor asking for work already under way is dropped, not refused: the work
is happening, which is what the successor wanted. A successor losing a resource
to something unrelated is a refusal, and is recorded as one, unless its task
parks.

The depth limit and one chain's set of what it has already run sit behind
registration's cycle refusal, as belt and braces — a chain runs in order, so
branches share that set rather than each starting from a copy.

These chains are registered:

~~~text
sync:source       stored an inventory     ->  sync:target
sync:source       stored an inventory     ->  surface:annotate
sync:plan         changed stored plans    ->  surface:annotate
surface:index     installed a new map     ->  surface:annotate
sync:source       stored an inventory     ->  ridemodel:predict
sync:plan         changed stored plans    ->  ridemodel:predict
ridemodel:calibrate  fitted a pair        ->  ridemodel:predict
activity:poll     stored recorded rides   ->  activity:derive
activity:record   stored one ride's file  ->  activity:derive
activity:record   stored one ride's file  ->  zwift:poll         (reads Zwift only for a target holding a held ride)
zwift:poll        stored indoor rides     ->  activity:derive
activity:record   stored one ride's file  ->  mywhoosh:poll      (reads MyWhoosh only for a target holding a held or a withheld ride)
mywhoosh:poll     stored indoor rides     ->  activity:derive
sync:source       changed the library     ->  activity:derive
sync:plan         changed stored plans    ->  activity:derive
activity:derive   derived stored rides    ->  activity:analyse   (only with a token)
~~~

A calibration that fitted a new pair makes every stored prediction stale, so it
asks for a prediction pass the same way a rebuilt index asks for a
classification.

A rebuilt index makes every stored classification stale, and nothing else
notices that. Prediction does not read the ground classification, so it follows
the read directly: a new inventory is the only thing that leaves a stage
without a current predicted time.

## Scheduling

A task with a schedule runs unasked. The schedule answers when a task last due
at one instant is due again, and is read again before each wait, so an operator
editing a cadence changes the next gap rather than needing a restart.

The first run of a process waits out an initial delay. A gap that has already
elapsed when the previous run finished starts the next run at once rather than
queueing the ones it missed, and the cadence carries on from there.

A task with no schedule runs only when something asks for it.

### Fixed gaps and calendars

A fixed gap has no time of its own to wait for, so it runs as soon as its
initial delay is out and counts from there. A calendar schedule names a
wall-clock time — a time of day, or a weekday and a time of day — and waits for
it: restarting the service at three on a Wednesday afternoon is not "every
Monday at two". A schedule that says nothing about which it is is treated as a
calendar one, which is the safer of the two to be wrong about.

A calendar schedule reads the service's own zone rather than the host's, and
reads it again before each wait. A run that was missed because the service was
not running is not made up: the next occurrence is the next one, not the one
that has already gone.

Where the wall clock skips the hour a schedule names, the run rolls forward into
the hour that does exist. Being an hour of wall clock late costs less than being
skipped until the clocks go back. Where an hour happens twice, the run happens
in the first of them.

No task this build registers uses a calendar schedule today — every one runs on
a fixed gap or only when asked — but the mechanism is layer infrastructure
rather than a feature built for one task, and stays available for whichever
task next needs a wall-clock time rather than an interval.

### Backoff

A task may hold itself back from its own schedule while it keeps faulting. The
wait doubles with each consecutive fault, from a base to a cap; a base without a
cap is refused where the task is registered, because uncapped doubling reaches
days within a morning, which is a task that has stopped rather than one waiting
longer.

The wait is a floor under the next attempt, never a ceiling. A schedule due after
the backoff has expired still waits for its own time.

What counts as a fault is a failed or blocked attempt. A success ends the
streak. Anything else — a refusal because something else held what the task
needed, a run that found nothing to do — is passed over: the task was busy, not
broken.

The streak is read from the recorded history rather than kept in memory, so a
restart neither forgets a backoff nor has to rebuild one, and it is counted per
argument: one target slot failing does not hold back another. A history that
cannot be read holds nothing back, because not running is the more expensive of
the two ways to be wrong.

Nothing is recorded about an attempt that was held back. The task is already in
its history as failing, and a row per suppressed tick would bury that under the
waiting.

A backoff never refuses an operator. Asking is a decision already made, and the
attempt they ask for is also the way out: a success ends the streak.

## Pausing

A task that serves only an area an operator has
[switched off](configuration.md#features) is paused. Unlike the schedule switch,
which governs unattended runs alone, a pause refuses every start: the schedule,
a chain, the Wahoo receiver, an operator, and an attempt already parked. Nothing
is recorded about a start it refused. An attempt under way when the pause begins
finishes, and what follows it does not run if that is paused too.

While paused a task is left out of `GET /v1/tasks` and of the alert matrix, and
its name is answered as one this build does not register. Its history and its
schedule switch are kept.

The planner pauses `sync:plan`. Rides pause `activity:poll`, `activity:record`,
`zwift:poll`, `mywhoosh:poll`, `activity:derive`, `activity:analyse`, `activity:reanalyse` and
`ridemodel:calibrate`. No switch pauses `sync:source`, `sync:target`,
`sync:clear`, `surface:annotate`, `surface:index` or `ridemodel:predict`: the
library and its copies on Wahoo depend on them. A published plan a paused
`sync:plan` left undelivered is delivered by the next `sync:target`, which
reconciles plans with every other route.

## The HTTP surface

`GET /v1/tasks` lists every background activity this build registers, in
registration order, with what is known about each right now: whether it runs
unasked, how many attempts are in flight, and when the next scheduled run is
due. A task nothing schedules reports no due time, and neither does one whose
own scheduled run is under way — an attempt that overruns its gap is due again
the moment it finishes, so nothing said beforehand would still be true. Both
read as absent rather than as the zero instant.

A task running because somebody asked for it, or because it follows something
that finished, still reports its due time. That run did not disturb the
schedule, which is still waiting out the gap it was already waiting out, so the
instant is as true during it as it was before. Attempts in flight and the next
due time answer different questions, and a page may well show both.

`POST /v1/tasks/{name}/run`, and `POST /v1/tasks/{name}/run/{argument}` for one
over an argument, start a single attempt on exactly the terms a schedule starts
one. `202` means the attempt was accepted and continues independently of the
request. `409` means it was refused, which is not a fault: either this exact
work is already happening, or something it needs is held by another run.

`PUT /v1/tasks/{name}/schedule` sets whether the schedule may start one task,
and answers with the registered tasks as they now stand. It writes the switch
described below, and like it governs unattended runs only.

`GET /v1/tasks/runs` serves what the activities have been doing: one page of the
recorded history, newest first, over every task or over the one a `task` filter
names. Each attempt carries what started it, what it was over, what it came to
and why, and the reference an alert about it quotes — the aggregate it was
recorded as, and nothing about what it touched.

A page ends with the cursor for the one after it, absent where the history ends.
The cursor is a position rather than a name, so it still resolves after the
attempt it was taken from has been pruned, and it carries the whole recency
tuple: a refusal recorded off the caller's goroutine can commit its row after a
later attempt's, so a position by insertion order alone would page straight past
it. One this service did not issue is refused rather than answered with the
newest page, which would silently restart the walk.

A name this build does not register is refused, whether it names the task a run
was asked for or the filter a page was asked over, so a page built against a
different build asks for nothing that silently does nothing.

## The service timezone

One zone for the whole service, not one per reader. A run happens once, and it
has to happen at a time somebody chose; a forecast hour has to describe where
the rider reads it. It is an IANA zone name, defaulting to `Europe/Berlin`.

A zone this binary cannot load is refused where it is entered and at startup,
because a calendar schedule reading it would have no answer to when it is next
due. The zone database travels inside the binary rather than depending on what
the runtime image carries.

## Shutdown

An attempt is bounded by shutdown, and by whatever bounds the work it does.
Shutdown cancels every scheduled task, waits for each to stop, and then waits for
whatever a manual trigger started. An attempt that shutdown ended reports
`cancelled` whatever it had managed to return, because it did not finish, and
that is never a fault.

Once shutdown has begun nothing new starts. A trigger is refused, and a schedule
whose wait ended at the same instant as the cancellation does not run: waiting
watches the clock and the context together and may report either, so the answer
is checked rather than inferred.

## The registered tasks

| Task | Argument | Resources | Schedule |
| --- | --- | --- | --- |
| `sync:source` | source provider, or none for every one | `inventory` exclusive | every hour |
| `sync:target` | target slot, or none for every one | `inventory` exclusive | every six hours |
| `sync:clear` | target slot | `inventory` exclusive | none |
| `sync:plan` | plan id, or none for every plan | `inventory` exclusive | every fifteen minutes, and only when a routing engine is configured |
| `surface:annotate` | none | `inventory` exclusive | none |
| `ridemodel:predict` | none | `inventory` exclusive | none |
| `surface:index` | none | `surface-index` exclusive | the configured rebuild interval |
| `activity:poll` | target slot, or none for every one | `activities` exclusive | every twelve hours |
| `activity:record` | target slot and workout id | `activities` exclusive | none |
| `zwift:poll` | target slot, or none for every one | `activities` exclusive | every six hours |
| `mywhoosh:poll` | target slot, or none for every one | `activities` exclusive | every six hours |
| `activity:derive` | target slot, or none for every one | `activities` exclusive | every hour |
| `ridemodel:calibrate` | none | `activities` exclusive | every week |
| `activity:analyse` | target slot, or none for every one | `activities` exclusive | every hour, and only when a token is configured |
| `activity:reanalyse` | target slot and workout id | `activities` exclusive | none, and only when a token is configured |
| `planning:segments` | none | `segments` exclusive | every week, and only when a routing engine is configured |

`sync:plan` pushes one plan, or every plan for none, onto the targets stale on
it ([pushing a plan](sync-lifecycle.md#pushing-a-plan)). A plan's replace or
delete starts it over that plan, and nothing waits for the scheduled halves:
the push is the admin's own act, so it runs with either half switched off. Its
schedule is the retry, not the timely path — a start refused because another
task held the inventory is not queued, and the next sweep pushes whatever a
target is still stale on. A sweep that changed no stored plan and found every
target current contacts no target and is recorded as unchanged; a push that
changed the stored plans asks for their enrichment even when it reached no
target. Without a routing engine nothing starts
it and nothing schedules it; it is still registered because the enrichment
passes follow it.

`zwift:poll` reads the same rows from a rider's own Zwift account, under the
same exclusivity: it stores the indoor rides that account recorded and removes
the head unit's copy of each once it holds the platform's own samples, which is
the one place a poll removes an activity
([service.md](service.md)). A rider who has entered no Zwift credentials is
skipped rather than failed — most riders have none, and there is nothing there
to read — and a refused sign-in is reported as an authorization failure without
marking a grant for renewal, because what it asks for is a password re-entered
rather than a grant re-issued. Only Zwift refusing the email and password
themselves, a `400` or `401` to the sign-in request, is kept as a refusal
([configuration.md](configuration.md)): the pair is then not sent again, and
the poll is reported as not ready, until the rider saves one. Any other failure
is tried again at the next poll. Run by the edge from `activity:record`, it
reads Zwift only for a target holding a head unit's indoor ride inside the
analysis hold below, and otherwise answers without a request: the edge exists so
the Zwift copy replaces the head unit's before either is analysed, not to poll
Zwift for every ride a webhook delivers.

`mywhoosh:poll` does the same for a rider's own MyWhoosh account, and is also
started when a rider saves it. The edge from `activity:record` lets it through
for one more reason: a ride Wahoo refused within the last hour, because Wahoo
may notify of a ride another app recorded and then withholds it. A sign-in
refused as wrong is an authorization failure, and `changed` is an answer this
service does not understand. An account whose sign-in waits for the rider's
approval, or is in use on another device, is reported as not ready: nothing
failed, and the account page says what the rider can do
([service.md](service.md#recorded-activities)).

`activity:poll` stores cycling alone. A rider's account may record any sport
their device or app supports, and the poll keeps only what the provider counts
as cycling — a run, a walk, a swim or a strength session is passed over rather
than stored, so nothing downstream has to know it was ever listed. This is a
read-side filter, not a deletion gate: the poll still never removes an activity
the account no longer lists.

It fills a stored ride's samples newest first, starting no further fill once a
wall-clock budget per run is spent, under a hard ceiling on how many rides one
run may fill. A ride recorded this morning is therefore filled on the first poll
that sees it rather than behind whatever history is still backfilling, and a run
holds the exclusive `activities` resource for that budget plus the one fill that
was under way when it ran out.

After the rides still awaiting their first samples, a poll re-reads the stored
rides whose samples predate the current record schema, also newest first,
under the same budget and ceiling: a schema re-read never crowds out a ride
that has never been read at all, and proceeds at the pace the first download
took. The re-read replaces a ride's samples whole, exactly as a first download
does, and leaves its derived rows for `activity:derive` to settle again. A ride
whose file has since gone missing or been withdrawn is marked unreadable
exactly as a first download would be, keeping whatever samples it already has
rather than losing them to a re-read that found nothing.

`activity:derive` works out what each stored ride says about how hard it was,
from the samples already stored and the rider's own profile
([the profile](service.md)). Every training figure it produces reads no position
and no altitude, so a ride recorded on a trainer is scored exactly as one ridden
outdoors. The one thing it derives from the track is the estimated power a
bicycle with no meter would otherwise have none of, which is kept apart from
every one of those figures and feeds none of them. It also works out the plain
figures the ride's sensors came to on their own — the mean heart rate, cadence
and measured power, and the highest heart rate — which need no profile but are
stored and served beside the load figures. It derives only
the rides that are owed one: those never derived, those whose stored row
records profile values that differ from the rider's current ones, and those
whose row an earlier derivation wrote and so cannot hold every figure this one
produces. A ride still
awaiting its file has nothing to derive from and waits for the fill. A ride the
derivation yields nothing for has its row removed rather than written as a row
of nothing, so a profile edit that takes a parameter away takes its numbers
with it. A slot nobody owns, and a rider who has entered no profile at all,
leave the rides untouched rather than failing.

The pass that matches a ride to its library route also times it over the route:
its attempts at the route's climbs, and its moving time read every hundred
metres along the route for a ride that ran it the way it is stored
([measurement.md](measurement.md#ahead-of-prediction)). Both are written with the
match, in one transaction, and are derived again whenever the match is.

The same task also records what each ride was actually ridden through, which is
independent of the profile and of everything above: a rider who has entered
nothing still rode through weather. A ride is asked about **once**, after its
samples are stored, and whatever comes back — including nothing — is recorded as
having been asked, so a ride the provider has no data for costs one request
rather than one on every run. A provider failure is not recorded that way: it is
a run to try again, not an answer. A bounded few rides are asked about per
target per run, so a backfill of a whole stored history never contends with the
course forecasts a rider is waiting on, and one ride is asked at one coordinate
per step of it, both ends included, up to a day's worth of them. A step is a
quarter of an hour for a ride recent enough for the forecast endpoint and an
hour for anything older, which is all the reanalysis behind it has — so the step
a ride was given is the step it keeps, and a history reaching back years stays
hourly whatever is asked of it now. That ceiling on coordinates holds whichever
the step, so a long ride at the finer one is sampled more coarsely in space than
in time: the weather moves faster than the rider. Each stored step is the
reading of the coordinate nearest it in time rather than a mean across the
route, so the step says what the rider rode through and not what the weather did
along the whole of it — a headwind that became a tailwind is the point. A
weather code is not a quantity: where a step was asked at more than one
coordinate, it keeps the worst of them. Neither pass holds the other back, and
the run reports whichever came to the more serious thing.

`activity:analyse` asks a language model what to make of each ride that has
been derived and not yet analysed ([what is sent and stored](service.md#recorded-activities)).
It and the edge that reaches it are registered together, and only when the
operator has configured a Claude API key: a deployment without one
lists no such task, resolves a graph with no such edge, and offers no decision
about its alerts. It follows `activity:derive` and holds the same resource,
because it reads exactly the rows the derivation writes, and it fans out over
targets the same way. It is owed a ride that has a derived row, no analysis
row, and started after the analysis was enabled — an instant this
service records the first time it starts with a key and keeps as runtime
state — so its edge carries no argument and a run with nothing owed asks
nothing. There is no backfill: a ride started before that instant stays
unanalysed, even one stored after it, and a ride whose analysis stands is never asked about again.
A head unit's indoor ride of a rider with a Zwift or MyWhoosh account is held until it
ended more than seven hours ago — one interval of either's poll and an hour —
because that poll replaces it with the platform's copy and the analysis would go with
it: by then it has been replaced, and that copy is the one owed, or it is
the only copy there is. A
ride whose derivation yielded nothing is not owed one, and a derivation that
removes a ride's derived row removes its analysis in the same transaction, so
a profile edit that takes a ride's figures away takes what was said about them
too — and a later derivation that gives the ride figures again leaves it owed
again, because what was said before was about figures that no longer exist.
That is the one way a run analyses a ride twice, and it costs one request per
such edit. `activity:reanalyse` is the other: an administrator's request over
one ride, registered with `activity:analyse` or not at all and started by the
activity endpoint alone, so `RunTask` refuses it as it refuses `activity:record`.
It asks about the ride its argument names whenever it started and whatever
stands, under the same exclusivity, and stores the answer only when it fits the
bound; a failed request records its category on the run and leaves the stored
analysis untouched. It has no schedule and raises no alert, because the
administrator who asked is the one watching. The analyses a prompt carries for context are the same target's, newest
first, at most five. Unlike the weather,
which is asked once and recorded either way, an analysis that fails is not
recorded as asked: the usual reason is a rate or spend limit, which is
temporary, so the ride stays owed and the run faults
into the ordinary backoff. Each ride costs one request to the Claude API, billed
per use, with a bounded timeout and no tool enabled. A run asks
about a bounded few rides per target, oldest owed first, and ends at the first
failed request with the rest still owed, so neither a week away nor an outage
holds the `activities` resource past that bound times the timeout. It also runs
hourly, because the edge alone would not try again: a derivation that already
succeeded is not repeated, so a ride left owed by a failed request would wait
for the next new ride rather than the next hour. A scheduled run with nothing
owed asks nothing and costs a query per target. An answer is stored only when
it is the document the schema asks for, with a summary that fits the contract's
bound: non-empty and at most two thousand characters. An answer that does not
parse, names a kind of ride the schema does not, or carries an empty or longer
summary is `unusable`, as is one the model declined, was cut off in, or left
unanswered until the request timed out. A timeout that follows a failed try of
the same request is the API's failure, so it is `executable`. The ride
stays owed until its third unusable answer, because each one may be billed; after
that a run passes it over, across restarts too, and only an administrator's
re-analysis asks again. The count starts again only when a
derivation of the ride yields no figures; figures derived anew keep it. No other
failure counts against a ride, since it says nothing about it. The prompt carries the ride's
recording as five-second means, cut at six hours so a long day costs a bounded
request. The log carries
counts, the tokens each answer is billed by among them, and the alert one stable
failure category — `token` for a refused key, `allowance` for a rate limit, a
spend limit or missing credit, `executable` for an API that failed or could not
be reached, answer `unusable`, or `state` when stored state could not be read — and neither ever carries the prompt or the
answer. Every target shares the one key and API, so a run over
all of them ends at the first failure of either rather than meeting it again
once per target; `state` and `unusable` are one target's own and end only that
target's part. The log names the HTTP status of a request the API refused.

A Wahoo webhook starts `activity:record` for the target and workout it names,
ahead of the schedule and under the same `activities` exclusivity — a delivery
that arrives while another activity task holds them parks and starts once they
are released ([mutual exclusion](#mutual-exclusion), [the receiver](service.md)). It reads that one
workout and, where its entry carried no summary, that summary: two requests at
most, where a poll re-lists the account. The notification decides nothing —
recordability, whether the ride is already stored, and every total come from
what Wahoo answers — so an activity it names that this service does not record
or already holds leaves the store as it was. An argument that is not a slot and
a workout id fails as `argument`, which only a caller other than the receiver
produces: the HTTP surface answers `404` for this task rather than starting it.

The read takes a library the same way the targets take a slot: none is every
one that exists, a name is that one alone. One task rather than one per
library, because the library list is a runtime setting and tasks are
registered at startup, so a library added through the settings page would
otherwise wait for a restart. Targets are one task for a related but
different reason: which targets exist is not a setting at all, so a fixed set
of per-target tasks could never be registered for one — a rider connecting
mid-run has to reach the schedule's next tick, not a restart, the same as
a library would.

`sync:target` follows the read. `surface:annotate` follows both the read and the
index rebuild, and runs after each: either alone leaves stages wanting it.
`ridemodel:predict` follows the read, alongside classification and for the same
reason: a new inventory leaves stages wanting a prediction, and it follows a
calibration for the same reason again. `activity:derive` follows both readers of recorded samples and holds the same
resource they do, because it reads exactly the rows they write: a ride whose
file has just landed is derived on the same cycle rather than the next one. It
also follows both writers of the library, the read and the plan push, because
a changed library owes every ride a fresh route match: the rides are rematched
on the cycle that changed it rather than at the next hourly run. Unlike every
other edge, these two fire only when the attempt reports that it changed the
stored library, so an hourly read that found the library as it was starts no
derivation. New
samples and a profile edit both start it — the second directly, from the
settings write, over that rider's own targets — but neither reaches a history
already stored: a poll over rides that are all synced reports unchanged, so
nothing follows it, and the weather half asks about only the bounded few rides
per target described above, where the training figures derive every ride owed
one. It therefore also runs hourly, which asks about a stored history over
successive runs without an administrator pressing Run once per bound. A
scheduled run takes every target, so the upstream cost of the cadence is that
bound times the number of targets an hour rather than the bound itself; a run
with nothing owed derives nothing and asks no upstream anything, leaving a
query per target. It fans out over targets, as `sync:target` does, so one rider's
fault holds back nobody else's rides. `ridemodel:calibrate` takes the
activities rather than the inventory: it reads the rows a poll writes and
touches no stage. It reads only the trailing training window of them, and
reaches past it for the rides a fit needs only when the window holds too few
([the window and its extension](configuration.md#ride-model)), and only the
rides that price a pace ([which rides those are](configuration.md#ride-model)). Its first fit waits an hour after start, so a restart is
spent serving rather than refitting a pair the weekly cadence would have left
in force anyway.

One setting asks for a pass itself: a written surface section starts the index
rebuild. What a pass consumes changing is a reason to run it, and the operator
who changed it is already watching.
`sync:target`'s own schedule is a backstop behind its edge — what it catches is a
slot that failed on its own, and an operator who has the read switched off.

`sync:target` takes a slot name or nothing. Nothing is every target that
exists, which is what both the schedule and a source read ask for; a name is
that slot alone. It is one task rather than one per slot because which
targets exist is not fixed at startup — per-slot tasks could never be
registered for a rider who connects mid-run.

## What follows what

What follows an attempt follows a successful one, or one whose result says it
still stored something worth building on despite not fully succeeding — a
source read over several libraries where only some of them failed, say, or a
classification pass that named the stages it could not finish while storing
the rest. A read
that stored nothing at all left every classification standing, and a rebuild
that found nothing new left every stored classification standing too.

Each edge fires on its own, so a task following two predecessors runs after
each. That is what classification wants: a read leaves stages nobody has
classified, and a rebuild leaves the stored classifications stale, and neither
is waiting on the other.

An edge may instead be declared to follow a predecessor's changes: it fires
only after an attempt that reports it changed what the successor reads, on top
of the usual rule above. A successor with nothing to do unless something moved
uses one, so a predecessor that succeeds on every run does not start it each time.

An edge carries no argument, with one exception: a task may fan a chain out
over its own arguments instead, one invocation each, rather than the single
empty-argument invocation every other successor gets. `sync:target` does this
over every target that exists, so a slot that keeps faulting backs only that
slot off — not every slot a later successful source read would otherwise
reach.

## Switching a task off

Each task carries its own switch, read at each tick. A task nobody has ruled on
runs, so one added to a build reaches its schedule without anybody turning it on.

Switching one off pauses its schedule rather than ending it: the loop waits out
its tick and nothing is recorded, so switching it back on needs no restart. An
operator who turned it off is not waiting to be told it did not run.

The switch governs unattended runs only. An operator asking for a task has
already decided, which is also how they run something they keep switched off.

## Alerts

A task declares which alerts it can raise and how long one silences the next, or
declares nothing and has nothing announced about it. A window left at zero is
refused where the task is registered: it would either silence the task or repeat
itself every tick, and neither is what leaving it out meant.

The layer announces in its own stable words: the task, its argument, the
outcome, the reason and the run reference. Suppression windows, decisions and the
recorded history are keyed by those. What a reader sees is put into words where
the message is sent, from the names the admin page shows for the same task and
alert. Both read one file,
[`alertNames.json`](../../internal/webui/app/src/lib/alertNames.json), and a
declared alert without a name there fails the tests. A reason no task declared
goes out as the service spells it.

A fault is announced: a run that failed, or one a safety gate blocked. So is a
success, as one of two alerts — the routine kind, and the kind that follows
anything else and so ends an incident. They are separate because an operator who
silences every routine pass still wants to hear that the thing came back.

An attempt that did no work because something else held what it needed is
announced as nothing at all: this service was busy, which is not the same as
broken. Nor is a run that found its work already done.

A task may also be announced for how long it has gone without succeeding. One
that stopped succeeding raises no new fault once its first one is suppressed, so
without this it goes quiet exactly when it matters. The bound is the task's own,
read when the question is asked, and a task that names none is not expected on a
clock. Nothing is stale before it has ever been fresh: a task nobody has run yet
is waiting, not overdue.

A success is what freshness is, so it ends the staleness incident rather than
waiting out the window an earlier alert opened.

An operator rules on each alert separately, and a task declares which alerts it
can raise so that ruling on one is possible before being woken by it. An alert
nobody has ruled on is announced: a fault nobody has heard of is the one worth
hearing about. An alert switched off is not sent and opens no window, so
switching it back on does not find one it never heard the alert behind.

The suppression window is keyed by the reason and the argument as well as the
task. A library that cannot be read and a target that needs reauthorising are
separate problems, and one must not silence the other — and the same is true of
two targets failing for the same reason: one slot's fault must not silence
another slot's. A failing task is worth one message; the same message every
tick afterwards is noise an operator learns to ignore, which is how the message
that mattered gets missed.

Nothing is written down as sent until it has been, so a channel that was down
does not silence the alert it failed to carry. While the channel is switched off
nothing is sent and nothing is recorded as sent: turning it back on must not
find a suppression window it never heard the alert behind.

Every message names its run. The reference is random and means nothing on its
own, which is what makes it safe to send.

## The alert matrix

What an operator is offered a decision about is what the registered tasks
declare, read once at start because it is a fact about the build rather than
about a run. An alert nothing raises cannot be decided: storing one would leave
a row nobody reads behind a switch that appears to do something.

A decision about an alert nobody has ruled on is what creates its record, so an
alert left out of an edit keeps whatever it had rather than being switched off
by omission.

A decision reaches the running service, not only the database. One that had not
been read back would keep sending the alert an operator had just switched off,
which is the failure the switch exists to prevent. The decisions are read at
start too, and a service that cannot read them refuses to start rather than
announcing what was deliberately silenced.

## Enrichment failures

Classifying the ground under a stage and timing it are each one task's single
pass over the whole stored inventory; no stage is an attempt of its own, and
neither pass fails for one stage. A stage either pass could not finish
is named, with a stable reason for what stopped it, and the record is replaced
when the pass tries again and removed when it succeeds. What is there is what is
wrong now, rather than a log of everything that ever went wrong.

Storing what a pass produced is what clears its failure, in the same
transaction, so a stage cannot be enriched and listed as failing at once.

A failure goes when the stage it names leaves the library, and when the pass it
names stops being configured at all: a stage cannot be failing something nothing
is asking for. A pass whose inputs merely changed keeps its failures until the
next attempt replaces or clears them.

A pass a shutdown ended records nothing about the stage it was on. Whatever
reached it was the cancellation rather than anything about that stage, and a row
blaming the map for a service that was stopping would outlast the shutdown.

## Out of scope

A bound on how long one attempt may take is not part of this layer yet.
Nothing here queues work or retries an attempt; backoff only holds a schedule
back from a task that keeps faulting.
