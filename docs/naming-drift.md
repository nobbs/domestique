# Naming drift

Where the code disagrees with [the glossary](glossary.md), and what the fix
would be.

**What remains here has not been applied.** An entry is deleted as its rename
lands, so this file is the outstanding gap. The renames are listed so a later
change can execute them deliberately, in an order that keeps the wire, the
database and the interface in step.

Every claim below carries the file it was read from. Line numbers are from the
commit this document was written against and will drift; the identifiers will
not.

## 11. Phases are called halves in prose

`SyncPhase` is `"source" | "targets"` — singular for one, plural for the other —
while the prose around it calls a phase a *half*. No identifier uses "half",
and the comments mix the two: `internal/sync/reporter.go:61` reads "phase names
the half being run right now", and `:277` reads "The phase is a parameter so
each call".

**Proposed:** *phase* in both the comments and the identifiers. The enum keeps
`"source" | "targets"`. The asymmetry reflects the domain — one configured
source section, an unbounded number of self-service targets — and
`SyncPhases` holds exactly one
`SyncPhaseRun` for each, so nothing reads the plural as a count. Grammatical
consistency here would break `api/openapi.yaml`, `SYNC_PHASES` and Go's
`PhaseSource`/`PhaseTargets` for a cosmetic gain.

## 14. `Route` collides with react-router

`react-router` exports `Route` and `Routes`; `api/types.ts` exports a domain
`Route`. No file imports both today, but `features/routes/` is named for the
domain concept while `App.tsx`'s `<Routes>` is the router's.

**Proposed:** nothing. The collision is inert, and neither side is renamed.

## 15. `stage` still names the unit inside the packages that consume it

The type, the wire and the specifications say *route*. *Stage* is kept where the
glossary keeps it: the provider adapters, the SQLite schema and its methods, and
`stageOrder`. The consuming packages still use *stage* for the value they are
handed. `internal/sync`'s `Encoder` reads
`Encode(ctx context.Context, stage route.Route)`, and `internal/surface` and
`internal/ridemodel` name locals the same way, while the type they hold is
`route.Route`.

| Package | Non-test | Test |
| --- | --- | --- |
| `sync` | 92 | 108 |
| `surface` | 40 | 32 |
| `ridemodel` | 40 | 47 |
| `httpapi` | 39 | 79 |
| `route` | 6 | 28 |
| `fit` | 5 | 13 |

None of it crosses a boundary; these are parameter names, locals and prose.
`internal/elevation` is done, and `sync.Processor` moved with it, so the
interface and its one implementation agree.

**Proposed:** *route* for the value, in identifiers and in prose, across all
six. *Stage* survives only in `stageOrder`, in the storage and provider names
the glossary blesses, and in the frozen `:stage:` segment of a Wahoo external
ID. It is done as one pass: a package half converted reads worse than one not
converted at all. It is done away from a rename that also moves the wire, so the
compiler proves the whole thing.

## 16. `synchronization` is spelled American in Go and TypeScript

[The glossary](glossary.md) requires British spelling in prose and in
identifiers this project owns, and admits American only where it quotes
somebody else's wire value. 60 occurrences of `synchronization` in the Go and
TypeScript tree do neither. None of them is an identifier, so none is a rename:

| Kind | Count | Where |
| --- | --- | --- |
| Doc and inline comments | 51 | across `httpapi`, `sync`, `sqlite`, `schedule`, `cmd/domestique` and their tests |
| User-facing error message | 3 | `internal/httpapi/routes_status.go`, all reading `a synchronization is already running` |
| Test assertions on that message | 6 | `SyncControls.test.tsx`, `TargetConvergenceCard.test.tsx` |

The specifications carry no such occurrence.

**Proposed:** *synchronisation* throughout, in two separate changes. The
comments are prose and carry no risk. The error message is served to an
operator, and [the sync lifecycle
specification](specs/sync-lifecycle.md#errors) calls served messages stable, so
respelling it is a wire-visible change: it moves with the six assertions that
read it, and it is worth deciding on rather than folding into a comment sweep.

## 17. `caller_login` now carries a subject, not a login

The `oauth_transactions.caller_login` column and `oauth.Service`'s
`callerLogin` parameter predate sign-in through Auth0: they bound a Wahoo
OAuth transaction to the Cloudflare Access email address that started it, back
when that address was the only identity this service had. They now carry an
OIDC `sub` — the glossary's *subject* — asserted by the signed-in session that
started the transaction, and neither name says so.

**Proposed:** *subject* in the column name, the Go identifier, and the
surrounding comments. This is deliberately recorded rather than renamed in the
same change that introduced sign-in through Auth0: the column is read by a
migration-ordering rule ([implementation-architecture.md](specs/implementation-architecture.md)
and [service.md](specs/service.md#persistent-state-and-recovery)) that a
rename would have to satisfy on its own terms, and folding it into the auth
cutover would obscure which part of that change was the rename and which was
the behaviour.

## 18. `runtime_settings.ridemodel_coefficients_file` is a dead column

The ride model's coefficient pair moved into its own `ridemodel_coefficients`
row, and the setting that named a file on the host went with it. Nothing reads
or writes `runtime_settings.ridemodel_coefficients_file` any more; it stays as
an ignored column, possibly still holding the path an earlier release stored.

**Proposed:** drop it, once the previous release no longer has to read this
schema — the compatibility harness requires that release to open the database,
and the column is `NOT NULL` with a default, so removing it needs a table
rebuild rather than a `DROP COLUMN`.

## 19. `activity_weather.hour_unix` no longer names an hour

A ride's weather is stored one row per *step*, which is a quarter of an hour for
a ride the forecast endpoint answered and an hour for one the reanalysis did.
The Go type is `activity.WeatherStep` with an `At` and a `Step`, and the wire
carries `stepSeconds`, but the columns underneath are still
`activity_weather.hour_unix` and `activity_weather_reads.hours`
(`internal/sqlite/migrations/000042_activity_weather.up.sql:11`, `:34`). The
read query already aliases `hour_unix AS at_unix` so nothing above the store
reads the old word.

**Proposed:** rename them to `at_unix` and `steps`. Not done with the change
that made the names wrong, because [service.md](specs/service.md) requires every
migration to leave the previous release's binary able to read and write what it
already did, and that release reads `hour_unix` by name. The rename waits for a
release that never did.

## 20. `Reading` means two things

`internal/activity/series.go` `Reading{Value, Known}` is one served sample
with presence; `internal/measure` `Reading{At, Value}` is one timestamped
sensor value — what `internal/trainingload/zones.go` calls `Sample`.

**Proposed:** nothing now; `trainingload.Sample` becomes an alias of
`measure.Reading` as callers move, and the served `Reading` keeps its name
because `api/openapi.yaml` does not use the word. Revisit if both ever meet
in one package.

## 21. The Wahoo adapter keeps its own ascent sum

`internal/wahoo/metrics.go` `calculateMetrics` sums a route's distance,
ascent and descent with its own loop, counting every step whose both ends
carry an elevation, while `route.Route.ElevationGainMetres` and
`ElevationLossMetres` answer zero for any route without a complete profile.
The two agree on every complete route, and the study behind #608 found the
route definition needs no change, so the loop is not a second definition.

**Proposed:** nothing. A route with a gap in its elevation can reach the
encoder, since the normaliser returns it unchanged, and the ascent the
adapter sends for such a course is the better of the two answers a device
could display. The loop stays, on purpose; this entry is the record of why.

## 22. The ride analysis's alert codes name the setup before the API

`internal/activity/analysis.go` reports a refused Claude API key as `token`, a
rate limit, a spend limit or missing credit as `allowance`, and an API that
failed or could not be reached as `executable`. The three date from when the
analysis ran a bundled executable on a subscription token. `internal/claude`
already calls them `key`, `limit` and `unavailable`.

**Proposed:** those three words, in one change with a migration: the codes are
stored with each run and with each alert decision an admin has made, and the
interface keys its texts on them.

## Suggested order

1. Item 16's comments, which touch no contract and need no compiler.
2. Item 15, which the compiler checks end to end and touches no contract.
3. Item 16's error message, with the assertions that read it.
4. Item 11, a prose fix in Go comments, whenever somebody separates the
   sync-phase sense of *half* from the ordinary English one the rest of the
   tree uses.
5. Item 17, a migration and a rename together, on its own terms.
6. Item 18, whenever a release that never read the column is the oldest one
   supported.
7. Item 19, on the same terms as item 18 and ideally in the same migration:
   both are renames the compatibility window forbids today.
