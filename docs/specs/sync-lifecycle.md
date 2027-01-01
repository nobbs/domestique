# Domestique sync lifecycle specification

**Status:** accepted

This specification is subordinate to [the service contract](service.md). It
defines the durable lifecycle of OAuth onboarding, synchronisation, and the
HTTP JSON surface, which is read-only apart from the state-changing endpoints
it enumerates.

## Stable identities

A route is identified by the triple:

~~~text
provider + source route ID + stage order
~~~

The provider is the upstream that issued the source route ID, or `local` for
a route this service composed itself, whose source route ID is the plan's own.

A route's deterministic Wahoo external ID is:

~~~text
domestique:<provider>:<route-id>:stage:<stage-order>
~~~

A VeloPlanner route's external ID is therefore:

~~~text
domestique:veloplanner:<route-id>:stage:<stage-order>
~~~

Titles, descriptions, content hashes, and Wahoo route IDs are mutable metadata;
they never identify a route. The external-ID format is not configurable.

## Durable records

SQLite persists these conceptual records. Concrete table names are an
implementation detail.

| Record | Purpose | Sensitive fields |
| --- | --- | --- |
| target | configured target slot, Wahoo user ID, authorisation state | encrypted refresh token |
| oauth transaction | target slot, caller identity, state digest, expiry, consumed status | none |
| route | stable identity, source revision, metadata, content hash | none |
| target route | route key, target, external ID, Wahoo route ID, last applied revision | none |
| trusted inventory | complete validated route set and observed time | none |
| route geometry | cached titles, geometry, length, and extent for the map view | none |
| route surface | cached surface classification of one stored geometry, as index ranges plus matched length, against the content hash and the surface-index generation it was measured for | none |
| surface index | when the last index build finished and which generation it produced | none |
| sync run | opaque reference, half, start, end, terminal state, aggregate counts, safe failure category | none |
| task schedule | whether the timer may start each task | none |
| reprocess request | one route an operator has asked to have redone | none |
| notification state | last delivered failure category and suppression deadline | none |
| runtime settings | the settings an operator edits while the service runs, including the basemap list and the surface regions | none |
| plan | name, profile, ordered waypoints, the routed geometry, its distance and ascent, published state, the instant of its last replace that is its source revision, and the version a replace must match | none, but its waypoints and geometry are route detail and stay out of logs and notifications like any other |
| place name | what the geocoder called one rounded waypoint coordinate, kept so a restart does not ask again | none, but a coordinate is route detail and stays out of logs and notifications like any other |

Every recorded run carries an opaque reference of random bytes. It is the only
detail of a run that may appear in a notification, and it is what an operator
matches a served record against. A message about no single run — a digest —
names no reference.

Run records are bounded to a fixed number of the most recent runs, pruned in
the same transaction that records a run. The newest run of each half is never
pruned, whatever its age; that record is what `GET /v1/status` reports for a
half. Pruning touches nothing else: it never affects the trusted inventory,
target route mappings, OAuth state, or a deletion gate.

OAuth state is stored as a digest. Refresh tokens, and the Wahoo device
session [device route identity](#device-route-identity) keeps, are encrypted
before being written. Access tokens, OAuth authorisation codes, CSRF state
values, raw upstream bodies, and FIT bytes are never persisted.

The route geometry cache is written during the same transaction that stores the
trusted inventory, from data the run already holds, and makes no extra source
request. A route whose content hash is unchanged is **not rewritten**. Rows
whose route has left the inventory are pruned.

The geometry cache is a separate record from the route itself. The trusted
route set backs the deletion guard and is replaced wholesale each run; the
geometry cache serves the map view alone and may be dropped at any time.
Losing it degrades the map until the next run and affects neither sync safety
nor any deletion.

The route surface cache is filled by a separate pass: automatically after every
successful source read, and on request through the manual retry below. It reads
the ways lying under each route from the locally built surface index. It runs
after a source read, belongs to no half, and cannot change any run outcome.

The whole inventory is walked in one pass. A route already classified against
both its current content hash and the generation of the live index is skipped
without being read. A rebuilt index reclassifies the library over the run or
two following the build.

A route any part of which leaves the regions the live index was built from
keeps the classification its current line already has, whatever index that was
read from. Those regions, not the setting, decide: the two differ from an edit
until the rebuild it causes, and for as long as that rebuild fails. Removing a
region therefore costs no route the surface already measured there. Such a
route without one is classified from what the index holds, and it is measured
again once an index covers it whole. A stage read while the index is being
replaced is read again from the new one.

A new title or revision over an unchanged line carries the classification with
it, though the content hash changes. The line is the sequence of positions;
elevation is not part of it.

A pass with no index behind it does nothing. No route is recorded as unsurveyed
while no index has been built. That is the state of a deployment with no
regions configured, and of one whose first build has not landed.

A route that fails does not end the pass. Each route is attempted independently
of the one before it, and the inventory is walked in the same order every pass.

No part of the pass may fail a run. A pass that leaves work undone writes one
log line carrying the counts and whether it ran to the end; it logs no route
name, no geometry, and nothing the endpoint returned. `GET /v1/status` reports
two counts alongside it: how many stored routes carry a classification of the
geometry they currently hold, which is durable, and how many the most recently
completed pass could not classify, which is not — that count answers from one
pass alone and reads zero after a restart until a pass has run. A route in
neither count is waiting its turn. A route whose geometry has been re-planned is
reclassified; its cached ranges are positions in a coordinate array that has
been replaced.

## OAuth lifecycle

Each target is a signed-in subject's own value, created the moment that
subject starts their first authorisation — the configuration does not bound
how many exist. Each begins in `not_authorized`. Automatic sync does not start
until every target that exists is `authorized`. State names are spelled here
as the wire spells them.

Three of the four states are stored on the slot. `pending` is not: it is derived
at read time from an OAuth transaction that has neither expired nor been
consumed. A slot that is already `authorized` stays so while a fresh flow runs,
and its refresh token remains valid until that flow replaces it.

~~~mermaid
stateDiagram-v2
    [*] --> not_authorized
    not_authorized --> pending: protected start request
    pending --> authorized: valid callback and token exchange
    pending --> not_authorized: abandoned flow, from an unconnected slot
    pending --> needs_reauthorization: abandoned flow, from a rejected slot
    authorized --> needs_reauthorization: Wahoo invalidates refresh token
    needs_reauthorization --> pending: protected start request
~~~

1. The signed-in subject requests GET /oauth/wahoo/start, which starts their
   own target and creates it on first use, or GET /oauth/wahoo/start/{target}
   for a target an admin names explicitly.
2. The service creates 32 random bytes of state, saves its digest with the
   target, caller identity, ten-minute expiry, and unused status, then redirects
   the browser to Wahoo.
3. The callback accepts code and state only through the configured Tailnet
   callback URL. It verifies the caller identity, target, expiry, digest, and
   unused status before exchanging the code.
4. The service obtains the Wahoo user identity with the existing user_read
   grant. It rejects an account already associated with any other target.
5. It atomically encrypts and stores the new refresh token, marks the transaction
   consumed, and redirects with 303 See Other to the browser UI at /. The
   redirect removes the authorisation code and state from the browser URL.

A callback failure returns a generic error response. It never echoes the code,
state, token, Wahoo account identity, or upstream response.

## Manual trigger

A manual trigger is a state change and carries the browser-origin requirement of
every state-changing route.

The configured Tailnet user starts one by asking for the task that does it:
`POST /v1/tasks/sync:source/run` reads every configured source, the local one
included,
`POST /v1/tasks/sync:target/run` reconciles every target — admin only, since a
non-admin's empty argument would ask for targets that are not theirs — and
`POST /v1/tasks/sync:target/run/{slot}` reconciles exactly one target without
touching the source read or any other. There is no longer a single call that
does both halves: the target half follows a successful source read as a
declared chain edge instead. For `sync:target` and `sync:clear`, a non-admin's
`{slot}` must name their own subject; any other name is refused as `404`
before the task layer sees it, the same as a slot that does not exist, so a
non-admin cannot learn which other targets exist. Past that gate, a slot that
does not exist is accepted and does no work, recorded as `skipped` rather than
refused: what an argument means is the task's, and the refusal that matters is
in the service.

Each trigger uses the same reconciliation, durable run record, and Pushover
notification path as scheduled work. A single-target request applies the same
ownership, ordering, update-before-delete, and deletion-limit rules the target
phase always applies to that slot.

The service returns `202` only when no scheduled or manual run is active. A full
synchronisation and a single-target one share one mutual exclusion; neither may
start while the other is in flight. Otherwise the service returns `409` and
starts no provider work. A refused trigger changes nothing, the status included:
the run already in flight remains the one described, and no second run state
comes into being.

A manual trigger runs its half whether or not the schedule is allowed to start
it. The switches govern unattended runs only.

## Retrying enrichment

`POST /v1/tasks/surface:annotate/run` asks for one immediate classification
pass, and `POST /v1/tasks/ridemodel:predict/run` for one prediction pass, each
on the same terms as any other task: it carries the browser-origin requirement,
and the service returns `202` only when nothing else holds the stored library,
`409` otherwise. Every task above holds it exclusively, so none of them may run
while another is in flight.

Neither reads VeloPlanner and neither writes a Wahoo target. Classification
reworks the routes already stored against the local surface index and cache
alone, which is the pass a successful source read runs automatically, and
prediction follows it, timing the same stored routes against the loaded
coefficients. They can neither create, update, nor delete a route on any
target, and carry none of the safety gates or notification traffic a
synchronisation does.

## Reprocessing one route

A route carries four derived answers the service reuses while they still look
current: the geometry it derived and stored, the revision it last pushed to each
target, its surface classification, and its predicted moving time.

A reprocess request discards all four for that route and starts a
synchronisation of both halves. The route is read again, derived again, encoded
again, pushed to every target regardless of the revision recorded there,
classified again, and timed again.

It is not a delete and not a create. The Wahoo route identity is kept, so the
route the service already owns is rewritten in place through the same ownership
rules an ordinary update uses. The request touches no source data: VeloPlanner
is read, never written.

The request is recorded before the run is asked for, and survives a refused
start. It waits for a pass that will honour it, and is consumed by that pass, so
it is met exactly once.

A request for a route that is not in the stored inventory is refused.

## Schedule switches

Two durable switches decide what the timer starts: one for the source half, one
for the target half. Both are on until an operator turns one off.

A switch governs the next tick only. It never stops a run in flight, never
changes what a manual trigger does, and never relaxes a safety gate. A half that
does run, runs exactly as it always does.

A schedule that cannot be read starts nothing, and is recorded and notified as a
failed source run. Off and unreadable are different answers, and the timer must
not act on the second as though it were the first.

## Wahoo token use

Wahoo access and refresh tokens are handled per target:

1. Immediately before a Wahoo API request, the service decrypts that target's
   refresh token and obtains a fresh access token.
2. It transactionally writes the replacement refresh token before making a
   later request, so a crash cannot leave only a stale token on disk.
3. It performs the required API request with the in-memory access token.
4. A rejected refresh token sets only that target to
   `needs_reauthorization`; every other target is still attempted.
5. Only the token endpoint judges the refresh token. An API request the
   provider rejects as unauthorised is an upstream failure like any other: the
   run fails, what it already stored is kept, and the target's authorisation
   state and refresh token are left alone, so the next run resumes without
   operator action.

All Wahoo calls are serial across configured targets. The client observes
advertised limits and request-response boundaries before the next target call
begins. It observes rate limits and waits or ends the run safely; it never
issues parallel retries.

An advertised quota that reaches zero holds the next request back until it
refills, whether or not the destination said when that will be, and a restart
does not spend it again: the observation is stored with the expiry it was written
with, and restored only while that instant is still ahead. A reported reset
of zero means the responding request was not itself limited, not that the quota
is already back. When the wait would exceed what one run holds itself open for,
the run ends and reports the limit rather than sleeping through it. Each route is
recorded as its own write succeeds, so the next scheduled run resumes from stored
state and the library converges over successive runs.

A quota that runs out is logged when its last request is answered, and again as
a warning on every request it then holds back or Wahoo answers `429`. The line
names the task that asked, the remaining count and the limit of each window as
Wahoo advertised them, when the quota refills, and how many requests each task
spent within the last five minutes, hour and day. Requests made for a rider at
the browser are counted as `interactive`. The counts are kept in memory alone,
so the line also says since when they were counted. It carries no token, no
target and nothing from a response body.

## Device route identity

An ELEMNT keys each cloud route by its `provider_id` and stores it under that
name. The public Cloud API never writes `provider_id`, so every route this
service creates arrives with it empty, and a device keeps only one of them.
Wahoo has declined to fix this on its side. The one API that can write the
field is the undocumented one an ELEMNT signs in to, with the rider's own
Wahoo email and password.

After each target's reconciliation, whatever its outcome, and after each plan
push that reached a target, the service labels that target:

1. It resolves the target's owning subject and that rider's own Wahoo
   credentials ([configuration.md](configuration.md#rider-credentials)). A
   target with no owner, a rider with no email or password, and a rider whose
   last sign-in was refused are skipped without a request: a refused password
   is not tried again until the rider saves new credentials.
2. It lists the rider's routes with the stored device session. Only when none
   is stored for the current email and password, or Wahoo rejects it with
   `401`, does it sign in again, and it stores the new session encrypted in
   place of the old. A session a listing or a write rejects with `401` is
   removed, so the next run signs in afresh. A listing whose `provider_id` it
   cannot read as a string, a number or `null` fails, rather than reading as
   empty. The device API can neither
   refresh nor end a session, so every sign-in leaves one behind; reusing the
   stored one keeps that to one per credential change or expiry.
3. A sign-in Wahoo answers `401` removes the stored session and marks the
   credentials refused, which the rider's settings page reports. Any other
   failure, a `403` or `422` included, is only logged, so a filter in front of
   the API cannot lock out a correct password. The session and the refusal are
   each bound to the email and password they were earned with, so one a run
   writes after the rider saved or removed that pair is ignored.
4. Every listed route whose `external_id` this service issued and whose
   `provider_id` is empty is given its own Wahoo route ID as `provider_id`. A
   `provider_id` already set is never changed: a device keeps the entry the
   earlier value made, so a changed value would leave a stale route behind. A
   later public-API update keeps the value. A run writes at most 50 and is
   bounded to two minutes; a larger library is labelled over successive runs.

Labelling never fails or changes a target run, and its bounds keep it from
holding one open for long. A failure is logged as
counts, the step that failed (`state`, `sign_in`, `listing`, `write`) and a
stable reason, never a route, an email or a token, and the next run
tries again. The reason is one a failed source read logs
([Multiple sources](#multiple-sources)), or `unauthorized` where Wahoo answered
`401`. Labelling deletes nothing and changes nothing on the target but
`provider_id`. It acts on whichever Wahoo account the rider's credentials sign
in to, which is not checked against the target's own: a rider who enters
another account's credentials labels that account's routes and not their own.

## Sync lifecycle

A healthy process schedules one delayed startup run, then one hourly run. A
single in-process lock prevents overlap across both halves. A second trigger
records no work and returns without modifying state.

Each half is a run of its own: its own record, its own outcome, its own
notification. Failure suppression is keyed by half and category together.

~~~mermaid
flowchart TD
    Start["scheduled tick"] --> SourceOn{"source half switched on?"}
    SourceOn -- yes --> Inventory["read each configured source, independently"]
    Inventory --> Guard{"a source trusted and safe?"}
    Guard -- no --> Block["record that source blocked or failed, keep its last-known routes"]
    Guard -- yes --> Store["store that source's inventory and geometry"]
    Store --> TargetsOn{"target half switched on?"}
    Block --> TargetsOn
    SourceOn -- no --> TargetsOn
    TargetsOn -- yes --> Read["read the merged stored inventory"]
    Read --> Readable{"readable whole?"}
    Readable -- no --> StateFail["record failed target run and notify"]
    Readable -- yes --> A["reconcile target A"]
    A --> B["reconcile target B"]
    B --> Result{"all targets succeeded?"}
    Result -- yes --> Success["record success and notify"]
    Result -- no --> Failure["record failure and notify"]
    TargetsOn -- no --> Enrich["classify surfaces, if the source half stored"]
    Success --> Enrich
    Failure --> Enrich
    StateFail --> Enrich
~~~

The stored inventory is the handover between the halves. The target half reads
it back rather than fetching a fresh one, and the library it reconciles is the
last one validated as whole.

The target half leaves out the share of every source whose `sync_to_wahoo` is
off, or that is no longer read ([configuration.md](configuration.md#sources));
to the reconciler those routes have left the library.

An inventory that cannot be read back whole fails the target half as a state
failure and deletes nothing.

### Multiple sources

The source half reads every configured source in order, one at a time. Each
source is its own attempt: one source's failure neither stops the others from
being read nor widens into a deletion of another source's routes.

A source that is read and validated successfully has its own share of the
stored inventory replaced wholesale. A source that fails — an unreachable or
invalid read, or an empty result blocked by the gate below — keeps the routes it
was last known to have, and those routes remain part of the merged inventory the
target half reconciles from, authoritative-as-last-known rather than absent.

A source the operator stops reading has its share removed from the stored
inventory by the next read of every source, whether or not any source is left
to read. A read that cannot build its sources removes nothing, and a source the
read is about to read is never removed, whatever a settings edit made since says. That removal is an instruction rather than an empty listing, so the
empty-source gate below does not hold it back; the target half then drains the
source's routes as it drains one switched off for Wahoo
([Deletion gates](#deletion-gates)).

The empty-source deletion gate is evaluated per source against that source's own
prior route count. A source that had routes and now reports none is blocked for
that source alone unless the operator's empty-source acknowledgement is set, and
every other configured source proceeds independently of it.

Where regions are enabled ([configuration.md](configuration.md)), a source read
adds a route only if all of it lies inside them. A new source route, any stage
of which leaves them, is left out with all of its stages, and one log line
counts those left out. A route is new until the stored inventory first holds it,
and never again: the state records every source route a stored share has held,
and one a target still has on record counts as known too. The limit only ever
holds back what is new:

- a source route once stored is kept and kept up to date whatever its line or
  the enabled regions become, stages added to it included, so the limit never
  makes a route absent and never leads to a deletion;
- a stored route that leaves the inventory, because one listing came back short
  or its source was switched off for a time, is taken back when it is read
  again, whether or not it was ever written to a target;
- the empty-source gate is evaluated on what remains, so a listing whose stored
  routes have all gone is blocked even where it lists new ones that were left
  out;
- a record that cannot be read fails that source as a state failure
  rather than taking its routes for new ones; and
- the local source is exempt, its plans being limited where they are drawn.

A state lost holds no record, so what is read afterwards is new and limited like
it.

The local source is exempt from the empty-source gate. Its inventory is the published
plans in this service's own state, read locally: there is no session to lose,
no listing to truncate, and no upstream to answer with less than it holds, so an
empty read is a true statement that the last plan was unpublished or deleted,
which is exactly the deletion the admin asked for. Empty means a read that
succeeded and returned nothing: a local read that fails — a query error, a
schema the running build does not expect, a row it cannot decode — is a source
failure like any other, keeps the last-known local routes, and deletes
nothing. The remaining gates apply to the local source unchanged, the per-run
deletion maximum among them. It has no credentials to be missing, so it is
always ready: it never holds back a read of every source, and a read asked for
over it alone names it by its provider like any other.

A read asked for over one source builds that source alone. Building every source
at once refuses when any one of them has been named but not given credentials,
because a partial set read as the whole inventory is what the deletion gate
exists to prevent; a read scoped to one source carries no such claim, so a
source half configured holds back only itself. A source that is named but has no
credentials yet, and one nobody named at all, are both not ready rather than
failures.

A route's identity carries the provider that issued it. Two sources reporting the
same source route ID and stage order store as two distinct routes.

The run's result names which sources were read and which failed or were blocked,
each against its own provider, plus the count of routes each contributed when it
was read successfully. The run's own outcome and failure category are the worst
of what its sources reported. No per-route detail crosses this boundary: a
source result is a provider name, an outcome, a failure category, and a count.

Every failed source read also logs one warning with the provider, that category
and a stable reason for it: `cancelled`, `timeout`, `unreachable`,
`authentication`, `http_` and the status answered, `response` for an answer that
could not be used, or `store` for this service's own state. The underlying error
is never logged, because its text can name a route.

A source inventory is trusted only when the service has a fresh successful login,
all listing pages complete, every new or changed route detail is valid, and each
unchanged route is backed by a prior trusted revision. Every resulting route must
have usable geometry. State-loss recovery fetches every route detail afresh. A
malformed route or incomplete pagination invalidates the whole inventory; it
produces no destination mutation. The local source has no login and no
pages, so those two conditions are met by definition; the rest apply to it
unchanged, and a stored plan whose geometry is not usable invalidates its
inventory exactly as an upstream's malformed route does.

For each target, Domestique first reads that target's routes once, keyed by
external ID, and answers every question below from that one reading. One reading
establishes what the target holds for every route at once, so a library where
nothing changed costs one request per target rather than one per route. The
destination's request quota is shared across every configured target.

A route the reading returns without an external ID was not created here, and is
left out entirely. It can never be matched, updated, or deleted.

Working from that reading, Domestique processes desired routes in stable
source-ID and stage-order sequence:

1. Create a missing Wahoo route with its external ID, FIT data, and source
   revision.
2. Update an owned Wahoo route when its source revision changed, or when the
   course the encoder now produces differs from the one recorded as uploaded —
   a revised encoder rewrites every tracked route once, in place. An owned
   route with no mapping is adopted the same way: nothing says what its file
   holds, so it is assumed stale, rewritten in place under its own Wahoo route
   ID, and recorded only once that write succeeds.
3. Recreate an unchanged desired route if its recorded Wahoo route vanished —
   a vanished route is one the reading did not return.
4. Delete an owned target route only after all required creates and updates for
   that target succeeded.

An update never uses upload-and-delete replacement. If a create or update fails
for a target, the service skips every deletion for that target in that run. A
failure for one target does not prevent an attempted reconciliation of the
rest; the aggregate run remains failed unless every target succeeds.

A fully validated source inventory is saved as trusted even if a Wahoo target
fails. Per-target route mappings change only after their corresponding remote
operation succeeds. This permits a later run to complete only the lagging
target without replaying destructive work.

### Pushing a plan

Publishing, re-saving, unpublishing or deleting a plan pushes that plan alone.
A push first reads the local source into its share of the trusted inventory,
exactly as a read scoped to it would, so the next full reconciliation works
from the same state and neither undoes the push nor repeats it. It then
reconciles only the plans each target is stale on — a plan in the inventory the
target's mappings do not record at its current revision, or a recorded plan the
inventory no longer holds — and nothing else: no other source's route and no
other plan is written, updated or deleted, however stale.

A target that is current on every plan it is asked about is not contacted at
all, so a push that finds nothing to do costs no request against the shared
quota. A target that needs reauthorisation is passed over rather than asked,
and reported as waiting on that. Every other rule of a target reconciliation
holds unchanged: ownership is read from one listing before anything is
created, an owned copy with the plan's external ID is adopted rather than
duplicated, only routes carrying an external ID this service issued are
removed, removals come after the writes, and the per-run deletion maximum
applies to the removals a push would make.

Each push records, in memory only, what it last attempted for each target and
plan, so the planner can say which rider holds the current revision, is still
owed it, or failed it and why. A push that failed before it reached any target
— the local read or the stored inventory unreadable — reads as that failure for
every target still owed the plan, until a later push gets through. A restart
forgets those attempts; a plan whose push failed before it then reads as owed
until the next push.

A push is `sync:plan`, over one plan or over every plan. It is started by the
plan's own replace or delete, runs whether or not the scheduled halves are
switched on, and takes the inventory exclusively like every other run, so it
never overlaps one. A push refused because other work holds the inventory is
not queued; the task's own schedule retries every plan a target is still stale
on. It is recorded in the task history and not as a synchronisation run: a
push says nothing about the library, so it never stands in for the last full
run of either half that the status page reports.

### Clearing a target

An operator, or the target's own owner, may clear one target: delete every
route this service owns there, found by listing the target's routes for this
service's external IDs, and forget that slot's route mappings, leaving it as
though it had never been written to.

It is the only deletion the per-target deletion limit does not bound. Nothing
schedules it, and it is reachable only from an explicit manual request naming
that slot.

Its limits are those of any other deletion:

- it deletes only routes carrying an external ID this service issued, so a
  route created by hand in the same account is invisible to it;
- it touches one slot; another target's routes and mappings are unaffected;
- it leaves the library alone — routes, their geometry, and the trusted
  inventory are untouched, so the next reconciliation rebuilds the target from
  stored state rather than from a fresh read; and
- it removes the remote routes before forgetting the local record of them, so a
  clear interrupted partway is safe to repeat: a mapping still naming an
  already-deleted route is re-cleared harmlessly.

A clear waits out a spent request quota rather than ending and resuming later.
It is finished only when the target is empty. On a small quota it may take many
minutes and several refills. The count it reports is accurate even when it ends
early, and repeating it continues from what is left.

It shares the single-flight guard with every other run, so it can neither race a
synchronisation nor be started while one is under way, and a long clear holds
off the scheduled runs behind it until it finishes. It is recorded and notified
as its own run.

## Deletion gates

A target deletion is permitted only when all conditions hold:

- the source inventory is trusted;
- the route was previously tracked for that target and is now absent from the
  desired route set;
- its Wahoo external ID exactly matches the Domestique external-ID format and
  route identity;
- the target has completed all required creates and updates in the run; and
- the deletion plan contains at most five routes for that target.

The routes of a source whose `sync_to_wahoo` is off, or that is no longer read,
count apart from that plan: they never trip the limit, and each run removes as many of them as the
limit leaves room for after the plan, so the source drains from the target over
several runs while the rest of the library keeps syncing.

A source inventory that was populated and becomes empty is blocked while the
empty-source deletion gate is closed. The gate is closed by default. It is
opened on the settings page, takes effect from the next run, does not bypass the
remaining checks, and stays open until it is closed again. The local source is
the one exception, for the reason [Multiple sources](#multiple-sources) gives.

Any larger shrink, missing source authentication, malformed geometry, or
incomplete listing blocks all deletions and yields a safe failure category. The
service never deletes a manually created Wahoo route.

## State-loss recovery

When state is absent or cannot be decrypted, sync is disabled until every
target is authorised again. The first trusted inventory then reconciles by
looking up the deterministic external IDs for currently desired routes:

- a matching remote route is adopted into fresh state by rewriting it in place,
  since the lost state was the only record of what its file holds. That costs one
  request per route, and a run the quota ends resumes where it stopped, because
  each route is recorded as its own rewrite succeeds;
- a missing desired route may be created; and
- no unmatched remote route may be deleted.

A plan lives in this service's state alone, so lost state loses every plan,
and no local route is desired after recovery. The local routes the targets
still hold are then unmatched remote routes: they are not deleted by any
automatic run, and the one way to remove them is the deliberate clearing of a
target, which takes everything this service ever wrote there. A clear finds
what it deletes by asking the target for the routes carrying this service's
external IDs, not by consulting local mappings, which is why it still works
over a database that holds none. Re-drawing a plan makes a new plan with a new
identifier; it does not re-adopt the old route.

## HTTP JSON contract

The route inventory, status, sync, OAuth, browser, asset, media-type, and
error-envelope wire details are authoritative in
[`api/openapi.yaml`](../../api/openapi.yaml). All Domestique JSON properties
there use camelCase; this specification defines the lifecycle and safety rules
those responses describe.

All routes on the served listener except the loopback liveness probe require the
configured Tailnet identity, and the readiness probe is not on that listener at
all. Every state-changing route additionally requires an `Origin` header
equal to the origin the browser UI is served from, as set out in the
[service specification](service.md). Responses use application/json;
charset=utf-8, include Cache-Control: no-store, and never include secrets or raw
upstream errors.

### GET /healthz

Returns 200 with:

~~~json
{"status":"ok"}
~~~

It verifies the process can serve requests. It does not test VeloPlanner,
Wahoo, Pushover, or the database.

### GET /readyz

Served on the readiness listener (`http.readiness_address`, default `:8081`) and
on no other. Returns 200 with:

~~~json
{"status":"ready"}
~~~

while local configuration and the state the process needs are usable, and 503
with a category and nothing more when they are not:

~~~json
{"status":"unready","reason":"state_unreadable"}
~~~

The categories are `state_unreadable`, when the local state cannot be read, and
`state_incomplete`, when a configured target has no state row. Readiness makes
no upstream call of any kind. Target authorisation does not affect it: an
unauthorised slot leaves the service ready.

The two probes answer different questions on different sockets. Liveness reports
that the process is answering HTTP; readiness reports that it can do its job with
what the host gave it. The readiness listener is never fronted by the reverse
proxy. It is reachable by Docker and host-local health checking and not by the
public surface.

### GET /v1/status

Returns 200 while the service can read state. The minimum shape is:

~~~json
{
  "ready": true,
  "converged": false,
  "targets": [
    {
      "id":"rider-a",
      "authorisation":"authorized",
      "convergence":"current",
      "routes":{"current":12,"pending":0},
      "last_run":{"completed_at":"2026-08-16T12:00:04Z","result":"succeeded"}
    },
    {
      "id":"rider-b",
      "authorisation":"authorized",
      "convergence":"lagging",
      "routes":{"current":11,"pending":1},
      "last_run":{
        "completed_at":"2026-08-16T12:00:04Z",
        "result":"failed",
        "failure":"destination"
      }
    }
  ],
  "sync": {
    "state":"idle",
    "last_completed_at":"2026-08-16T12:00:00Z",
    "last_result":"succeeded",
    "source_routes":12,
    "created":0,
    "updated":1,
    "deleted":0,
    "schedule":{"source":true,"targets":true},
    "trusted_inventory":{
      "fresh":true,
      "last_success_at":"2026-08-16T12:00:00Z",
      "age_seconds":14400,
      "max_age_seconds":86400
    },
    "surface":{
      "generation":"9f2c41ab77de",
      "built_at":"2026-08-17T03:41:00Z",
      "classified":12,
      "total":12,
      "incomplete":0
    },
    "phases":{
      "source":{
        "last_completed_at":"2026-08-16T12:00:00Z",
        "last_result":"succeeded",
        "source_routes":12,
        "created":0,
        "updated":0,
        "deleted":0
      },
      "targets":{
        "last_completed_at":"2026-08-16T12:00:04Z",
        "last_result":"succeeded",
        "source_routes":12,
        "created":0,
        "updated":1,
        "deleted":0
      }
    },
    "wahoo_rate_limit":{
      "remaining":187,
      "resets_at":"2026-08-16T12:05:00Z",
      "observed_at":"2026-08-16T12:00:04Z"
    }
  }
}
~~~

`wahoo_rate_limit` is Wahoo's most recently advertised request quota, read from
its last response rather than totalled by this service. It is absent until a
request has reached Wahoo and carried a quota header back, and it is shared
across every configured target rather than reported per target. `resets_at` is
absent whenever Wahoo's last response carried no usable reset, or the last one it
did carry has already passed. `observed_at` is when that reading was taken, which
a restart does not reset: the observation is stored with an expiry and restored
while it is still live, so an absent quota means none has been observed rather
than that this process has not yet made a request.

Authorisation is one of `not_authorized`, `pending`, `authorized`, or
`needs_reauthorization`. `pending` is derived at read time as the OAuth
lifecycle above describes, and replaces only `not_authorized` or
`needs_reauthorization`. Sync state is `not_ready`, `idle`, `queued`,
`running`, `delayed`, `succeeded`, `failed`, or `blocked`. Timestamps are
RFC 3339 UTC.

Three of those states describe work that has not finished, and each outranks
whatever else `state` would have said. `queued` is a run accepted before its
first half starts, `running` is a half in flight, and `delayed` is a run held
back by the initial startup delay. The hourly interval is never reported as a
delay.

While a run is under way, `state` describes that run rather than the outcome of
the last one to finish. The recorded fields keep their values; only `state`
changes, and `active` appears beside it:

~~~json
"active": {
  "phase": "targets",
  "targets": 2,
  "routes": {"current": 11, "pending": 1}
}
~~~

`active` is present only in those three states. `phase` is absent until a half
has started. `starts_at` appears in `delayed` alone, carrying the instant the
held-back run is due, and never beside a phase. `targets` is how many accounts
are configured, and `routes` is the aggregate of the per-target counts above.
That is the whole of the progress reported. It is derived from local state
alone, and it is counts only: no route is named.

`surface.classified` counts stored routes carrying a classification measured
against the geometry they hold now. A classification of an earlier shape of a
route does not count.

`surface.incomplete` counts routes the most recently completed classification
pass could not classify, and tells those apart from routes waiting their turn.
It answers from the last completed pass alone, whether that pass ran on the
schedule or through `POST /v1/tasks/surface:annotate/run`. It is not durable and
reads zero
after a restart until a pass has run again.

`surface.generation` and `surface.built_at` name the surface index those
classifications were read from: the build live in this process, not the last one
recorded. A service whose index file did not survive a restart omits them. Both
are absent when no region is configured and until a first build has landed.

`converged` and the per-target `convergence`, `routes`, and `last_run` report
whether every stored route at its current revision has been applied to every
configured target, leaving out the libraries kept off Wahoo
([Multiple sources](#multiple-sources)), which no target is owed. They are derived from local state alone: the stored source
revision of each route against the revision each target was last given, plus the
recorded result of each target's last reconciliation. A status request never
contacts Wahoo and can be answered while Wahoo is unreachable.

Convergence describes the Wahoo accounts, not physical device download. A head
unit fetches routes from its account on its own schedule, and the service cannot
observe whether it has.

`convergence` is one of:

- `current` — every route owed is on that account at its stored revision, and
  its last reconciliation succeeded.
- `lagging` — routes remain to be written or removed there.
- `failed` — its last reconciliation did not succeed.
- `unauthorized` — the slot is not authorised, so nothing can be written until
  the one-time browser visit happens. This outranks the others.

`routes.current` counts stored routes that account holds at the stored revision.
`routes.pending` counts the remaining routes it is owed plus any route the
account still holds that has left the library or is now kept off Wahoo.
`routes.withheld` counts the stored routes of the libraries kept off Wahoo.
`last_run` is absent until that account
has been reconciled once, which is not the same as a reconciliation that had
nothing to do. Neither carries a Wahoo identifier, route name, or URL.

`converged` is true only when every configured target reads `current`. An empty
library converges.

`schedule` carries the two switches. A phase under `phases` is absent until that
half has finished a run, and carries `last_failure` with the safe failure
category when its last run did not succeed. The fields outside `phases` describe
the most recent run of either half.

#### Trusted inventory freshness

`trusted_inventory` is always present. `sync.stale_after` is a runtime setting
carrying a default rather than an optional key, so there is always a bound to
report against.

The block reports the age of the trusted source inventory — the stored routes the
source phase last replaced wholesale — against that bound. It is derived from
local state alone: the last source-phase run that recorded a success, compared to
the current instant. Reading it starts no provider work. It is evaluated on every
scheduled tick, whether or not the source phase ran on that tick.

`last_success_at` is absent until a source phase has succeeded once, and `fresh`
is `true` in that case. `age_seconds` is always present, including an age of
exactly zero read immediately after a successful refresh, and is never negative:
a recorded success later than the reporting instant is clamped to zero.
`age_seconds` reads `0` before any success, which the absence of
`last_success_at` distinguishes from a true zero age. `fresh` is
`age_seconds < max_age_seconds`.

A stale reading never relaxes a deletion gate and implies nothing about what any
target holds. Convergence and the deletion gates are unaffected by it.

### PUT /v1/tasks/{name}/schedule

Sets whether the schedule may start one task:

~~~json
{"enabled": false}
~~~

Returns 200 with the registered tasks as they now stand. A body carrying an
unknown field, or a name this build does not register, is refused. It never
starts, stops, or alters a run in flight, and it governs unattended runs only:
a task switched off still runs when an operator asks for it.

One switch travels alone. Nothing has to carry a value for another task, and so
cannot get it wrong.

### GET /v1/sync/runs

Returns one page of the recorded run history, newest first:

~~~json
{
  "runs": [
    {
      "reference": "1a2b3c4d5e6f",
      "phase": "targets",
      "completed_at": "2026-08-18T06:30:00Z",
      "result": "failed",
      "failure": "destination",
      "source_routes": 0,
      "created": 1,
      "updated": 0,
      "deleted": 0
    }
  ],
  "next": "412"
}
~~~

`failure` is present only when the run did not succeed, and is the same safe
category the status response reports. `next` is the cursor for the page after
this one, and is absent when the history ends with this page. A cursor is a
position rather than a name, and still resolves after the run it was taken from
has been pruned.

`limit` sets the page size, defaulting to 20 and capped at 100. `after`
continues from a cursor. A page size outside that range, or a cursor this
service did not issue, is refused with 400 rather than answered with the newest
page.

A record carries only what the run itself came to. It names no route, and
carries no geometry, no Wahoo identity, and nothing a provider said.

### GET /v1/routes

Returns known source metadata in stable source-route order. Each entry names
its provider. It may include a source route title, a route title, source
revision, last synchronised time, and per-target state. It does not include a FIT
payload, unbounded source geometry, OAuth state, Wahoo IDs, route URLs, or edit
controls.

### GET /v1/providers/{provider}/sourceRoutes/{source-route-id}/routes/{stage-order}

Returns one route's metadata object using the same safe field set. Unknown
routes return 404 with the standard error shape. `GET .../geometry` and
`POST .../reprocess` are addressed the same way.

A request naming a provider this service does not serve — anything but
`veloplanner`, `komoot` and `local` — is answered 404 rather than passed to
state as a lookup.

### Redirected route addresses

Two further shapes of a route's address resolve, each redirecting to the current
one. The redirect is 308, which preserves the reprocess request's `POST` method
and body.

`GET /v1/providers/{provider}/routes/{source-route-id}/routes/{stage-order}`,
its `/geometry`, and its `/reprocess` redirect to the same route under the same
provider.

`GET /v1/routes/{source-route-id}/routes/{stage-order}`, its `/geometry`, and
its `/reprocess` redirect to the same route under `veloplanner` in one hop. The
browser address `GET /routes/{source-route-id}/{stage-order}` redirects to
`GET /routes/veloplanner/{source-route-id}/{stage-order}`.

### Errors

Application errors use:

~~~json
{"error":{"code":"not_found","message":"route was not found"}}
~~~

Messages are stable and safe for display. They must not contain source account
identifiers, route names, provider response text, file paths, tokens, or
credentials. Authentication failures use 401; an authenticated but unpermitted
identity uses 403; a request that does not come from the browser UI's origin
also uses 403; malformed client input uses 400.

The OAuth start, callback, the protected `POST /v1/tasks` triggers, the protected
`PUT /v1/tasks/{name}/schedule` switch, the protected
`POST /v1/providers/{provider}/sourceRoutes/{source-route-id}/routes/{stage-order}/reprocess`
request, the protected `PUT /v1/settings/*` section writes, a rider's own
`DELETE /v1/settings/rider/credentials/zwift`,
`DELETE /v1/settings/rider/credentials/mywhoosh` and
`DELETE /v1/settings/rider/connections/wahoo`, and the admin-only `/v1/plans`
operations — the preview `POST`, create, replace and delete — are the only
state-changing endpoints. A settings write changes what the service
does next and nothing it has stored about a route; it reaches the runtime
settings [the configuration specification](configuration.md#runtime-settings)
defines and no other configuration. A plan write changes a route this service
owns and no other. The rider's own Wahoo disconnect forgets one target's
authorisation — it asks Wahoo to withdraw the application's grant, storing the
rotated refresh token first, then forgets the target's Wahoo user and refresh
token — and never removes the target slot or the routes already written to
it; a grant Wahoo already refuses, or a target with no token, is only
forgotten, and a withdrawal that fails, or a token the store cannot read,
is answered `502` and leaves the connection as it was. There is no HTTP or CLI
endpoint for deleting an upstream route, for static configuration or secret
mutation, or for removing a Wahoo target: disconnecting one forgets its
authorisation, not the slot itself.

Every one of them except the OAuth start and callback is refused with 403 unless
its `Origin` header equals the browser UI's origin. Identity is settled first, so
an unverified caller is answered 401 whatever origin it names. The OAuth callback
is outside the check; it is a cross-site redirect, and its state is one-time,
identity-bound, and expiring.

## Notifications

Nothing about a run is announced from here. Every terminal run updates the stored
run record, and what reaches an operator's phone — the failure categories, the
routine success, the recovery that follows anything else, and the age of a task
that has stopped succeeding — is the task layer's, along with the switch for the
whole channel and the suppression windows. See
[the task layer specification](task-layer.md#alerts).

Notification content contains only the names of the task and of the alert, which
stand for the run result and a safe failure category, the library, account or
plan the run was over, and the run's opaque reference. A library is named by its
provider, an account by its target and a plan by its number. It never contains a
route title, a route's source identity, a plan's name, Wahoo identity,
credential, token, secret path, or upstream body.

## Required tests

The implementation test suite must cover at least:

- OAuth callback expiry, reuse, wrong Tailnet identity, and duplicate Wahoo user;
- refresh-token replacement persistence and reauthorisation of only one target;
- missing or malformed source inventory causing zero Wahoo deletions;
- an update failure causing zero deletions for its target;
- a source removal of up to five owned routes and a sixth deletion being blocked;
- one configured source failing while another succeeds, without the failing
  source's last-known routes being deleted or the healthy source's read being
  stopped;
- the empty-source deletion gate blocking only the source that emptied out,
  independently of a sibling source that still has routes;
- the local source emptying out, by unpublishing or deleting its last plan,
  deleting that route without the acknowledgement and still within the per-run
  maximum;
- a plan push writing, updating or removing only the named plan while the
  library and every other plan are just as stale, contacting no target already
  current, adopting an owned copy rather than creating a second, holding the
  per-run deletion maximum, and passing over a target that needs
  reauthorisation;
- a pushed plan surviving a later full reconciliation with the source read
  switched off;
- manual Wahoo route preservation;
- state loss adopting matching desired external IDs by rewriting them in place,
  leaving a route whose rewrite failed unrecorded, without deleting unknown
  routes;
- each half running, and being triggered, without the other;
- a single-target trigger reconciling only the named slot — keeping the same
  ownership, ordering, update-before-delete, and deletion-limit rules — while
  every other configured target is left completely untouched; and a
  single-target trigger sharing the same mutual-exclusion and run recording
  path as a full target phase;
- a stored inventory that cannot be read back whole causing zero deletions;
- a switched-off half being skipped by the timer and still run by a manual
  trigger;
- a reprocess request rewriting its route on every target while keeping the Wahoo
  route it already owns, and being consumed exactly once;
- a classification pass continuing past a route that failed, and stopping when
  the endpoint reports it has no capacity;
- a status request during a run reporting that run rather than the outcome of
  the last one to finish, and a refused duplicate trigger leaving that report
  unchanged;
- the run history being read a page at a time, refusing a cursor this service
  did not issue, staying bounded as runs accumulate while keeping the newest run
  of each half, and naming runs recorded before references existed;
- JSON responses and Pushover messages containing no secret or raw upstream
  data;
- `GET /v1/status` reporting the trusted inventory's age and freshness from
  local state alone; and
- `POST /v1/tasks/surface:annotate/run` running a classification pass without reading the
  source or writing a target, refusing to start one alongside a synchronisation
  or another such pass in either direction, and `GET /v1/status` reporting
  `incomplete` from the most recently completed pass, reading zero again after
  a restart until a pass has run.
